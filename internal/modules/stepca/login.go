package stepca

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// NeedsStepUp reports whether user's rule for login on a Server asks for a
// recent sign-in (Terminals check it before Open).
func (m *Module) NeedsStepUp(ctx context.Context, user platform.User, envID, login string) bool {
	allowed, err := m.LoginsFor(ctx, user, envID)
	if err != nil {
		return false
	}
	for _, a := range allowed {
		if a.Login == login {
			return a.StepUp
		}
	}
	return false
}

// Open starts an SSH Login terminal: Core signs a 5-minute certificate for
// a key it just made, reaches the Server's sshd through its agent's
// loopback tunnel and checks the host certificate. The private key never
// leaves Core. The caller has checked any step-up the rule asks for.
func (m *Module) Open(ctx context.Context, user platform.User, envID, agentID, login, session string, cols, rows int) (terminal.Session, error) {
	if m.Tunnel == nil {
		return nil, errors.New("Tunnels through agents are unavailable")
	}
	g, err := m.Login(ctx, user, envID, login, session, true)
	if err != nil {
		return nil, err
	}
	conn, err := m.Tunnel(ctx, agentID, g.Port)
	if err != nil {
		return nil, err
	}
	s, err := dial(ctx, conn, g, cols, rows)
	if err != nil {
		conn.Close()
		return nil, err
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'ssh.user.certificate',$2,'success')`, user.Username, envID+" "+login+" "+g.KeyID)
	return s, nil
}

// dial runs the SSH handshake over conn and starts a login shell.
func dial(ctx context.Context, conn net.Conn, g *Grant, cols, rows int) (*sshSession, error) {
	type result struct {
		s   *sshSession
		err error
	}
	done := make(chan result, 1)
	go func() {
		s, err := handshake(conn, g, cols, rows)
		done <- result{s, err}
	}()
	select {
	case r := <-done:
		return r.s, r.err
	case <-ctx.Done():
		conn.Close()
		return nil, errors.New("The Server's sshd did not answer in time")
	}
}

func handshake(conn net.Conn, g *Grant, cols, rows int) (*sshSession, error) {
	c, chans, reqs, err := ssh.NewClientConn(conn, g.Principal, &ssh.ClientConfig{
		User: g.Login, Auth: []ssh.AuthMethod{ssh.PublicKeys(g.Signer)}, HostKeyCallback: g.HostKey, Timeout: 30 * time.Second,
	})
	if err != nil {
		return nil, errors.New("SSH Login failed: " + err.Error())
	}
	client := ssh.NewClient(c, chans, reqs)
	sess, err := client.NewSession()
	if err != nil {
		client.Close()
		return nil, err
	}
	cols, rows = terminal.Size(cols, rows)
	if err = sess.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{ssh.ECHO: 1}); err != nil {
		client.Close()
		return nil, errors.New("The Server refused a terminal: " + err.Error())
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		client.Close()
		return nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		client.Close()
		return nil, err
	}
	if err = sess.Shell(); err != nil {
		client.Close()
		return nil, err
	}
	s := &sshSession{client: client, session: sess, stdin: stdin, stdout: stdout, code: -1}
	return s, nil
}

// sshSession is an SSH Login as a terminal.Session.
type sshSession struct {
	client  *ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader
	once    sync.Once
	mu      sync.Mutex
	code    int
}

func (s *sshSession) Read(p []byte) (int, error) {
	n, err := s.stdout.Read(p)
	if err == io.EOF {
		s.wait()
	}
	return n, err
}

func (s *sshSession) Write(p []byte) (int, error) { return s.stdin.Write(p) }

func (s *sshSession) Resize(cols, rows int) error {
	cols, rows = terminal.Size(cols, rows)
	return s.session.WindowChange(rows, cols)
}

func (s *sshSession) wait() {
	s.once.Do(func() {
		code := -1
		err := s.session.Wait()
		var exit *ssh.ExitError
		switch {
		case err == nil:
			code = 0
		case errors.As(err, &exit):
			code = exit.ExitStatus()
		}
		s.mu.Lock()
		s.code = code
		s.mu.Unlock()
		s.client.Close()
	})
}

func (s *sshSession) Close() error {
	_ = s.session.Close()
	return s.client.Close()
}

func (s *sshSession) ExitCode() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.code
}
