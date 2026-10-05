package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestTypeScriptClientCoversBearerRoutes(t *testing.T) {
	names := map[string]bool{}
	valid := regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)
	for _, c := range clientRoutes() {
		if !valid.MatchString(c.name) || names[c.name] {
			t.Errorf("invalid or duplicate method %q", c.name)
		}
		names[c.name] = true
		if c.route.access == "public" || strings.HasPrefix(c.route.access, "session") {
			t.Errorf("%s must not be callable with run credentials", c.path)
		}
	}
	for _, want := range []string{"listEnvironments", "createEnvironment", "runAction", "queueComposeAction", "cancelExecution"} {
		if !names[want] {
			t.Errorf("missing %s", want)
		}
	}
	for _, unwanted := range []string{"createUser", "createApiKey", "openWebSocketApi"} {
		if names[unwanted] {
			t.Errorf("%s needs a browser session and must be excluded", unwanted)
		}
	}
	declarations, runtime := TypeScript()
	for _, s := range []string{"declare const wmi: Wmi;", "listEnvironments(query?: Record<string, string | number | boolean>): Promise<Environment[]>;", "updateEnvironment(id: string, body: EnvironmentInput): Promise<Environment>;", "runAction(id: string, body: ActionRun): Promise<Job>;", "`GET /api/environments` · requires any role."} {
		if !strings.Contains(declarations, s) {
			t.Errorf("declarations missing %q", s)
		}
	}
	if !strings.Contains(runtime, `"listEnvironments":["GET","/api/environments",[],false]`) || !strings.Contains(runtime, `Deno.env.delete(name)`) {
		t.Error("runtime route table or credential cleanup missing")
	}
}

// TestTypeScriptDeclarationsTypeCheck compiles the declarations and a sample
// Action with Deno, catching invalid generated TypeScript.
func TestTypeScriptDeclarationsTypeCheck(t *testing.T) {
	deno := os.Getenv("DENO_BIN")
	if deno == "" {
		deno = "deno"
	}
	if _, err := exec.LookPath(deno); err != nil {
		t.Skip("Deno not installed")
	}
	dir := t.TempDir()
	declarations, _ := TypeScript()
	sample := `/// <reference path="./wmi.d.ts" />
export {};
const environments = await wmi.listEnvironments();
const first: string | undefined = environments[0]?.name;
await wmi.createEnvironment({ name: "lab", endpoint: "unix:///var/run/docker.sock" });
const job: Job = await wmi.queueComposeAction("stack-id", "deploy");
await wmi.waitForJob(job.id, { timeoutSeconds: 60 });
const result: RunResult = await wmi.run("git", ["--version"], { quiet: true });
const code: number = result.code;
const target = args.target as string;
// @ts-expect-error unknown operations are rejected
await wmi.deleteEverything();
// @ts-expect-error path parameters are required
await wmi.readAction();
console.log(first, code, target);
`
	for name, content := range map[string]string{"wmi.d.ts": declarations, "sample.ts": sample} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(deno, "check", "--quiet", "--no-config", "sample.ts")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated declarations do not type-check: %v\n%s", err, out)
	}
}
