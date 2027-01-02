package agent

import (
	"bytes"
	"context"
	"os/exec"
	"os/user"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestHostScriptJob: what a script leaves running ends with it, and a
// timeout stops all of it.
func TestHostScriptJob(t *testing.T) {
	cmd, err := exec.LookPath("cmd.exe")
	if err != nil {
		t.Skip("cmd required")
	}
	p := &hostScriptPlan{spec: agentprotocol.HostScript{Env: map[string]string{"GREETING": "hello"}}, user: &user.User{Username: "system"}, dir: `C:\`, timeout: 2 * time.Second}
	var out bytes.Buffer
	var result agentprotocol.HostScriptEvent
	if err := runHostScriptDirect(context.Background(), p, []string{cmd, "/c", "echo %GREETING%& exit 7"}, &out, &result); err != nil || result.ExitCode != 7 || !bytes.Contains(out.Bytes(), []byte("hello")) {
		t.Fatalf("%v %+v %s", err, result, &out)
	}
	result = agentprotocol.HostScriptEvent{}
	start := time.Now()
	if err := runHostScriptDirect(context.Background(), p, []string{cmd, "/c", "ping -n 60 127.0.0.1"}, &out, &result); err != nil || !result.TimedOut || time.Since(start) > 9*time.Second {
		t.Fatalf("%v %+v after %s", err, result, time.Since(start))
	}
}
