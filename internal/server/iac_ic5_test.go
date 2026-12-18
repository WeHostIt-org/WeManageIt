package server

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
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
	"wemanageit/internal/platform"
)

// TestInfrastructureResources (IC5): built-in state indexes the managed
// resources (never other attributes), which the API, the inventory, Cloud
// and the metrics read; a Cloud pool's autoscale plan sets its count for
// that run only, never applies, waits while one is pending and refuses a
// person without the plan right.
func TestInfrastructureResources(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "infra.git")
	os.MkdirAll(filepath.Join(source, "web"), 0o700)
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
	os.WriteFile(filepath.Join(source, "web", "main.tf"), []byte("variable \"server_count\" {}\nvariable \"wmi_tags\" {\n  type = map(string)\n}\n"), 0o600)
	os.WriteFile(filepath.Join(source, "web", "README.md"), []byte("# Web\n\nServers for example.com.\n"), 0o600)
	os.WriteFile(filepath.Join(source, "web", ".terraform.lock.hcl"), []byte("# lock\n"), 0o600)
	gitCmd("add", ".")
	gitCmd("commit", "-m", "web")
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
	project := id(f.call(f.admin, "POST", "/api/iac/projects", map[string]any{"name": "web", "repositoryId": repo, "branch": "main", "path": "web", "imageId": image}, 201))
	envInput := func(name string) map[string]any {
		return map[string]any{"name": name, "runnerKind": "server", "runnerId": runner, "network": "none", "backend": "builtin", "approvals": 1, "safe": true}
	}
	staging := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput("staging"), 201))
	production := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput("production"), 201))

	// A state with two servers (one in a module, by count) and a database
	// whose password and a sensitive user_data are never read.
	const secret = "user-data-Secret-5521"
	state := map[string]any{"version": 4, "serial": 1, "lineage": "lin-web", "resources": []any{
		map[string]any{"mode": "managed", "type": "hcloud_server", "name": "web", "provider": `provider["registry.opentofu.org/hetznercloud/hcloud"]`,
			"instances": []any{
				map[string]any{"index_key": 0, "attributes": map[string]any{"id": "4711", "ipv4_address": "192.0.2.10", "user_data": secret}, "sensitive_attributes": []any{[]any{map[string]any{"type": "get_attr", "value": "user_data"}}}},
				map[string]any{"index_key": 1, "attributes": map[string]any{"id": 4712, "ipv4_address": "192.0.2.11"}},
			}},
		map[string]any{"mode": "managed", "module": "module.db", "type": "fake_database", "name": "main", "provider": `provider["registry.terraform.io/example/fake"]`,
			"instances": []any{map[string]any{"attributes": map[string]any{"id": "db-1", "password": secret}}}},
		map[string]any{"mode": "data", "type": "hcloud_image", "name": "debian", "instances": []any{map[string]any{"attributes": map[string]any{"id": "9"}}}},
	}}
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state", map[string]any{"state": state}, 201)

	var list []iac.Resource
	raw := f.call(f.admin, "GET", "/api/iac/resources?environment="+staging, nil, 200)
	f.decode(raw, &list)
	if len(list) != 3 || strings.Contains(string(raw), secret) {
		t.Fatalf("resources %s", raw)
	}
	byAddr := map[string]iac.Resource{}
	for _, r := range list {
		byAddr[r.Address] = r
	}
	web0, web1, db := byAddr["hcloud_server.web[0]"], byAddr["hcloud_server.web[1]"], byAddr["module.db.fake_database.main"]
	if web0.ExternalID != "4711" || web0.Cloud != "hetzner" || web0.Provider != "hetznercloud/hcloud" || len(web0.Addresses) != 1 || web0.Addresses[0] != "192.0.2.10" {
		t.Fatalf("web[0] %+v", web0)
	}
	// Only cloud resource types keep their provider ID.
	if web1.ExternalID != "4712" || db.ExternalID != "" || db.Cloud != "" || db.Project != "web" || db.Environment != "staging" {
		t.Fatalf("web[1] %+v db %+v", web1, db)
	}
	f.call(f.admin, "GET", "/api/iac/resources?environment=nope", nil, 400)

	// A new version replaces the index.
	state["serial"] = 2
	state["resources"] = state["resources"].([]any)[:1]
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state", map[string]any{"state": state}, 201)
	f.decode(f.call(f.admin, "GET", "/api/iac/resources", nil, 200), &list)
	if len(list) != 2 {
		t.Fatalf("after a new version %+v", list)
	}

	// A state with control characters in names, keys and IDs, and an
	// address longer than the index keeps whose cut falls inside a
	// character, is stored and indexed as clean text: indexing never fails
	// a state write. (NUL, which JSON request bodies cannot carry to the
	// audit trail, is covered by TestStateResourcesStorable.)
	bad := map[string]any{"version": 4, "serial": 3, "lineage": "lin-web", "resources": []any{
		map[string]any{"mode": "managed", "type": "hcloud_server", "name": "web\x01", "provider": `provider["registry.opentofu.org/hetznercloud/hcloud"]`,
			"instances": []any{map[string]any{"index_key": "a\x1b\nb", "attributes": map[string]any{"id": "47\x0213"}}}},
		map[string]any{"mode": "managed", "module": "module.x" + strings.Repeat("é", 300), "type": "fake_x", "name": "a", "instances": []any{map[string]any{"attributes": map[string]any{}}}},
	}}
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state", map[string]any{"state": bad}, 201)
	f.decode(f.call(f.admin, "GET", "/api/iac/resources?environment="+staging, nil, 200), &list)
	if len(list) != 2 || list[0].Address != `hcloud_server.web["ab"]` || list[0].ExternalID != "4713" || len(list[1].Address) > 512 {
		t.Fatalf("after a state with control characters %+v", list)
	}
	// Back to the two servers.
	state["serial"] = 4
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state", map[string]any{"state": state}, 201)

	// Cloud's lookups and the inventory: only for people who may read IaC.
	var admin string
	if err := f.app.Jobs.DB.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	operator := f.ids["inc-operator"]
	ctx := platform.WithUser(f.ctx, platform.User{ID: admin, Username: "inc-admin", Role: "admin"})
	opCtx := platform.WithUser(f.ctx, platform.User{ID: operator, Username: "inc-operator", Role: "operator"})
	if got := f.app.IaC.Managed(opCtx, "hetzner", []string{"4711"}); len(got) != 0 {
		t.Fatalf("a person without Read infrastructure as code saw %+v", got)
	}
	if f.app.IaC.Readable(opCtx, staging) || !f.app.IaC.Readable(ctx, staging) {
		t.Fatal("Readable")
	}
	managed := f.app.IaC.Managed(ctx, "hetzner", []string{"4711", "99"})
	if managed["4711"].EnvironmentID != staging || managed["4711"].Address != "hcloud_server.web[0]" || len(managed) != 1 {
		t.Fatalf("managed %+v", managed)
	}
	if members, indexed := f.app.IaC.Members(ctx, staging, "hetzner"); len(members) != 2 || !indexed {
		t.Fatalf("members %v %v", members, indexed)
	}
	// An index behind the newest state version is not used.
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_environments SET indexed_version='' WHERE id::text=$1`, staging); err != nil {
		t.Fatal(err)
	}
	if _, indexed := f.app.IaC.Members(ctx, staging, "hetzner"); indexed {
		t.Fatal("an environment whose index is behind counts as indexed")
	}
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/state", map[string]any{"state": func() map[string]any { state["serial"] = 5; return state }()}, 201)
	b, err := f.app.IaC.InventorySource().Collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, a := range b.Assets {
		// State's word on a server's ID suggests a match; it never merges
		// one by itself.
		if a.Key == "iac-resource:"+staging+":hcloud_server.web[0]" && len(a.Identifiers) == 2 && a.Identifiers[0].Scheme == "cloud-instance:hetzner" && a.Identifiers[0].Value == "4711" &&
			a.Identifiers[0].Strength < 3 && a.PermKind == "iac" && a.PermID != "" {
			found = true
		}
	}
	if !found || len(b.Edges) != 2 || b.Edges[0].Type != "provisions" {
		t.Fatalf("inventory %+v", b)
	}
	samples := f.app.IaC.ObserveSamples(ctx)
	var drift bool
	for _, s := range samples {
		drift = drift || s.Name == "wmi_iac_drift_open"
	}
	if !drift {
		t.Fatalf("metrics %+v", samples)
	}

	// Autoscale: checked as the person who saves the pool.
	if _, err := f.app.IaC.AutoscaleTarget(ctx, admin, staging, "server count"); err == nil {
		t.Fatal("a bad variable name was taken")
	}
	if name, err := f.app.IaC.AutoscaleTarget(ctx, admin, staging, "server_count"); err != nil || name != "web / staging" {
		t.Fatalf("target %q %v", name, err)
	}
	if _, err := f.app.IaC.AutoscaleTarget(ctx, operator, staging, "server_count"); err == nil {
		t.Fatal("a person without the plan right set a pool up")
	}
	if _, err := f.app.IaC.AutoscalePlan(ctx, operator, production, "server_count", 2, 3, "web", "test"); err == nil || !errors.Is(err, iac.ErrAutoscaleRefused) || !strings.Contains(err.Error(), "may no longer start plans") {
		t.Fatalf("a person without the plan right queued a plan: %v", err)
	}
	// Two evaluations at once queue one plan: pending is checked under the
	// queue's lock.
	type result struct {
		id  string
		err error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			id, err := f.app.IaC.AutoscalePlan(ctx, admin, staging, "server_count", 2, 3, "web", "CPU above 75%")
			results <- result{id, err}
		}()
	}
	var runID string
	for i := 0; i < 2; i++ {
		r := <-results
		switch {
		case r.err == nil && runID == "":
			runID = r.id
		case errors.Is(r.err, iac.ErrAutoscalePending):
		default:
			t.Fatalf("concurrent autoscale plans: %v (first %q)", r.err, runID)
		}
	}
	if runID == "" {
		t.Fatal("no autoscale plan was queued")
	}
	var run struct {
		State, Trigger, AutoscaleWarning string
		Overrides                        map[string]string
		Summary                          iac.Summary
	}
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		f.decode(f.call(f.admin, "GET", "/api/iac/runs/"+runID, nil, 200), &run)
		if run.State != "queued" && run.State != "running" {
			break
		}
	}
	if run.State != "planned" || run.Trigger != "autoscale" || run.Overrides["server_count"] != "3" {
		t.Fatalf("autoscale plan %+v", run)
	}
	all := engine.Containers()
	planEnv := iactest.Env(all[len(all)-2].Copied)
	if planEnv["TF_VAR_server_count"] != "3" || !strings.Contains(planEnv["TF_VAR_wmi_tags"], staging) || planEnv["WMI_MODE"] != "plan" {
		t.Fatalf("plan environment %v", planEnv)
	}
	// The trusted branch plan read the project's README.
	var readme struct{ Text, Commit string }
	f.decode(f.call(f.admin, "GET", "/api/iac/projects/"+project+"/readme", nil, 200), &readme)
	if !strings.Contains(readme.Text, "Servers for example.com.") || len(readme.Commit) != 40 {
		t.Fatalf("readme %+v", readme)
	}
	f.call(f.viewer, "GET", "/api/iac/projects/"+project+"/readme", nil, 403)
	// Planned and not applied: the pool waits, and nothing was applied.
	if !f.app.IaC.AutoscalePending(ctx, staging) {
		t.Fatal("the planned autoscale plan is not pending")
	}
	if _, err := f.app.IaC.AutoscalePlan(ctx, admin, staging, "server_count", 2, 4, "web", "again"); !errors.Is(err, iac.ErrAutoscalePending) {
		t.Fatalf("a second autoscale plan: %v", err)
	}
	var applies int
	if err := f.app.Jobs.DB.QueryRow(ctx, `SELECT count(*) FROM iac_runs WHERE kind='apply'`).Scan(&applies); err != nil || applies != 0 {
		t.Fatalf("applies %d %v", applies, err)
	}
	if f.app.IaC.AutoscalePending(ctx, production) {
		t.Fatal("production has no autoscale plan")
	}
	// A plan whose changes go the wrong way is flagged.
	if want := iac.AutoscaleCheck(2, 3, run.Summary); run.AutoscaleWarning != want {
		t.Fatalf("autoscale warning %q, want %q (%+v)", run.AutoscaleWarning, want, run.Summary)
	}
	// An apply of the environment waiting for Approvals or running counts
	// as pending; a plan that changed nothing settles the same request.
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_runs SET kind='apply',trigger='manual',state='waiting' WHERE id::text=$1`, runID); err != nil {
		t.Fatal(err)
	}
	if !f.app.IaC.AutoscalePending(ctx, staging) {
		t.Fatal("an apply waiting for Approvals is not pending")
	}
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_runs SET kind='plan',trigger='autoscale',state='no_changes' WHERE id::text=$1`, runID); err != nil {
		t.Fatal(err)
	}
	if f.app.IaC.AutoscalePending(ctx, staging) || !f.app.IaC.AutoscaleSettled(ctx, staging, "server_count", 2, 3) || f.app.IaC.AutoscaleSettled(ctx, staging, "server_count", 3, 3) {
		t.Fatal("settled")
	}
}
