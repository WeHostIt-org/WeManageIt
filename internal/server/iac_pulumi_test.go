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

// TestInfrastructurePulumi covers WMI-2100 with a fake Docker engine and
// a fake Pulumi CLI: a Pulumi project needs no lock file, names its stack
// and keeps its state in the stack's backend, previews in one container
// (Terraform variables never reach it) and applies the saved plan.
func TestInfrastructurePulumi(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "infra.git")
	os.MkdirAll(filepath.Join(source, "site"), 0o700)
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
	os.WriteFile(filepath.Join(source, "site", "Pulumi.yaml"), []byte("name: site\nruntime: yaml\n"), 0o600)
	gitCmd(source, "add", ".")
	gitCmd(source, "commit", "-m", "site")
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
	image := id(f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "Pulumi", "tool": "pulumi", "version": "3.140.0", "image": "pulumi/pulumi:3.140.0@sha256:" + strings.Repeat("e", 64)}, 201))
	tofu := id(f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "OpenTofu", "tool": "tofu", "version": "1.9.0", "image": "ghcr.io/opentofu/opentofu:1.9.0@sha256:" + strings.Repeat("a", 64)}, 201))
	// A Pulumi image stays one.
	f.call(f.admin, "PUT", "/api/iac/runner-images/"+image, map[string]any{"name": "Pulumi", "tool": "tofu", "image": "pulumi/pulumi:3.140.0@sha256:" + strings.Repeat("e", 64)}, 400)
	projectInput := map[string]any{"name": "site", "repositoryId": repo, "branch": "main", "path": "site", "imageId": image}
	project := id(f.call(f.admin, "POST", "/api/iac/projects", projectInput, 201))
	// No lock file is needed, and a Pulumi project keeps a Pulumi image.
	projectInput["imageId"] = tofu
	f.call(f.admin, "PUT", "/api/iac/projects/"+project, projectInput, 400)
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "PULUMI_CONFIG_PASSPHRASE", "kind": "env", "source": "value", "sensitive": true, "value": "Pass-phrase-example"}, 201)
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "region", "kind": "terraform", "source": "value", "value": "eu-west-1"}, 201)
	// The state stays in the stack's backend: a stack is named, and
	// built-in state and cost estimates do not apply.
	envInput := map[string]any{"name": "staging", "runnerKind": "server", "runnerId": runner, "network": "none", "backend": "builtin", "approvals": 1, "safe": true}
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 400)
	envInput["backend"] = "repository"
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 400)
	envInput["workspaceName"], envInput["costEstimate"] = "staging", true
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 400)
	envInput["costEstimate"] = false
	staging := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 201))

	type change struct{ Address, Type, Name, Action string }
	type runView struct {
		ID, State, Error, Output, ApprovalID string
		Summary                              struct{ Add, Change, Destroy int }
		Changes                              []change
	}
	read := func(run string) runView {
		var r runView
		f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+run, nil, 200), &r)
		return r
	}
	wait := func(run string) runView {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if r := read(run); r.State != "queued" && r.State != "running" && r.State != "waiting" {
				return r
			}
		}
		t.Fatalf("run %s did not finish", run)
		return runView{}
	}
	// A preview: one container, the stack selected, no Terraform
	// variables; the stack resource and unchanged steps are left out, a
	// replacement counts once, and the passphrase is masked.
	p := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/plan", map[string]string{}, 202)))
	if p.State != "planned" || p.Summary.Add != 2 || p.Summary.Destroy != 1 || len(p.Changes) != 2 {
		t.Fatalf("preview %+v", p)
	}
	if c := p.Changes[0]; c.Type != "aws:s3/bucket:Bucket" || c.Name != "assets" || c.Action != "create" || p.Changes[1].Action != "replace" {
		t.Fatalf("changes %+v", p.Changes)
	}
	raw := string(f.call(f.admin, "GET", "/api/iac/runs/"+p.ID, nil, 200))
	if strings.Contains(raw, "Pass-phrase-example") || !strings.Contains(raw, "[secret]") {
		t.Fatalf("preview not masked: %s", raw)
	}
	for _, c := range engine.Containers() {
		if strings.HasSuffix(c.Name, "-show") {
			t.Fatal("a Pulumi preview ran a show step")
		}
	}
	// The apply runs the saved plan and keeps the outputs, the secret one
	// without its value.
	a := id(f.call(f.admin, "POST", "/api/iac/runs/"+p.ID+"/apply", map[string]any{"confirm": "staging"}, 202))
	f.call(f.admin, "POST", "/api/approvals/"+read(a).ApprovalID+"/approve", map[string]any{}, 200)
	done := wait(a)
	// The output is written as the job ends: read it again until it is.
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(done.Output, "Applied.") && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		done = read(a)
	}
	if done.State != "applied" || !strings.Contains(done.Output, "Applied. 2 outputs recorded") {
		t.Fatalf("apply %+v", done)
	}
}
