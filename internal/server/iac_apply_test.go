package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/iac/iactest"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// TestInfrastructureApply covers phase IC2 (docs/IAC.md) with a fake
// Docker engine and a fake provider: an apply runs exactly the approved
// plan after its Approvals (two different people where the environment
// asks for two, the asker alone only where an administrator marked it
// safe), destroys need the environment's name, a changed variable stops
// it, the Change Calendar is asked when it starts, each plan applies once,
// an interrupted apply ends as outcome unknown with the lock kept, and the
// built-in state keeps versions, rollback, import and an HTTP backend with
// its lock. Nothing here reaches a real engine, registry or cloud.
func TestInfrastructureApply(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	const secret = "db-Pa55word-example-4410"
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "infra.git")
	os.MkdirAll(filepath.Join(source, "network"), 0o700)
	gitCmd := func(args ...string) {
		t.Helper()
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
	os.WriteFile(filepath.Join(source, "network", "main.tf"), []byte("terraform {\n  backend \"s3\" {\n    bucket = \"example\"\n  }\n}\nvariable \"db_password\" {}\n"), 0o600)
	os.WriteFile(filepath.Join(source, "network", ".terraform.lock.hcl"), []byte("# lock\n"), 0o600)
	gitCmd("add", ".")
	gitCmd("commit", "-m", "network")
	gitCmd("clone", "--bare", source, bare)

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
	variable := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "db_password", "kind": "terraform", "source": "value", "sensitive": true, "value": secret}, 201))
	envInput := func(name string, approvals int, safe bool) map[string]any {
		return map[string]any{"name": name, "runnerKind": "server", "runnerId": runner, "network": "none", "backend": "builtin", "approvals": approvals, "safe": safe}
	}
	// Built-in state keeps one state per environment, so no workspace.
	bad := envInput("bad", 1, false)
	bad["workspaceName"] = "blue"
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", bad, 400)
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput("bad", 2, true), 400)
	staging := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput("staging", 1, true), 201))
	production := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput("production", 2, false), 201))

	// Import: a state from another backend becomes the first version.
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state", map[string]any{"state": map[string]any{"version": 3, "serial": 1}}, 400)
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state", map[string]any{"state": map[string]any{"version": 4, "serial": 3, "lineage": "lin-1", "resources": []any{}}}, 201)

	type runView struct {
		ID, State, Error, Kind, ApprovalID, ApprovedBy string
		StateSerial                                    int64
		PlanFile                                       bool
		Approvers                                      []string
	}
	read := func(run string) runView {
		var r runView
		f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+run, nil, 200), &r)
		return r
	}
	wait := func(run string, until ...string) runView {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			r := read(run)
			if len(until) == 0 && r.State != "queued" && r.State != "running" {
				return r
			}
			for _, s := range until {
				if r.State == s {
					return r
				}
			}
		}
		t.Fatalf("run %s did not finish", run)
		return runView{}
	}
	plan := func(env string) runView {
		t.Helper()
		r := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+env+"/plan", map[string]string{}, 202)))
		if r.State != "planned" {
			t.Fatalf("plan %+v", r)
		}
		return r
	}
	approve := func(c *http.Client, approval string, want int) {
		t.Helper()
		f.call(c, "POST", "/api/approvals/"+approval+"/approve", map[string]any{}, want)
	}

	// A plan with built-in state starts from the newest version, through
	// Core's backend override; the repository's backend block is replaced.
	p1 := plan(staging)
	if p1.StateSerial != 3 {
		t.Fatalf("planned from serial %d", p1.StateSerial)
	}
	// The plan's JSON is made in a fresh container (named -show), given the
	// sealed plan file only: never the state.
	all := engine.Containers()
	last, show := all[len(all)-2], all[len(all)-1]
	if !strings.HasSuffix(show.Name, "-show") || len(show.Copied["work/.wmi-state/terraform.tfstate"]) != 0 || len(show.Copied["work/.wmi-in/plan.bin"]) == 0 {
		t.Fatalf("show step %q", show.Name)
	}
	if !strings.Contains(string(last.Copied["work/.wmi-state/terraform.tfstate"]), "lin-1") || len(last.Copied["work/network/wmi_backend_override.tf"]) == 0 {
		t.Fatal("the state or the backend override was not copied in")
	}

	// Rights: applying is its own right; AI clients never apply.
	f.call(f.operator, "POST", "/api/iac/runs/"+p1.ID+"/apply", map[string]any{"confirm": "staging"}, 403)
	// The fake plan destroys a resource: the environment's name is typed.
	f.call(f.admin, "POST", "/api/iac/runs/"+p1.ID+"/apply", map[string]any{}, 400)
	f.call(f.admin, "POST", "/api/iac/runs/"+p1.ID+"/apply", map[string]any{"confirm": "Staging"}, 400)
	a1 := id(f.call(f.admin, "POST", "/api/iac/runs/"+p1.ID+"/apply", map[string]any{"confirm": "staging"}, 202))
	f.call(f.admin, "POST", "/api/iac/runs/"+p1.ID+"/apply", map[string]any{"confirm": "staging"}, 409)
	w1 := read(a1)
	if w1.State != "waiting" || w1.Kind != "apply" || w1.ApprovalID == "" {
		t.Fatalf("apply %+v", w1)
	}
	// A safe environment with one approval lets the asker approve.
	approve(f.admin, w1.ApprovalID, 200)
	done := wait(a1)
	if done.State != "applied" || done.ApprovedBy != "inc-admin" {
		t.Fatalf("applied %+v", done)
	}
	if p := read(p1.ID); p.PlanFile {
		t.Fatal("the plan file was kept after it was applied")
	}
	var state struct {
		Versions []struct {
			ID     string
			Serial int64
			Source string
		}
		Lock *struct{ Holder string }
	}
	f.decode(f.call(f.admin, "GET", "/api/iac/environments/"+staging+"/state", nil, 200), &state)
	if len(state.Versions) != 2 || state.Versions[0].Serial != 4 || state.Versions[0].Source != "apply" || state.Lock != nil {
		t.Fatalf("state %+v", state)
	}
	if raw, err := f.app.Jobs.DB.Exec(f.ctx, `SELECT 1 FROM iac_state_versions WHERE state LIKE '%lin-1%'`); err != nil || raw.RowsAffected() != 0 {
		t.Fatal("a state version is stored readable")
	}
	outputs := f.call(f.admin, "GET", "/api/iac/environments/"+staging+"/outputs", nil, 200)
	if !bytes.Contains(outputs, []byte("db.example.com")) || bytes.Contains(outputs, []byte(secret)) {
		t.Fatalf("outputs %s", outputs)
	}
	f.call(f.operator, "GET", "/api/iac/environments/"+staging+"/outputs", nil, 403)

	// Two approvals: the asker approves neither; one person never gives both.
	role := id(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "IaC appliers", "rights": []string{"iac.read", "iac.apply"}}, 200))
	// Approvals belong to the project's workspace: approvers are its members.
	for _, who := range []string{"inc-operator", "inc-viewer"} {
		f.call(f.admin, "POST", "/api/iam/roles/"+role+"/assignments", map[string]any{"principal": "user:" + f.ids[who]}, 200)
		if _, err := f.app.Jobs.DB.Exec(f.ctx, `INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1::uuid,$2::uuid,'operator','test') ON CONFLICT DO NOTHING`, workspaces.DefaultID, f.ids[who]); err != nil {
			t.Fatal(err)
		}
	}
	p2 := plan(production)
	a2 := id(f.call(f.admin, "POST", "/api/iac/runs/"+p2.ID+"/apply", map[string]any{"confirm": "production"}, 202))
	first := read(a2)
	approve(f.admin, first.ApprovalID, 403)
	approve(f.operator, first.ApprovalID, 200)
	second := wait(a2, "waiting")
	for deadline := time.Now().Add(10 * time.Second); second.ApprovalID == first.ApprovalID && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		second = read(a2)
	}
	if second.State != "waiting" || second.ApprovalID == first.ApprovalID || len(second.Approvers) != 1 {
		t.Fatalf("after one approval %+v", second)
	}
	approve(f.operator, second.ApprovalID, 403)
	approve(f.admin, second.ApprovalID, 403)
	approve(f.viewer, second.ApprovalID, 200)
	if r := wait(a2); r.State != "applied" || len(r.Approvers) != 2 {
		t.Fatalf("two approvals %+v", r)
	}

	// A variable changed after the plan: nothing is applied.
	p3 := plan(staging)
	f.call(f.admin, "PUT", "/api/iac/variables/"+variable, map[string]any{"name": "db_password", "kind": "terraform", "source": "value", "sensitive": true, "value": secret + "-new"}, 200)
	a3 := id(f.call(f.admin, "POST", "/api/iac/runs/"+p3.ID+"/apply", map[string]any{"confirm": "staging"}, 202))
	approve(f.admin, read(a3).ApprovalID, 200)
	if r := wait(a3); r.State != "failed" || !strings.Contains(r.Error, "changed since the plan") {
		t.Fatalf("changed variables %+v", r)
	}
	// The Change Calendar holds an apply when it starts.
	p4 := plan(staging)
	gate := f.app.IaC.ChangeGate
	f.app.IaC.ChangeGate = func(context.Context, platform.User, string, string, bool) error {
		return errors.New("a freeze window is open")
	}
	a4 := id(f.call(f.admin, "POST", "/api/iac/runs/"+p4.ID+"/apply", map[string]any{"confirm": "staging"}, 202))
	approve(f.admin, read(a4).ApprovalID, 200)
	if r := wait(a4); r.State != "failed" || !strings.Contains(r.Error, "freeze window") {
		t.Fatalf("held apply %+v", r)
	}
	f.app.IaC.ChangeGate = gate
	// An apply that waits for approval can be cancelled.
	p5 := plan(staging)
	a5 := id(f.call(f.admin, "POST", "/api/iac/runs/"+p5.ID+"/apply", map[string]any{"confirm": "staging"}, 202))
	f.call(f.admin, "POST", "/api/iac/runs/"+a5+"/cancel", nil, 200)
	if r := read(a5); r.State != "cancelled" {
		t.Fatalf("cancelled apply %+v", r)
	}

	// Outcome unknown: an apply whose container started and whose run
	// ended without it is never failed or retried, and keeps the lock.
	var job string
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT job_id FROM iac_runs WHERE id=$1`, a3).Scan(&job)
	f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_runs SET state='running',applying=true,finished_at=NULL WHERE id=$1`, a3)
	f.app.Jobs.DB.Exec(f.ctx, `UPDATE jobs SET interrupted=true WHERE id::text=$1`, job)
	f.app.Jobs.DB.Exec(f.ctx, `INSERT INTO iac_state_locks(environment_id,lock_id,holder,tenant_id) SELECT $1,'run:'||$2,'run:'||$2,tenant_id FROM iac_environments WHERE id=$1`, staging, a3)
	f.app.IaC.Reap(f.ctx)
	if r := read(a3); r.State != "outcome_unknown" || !strings.Contains(r.Error, "not run again") {
		t.Fatalf("interrupted apply %+v", r)
	}
	f.decode(f.call(f.admin, "GET", "/api/iac/environments/"+staging+"/state", nil, 200), &state)
	if state.Lock == nil || state.Lock.Holder != "run:"+a3 {
		t.Fatalf("the lock was dropped: %+v", state.Lock)
	}
	p6 := plan(staging)
	a6 := id(f.call(f.admin, "POST", "/api/iac/runs/"+p6.ID+"/apply", map[string]any{"confirm": "staging"}, 202))
	approve(f.admin, read(a6).ApprovalID, 200)
	if r := wait(a6); r.State != "failed" || !strings.Contains(r.Error, "locked by a WeManageIt apply") || strings.Contains(r.Error, a3) {
		t.Fatalf("apply under a kept lock %+v", r)
	}
	f.call(f.operator, "POST", "/api/iac/environments/"+staging+"/state/unlock", nil, 403)
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state/unlock", nil, 200)

	// The HTTP backend: a state token, a lock, versions in order.
	f.call(f.operator, "POST", "/api/iac/environments/"+staging+"/state-tokens", map[string]any{"name": "laptop"}, 403)
	var token struct{ Token, Path string }
	f.decode(f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state-tokens", map[string]any{"name": "laptop"}, 201), &token)
	backend := func(method, query, password string, body any, want int) []byte {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+token.Path+query, rd)
		req.SetBasicAuth("ci", password)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, query, res.StatusCode, out)
		}
		return out
	}
	backend("GET", "", "wmis_wrong", nil, 401)
	if b := backend("GET", "", token.Token, nil, 200); !bytes.Contains(b, []byte(`"serial": 4`)) && !bytes.Contains(b, []byte(`"serial":4`)) {
		t.Fatalf("backend state %s", b)
	}
	next := map[string]any{"version": 4, "serial": 5, "lineage": "lin-1"}
	backend("POST", "?ID=l1", token.Token, next, 409)
	backend("LOCK", "", token.Token, map[string]any{"ID": "l1", "Who": "ci@example.com"}, 200)
	backend("LOCK", "", token.Token, map[string]any{"ID": "l2"}, 423)
	backend("POST", "?ID=l1", token.Token, map[string]any{"version": 4, "serial": 2, "lineage": "lin-1"}, 409)
	backend("POST", "?ID=l1", token.Token, map[string]any{"version": 4, "serial": 5, "lineage": "other"}, 409)
	backend("POST", "?ID=l1", token.Token, next, 200)
	// While a client holds the lock nobody imports or rolls back.
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state", map[string]any{"state": next, "replace": true}, 409)
	backend("UNLOCK", "", token.Token, map[string]any{"ID": "l1"}, 200)
	backend("DELETE", "", token.Token, nil, 405)

	// Rollback: an earlier version becomes the newest, with the next serial.
	f.decode(f.call(f.admin, "GET", "/api/iac/environments/"+staging+"/state", nil, 200), &state)
	oldest := state.Versions[len(state.Versions)-1]
	f.call(f.operator, "POST", "/api/iac/environments/"+staging+"/state/versions/"+oldest.ID+"/rollback", nil, 403)
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state/versions/"+oldest.ID+"/rollback", nil, 201)
	f.decode(f.call(f.admin, "GET", "/api/iac/environments/"+staging+"/state", nil, 200), &state)
	if state.Versions[0].Source != "rollback" || state.Versions[0].Serial != 6 {
		t.Fatalf("rollback %+v", state.Versions[0])
	}
	f.call(f.operator, "GET", "/api/iac/environments/"+staging+"/state/download", nil, 403)
	if b := f.call(f.admin, "GET", "/api/iac/environments/"+staging+"/state/download", nil, 200); !bytes.Contains(b, []byte("lin-1")) {
		t.Fatalf("download %s", b)
	}
	// An environment that keeps state is not removed by accident.
	f.call(f.admin, "DELETE", "/api/iac/environments/"+staging, nil, 409)
}
