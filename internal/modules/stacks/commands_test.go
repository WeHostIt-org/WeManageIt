package stacks

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// TestStackCommandHelper is the program Stack command tests run.
func TestStackCommandHelper(t *testing.T) {
	mode := ""
	for i, arg := range os.Args {
		if arg == "--wmi-command-helper" && i+1 < len(os.Args) {
			mode = os.Args[i+1]
		}
	}
	switch mode {
	case "":
		return
	case "prompt":
		// Waits for an answer as an interactive script does; stdin is
		// closed, so the read ends at once.
		fmt.Print("Are you sure you want to update? [y/N] ")
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err == io.EOF {
			os.Exit(1)
		}
		os.Exit(0)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "env":
		dir, _ := os.Getwd()
		fmt.Printf("DIR=%s\nDOCKER_HOST=%s\nTOKEN=%s\nACTION=%s\nDATABASE_URL=%s\n", dir, os.Getenv("DOCKER_HOST"), os.Getenv("TOKEN"), os.Getenv("WMI_STACK_ACTION"), os.Getenv("DATABASE_URL"))
		os.Exit(0)
	case "fail":
		fmt.Println("something broke")
		os.Exit(7)
	}
	os.Exit(99)
}

func helperRun(mode string, timeout time.Duration) commandRun {
	return commandRun{Key: "update", Argv: []string{os.Args[0], "-test.run=TestStackCommandHelper", "--", "--wmi-command-helper", mode}, Dir: os.TempDir(), Env: os.Environ(), Timeout: timeout}
}

func hostConfig(dir string, commands map[string]StackCommand) Configuration {
	return Configuration{Source: "host", HostFiles: []string{dir + "/docker-compose.yml"}, WorkingDirectory: dir, Commands: commands}
}

func TestCommandResolution(t *testing.T) {
	cases := []struct {
		action string
		o      *ExecutionOptions
		want   string
	}{
		{"deploy", &ExecutionOptions{}, "deploy"},
		{"deploy", &ExecutionOptions{Pull: true}, "update"},
		{"deploy", &ExecutionOptions{Local: true}, ""},
		{"deploy", &ExecutionOptions{Services: []string{"web"}}, ""},
		{"pull", &ExecutionOptions{Pull: true}, "pull"},
		{"stop", &ExecutionOptions{}, "stop"},
		{"down", &ExecutionOptions{}, "down"},
		{"start", &ExecutionOptions{}, ""},
		{"images", &ExecutionOptions{}, ""},
		{"deploy", nil, ""},
	}
	for _, c := range cases {
		if got := commandKey(c.action, c.o); got != c.want {
			t.Errorf("%s %+v: %q, want %q", c.action, c.o, got, c.want)
		}
	}
	config := hostConfig("/opt/mailcow-dockerized", map[string]StackCommand{"update": {Mode: "script", Command: "./update.sh --force"}, "deploy": {Mode: "compose"}})
	if _, ok := config.script("update"); !ok {
		t.Fatal("update is a script")
	}
	if _, ok := config.script("deploy"); ok {
		t.Fatal("deploy is Compose (Default)")
	}
	if _, ok := config.script("stop"); ok {
		t.Fatal("unset actions use Compose")
	}
	// The run Core chose applies only to its own action: the steps a
	// deploy runs inside (the vulnerability gate's pull) use Compose.
	opts := &ExecutionOptions{Configuration: config, Pull: true, Run: "update"}
	if _, ok := scriptFor(execution{Action: "deploy", Options: opts}); !ok {
		t.Fatal("the update runs its script")
	}
	if _, ok := scriptFor(execution{Action: "pull", Options: opts}); ok {
		t.Fatal("the gate's pull step ran the update script")
	}
	if _, ok := scriptFor(execution{Action: "deploy", Options: &ExecutionOptions{Configuration: config, Pull: true}}); ok {
		t.Fatal("a script ran without Core choosing it when the run was queued")
	}
}

