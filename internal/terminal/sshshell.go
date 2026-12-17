package terminal

import (
	"errors"
	"io"
	"sync"

	"golang.org/x/crypto/ssh"
)

// SSHShell starts an interactive login shell on an SSH client that has
// already logged in, as a Session. Closing the Session closes the client.
// Remote Access uses it for SSH connections it opens through an agent.
func SSHShell(client *ssh.Client, cols, rows int) (Session, error) {
	sess, err := client.NewSession()
	if err != nil {
		client.Close()
		return nil, err
	}
	cols, rows = Size(cols, rows)
	if err = sess.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{ssh.ECHO: 1}); err != nil {
		client.Close()
		return nil, errors.New("The host refused a terminal: " + err.Error())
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
	return &sshShell{client: client, session: sess, stdin: stdin, stdout: stdout, code: -1}, nil
}

type sshShell struct {
	client  *ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader
	once    sync.Once
	mu      sync.Mutex
	code    int
}

func (s *sshShell) Read(p []byte) (int, error) {
	n, err := s.stdout.Read(p)
	if err == io.EOF {
		s.wait()
	}
	return n, err
}

func (s *sshShell) Write(p []byte) (int, error) { return s.stdin.Write(p) }

func (s *sshShell) Resize(cols, rows int) error {
	cols, rows = Size(cols, rows)
	return s.session.WindowChange(rows, cols)
}

func (s *sshShell) wait() {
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

func (s *sshShell) Close() error {
	_ = s.session.Close()
	return s.client.Close()
}

func (s *sshShell) ExitCode() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.code
}
