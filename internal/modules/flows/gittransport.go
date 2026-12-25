package flows

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"

	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/netguard"
)

// The Git node runs the git program (as internal/modules/git does), which
// opens its own connections. So that they follow the node's egress rules,
// git reaches remotes only through Core, on the loopback address, with a
// random secret only this node run knows:
//
//   - HTTPS goes through a CONNECT proxy that tunnels only to the
//     repository's host and port, dialing through the probe guard.
//   - For SSH remotes, git's ssh program is Core's own executable
//     (GitSSHProgram), which passes git's request (upload-pack or
//     receive-pack) and bytes over pipes and a loopback connection to a
//     bridge in the node run. The bridge runs the request on the remote
//     over Core's own SSH connection, with the Credential's pinned host
//     keys. git never sees an SSH key and never runs ssh. (git faces
//     pipes, not a socket: on Windows it cannot hand a socket to the
//     pack-objects it pushes with.)

// transportErr keeps the first refusal a proxy or bridge met, which says
// more than git's own error.
type transportErr struct {
	mu  sync.Mutex
	err error
}

func (t *transportErr) set(err error) {
	t.mu.Lock()
	if t.err == nil {
		t.err = err
	}
	t.mu.Unlock()
}

func (t *transportErr) get() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// gitProxy tunnels git's HTTPS to one host and port.
type gitProxy struct {
	l      net.Listener
	token  string
	target string
	dial   func(ctx context.Context, network, address string) (net.Conn, error)
	ctx    context.Context
	errs   *transportErr
	wg     sync.WaitGroup
}

func startGitProxy(ctx context.Context, target string, dial func(ctx context.Context, network, address string) (net.Conn, error)) (*gitProxy, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &gitProxy{l: l, token: randomToken(), target: target, dial: dial, ctx: ctx, errs: &transportErr{}}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			p.wg.Add(1)
			go func() {
				defer p.wg.Done()
				p.serve(conn)
			}()
		}
	}()
	return p, nil
}

// URL is the proxy's address for git's http.proxy.
func (p *gitProxy) URL() string { return "http://wmi:" + p.token + "@" + p.l.Addr().String() }

func (p *gitProxy) Close() {
	p.l.Close()
	p.wg.Wait()
}

func (p *gitProxy) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	reply := func(code int, extra string) {
		fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\n%sContent-Length: 0\r\nConnection: close\r\n\r\n", code, http.StatusText(code), extra)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("wmi:"+p.token))
	if subtle.ConstantTimeCompare([]byte(req.Header.Get("Proxy-Authorization")), []byte(want)) != 1 {
		reply(http.StatusProxyAuthRequired, "Proxy-Authenticate: Basic realm=\"wmi\"\r\n")
		return
	}
	if req.Method != http.MethodConnect || !strings.EqualFold(req.Host, p.target) {
		p.errs.set(fmt.Errorf("git tried to reach %s; this node reaches only %s", req.Host, p.target))
		reply(http.StatusForbidden, "")
		return
	}
	upstream, err := p.dial(p.ctx, "tcp", p.target)
	if err != nil {
		p.errs.set(fmt.Errorf("could not reach %s: %w", p.target, err))
		reply(http.StatusBadGateway, "")
		return
	}
	defer upstream.Close()
	_ = conn.SetReadDeadline(time.Time{})
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	pipeBoth(conn, br, upstream)
}

// pipeBoth copies both ways until either side ends.
func pipeBoth(conn net.Conn, from io.Reader, upstream net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstream, from)
		if tc, ok := upstream.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, upstream)
		if tc, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	<-done
	<-done
}

// gitBridgeEnv names the bridge's address and secret in the environment
// of the program git runs as its ssh.
const gitBridgeEnv = "WMI_GIT_BRIDGE"

// gitBridge serves git's ssh program on the loopback address and runs
// each request on an SSH remote over Core's own connection.
type gitBridge struct {
	l      net.Listener
	token  string
	client *ssh.Client
	path   string
	errs   *transportErr
	wg     sync.WaitGroup
}

func startGitBridge(client *ssh.Client, remotePath string) (*gitBridge, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	b := &gitBridge{l: l, token: randomToken(), client: client, path: remotePath, errs: &transportErr{}}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			b.wg.Add(1)
			go func() {
				defer b.wg.Done()
				b.serve(conn)
			}()
		}
	}()
	return b, nil
}

// Env is what git's ssh program needs to reach the bridge.
func (b *gitBridge) Env() string { return gitBridgeEnv + "=" + b.l.Addr().String() + " " + b.token }

func (b *gitBridge) Close() {
	b.l.Close()
	b.wg.Wait()
}

func (b *gitBridge) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	br := bufio.NewReaderSize(conn, 512)
	line, err := br.ReadString('\n')
	if err != nil || len(line) > 512 {
		return
	}
	token, command, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
	service, _, _ := strings.Cut(command, " ")
	if subtle.ConstantTimeCompare([]byte(token), []byte(b.token)) != 1 || (service != "git-upload-pack" && service != "git-receive-pack") {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	session, err := b.client.NewSession()
	if err != nil {
		b.errs.set(fmt.Errorf("could not open an SSH session: %w", err))
		return
	}
	defer session.Close()
	stdin, err := session.StdinPipe()
	if err != nil {
		return
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return
	}
	stderr := &capped{max: 4096}
	session.Stderr = stderr
	// The remote runs the configured repository's service, whatever path
	// git asked for.
	if err := session.Start(service + " " + sshShellQuote(b.path)); err != nil {
		b.errs.set(fmt.Errorf("could not run %s on the remote: %w", service, err))
		return
	}
	go func() {
		_, _ = io.Copy(stdin, br)
		stdin.Close()
	}()
	_, _ = io.Copy(conn, stdout)
	if err := session.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		b.errs.set(fmt.Errorf("the remote's %s failed: %s", service, firstLines(msg, 3)))
	}
}

// GitSSHProgram runs when git starts Core's own executable as its ssh
// program for a Git node (WMI_GIT_BRIDGE is set): it passes git's
// command and bytes to the node run's bridge and reports true. Core's
// main calls it first; otherwise it reports false at once.
func GitSSHProgram() bool {
	v := os.Getenv(gitBridgeEnv)
	if v == "" {
		return false
	}
	addr, token, _ := strings.Cut(v, " ")
	if len(os.Args) < 2 || token == "" {
		fmt.Fprintln(os.Stderr, "wemanageit: not started by a Git node")
		os.Exit(2)
	}
	conn, err := netguard.Guard(&net.Dialer{}).Dial("tcp", addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "wemanageit: the Git node's bridge is gone:", err)
		os.Exit(1)
	}
	command := os.Args[len(os.Args)-1]
	if _, err := io.WriteString(conn, token+" "+strings.ReplaceAll(command, "\n", " ")+"\n"); err != nil {
		os.Exit(1)
	}
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	_, _ = io.Copy(os.Stdout, conn)
	return true
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, " ")
}
