//go:build !windows

package terminal_test

import (
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/terminal"
)

// TestShellUsesPseudoTerminal starts a real shell on a pseudo-terminal.
func TestShellUsesPseudoTerminal(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh required")
	}
	s, err := terminal.Shell(terminal.Spec{Mode: "shell", Command: []string{"sh"}, Cols: 90, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("test -t 0 && echo is-a-tty; stty size; echo term=$TERM\n"))
	out := readUntil(t, s, "term=xterm-256color")
	if !strings.Contains(out, "is-a-tty") || !strings.Contains(out, "30 90") {
		t.Fatalf("output %q", out)
	}
	if err = s.Resize(100, 40); err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("stty size\n"))
	readUntil(t, s, "40 100")
	s.Write([]byte("exit 3\n"))
	io.Copy(io.Discard, s)
	if code := s.ExitCode(); code != 3 {
		t.Fatalf("exit code %d", code)
	}
	s.Close()

	// Closing hangs up the session, including background jobs.
	s, err = terminal.Shell(terminal.Spec{Mode: "shell", Command: []string{"sh"}})
	if err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("sleep 300 & echo started\n"))
	readUntil(t, s, "started")
	start := time.Now()
	s.Close()
	io.Copy(io.Discard, s)
	if s.ExitCode() == 0 || time.Since(start) > 6*time.Second {
		t.Fatalf("hangup: code %d after %s", s.ExitCode(), time.Since(start))
	}
}
