package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestHostScriptHelper is the "interpreter" the tests run scripts with:
// it reads the script file and follows its lines.
func TestHostScriptHelper(t *testing.T) {
	if os.Getenv("WMI_HOST_SCRIPT_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		os.Exit(90)
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "echo":
			fmt.Println(strings.Join(f[1:], " "))
		case "env":
			fmt.Println(f[1] + "=" + os.Getenv(f[1]))
		case "pwd":
			wd, _ := os.Getwd()
			fmt.Println(wd)
		case "spam": // spam N CHAR
			n, _ := strconv.Atoi(f[1])
			os.Stdout.Write(bytes.Repeat([]byte(f[2]), n))
		case "sleep":
			n, _ := strconv.Atoi(f[1])
			time.Sleep(time.Duration(n) * time.Second)
		case "exit":
			n, _ := strconv.Atoi(f[1])
			os.Exit(n)
		}
	}
	os.Exit(0)
}

// hostScriptClient is a client with Host Scripts on, whose sh is the
// helper above, without systemd, and whose users all are the test's user.
func hostScriptClient(t *testing.T) *Client {
	t.Helper()
	saved := []any{lookInterpreter, lookupUser, hostScriptSystemd, hostScriptArgv, hostScriptFlush}
	t.Cleanup(func() {
		lookInterpreter = saved[0].(func(string) (string, error))
		lookupUser = saved[1].(func(string) (*user.User, error))
		hostScriptSystemd = saved[2].(func() string)
		hostScriptArgv = saved[3].(func(string, string, string) []string)
		hostScriptFlush = saved[4].(time.Duration)
	})
	lookInterpreter = func(name string) (string, error) {
		if name == "sh" || name == "bash" {
			return os.Args[0], nil
		}
		return "", exec.ErrNotFound
	}
	me, err := user.Current()
	if err != nil {
		t.Skip("no current user")
	}
	home := t.TempDir()
	lookupUser = func(name string) (*user.User, error) {
		if name != "root" && name != "deploy" {
			return nil, errors.New("unknown user")
		}
		u := *me
		u.Username, u.HomeDir = name, home
		return &u, nil
	}
	hostScriptSystemd = func() string { return "" }
	hostScriptArgv = func(_, path, file string) []string {
		return []string{path, "-test.run=^TestHostScriptHelper$", "--", file}
	}
	hostScriptFlush = 20 * time.Millisecond
	return hostScriptWith(Config{HostScripts: true, HostScriptUsers: []string{"root", "deploy"}, StateFile: filepath.Join(t.TempDir(), "identity.json")})
}

// hostScriptWith is a client with config whose task key is pinned.
func hostScriptWith(config Config) *Client {
	c := &Client{config: config}
	c.identity.TaskKey = "pinned"
	return c
}

func hostScriptTask(t *testing.T, s agentprotocol.HostScript) agentprotocol.Task {
	t.Helper()
	if s.Interpreter == "" {
		s.Interpreter = "sh"
	}
	if s.RunAs == "" {
		s.RunAs = "root"
	}
	if s.SHA256 == "" {
		s.SHA256 = agentprotocol.HostScriptSHA256(s.Script)
	}
	if s.Env == nil {
		s.Env = map[string]string{}
	}
	s.Env["WMI_HOST_SCRIPT_HELPER"] = "1"
	body, _ := json.Marshal(s)
	return agentprotocol.Task{ID: "task-1", Kind: agentprotocol.HostScriptTask, Body: body}
}

// runHostScript runs a script and returns its events.
func runHostScript(t *testing.T, c *Client, s agentprotocol.HostScript) ([]agentprotocol.HostScriptEvent, error) {
	t.Helper()
	var out bytes.Buffer
	header := http.Header{}
	err := c.hostScript(context.Background(), hostScriptTask(t, s), &out, header)
	var events []agentprotocol.HostScriptEvent
	sc := bufio.NewScanner(&out)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var e agentprotocol.HostScriptEvent
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			t.Fatalf("not an event: %q", sc.Text())
		}
		events = append(events, e)
	}
	if err == nil && header.Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("content type %q", header.Get("Content-Type"))
	}
	return events, err
}

func output(events []agentprotocol.HostScriptEvent) string {
	var b strings.Builder
	for _, e := range events {
		if e.Event == "output" {
			b.Write(e.Output)
		}
	}
	return b.String()
}

