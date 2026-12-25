package server

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/compliance"
)

// clusterPolicy saves a deploy policy with one rule and returns a way to
// change its mode.
func (f *infraFixture) clusterPolicy(name, rule, mode string, scope map[string]any, values ...string) (compliance.DeployPolicy, func(mode string)) {
	f.t.Helper()
	var p compliance.DeployPolicy
	body := map[string]any{"name": name, "scope": scope, "enabled": true, "rules": []map[string]any{{"rule": rule, "mode": mode, "values": values}}}
	f.decode(f.call(f.admin, "POST", "/api/deploy-policies", body, 201), &p)
	return p, func(mode string) {
		f.t.Helper()
		body["rules"], body["version"] = []map[string]any{{"rule": rule, "mode": mode, "values": values}}, p.Version
		f.decode(f.call(f.admin, "PUT", "/api/deploy-policies/"+p.ID, body, 200), &p)
	}
}

// approveHeld answers the newest approval that holds a deployment.
func (f *infraFixture) approveHeld(subject string) {
	f.t.Helper()
	var held string
	if err := f.app.Compliance.DB.QueryRow(f.ctx, `SELECT id::text FROM compliance_admissions WHERE outcome='approval' AND hook='deploy' AND subject=$1 ORDER BY at DESC LIMIT 1`, subject).Scan(&held); err != nil {
		f.t.Fatalf("no approval waits for %s: %v", subject, err)
	}
	f.app.Compliance.ApprovalResolved(f.ctx, approvals.Approval{Kind: "compliance", RunID: held, Key: "admission", State: "approved", Responder: "infra-admin"})
}

