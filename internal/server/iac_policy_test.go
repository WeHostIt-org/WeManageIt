package server

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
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
)

// TestInfrastructurePolicies covers phase IC4 (docs/IAC.md) with a fake
// Docker engine: administrators' Rego policies block an apply until a
// failing one is waived (by an administrator, until a date, audited), a
// waiver that ends stops the apply when it starts, a repository's own
// policies only add failures and are never waived, a plan carries its
// cost estimate, and a scheduled plan that finds changes opens a drift
// report and alert, which is accepted or reconciled by a person and
// resolves when nothing differs. Nothing here reaches a real engine,
// registry or cloud.
func TestInfrastructurePolicies(t *testing.T) {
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
	os.WriteFile(filepath.Join(source, "network", "main.tf"), []byte("variable \"db_password\" {}\n"), 0o600)
	os.WriteFile(filepath.Join(source, "network", ".terraform.lock.hcl"), []byte("# lock\n"), 0o600)
	gitCmd(source, "add", ".")
	gitCmd(source, "commit", "-m", "network")
	gitCmd(source, "clone", "--bare", source, bare)

	engine := iactest.NewTLS()
	defer engine.Close()
	engine.Tool = iactest.FakeProvider
	// A busy machine takes longer than Core's two seconds to start and run
	// a policy's process. TestRegoPolicy covers the limit itself.
	t.Cleanup(iac.SetPolicyTimeout(30 * time.Second))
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

	// Policies: administrators only, checked when saved.
	rego := "package wmi\n\ndeny contains msg if {\n\tsome c in input.changes\n\tc.address == \"fake_network.edge\"\n\tmsg := sprintf(\"%s may not be replaced\", [c.address])\n}\n"
	f.call(f.operator, "POST", "/api/iac/policies", map[string]any{"name": "No edge replace", "rego": rego, "enforcement": "deny", "enabled": true}, 403)
	f.call(f.admin, "POST", "/api/iac/policies", map[string]any{"name": "Fetches", "rego": "package wmi\ndeny contains x if { x := http.send({\"method\": \"get\", \"url\": \"https://example.com\"}).body }", "enforcement": "deny", "enabled": true}, 400)
	f.call(f.admin, "POST", "/api/iac/policies", map[string]any{"name": "Wrong package", "rego": "package other\n", "enforcement": "deny", "enabled": true}, 400)
	// Policies are scoped by environment ID: a name is refused (regression:
	// a name matched every environment of that name, in any project).
	f.call(f.admin, "POST", "/api/iac/policies", map[string]any{"name": "By name", "rego": rego, "enforcement": "deny", "environments": []string{"staging"}, "enabled": true}, 400)
	f.call(f.admin, "POST", "/api/iac/policies", map[string]any{"name": "Unknown", "rego": rego, "enforcement": "deny", "environments": []string{"7d4f3a3e-6a7b-4c51-9d0e-1f2a3b4c5d6e"}, "enabled": true}, 400)
	// Regression: json.match_schema read Core's own files.
	f.call(f.admin, "POST", "/api/iac/policies", map[string]any{"name": "Schema", "rego": "package wmi\ndeny contains x if { x := json.match_schema({}, {\"`$ref\": \"file:///etc/passwd\"}) }", "enforcement": "deny", "enabled": true}, 400)
	policy := id(f.call(f.admin, "POST", "/api/iac/policies", map[string]any{"name": "No edge replace", "rego": rego, "enforcement": "deny", "environments": []string{staging}, "enabled": true}, 201))
	var saved []struct {
		Name                           string
		Environments, EnvironmentNames []string
	}
	f.decode(f.call(f.admin, "GET", "/api/iac/policies", nil, 200), &saved)
	if len(saved) != 1 || len(saved[0].Environments) != 1 || saved[0].Environments[0] != staging || len(saved[0].EnvironmentNames) != 1 || !strings.HasSuffix(saved[0].EnvironmentNames[0], " / staging") {
		t.Fatalf("policies %+v", saved)
	}
	f.call(f.admin, "POST", "/api/iac/policies", map[string]any{"name": "Cost note", "rego": "package wmi\nwarn contains \"costly\" if { to_number(input.cost.diff) > 10 }", "enforcement": "warn", "enabled": true}, 201)

	type runView struct {
		ID, State, Error, ApprovalID string
		Cost                         *struct {
			Monthly, Diff, Currency string
			Resources               []struct{ Name string }
		}
	}
	read := func(run string) runView {
		var r runView
		f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+run, nil, 200), &r)
		return r
	}
	wait := func(run string) runView {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if r := read(run); r.State != "queued" && r.State != "running" && r.State != "waiting" {
				return r
			}
		}
		t.Fatalf("run %s did not finish", run)
		return runView{}
	}
	type result struct {
		Name, Source, Outcome string
		Messages              []string
	}
	results := func(run string) map[string]string {
		var list []result
		f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+run+"/policies", nil, 200), &list)
		out := map[string]string{}
		for _, r := range list {
			out[r.Source+":"+r.Name] = r.Outcome
		}
		return out
	}
	// plan plans staging. Each policy runs in a child process, which a busy
	// runner can stop; that fails the policy closed. No plan here expects an
	// error, so one with an error plans again.
	plan := func() runView {
		t.Helper()
		for attempt := 1; ; attempt++ {
			p := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/plan", map[string]string{}, 202)))
			var list []result
			f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+p.ID+"/policies", nil, 200), &list)
			slow := false
			for _, r := range list {
				if r.Outcome == "error" {
					slow = true
				}
			}
			if !slow || attempt == 3 {
				return p
			}
			t.Logf("plan %d: a policy could not be evaluated (%+v), planning again", attempt, list)
		}
	}

	p1 := plan()
	if p1.State != "planned" {
		t.Fatalf("plan %+v", p1)
	}
	// The plan carries its estimate: totals and the costliest resources.
	if p1.Cost == nil || p1.Cost.Monthly != "142.50" || p1.Cost.Diff != "42.50" || len(p1.Cost.Resources) != 2 {
		t.Fatalf("cost %+v", p1.Cost)
	}
	if got := results(p1.ID); got["admin:No edge replace"] != "fail" || got["admin:Cost note"] != "warn" {
		t.Fatalf("results %v", got)
	}
	// A failing enforced policy blocks the apply.
	if b := f.call(f.admin, "POST", "/api/iac/runs/"+p1.ID+"/apply", map[string]any{"confirm": "staging"}, 400); !strings.Contains(string(b), "No edge replace") {
		t.Fatalf("blocked apply %s", b)
	}

	// Waivers: administrators, a reason and an end within 90 days.
	waiver := map[string]any{"policyId": policy, "environmentId": staging, "reason": "Planned edge move", "expiresAt": time.Now().Add(24 * time.Hour)}
	f.call(f.operator, "POST", "/api/iac/waivers", waiver, 403)
	f.call(f.admin, "POST", "/api/iac/waivers", map[string]any{"policyId": policy, "environmentId": staging, "reason": "x", "expiresAt": time.Now().Add(time.Hour)}, 400)
	f.call(f.admin, "POST", "/api/iac/waivers", map[string]any{"policyId": policy, "environmentId": staging, "reason": "Too long", "expiresAt": time.Now().Add(100 * 24 * time.Hour)}, 400)
	w1 := id(f.call(f.admin, "POST", "/api/iac/waivers", waiver, 201))
	if got := results(p1.ID); got["admin:No edge replace"] != "waived" {
		t.Fatalf("waived %v", got)
	}
	a1 := id(f.call(f.admin, "POST", "/api/iac/runs/"+p1.ID+"/apply", map[string]any{"confirm": "staging"}, 202))
	// A waiver revoked before the apply starts stops it.
	f.call(f.admin, "POST", "/api/iac/waivers/"+w1+"/revoke", nil, 200)
	f.call(f.admin, "POST", "/api/approvals/"+read(a1).ApprovalID+"/approve", map[string]any{}, 200)
	if r := wait(a1); r.State != "failed" || !strings.Contains(r.Error, "Policies fail") {
		t.Fatalf("apply after the waiver ended %+v", r)
	}
	var audited int
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('iac.policy.waive','iac.policy.waiver_revoke')`).Scan(&audited)
	if audited != 2 {
		t.Fatalf("%d waiver audit entries", audited)
	}

	// A repository's policy adds a failure that no waiver lifts.
	os.MkdirAll(filepath.Join(source, "network", "policy"), 0o700)
	os.WriteFile(filepath.Join(source, "network", "policy", "db.rego"), []byte("package wmi\ndeny contains \"no new databases\" if { some c in input.changes; c.type == \"fake_database\"; c.action == \"create\" }\n"), 0o600)
	gitCmd(source, "add", ".")
	gitCmd(source, "commit", "-m", "policy")
	gitCmd(source, "push", bare, "main")
	f.call(f.admin, "POST", "/api/iac/waivers", waiver, 201)
	p2 := plan()
	if got := results(p2.ID); got["repository:db.rego"] != "fail" || got["admin:No edge replace"] != "waived" {
		var list []result
		f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+p2.ID+"/policies", nil, 200), &list)
		t.Fatalf("repository results %v (%+v)", got, list)
	}
	if b := f.call(f.admin, "POST", "/api/iac/runs/"+p2.ID+"/apply", map[string]any{"confirm": "staging"}, 400); !strings.Contains(string(b), "db.rego") {
		t.Fatalf("repository policy did not block %s", b)
	}

	// Drift: a scheduled plan that finds changes opens a report and an
	// alert naming only the project, environment and count.
	var env struct{ Version int }
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT version FROM iac_environments WHERE id=$1`, staging).Scan(&env.Version)
	envInput["scheduleHours"], envInput["version"] = 6, env.Version
	f.call(f.admin, "PUT", "/api/iac/environments/"+staging, envInput, 200)
	scheduled := func() string {
		t.Helper()
		if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_environments SET schedule_next=now()-interval '1 minute' WHERE id=$1`, staging); err != nil {
			t.Fatal(err)
		}
		f.app.IaC.Reap(f.ctx)
		var sid string
		f.app.Jobs.DB.QueryRow(f.ctx, `SELECT id::text FROM iac_runs WHERE environment_id=$1 AND trigger='schedule' ORDER BY created_at DESC LIMIT 1`, staging).Scan(&sid)
		if sid == "" {
			t.Fatal("the schedule did not start a run")
		}
		return wait(sid).State
	}
	if s := scheduled(); s != "planned" {
		t.Fatalf("scheduled plan %s", s)
	}
	var sched struct{ Output string }
	var sid string
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT id::text FROM iac_runs WHERE environment_id=$1 AND trigger='schedule' ORDER BY created_at DESC LIMIT 1`, staging).Scan(&sid)
	f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+sid, nil, 200), &sched)
	type drift struct {
		ID, State, EnvironmentID, ReconcileRunID string
		Changes                                  int
		Resources                                []string
		UpdatedAt                                time.Time
	}
	reports := func(state string) []drift {
		var list []drift
		f.decode(f.call(f.admin, "GET", "/api/iac/drift?state="+state, nil, 200), &list)
		return list
	}
	open := reports("open")
	if len(open) != 1 || open[0].Changes != 2 || len(open[0].Resources) != 2 {
		t.Fatalf("drift %+v\n%s", open, sched.Output)
	}
	alert := func() (bool, string) {
		var resolved *time.Time
		var title, message string
		if err := f.app.Jobs.DB.QueryRow(f.ctx, `SELECT resolved_at,title,message FROM alerts WHERE key=$1 AND type='iac_drift_detected' ORDER BY started_at DESC LIMIT 1`,
			"iac-drift:"+staging).Scan(&resolved, &title, &message); err != nil {
			t.Fatalf("drift alert: %v", err)
		}
		return resolved == nil, title + " " + message
	}
	if on, text := alert(); !on || strings.Contains(text, "Pa55") || strings.Contains(text, "fake_") {
		t.Fatalf("alert %v %q", on, text)
	}
	// The same drift again keeps one report.
	scheduled()
	if len(reports("current")) != 1 {
		t.Fatal("the same drift opened a second report")
	}
	// Accepting needs the apply right, a note and 1 to 90 days.
	f.call(f.operator, "POST", "/api/iac/drift/"+open[0].ID+"/accept", map[string]any{"note": "Known", "days": 7}, 403)
	f.call(f.admin, "POST", "/api/iac/drift/"+open[0].ID+"/accept", map[string]any{"note": "Known", "days": 120}, 400)
	// Regression: a report that changed since it was read is not accepted,
	// and nothing is closed.
	f.call(f.admin, "POST", "/api/iac/drift/"+open[0].ID+"/accept", map[string]any{"note": "Known", "days": 7, "updatedAt": open[0].UpdatedAt.Add(-time.Second)}, 409)
	if on, _ := alert(); !on || len(reports("open")) != 1 {
		t.Fatal("a refused accept closed the drift")
	}
	f.call(f.admin, "POST", "/api/iac/drift/"+open[0].ID+"/accept", map[string]any{"note": "Known", "days": 7}, 200)
	if on, _ := alert(); on {
		t.Fatal("accepted drift kept its alert open")
	}
	if r := reports("accepted"); len(r) != 1 {
		t.Fatalf("accepted %+v", r)
	}
	// Reconcile starts a plan as the person; applying it needs Approvals.
	rec := id(f.call(f.admin, "POST", "/api/iac/drift/"+open[0].ID+"/reconcile", nil, 202))
	if r := wait(rec); r.State != "planned" {
		t.Fatalf("reconcile plan %+v", r)
	}
	if r := reports("all"); r[0].ReconcileRunID != rec {
		t.Fatalf("reconcile run not kept %+v", r)
	}
	// A scheduled plan that finds nothing different resolves the drift.
	engine.Tool = func(files map[string][]byte) iactest.Outcome {
		out := iactest.FakeProvider(files)
		out.Files["/work/.wmi-out/plan.json"] = []byte(`{"format_version":"1.2","resource_changes":[]}`)
		return out
	}
	scheduled()
	if r := reports("current"); len(r) != 0 {
		t.Fatalf("drift not resolved %+v", r)
	}
	var applies int
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT count(*) FROM iac_runs WHERE environment_id=$1 AND kind='apply' AND state='applied'`, staging).Scan(&applies)
	if applies != 0 {
		t.Fatal("drift applied something by itself")
	}

	// Regression: past 50 enabled policies some were skipped. Saving one
	// more is refused, and a plan with more errors rather than skip any.
	for i := range 48 {
		if _, err := f.app.Jobs.DB.Exec(f.ctx, `INSERT INTO iac_policies(name,rego,enforcement,enabled) VALUES($1,'package wmi','warn',true)`, fmt.Sprintf("filler %02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	f.call(f.admin, "POST", "/api/iac/policies", map[string]any{"name": "One too many", "rego": "package wmi\n", "enforcement": "deny", "enabled": true}, 400)
	f.call(f.admin, "POST", "/api/iac/policies", map[string]any{"name": "Off", "rego": "package wmi\n", "enforcement": "deny", "enabled": false}, 201)
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_policies SET enabled=true WHERE name='Off'`); err != nil {
		t.Fatal(err)
	}
	over := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/plan", map[string]string{}, 202)))
	if over.State != "failed" || !strings.Contains(over.Error, "More than 50") {
		t.Fatalf("plan past 50 policies %+v", over)
	}
}
