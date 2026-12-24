package stacks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

// Stack commands: each lifecycle action of a Stack of host files with a
// working directory (a project taken over in place, such as mailcow) runs
// either WeManageIt's own Compose behaviour (the default) or a command of
// the person's choosing in that directory, such as ./update.sh --force.
//
// The command is stored with the Stack and copied into the execution when
// it is queued; nothing in a run request names it. It runs without a
// shell: the first word is the program, the rest its arguments, so no
// other Stack field is ever interpolated into it. It runs as the agent's
// user, in the working directory the Server allows with WMI_STACK_DIRS,
// with stdin closed and a timeout.

// StackCommand is how one action runs.
type StackCommand struct {
	// Mode is "compose" (or empty: WeManageIt's Compose behaviour) or
	// "script" (Command in the working directory).
	Mode string `json:"mode"`
	// Command is the program and its arguments, split like a shell splits
	// words (quotes group, backslash escapes) but never run by a shell.
	Command string `json:"command,omitempty"`
	// Env is the command's own environment. A value may be a bao://
	// reference, resolved when the run is queued and redacted from output.
	Env map[string]string `json:"env,omitempty"`
	// TimeoutSeconds stops the command after this long (30 minutes when 0).
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
}

// CommandActions are the actions a Stack command can replace: Deploy
// (deploy), Update (Pull and Redeploy, automatic image updates), Pull
// (Pull Images), Stop and Down.
var CommandActions = []string{"deploy", "update", "pull", "stop", "down"}

const (
	defaultCommandTimeout = 30 * 60
	maxCommandTimeout     = 4 * 60 * 60
	minCommandTimeout     = 10
)

// script reports the Stack command key runs as, when it is a script.
func (c Configuration) script(key string) (StackCommand, bool) {
	if key == "" || c.Commands == nil {
		return StackCommand{}, false
	}
	sc, ok := c.Commands[key]
	return sc, ok && sc.Mode == "script"
}

// HasScripts reports whether any action runs a script.
func (c Configuration) HasScripts() bool {
	for _, key := range CommandActions {
		if _, ok := c.script(key); ok {
			return true
		}
	}
	return false
}

// commandKey is the Stack command an execution runs as: deploy, update
// (a deploy that pulls first), pull, stop or down. A run for chosen
// services, a deploy from the images on the Server (Recreate, rollbacks)
// and every other action use Compose.
func commandKey(action string, o *ExecutionOptions) string {
	if o == nil || len(o.Services) > 0 {
		return ""
	}
	switch action {
	case "deploy":
		if o.Local {
			return ""
		}
		if o.Pull {
			return "update"
		}
		return "deploy"
	case "pull", "stop", "down":
		return action
	}
	return ""
}

// scriptFor is the Stack command an execution runs, when Core chose one
// for it (Run) and it is the command for its action: steps a deploy runs
// inside (the vulnerability gate's pull, the freshness pull) use Compose.
func scriptFor(in execution) (StackCommand, bool) {
	if in.Options == nil || in.Options.Run == "" || commandKey(in.Action, in.Options) != in.Options.Run {
		return StackCommand{}, false
	}
	return in.Options.Configuration.script(in.Options.Run)
}

var commandEnvRefused = []string{"LD_", "DYLD_", "BASH_FUNC_", "PYTHON", "PERL5", "PERLLIB", "MALLOC_", "GLIBC_", "SYSTEMD_"}

// validCommandEnv reports a variable a Stack command may be given: one a
// Compose variable may be, and none that makes a loader or interpreter run
// code before the command.
func validCommandEnv(name string) bool {
	if !validVariable(name) {
		return false
	}
	upper := strings.ToUpper(name)
	for _, p := range commandEnvRefused {
		if strings.HasPrefix(upper, p) {
			return false
		}
	}
	// A helper a program asks for a password (SSH_ASKPASS, GIT_ASKPASS,
	// SUDO_ASKPASS) is a program it runs.
	if strings.HasSuffix(upper, "_ASKPASS") {
		return false
	}
	switch upper {
	case "GCONV_PATH", "PS4", "PROMPT_COMMAND", "CDPATH", "LOCPATH", "NLSPATH", "HOSTALIASES", "RES_OPTIONS", "LOCALDOMAIN",
		"BASH_ENV", "ENV", "NODE_OPTIONS", "RUBYOPT", "RUBYLIB", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS":
		return false
	}
	return true
}

