package agent

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Host Scripts (-host-scripts, docs/security/16-host-scripts.md): Core
// sends a signed script, the agent checks it against the options it was
// started with and runs it on the host as an allowed user. Where systemd
// runs, the script runs in a transient unit (systemd-run), outside the
// agent's sandbox and in its own cgroup, so a timeout or a lost lease stops
// everything it started; elsewhere it runs as a process group of the agent.

// These are replaced in tests.
var (
	lookInterpreter = exec.LookPath
	lookupUser      = user.Lookup
	// hostScriptSystemd is systemd-run's path when systemd runs the host,
	// or "".
	hostScriptSystemd = func() string {
		if _, err := os.Stat("/run/systemd/system"); err != nil {
			return ""
		}
		path, _ := exec.LookPath("systemd-run")
		return path
	}
	// hostScriptArgv is the command that runs file with interpreter (at
	// path).
	hostScriptArgv = func(interpreter, path, file string) []string {
		if interpreter == "pwsh" {
			return []string{path, "-NoLogo", "-NoProfile", "-NonInteractive", "-File", file}
		}
		return []string{path, file}
	}
)

var hostScriptEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// hostScriptSuffix is the script file's extension: pwsh runs only .ps1
// files with -File.
var hostScriptSuffix = map[string]string{"sh": ".sh", "bash": ".bash", "python3": ".py", "perl": ".pl", "pwsh": ".ps1"}

// ParseHostScriptUsers reads -host-script-users: comma-separated Unix
// user names, root when empty.
func ParseHostScriptUsers(value string) ([]string, error) {
	var users []string
	for _, u := range strings.Split(value, ",") {
		if u = strings.TrimSpace(u); u == "" {
			continue
		}
		if !unixLogin.MatchString(u) {
			return nil, fmt.Errorf("-host-script-users: %q is not a user name", u)
		}
		if !slices.Contains(users, u) {
			users = append(users, u)
		}
	}
	if len(users) == 0 {
		users = []string{"root"}
	}
	return users, nil
}

// hostScriptPlan is a checked HostScript, ready to run.
type hostScriptPlan struct {
	spec        agentprotocol.HostScript
	interpreter string // the interpreter's path
	user        *user.User
	dir         string // working directory: the user's home, else /
	timeout     time.Duration
	maxOutput   int
}

