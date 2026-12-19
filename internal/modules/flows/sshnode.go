package flows

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// The SSH node runs a command on a host by address, over SSH with an SSH
// Credential, without the WeManageIt agent (sshconn.go has the rules).
// One item per command: stdout, stderr and the exit code.

func init() { registerNode(sshNode{}) }

type sshNode struct{}

const (
	maxSSHCommand  = 64 << 10
	maxSSHOutput   = 256 << 10
	maxSSHCommands = 100
	defaultSSHWait = 60
	maxSSHWait     = 3600
)

var sshCredentialSlot = CredentialSlot{Name: "credential", Label: "SSH Credential", Types: []string{"ssh"}, Required: true}

func (sshNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.ssh", Version: 1, Title: "SSH", Group: "core", Mode: "once", Icon: "terminal", Docs: "flow-nodes/ssh.md",
		Description: "Runs a command on a host over SSH, without the WeManageIt agent: stdout, stderr and the exit code for each item. Asks for an Approval unless the SSH Credential runs unattended.",
		Credentials: []CredentialSlot{sshCredentialSlot},
		Parameters: withForcedGate(
			ParamSpec{Name: "host", Label: "Host", Type: "string", Required: true, Placeholder: "web1.example.com", Description: "A host name or address, or host:port. It must be one of the SSH Credential's allowed hosts."},
			ParamSpec{Name: "port", Label: "Port", Type: "number", Default: 22},
			ParamSpec{Name: "command", Label: "Command", Type: "string", Required: true, Placeholder: "systemctl status nginx", Description: "Run by the login shell; it may span lines."},
			ParamSpec{Name: "cwd", Label: "Working directory", Type: "string", Description: "Change to this directory first."},
			ParamSpec{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultSSHWait, Description: "For each command, up to 3600."},
			ParamSpec{Name: "failOnError", Label: "Fail on a non-zero exit code", Type: "boolean", Default: false},
		)}
}

func (sshNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (sshNode) Check(n *Node, problem func(string, ...any)) {
	if credentialRef(n, "credential") == "" {
		problem("choose the SSH Credential")
	}
	required(n, problem, "host", "give the host")
	cmd := paramString(n, "command")
	switch {
	case strings.TrimSpace(cmd) == "":
		problem("write the command")
	case len(cmd) > maxSSHCommand:
		problem("a command is at most 64 KiB")
	}
	if t, ok := num(n.Parameters["timeout"]); ok && (t < 1 || t > maxSSHWait) {
		problem("a command times out after 1 to %d seconds", maxSSHWait)
	}
	checkGate(n, problem)
}

// sshCommand is one command to run.
type sshCommand struct {
	item       int
	host       string
	port       int
	command    string
	timeout    time.Duration
	failOnExit bool
}

func (sshNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	login, err := c.openSSH(ctx, "credential")
	if err != nil {
		return nil, err
	}
	var cmds []sshCommand
	var ops []gateOp
	for i := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		host, port, err := sshAddress(str(p["host"]), p["port"])
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		if err := login.Allows(host, port); err != nil {
			return nil, itemError(len(in), i, err)
		}
		cmd := str(p["command"])
		if strings.TrimSpace(cmd) == "" || len(cmd) > maxSSHCommand {
			return nil, itemError(len(in), i, errors.New("the command is empty or over 64 KiB"))
		}
		if dir := strings.TrimSpace(str(p["cwd"])); dir != "" {
			cmd = "cd " + sshShellQuote(dir) + " && " + cmd
		}
		t := defaultSSHWait
		if f, ok := num(p["timeout"]); ok {
			t = min(max(int(f), 1), maxSSHWait)
		}
		fail, _ := p["failOnError"].(bool)
		cmds = append(cmds, sshCommand{item: i, host: host, port: port, command: cmd, timeout: time.Duration(t) * time.Second, failOnExit: fail})
		address := net.JoinHostPort(host, strconv.Itoa(port))
		label := fmt.Sprintf("Run `%s` on %s over SSH as %s", shortText(cmd), address, login.User)
		ops = append(ops, gateOp{Label: label, Change: &changeCheck{Kind: "ssh.command", Class: "automation", Resource: "ssh:" + address, Label: label}})
	}
	if len(cmds) > maxSSHCommands {
		return nil, fmt.Errorf("run at most %d commands in one run of the node", maxSSHCommands)
	}
	what := ops[0].Label
	if len(ops) > 1 {
		what = fmt.Sprintf("Run %d commands over SSH", len(ops))
	}
	u, by, err := c.reach(ctx, login.Unattended, what, ops)
	if err != nil {
		return nil, err
	}
	clients := &sshClients{c: c, l: login, timeout: 30 * time.Second}
	defer clients.close()
	out := make([]Item, 0, len(cmds))
	for k, cmd := range cmds {
		address := net.JoinHostPort(cmd.host, strconv.Itoa(cmd.port))
		res, err := c.once(ctx, k, func() (any, error) {
			cl, err := clients.get(ctx, cmd.host, cmd.port)
			if err != nil {
				return nil, err
			}
			return runSSHCommand(ctx, cl, cmd)
		})
		c.auditReach(ctx, u, "ssh.command", "ssh:"+address, err, by,
			map[string]any{"host": address, "user": login.User, "credential": login.res.Name, "command": shortText(cmd.command), "unattended": by.By == "unattended"})
		if err != nil {
			return nil, itemError(len(cmds), cmd.item, err)
		}
		m := toMap(res)
		if code, ok := num(m["exitCode"]); cmd.failOnExit && ok && code != 0 {
			return nil, fmt.Errorf("the command exited with %g on %s", code, address)
		}
		if timedOut, _ := m["timedOut"].(bool); cmd.failOnExit && timedOut {
			return nil, fmt.Errorf("the command timed out on %s", address)
		}
		out = append(out, Item{JSON: m, PairedItem: []Pair{{Item: cmd.item}}})
	}
	return one(out), nil
}