// validateCommands checks a Configuration's Stack commands.
func validateCommands(c Configuration) error {
	if len(c.Commands) == 0 {
		return nil
	}
	for key, sc := range c.Commands {
		if !slices.Contains(CommandActions, key) {
			return fmt.Errorf("Unknown Stack command %q; use %s", key, strings.Join(CommandActions, ", "))
		}
		switch sc.Mode {
		case "", "compose":
			// A command kept for switching back is bounded like a script.
		case "script":
			if c.Source != "host" || c.WorkingDirectory == "" {
				return errors.New("Commands other than Compose need a Stack of host files with a working directory, such as a project taken over in place")
			}
			if strings.TrimSpace(sc.Command) == "" {
				return fmt.Errorf("Enter the command %s runs", Title(key))
			}
		default:
			return errors.New("A Stack command is Compose or Script")
		}
		if len(sc.Command) > 1024 || strings.ContainsAny(sc.Command, "\x00\r\n") {
			return errors.New("A command is one line of up to 1024 characters")
		}
		if sc.Command != "" {
			argv, err := SplitCommand(sc.Command)
			if err != nil {
				return err
			}
			if err := checkProgram(argv[0]); err != nil {
				return err
			}
			if err := checkWords(argv); err != nil {
				return err
			}
		}
		if len(sc.Env) > 32 {
			return errors.New("A command takes up to 32 environment variables")
		}
		for k, v := range sc.Env {
			if !validCommandEnv(k) {
				return fmt.Errorf("A command may not set %s: it is reserved or changes how programs load", k)
			}
			if len(v) > 16384 || strings.ContainsRune(v, 0) {
				return fmt.Errorf("The value of %s is too long or not text", k)
			}
			if secretref.Is(v) {
				if _, err := secretref.Parse(strings.TrimSpace(v)); err != nil {
					return fmt.Errorf("%s: %v", k, err)
				}
			}
		}
		if sc.TimeoutSeconds != 0 && (sc.TimeoutSeconds < minCommandTimeout || sc.TimeoutSeconds > maxCommandTimeout) {
			return fmt.Errorf("A command's timeout is %d to %d seconds", minCommandTimeout, maxCommandTimeout)
		}
	}
	return nil
}

// Title is an action's name as the page shows it.
func Title(key string) string {
	if key == "" {
		return ""
	}
	return strings.ToUpper(key[:1]) + key[1:]
}

// SplitCommand splits a command line into words: blanks separate words,
// single quotes keep everything literally, double quotes group words and
// a backslash escapes the next character outside single quotes. Nothing
// else is special: no variables, globs, pipes, redirects or && run.
func SplitCommand(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord, quote, escaped := false, rune(0), false
	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\\':
			escaped, inWord = true, true
		case quote == '"':
			if r == '"' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if escaped || quote != 0 {
		return nil, errors.New("The command has an unfinished quote or a trailing backslash")
	}
	if inWord {
		words = append(words, cur.String())
	}
	if len(words) == 0 {
		return nil, errors.New("Enter a command")
	}
	if len(words) > 64 {
		return nil, errors.New("A command has at most 64 words")
	}
	return words, nil
}

// shellOperator is a word a shell would treat as an operator. Commands run
// without a shell, where it would only be an odd argument, so it is refused
// with a pointer to a script instead.
var shellOperator = regexp.MustCompile(`^(\||\|\||&&|;|&|>|>>|<|2>|2>&1)$`)

// checkProgram checks a command's program: a path below the working
// directory such as ./update.sh, an absolute path, or a name found on the
// agent's PATH such as make.
func checkProgram(p string) error {
	if p == "" || strings.ContainsAny(p, "\\$`") {
		return errors.New("Name the program the command runs, such as ./update.sh or make")
	}
	if strings.HasPrefix(p, "/") {
		if path.Clean(p) != p {
			return errors.New("Use a clean absolute path for the program")
		}
		return nil
	}
	if strings.Contains(p, "/") {
		clean := path.Clean(p)
		if clean == ".." || strings.HasPrefix(clean, "../") {
			return errors.New("A relative program stays inside the working directory")
		}
	}
	return nil
}

