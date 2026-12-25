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
	"time"

	"wemanageit/internal/modules/iac"
	"wemanageit/internal/modules/iac/iactest"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// TestInfrastructureStateGuards covers the IC2 security review with a
// fake Docker engine and provider: a state token client never takes over
// or writes under an apply's lock, learns no lock ID and keeps to its own
// lock; state writes refuse an equal serial with other content and any
// lineage after an empty one; tokens expire, renew and stop with their
// creator's right; downloads need a person who signed in recently; a Safe
// environment changed by a non-administrator is no longer Safe; a missing
// state after an apply, or an apply that ended badly, keeps its lock with
// the state read back; a running apply is stopped by no route and runs
// once; cancelling needs the run's own right; an apply keeps the stricter
// approval rule; apply on merge needs the apply right first.
func TestInfrastructureStateGuards(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	const secret = "db-Pa55word-example-5521"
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
	os.WriteFile(filepath.Join(source, "network", "main.tf"), []byte("variable \"db_password\" {}\n"), 0o600)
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
	stopped := false
	stop := func() {
		if !stopped {
			stopWorker()
			<-workerDone
			stopped = true
		}
	}
	defer stop()
	db := f.app.Jobs.DB
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(f.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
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
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "db_password", "kind": "terraform", "source": "value", "sensitive": true, "value": secret}, 201)
	envInput := func(name string, approvals int, safe bool) map[string]any {
		return map[string]any{"name": name, "runnerKind": "server", "runnerId": runner, "network": "none", "backend": "builtin", "approvals": approvals, "safe": safe}
	}
	staging := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput("staging", 1, true), 201))
	production := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput("production", 2, false), 201))
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state", map[string]any{"state": map[string]any{"version": 4, "serial": 3, "lineage": "lin-1", "resources": []any{}}}, 201)

	// Roles: the operator plans, handles state and manages, but does not
	// apply; the viewer applies. Both are members of the workspace.
	role := func(name string, rights []string, who string) {
		r := id(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": name, "rights": rights}, 200))
		f.call(f.admin, "POST", "/api/iam/roles/"+r+"/assignments", map[string]any{"principal": "user:" + f.ids[who]}, 200)
		exec(`INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1::uuid,$2::uuid,'operator','test') ON CONFLICT DO NOTHING`, workspaces.DefaultID, f.ids[who])
	}
	role("IaC planners", []string{"iac.read", "iac.plan", "iac.manage", "iac.state"}, "inc-operator")
	role("IaC appliers", []string{"iac.read", "iac.apply"}, "inc-viewer")

	// 1. The reviewer's case: a client learns nothing of an apply's lock
	// and cannot write under it or free it.
	applyRun := platform.ID()
	exec(`INSERT INTO iac_state_locks(environment_id,lock_id,holder,tenant_id) SELECT $1,'run:'||$2||':nonce-1','run:'||$2,tenant_id FROM iac_environments WHERE id=$1`, staging, applyRun)
	var token struct {
		ID, Token, Path string
		ExpiresAt       time.Time
	}
	f.decode(f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state-tokens", map[string]any{"name": "ci"}, 201), &token)
	if time.Until(token.ExpiresAt) < 89*24*time.Hour || time.Until(token.ExpiresAt) > 91*24*time.Hour {
		t.Fatalf("token expiry %v", token.ExpiresAt)
	}
	backend := func(method, query string, body any) (int, []byte) {
		t.Helper()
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
	if code != 423 || bytes.Contains(out, []byte(applyRun)) || bytes.Contains(out, []byte("run:")) || bytes.Contains(out, []byte("nonce")) {
		t.Fatalf("423 told %d %s", code, out)
	}
	for _, guess := range []string{"run:" + applyRun, "run:" + applyRun + ":nonce-1", "RUN:" + applyRun} {
		if code, _ := backend("UNLOCK", "", map[string]any{"ID": guess}); code == 200 {
			t.Fatalf("UNLOCK with %s freed the lock", guess)
		}
		if code, _ := backend("POST", "?ID="+guess, map[string]any{"version": 4, "serial": 9, "lineage": "lin-1"}); code == 200 {
			t.Fatalf("POST under %s was stored", guess)
		}
		if code, _ := backend("LOCK", "", map[string]any{"ID": guess}); code != 400 {
			t.Fatalf("a client took the lock ID %s: %d", guess, code)
		}
	}
	var locks, versions int
	db.QueryRow(f.ctx, `SELECT count(*) FROM iac_state_locks WHERE environment_id=$1 AND holder LIKE 'run:%'`, staging).Scan(&locks)
	db.QueryRow(f.ctx, `SELECT count(*) FROM iac_state_versions WHERE environment_id=$1`, staging).Scan(&versions)
	if locks != 1 || versions != 1 {
		t.Fatalf("a client changed the apply's lock or state: %d locks, %d versions", locks, versions)
	}
	// An apply's kept lock is freed only by someone who may apply.
	f.call(f.operator, "POST", "/api/iac/environments/"+staging+"/state/unlock", map[string]any{}, 403)
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state/unlock", map[string]any{}, 200)

	// 10. Client writes: its own lock only, the next serial in the lineage.
	if code, _ := backend("LOCK", "", map[string]any{"ID": "client-1"}); code != 200 {
		t.Fatalf("lock %d", code)
	}
	if code, _ := backend("LOCK", "", map[string]any{"ID": "client-1"}); code != 200 {
		t.Fatalf("relock by the same client %d", code)
	}
	if code, _ := backend("POST", "?ID=client-2", map[string]any{"version": 4, "serial": 4, "lineage": "lin-1"}); code != 409 {
		t.Fatalf("a write under another lock ID: %d", code)
	}
	if code, out := backend("POST", "?ID=client-1", map[string]any{"version": 4, "serial": 3, "lineage": "lin-1", "resources": []any{map[string]any{"x": 1}}}); code != 409 {
		t.Fatalf("same serial, other content: %d %s", code, out)
	}
	if code, _ := backend("POST", "?ID=client-1", map[string]any{"version": 4, "serial": 4, "lineage": "lin-2"}); code != 409 {
		t.Fatalf("another lineage: %d", code)
	}
	if code, out := backend("POST", "?ID=client-1", map[string]any{"version": 4, "serial": 4, "lineage": "lin-1", "resources": []any{}}); code != 200 {
		t.Fatalf("the next serial: %d %s", code, out)
	}
	if code, _ := backend("UNLOCK", "", map[string]any{"ID": "client-1"}); code != 200 {
		t.Fatalf("unlock %d", code)
	}
	// An empty lineage takes nothing after the first write.
	empty := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput("empty", 2, false), 201))
	f.call(f.admin, "POST", "/api/iac/environments/"+empty+"/state", map[string]any{"state": map[string]any{"version": 4, "serial": 1}}, 201)
	f.call(f.admin, "POST", "/api/iac/environments/"+empty+"/state", map[string]any{"state": map[string]any{"version": 4, "serial": 2, "lineage": "taken"}}, 409)
	f.call(f.admin, "POST", "/api/iac/environments/"+empty+"/state", map[string]any{"state": map[string]any{"version": 4, "serial": 1, "lineage": "", "resources": []any{1}}, "replace": true}, 409)
	// Tokens expire, renew, and stop with their creator's right.
	exec(`UPDATE iac_state_tokens SET expires_at=now()-interval '1 minute' WHERE id=$1`, token.ID)
	if code, _ := backend("GET", "", nil); code != 401 {
		t.Fatalf("an expired token: %d", code)
	}
	f.call(f.admin, "POST", "/api/iac/state-tokens/"+token.ID+"/renew", map[string]any{"days": 400}, 400)
	f.call(f.admin, "POST", "/api/iac/state-tokens/"+token.ID+"/renew", map[string]any{"days": 30}, 200)
	if code, _ := backend("GET", "", nil); code != 200 {
		t.Fatalf("a renewed token: %d", code)
	}
	exec(`UPDATE iac_state_tokens SET created_by_id=$2 WHERE id=$1`, token.ID, f.ids["inc-viewer"])
	if code, _ := backend("GET", "", nil); code != 401 {
		t.Fatalf("a token whose creator lost the right: %d", code)
	}

	// 5. Downloads: a person who signed in recently, never an API key.
	f.call(f.admin, "GET", "/api/iac/environments/"+staging+"/state/download", nil, 200)
	exec(`UPDATE sessions SET authenticated_at=now()-interval '1 hour'`)
	if code := rawStatus(t, f.admin, "GET", f.srv.URL+"/api/iac/environments/"+staging+"/state/download", nil); code == 200 {
		t.Fatal("a download without a recent sign-in")
	}
	exec(`UPDATE sessions SET authenticated_at=now()`)
	if code := rawStatus(t, f.admin, "GET", f.srv.URL+"/api/iac/environments/"+staging+"/state/download", map[string]string{"Authorization": "Bearer wmi_example"}); code == 200 {
		t.Fatal("a download with an API key")
	}
	var audited int
	db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='iac.state.download'`).Scan(&audited)
	if audited < 2 {
		t.Fatalf("downloads audited %d", audited)
	}

	// 2. A non-administrator pointing a Safe environment elsewhere ends Safe.
	type envView struct {
		ID      string
		Safe    bool
		Version int
	}
	var env envView
	readEnv := func(want string) envView {
		t.Helper()
		var p struct{ Environments []envView }
		f.decode(f.call(f.admin, "GET", "/api/iac/projects/"+project, nil, 200), &p)
		for _, e := range p.Environments {
			if e.ID == want {
				return e
			}
		}
		t.Fatalf("environment %s not listed", want)
		return envView{}
	}
	env = readEnv(staging)
	moved := envInput("staging-renamed", 1, true)
	moved["version"] = env.Version
	f.call(f.operator, "PUT", "/api/iac/environments/"+staging, moved, 200)
	env = readEnv(staging)
	if env.Safe {
		t.Fatal("a non-administrator's change kept the environment Safe")
	}
	back := envInput("staging", 1, true)
	back["version"] = env.Version
	f.call(f.admin, "PUT", "/api/iac/environments/"+staging, back, 200)
	f.call(f.operator, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "token", "kind": "env", "source": "value", "sensitive": true, "value": "x"}, 201)
	env = readEnv(staging)
	if env.Safe {
		t.Fatal("a non-administrator's secret variable kept the environment Safe")
	}
	back["version"] = env.Version
	f.call(f.admin, "PUT", "/api/iac/environments/"+staging, back, 200)

	type runView struct {
		ID, State, Error, Kind, ApprovalID, JobID string
		Approvers                                 []string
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
	applyNow := func(p runView) runView {
		t.Helper()
		a := id(f.call(f.admin, "POST", "/api/iac/runs/"+p.ID+"/apply", map[string]any{"confirm": "staging"}, 202))
		f.call(f.admin, "POST", "/api/approvals/"+read(a).ApprovalID+"/approve", map[string]any{}, 200)
		return wait(a)
	}

	// 4. No state after the apply: outcome unknown, the lock kept.
	p1 := plan(staging)
	engine.Tool = func(files map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Logs: "WMI_STEP apply\nApply complete!\nWMI_APPLY_DONE\n", Files: map[string][]byte{"/work/.wmi-out/outputs.json": []byte("{}")}}
	}
	if r := applyNow(p1); r.State != "outcome_unknown" || !strings.Contains(r.Error, "could not be read back") {
		t.Fatalf("no state back %+v", r)
	}
	db.QueryRow(f.ctx, `SELECT count(*) FROM iac_state_locks WHERE environment_id=$1`, staging).Scan(&locks)
	if locks != 1 {
		t.Fatal("the lock was freed after an unknown outcome")
	}
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state/unlock", map[string]any{}, 200)
	// The runner's Server drops mid-apply: Outcome Unknown with the lock
	// kept, not a failure or a hang; once it is back, Reap reads the state
	// from the stopped container and keeps it, marked interrupted.
	engine.Tool = iactest.FakeProvider
	pd := plan(staging)
	engine.Tool = func(files map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Logs: "WMI_STEP apply\n", Offline: true,
			Files: map[string][]byte{"/work/.wmi-state/terraform.tfstate": []byte(`{"version":4,"serial":5,"lineage":"lin-1","resources":[]}`)}}
	}
	if r := applyNow(pd); r.State != "outcome_unknown" {
		t.Fatalf("a dropped Server %+v", r)
	}
	db.QueryRow(f.ctx, `SELECT count(*) FROM iac_state_locks WHERE environment_id=$1`, staging).Scan(&locks)
	if locks != 1 {
		t.Fatal("the lock was freed after the Server dropped")
	}
	engine.SetOffline(false)
	// The run says how it ended a moment before its execution does, and Reap
	// leaves a run alone while its execution is going. It also returns at
	// once while the leader's own round is under way. So: until it is done.
	var rescued string
	for until := time.Now().Add(time.Minute); rescued != "interrupted"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("the state was not rescued once the Server was back: newest from %q", rescued)
		}
		f.app.IaC.Reap(f.ctx)
		if err := db.QueryRow(f.ctx, `SELECT source FROM iac_state_versions WHERE environment_id=$1 ORDER BY created_at DESC LIMIT 1`, staging).Scan(&rescued); err != nil {
			t.Fatal(err)
		}
	}
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state/unlock", map[string]any{}, 200)
	// An apply that ended badly: its state is read back and kept, marked.
	engine.Tool = iactest.FakeProvider
	p2 := plan(staging)
	engine.Tool = func(files map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Exit: 1, Files: map[string][]byte{"/work/.wmi-state/terraform.tfstate": []byte(`{"version":4,"serial":5,"lineage":"lin-1","resources":[]}`)}}
	}
	if r := applyNow(p2); r.State != "outcome_unknown" {
		t.Fatalf("a bad end %+v", r)
	}
	var from string
	db.QueryRow(f.ctx, `SELECT source FROM iac_state_versions WHERE environment_id=$1 ORDER BY created_at DESC LIMIT 1`, staging).Scan(&from)
	if from != "interrupted" {
		t.Fatalf("the newest version is from %q", from)
	}
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state/unlock", map[string]any{}, 200)

	// 7. An apply runs once: its execution again finds nothing to run.
	engine.Tool = iactest.FakeProvider
	p3 := plan(staging)
	done := applyNow(p3)
	if done.State != "applied" {
		t.Fatalf("apply %+v", done)
	}
	db.QueryRow(f.ctx, `SELECT count(*) FROM iac_state_versions WHERE environment_id=$1`, staging).Scan(&versions)
	ran := len(engine.Containers())
	var adminID string
	db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&adminID)
	admin := platform.User{ID: adminID, Username: "inc-admin", Role: "admin"}
	// The apply's own execution ends just after its run is marked applied.
	var doneJob string
	db.QueryRow(f.ctx, `SELECT job_id FROM iac_runs WHERE id=$1`, done.ID).Scan(&doneJob)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if got, _ := f.app.Jobs.Get(f.ctx, doneJob); got.State != "pending" && got.State != "running" {
			break
		}
	}
	j, err := f.app.Jobs.Enqueue(platform.WithUser(f.ctx, admin), admin, iac.ApplyKind, "iac-run:"+done.ID, "again", map[string]string{"runId": done.ID})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if got, _ := f.app.Jobs.Get(f.ctx, j.ID); got.State != "pending" && got.State != "running" {
			break
		}
	}
	var after int
	db.QueryRow(f.ctx, `SELECT count(*) FROM iac_state_versions WHERE environment_id=$1`, staging).Scan(&after)
	again, _ := f.app.Jobs.Get(f.ctx, j.ID)
	if r := read(done.ID); r.State != "applied" || after != versions || len(engine.Containers()) != ran || !strings.Contains(again.Output, "already started") {
		t.Fatalf("an apply ran again: %+v, %d versions, %d containers: %s", r, after, len(engine.Containers()), again.Output)
	}

	// 8. The approval rule the apply was asked under holds when the
	// environment is weakened, and approvers are told apart by account.
	p4 := plan(production)
	a4 := id(f.call(f.admin, "POST", "/api/iac/runs/"+p4.ID+"/apply", map[string]any{"confirm": "production"}, 202))
	env = readEnv(production)
	weaker := envInput("production", 1, false)
	weaker["version"] = env.Version
	f.call(f.admin, "PUT", "/api/iac/environments/"+production, weaker, 200)
	first := read(a4)
	f.call(f.viewer, "POST", "/api/approvals/"+first.ApprovalID+"/approve", map[string]any{}, 200)
	second := wait(a4, "waiting")
	for deadline := time.Now().Add(10 * time.Second); second.ApprovalID == first.ApprovalID && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		second = read(a4)
	}
	if second.State != "waiting" || second.ApprovalID == first.ApprovalID {
		t.Fatalf("the weakened rule let one approval apply: %+v", second)
	}
	// The same account under another name still counts once.
	exec(`UPDATE users SET username='inc-viewer-2' WHERE id=$1`, f.ids["inc-viewer"])
	f.call(f.viewer, "POST", "/api/approvals/"+second.ApprovalID+"/approve", map[string]any{}, 403)
	exec(`UPDATE users SET username='inc-viewer' WHERE id=$1`, f.ids["inc-viewer"])

	// 9. Cancelling needs the right of the run's kind.
	f.call(f.operator, "POST", "/api/iac/runs/"+a4+"/cancel", map[string]any{}, 403)
	f.call(f.admin, "POST", "/api/iac/runs/"+a4+"/cancel", map[string]any{}, 200)

	// Apply on merge asks nothing when the person the plan ran as may not
	// apply.
	push := platform.ID()
	exec(`INSERT INTO iac_runs(id,project_id,environment_id,trigger,started_by,started_by_id,tenant_id) SELECT $1,project_id,id,'push','inc-operator',$2,tenant_id FROM iac_environments WHERE id=$3`,
		push, f.ids["inc-operator"], production)
	exec(`UPDATE iac_environments SET apply_on_merge=true WHERE id=$1`, production)
	// Queued as a push plan is: the operator, raised by the plan right.
	planner := platform.User{ID: f.ids["inc-operator"], Username: "inc-operator", Role: "admin"}
	pctx := platform.WithUser(platform.WithDelegation(f.ctx, platform.Delegation{Grant: "right:iac.plan", Role: "operator"}), planner)
	pj, err := f.app.Jobs.Enqueue(pctx, planner, iac.Kind, "iac-run:"+push, "push", map[string]string{"runId": push})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE iac_runs SET job_id=$2 WHERE id=$1`, push, pj.ID)
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if got, _ := f.app.Jobs.Get(f.ctx, pj.ID); got.State != "pending" && got.State != "running" {
			break
		}
	}
	if r := read(push); r.State != "planned" {
		got, _ := f.app.Jobs.Get(f.ctx, pj.ID)
		t.Fatalf("push plan %+v: job %s %s", r, got.State, got.Output)
	}
	var asked int
	db.QueryRow(f.ctx, `SELECT count(*) FROM iac_runs WHERE plan_run_id=$1`, push).Scan(&asked)
	if asked != 0 {
		t.Fatal("an apply was asked for as someone who may not apply")
	}

	// 6. A running apply is stopped by no route.
	stop()
	running := platform.ID()
	exec(`INSERT INTO iac_runs(id,project_id,environment_id,trigger,started_by,started_by_id,tenant_id,kind,state,applying) SELECT $1,project_id,id,'manual','inc-admin','x',tenant_id,'apply','queued',true FROM iac_environments WHERE id=$2`,
		running, production)
	rj, err := f.app.Jobs.Enqueue(platform.WithUser(f.ctx, admin), admin, iac.ApplyKind, "iac-run:"+running, "apply", map[string]string{"runId": running})
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE iac_runs SET job_id=$2 WHERE id=$1`, running, rj.ID)
	f.call(f.admin, "POST", "/api/iac/runs/"+running+"/cancel", map[string]any{}, 409)
	if body := f.call(f.admin, "POST", "/api/jobs/"+rj.ID+"/cancel", map[string]any{}, 409); !bytes.Contains(body, []byte("cannot be stopped")) {
		t.Fatalf("the Executions API: %s", body)
	}
	// One that has not started is cancelled, and its execution then too.
	exec(`UPDATE iac_runs SET applying=false WHERE id=$1`, running)
	f.call(f.admin, "POST", "/api/iac/runs/"+running+"/cancel", map[string]any{}, 200)
	if got, _ := f.app.Jobs.Get(f.ctx, rj.ID); got.State != "cancelled" {
		t.Fatalf("the execution of a cancelled apply is %s", got.State)
	}
}

// rawStatus sends a request with c's cookies and extra headers.
func rawStatus(t *testing.T, c *http.Client, method, url string, headers map[string]string) int {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}