// capped keeps the last max bytes written to it.
type capped struct {
	buf bytes.Buffer
	max int
	cut bool
}

func (w *capped) Write(p []byte) (int, error) {
	w.buf.Write(p)
	if w.buf.Len() > 2*w.max {
		keep := append([]byte(nil), w.buf.Bytes()[w.buf.Len()-w.max:]...)
		w.buf.Reset()
		w.buf.Write(keep)
		w.cut = true
	}
	return len(p), nil
}

func (w *capped) String() string {
	if w.buf.Len() > w.max {
		w.cut = true
	}
	return logTail(w.buf.String(), w.max)
}

// runSSHCommand runs one command in a session of its own.
func runSSHCommand(ctx context.Context, cl *ssh.Client, cmd sshCommand) (map[string]any, error) {
	session, err := cl.NewSession()
	if err != nil {
		return nil, fmt.Errorf("could not open an SSH session: %w", err)
	}
	defer session.Close()
	stdout, stderr := &capped{max: maxSSHOutput}, &capped{max: maxSSHOutput}
	session.Stdout, session.Stderr = stdout, stderr
	started := time.Now()
	if err := session.Start(cmd.command); err != nil {
		return nil, fmt.Errorf("could not start the command: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	timer := time.NewTimer(cmd.timeout)
	defer timer.Stop()
	var waitErr error
	timedOut := false
	select {
	case waitErr = <-done:
	case <-timer.C:
		timedOut = true
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGKILL)
		session.Close()
		return nil, ctx.Err()
	}
	if timedOut {
		_ = session.Signal(ssh.SIGKILL)
		session.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	var exit any
	var ee *ssh.ExitError
	switch {
	case timedOut:
	case waitErr == nil:
		exit = 0
	case errors.As(waitErr, &ee):
		exit = ee.ExitStatus()
	default:
		var missing *ssh.ExitMissingError
		if !errors.As(waitErr, &missing) {
			return nil, fmt.Errorf("the command failed: %w", waitErr)
		}
	}
	m := map[string]any{"host": cmd.host, "port": cmd.port, "command": cmd.command, "exitCode": exit,
		"stdout": stdout.String(), "stderr": stderr.String(), "timedOut": timedOut,
		"durationMs": time.Since(started).Milliseconds()}
	if stdout.cut || stderr.cut {
		m["truncated"] = true
	}
	return m, nil
}