// checkWords refuses shell operators, which would not do what they look
// like without a shell.
func checkWords(argv []string) error {
	for _, w := range argv[1:] {
		if shellOperator.MatchString(w) {
			return fmt.Errorf("Commands run without a shell, so %q would only be passed as an argument. Put several steps in a script and run that", w)
		}
	}
	return nil
}

// scriptSecrets are the resolved values of a command's bao:// references,
// for redaction.
func scriptSecrets(sc StackCommand, resolved map[string]string) []string {
	out := []string{}
	for k, v := range sc.Env {
		if secretref.Is(v) && resolved[k] != "" {
			out = append(out, resolved[k])
		}
	}
	return out
}

// resolveCommandEnv is a command's environment with bao:// references
// resolved.
func (m *Module) resolveCommandEnv(ctx context.Context, sc StackCommand) (map[string]string, error) {
	out := map[string]string{}
	refs := []string{}
	for k, v := range sc.Env {
		if secretref.Is(v) {
			refs = append(refs, strings.TrimSpace(v))
			continue
		}
		out[k] = v
	}
	if len(refs) == 0 {
		return out, nil
	}
	if err := sharedvalues.Handover(sharedvalues.Settled(ctx), refs...); err != nil {
		return nil, err
	}
	resolved, err := secretref.Resolve(ctx, m.DB, m.Vault, refs)
	if err != nil {
		return nil, err
	}
	for k, v := range sc.Env {
		if secretref.Is(v) {
			out[k] = resolved[strings.TrimSpace(v)]
		}
	}
	return out, nil
}

// commandRun is a checked Stack command, ready to run.
type commandRun struct {
	Key     string
	Argv    []string
	Dir     string
	Env     []string
	Timeout time.Duration
}

// planCommand checks a Stack command for a run in the allowed working
// directory and builds its process: argv, directory and environment (the
// agent's PATH and HOME, the Docker socket, the command's variables).
func planCommand(key string, sc StackCommand, workingDirectory string, allowed []string, endpoint string, env map[string]string) (commandRun, error) {
	argv, err := SplitCommand(sc.Command)
	if err != nil {
		return commandRun{}, err
	}
	if err := checkProgram(argv[0]); err != nil {
		return commandRun{}, err
	}
	if err := checkWords(argv); err != nil {
		return commandRun{}, err
	}
	dir, err := allowedHostDirectory(workingDirectory, allowed)
	if err != nil {
		return commandRun{}, err
	}
	if strings.Contains(argv[0], "/") && !strings.HasPrefix(argv[0], "/") {
		argv[0] = filepath.Join(dir, filepath.FromSlash(argv[0]))
	}
	timeout := time.Duration(sc.TimeoutSeconds) * time.Second
	if timeout == 0 {
		timeout = defaultCommandTimeout * time.Second
	}
	vars := []string{"PATH=" + commandPath(), "LANG=C.UTF-8", "DOCKER_HOST=" + endpoint, "WMI_STACK_ACTION=" + key}
	if home := os.Getenv("HOME"); home != "" {
		vars = append(vars, "HOME="+home)
	}
	if runtime.GOOS == "windows" {
		for _, k := range []string{"SystemRoot", "ComSpec", "TEMP", "TMP"} {
			if v := os.Getenv(k); v != "" {
				vars = append(vars, k+"="+v)
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(env)) {
		if !validCommandEnv(k) {
			return commandRun{}, fmt.Errorf("A command may not set %s", k)
		}
		vars = append(vars, k+"="+env[k])
	}
	return commandRun{Key: key, Argv: argv, Dir: dir, Env: vars, Timeout: timeout}, nil
}

// commandPath is the agent's PATH with the usual system directories, so
// a script finds docker, git and make as a login shell would.
func commandPath() string {
	p := os.Getenv("PATH")
	if runtime.GOOS == "windows" {
		return p
	}
	for _, d := range []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
		if !slices.Contains(filepath.SplitList(p), d) {
			if p != "" {
				p += ":"
			}
			p += d
		}
	}
	return p
}

// promptTail recognises output that ends asking a question.
var promptTail = regexp.MustCompile(`(?i)(\[y/n\]|\(y/n\)|\[yes/no\]|\(yes/no\)|y/n|press any key|press enter|continue\?|\?|:)\s*$`)

// tailWriter keeps the last bytes written.
type tailWriter struct {
	mu   sync.Mutex
	out  io.Writer
	tail []byte
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.tail = append(t.tail, p...)
	if len(t.tail) > 1024 {
		t.tail = append([]byte{}, t.tail[len(t.tail)-512:]...)
	}
	t.mu.Unlock()
	return t.out.Write(p)
}

func (t *tailWriter) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.TrimRight(t.tail, " \t\r\n"))
}