func TestSplitCommand(t *testing.T) {
	got, err := SplitCommand(`./update.sh --force  "two words" 'it''s' a\ b`)
	want := []string{"./update.sh", "--force", "two words", "its", "a b"}
	if err != nil || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q %v", got, err)
	}
	for _, bad := range []string{"", "   ", `"open`, `trail\`} {
		if _, err := SplitCommand(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// No shell: an operator would only be an argument, so it is refused.
	if err := checkWords([]string{"./update.sh", "&&", "reboot"}); err == nil {
		t.Fatal("&& accepted")
	}
	if err := checkWords([]string{"./update.sh", "--force"}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateCommands(t *testing.T) {
	ok := hostConfig("/opt/mailcow-dockerized", map[string]StackCommand{"update": {Mode: "script", Command: "./update.sh --force", Env: map[string]string{"TOKEN": "bao://kv/mailcow#token"}, TimeoutSeconds: 3600}})
	if err := validateConfiguration(ok, ""); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Configuration{
		"unknown action":       hostConfig("/opt/app", map[string]StackCommand{"restart": {Mode: "script", Command: "./x"}}),
		"no working directory": {Source: "host", HostFiles: []string{"/opt/app/compose.yaml"}, Commands: map[string]StackCommand{"update": {Mode: "script", Command: "./x"}}},
		"editor stack":         {Source: "editor", Commands: map[string]StackCommand{"update": {Mode: "script", Command: "./x"}}},
		"empty command":        hostConfig("/opt/app", map[string]StackCommand{"update": {Mode: "script"}}),
		"escaping program":     hostConfig("/opt/app", map[string]StackCommand{"update": {Mode: "script", Command: "../other/update.sh"}}),
		"newline":              hostConfig("/opt/app", map[string]StackCommand{"update": {Mode: "script", Command: "./x\nreboot"}}),
		"loader variable":      hostConfig("/opt/app", map[string]StackCommand{"update": {Mode: "script", Command: "./x", Env: map[string]string{"LD_PRELOAD": "/tmp/x.so"}}}),
		"reserved variable":    hostConfig("/opt/app", map[string]StackCommand{"update": {Mode: "script", Command: "./x", Env: map[string]string{"PATH": "/tmp"}}}),
		"timeout":              hostConfig("/opt/app", map[string]StackCommand{"update": {Mode: "script", Command: "./x", TimeoutSeconds: 99999}}),
		"mode":                 hostConfig("/opt/app", map[string]StackCommand{"update": {Mode: "shell", Command: "./x"}}),
		"shell operator":       hostConfig("/opt/app", map[string]StackCommand{"update": {Mode: "script", Command: "./x && reboot"}}),
	}
	for name, c := range bad {
		definition := ""
		if c.Source == "editor" {
			definition = "services: {}"
		}
		if err := validateConfiguration(c, definition); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// TestCommandEnvRefusesInterpreterHooks: variables that make an interpreter
// or a password helper run code before the command are refused.
func TestCommandEnvRefusesInterpreterHooks(t *testing.T) {
	for _, name := range []string{"NODE_OPTIONS", "RUBYOPT", "RUBYLIB", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS", "PERL5OPT", "PYTHONSTARTUP", "BASH_ENV", "ENV", "SSH_ASKPASS", "GIT_ASKPASS", "SUDO_ASKPASS", "node_options", "LD_PRELOAD"} {
		if validCommandEnv(name) {
			t.Errorf("%s accepted", name)
		}
	}
	for _, name := range []string{"TOKEN", "MAILCOW_HOSTNAME", "ASKPASS_HINT", "NODE_ENV"} {
		if !validCommandEnv(name) {
			t.Errorf("%s refused", name)
		}
	}
}

func TestCommandRefusedOutsideAllowedDirectories(t *testing.T) {
	sc := StackCommand{Mode: "script", Command: "./update.sh"}
	// No WMI_STACK_DIRS: refused, saying what to allow.
	_, err := planCommand("update", sc, "/opt/mailcow-dockerized", nil, "unix:///var/run/docker.sock", nil)
	if err == nil || !strings.Contains(err.Error(), "WMI_STACK_DIRS=/opt/mailcow-dockerized") {
		t.Fatalf("%v", err)
	}
	allowed, other := t.TempDir(), t.TempDir()
	if _, err := planCommand("update", sc, other, []string{allowed}, "unix:///var/run/docker.sock", nil); err == nil || !strings.Contains(err.Error(), "WMI_STACK_DIRS") {
		t.Fatalf("outside the allowed directories: %v", err)
	}
	dir := filepath.Join(allowed, "mailcow")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run, err := planCommand("update", sc, dir, []string{allowed}, "unix:///run/docker.sock", map[string]string{"TOKEN": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(run.Argv[0], "update.sh") || !strings.HasPrefix(run.Argv[0], run.Dir) {
		t.Fatalf("program %q not in %q", run.Argv[0], run.Dir)
	}
	env := strings.Join(run.Env, "\n")
	if !strings.Contains(env, "DOCKER_HOST=unix:///run/docker.sock") || !strings.Contains(env, "TOKEN=x") || strings.Contains(env, "DATABASE_URL") {
		t.Fatalf("environment: %s", env)
	}
}

func TestCommandStdinClosed(t *testing.T) {
	var out bytes.Buffer
	err := (&Module{}).runCommand(context.Background(), helperRun("prompt", 30*time.Second), &out)
	if err == nil || !strings.Contains(err.Error(), "non-interactive flag") || !strings.Contains(err.Error(), "code 1") {
		t.Fatalf("%v\n%s", err, out.String())
	}
	err = (&Module{}).runCommand(context.Background(), helperRun("fail", 30*time.Second), &out)
	if err == nil || !strings.Contains(err.Error(), "code 7") || strings.Contains(err.Error(), "non-interactive") {
		t.Fatalf("%v", err)
	}
}

func TestCommandTimeoutAndCancel(t *testing.T) {
	started := time.Now()
	err := (&Module{}).runCommand(context.Background(), helperRun("sleep", 300*time.Millisecond), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "did not finish within") || time.Since(started) > 20*time.Second {
		t.Fatalf("timeout: %v after %s", err, time.Since(started))
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	started = time.Now()
	err = (&Module{}).runCommand(ctx, helperRun("sleep", time.Hour), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "was stopped") || time.Since(started) > 20*time.Second {
		t.Fatalf("cancel: %v after %s", err, time.Since(started))
	}
}

// TestScriptRunsOnTheHost runs a Stack command as the agent does, with a
// secret in its environment redacted from the output.
func TestScriptRunsOnTheHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Host Stacks use Linux absolute paths")
	}
	allowed := t.TempDir()
	dir := filepath.Join(allowed, "mailcow")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", "postgres://core-only")
	command := "'" + os.Args[0] + "' -test.run=TestStackCommandHelper -- --wmi-command-helper env"
	config := hostConfig(dir, map[string]StackCommand{"update": {Mode: "script", Command: command, Env: map[string]string{"TOKEN": "bao://kv/app#token"}}})
	options, _ := json.Marshal(ExecutionOptions{Configuration: config, Pull: true, Run: "update", CommandEnv: map[string]string{"TOKEN": "s3cret-value"}})
	m := &Module{StackDirs: []string{allowed}}
	var out bytes.Buffer
	if err := m.ExecuteBundle(context.Background(), "deploy", "mailcow", "", options, environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	got := out.String()
	real, _ := filepath.EvalSymlinks(dir)
	if !strings.Contains(got, "DIR="+real) || !strings.Contains(got, "DOCKER_HOST=unix:///var/run/docker.sock") || !strings.Contains(got, "ACTION=update") {
		t.Fatalf("%s", got)
	}
	if strings.Contains(got, "s3cret-value") || !strings.Contains(got, "TOKEN=[REDACTED]") || strings.Contains(got, "core-only") {
		t.Fatalf("secret or Core environment in output: %s", got)
	}
	// A restricted Server refuses commands.
	err := m.ExecuteBundle(context.Background(), "deploy", "mailcow", "", options, environments.Environment{Endpoint: "unix:///var/run/docker.sock", Security: environments.AgentRestricted}, nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "restricts") {
		t.Fatalf("restricted: %v", err)
	}
}

// TestScriptsGoOnlyToAgentsThatKnowThem: a run with a Stack command is
// sent only as compose-v3, which older agents refuse; other runs keep
// compose-v2.
func TestScriptsGoOnlyToAgentsThatKnowThem(t *testing.T) {
	var kinds []string
	refusal := errors.New("This Server's agent predates Stack commands")
	env := &environments.Module{
		AgentComposeV2: func(ctx context.Context, id, action, project, definition string, options []byte, out io.Writer) error {
			kinds = append(kinds, "v2:"+action)
			return nil
		},
		AgentComposeV3: func(ctx context.Context, id, action, project, definition string, options []byte, out io.Writer) error {
			kinds = append(kinds, "v3:"+action)
			return refusal
		},
	}
	m := &Module{Environments: env}
	config := hostConfig("/opt/mailcow-dockerized", map[string]StackCommand{"update": {Mode: "script", Command: "./update.sh --force"}})
	run := func(action string, o ExecutionOptions) error {
		o.Configuration = config
		raw, _ := json.Marshal(execution{Action: action, Name: "mailcow", Environment: environments.Environment{Endpoint: "agent://a1"}, Options: &o})
		return m.execute(context.Background(), raw, io.Discard)
	}
	if err := run("deploy", ExecutionOptions{Pull: true, Run: "update"}); !errors.Is(err, refusal) {
		t.Fatalf("old agent: %v", err)
	}
	if err := run("stop", ExecutionOptions{}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(kinds, ",") != "v3:deploy,v2:stop" {
		t.Fatalf("%v", kinds)
	}
}

func TestMayChangeCommands(t *testing.T) {
	req := func(u platform.User, delegated bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", "/api/stacks/s1", nil)
		ctx := platform.WithUser(r.Context(), u)
		if delegated {
			ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: "right:stacks", Role: "admin"})
		}
		w := httptest.NewRecorder()
		if err := mayChangeCommands(r.WithContext(ctx), "e1", "s1"); err != nil {
			w.WriteHeader(403)
		}
		return w
	}
	if w := req(platform.User{ID: "u1", Role: "admin"}, false); w.Code != 200 {
		t.Fatal("instance administrator refused")
	}
	if w := req(platform.User{ID: "u2", Role: "operator"}, false); w.Code != 403 {
		t.Fatal("operator allowed")
	}
	if w := req(platform.User{ID: "u3", Role: "admin"}, true); w.Code != 403 {
		t.Fatal("delegated administrator allowed")
	}
	// Without the Server's write or the Stack's deploy permission.
	for _, missing := range []string{"server", "stack"} {
		r := httptest.NewRequest("PUT", "/api/stacks/s1", nil)
		ctx := platform.WithUser(r.Context(), platform.User{ID: "u1", Role: "admin"})
		ctx = platform.WithReacher(ctx, func(_ *http.Request, level string) platform.Reach {
			return func(kind, id string) bool { return kind != missing }
		})
		if err := mayChangeCommands(r.WithContext(ctx), "e1", "s1"); err == nil {
			t.Fatalf("allowed without %s permission", missing)
		}
	}
}

// TestSamePlace: where a relative command is found is part of the command.
func TestSamePlace(t *testing.T) {
	base := hostConfig("/opt/mailcow", nil)
	if !samePlace(base, hostConfig("/opt/mailcow", map[string]StackCommand{"update": {Mode: "script", Command: "./x"}})) {
		t.Fatal("same place differs")
	}
	moved := []Configuration{hostConfig("/opt/other", nil), {Source: "git", HostFiles: base.HostFiles, WorkingDirectory: base.WorkingDirectory}}
	files := hostConfig("/opt/mailcow", nil)
	files.HostFiles = []string{"/opt/other/compose.yaml"}
	envs := hostConfig("/opt/mailcow", nil)
	envs.HostEnvFiles = []string{"/opt/other/.env"}
	for _, c := range append(moved, files, envs) {
		if samePlace(base, c) {
			t.Errorf("%+v is the same place", c)
		}
	}
	audit, _ := json.Marshal(auditCommandPlace(envs))
	if !strings.Contains(string(audit), `"workingDirectory":"/opt/mailcow"`) || !strings.Contains(string(audit), `"hostEnvFiles":["/opt/other/.env"]`) {
		t.Fatalf("audit %s", audit)
	}
}

func TestSameCommandsAndAudit(t *testing.T) {
	a := map[string]StackCommand{"update": {Mode: "script", Command: "./update.sh", Env: map[string]string{"TOKEN": "bao://kv/x#y"}}, "deploy": {Mode: "compose"}}
	b := map[string]StackCommand{"update": {Mode: "script", Command: "./update.sh", Env: map[string]string{"TOKEN": "bao://kv/x#y"}}}
	if !sameCommands(a, b) || !sameCommands(nil, map[string]StackCommand{"stop": {}}) {
		t.Fatal("equal commands differ")
	}
	c := map[string]StackCommand{"update": {Mode: "script", Command: "./update.sh --force"}}
	if sameCommands(b, c) || sameCommands(nil, c) {
		t.Fatal("a changed command is the same")
	}
	audit, _ := json.Marshal(auditCommands(a))
	if !strings.Contains(string(audit), `"command":"./update.sh"`) || strings.Contains(string(audit), "bao://") || !strings.Contains(string(audit), "TOKEN") {
		t.Fatalf("%s", audit)
	}
}

func TestDetectCommands(t *testing.T) {
	allowed := t.TempDir()
	dir := filepath.Join(allowed, "mailcow-dockerized")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	update := "#!/bin/bash\nwhile (($#)); do\n  case \"${1}\" in\n    -c|--check)\n      exit 0 ;;\n    -f|--force)\n      FORCE=y ;;\n    --help|-h)\n      echo './update.sh [-f|--force]'; exit 0 ;;\n  esac\n  shift\ndone\n"
	for name, content := range map[string]string{"mailcow.conf": "MAILCOW_HOSTNAME=mail.example.org\n", "update.sh": update, "generate_config.sh": "#!/bin/bash\n", "Makefile": "deploy:\n\tdocker compose up -d\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	d := DetectCommands(dir, []string{allowed})
	if d.Error != "" || d.Project != "mailcow" {
		t.Fatalf("%+v", d)
	}
	found := map[string]CommandSuggestion{}
	for _, s := range d.Suggestions {
		found[s.Action] = s
	}
	if u := found["update"]; !strings.Contains(u.Command, "update.sh --force") || u.File != "update.sh" || !strings.Contains(u.Note, "--force") {
		t.Fatalf("update: %+v", u)
	}
	if found["deploy"].Command != "make deploy" {
		t.Fatalf("deploy: %+v", found["deploy"])
	}
	// A script without a non-interactive flag is suggested as it is, with
	// a warning; nothing is assumed.
	plain := filepath.Join(allowed, "app")
	_ = os.Mkdir(plain, 0o755)
	_ = os.WriteFile(filepath.Join(plain, "upgrade.sh"), []byte("#!/bin/sh\nread -p 'Sure? ' x\n"), 0o755)
	d = DetectCommands(plain, []string{allowed})
	if len(d.Suggestions) != 1 || strings.Contains(d.Suggestions[0].Command, "-") || !strings.Contains(d.Suggestions[0].Note, "may ask questions") {
		t.Fatalf("%+v", d)
	}
	if d := DetectCommands(dir, nil); d.Error == "" || len(d.Suggestions) != 0 {
		t.Fatalf("read without WMI_STACK_DIRS: %+v", d)
	}
}
