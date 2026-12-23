package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeployPolicy(t *testing.T) {
	sent := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/deploy-policies/check":
			b, _ := io.ReadAll(r.Body)
			sent = string(b)
			w.Write([]byte(`{"outcome":"warn","policies":["Baseline"],"violations":[{"name":"Baseline","mode":"warn","severity":"medium","rule":"image-tag","message":"web: runs example/app, which names no version","fix":"Name a version"}],"notChecked":[]}`))
		case "/api/deploy-policies":
			w.Write([]byte(`[{"id":"p1","name":"Baseline","enabled":true,"openViolations":2,"rules":[{"rule":"privileged","mode":"block"}]}]`))
		case "/api/deploy-policies/violations":
			w.Write([]byte(`[{"id":"v1","policy":"Baseline","severity":"critical","environmentName":"web-01","container":"lab","message":"runs privileged","fix":"Remove it"}]`))
		default:
			w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	file := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	run := func(core string, args ...string) (int, string, string) {
		env := map[string]string{"WMI_URL": core, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}
	bad := file("bad.yaml", "services:\n  web:\n    image: example/app:1\n    privileged: ${ROOT}\n")
	good := file("good.yaml", "services:\n  web:\n    image: example/app:1\n")
	values := file("values.env", "ROOT=true\n")
	policy := file("policy.yaml", "name: Hardening\nrules:\n  - rule: privileged\n    mode: block\n  - rule: memory-limit\n    mode: warn\n")
	broken := file("broken.yaml", "rules: [{rule: privliged, mode: block}]")

	// With a policy file no Core is needed, and the exit status says whether
	// a pipeline may go on.
	if code, out, errs := run("", "policy", "check", bad, "--policy", policy, "--env-file", values); code != 1 || !strings.Contains(out, "block\tcritical\tHardening\tweb: runs privileged") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if code, out, errs := run("", "policy", "check", good, "--policy", policy); code != 0 || !strings.Contains(out, "warn\t") || !strings.Contains(errs, "Result: warn") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if code, _, _ := run("", "policy", "check", good, "--policy", policy, "--fail-on", "warn"); code != 1 {
		t.Fatalf("--fail-on warn: %d", code)
	}
	if code, _, errs := run("", "policy", "check", good, "--policy", broken); code == 0 || !strings.Contains(errs, "Unknown rule") {
		t.Fatalf("%d %q", code, errs)
	}
	// Against Core's own policies.
	if code, out, errs := run(srv.URL, "policy", "check", good, "--name", "shop", "--json"); code != 0 || !strings.Contains(out, `"warn"`) || !strings.Contains(sent, `"name":"shop"`) {
		t.Fatalf("%d %q %q %q", code, out, errs, sent)
	}
	if code, out, _ := run(srv.URL, "policy", "list"); code != 0 || !strings.Contains(out, "p1\tBaseline\ton\t1 rules\t2 open") {
		t.Fatalf("%d %q", code, out)
	}
	if code, out, _ := run(srv.URL, "policy", "violations"); code != 0 || !strings.Contains(out, "critical\tweb-01\tlab\tBaseline\truns privileged\tRemove it") {
		t.Fatalf("%d %q", code, out)
	}
	for _, args := range [][]string{{"policy"}, {"policy", "nope"}, {"policy", "check"}, {"policy", "check", good, "--fail-on", "never"}} {
		if code, _, _ := run(srv.URL, args...); code == 0 {
			t.Fatalf("%v passed", args)
		}
	}
}
