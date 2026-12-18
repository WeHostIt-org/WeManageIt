package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/modules/iac/iactest"
	"wemanageit/internal/platform"
)

// Review probe: a state token client learns an apply's lock ID from the
// 423 answer and then frees (or writes under) the apply's lock.
func TestIC2RevRunLockSteal(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git")
	}
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "infra.git")
	os.MkdirAll(filepath.Join(source, "network"), 0o700)
	gitCmd := func(args ...string) {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = source
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(root, "empty"))
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
	}
	gitServer := httptest.NewTLSServer(&cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Dir: root,
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty")}})
	defer gitServer.Close()
	gitCmd("init", "-b", "main")
	gitCmd("config", "user.name", "Test")
	gitCmd("config", "user.email", "test@example.com")
	os.WriteFile(filepath.Join(source, "network", "main.tf"), []byte("variable \"x\" {\n default = 1\n}\n"), 0o600)
	gitCmd("add", ".")
	gitCmd("commit", "-m", "network")
	gitCmd("clone", "--bare", source, bare)
	engine := iactest.NewTLS()
	defer engine.Close()
	if base := os.Getenv("IC2REV_PG"); base != "" {
		rootDB, err := platform.OpenDatabase(context.Background(), base+"/postgres?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		rootDB.Exec(context.Background(), "CREATE DATABASE ic2rev")
		rootDB.Close()
		os.Setenv("TEST_DATABASE_URL", base+"/ic2rev?sslmode=disable")
	}
	f := newIacFixture(t)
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
	env := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", map[string]any{"name": "production", "runnerKind": "server", "runnerId": runner, "network": "none", "backend": "builtin", "approvals": 2}, 201))
	f.call(f.admin, "POST", "/api/iac/environments/"+env+"/state", map[string]any{"state": map[string]any{"version": 4, "serial": 3, "lineage": "lin-1", "resources": []any{}}}, 201)

	// An apply holds the lock (as execute takes it).
	applyRun := platform.ID()
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `INSERT INTO iac_state_locks(environment_id,lock_id,holder,tenant_id) SELECT $1,'run:'||$2,'run:'||$2,tenant_id FROM iac_environments WHERE id=$1`, env, applyRun); err != nil {
		t.Fatal(err)
	}
	var token struct{ Token, Path string }
	f.decode(f.call(f.admin, "POST", "/api/iac/environments/"+env+"/state-tokens", map[string]any{"name": "ci"}, 201), &token)
	backend := func(method, query string, body any) (int, []byte) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+token.Path+query, bytes.NewReader(b))
		req.SetBasicAuth("ci", token.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}
	code, out := backend("LOCK", "", map[string]any{"ID": "client-1"})
	t.Logf("LOCK while apply holds it: %d %s", code, out)
	var held struct{ Who string }
	json.Unmarshal(out, &held)
	// The client writes state under the apply's lock ID.
	code, out = backend("POST", "?ID="+held.Who, map[string]any{"version": 4, "serial": 9, "lineage": "lin-1", "resources": []any{}})
	t.Logf("POST under the apply's lock: %d %s", code, out)
	code, out = backend("UNLOCK", "", map[string]any{"ID": held.Who})
	t.Logf("UNLOCK with the apply's lock ID: %d %s", code, out)
	var n int
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT count(*) FROM iac_state_locks WHERE environment_id=$1`, env).Scan(&n)
	t.Logf("locks left: %d", n)
	if n == 0 {
		t.Errorf("BUG: a state token client freed the apply's lock")
	}
}
