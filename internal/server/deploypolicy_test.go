package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/deploypolicy"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// fakeRunning stands in for the agents' reports of what runs.
type fakeRunning struct {
	mu   sync.Mutex
	list []map[string]any
}

func (f *fakeRunning) Saved(context.Context) ([]compliance.SavedStack, error) { return nil, nil }
func (f *fakeRunning) Containers(context.Context, string) ([]map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.list, nil
}

// TestDeployPolicies covers deploy policies through the API and at the
// places that deploy: who may change them, a real stack deployment that is
// refused, scopes, approvals, exceptions and their end, the override and
// its limits, tenants, what already runs, and the audit trail.
func TestDeployPolicies(t *testing.T) {
	incidentFixtureFor = 15 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	running := &fakeRunning{}
	f := newIncidentFixtureWith(t, func(a *App) { a.Compliance.Stacks = running })
	db, ctx := f.app.Incidents.DB, f.ctx
	workerCtx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.app.Jobs.Run(workerCtx) }()
	t.Cleanup(func() { stop(); <-done })
	job := func(id string) (string, string) {
		t.Helper()
		var s struct{ State, Output string }
		for ctx.Err() == nil {
			f.decode(f.call(f.admin, "GET", "/api/jobs/"+id, nil, 200), &s)
			if s.State == "succeeded" || s.State == "failed" || s.State == "cancelled" {
				return s.State, s.Output
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the job did not finish")
		return "", ""
	}
	type obj = map[string]any
	rule := func(id, mode string, values ...string) obj { return obj{"rule": id, "mode": mode, "values": values} }
	policy := func(name string, scope obj, rules ...obj) compliance.DeployPolicy {
		t.Helper()
		var p compliance.DeployPolicy
		f.decode(f.call(f.admin, "POST", "/api/deploy-policies", obj{"name": name, "scope": scope, "rules": rules}, 201), &p)
		return p
	}

	// Rights and input.
	base := obj{"name": "Baseline", "rules": []obj{rule("privileged", "block")}}
	f.call(f.operator, "POST", "/api/deploy-policies", base, 403)
	f.call(f.viewer, "POST", "/api/deploy-policies", base, 403)
	f.call(f.viewer, "POST", "/api/deploy-policies/run", nil, 403)
	for _, bad := range []obj{{"name": "x", "rules": []obj{rule("privileged", "block")}}, {"name": "Empty", "rules": []obj{}}, {"name": "Odd", "rules": []obj{rule("nope", "block")}},
		{"name": "Odd", "rules": []obj{rule("privileged", "block")}, "scope": obj{"tenants": "chosen"}}, {"name": "Odd", "rules": []obj{rule("privileged", "block")}, "scope": obj{"labels": []string{"a b"}}}} {
		f.call(f.admin, "POST", "/api/deploy-policies", bad, 400)
	}
	main := policy("Baseline", obj{}, rule("privileged", "block"), rule("image-tag", "warn", "latest"), rule("mounts", "approve", "/var/run/docker.sock"))
	f.call(f.admin, "POST", "/api/deploy-policies", base, 409)
	var rules compliance.DeployRules
	f.decode(f.call(f.viewer, "GET", "/api/deploy-policies/rules", nil, 200), &rules)
	if len(rules.Rules) != len(deploypolicy.Rules) || len(rules.Packs) != 3 {
		t.Fatalf("%d rules, %d packs", len(rules.Rules), len(rules.Packs))
	}
	if rules.Manage || rules.Override {
		t.Fatal("a viewer is told they may change policies")
	}

	// Check Policy: anyone who reads, nothing recorded, no value shown.
	compose := "services:\n  web:\n    image: example/shop:1\n    privileged: ${ROOT}\n"
	check := func(body obj) compliance.DeployCheckResult {
		t.Helper()
		var r compliance.DeployCheckResult
		f.decode(f.call(f.viewer, "POST", "/api/deploy-policies/check", body, 200), &r)
		return r
	}
	if r := check(obj{"name": "shop", "files": []string{compose}, "envFile": "ROOT=true"}); r.Outcome != "block" || len(r.Violations) != 1 || r.Violations[0].Rule != "privileged" || r.Violations[0].Fix == "" {
		t.Fatalf("%+v", r)
	}
	if r := check(obj{"files": []string{compose}, "envFile": "ROOT=false"}); r.Outcome != "pass" || len(r.Policies) != 1 {
		t.Fatalf("%+v", r)
	}
	if r := check(obj{"files": []string{compose}, "draft": obj{"rules": []obj{rule("memory-limit", "warn")}}}); r.Outcome != "warn" {
		t.Fatalf("%+v", r)
	}
	f.call(f.viewer, "POST", "/api/deploy-policies/check", obj{"files": []string{"a: [}"}}, 400)
	f.call(f.viewer, "POST", "/api/deploy-policies/check", obj{"files": []string{compose}, "environmentId": platform.ID()}, 404)

	// A real deployment is refused before Docker is reached.
	var stack struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/stacks", obj{"environmentId": f.env, "name": "shop", "definition": "services:\n  web:\n    image: example/shop:1\n    privileged: true\n"}, 200), &stack)
	var started struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/stacks/"+stack.ID+"/deploy", obj{}, 202), &started)
	if state, output := job(started.ID); state != "failed" || !strings.Contains(output, "Blocked by deploy policy") || !strings.Contains(output, "web: runs privileged") {
		t.Fatalf("%s: %s", state, output)
	}

	// Approve: exactly this content on this server.
	env := environments.Environment{ID: f.env, Name: "prod"}
	user := platform.WithUser(ctx, platform.User{ID: f.ids["inc-operator"], Username: "inc-operator", Role: "operator"})
	deploy := func(name, file string, vars map[string]string) error {
		return f.app.Compliance.DeployAdmission(user, env, compliance.Deployment{Project: name, Source: deploypolicy.Source{Files: []string{file}, Variables: vars}}, io.Discard)
	}
	socket := "services:\n  web:\n    image: example/shop:1\n    volumes: ['${SOCK}:/x']\n"
	if err := deploy("shop", socket, map[string]string{"SOCK": "/run/docker.sock"}); err == nil || !strings.Contains(err.Error(), "Waiting for approval") {
		t.Fatalf("approve: %v", err)
	}
	var held string
	if err := db.QueryRow(ctx, `SELECT id::text FROM compliance_admissions WHERE outcome='approval' AND hook='deploy'`).Scan(&held); err != nil {
		t.Fatal(err)
	}
	f.app.Compliance.ApprovalResolved(ctx, approvals.Approval{Kind: "compliance", RunID: held, Key: "admission", State: "approved", Responder: "inc-admin"})
	if err := deploy("shop", socket, map[string]string{"SOCK": "/run/docker.sock"}); err != nil {
		t.Fatalf("approved: %v", err)
	}
	if err := deploy("shop", socket, map[string]string{"SOCK": "/var/run"}); err == nil {
		t.Fatal("an approval let another value of the variable through")
	}

	// Override: an administrator's, for that change, with a reason.
	root := "services:\n  web:\n    image: example/shop:1\n    privileged: true\n"
	if deploy("shop", root, nil) == nil {
		t.Fatal("privileged was let through")
	}
	var decisions []compliance.Admission
	f.decode(f.call(f.operator, "GET", "/api/deploy-policies/decisions", nil, 200), &decisions)
	if len(decisions) == 0 || decisions[0].Outcome != "blocked" || decisions[0].Breaches[0].Item != "web" {
		t.Fatalf("%+v", decisions)
	}
	over := "/api/deploy-policies/decisions/" + decisions[0].ID + "/override"
	f.call(f.operator, "POST", over, obj{"reason": "The shop is down"}, 403)
	f.call(f.admin, "POST", over, obj{"reason": "short"}, 400)
	f.call(f.admin, "POST", over, obj{"reason": "The shop is down"}, 201)
	if err := deploy("shop", root, nil); err != nil {
		t.Fatalf("overridden: %v", err)
	}
	if deploy("shop", root+"    cap_add: [CHOWN]\n", nil) == nil || deploy("blog", root, nil) == nil {
		t.Fatal("an override let another change through")
	}
	if _, err := db.Exec(ctx, `UPDATE compliance_admissions SET approved_until=now()-interval '1 second' WHERE outcome='overridden'`); err != nil {
		t.Fatal(err)
	}
	if deploy("shop", root, nil) == nil {
		t.Fatal("an override outlived its hour")
	}
	// An override needs a recent sign-in.
	if _, err := db.Exec(ctx, `UPDATE sessions SET authenticated_at=now()-interval '2 hours',step_up_at=NULL`); err != nil {
		t.Fatal(err)
	}
	f.call(f.admin, "POST", over, obj{"reason": "The shop is down"}, 403)
	if _, err := db.Exec(ctx, `UPDATE sessions SET authenticated_at=now()`); err != nil {
		t.Fatal(err)
	}

	// Exceptions name a stack, need a reason and an end, and stop with it.
	except := obj{"policyId": main.ID, "rule": "privileged", "environmentIds": []string{f.env}, "subjects": []string{"stack shop"}, "reason": "Needs the GPU driver", "expiresAt": time.Now().Add(24 * time.Hour)}
	f.call(f.operator, "POST", "/api/deploy-policies/exceptions", except, 403)
	for k, v := range map[string]any{"reason": "", "subjects": []string{}, "expiresAt": time.Now().Add(400 * 24 * time.Hour), "rule": "networks", "policyId": platform.ID()} {
		bad := obj{}
		for a, b := range except {
			bad[a] = b
		}
		bad[k] = v
		f.call(f.admin, "POST", "/api/deploy-policies/exceptions", bad, 400)
	}
	var exception compliance.DeployException
	f.decode(f.call(f.admin, "POST", "/api/deploy-policies/exceptions", except, 201), &exception)
	if exception.Policy != "Baseline" || exception.RuleName == "" || exception.Status != "active" {
		t.Fatalf("%+v", exception)
	}
	if err := deploy("shop", root, nil); err != nil {
		t.Fatalf("excepted: %v", err)
	}
	if deploy("blog", root, nil) == nil {
		t.Fatal("an exception covered another stack")
	}
	if _, err := db.Exec(ctx, `UPDATE compliance_waivers SET expires_at=now()-interval '1 second' WHERE id=$1`, exception.ID); err != nil {
		t.Fatal(err)
	}
	if deploy("shop", root, nil) == nil {
		t.Fatal("an expired exception still counts")
	}
	if _, err := db.Exec(ctx, `UPDATE compliance_waivers SET expires_at=now()+interval '1 day' WHERE id=$1`, exception.ID); err != nil {
		t.Fatal(err)
	}

	// What already runs is reported, never touched.
	container := func(name string, privileged bool, labels obj) map[string]any {
		return map[string]any{"name": name, "image": "example/shop:1", "running": true, "privileged": privileged, "restart": "always", "labels": map[string]any(labels), "networks": []any{}, "mounts": []any{}}
	}
	report := func(list ...map[string]any) []compliance.DeployViolation {
		t.Helper()
		running.mu.Lock()
		running.list = list
		running.mu.Unlock()
		var out bytes.Buffer
		u := platform.WithUser(ctx, platform.User{ID: f.ids["inc-operator"], Username: "inc-operator", Role: "admin"})
		if err := f.app.Compliance.ReportRunning(u, f.env, &out); err != nil {
			t.Fatal(err)
		}
		var v []compliance.DeployViolation
		f.decode(f.call(f.viewer, "GET", "/api/deploy-policies/violations", nil, 200), &v)
		return v
	}
	if _, err := db.Exec(ctx, `UPDATE environments SET endpoint='agent://'||id::text WHERE id::text=$1`, f.env); err != nil {
		t.Fatal(err)
	}
	found := report(container("lab", true, obj{}), container("shop-web-1", true, obj{"com.docker.compose.project": "shop"}), container("fine", false, obj{}))
	if len(found) != 1 || found[0].Container != "lab" || found[0].Rule != "privileged" || found[0].Mode != "block" || found[0].Fix == "" || found[0].EnvironmentName != "prod" {
		t.Fatalf("%+v", found)
	}
	f.call(f.admin, "DELETE", "/api/deploy-policies/exceptions/"+exception.ID, nil, 200)
	f.call(f.admin, "DELETE", "/api/deploy-policies/exceptions/"+exception.ID, nil, 409)
	found = report(container("shop-web-1", true, obj{"com.docker.compose.project": "shop"}))
	if len(found) != 1 || found[0].StackID != stack.ID {
		t.Fatalf("after the exception ended: %+v", found)
	}
	if found = report(container("shop-web-1", false, obj{})); len(found) != 0 {
		t.Fatalf("fixed: %+v", found)
	}

	// Scopes: a server, a service label, and tenants.
	policy("Elsewhere", obj{"environments": []string{platform.ID()}}, rule("cpu-limit", "block"))
	policy("Production Only", obj{"labels": []string{"stage=production"}}, rule("memory-limit", "block"))
	plain := "services:\n  web:\n    image: example/shop:1\n"
	if err := deploy("shop", plain, nil); err != nil {
		t.Fatalf("a policy of another server or label applied: %v", err)
	}
	if err := deploy("shop", plain+"    labels: [stage=production]\n", nil); err == nil || strings.Contains(err.Error(), "CPU") || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("label scope: %v", err)
	}

	// Tenants: only a policy that says so reaches them, on top of the
	// workload policy, and the answer never names it.
	tenantCtx := tenant.With(ctx, tenant.ID(7))
	task := agentprotocol.Task{Kind: "compose", Action: "deploy", Project: "t7-app", Definition: "services:\n  web:\n    image: example/app:latest\n", Tenant: "7"}
	if err := f.app.Compliance.TenantAdmission(tenantCtx, f.env, 7, task); err != nil {
		t.Fatalf("a policy for the platform reached a tenant: %v", err)
	}
	policy("Internal Tenant Rules", obj{"tenants": "chosen", "tenantIds": []int{7}}, rule("image-tag", "block", "latest"))
	err := f.app.Compliance.TenantAdmission(tenantCtx, f.env, 7, task)
	if !workload.IsRefused(err) || !strings.Contains(err.Error(), "example/app:latest") || strings.Contains(err.Error(), "Internal") {
		t.Fatalf("tenant: %v", err)
	}
	create := agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/v1.45/containers/create?name=t7-web", Body: []byte(`{"Image":"example/app:latest"}`)}
	if !workload.IsRefused(f.app.Compliance.TenantAdmission(tenantCtx, f.env, 7, create)) {
		t.Fatal("a tenant's container passed")
	}
	if err = f.app.Compliance.TenantAdmission(tenantCtx, f.env, 8, task); err != nil {
		t.Fatalf("another tenant: %v", err)
	}
	if err = deploy("shop", "services:\n  web:\n    image: example/app:latest\n", nil); err != nil {
		t.Fatalf("a warning stopped a deployment: %v", err)
	}

	// Turning a policy off, stale versions, deleting.
	f.call(f.admin, "PUT", "/api/deploy-policies/"+main.ID, obj{"name": "Baseline", "rules": []obj{rule("privileged", "block")}, "enabled": false, "version": 9}, 409)
	f.call(f.admin, "PUT", "/api/deploy-policies/"+main.ID, obj{"name": "Baseline", "rules": []obj{rule("privileged", "block")}, "enabled": false, "version": main.Version}, 200)
	if err = deploy("blog", root, nil); err != nil {
		t.Fatalf("a policy that is off: %v", err)
	}
	f.call(f.operator, "DELETE", "/api/deploy-policies/"+main.ID, nil, 403)
	f.call(f.admin, "DELETE", "/api/deploy-policies/"+main.ID, nil, 200)
	f.call(f.admin, "GET", "/api/deploy-policies/"+main.ID, nil, 404)

	for _, a := range []string{"deploypolicy.save", "deploypolicy.delete", "deploypolicy.override", "deploypolicy.exception.create", "deploypolicy.exception.end", "compliance.admission.blocked"} {
		var n int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action=$1`, a).Scan(&n); err != nil || n == 0 {
			t.Errorf("%s is not audited (%v)", a, err)
		}
	}
	// No variable's value is kept anywhere.
	var leaked bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM compliance_admissions a WHERE to_jsonb(a)::text LIKE '%/run/docker.sock%')`).Scan(&leaked); err != nil || leaked {
		t.Fatalf("a variable's value was recorded (%v)", err)
	}
	if b, _ := json.Marshal(decisions); bytes.Contains(b, []byte("/run/docker.sock")) {
		t.Fatal("a variable's value is shown")
	}
}