// checkHostScript refuses what the agent's options do not allow, before
// anything is written or run.
func (c *Client) checkHostScript(body []byte) (*hostScriptPlan, error) {
	if !c.config.HostScripts {
		return nil, errors.New("Host Scripts are not enabled on this server. Restart the agent with -host-scripts")
	}
	if c.config.Kubernetes || (agentprotocol.Container != "" && agentprotocol.Container != "none") {
		return nil, errors.New("Host Scripts need the agent installed as the system service; in a container they would run inside the agent's container")
	}
	var spec agentprotocol.HostScript
	if len(body) > agentprotocol.HostScriptMaxScript+(1<<20) || json.Unmarshal(body, &spec) != nil {
		return nil, errors.New("Invalid Host Script")
	}
	if !slices.Contains(agentprotocol.HostScriptInterpreters, spec.Interpreter) {
		return nil, fmt.Errorf("%q is not an interpreter Host Scripts run with (%s)", spec.Interpreter, strings.Join(agentprotocol.HostScriptInterpreters, ", "))
	}
	if spec.Script == "" || len(spec.Script) > agentprotocol.HostScriptMaxScript {
		return nil, fmt.Errorf("A Host Script must have 1 to %d bytes", agentprotocol.HostScriptMaxScript)
	}
	want := agentprotocol.HostScriptSHA256(spec.Script)
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(spec.SHA256)), []byte(want)) != 1 {
		return nil, errors.New("The script does not match its SHA-256; nothing was run")
	}
	if !unixLogin.MatchString(spec.RunAs) {
		return nil, errors.New("Name the user the script runs as")
	}
	if !slices.Contains(c.hostScriptUsers(), spec.RunAs) {
		return nil, fmt.Errorf("Host Scripts may not run as %s on this server: it allows only %s. Restart the agent with -host-script-users to change this", spec.RunAs, strings.Join(c.hostScriptUsers(), ", "))
	}
	p := &hostScriptPlan{spec: spec, timeout: time.Duration(agentprotocol.HostScriptDefaultTimeout) * time.Second, maxOutput: agentprotocol.HostScriptDefaultOutput}
	if spec.TimeoutSeconds != 0 {
		if spec.TimeoutSeconds < 1 || spec.TimeoutSeconds > agentprotocol.HostScriptMaxTimeout {
			return nil, fmt.Errorf("A Host Script's timeout is 1 to %d seconds", agentprotocol.HostScriptMaxTimeout)
		}
		p.timeout = time.Duration(spec.TimeoutSeconds) * time.Second
	}
	if spec.MaxOutput != 0 {
		if spec.MaxOutput < agentprotocol.HostScriptMinOutput || spec.MaxOutput > agentprotocol.HostScriptMaxOutput {
			return nil, fmt.Errorf("A Host Script keeps %d to %d bytes of output", agentprotocol.HostScriptMinOutput, agentprotocol.HostScriptMaxOutput)
		}
		p.maxOutput = spec.MaxOutput
	}
	if len(spec.Env) > agentprotocol.HostScriptMaxEnv {
		return nil, fmt.Errorf("A Host Script takes up to %d environment variables", agentprotocol.HostScriptMaxEnv)
	}
	for k, v := range spec.Env {
		// SYSTEMD_ variables would change how systemd-run itself behaves.
		if !hostScriptEnvName.MatchString(k) || strings.HasPrefix(k, "SYSTEMD_") || len(v) > 64<<10 || strings.ContainsRune(v, 0) {
			return nil, fmt.Errorf("Invalid environment variable %q", k)
		}
	}
	path, err := lookInterpreter(spec.Interpreter)
	if err != nil {
		return nil, fmt.Errorf("This server has no %s to run the script with; install it or choose another interpreter", spec.Interpreter)
	}
	p.interpreter = path
	if p.user, err = lookupUser(spec.RunAs); err != nil {
		return nil, fmt.Errorf("There is no user %s on this server", spec.RunAs)
	}
	p.dir = string(filepath.Separator)
	if st, err := os.Stat(p.user.HomeDir); err == nil && st.IsDir() {
		p.dir = p.user.HomeDir
	}
	return p, nil
}

func (c *Client) hostScriptUsers() []string {
	if len(c.config.HostScriptUsers) == 0 {
		return []string{"root"}
	}
	return c.config.HostScriptUsers
}

// hostScriptDir holds scripts while they run: beside the identity, which
// the systemd service may write (its /tmp is private to the agent, so a
// transient unit could not see it).
func (c *Client) hostScriptDir() string {
	return filepath.Join(filepath.Dir(c.config.StateFile), "host-scripts")
}

// hostScript runs a HostScriptTask, writing HostScriptEvent lines to out.
func (c *Client) hostScript(ctx context.Context, task agentprotocol.Task, out io.Writer, header http.Header) error {
	p, err := c.checkHostScript(task.Body)
	if err != nil {
		return err
	}
	file, err := c.writeHostScript(p)
	if err != nil {
		return fmt.Errorf("Could not write the script: %w", err)
	}
	defer os.Remove(file)
	header.Set("Content-Type", "application/x-ndjson")
	stream := newHostScriptStream(out, p.maxOutput)
	defer stream.stop()
	argv := hostScriptArgv(p.spec.Interpreter, p.interpreter, file)
	result := agentprotocol.HostScriptEvent{Event: "exit"}
	started := time.Now()
	var runErr error
	if systemdRun := hostScriptSystemd(); systemdRun != "" {
		result.Runner = "systemd-run"
		runErr = runHostScriptUnit(ctx, systemdRun, task.ID, p, argv, stream, &result)
	} else {
		result.Runner = "direct"
		runErr = runHostScriptDirect(ctx, p, argv, stream, &result)
	}
	result.DurationMs = time.Since(started).Milliseconds()
	if ctx.Err() != nil {
		// The lease was lost or the task's deadline passed: the run was
		// stopped, and nobody is waiting for the answer.
		return errors.New("The Host Script was stopped: the agent lost its task from Core")
	}
	if runErr != nil {
		return runErr
	}
	return stream.finish(result)
}

