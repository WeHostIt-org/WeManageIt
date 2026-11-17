package agents

import (
	"encoding/json"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/terminal"
)

// A server waiting for approval may be sent a read-only file channel, and
// nothing else that opens a terminal.
func TestReadOnlyFileChannel(t *testing.T) {
	task := func(spec terminal.Spec) agentprotocol.Task {
		b, _ := json.Marshal(spec)
		return agentprotocol.Task{Kind: "terminal", Body: b}
	}
	for name, c := range map[string]struct {
		spec terminal.Spec
		want bool
	}{
		"read-only files": {terminal.Spec{Mode: "files", Files: &terminal.FilesSpec{Root: "/", ReadOnly: true}}, true},
		"writable files":  {terminal.Spec{Mode: "files", Files: &terminal.FilesSpec{Root: "/"}}, false},
		"files, no spec":  {terminal.Spec{Mode: "files"}, false},
		"shell":           {terminal.Spec{Mode: "shell", Files: &terminal.FilesSpec{ReadOnly: true}}, false},
		"tunnel":          {terminal.Spec{Mode: "tcp", Port: 22}, false},
	} {
		if got := readOnlyTask(task(c.spec)); got != c.want {
			t.Errorf("%s: read-only %v, want %v", name, got, c.want)
		}
	}
}
