//go:build !windows

package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/creack/pty"
)

type shell struct {
	cmd    *exec.Cmd
	tty    *os.File
	done   chan struct{}
	code   int
	closer sync.Once
}

// Shell starts a host shell on a new pseudo-terminal in its own session, in
// the home directory of the user running the agent.
func Shell(spec Spec) (Session, error) {
	if len(spec.Command) == 0 {
		return nil, errors.New("Choose a shell")
	}
	cmd := exec.Command(spec.Command[0], spec.Command[1:]...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	} else {
		cmd.Dir = "/"
	}
	cols, rows := Size(spec.Cols, spec.Rows)
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	s := &shell{cmd: cmd, tty: tty, done: make(chan struct{}), code: -1}
	go func() {
		err := cmd.Wait()
		var exit *exec.ExitError
		if err == nil {
			s.code = 0
		} else if errors.As(err, &exit) {
			s.code = exit.ExitCode()
		}
		close(s.done)
	}()
	return s, nil
}

func (s *shell) Read(p []byte) (int, error) {
	n, err := s.tty.Read(p)
	if err != nil {
		// Linux reports EIO once the last process holding the terminal exits.
		return n, io.EOF
	}
	return n, nil
}

func (s *shell) Write(p []byte) (int, error) { return s.tty.Write(p) }

func (s *shell) Resize(cols, rows int) error {
	return pty.Setsize(s.tty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// Close hangs up the whole session, including background jobs started from it.
func (s *shell) Close() error {
	s.closer.Do(func() {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGHUP)
		select {
		case <-s.done:
		default:
			go func() {
				select {
				case <-s.done:
				case <-afterSeconds(5):
					_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
				}
			}()
		}
		s.tty.Close()
	})
	return nil
}

func (s *shell) ExitCode() int {
	select {
	case <-s.done:
	case <-afterSeconds(5):
	}
	return s.code
}