// writeHostScript writes the script to a private file the run's user may
// read and run, in a directory nobody can list.
func (c *Client) writeHostScript(p *hostScriptPlan) (string, error) {
	dir := c.hostScriptDir()
	if err := os.MkdirAll(dir, 0o711); err != nil {
		return "", err
	}
	// The agent's UMask (0077) would leave it closed to other users.
	if err := os.Chmod(dir, 0o711); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "script-*"+hostScriptSuffix[p.spec.Interpreter])
	if err != nil {
		return "", err
	}
	name := f.Name()
	_, err = f.WriteString(p.spec.Script)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o700)
	}
	if err == nil {
		err = hostScriptOwn(name, p.user)
	}
	if err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

// hostScriptEnv is the environment of a script run directly: a plain
// login-like one, not the agent's, plus the script's variables.
func hostScriptEnv(p *hostScriptPlan) []string {
	env := []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=" + p.user.HomeDir, "USER=" + p.user.Username, "LOGNAME=" + p.user.Username, "LANG=C.UTF-8",
	}
	if v, ok := os.LookupEnv("SYSTEMROOT"); ok { // Windows development needs it to start processes.
		env = append(env, "SYSTEMROOT="+v)
	}
	return append(env, hostScriptVars(p)...)
}

// hostScriptVars is the script's own variables, as NAME=value.
func hostScriptVars(p *hostScriptPlan) []string {
	var vars []string
	for _, k := range slices.Sorted(maps.Keys(p.spec.Env)) {
		vars = append(vars, k+"="+p.spec.Env[k])
	}
	return vars
}

// hostScriptUnitArgs is systemd-run's command line for a script: a
// transient service with its own cgroup, killed whole after the timeout.
// The variables' values come from systemd-run's environment
// (--setenv=NAME), never the command line, which every user can read.
func hostScriptUnitArgs(unit string, p *hostScriptPlan, argv []string) []string {
	args := []string{
		"--unit=" + unit, "--description=WeManageIt Host Script", "--quiet", "--collect", "--pipe", "--wait",
		"--service-type=exec", "--uid=" + p.user.Username,
		// The user's home, which the agent's sandbox may hide from it (so
		// not p.dir); "-": / when there is none.
		"-p", "WorkingDirectory=-~",
		"-p", "RuntimeMaxSec=" + strconv.Itoa(int(p.timeout/time.Second)),
		"-p", "KillMode=control-group", "-p", "TimeoutStopSec=10s", "-p", "SendSIGKILL=yes",
	}
	for _, k := range slices.Sorted(maps.Keys(p.spec.Env)) {
		args = append(args, "--setenv="+k)
	}
	return append(append(args, "--"), argv...)
}

// hostScriptUnit names a run's transient unit.
func hostScriptUnit(taskID string) string {
	clean := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return -1
	}, taskID)
	if len(clean) > 36 {
		clean = clean[:36]
	}
	random := make([]byte, 4)
	_, _ = rand.Read(random)
	return "wemanageit-host-script-" + clean + "-" + hex.EncodeToString(random)
}

// systemctlStop stops a transient unit; tests replace it.
var systemctlStop = func(unit string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "systemctl", "stop", unit).Run()
}

func runHostScriptUnit(ctx context.Context, systemdRun, taskID string, p *hostScriptPlan, argv []string, out io.Writer, result *agentprotocol.HostScriptEvent) error {
	unit := hostScriptUnit(taskID)
	// systemd stops the unit at RuntimeMaxSec; the agent's own limit is a
	// backstop, a little later.
	runCtx, cancel := context.WithTimeout(ctx, p.timeout+30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, systemdRun, hostScriptUnitArgs(unit, p, argv)...)
	platform.IsolateCommand(cmd)
	kill := cmd.Cancel
	cmd.Cancel = func() error {
		// Stopping systemd-run alone would leave the unit running.
		_ = systemctlStop(unit)
		return kill()
	}
	cmd.Env = append(os.Environ(), hostScriptVars(p)...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 10 * time.Second
	started := time.Now()
	err := cmd.Run()
	if ctx.Err() == nil && (runCtx.Err() != nil || time.Since(started) >= p.timeout) && err != nil {
		result.TimedOut = true
	}
	return exitResult(err, result)
}

func runHostScriptDirect(ctx context.Context, p *hostScriptPlan, argv []string, out io.Writer, result *agentprotocol.HostScriptEvent) error {
	runCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	platform.IsolateCommand(cmd)
	if err := hostScriptCredential(cmd, p.user); err != nil {
		return err
	}
	cmd.Dir = p.dir
	cmd.Env = hostScriptEnv(p)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	if ctx.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		result.TimedOut = true
	}
	return exitResult(err, result)
}