// runCommand runs a checked Stack command: stdin closed (a read gets end
// of file at once), output to out, stopped with everything it started at
// its timeout or when ctx ends (cancel, lost lease).
func (m *Module) runCommand(ctx context.Context, run commandRun, out io.Writer) error {
	command := m.command
	if command == nil {
		command = exec.CommandContext
	}
	runCtx, cancel := context.WithTimeout(ctx, run.Timeout)
	defer cancel()
	tail := &tailWriter{out: out}
	cmd := command(runCtx, run.Argv[0], run.Argv[1:]...)
	platform.IsolateCommand(cmd)
	cmd.Dir, cmd.Env = run.Dir, run.Env
	cmd.Stdin = nil
	cmd.Stdout, cmd.Stderr = tail, tail
	cmd.WaitDelay = 10 * time.Second
	started := time.Now()
	err := cmd.Run()
	took := time.Since(started).Round(time.Second)
	if ctx.Err() != nil {
		return fmt.Errorf("The %s command was stopped after %s. What it started may be half done; check the Stack before running it again", run.Key, took)
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("The %s command did not finish within %s and was stopped, with everything it started. Raise its timeout if it needs longer", run.Key, run.Timeout)
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		fmt.Fprintf(out, "The %s command finished after %s (exit code 0).\n", run.Key, took)
		return nil
	case errors.As(err, &exit):
		code := exit.ExitCode()
		if promptTail.MatchString(tail.last()) {
			return fmt.Errorf("The %s command exited with code %d after %s. It seems to have asked a question, and commands here get no input: add its non-interactive flag (such as --force or --yes) to the command", run.Key, code, took)
		}
		return fmt.Errorf("The %s command exited with code %d after %s", run.Key, code, took)
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("The program %s was not found on the Server", run.Argv[0])
	case errors.Is(err, os.ErrPermission):
		return fmt.Errorf("The program %s may not be run: make it executable (chmod +x) or run it with its interpreter, such as bash %s", run.Argv[0], filepath.Base(run.Argv[0]))
	}
	return fmt.Errorf("Could not run the %s command: %w", run.Key, err)
}

var errCommandRestricted = errors.New("This Server restricts what Stacks may run, and a command could do anything, so Stack commands are refused here. Set the action back to Compose (Default)")

// runScript runs an execution's Stack command on this host: the Docker
// host the Stack runs on (the agent, or Core's local engine).
func (m *Module) runScript(ctx context.Context, in execution, sc StackCommand, dockerConfig []byte, out io.Writer) error {
	c := in.Options.Configuration
	if in.Environment.Security.Any() {
		return errCommandRestricted
	}
	if c.Source != "host" || c.WorkingDirectory == "" {
		return errors.New("Commands other than Compose need a Stack of host files with a working directory")
	}
	env := maps.Clone(in.Options.CommandEnv)
	if env == nil {
		env = map[string]string{}
	}
	run, err := planCommand(in.Options.Run, sc, c.WorkingDirectory, m.RunDirs(c.WorkingDirectory), in.Environment.Endpoint, env)
	if err != nil {
		return err
	}
	// Registry credentials for this run, as Compose gets them.
	if len(dockerConfig) > 0 {
		dir, err := os.MkdirTemp("", "wmi-command-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err := os.WriteFile(filepath.Join(dir, "config.json"), dockerConfig, 0o600); err != nil {
			return err
		}
		run.Env = append(run.Env, "DOCKER_CONFIG="+dir)
	}
	keys := slices.Sorted(maps.Keys(env))
	fmt.Fprintf(out, "Running the %s command for %s in %s: %s\n", run.Key, in.Name, run.Dir, sc.Command)
	if len(keys) > 0 {
		fmt.Fprintf(out, "With the variables %s.\n", strings.Join(keys, ", "))
	}
	fmt.Fprintf(out, "It runs without input and stops after %s.\n", run.Timeout)
	return m.runCommand(ctx, run, out)
}