// TestSwarmDeployPolicies holds Swarm stacks and services to deploy
// policies: block, approve, warn, scopes by any manager, exceptions, and
// what is not a deployment.
func TestSwarmDeployPolicies(t *testing.T) {
	ran, running := filepath.Join(t.TempDir(), "docker.json"), &fakeRunning{}
	f := newSwarmFixture(t, func(app *App) {
		app.Compliance.Stacks = running
		app.Swarm.Command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestHelperDockerCLI$", "--", ran}, args...)...)
		}
	})
	services, stacks := f.path("/services"), f.path("/stacks")
	service := func(name, image string) map[string]any {
		return map[string]any{"name": name, "image": image, "mode": "replicated", "replicas": 1}
	}
	// Before there is a policy, anything goes.
	f.call(f.admin, "POST", services, service("old", "shop:latest"), 201)

	// The policy names the second manager only, and the Swarm is reached
	// through the first: it still counts.
	p, mode := f.clusterPolicy("Pinned", "image-tag", "block", map[string]any{"environments": []string{f.envB}}, "latest")
	msg := string(f.call(f.admin, "POST", services, service("web", "shop:latest"), 409))
	if !strings.Contains(msg, "Blocked by deploy policy") || !strings.Contains(msg, "web: runs shop:latest") {
		t.Fatal(msg)
	}
	if n := len(f.s.seen("POST /services/create")); n != 1 {
		t.Fatalf("a refused service reached Docker (%d requests)", n)
	}
	f.call(f.admin, "POST", services, service("web", "shop:1"), 201)
	f.call(f.admin, "POST", services+"/from-container", map[string]any{"deployment": map[string]any{"name": "lab", "image": "lab:latest"}}, 409)
	var d struct{ Input map[string]any }
	f.decode(f.call(f.admin, "GET", services+"/web", nil, 200), &d)
	d.Input["image"] = "shop:latest"
	f.call(f.admin, "PUT", services+"/web", d.Input, 409)

	// What was deployed before may be scaled and restarted. A rollback to a
	// definition the policy refuses may not.
	f.call(f.operator, "POST", services+"/old/scale", map[string]int{"replicas": 2}, 200)
	f.call(f.operator, "POST", services+"/old/restart", nil, 200)
	f.call(f.operator, "POST", services+"/old/rollback", nil, 409)

	// Stacks are refused by their job, before Docker is asked.
	stack := map[string]any{"name": "shop", "compose": "services:\n  web:\n    image: shop:${TAG}\n", "variables": map[string]string{"TAG": "latest"}}
	if state, out := f.wait(f.call(f.admin, "POST", stacks, stack, 202)); state != "failed" || !strings.Contains(out, "Blocked by deploy policy") {
		t.Fatalf("%s: %s", state, out)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("a refused stack reached Docker")
	}

	// An approval lets exactly this content through, whichever manager
	// answers.
	mode("approve")
	if state, out := f.wait(f.call(f.admin, "POST", stacks, stack, 202)); state != "failed" || !strings.Contains(out, "Waiting for approval") {
		t.Fatalf("%s: %s", state, out)
	}
	f.approveHeld("swarm-stack shop")
	f.a.down.Store(true)
	if state, out := f.wait(f.call(f.admin, "POST", stacks, stack, 202)); state != "succeeded" {
		t.Fatalf("approved: %s: %s", state, out)
	}
	f.a.down.Store(false)
	stack["compose"] = "services:\n  api:\n    image: shop:${TAG}\n"
	if state, _ := f.wait(f.call(f.admin, "POST", stacks, stack, 202)); state != "failed" {
		t.Fatal("an approval let another file through")
	}
	if msg = string(f.call(f.admin, "PUT", services+"/web", d.Input, 409)); !strings.Contains(msg, "Waiting for approval") {
		t.Fatal(msg)
	}
	f.approveHeld("swarm-service web")
	f.call(f.admin, "PUT", services+"/web", d.Input, 200)

	// An exception for the service, and a warning in the answer.
	mode("block")
	f.call(f.admin, "POST", "/api/deploy-policies/exceptions", map[string]any{"policyId": p.ID, "subjects": []string{"service web"}, "reason": "Until the next release", "expiresAt": time.Now().Add(24 * time.Hour)}, 400)
	f.call(f.admin, "POST", "/api/deploy-policies/exceptions", map[string]any{"policyId": p.ID, "subjects": []string{"swarm-service lab"}, "reason": "Until the next release", "expiresAt": time.Now().Add(24 * time.Hour)}, 201)
	f.call(f.admin, "POST", services, service("lab", "lab:latest"), 201)
	f.call(f.admin, "POST", services, service("lab2", "lab:latest"), 409)
	mode("warn")
	if msg = string(f.call(f.admin, "POST", services, service("lab2", "lab:latest"), 201)); !strings.Contains(msg, "a tag that moves") {
		t.Fatalf("no warning: %s", msg)
	}

	// Networks are judged by name; a stack's own are its own.
	f.clusterPolicy("Networks", "networks", "block", map[string]any{})
	f.s.mu.Lock()
	f.s.networks["n1"] = map[string]any{"Id": "n1", "Name": "shared"}
	f.s.networks["n2"] = map[string]any{"Id": "n2", "Name": "shop_default", "Labels": map[string]any{"com.docker.stack.namespace": "shop"}}
	f.s.mu.Unlock()
	joined := service("net", "shop:1")
	joined["networks"] = []map[string]any{{"target": "n1"}}
	if msg = string(f.call(f.admin, "POST", services, joined, 409)); !strings.Contains(msg, "joins the network shared") {
		t.Fatal(msg)
	}
	joined["networks"], joined["labels"] = []map[string]any{{"target": "n2"}}, map[string]string{"com.docker.stack.namespace": "shop"}
	f.call(f.admin, "POST", services, joined, 201)

	// Check Policy reads a stack file as Swarm does, for all the managers.
	check := map[string]any{"type": "swarm", "name": "shop", "files": []string{"services:\n  web:\n    image: shop:latest\n"}, "environmentId": f.envA}
	if r := f.checkPolicy(check); r.Outcome != "warn" || len(r.Violations) != 1 || !slices.Contains(r.Policies, "Pinned") {
		t.Fatalf("%+v", r)
	}
	if check["type"] = "compose"; f.checkPolicy(check).Outcome != "pass" {
		t.Fatal("a Compose stack on the first manager met the second one's policy")
	}

	// What runs is reported once for a service, not again for its
	// containers on a server with an agent.
	db := f.app.Compliance.DB
	if _, err := db.Exec(f.ctx, `UPDATE environments SET endpoint='agent://'||id::text WHERE id::text=$1`, f.envB); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	f.s.mu.Lock()
	for id, s := range f.s.services {
		name, _ := s["Spec"].(map[string]any)["Name"].(string)
		ids[name] = id
	}
	f.s.mu.Unlock()
	task := func(name, image, service string) map[string]any {
		return map[string]any{"name": name, "image": image, "running": true, "labels": map[string]any{"com.docker.swarm.service.id": service}, "networks": []any{}, "mounts": []any{}}
	}
	running.mu.Lock()
	running.list = []map[string]any{task("old.1.x", "shop:latest", ids["old"]), task("loose", "loose:latest", ""), task("other.1.x", "other:latest", "elsewhere")}
	running.mu.Unlock()
	want := func(what string, want ...string) []compliance.DeployViolation {
		t.Helper()
		list, _ := f.reportRunning()
		f.sameViolations(what, list, want...)
		return list
	}
	both := []string{"container loose", "container other.1.x", "swarm-service old", "swarm-service web", "swarm-service lab2"}
	for _, v := range want("a Swarm", both...) {
		if v.Kind == "swarm-service" && (v.Environment != f.envA || v.SwarmID != f.swarm || v.Rule != "image-tag" || v.StackID != "" || strings.Contains(v.Message, v.Container+":")) {
			t.Errorf("%+v", v)
		}
	}
	// A Swarm that does not answer changes nothing that was found, and its
	// containers are not reported in its place.
	f.a.down.Store(true)
	if list, out := f.reportRunning(); !strings.Contains(out, "Production: not checked") {
		t.Errorf("no word about the Swarm: %s", out)
	} else {
		f.sameViolations("a Swarm that is down", list, both...)
	}
	f.a.down.Store(false)
	f.s.mu.Lock()
	f.s.services[ids["old"]]["Spec"].(map[string]any)["TaskTemplate"].(map[string]any)["ContainerSpec"].(map[string]any)["Image"] = "shop:1"
	delete(f.s.services, ids["lab2"])
	f.s.mu.Unlock()
	want("a service fixed and one removed", "container loose", "container other.1.x", "swarm-service web")
	f.call(f.admin, "DELETE", "/api/swarms/"+f.swarm, nil, 200)
	want("a Swarm that is not connected", "container loose", "container other.1.x", "container old.1.x")
}