// exitResult records how the script ended; only a script that could not
// start at all is an error.
func exitResult(err error, result *agentprotocol.HostScriptEvent) error {
	var exit *exec.ExitError
	switch {
	case err == nil:
		result.ExitCode = 0
	case errors.As(err, &exit):
		result.ExitCode = exit.ExitCode()
	case result.TimedOut || errors.Is(err, exec.ErrWaitDelay):
		result.ExitCode = -1
	default:
		return fmt.Errorf("Could not start the script: %w", err)
	}
	if result.TimedOut {
		result.ExitCode = -1
	}
	return nil
}

// hostScriptStream writes a script's output as "output" events, a few
// times a second, until maxOutput bytes have been sent, and keeps the last
// maxOutput bytes for the "exit" event.
type hostScriptStream struct {
	mu        sync.Mutex
	out       io.Writer
	max       int
	pending   []byte
	sent      int
	total     int64
	tail      []byte
	truncated bool
	err       error
	done      chan struct{}
	stopOnce  sync.Once
}

// hostScriptFlush is how often buffered output is sent.
var hostScriptFlush = 300 * time.Millisecond

func newHostScriptStream(out io.Writer, max int) *hostScriptStream {
	s := &hostScriptStream{out: out, max: max, done: make(chan struct{})}
	go func() {
		t := time.NewTicker(hostScriptFlush)
		defer t.Stop()
		for {
			select {
			case <-s.done:
				return
			case <-t.C:
				s.mu.Lock()
				s.flush()
				s.mu.Unlock()
			}
		}
	}()
	return s
}

func (s *hostScriptStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total += int64(len(p))
	s.tail = append(s.tail, p...)
	if len(s.tail) > 2*s.max {
		s.tail = append(s.tail[:0:0], s.tail[len(s.tail)-s.max:]...)
	}
	if s.truncated {
		return len(p), nil
	}
	room := s.max - s.sent - len(s.pending)
	if len(p) > room {
		s.pending = append(s.pending, p[:room]...)
		s.flush()
		s.truncated = true
		s.event(agentprotocol.HostScriptEvent{Event: "truncated"})
		return len(p), nil
	}
	s.pending = append(s.pending, p...)
	if len(s.pending) >= 32<<10 {
		s.flush()
	}
	// A failed send to Core does not stop the script; the lease decides.
	return len(p), nil
}

// flush sends pending output; s.mu is held.
func (s *hostScriptStream) flush() {
	if len(s.pending) == 0 {
		return
	}
	for len(s.pending) > 0 {
		n := min(len(s.pending), 32<<10)
		s.event(agentprotocol.HostScriptEvent{Event: "output", Output: s.pending[:n]})
		s.sent += n
		s.pending = s.pending[n:]
	}
	s.pending = nil
}

// event writes one line; s.mu is held.
func (s *hostScriptStream) event(e agentprotocol.HostScriptEvent) {
	b, err := json.Marshal(e)
	if err == nil {
		_, err = s.out.Write(append(b, '\n'))
	}
	if err != nil && s.err == nil {
		s.err = err
	}
}

func (s *hostScriptStream) stop() {
	s.stopOnce.Do(func() { close(s.done) })
}

// finish sends what is pending and the "exit" event.
func (s *hostScriptStream) finish(result agentprotocol.HostScriptEvent) error {
	s.stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flush()
	result.Bytes = s.total
	if s.truncated {
		result.Truncated = true
		result.Tail = s.tail
		if len(result.Tail) > s.max {
			result.Tail = result.Tail[len(result.Tail)-s.max:]
		}
	}
	s.event(result)
	return s.err
}
