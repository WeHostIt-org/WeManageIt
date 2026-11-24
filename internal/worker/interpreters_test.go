package worker

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/sandbox"
)

// interpreterScripts run with each interpreter the worker reports: each
// writes {"ok":true} to WMI_RESULT, as the runtime wrappers do.
var interpreterScripts = map[string]struct {
	file, script string
	command      []string
}{
	"deno":       {"main.ts", `Deno.writeTextFileSync(Deno.env.get("WMI_RESULT")!, '{"ok":true}');`, []string{"deno", "run", "--quiet", "--allow-env", "--allow-write", "{dir}/main.ts"}},
	"node":       {"main.ts", `import { writeFileSync } from "node:fs"; writeFileSync(process.env.WMI_RESULT!, '{"ok":true}');`, nil},
	"bun":        {"main.ts", `import { writeFileSync } from "node:fs"; writeFileSync(process.env.WMI_RESULT!, '{"ok":true}');`, nil},
	"python":     {"main.py", `import os; open(os.environ["WMI_RESULT"], "w").write('{"ok": true}')`, nil},
	"bash":       {"main.sh", `printf '{"ok":true}' > "$WMI_RESULT"`, nil},
	"sh":         {"main.sh", `printf '{"ok":true}' > "$WMI_RESULT"`, nil},
	"perl":       {"main.pl", `open my $f, ">", $ENV{WMI_RESULT} or die $!; print $f '{"ok":true}'; close $f;`, nil},
	"lua":        {"main.lua", `local f = io.open(os.getenv("WMI_RESULT"), "w"); f:write('{"ok":true}'); f:close()`, nil},
	"ruby":       {"main.rb", `File.write(ENV["WMI_RESULT"], '{"ok":true}')`, nil},
	"php":        {"main.php", `<?php file_put_contents(getenv("WMI_RESULT"), '{"ok":true}');`, nil},
	"powershell": {"main.ps1", `Set-Content -Path $env:WMI_RESULT -Value '{"ok":true}'`, []string{"pwsh", "-NoLogo", "-NonInteractive", "-File", "{dir}/main.ps1"}},
	"go":         {"main.go", "package main\nimport \"os\"\nfunc main() { os.WriteFile(os.Getenv(\"WMI_RESULT\"), []byte(`{\"ok\":true}`), 0o600) }\n", []string{"go", "run", "{dir}/main.go"}},
}

func stubCore(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]bool{"cancel": false})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// commandFor is the runtime's command for a worker: its container command
// with /work as the run's directory, or the native one above.
func commandFor(t *testing.T, id string) []string {
	t.Helper()
	if c := interpreterScripts[id].command; c != nil {
		return c
	}
	rt, ok := actions.RuntimeByID(id)
	if !ok {
		t.Fatalf("no runtime %s", id)
	}
	out := make([]string, len(rt.Command))
	for i, c := range rt.Command {
		out[i] = strings.ReplaceAll(c, "/work", "{dir}")
	}
	return out
}

// usable skips interpreters that cannot read this test's files, such as
// the WSL bash in System32 on Windows.
func usable(id string) bool {
	if runtime.GOOS != "windows" || (id != "bash" && id != "sh") {
		return true
	}
	p, err := exec.LookPath(id)
	return err == nil && !strings.Contains(strings.ToLower(p), `\windows\system32`)
}

// TestWorkerRunsEachInterpreter runs a script with every interpreter the
// worker reports to Core (the runtimes its image or host has), so the
// runner never claims one it cannot run. Interpreters missing here are
// skipped, since the worker does not report them.
func TestWorkerRunsEachInterpreter(t *testing.T) {
	claimed := runtimes()
	if len(claimed) == 0 {
		t.Skip("no interpreters on this host")
	}
	srv := stubCore(t)
	w := New(Options{URL: srv.URL, Token: "wmw_test", Name: "t", Dir: t.TempDir(), Log: io.Discard})
	for _, id := range claimed {
		t.Run(id, func(t *testing.T) {
			s, ok := interpreterScripts[id]
			if !ok {
				t.Fatalf("the worker reports %s but this test has no script for it", id)
			}
			if !usable(id) {
				t.Skipf("%s here cannot read the test's files", id)
			}
			p := actions.Package{Name: id, Runtime: id, Files: map[string][]byte{s.file: []byte(s.script)}, Command: commandFor(t, id),
				Env: []string{"WMI_RESULT={dir}/result.json", "GOFLAGS=-buildvcs=false"}, Result: "result.json"}
			out := &output{}
			ok, result, _, _ := w.run(context.Background(), p, "job-"+id, out)
			if !ok || strings.TrimSpace(string(result)) != `{"ok":true}` && strings.TrimSpace(string(result)) != `{"ok": true}` {
				t.Fatalf("%s: ok %v result %q\n%s", id, ok, result, out.String())
			}
		})
	}
}

// A worker that sandboxes every run (the bundled runner) refuses to run
// without a working process sandbox, and otherwise wraps the run.
func TestRunnerSandboxesEveryRun(t *testing.T) {
	if RunnerSandbox().Mode != "process" || RunnerSandbox().Network != "full" {
		t.Fatalf("runner sandbox %+v", RunnerSandbox())
	}
	srv := stubCore(t)
	w := New(Options{URL: srv.URL, Token: "wmw_test", Name: "r", Dir: t.TempDir(), Log: io.Discard, Sandbox: RunnerSandbox()})
	id := ""
	for _, c := range runtimes() {
		if c == "sh" || c == "python" {
			id = c
			break
		}
	}
	if id == "" {
		t.Skip("needs sh or python")
	}
	s := interpreterScripts[id]
	p := actions.Package{Name: id, Runtime: id, Files: map[string][]byte{s.file: []byte(s.script)}, Command: commandFor(t, id),
		Env: []string{"WMI_RESULT={dir}/result.json"}, Result: "result.json"}
	out := &output{}
	ok, result, _, _ := w.run(context.Background(), p, "job", out)
	if err := sandbox.Available(); err != nil {
		if ok || !strings.Contains(out.String(), "must run in a process sandbox") {
			t.Fatalf("ran without a sandbox: %v\n%s", ok, out.String())
		}
		return
	}
	if !ok || !strings.Contains(string(result), "ok") || !strings.Contains(out.String(), "process sandbox") {
		t.Fatalf("sandboxed run: %v %q\n%s", ok, result, out.String())
	}
}
