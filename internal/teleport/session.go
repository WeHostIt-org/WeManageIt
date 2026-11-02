package teleport

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/terminal"
)

// Shell runs an SSH login shell as login over conn (a connection to node
// through the proxy), checking the node's host certificate against cas.
// The certificate signer is only used for the handshake.
func Shell(ctx context.Context, conn net.Conn, node, login string, signer ssh.Signer, cas []ssh.PublicKey, cols, rows int) (terminal.Session, error) {
	type result struct {
		s   *Session
		err error
	}
	done := make(chan result, 1)
	go func() {
		s, err := handshake(conn, node, login, signer, cas, cols, rows)
		done <- result{s, err}
	}()
	select {
	case r := <-done:
		return r.s, r.err
	case <-ctx.Done():
		conn.Close()
		return nil, errors.New("The Teleport node did not answer in time")
	}
}

func handshake(conn net.Conn, node, login string, signer ssh.Signer, cas []ssh.PublicKey, cols, rows int) (*Session, error) {
	// Teleport host certificates name the node's ID among their principals.
	c, chans, reqs, err := ssh.NewClientConn(conn, net.JoinHostPort(node, "0"), &ssh.ClientConfig{
		User: login, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: HostKeyCallback(cas), Timeout: 30 * time.Second,
	})
	if err != nil {
		conn.Close()
		return nil, errors.New("Teleport login failed: " + err.Error())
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
		return nil, errors.New("The node refused a terminal: " + err.Error())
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
	return &Session{client: client, session: sess, stdin: stdin, stdout: stdout, code: -1}, nil
}

// Session is an SSH shell through Teleport as a terminal.Session.
type Session struct {
	client  *ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader
	once    sync.Once
	mu      sync.Mutex
	code    int
}

func (s *Session) Read(p []byte) (int, error) {
	n, err := s.stdout.Read(p)
	if err == io.EOF {
		s.wait()
	}
	return n, err
}

func (s *Session) Write(p []byte) (int, error) { return s.stdin.Write(p) }

func (s *Session) Resize(cols, rows int) error {
	cols, rows = terminal.Size(cols, rows)
	return s.session.WindowChange(rows, cols)
}

func (s *Session) wait() {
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

func (s *Session) Close() error {
	_ = s.session.Close()
	return s.client.Close()
}

func (s *Session) ExitCode() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.code
}