// TestHostScriptRefusals: nothing runs unless the agent allows it.
func TestHostScriptRefusals(t *testing.T) {
	c := hostScriptClient(t)
	ok := agentprotocol.HostScript{Script: "echo hi\n"}
	cases := []struct {
		name string
		set  func(*Client, *agentprotocol.HostScript)
		want string
	}{
		{"without -host-scripts", func(c *Client, _ *agentprotocol.HostScript) { c.config.HostScripts = false }, "Restart the agent with -host-scripts"},
		{"user not allowed", func(_ *Client, s *agentprotocol.HostScript) { s.RunAs = "postgres" }, "may not run as postgres"},
		{"default users are root only", func(c *Client, s *agentprotocol.HostScript) { c.config.HostScriptUsers = nil; s.RunAs = "deploy" }, "allows only root"},
		{"hash mismatch", func(_ *Client, s *agentprotocol.HostScript) {
			s.SHA256 = agentprotocol.HostScriptSHA256("echo hi\n")
			s.Script = "echo bye\n"
		}, "does not match its SHA-256"},
		{"unknown interpreter", func(_ *Client, s *agentprotocol.HostScript) { s.Interpreter = "ruby" }, "not an interpreter"},
		{"interpreter not installed", func(_ *Client, s *agentprotocol.HostScript) { s.Interpreter = "perl" }, "no perl"},
		{"timeout too long", func(_ *Client, s *agentprotocol.HostScript) { s.TimeoutSeconds = 86401 }, "timeout"},
		{"bad variable", func(_ *Client, s *agentprotocol.HostScript) { s.Env = map[string]string{"A-B": "x"} }, "environment variable"},
		{"empty script", func(_ *Client, s *agentprotocol.HostScript) { s.Script = "" }, "1 to"},
		{"in a container", func(*Client, *agentprotocol.HostScript) { agentprotocol.Container = "abc" }, "system service"},
		{"in a container the engine did not name", func(c *Client, _ *agentprotocol.HostScript) { c.inContainer = true }, "system service"},
		{"no task key pinned", func(c *Client, _ *agentprotocol.HostScript) { c.identity.TaskKey = "" }, "no task key pinned"},
	}
	// Variables that load code before the script, in systemd-run or the
	// interpreter, are refused.
	for _, name := range []string{"LD_PRELOAD", "LD_AUDIT", "LD_LIBRARY_PATH", "ld_preload", "GCONV_PATH", "BASH_ENV", "ENV", "IFS", "SHELLOPTS", "PYTHONSTARTUP", "PYTHONPATH", "PERL5OPT", "PERL5LIB", "SYSTEMD_PAGER", "DYLD_INSERT_LIBRARIES", "BASH_FUNC_x"} {
		cases = append(cases, struct {
			name string
			set  func(*Client, *agentprotocol.HostScript)
			want string
		}{"variable " + name, func(_ *Client, s *agentprotocol.HostScript) { s.Env = map[string]string{name: "/dev/shm/x.so"} }, "may not set"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			saved := agentprotocol.Container
			defer func() { agentprotocol.Container = saved }()
			cc := hostScriptWith(c.config)
			s := ok
			tc.set(cc, &s)
			events, err := runHostScript(t, cc, s)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
			if len(events) != 0 {
				t.Fatalf("ran: %+v", events)
			}
		})
	}
	// Nothing was left behind.
	if left, _ := os.ReadDir(c.hostScriptDir()); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

// TestHostScriptRun: output streams, the exit code and the environment
// come back, and the script file is removed.
func TestHostScriptRun(t *testing.T) {
	c := hostScriptClient(t)
	events, err := runHostScript(t, c, agentprotocol.HostScript{Script: "echo hello\nenv GREETING\npwd\nexit 3\n", RunAs: "deploy", Env: map[string]string{"GREETING": "hi there"}})
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Event != "exit" || last.ExitCode != 3 || last.TimedOut || last.Truncated || last.Runner != "direct" {
		t.Fatalf("exit %+v", last)
	}
	got := output(events)
	home, _ := lookupUser("deploy")
	if !strings.Contains(got, "hello\n") || !strings.Contains(got, "GREETING=hi there\n") || !strings.Contains(got, home.HomeDir) {
		t.Fatalf("output %q", got)
	}
	if last.Bytes != int64(len(got)) {
		t.Fatalf("bytes %d, output %d", last.Bytes, len(got))
	}
	if left, _ := os.ReadDir(c.hostScriptDir()); len(left) != 0 {
		t.Fatalf("script left: %v", left)
	}
	events, err = runHostScript(t, c, agentprotocol.HostScript{Script: "echo ok\n"})
	if err != nil || events[len(events)-1].ExitCode != 0 {
		t.Fatalf("exit 0: %v %+v", err, events)
	}
}

// TestHostScriptTruncation: past MaxOutput, output stops streaming and
// the exit event carries the last MaxOutput bytes.
func TestHostScriptTruncation(t *testing.T) {
	c := hostScriptClient(t)
	events, err := runHostScript(t, c, agentprotocol.HostScript{Script: "spam 3000 a\nspam 1000 b\necho\n", MaxOutput: 2048})
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	streamed := output(events)
	if len(streamed) != 2048 || streamed != strings.Repeat("a", 2048) {
		t.Fatalf("streamed %d bytes", len(streamed))
	}
	truncated := 0
	for _, e := range events {
		if e.Event == "truncated" {
			truncated++
		}
	}
	if truncated != 1 || !last.Truncated || len(last.Tail) != 2048 || !strings.HasSuffix(string(last.Tail), strings.Repeat("b", 1000)+"\n") || last.Bytes != 4001 {
		t.Fatalf("exit %d truncated events, %+v (tail %d)", truncated, last.Truncated, len(last.Tail))
	}
	// Out of range.
	if _, err = runHostScript(t, c, agentprotocol.HostScript{Script: "echo\n", MaxOutput: 100}); err == nil {
		t.Fatal("tiny MaxOutput accepted")
	}
}

// TestHostScriptTimeout: a script past its timeout is killed and reported
// as timed out; a lost lease (a cancelled context) stops it with an error.
func TestHostScriptTimeout(t *testing.T) {
	c := hostScriptClient(t)
	started := time.Now()
	// The timeout counts from when the interpreter is started, so "start"
	// is printed only if the shell gets that far in time: on a loaded
	// machine starting it can take several seconds (3 was not always
	// enough under the race detector on a shared runner), hence 8.
	events, err := runHostScript(t, c, agentprotocol.HostScript{Script: "echo start\nsleep 60\necho never\n", TimeoutSeconds: 8})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 30*time.Second {
		t.Fatalf("took %s", time.Since(started))
	}
	last := events[len(events)-1]
	if !last.TimedOut || last.ExitCode != -1 || strings.Contains(output(events), "never") || !strings.Contains(output(events), "start") {
		t.Fatalf("exit %+v output %q", last, output(events))
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(500*time.Millisecond, cancel)
	var out bytes.Buffer
	started = time.Now()
	err = c.hostScript(ctx, hostScriptTask(t, agentprotocol.HostScript{Script: "sleep 30\n", TimeoutSeconds: 60}), &out, http.Header{})
	if err == nil || !strings.Contains(err.Error(), "stopped") || time.Since(started) > 20*time.Second {
		t.Fatalf("lost lease: %v after %s", err, time.Since(started))
	}
}

// TestHostScriptUnitArgs: under systemd the script runs in a transient
// unit as the user, with the timeout as RuntimeMaxSec and variables only
// by name.
func TestHostScriptUnitArgs(t *testing.T) {
	p := &hostScriptPlan{spec: agentprotocol.HostScript{Env: map[string]string{"TOKEN": "secret", "A": "1"}}, user: &user.User{Username: "deploy"}, dir: "/home/deploy", timeout: 90 * time.Second}
	unit := hostScriptUnit("0b6e…/id with spaces")
	if !strings.HasPrefix(unit, "wemanageit-host-script-0b6eidwithspaces-") {
		t.Fatalf("unit %q", unit)
	}
	args := strings.Join(hostScriptUnitArgs(unit, p, []string{"/usr/bin/bash", "/var/lib/wemanageit-agent/host-scripts/script-1.bash"}, "/var/lib/wemanageit-agent/host-scripts/env-1"), " ")
	for _, want := range []string{"--unit=" + unit, "--pipe", "--wait", "--collect", "--uid=deploy", "-p WorkingDirectory=-~", "-p RuntimeMaxSec=90", "-p KillMode=control-group", "-p EnvironmentFile=/var/lib/wemanageit-agent/host-scripts/env-1 -- /usr/bin/bash /var/lib/wemanageit-agent/host-scripts/script-1.bash"} {
		if !strings.Contains(args, want) {
			t.Fatalf("args lack %q: %s", want, args)
		}
	}
	if strings.Contains(args, "secret") || strings.Contains(args, "--setenv") || strings.Contains(args, "TOKEN") {
		t.Fatalf("a variable on the command line: %s", args)
	}
	if args := strings.Join(hostScriptUnitArgs(unit, p, []string{"/bin/sh", "/x"}, ""), " "); strings.Contains(args, "EnvironmentFile") {
		t.Fatalf("an environment file without variables: %s", args)
	}
	p.spec.Env = map[string]string{"B": "a \"q\" \\ `x` $HOME\nline 2", "A": "1"}
	if got, want := hostScriptEnvFile(p), "A=\"1\"\nB=\"a \\\"q\\\" \\\\ \\`x\\` \\$HOME\nline 2\"\n"; got != want {
		t.Fatalf("environment file %q, want %q", got, want)
	}
	if got := hostScriptArgv("pwsh", "/usr/bin/pwsh", "/x.ps1"); strings.Join(got, " ") != "/usr/bin/pwsh -NoLogo -NoProfile -NonInteractive -File /x.ps1" {
		t.Fatalf("pwsh %v", got)
	}
}

func TestParseHostScriptUsers(t *testing.T) {
	if u, err := ParseHostScriptUsers(""); err != nil || strings.Join(u, ",") != "root" {
		t.Fatalf("default %v %v", u, err)
	}
	if u, err := ParseHostScriptUsers(" root, deploy ,root"); err != nil || strings.Join(u, ",") != "root,deploy" {
		t.Fatalf("list %v %v", u, err)
	}
	if _, err := ParseHostScriptUsers("root;id"); err == nil {
		t.Fatal("bad name accepted")
	}
	if got := (Config{HostScripts: true}).Options(); !strings.Contains(strings.Join(got, ","), "host-scripts") {
		t.Fatalf("options %v", got)
	}
}

// TestHostScriptFakeSystemdRun is systemd-run for TestHostScriptSystemdEnv:
// it records its environment and the environment file it was given.
func TestHostScriptFakeSystemdRun(t *testing.T) {
	log := os.Getenv("WMI_FAKE_SYSTEMD_RUN")
	if log == "" {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "TOKEN in systemd-run=%q\n", os.Getenv("TOKEN"))
	for i, a := range os.Args {
		if a == "-p" && i+1 < len(os.Args) && strings.HasPrefix(os.Args[i+1], "EnvironmentFile=") {
			file := strings.TrimPrefix(os.Args[i+1], "EnvironmentFile=")
			content, _ := os.ReadFile(file)
			st, _ := os.Stat(file)
			fmt.Fprintf(&b, "file=%s\nmode=%v\n%s", file, st.Mode().Perm(), content)
		}
	}
	os.WriteFile(log, []byte(b.String()), 0o600)
	fmt.Println("ran")
	os.Exit(0)
}

// TestHostScriptSystemdEnv: under systemd the variables go only to a
// private environment file, never to systemd-run (which runs as root) or
// its command line, and the file is removed after the run.
func TestHostScriptSystemdEnv(t *testing.T) {
	c := hostScriptClient(t)
	saved := hostScriptCommand
	t.Cleanup(func() { hostScriptCommand = saved })
	hostScriptSystemd = func() string { return os.Args[0] }
	hostScriptCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, name, append([]string{"-test.run=^TestHostScriptFakeSystemdRun$", "--"}, args...)...)
	}
	log := filepath.Join(t.TempDir(), "fake.log")
	t.Setenv("WMI_FAKE_SYSTEMD_RUN", log)
	events, err := runHostScript(t, c, agentprotocol.HostScript{Script: "echo\n", Env: map[string]string{"TOKEN": "s3cret"}})
	if err != nil || events[len(events)-1].Runner != "systemd-run" || events[len(events)-1].ExitCode != 0 {
		t.Fatalf("%v %+v", err, events)
	}
	got, _ := os.ReadFile(log)
	if !strings.Contains(string(got), "TOKEN in systemd-run=\"\"\n") || !strings.Contains(string(got), "TOKEN=\"s3cret\"\n") {
		t.Fatalf("fake systemd-run saw:\n%s", got)
	}
	if runtime.GOOS != "windows" && !strings.Contains(string(got), "mode=-rw-------") {
		t.Fatalf("environment file mode:\n%s", got)
	}
	if left, _ := os.ReadDir(c.hostScriptDir()); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

// TestHostScriptCleanup: at start, files and units left by a previous
// agent are removed and stopped.
func TestHostScriptCleanup(t *testing.T) {
	c := hostScriptClient(t)
	dir := c.hostScriptDir()
	os.MkdirAll(dir, 0o711)
	for _, name := range []string{"script-1.sh", "env-2"} {
		os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600)
	}
	savedStop := systemctlStop
	t.Cleanup(func() { systemctlStop = savedStop })
	var stopped []string
	systemctlStop = func(unit string) error { stopped = append(stopped, unit); return nil }
	hostScriptSystemd = func() string { return "/usr/bin/systemd-run" }
	c.cleanHostScripts()
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	if strings.Join(stopped, ",") != "wemanageit-host-script-*.service,wemanageit-assist-*.service" {
		t.Fatalf("stopped %v", stopped)
	}
}

type failingWriter struct{ writes int }

func (w *failingWriter) Write(p []byte) (int, error) {
	w.writes++
	return 0, errors.New("Core went away")
}

// TestHostScriptStreamStopsAfterError: after a failed send nothing more is
// written, so Core never gets a line after a broken one.
func TestHostScriptStreamStopsAfterError(t *testing.T) {
	w := &failingWriter{}
	s := newHostScriptStream(w, 4096)
	s.Write(bytes.Repeat([]byte("a"), 40<<10))
	s.Write([]byte("more"))
	if err := s.finish(agentprotocol.HostScriptEvent{Event: "exit"}); err == nil || w.writes != 1 {
		t.Fatalf("err %v after %d writes", err, w.writes)
	}
}
