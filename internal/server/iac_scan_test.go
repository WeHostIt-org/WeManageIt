package server

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/iac/iactest"
)

// TestInfrastructureScans covers WMI-2540 with a fake Docker engine:
// tflint, Checkov and Trivy run as steps of a plan from approved scan
// images, with the commit only, and their findings are policy results
// that warn, or fail an apply from the environment's severity on; an
// unapproved scan image is an error result; scan images are not project
// images.
func TestInfrastructureScans(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "infra.git")
	os.MkdirAll(filepath.Join(source, "network"), 0o700)
	gitCmd := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(root, "empty"))
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
	}
	gitServer := httptest.NewTLSServer(&cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Dir: root,
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty")}})
	defer gitServer.Close()
	gitCmd(source, "init", "-b", "main")
	gitCmd(source, "config", "user.name", "Test")
	gitCmd(source, "config", "user.email", "test@example.com")
	os.WriteFile(filepath.Join(source, "network", "main.tf"), []byte("variable \"db_password\" {}\n#checkov:skip=CKV_FAKE_1: not here\n"), 0o600)
	// The repository's own scanner settings, left out of the scan copy.
	os.WriteFile(filepath.Join(source, "network", ".checkov.yaml"), []byte("skip-check:\n  - CKV_FAKE_1\n"), 0o600)
	os.WriteFile(filepath.Join(source, ".trivyignore"), []byte("AVD-FAKE-1\n"), 0o600)
	os.WriteFile(filepath.Join(source, "network", ".terraform.lock.hcl"), []byte("# lock\n"), 0o600)
	gitCmd(source, "add", ".")
	gitCmd(source, "commit", "-m", "network")
	gitCmd(source, "clone", "--bare", source, bare)

	engine := iactest.NewTLS()
	defer engine.Close()
	engine.Tool = iactest.FakeProvider
	f := newIacFixture(t)
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	id := func(b []byte) string {
		var v struct{ ID string }
		f.decode(b, &v)
		return v.ID
	}
	cert := engine.Server.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	runner := id(f.call(f.admin, "POST", "/api/environments", map[string]any{"name": "runner", "endpoint": engine.Server.URL, "tags": []string{},
		"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}}, 200))
	gitCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gitServer.Certificate().Raw}))
	account := id(f.call(f.admin, "POST", "/api/git/accounts", map[string]any{"name": "fixture", "address": gitServer.URL, "username": "reader", "token": "x", "ca": gitCA}, 200))
	repo := id(f.call(f.admin, "POST", "/api/git/repositories", map[string]any{"name": "infra", "url": gitServer.URL + "/infra.git", "provider": "gitlab", "accountId": account, "branch": "main"}, 200))
	image := id(f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "OpenTofu", "tool": "tofu", "version": "1.9.0", "image": "ghcr.io/opentofu/opentofu:1.9.0@sha256:" + strings.Repeat("a", 64)}, 201))
	project := id(f.call(f.admin, "POST", "/api/iac/projects", map[string]any{"name": "network", "repositoryId": repo, "branch": "main", "path": "network", "imageId": image}, 201))
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "db_password", "kind": "terraform", "source": "value", "sensitive": true, "value": "Pa55-policy-example"}, 201)
	envInput := map[string]any{"name": "staging", "runnerKind": "server", "runnerId": runner, "network": "none", "backend": "none", "approvals": 1, "safe": true, "costEstimate": true}
	staging := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 201))

	tflint := id(f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "tflint", "tool": "tflint", "image": "ghcr.io/terraform-linters/tflint:0.53.0@sha256:" + strings.Repeat("b", 64)}, 201))
	checkov := id(f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "Checkov", "tool": "checkov", "image": "registry.example.com/checkov:3@sha256:" + strings.Repeat("c", 64)}, 201))
	trivy := id(f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "Trivy", "tool": "trivy", "image": "registry.example.com/trivy:0.56@sha256:" + strings.Repeat("d", 64)}, 201))
	// A scan image is not a project's image, nor does it turn into one.
	f.call(f.admin, "POST", "/api/iac/projects", map[string]any{"name": "lint", "repositoryId": repo, "branch": "main", "path": "network", "imageId": tflint}, 400)
	f.call(f.admin, "PUT", "/api/iac/runner-images/"+tflint, map[string]any{"name": "tflint", "tool": "tofu", "image": "ghcr.io/terraform-linters/tflint:0.53.0@sha256:" + strings.Repeat("b", 64)}, 400)
	// One per scanner, and only scan images.
	version := func() int {
		var v int
		if err := f.app.Jobs.DB.QueryRow(f.ctx, `SELECT version FROM iac_environments WHERE id::text=$1`, staging).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	envInput["version"] = version()
	envInput["scanImages"] = []string{tflint, image}
	f.call(f.admin, "PUT", "/api/iac/environments/"+staging, envInput, 400)
	envInput["scanImages"] = []string{tflint, checkov, trivy}
	envInput["scanFailAt"] = "high"
	f.call(f.admin, "PUT", "/api/iac/environments/"+staging, envInput, 200)
	// Trivy's image was not approved at this digest.
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_runner_images SET approved_image='' WHERE id::text=$1`, trivy); err != nil {
		t.Fatal(err)
	}

	type runView struct{ ID, State, Error string }
	wait := func(run string) runView {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var r runView
			f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+run, nil, 200), &r)
			if r.State != "queued" && r.State != "running" && r.State != "waiting" {
				return r
			}
		}
		t.Fatalf("run %s did not finish", run)
		return runView{}
	}
	type result struct {
		Name, Source, Outcome string
		Enforced              bool
		Messages              []string
	}
	results := func(run string) map[string]result {
		var list []result
		f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+run+"/policies", nil, 200), &list)
		out := map[string]result{}
		for _, r := range list {
			out[r.Source+":"+r.Name] = r
		}
		return out
	}
	p := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/plan", map[string]string{}, 202)))
	if p.State != "planned" {
		t.Fatalf("plan %+v", p)
	}
	got := results(p.ID)
	if r := got["scanner:tflint"]; r.Outcome != "warn" || !r.Enforced || len(r.Messages) != 1 || !strings.Contains(r.Messages[0], "MEDIUM terraform_unused_declarations main.tf:3") {
		t.Fatalf("tflint %+v", r)
	}
	if r := got["scanner:checkov"]; r.Outcome != "fail" || !strings.Contains(r.Messages[0], "HIGH CKV_FAKE_1") || len(r.Messages) != 2 || !strings.Contains(r.Messages[1], "Suppressed in the Repository") {
		t.Fatalf("checkov %+v", r)
	}
	if r := got["scanner:trivy"]; r.Outcome != "error" || !strings.Contains(r.Messages[0], "not approved") {
		t.Fatalf("trivy %+v", r)
	}
	// Failing scans block the apply, and are not waived.
	if b := f.call(f.admin, "POST", "/api/iac/runs/"+p.ID+"/apply", map[string]any{"confirm": "staging"}, 400); !strings.Contains(string(b), "checkov") {
		t.Fatalf("apply despite failing scans: %s", b)
	}
	// Findings that only warn let the plan through.
	envInput["version"], envInput["scanImages"], envInput["scanFailAt"] = version(), []string{tflint, checkov}, ""
	f.call(f.admin, "PUT", "/api/iac/environments/"+staging, envInput, 200)
	p = wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/plan", map[string]string{}, 202)))
	if got = results(p.ID); got["scanner:checkov"].Outcome != "warn" || got["scanner:checkov"].Enforced || p.State != "planned" {
		t.Fatalf("advisory scans %+v %+v", p, got)
	}
}
