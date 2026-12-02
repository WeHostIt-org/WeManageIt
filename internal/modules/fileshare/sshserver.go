package fileshare

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/modules/auth"
)

// The SSH server (design §6.1–6.3): x/crypto/ssh with modern algorithms
// only; password, keyboard-interactive and public key sign-in through
// auth's protocol sign-in (the files lockout factor); session channels
// with the sftp subsystem or `exec scp`; nothing else, no forwarding.

// sshKeys are the host keys a connection is served with: the answering
// Ed25519 key, the next one being announced during a rotation, and the
// optional RSA key.
type sshKeys struct {
	answer   ssh.Signer
	announce []ssh.Signer
}

const (
	authTimeout = 30 * time.Second
	extUser     = "wmi-user"
	extName     = "wmi-name"
	extMethod   = "wmi-method"
	extSecret   = "wmi-secret"
)

// sshConfig builds the server configuration for one connection.
func (m *Module) sshConfig(ctx context.Context, keys sshKeys, client netip.Addr) *ssh.ServerConfig {
	ip := client.String()
	password := func(meta ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		if m.SignIn == nil {
			return nil, errors.New("sign-in is unavailable")
		}
		if strings.EqualFold(meta.User(), anonymousName) {
			return m.anonymousPermissions(ctx)
		}
		var secret string
		a, err := m.SignIn.ProtocolPassword(ctx, meta.User(), string(pass), ip, "sftp", func(ctx context.Context, userID, password string) bool {
			id, ok := m.fileAccessPassword(ctx, userID, password, "sftp", client)
			secret = id
			return ok
		})
		if err != nil {
			return nil, err
		}
		if a.Method != "file-access-password" {
			secret = ""
		}
		return &ssh.Permissions{Extensions: map[string]string{extUser: a.UserID, extName: a.Username, extMethod: a.Method, extSecret: secret}}, nil
	}
	cfg := &ssh.ServerConfig{
		Config: ssh.Config{
			KeyExchanges: []string{ssh.KeyExchangeMLKEM768X25519, ssh.KeyExchangeCurve25519, "curve25519-sha256@libssh.org"},
			Ciphers:      []string{ssh.CipherChaCha20Poly1305, ssh.CipherAES256GCM, ssh.CipherAES128GCM},
			MACs:         []string{ssh.HMACSHA256ETM, ssh.HMACSHA512ETM},
		},
		MaxAuthTries:     6,
		ServerVersion:    "SSH-2.0-WeManageIt",
		PasswordCallback: password,
		// anonymous signs in with no password at all, too.
		NoClientAuth: true,
		NoClientAuthCallback: func(meta ssh.ConnMetadata) (*ssh.Permissions, error) {
			if !strings.EqualFold(meta.User(), anonymousName) {
				return nil, errors.New("sign in")
			}
			return m.anonymousPermissions(ctx)
		},
		KeyboardInteractiveCallback: func(meta ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := challenge("", "", []string{"Password: "}, []bool{false})
			if err != nil || len(answers) != 1 {
				return nil, errors.New("no password")
			}
			return password(meta, []byte(answers[0]))
		},
		// A key is matched to its account here; the sign-in is recorded once
		// the client has proved it holds the key (after the handshake).
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if m.SignIn == nil || m.SignIn.ProtocolKeyLimited(ip) {
				return nil, errors.New("too many keys")
			}
			userID, secret, err := m.KeyOwner(ctx, key)
			if err != nil {
				return nil, err
			}
			var name string
			if err := m.DB.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1 AND lower(username)=lower($2)`, userID, strings.TrimSpace(meta.User())).Scan(&name); err != nil {
				return nil, errors.New("the key belongs to another account")
			}
			return &ssh.Permissions{Extensions: map[string]string{extUser: userID, extName: name, extMethod: "ssh-key", extSecret: secret}}, nil
		},
		PublicKeyAuthAlgorithms: []string{ssh.KeyAlgoED25519, ssh.KeyAlgoSKED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
			ssh.KeyAlgoSKECDSA256, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512},
	}
	cfg.AddHostKey(keys.answer)
	for _, k := range keys.announce {
		if k.PublicKey().Type() != keys.answer.PublicKey().Type() {
			cfg.AddHostKey(k)
		}
	}
	return cfg
}

// idleConn closes a connection nothing crossed for idle, once the
// handshake (with its own 30-second deadline) is over.
type idleConn struct {
	net.Conn
	idle   time.Duration
	remote net.Addr
	ready  atomic.Bool
}

func (c *idleConn) Read(p []byte) (int, error) {
	if c.ready.Load() {
		_ = c.Conn.SetReadDeadline(time.Now().Add(c.idle))
	}
	return c.Conn.Read(p)
}

func (c *idleConn) Write(p []byte) (int, error) {
	if c.ready.Load() {
		_ = c.Conn.SetWriteDeadline(time.Now().Add(c.idle))
	}
	return c.Conn.Write(p)
}

func (c *idleConn) RemoteAddr() net.Addr {
	if c.remote != nil {
		return c.remote
	}
	return c.Conn.RemoteAddr()
}

// serveSSH serves one SSH connection from client.
func (m *Module) serveSSH(ctx context.Context, l *listener, raw net.Conn, client netip.AddrPort, keys sshKeys, opts ProtocolOptions) {
	defer raw.Close()
	conn := &idleConn{Conn: raw, idle: time.Duration(opts.IdleMinutes) * time.Minute, remote: net.TCPAddrFromAddrPort(client)}
	_ = raw.SetDeadline(time.Now().Add(authTimeout))
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sc, chans, reqs, err := ssh.NewServerConn(conn, m.sshConfig(cctx, keys, client.Addr()))
	if err != nil {
		return
	}
	defer sc.Close()
	_ = raw.SetDeadline(time.Time{})
	conn.ready.Store(true)
	ext := sc.Permissions.Extensions
	if ext[extMethod] == "ssh-key" && m.SignIn != nil {
		if _, err := m.SignIn.ProtocolKey(cctx, ext[extUser], client.Addr().String(), "sftp"); err != nil {
			return
		}
		m.secretUsed(cctx, ext[extSecret], "sftp", client.Addr())
	}
	l.session(1)
	defer l.session(-1)
	go m.sshGlobal(sc, reqs, keys)
	if len(keys.announce) > 0 {
		go announceKeys(sc, keys)
	}
	var wg sync.WaitGroup
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.Prohibited, "only sessions are allowed")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.sshSession(cctx, sc, ch, creqs, client.Addr(), opts)
		}()
	}
	cancel()
	wg.Wait()
}

// sshSession serves one session channel: sftp or scp, once.
func (m *Module) sshSession(ctx context.Context, sc *ssh.ServerConn, ch ssh.Channel, reqs <-chan *ssh.Request, addr netip.Addr, opts ProtocolOptions) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "subsystem":
			var p struct{ Name string }
			if ssh.Unmarshal(req.Payload, &p) != nil || p.Name != "sftp" {
				_ = req.Reply(false, nil)
				continue
			}
			s, ok := m.startSession(ctx, sc, ch, addr, "sftp")
			if !ok {
				_ = req.Reply(false, nil)
				return
			}
			_ = req.Reply(true, nil)
			go discard(reqs)
			sctx, cancel := context.WithCancel(ctx)
			go s.Watch(sctx)
			srv := m.sftpServer(sctx, s, ch)
			s.OnEnd(func(error) { _ = srv.Close(); _ = ch.Close() })
			err := srv.Serve()
			cancel()
			s.End()
			_, _ = ch.SendRequest("exit-status", false, exitStatus(err))
			return
		case "exec":
			var p struct{ Command string }
			if ssh.Unmarshal(req.Payload, &p) != nil {
				_ = req.Reply(false, nil)
				continue
			}
			cmd, err := parseSCP(p.Command)
			if err != nil || !opts.SCP {
				_ = req.Reply(true, nil)
				msg := "Only SFTP is available here"
				if err == nil {
					msg = "The legacy scp protocol is turned off; use scp without -O, or sftp"
				}
				_, _ = ch.Stderr().Write([]byte(msg + "\n"))
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{1}))
				return
			}
			s, ok := m.startSession(ctx, sc, ch, addr, "scp")
			if !ok {
				_ = req.Reply(true, nil)
				_, _ = ch.Stderr().Write([]byte("None of your shares allow scp from this address\n"))
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{1}))
				return
			}
			_ = req.Reply(true, nil)
			go discard(reqs)
			sctx, cancel := context.WithCancel(ctx)
			go s.Watch(sctx)
			s.OnEnd(func(error) { _ = ch.Close() })
			code := m.serveSCP(sctx, s, cmd, ch)
			cancel()
			s.End()
			_ = ch.CloseWrite()
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
			return
		case "env", "pty-req", "window-change", "signal":
			_ = req.Reply(false, nil)
		case "shell":
			_ = req.Reply(true, nil)
			_, _ = ch.Stderr().Write([]byte("This server offers SFTP only: use sftp, WinSCP, FileZilla or Cyberduck.\n"))
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{1}))
			return
		default:
			_ = req.Reply(false, nil)
		}
	}
}

func discard(reqs <-chan *ssh.Request) {
	for r := range reqs {
		_ = r.Reply(false, nil)
	}
}

func exitStatus(err error) []byte {
	code := uint32(0)
	if err != nil && !errors.Is(err, net.ErrClosed) && err.Error() != "EOF" {
		code = 1
	}
	return ssh.Marshal(struct{ Status uint32 }{code})
}

// startSession opens the file session for a channel.
func (m *Module) startSession(ctx context.Context, sc *ssh.ServerConn, ch ssh.Channel, addr netip.Addr, protocol string) (*Session, bool) {
	ext := sc.Permissions.Extensions
	c := Caller{UserID: ext[extUser], Username: ext[extName], Protocol: protocol, Addr: addr}
	var s *Session
	var err error
	if ext[extMethod] == "anonymous" {
		s, err = m.NewAnonymousSession(ctx, c)
	} else {
		s, err = m.NewSession(ctx, c, ext[extMethod], ext[extSecret])
	}
	if err != nil {
		slog.ErrorContext(ctx, "File Sharing: session could not start", "protocol", protocol, "username", c.Username, "error", err)
		return nil, false
	}
	if list, _ := s.Shares(ctx); len(list) == 0 && protocol == "scp" {
		return nil, false
	}
	return s, true
}

// sshGlobal answers global requests: no forwarding of any kind; the
// host key proof of OpenSSH's UpdateHostKeys.
func (m *Module) sshGlobal(sc *ssh.ServerConn, reqs <-chan *ssh.Request, keys sshKeys) {
	for req := range reqs {
		if req.Type == "hostkeys-prove-00@openssh.com" && req.WantReply {
			out, err := proveKeys(sc.SessionID(), req.Payload, keys)
			_ = req.Reply(err == nil, out)
			continue
		}
		if req.WantReply {
			_ = req.Reply(false, nil)
		}
	}
}

// allKeys are every host key the server holds.
func (k sshKeys) all() []ssh.Signer {
	return append([]ssh.Signer{k.answer}, k.announce...)
}

// announceKeys sends hostkeys-00@openssh.com with every host key, so an
// OpenSSH client with UpdateHostKeys learns a new key during a rotation.
func announceKeys(sc *ssh.ServerConn, keys sshKeys) {
	var payload []byte
	for _, k := range keys.all() {
		payload = appendString(payload, k.PublicKey().Marshal())
	}
	_, _, _ = sc.SendRequest("hostkeys-00@openssh.com", false, payload)
}

// proveKeys signs each requested key's blob with the session id, as
// OpenSSH's sshd does for hostkeys-prove-00@openssh.com.
func proveKeys(session, payload []byte, keys sshKeys) ([]byte, error) {
	var out []byte
	for len(payload) > 0 {
		blob, rest, ok := readString(payload)
		if !ok {
			return nil, errors.New("bad request")
		}
		payload = rest
		var signer ssh.Signer
		for _, k := range keys.all() {
			if string(k.PublicKey().Marshal()) == string(blob) {
				signer = k
			}
		}
		if signer == nil {
			return nil, errors.New("unknown key")
		}
		var data []byte
		data = appendString(data, []byte("hostkeys-prove-00@openssh.com"))
		data = appendString(data, session)
		data = appendString(data, blob)
		var sig *ssh.Signature
		var err error
		if as, ok := signer.(ssh.AlgorithmSigner); ok && signer.PublicKey().Type() == ssh.KeyAlgoRSA {
			sig, err = as.SignWithAlgorithm(rand.Reader, data, ssh.KeyAlgoRSASHA512)
		} else {
			sig, err = signer.Sign(rand.Reader, data)
		}
		if err != nil {
			return nil, err
		}
		out = appendString(out, ssh.Marshal(sig))
	}
	return out, nil
}

func appendString(b, s []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
	return append(b, s...)
}

func readString(b []byte) ([]byte, []byte, bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(len(b)-4) < uint64(n) {
		return nil, nil, false
	}
	return b[4 : 4+n], b[4+n:], true
}

// SignIn is protocol sign-in (auth.Module).
type SignIn interface {
	ProtocolPassword(ctx context.Context, username, password, ip, protocol string, fileAccess func(ctx context.Context, userID, password string) bool) (auth.ProtocolAccount, error)
	ProtocolKey(ctx context.Context, userID, ip, protocol string) (auth.ProtocolAccount, error)
	ProtocolKeyLimited(ip string) bool
	// LinkLimited counts a link password tried from an address and reports
	// whether the address is over its limit (20 a minute).
	LinkLimited(ip string) bool
}
