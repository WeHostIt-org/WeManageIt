package agentprotocol

import (
	"crypto/sha256"
	"encoding/hex"
)

// HostScriptTask runs a script on the Server host through the agent (Host
// Scripts, docs/security/22-host-scripts.md). The body is a HostScript.
// The agent refuses it unless it was started with -host-scripts, and runs
// it only as a user -host-script-users names: Core cannot widen either.
// The answer streams HostScriptEvent lines (application/x-ndjson): output
// while the script runs, then one "exit". Refusals (the option is off, the
// user is not allowed, the hash does not match, no such interpreter) are
// the task's error, before anything runs. A lost Core lease stops the run
// and nothing is replayed.
const HostScriptTask = "host-script"

// HostScriptInterpreters are the interpreters a HostScript may name.
var HostScriptInterpreters = []string{"sh", "bash", "python3", "perl", "pwsh"}

// Host Script limits. A TimeoutSeconds or MaxOutput of 0 takes the default.
const (
	HostScriptDefaultTimeout = 600       // seconds
	HostScriptMaxTimeout     = 24 * 3600 // seconds
	HostScriptDefaultOutput  = 1 << 20   // bytes
	HostScriptMinOutput      = 1 << 10   // bytes
	HostScriptMaxOutput      = 16 << 20  // bytes
	HostScriptMaxScript      = 1 << 20   // bytes
	HostScriptMaxEnv         = 64        // variables
	// HostScriptConcurrent is how many Host Scripts an agent runs at once,
	// outside its four operation slots; more are refused.
	HostScriptConcurrent = 2
)

// HostScript is the body of a HostScriptTask.
type HostScript struct {
	// Interpreter is one of HostScriptInterpreters; it must be installed
	// on the host.
	Interpreter string `json:"interpreter"`
	// Script is the script's text, run from a private file.
	Script string `json:"script"`
	// SHA256 is the script's SHA-256 (hex, HostScriptSHA256); the agent
	// computes it again and refuses a mismatch.
	SHA256 string `json:"sha256"`
	// RunAs is the user the script runs as; it must be in the agent's
	// -host-script-users (default root).
	RunAs string `json:"runAs"`
	// TimeoutSeconds stops the script and everything it started after this
	// long: 1 to HostScriptMaxTimeout, 0 for HostScriptDefaultTimeout.
	// Core gives the task a Deadline past it.
	TimeoutSeconds int `json:"timeoutSeconds"`
	// Env are extra environment variables (names [A-Za-z_][A-Za-z0-9_]*;
	// loader, shell, Python and Perl start-up variables such as LD_PRELOAD,
	// BASH_ENV or PYTHONSTARTUP are refused). They reach only the script,
	// never a command line or systemd-run's environment.
	Env map[string]string `json:"env,omitempty"`
	// MaxOutput is how many bytes of output are kept (stdout and stderr
	// together): HostScriptMinOutput to HostScriptMaxOutput, 0 for
	// HostScriptDefaultOutput.
	MaxOutput int `json:"maxOutput"`
}

// HostScriptSHA256 is the SHA256 a HostScript carries for script.
func HostScriptSHA256(script string) string {
	sum := sha256.Sum256([]byte(script))
	return hex.EncodeToString(sum[:])
}

// HostScriptEvent is one line of a HostScriptTask's answer.
//
//   - "output": Output is the next piece of stdout and stderr, as written.
//     Output is streamed until MaxOutput bytes have been sent;
//   - "truncated": sent once when the output passes MaxOutput: no more
//     "output" follows, and "exit" carries the last MaxOutput bytes;
//   - "exit": the script ended. The output to keep is the "output" pieces
//     together, or Tail when Truncated.
type HostScriptEvent struct {
	Event  string `json:"event"`
	Output []byte `json:"output,omitempty"`
	// ExitCode is the script's exit status; -1 when it was killed by a
	// signal (TimedOut, for one).
	ExitCode int `json:"exitCode"`
	// TimedOut reports the script ran past TimeoutSeconds and was stopped,
	// with everything it started.
	TimedOut bool `json:"timedOut,omitempty"`
	// Truncated reports more than MaxOutput bytes were written; Tail is
	// then the last MaxOutput bytes.
	Truncated bool   `json:"truncated,omitempty"`
	Tail      []byte `json:"tail,omitempty"`
	// Bytes is how much output the script wrote in all.
	Bytes int64 `json:"bytes"`
	// DurationMs is how long it ran.
	DurationMs int64 `json:"durationMs"`
	// Runner is how it ran: "systemd-run" (a transient unit with its own
	// cgroup, outside the agent's sandbox) or "direct" (a child process
	// group of the agent, where systemd is not running).
	Runner string `json:"runner,omitempty"`
}