// sameCommands reports whether two Stacks' commands are the same.
func sameCommands(a, b map[string]StackCommand) bool {
	norm := func(m map[string]StackCommand) map[string]StackCommand {
		out := map[string]StackCommand{}
		for k, v := range m {
			if v.Mode == "compose" {
				v.Mode = ""
			}
			if len(v.Env) == 0 {
				v.Env = nil
			}
			if v.Mode != "" || v.Command != "" || v.TimeoutSeconds != 0 || v.Env != nil {
				out[k] = v
			}
		}
		return out
	}
	x, y := norm(a), norm(b)
	if len(x) != len(y) {
		return false
	}
	for k, v := range x {
		w, ok := y[k]
		if !ok || v.Mode != w.Mode || v.Command != w.Command || v.TimeoutSeconds != w.TimeoutSeconds || !maps.Equal(v.Env, w.Env) {
			return false
		}
	}
	return true
}

// errCommandAdmin is the refusal for someone who may not set commands.
var errCommandAdmin = errors.New("Stack commands run programs on the Server, so only instance administrators acting as themselves, who may manage the Server and deploy the Stack, may change them (as for Scripts that run on Server hosts)")

// mayChangeCommands is who may set or change a Stack's commands: what
// Scripts on Server hosts need (an instance administrator acting as
// themselves, not raised by a workspace role, a right or a delegation, who
// may write to the Server) and the Stack's deploy permission (execute on
// the Stack; for a new Stack, the Server's write covers it).
func mayChangeCommands(r *http.Request, environmentID, stackID string) error {
	u := platform.CurrentUser(r)
	if _, delegated := platform.DelegationFrom(r.Context()); delegated || u.Role != "admin" {
		return errCommandAdmin
	}
	if !platform.Reaching(r, "write")("server", environmentID) {
		return errCommandAdmin
	}
	if stackID != "" && !platform.Reaching(r, "execute")("stack", stackID) {
		return errCommandAdmin
	}
	return nil
}

// samePlace reports whether two configurations run a Stack command in the
// same place: a relative command such as ./update.sh is found in the
// working directory, so changing it, the source or the Stack's files on the
// Server changes which program runs.
func samePlace(a, b Configuration) bool {
	return a.Source == b.Source && a.WorkingDirectory == b.WorkingDirectory && slices.Equal(a.HostFiles, b.HostFiles) && slices.Equal(a.HostEnvFiles, b.HostEnvFiles)
}

// MayChangeCommands is mayChangeCommands for other modules: moving a Stack
// with scripts to another Server sets where its commands run.
func MayChangeCommands(r *http.Request, environmentID, stackID string) error {
	return mayChangeCommands(r, environmentID, stackID)
}

// auditCommandPlace is what the audit trail keeps of a Stack's commands and
// where they run.
func auditCommandPlace(c Configuration) map[string]any {
	hostFiles, hostEnvFiles := c.HostFiles, c.HostEnvFiles
	if hostFiles == nil {
		hostFiles = []string{}
	}
	if hostEnvFiles == nil {
		hostEnvFiles = []string{}
	}
	return map[string]any{"commands": auditCommands(c.Commands), "source": c.Source, "workingDirectory": c.WorkingDirectory, "hostFiles": hostFiles, "hostEnvFiles": hostEnvFiles}
}

// auditCommands is what the audit trail keeps of a Stack's commands: each
// action's mode, command line, timeout and variable names (not values).
func auditCommands(c map[string]StackCommand) map[string]any {
	out := map[string]any{}
	for _, k := range CommandActions {
		sc, ok := c[k]
		if !ok || (sc.Mode != "script" && sc.Command == "") {
			continue
		}
		mode := sc.Mode
		if mode == "" {
			mode = "compose"
		}
		out[k] = map[string]any{"mode": mode, "command": sc.Command, "timeoutSeconds": sc.TimeoutSeconds, "variables": slices.Sorted(maps.Keys(sc.Env))}
	}
	return out
}
