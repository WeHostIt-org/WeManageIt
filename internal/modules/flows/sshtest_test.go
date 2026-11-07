package flows

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"wemanageit/internal/modules/credentials"
)

// testSSH is an SSH server in the test process: a tiny fake shell for
// exec, SFTP on an in-memory file system, and git upload-pack and
// receive-pack on local bare repositories. It never touches a real host.
type testSSH struct {
	t        *testing.T
	addr     string
	host     ssh.Signer
	client   ssh.Signer
	keyPEM   string
	password string
	files    sftp.Handlers
	repos    map[string]string

	mu    sync.Mutex
	execs []string
	users []string
}

func newTestSSH(t *testing.T) *testSSH {
	t.Helper()
	_, hk, _ := ed25519.GenerateKey(rand.Reader)
	_, ck, _ := ed25519.GenerateKey(rand.Reader)
	host, _ := ssh.NewSignerFromKey(hk)
	client, _ := ssh.NewSignerFromKey(ck)
	block, err := ssh.MarshalPrivateKey(ck, "")
	if err != nil {
		t.Fatal(err)
	}
	s := &testSSH{t: t, host: host, client: client, keyPEM: string(pem.EncodeToMemory(block)), password: "ssh-pass-word",
		files: sftp.InMemHandler(), repos: map[string]string{}}
	config := &ssh.ServerConfig{
		PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if m.User() == "ops" && string(p) == s.password {
				return nil, nil
			}
			return nil, io.EOF
		},
		PublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if m.User() != "ops" && m.User() != "git" || string(k.Marshal()) != string(client.PublicKey().Marshal()) {
				return nil, io.EOF
			}
			return nil, nil
		},
	}
	config.AddHostKey(host)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s.addr = l.Addr().String()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(conn, config)
		}
	}()
	return s
}

// port is the server's port.
func (s *testSSH) port() float64 {
	_, p, _ := net.SplitHostPort(s.addr)
	var n float64
	for _, c := range p {
		n = n*10 + float64(c-'0')
	}
	return n
}

// knownHost is the server's known_hosts line.
func (s *testSSH) knownHost() string {
	return knownhosts.Line([]string{knownhosts.Normalize(s.addr)}, s.host.PublicKey())
}

// resource is an SSH Credential for the server.
func (s *testSSH) resource(extra map[string]any) *fakeResources {
	v := map[string]any{"user": "ops", "privateKey": s.keyPEM, "hostKeys": s.knownHost(), "allowedHosts": "127.0.0.1", "unattended": true}
	for k, x := range extra {
		if x == nil {
			delete(v, k)
		} else {
			v[k] = x
		}
	}
	return &fakeResources{res: map[string]credentials.Resource{"res": {ID: "res", Name: "ops-ssh", Type: "ssh", Values: v, AdminSaved: true}}}
}

func (s *testSSH) serve(conn net.Conn, config *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		conn.Close()
		return
	}
	s.mu.Lock()
	s.users = append(s.users, sc.User())
	s.mu.Unlock()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, in, err := nc.Accept()
		if err != nil {
			continue
		}
		go s.session(ch, in)
	}
}

func sshString(b []byte) string {
	if len(b) < 4 {
		return ""
	}
	n := binary.BigEndian.Uint32(b)
	if int(n) > len(b)-4 {
		return ""
	}
	return string(b[4 : 4+n])
}

func exitStatus(ch ssh.Channel, code uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], code)
	_, _ = ch.SendRequest("exit-status", false, b[:])
	ch.Close()
}

func (s *testSSH) session(ch ssh.Channel, in <-chan *ssh.Request) {
	signals := make(chan struct{}, 1)
	for req := range in {
		switch req.Type {
		case "subsystem":
			if sshString(req.Payload) != "sftp" {
				req.Reply(false, nil)
				continue
			}
			req.Reply(true, nil)
			go func() {
				srv := sftp.NewRequestServer(ch, s.files)
				_ = srv.Serve()
				srv.Close()
				ch.Close()
			}()
		case "exec":
			req.Reply(true, nil)
			cmd := sshString(req.Payload)
			s.mu.Lock()
			s.execs = append(s.execs, cmd)
			s.mu.Unlock()
			go s.exec(ch, cmd, signals)
		case "signal":
			select {
			case signals <- struct{}{}:
			default:
			}
		default:
			req.Reply(false, nil)
		}
	}
}

// exec runs a command: git's two services on a test repository, or the
// fake shell.
func (s *testSSH) exec(ch ssh.Channel, cmd string, signals chan struct{}) {
	for _, svc := range []string{"git-upload-pack ", "git-receive-pack "} {
		if rest, ok := strings.CutPrefix(cmd, svc); ok {
			dir := s.repos[strings.Trim(rest, "'")]
			if dir == "" {
				io.WriteString(ch.Stderr(), "fatal: no such repository\n")
				exitStatus(ch, 128)
				return
			}
			c := exec.Command("git", strings.TrimPrefix(strings.TrimSpace(svc), "git-"), dir)
			stdin, _ := c.StdinPipe()
			c.Stdout, c.Stderr = ch, ch.Stderr()
			if err := c.Start(); err != nil {
				exitStatus(ch, 127)
				return
			}
			go func() {
				_, _ = io.Copy(stdin, ch)
				stdin.Close()
			}()
			code := uint32(0)
			if err := c.Wait(); err != nil {
				code = 1
			}
			ch.CloseWrite()
			exitStatus(ch, code)
			return
		}
	}
	switch {
	case strings.HasPrefix(cmd, "echo "):
		io.WriteString(ch, strings.TrimPrefix(cmd, "echo ")+"\n")
		exitStatus(ch, 0)
	case strings.HasPrefix(cmd, "cd '") && strings.HasSuffix(cmd, "&& pwd"):
		dir, _, _ := strings.Cut(strings.TrimPrefix(cmd, "cd '"), "'")
		io.WriteString(ch, dir+"\n")
		exitStatus(ch, 0)
	case cmd == "fail":
		io.WriteString(ch, "partial\n")
		io.WriteString(ch.Stderr(), "boom\n")
		exitStatus(ch, 3)
	case cmd == "sleep":
		select {
		case <-signals:
		case <-time.After(20 * time.Second):
		}
		ch.Close()
	default:
		io.WriteString(ch.Stderr(), "command not found\n")
		exitStatus(ch, 127)
	}
}