func (f *infraFixture) checkPolicy(body map[string]any) (r compliance.DeployCheckResult) {
	f.t.Helper()
	f.decode(f.call(f.admin, "POST", "/api/deploy-policies/check", body, 200), &r)
	return r
}

// reportRunning checks everything that runs and lists the violations, with
// what the job said.
func (f *infraFixture) reportRunning() ([]compliance.DeployViolation, string) {
	f.t.Helper()
	var out strings.Builder
	if err := f.app.Compliance.ReportRunning(f.ctx, "", &out); err != nil {
		f.t.Fatal(err)
	}
	var list []compliance.DeployViolation
	f.decode(f.call(f.admin, "GET", "/api/deploy-policies/violations", nil, 200), &list)
	return list, out.String()
}

func (f *infraFixture) sameViolations(what string, list []compliance.DeployViolation, want ...string) {
	f.t.Helper()
	got := []string{}
	for _, v := range list {
		got = append(got, v.Kind+" "+v.Container)
	}
	want = slices.Clone(want)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.t.Errorf("%s: %q, not %q", what, got, want)
	}
}

// TestKubernetesDeployPolicies holds what WeManageIt sends to a cluster to
// deploy policies, on every way there: manifests, a template's Apply,
// workload changes and kubectl, but not previews, scaling or restarts.
func TestKubernetesDeployPolicies(t *testing.T) {
	f := newInfraFixture(t, "kubepolicy", nil)
	k := newKubeAPI(f)
	cluster := f.addCluster("policies", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	pod := func(image string) string {
		return `{"metadata":{"labels":{"app":"web"}},"spec":{"containers":[{"name":"app","image":"` + image + `"}]}}`
	}
	deployment := func(name, image string) string {
		return `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"` + name + `","namespace":"shop"},"spec":{"replicas":1,"selector":{"matchLabels":{"app":"web"}},"template":` + pod(image) + `}}`
	}
	k.PutJSON(deployment("old", "shop:latest"))
	apply := func(yaml string, dry bool, want int) string {
		t.Helper()
		return string(f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": yaml, "namespace": "shop", "dryRun": dry}, want))
	}
	p, mode := f.clusterPolicy("Pinned", "image-tag", "block", map[string]any{"environments": []string{cluster}}, "latest")

	// All of a manifest is refused before any of it is sent.
	both := `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"site"}}` + "\n---\n" + deployment("web", "shop:latest")
	k.Reset()
	msg := apply(both, false, 409)
	if !strings.Contains(msg, "Blocked by deploy policy") || !strings.Contains(msg, "Deployment shop/web (app): runs shop:latest") || len(k.Writes()) != 0 {
		t.Fatalf("%s %v", msg, k.Writes())
	}
	apply(both, true, 200)
	apply(deployment("web", "shop:1"), false, 200)
	// Templates apply through the same function, in a job.
	if err := f.app.Kubernetes.Apply(f.ctx, cluster, []map[string]any{{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "p"},
		"spec": map[string]any{"containers": []any{map[string]any{"name": "c", "image": "x"}}}}}, io.Discard); err == nil || !strings.Contains(err.Error(), "names no version") {
		t.Fatalf("Apply: %v", err)
	}
	// A preview asks for nothing; a deployment asks for an approval, which
	// lets this content through.
	mode("approve")
	count := func() (n int) {
		if err := f.app.Compliance.DB.QueryRow(f.ctx, `SELECT count(*) FROM compliance_admissions WHERE outcome='approval'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	apply(deployment("api", "shop:latest"), true, 200)
	if n := count(); n != 0 {
		t.Fatalf("a preview asked for %d approvals", n)
	}
	if msg = apply(deployment("api", "shop:latest"), false, 409); !strings.Contains(msg, "Waiting for approval") || count() != 1 {
		t.Fatal(msg)
	}
	f.approveHeld("workload shop/api")
	apply(deployment("api", "shop:latest"), false, 200)
	apply(deployment("api", "other:latest"), false, 409)

	// An exception names a workload.
	mode("block")
	f.call(f.admin, "POST", "/api/deploy-policies/exceptions", map[string]any{"policyId": p.ID, "subjects": []string{"workload shop/lab"}, "reason": "Until the next release", "expiresAt": time.Now().Add(24 * time.Hour)}, 201)
	apply(deployment("lab", "shop:latest"), false, 200)

	// Scaling and restarting run what is there.
	f.call(f.admin, "POST", base+"/namespaces/shop/workloads/Deployment/old/scale", map[string]int{"replicas": 3}, 200)
	f.call(f.admin, "POST", base+"/namespaces/shop/workloads/Deployment/old/restart", nil, 200)

	// kubectl: creating, replacing and patching.
	var settings struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &settings)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"bindings": true, "version": settings.Settings.Version}, 200)
	var key struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "kubectl", "role": "admin", "days": 1}, 201), &key)
	proxy := func(method, path, contentType, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+base+"/proxy/apis/apps/v1/namespaces/shop/deployments"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key.Key)
		req.Header.Set("Content-Type", contentType)
		res, err := f.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	const merge = "application/merge-patch+json"
	image := func(image string) string {
		return `{"spec":{"template":{"spec":{"containers":[{"name":"app","image":"` + image + `"}]}}}}`
	}
	for _, c := range []struct {
		what, method, path, kind, body string
		want                           int
	}{
		{"create", "POST", "", "application/json", deployment("cli", "shop:latest"), 403},
		{"create without a kind", "POST", "", "application/json", `{"metadata":{"name":"cli"},"spec":{"template":` + pod("shop:latest") + `}}`, 403},
		{"create dry", "POST", "?dryRun=All", "application/json", deployment("cli", "shop:latest"), 201},
		{"create what is fine", "POST", "", "application/json", deployment("cli", "shop:1"), 201},
		{"patch the image", "PATCH", "/cli", merge, image("shop:latest"), 403},
		{"patch to a fine image", "PATCH", "/cli", merge, image("shop:2"), 200},
		{"scale what breaks the policy", "PATCH", "/old", merge, `{"spec":{"replicas":2}}`, 200},
		{"restart what breaks the policy", "PATCH", "/old", merge, `{"spec":{"template":{"metadata":{"annotations":{"restarted":"now"}}}}}`, 200},
		{"patch what is not there", "PATCH", "/none", merge, `{}`, 404},
	} {
		k.Reset()
		code, body := proxy(c.method, c.path, c.kind, c.body)
		if code != c.want || c.want == 403 && !strings.Contains(body, "deploy policy") {
			t.Errorf("%s: %d %s", c.what, code, body)
		}
		if n := len(k.Writes()); c.want == 403 && n != 0 {
			t.Errorf("%s: %d writes reached the cluster", c.what, n)
		}
		// The dry run asks as the person, like the change itself. Core's own
		// sweeps list every namespace meanwhile, as Core.
		for _, r := range k.Requests() {
			if r.Header.Get("Impersonate-User") == "" && strings.Contains(r.Path, "/namespaces/shop/deployments") {
				t.Errorf("%s: asked without impersonation: %s %s", c.what, r.Method, r.Path)
			}
		}
	}
	if o := k.Get("apps/v1", "Deployment", "shop", "cli"); !strings.Contains(string(mustJSON(o)), "shop:2") {
		t.Errorf("%s", mustJSON(o))
	}

	// Check Policy reads manifests, for a cluster or for none.
	check := map[string]any{"type": "kubernetes", "files": []string{deployment("new", "shop:latest") + "\n---\n" + deployment("lab", "shop:latest")}, "environmentId": cluster}
	if r := f.checkPolicy(check); r.Outcome != "block" || len(r.Violations) != 1 || r.Violations[0].Message != "Deployment shop/new (app): runs shop:latest, a tag that moves" || len(r.Policies) != 1 {
		t.Errorf("%+v", r)
	}
	delete(check, "environmentId")
	if r := f.checkPolicy(check); r.Outcome != "pass" || len(r.Policies) != 0 {
		t.Errorf("a policy for one cluster met a check without one: %+v", r)
	}
	check["policyId"] = p.ID
	if r := f.checkPolicy(check); r.Outcome != "block" || len(r.Violations) != 2 {
		t.Errorf("%+v", r)
	}
	f.call(f.admin, "POST", "/api/deploy-policies/check", map[string]any{"type": "helm", "files": []string{"a: b"}}, 400)
	f.call(f.admin, "POST", "/api/deploy-policies/check", map[string]any{"files": []string{"services: {}"}, "environmentId": cluster}, 400)
	f.call(f.admin, "POST", "/api/deploy-policies/check", map[string]any{"type": "kubernetes", "files": []string{"services: {}"}}, 400)

	// What runs is reported: workloads, and the Pods and Jobs that no other
	// workload made and that still run.
	own := func(kind, api, name, extra, spec string) string {
		return `{"apiVersion":"` + api + `","kind":"` + kind + `","metadata":{"name":"` + name + `","namespace":"shop"` + extra + `},"spec":` + spec + `}`
	}
	containers := `{"containers":[{"name":"app","image":"shop:latest"}]}`
	k.PutJSON(own("Pod", "v1", "solo", "", containers),
		own("Pod", "v1", "made", `,"ownerReferences":[{"kind":"ReplicaSet","name":"old-1"}]`, containers),
		own("Job", "batch/v1", "task", "", `{"template":{"spec":`+containers+`}}`),
		`{"apiVersion":"batch/v1","kind":"Job","metadata":{"name":"done","namespace":"shop"},"spec":{"template":{"spec":`+containers+`}},"status":{"conditions":[{"type":"Complete","status":"True"}]}}`,
		own("Pod", "v1", "system", "", containers))
	k.PutJSON(strings.Replace(own("Pod", "v1", "dns", "", containers), `"namespace":"shop"`, `"namespace":"kube-system"`, 1))
	all := []string{"workload shop/old", "workload shop/api", "workload shop/solo", "workload shop/system", "workload shop/task"}
	list, out := f.reportRunning()
	f.sameViolations("a cluster", list, all...)
	for _, v := range list {
		if v.Environment != cluster || v.WorkloadKind == "" || v.Message != "app: runs shop:latest, a tag that moves" || v.Fix == "" {
			t.Errorf("%+v (%s)", v, out)
		}
	}
	token := k.Token
	k.Token = "another"
	if list, out = f.reportRunning(); !strings.Contains(out, "policies: not checked") {
		t.Errorf("no word about the cluster: %s", out)
	}
	f.sameViolations("a cluster that does not answer", list, all...)
	k.Token = token
	k.PutJSON(deployment("old", "shop:1"))
	list, _ = f.reportRunning()
	f.sameViolations("a workload fixed", list, all[1:]...)
}
