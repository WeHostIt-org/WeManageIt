package server

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/software"
	"wemanageit/internal/modules/supplychain"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/signing/signtest"
	"wemanageit/internal/supplytest"
	"wemanageit/internal/tenancy"
	"wemanageit/internal/tenancy/workload"
	"wemanageit/internal/vulnscan"
)

// supplyEngine is a simulated engine that also labels its images and
// creates containers.
type supplyEngine struct {
	fakeImages
	labels  map[string]string
	created []string
	// content is what a created container was made from.
	content string
}

func (e *supplyEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/containers/create"):
		e.mu.Lock()
		defer e.mu.Unlock()
		e.created = append(e.created, r.URL.Query().Get("name"))
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": strings.Repeat("9", 64)})
	case strings.HasSuffix(r.URL.Path, "/start"):
		w.WriteHeader(204)
	case r.Method == "DELETE" && strings.HasSuffix(r.URL.Path, strings.Repeat("9", 64)):
		w.WriteHeader(204)
	case strings.HasSuffix(r.URL.Path, strings.Repeat("9", 64)+"/json"):
		e.mu.Lock()
		defer e.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"Id": strings.Repeat("9", 64), "Name": "/x", "Image": e.content, "Config": map[string]any{}, "HostConfig": map[string]any{}})
	case strings.Contains(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json") && r.URL.Path[len(r.URL.Path)-len("/images/json"):] != "/images/json":
		inner := httptest.NewRecorder()
		e.fakeImages.ServeHTTP(inner, r)
		var v map[string]any
		_ = json.Unmarshal(inner.Body.Bytes(), &v)
		v["Config"] = map[string]any{"Labels": e.labels}
		w.WriteHeader(inner.Code)
		_ = json.NewEncoder(w).Encode(v)
	default:
		e.fakeImages.ServeHTTP(w, r)
	}
}

func (e *supplyEngine) made(name string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Contains(e.created, name)
}

// TestSupplyChainClosedToTenants: the supply chain shows what runs on the
// platform's Servers, so none of its routes opens inside a tenant.
func TestSupplyChainClosedToTenants(t *testing.T) {
	for _, r := range tenancy.OpenRoutes() {
		if strings.Contains(r, "/api/supply-chain") {
			t.Errorf("%s is open inside tenants", r)
		}
	}
}

// TestSupplyChain covers component lists from scans and pipelines, search,
// signatures and rules at deployment with a simulated registry, base
// images, licences, VEX statements, roles and Server scope.
func TestSupplyChain(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	registry := supplytest.NewRegistry(t)
	web, digest := registry.Host+"/team/web", supplytest.Digest("d")
	registry.Push("team/web", "1", digest)
	registry.Push("team/base", "12", supplytest.Digest("2"))
	image := "sha256:" + strings.Repeat("a", 64)
	engine := &supplyEngine{fakeImages: fakeImages{exports: map[string]int{}, images: map[string][]string{image: {"openssl@3.0.9", "bash@5.2"}}, names: map[string]string{image: web + ":1"}},
		content: image, labels: map[string]string{"org.opencontainers.image.base.name": registry.Host + "/team/base:12", "org.opencontainers.image.base.digest": supplytest.Digest("1")}}
	engine.containers = []map[string]any{{"Id": strings.Repeat("1", 64), "Names": []string{"/shop-web-1"}, "Image": web + ":1", "ImageID": image, "Labels": map[string]string{"com.docker.compose.project": "shop"}}}
	host := httptest.NewTLSServer(engine)
	defer host.Close()
	cert := host.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	core := newInstance(t, ctx, raw, "", "supplychain", 46)
	call, db, supply := core.call, core.db, core.app.Supply
	core.app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2026-1000", Status: "affected", Severity: "HIGH", Title: "A flaw", Source: "Test", Ecosystem: "debian"}},
	}}
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "owner", "password": "owner-password", "setupToken": "setup"}, 200)
	for _, role := range []string{"operator", "viewer"} {
		call(admin, "POST", "/api/users", map[string]string{"username": role, "password": role + "-password", "role": role}, 201)
	}
	operator, viewer := core.login(t, "operator"), core.login(t, "viewer")
	readAs := func(c *http.Client, path string, v any) {
		t.Helper()
		if err := json.Unmarshal(call(c, "GET", path, nil, 200), v); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string, v any) { t.Helper(); readAs(admin, path, v) }
	wait := func(b []byte) (string, string) {
		t.Helper()
		job := idOf(b)
		var j struct{ State, Output string }
		// The test's own deadline is the only limit: a busy machine takes long.
		for ; ctx.Err() == nil; time.Sleep(100 * time.Millisecond) {
			read("/api/jobs/"+job, &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatalf("the execution did not finish: %s\n%s", j.State, j.Output)
		return "", ""
	}
	env := idOf(call(admin, "POST", "/api/environments", map[string]any{"name": "production", "endpoint": host.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": key}}, 200))
	call(admin, "POST", "/api/registries", map[string]any{"name": "Fixture", "provider": "custom", "address": registry.Host, "username": supplytest.RegistryUser, "secret": supplytest.RegistrySecret, "ca": registry.CA}, 200)

	// Roles: everyone signed in reads, operators check and hand in lists,
	// administrators decide.
	for _, p := range []string{"", "/components", "/images", "/sboms", "/roots", "/rules", "/decisions", "/starts", "/licences", "/licences/export", "/licence-exceptions", "/vex", "/vex/export"} {
		call(viewer, "GET", "/api/supply-chain"+p, nil, 200)
		call(&http.Client{}, "GET", "/api/supply-chain"+p, nil, 401)
	}
	for _, x := range [][2]string{{"PUT", "/settings"}, {"POST", "/roots"}, {"PUT", "/roots/x"}, {"DELETE", "/roots/x"}, {"PUT", "/rules"}, {"POST", "/licence-exceptions"}, {"DELETE", "/licence-exceptions/x"}, {"POST", "/vex"}, {"POST", "/vex/import"}, {"DELETE", "/vex/x"}} {
		call(operator, x[0], "/api/supply-chain"+x[1], map[string]any{}, 403)
		call(&http.Client{}, x[0], "/api/supply-chain"+x[1], map[string]any{}, 401)
	}
	call(viewer, "POST", "/api/supply-chain/sboms", map[string]any{}, 403)
	call(viewer, "POST", "/api/supply-chain/images/check", map[string]any{}, 403)

	// --- Component lists ----------------------------------------------------
	if state, out := wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": env}, 202)); state != "succeeded" {
		t.Fatalf("scan:\n%s", out)
	}
	built := registry.Host + "/team/worker@" + supplytest.Digest("5")
	sbom := `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"type":"library","bom-ref":"a","name":"web","group":"@scope","version":"4.17.21","purl":"pkg:npm/%40scope/web@4.17.21?x=y","licenses":[{"license":{"id":"AGPL-3.0-only"}}]}]}`
	call(operator, "POST", "/api/supply-chain/sboms", map[string]any{"image": built, "content": sbom}, 201)
	call(operator, "POST", "/api/supply-chain/sboms", map[string]any{"image": built, "content": sbom}, 201)
	for _, bad := range []map[string]any{{"image": web + ":1", "content": sbom}, {"image": built, "content": "{}"}, {"image": "$(id)", "content": sbom}, {"image": built, "content": sbom, "stackId": "00000000-0000-0000-0000-000000000001"}} {
		call(operator, "POST", "/api/supply-chain/sboms", bad, 400)
	}
	// Real lists are larger than other requests may be.
	large := strings.Replace(sbom, `"components":[`, `"metadata":{"properties":[{"name":"padding","value":"`+strings.Repeat("x", 3<<20)+`"}]},"components":[`, 1)
	call(operator, "POST", "/api/supply-chain/sboms", map[string]any{"image": built, "content": large}, 201)
	call(admin, "POST", "/api/vulnerabilities/sboms", map[string]any{"name": "large", "content": large}, 202)
	var before supplychain.Overview
	read("/api/supply-chain", &before)
	limits := func(size, perHour int) {
		t.Helper()
		before.Settings.SBOMLimitMiB, before.Settings.SBOMPerHour = size, perHour
		if err := json.Unmarshal(call(admin, "PUT", "/api/supply-chain/settings", before.Settings, 200), &before.Settings); err != nil {
			t.Fatal(err)
		}
	}
	if before.Settings.SBOMLimitMiB != 16 {
		t.Fatalf("%+v", before.Settings)
	}
	limits(1, 1000)
	call(operator, "POST", "/api/supply-chain/sboms", map[string]any{"image": built, "content": large}, 400)
	limits(16, 1)
	call(operator, "POST", "/api/supply-chain/sboms", map[string]any{"image": built, "content": sbom}, 429)
	limits(16, 1000)
	var documents []supplychain.Document
	if read("/api/supply-chain/sboms", &documents); len(documents) != 1 || documents[0].Repository != registry.Host+"/team/worker" || documents[0].Components != 1 {
		t.Fatalf("documents %+v", documents)
	}
	search := func(c *http.Client, query string) software.FleetPage {
		t.Helper()
		var p software.FleetPage
		readAs(c, "/api/supply-chain/components?"+query, &p)
		return p
	}
	for _, q := range []string{"purl=pkg:npm/%2540scope/web@4.17.21", "purl=pkg:npm/@scope/web", "purl=pkg:NPM/@scope/web@4.17.21%3Fother=1", "q=web", "licence=agpl"} {
		if p := search(admin, q); p.Total != 1 || len(p.Items) != 1 || p.Items[0].Uses[0].Kind != "document" || p.Items[0].Uses[0].Resource != built {
			t.Fatalf("%s: %+v", q, p)
		}
	}
	if p := search(admin, "purl=pkg:npm/@scope/web@4.17.2"); p.Total != 0 {
		t.Fatalf("another version: %+v", p)
	}
	if p := search(admin, "name=openssl"); p.Total != 1 || p.Items[0].Uses[0].ServerName != "production" || p.Items[0].Uses[0].Resource != "shop-web-1" {
		t.Fatalf("what runs: %+v", p)
	}
	call(admin, "GET", "/api/supply-chain/components?purl=openssl", nil, 400)
	// A large list is found by package and paged.
	if _, err := db.Exec(ctx, `INSERT INTO software_components(artifact_id,ref,name,version,version_key,ecosystem,purl) SELECT (SELECT artifact_id FROM supply_documents LIMIT 1),'bulk'||n,'bulk'||n,'1.0','1.0','npm','pkg:npm/bulk'||n||'@1.0' FROM generate_series(1,50000) n`); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if p := search(admin, "purl=pkg:npm/bulk49999"); p.Total != 1 {
		t.Fatalf("large: %+v", p)
	}
	if p := search(admin, "q=bulk&limit=500&offset=49900"); p.Total != 50000 || len(p.Items) != 100 {
		t.Fatalf("page: %d %d", p.Total, len(p.Items))
	}
	t.Logf("two searches of 50000 components took %s", time.Since(began))

	// --- Signatures, base images and rules --------------------------------------
	release, stranger := signtest.NewKey(t), signtest.NewKey(t)
	call(admin, "POST", "/api/supply-chain/roots", map[string]any{"kind": "key", "name": "Release", "content": "nonsense"}, 400)
	var root supplychain.Root
	if err := json.Unmarshal(call(admin, "POST", "/api/supply-chain/roots", map[string]any{"kind": "key", "name": "Release", "content": release.PEM}, 200), &root); err != nil {
		t.Fatal(err)
	}
	var overview supplychain.Overview
	read("/api/supply-chain", &overview)
	overview.Settings.Releases = []supplychain.Release{{System: "debian 12", Ends: "2020-01-01"}}
	overview.Settings.DenyLicences = []string{"AGPL-*"}
	call(admin, "PUT", "/api/supply-chain/settings", overview.Settings, 200)
	call(admin, "PUT", "/api/supply-chain/settings", overview.Settings, 409)
	supply.Tick(ctx)
	running := func() supplychain.ImageRow {
		t.Helper()
		var list []supplychain.ImageRow
		read("/api/supply-chain/images", &list)
		if len(list) != 1 {
			t.Fatalf("images %+v", list)
		}
		return list[0]
	}
	row := running()
	if row.Digest != digest || row.Servers[0] != "production" || row.SBOMID == "" || row.Check == nil || row.Check.State != supplychain.Unsigned {
		t.Fatalf("image %+v %+v", row, row.Check)
	}
	if !row.Base.Outdated || !row.Base.Retired || row.Base.Ends != "2020-01-01" || row.Base.Error != "" {
		t.Fatalf("base %+v", row.Base)
	}
	rule := func(mode string) {
		t.Helper()
		call(admin, "PUT", "/api/supply-chain/rules", map[string]any{"rules": []map[string]any{{"name": "Signed by us", "enabled": true, "mode": mode, "images": []string{registry.Host + "/team/*"}, "signers": []map[string]string{{"root": root.ID}}}}}, 200)
	}
	rule("block")
	call(admin, "DELETE", "/api/supply-chain/roots/"+root.ID, nil, 409)
	deploy := func(name string) (string, string) {
		t.Helper()
		return wait(call(admin, "POST", "/api/environments/"+env+"/containers", map[string]any{"name": name, "image": web + ":1", "restart": "no"}, 202))
	}
	refused := func(name, why string) {
		t.Helper()
		if state, out := deploy(name); state != "failed" || !strings.Contains(out, "Blocked by the supply chain rules") || !strings.Contains(out, why) || engine.made(name) {
			t.Fatalf("%s: %s\n%s", name, state, out)
		}
	}
	// check asks the registry again, whatever was kept.
	check := func(want string) {
		t.Helper()
		var c supplychain.Check
		if err := json.Unmarshal(call(operator, "POST", "/api/supply-chain/images/check", map[string]string{"reference": web + ":1", "digest": digest}, 200), &c); err != nil || c.State != want {
			t.Fatalf("check: %v %+v", err, c)
		}
	}
	refused("unsigned", "it is not signed")
	b, a := stranger.Sign(digest)
	registry.Attach("team/web", digest, "sig", b, a)
	check(supplychain.Unverified)
	refused("strange", "none of its signatures is trusted")
	call(operator, "POST", "/api/supply-chain/images/check", map[string]string{"reference": "registry.example.com/other:1", "digest": digest}, 404)
	// A registry that cannot be read holds a deployment: it says nothing.
	if _, err := db.Exec(ctx, `DELETE FROM supply_checks`); err != nil {
		t.Fatal(err)
	}
	registry.Break(true)
	call(operator, "POST", "/api/supply-chain/images/check", map[string]string{"reference": web + ":1", "digest": digest}, 502)
	refused("dark", "it could not be checked")
	registry.Break(false)
	// A warning goes on, and says why.
	rule("warn")
	if state, out := deploy("warned"); !engine.made("warned") || !strings.Contains(out, "warnings only") {
		t.Fatalf("warned %s\n%s", state, out)
	}
	// Signed since the last check: the deployment finds out by itself.
	rule("block")
	b, a = release.Sign(digest)
	registry.Attach("team/web", digest, "sig", b, a)
	if _, err := db.Exec(ctx, `UPDATE supply_checks SET result=jsonb_set(result,'{checkedAt}','"2026-01-01T00:00:00Z"')`); err != nil {
		t.Fatal(err)
	}
	if state, out := deploy("signed"); !engine.made("signed") || !strings.Contains(out, "Supply chain rules: passed") {
		t.Fatalf("signed %s\n%s", state, out)
	}
	// The tag moved between the check and the start: nothing starts.
	engine.mu.Lock()
	engine.content = "sha256:" + strings.Repeat("7", 64)
	engine.mu.Unlock()
	if state, out := deploy("moved"); state != "failed" || !strings.Contains(out, "changed while it was checked") {
		t.Fatalf("moved %s\n%s", state, out)
	}
	if row = running(); row.Check.State != supplychain.Verified || row.Check.Signers[0].Root != root.ID {
		t.Fatalf("verified %+v", row.Check)
	}
	var decisions []supplychain.Decision
	read("/api/supply-chain/decisions", &decisions)
	outcomes := map[string]int{}
	for _, d := range decisions {
		outcomes[d.Outcome]++
	}
	if outcomes["blocked"] != 3 || outcomes["warned"] != 1 || outcomes["passed"] != 2 {
		t.Fatalf("decisions %+v", decisions)
	}

	// Tenants: the same rules, on the way to the server, after the deploy
	// policies. What was checked is what the task names.
	tenantWork := func(task agentprotocol.Task) (agentprotocol.Task, error) {
		t.Helper()
		return core.app.Agents.TenantAdmit(tenant.With(ctx, tenant.ID(7)), env, 7, task)
	}
	stack := func(image string) agentprotocol.Task {
		return agentprotocol.Task{Kind: "compose", Action: "deploy", Project: "t7-app", Definition: "services:\n  web:\n    image: " + image + "\n", Tenant: "7"}
	}
	single := func(image string) agentprotocol.Task {
		return agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/v1.45/containers/create?name=t7-web", Body: []byte(`{"Image":"` + image + `","HostConfig":{"Memory":9007199254740993}}`), Tenant: "7"}
	}
	if task, err := tenantWork(stack(web + ":1")); err != nil || !strings.Contains(task.Definition, web+":1@"+digest) {
		t.Fatalf("a tenant's stack: %v\n%s", err, task.Definition)
	}
	if task, err := tenantWork(single(web + ":1")); err != nil || workload.ImageOf(task.Body) != image || !strings.Contains(string(task.Body), "9007199254740993") {
		t.Fatalf("a tenant's container: %v\n%s", err, task.Body)
	}
	for _, task := range []agentprotocol.Task{stack(registry.Host + "/team/other:1"), single(registry.Host + "/team/other:1")} {
		if _, err := tenantWork(task); !workload.IsRefused(err) || !strings.Contains(err.Error(), "/team/other:1") || strings.Contains(err.Error(), "Signed by us") {
			t.Fatalf("a tenant's image that does not meet the rule: %v", err)
		}
	}
	if task, err := tenantWork(agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/x/stop", Tenant: "7"}); err != nil || task.Path != "/containers/x/stop" {
		t.Fatalf("other tenant work: %v", err)
	}
	var asked int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM supply_decisions WHERE subject IN ('stack t7-app','container t7-web') AND outcome IN ('passed','blocked')`).Scan(&asked); err != nil || asked != 4 {
		t.Fatalf("tenant decisions: %d %v", asked, err)
	}

	// An image no rule names is recorded, and refused when everything else is
	// blocked. The content's own ID does not dodge the rule for its name.
	last := func(outcome, reason string) {
		t.Helper()
		read("/api/supply-chain/decisions", &decisions)
		if d := decisions[0]; d.Outcome != outcome || len(d.Reasons) != 1 || !strings.Contains(d.Reasons[0], reason) {
			t.Fatalf("not %s, %s: %+v", outcome, reason, d)
		}
	}
	server := environments.Environment{ID: env, Name: "production"}
	gate := func(ref string) error {
		t.Helper()
		_, err := supply.Gate(ctx, server, "container x", func() ([]supplychain.Candidate, error) { return []supplychain.Candidate{{Reference: ref}}, nil }, io.Discard)
		return err
	}
	other := "registry.example.com/unknown:1"
	if err := gate(other); err != nil {
		t.Fatal(err)
	}
	last("passed", "no rule covers it")
	read("/api/supply-chain", &overview)
	overview.Settings.OtherImages = "ask"
	call(admin, "PUT", "/api/supply-chain/settings", overview.Settings, 400)
	overview.Settings.OtherImages = "block"
	call(admin, "PUT", "/api/supply-chain/settings", overview.Settings, 200)
	overview.Settings.Version++
	// A client that does not know the setting leaves it alone.
	overview.Settings.OtherImages = ""
	call(admin, "PUT", "/api/supply-chain/settings", overview.Settings, 200)
	if err := gate(other); err == nil {
		t.Fatal("an image without a rule was let through")
	}
	last("blocked", "no rule covers it")
	if err := gate(web + ":1"); err != nil {
		t.Fatalf("a signed image: %v", err)
	}
	if err := gate(image); err != nil {
		t.Fatalf("a signed image by its ID: %v", err)
	}
	// A cluster has to name the digest; a tag would be pulled again later.
	remote := func(ref string) error {
		_, err := supply.GateRemote(ctx, server, nil, "shop/deployment/web", []string{ref}, true, io.Discard)
		return err
	}
	if err := remote(web + ":1"); err == nil || !strings.Contains(err.Error(), "name it with the digest") {
		t.Fatalf("a tag in a cluster: %v", err)
	}
	if err := remote(web + "@" + digest); err != nil {
		t.Fatalf("a digest in a cluster: %v", err)
	}
	read("/api/supply-chain", &overview)
	overview.Settings.OtherImages = "allow"
	call(admin, "PUT", "/api/supply-chain/settings", overview.Settings, 200)

	// Next to an authority a rule names its signers. One from before that
	// warns and is not enforced.
	authority := signtest.NewAuthority(t)
	call(admin, "POST", "/api/supply-chain/roots", map[string]any{"kind": "authority", "name": "Pipelines", "content": authority.Certificates, "logs": authority.Logs}, 200)
	bare := map[string]any{"name": "Anyone", "enabled": true, "mode": "block", "images": []string{registry.Host + "/team/*"}, "signers": []any{}}
	call(admin, "PUT", "/api/supply-chain/rules", map[string]any{"rules": []any{bare}}, 400)
	if _, err := db.Exec(ctx, `UPDATE supply_rules SET signers='[]',needs_signers=true`); err != nil {
		t.Fatal(err)
	}
	if err := gate(web + ":1"); err != nil {
		t.Fatal(err)
	}
	last("warned", "not enforced until it names its signers")
	var kept []supplychain.Rule
	read("/api/supply-chain/rules", &kept)
	call(admin, "PUT", "/api/supply-chain/rules", map[string]any{"rules": kept}, 200)
	if read("/api/supply-chain/rules", &kept); !kept[0].NeedsSigners {
		t.Fatalf("%+v", kept)
	}
	rule("block")
	if read("/api/supply-chain/rules", &kept); kept[0].NeedsSigners {
		t.Fatalf("%+v", kept)
	}

	// --- Starts outside a deployment --------------------------------------------
	call(viewer, "GET", "/api/supply-chain/starts", nil, 200)
	call(operator, "POST", "/api/supply-chain/starts/allowed", map[string]any{}, 403)
	call(operator, "DELETE", "/api/supply-chain/starts/allowed/x/y", nil, 403)
	if _, err := db.Exec(ctx, `INSERT INTO agents(id,approved) VALUES($1::uuid,true)`, env); err != nil {
		t.Fatal(err)
	}
	rulesFor := make(chan agentprotocol.ImageRules, 50)
	supply.Tell = func(_ context.Context, id string, rules agentprotocol.ImageRules) error {
		if id == env {
			rulesFor <- rules
		}
		return nil
	}
	// told waits for the rules the agent gets after a change.
	told := func(what string, ok func(agentprotocol.ImageRules) bool) {
		t.Helper()
		for {
			select {
			case p := <-rulesFor:
				if ok(p) {
					return
				}
			case <-time.After(time.Minute):
				t.Fatalf("the agent was not told %s", what)
			}
		}
	}
	start := func(ref, id string, more func(*agentprotocol.ImageStart)) agentprotocol.ImageVerdict {
		t.Helper()
		x := agentprotocol.ImageStart{Container: strings.Repeat("1", 64), Name: "shop-web-1", Reference: ref, ImageID: id, At: time.Now()}
		if more != nil {
			more(&x)
		}
		body, _ := json.Marshal(agentprotocol.ImageStarts{Starts: []agentprotocol.ImageStart{x}})
		out, status := supply.AgentPost(ctx, env, "started", body)
		if status != 200 {
			t.Fatalf("%d %v", status, out)
		}
		return out.(agentprotocol.ImageVerdicts).Verdicts[0]
	}
	setStarts := func(mode string) {
		t.Helper()
		read("/api/supply-chain", &overview)
		overview.Settings.Starts = mode
		call(admin, "PUT", "/api/supply-chain/settings", overview.Settings, 200)
	}
	var starts supplychain.Starts
	// Switched off, agents are left alone and everything may start.
	supply.Tick(ctx)
	if len(rulesFor) != 0 || !start(registry.Host+"/team/other:1", "sha256:"+strings.Repeat("e", 64), nil).Accepted {
		t.Fatal("starts are looked at although nobody asked for it")
	}
	read("/api/supply-chain", &overview)
	overview.Settings.Starts = "kill"
	call(admin, "PUT", "/api/supply-chain/settings", overview.Settings, 400)
	setStarts("stop")
	told("the rules", func(p agentprotocol.ImageRules) bool {
		return p.Mode == "stop" && len(p.Rules) == 1 && p.Rules[0].Mode == "block" && slices.Equal(p.Accepted, []string{image})
	})
	read("/api/supply-chain/decisions", &decisions)
	newest := decisions[0].ID
	if v := start(web+":1", image, nil); !v.Accepted {
		t.Fatalf("a signed image: %+v", v)
	}
	if read("/api/supply-chain/decisions", &decisions); decisions[0].ID != newest {
		t.Fatalf("a start that is fine was recorded: %+v", decisions[0])
	}
	// The signature is gone: the preview says so, and nothing may start.
	if _, err := db.Exec(ctx, `UPDATE supply_checks SET result=result||'{"state":"unsigned","signers":[]}'`); err != nil {
		t.Fatal(err)
	}
	registry.Break(true)
	if read("/api/supply-chain/starts", &starts); starts.Mode != "stop" || len(starts.Servers) != 1 || starts.Servers[0].Watching || len(starts.Servers[0].Images) != 1 || starts.Servers[0].Images[0].Outcome != "blocked" || !strings.Contains(starts.Servers[0].Images[0].Reasons[0], "not signed") {
		t.Fatalf("preview %+v", starts)
	}
	for range 2 {
		if v := start(web+":1", image, nil); v.Accepted || len(v.Reasons) != 1 {
			t.Fatalf("an unsigned image: %+v", v)
		}
	}
	var outside int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM supply_decisions WHERE subject='container shop-web-1 (started outside a deployment)' AND outcome='blocked'`).Scan(&outside); err != nil || outside != 1 {
		t.Fatalf("%d decisions, %v", outside, err)
	}
	// With warnings only, the same is recorded and goes on.
	setStarts("warn")
	if v := start(web+":1", image, nil); !v.Accepted {
		t.Fatalf("warned: %+v", v)
	}
	last("warned", "not signed")
	// What an agent did while Core was away is told later, once.
	setStarts("stop")
	past := time.Now().Add(-time.Minute)
	for range 2 {
		start(web+":1", image, func(x *agentprotocol.ImageStart) {
			x.Name, x.At, x.Decided, x.Stopped = "shop-late-1", past, true, true
		})
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM supply_decisions WHERE subject LIKE 'container shop-late-1 %' AND outcome='blocked' AND reasons[1] LIKE '%it stopped the container'`).Scan(&outside); err != nil || outside != 1 {
		t.Fatalf("%d late decisions, %v", outside, err)
	}
	// An administrator allows it on this server, and ends that again.
	allow := map[string]any{"environmentId": env, "imageId": image, "reason": ""}
	call(admin, "POST", "/api/supply-chain/starts/allowed", allow, 400)
	allow["reason"] = "Replaced next week"
	call(admin, "POST", "/api/supply-chain/starts/allowed", map[string]any{"environmentId": env, "imageId": "sha256:" + strings.Repeat("e", 64), "reason": "x"}, 404)
	call(admin, "POST", "/api/supply-chain/starts/allowed", allow, 200)
	told("what is allowed", func(p agentprotocol.ImageRules) bool { return slices.Equal(p.Accepted, []string{image}) })
	if !start(web+":1", image, nil).Accepted {
		t.Fatal("an allowed image")
	}
	if read("/api/supply-chain/starts", &starts); len(starts.Servers[0].Images) != 0 || len(starts.Servers[0].Allowed) != 1 || starts.Servers[0].Allowed[0].CreatedBy != "owner" {
		t.Fatalf("allowed %+v", starts)
	}
	call(admin, "DELETE", "/api/supply-chain/starts/allowed/"+env+"/"+image, nil, 200)
	call(admin, "DELETE", "/api/supply-chain/starts/allowed/"+env+"/"+image, nil, 409)
	told("that it ended", func(p agentprotocol.ImageRules) bool { return p.Mode == "stop" && len(p.Accepted) == 0 })
	// A rollback is always possible, and may start again later.
	bypassed := supply.Bypassed
	supply.Bypassed = func(context.Context) bool { return true }
	if err := gate(web + ":1"); err != nil {
		t.Fatal(err)
	}
	supply.Bypassed = bypassed
	told("what a rollback put back", func(p agentprotocol.ImageRules) bool { return slices.Equal(p.Accepted, []string{image}) })
	setStarts("allow")
	told("to stop looking", func(p agentprotocol.ImageRules) bool { return p.Mode == "allow" && len(p.Rules) == 0 })
	registry.Break(false)
	if _, err := db.Exec(ctx, `DELETE FROM supply_checks; DELETE FROM supply_allowed; DELETE FROM agents`); err != nil {
		t.Fatal(err)
	}
	supply.Tick(ctx)

	// --- Licences ------------------------------------------------------------
	var licences supplychain.LicenceReport
	if read("/api/supply-chain/licences", &licences); licences.Counts[supplychain.NoData] != 2 || len(licences.Rows) != 2 {
		t.Fatalf("licences %+v", licences)
	}
	call(admin, "POST", "/api/supply-chain/licence-exceptions", map[string]any{"component": "openssl", "licence": "*", "reason": "", "expiresAt": time.Now().AddDate(0, 1, 0)}, 400)
	call(admin, "POST", "/api/supply-chain/licence-exceptions", map[string]any{"component": "openssl", "licence": "*", "reason": "Reviewed", "expiresAt": time.Now().AddDate(5, 0, 0)}, 400)
	exception := idOf(call(admin, "POST", "/api/supply-chain/licence-exceptions", map[string]any{"component": "openssl", "licence": "*", "reason": "Reviewed", "expiresAt": time.Now().AddDate(0, 1, 0)}, 201))
	if read("/api/supply-chain/licences?verdict=excepted", &licences); licences.Counts[supplychain.Excepted] != 1 || len(licences.Rows) != 1 || licences.Rows[0].Name != "openssl" || licences.Rows[0].Until == nil {
		t.Fatalf("excepted %+v", licences)
	}
	if csv := string(call(viewer, "GET", "/api/supply-chain/licences/export", nil, 200)); !strings.HasPrefix(csv, "component,version") || !strings.Contains(csv, "openssl") {
		t.Fatal(csv)
	}
	call(admin, "DELETE", "/api/supply-chain/licence-exceptions/"+exception, nil, 200)
	call(admin, "DELETE", "/api/supply-chain/licence-exceptions/"+exception, nil, 409)

	// --- VEX -------------------------------------------------------------------
	suppressed := func() (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, `SELECT count(*) FROM vuln_exceptions x WHERE x.status='approved' AND x.kind='suppress' AND x.advisory='CVE-2026-1000'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	state := func(status string, more map[string]any) supplychain.VEX {
		t.Helper()
		in := map[string]any{"vulnerability": "CVE-2026-1000", "product": web, "status": status}
		for k, v := range more {
			in[k] = v
		}
		var v supplychain.VEX
		if err := json.Unmarshal(call(admin, "POST", "/api/supply-chain/vex", in, 201), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	call(admin, "POST", "/api/supply-chain/vex", map[string]any{"vulnerability": "CVE-2026-1000", "product": web, "status": "not_affected"}, 400)
	// Another package, or another image, is not touched.
	state("not_affected", map[string]any{"justification": "component_not_present", "package": "pkg:deb/debian/curl"})
	state("not_affected", map[string]any{"justification": "component_not_present", "product": web + "2"})
	if suppressed() != 0 {
		t.Fatal("a statement about something else suppressed the finding")
	}
	first := state("not_affected", map[string]any{"justification": "vulnerable_code_not_present"})
	if first.Applied != 1 || first.Pending != 0 || suppressed() != 1 {
		t.Fatalf("statement %+v, %d suppressed", first, suppressed())
	}
	// Its author's rights are asked again each time: without them nothing is
	// suppressed, and with them it is again.
	setRole := func(id, role string) {
		t.Helper()
		if _, err := db.Exec(ctx, `UPDATE users SET role=$2 WHERE id::text=$1`, id, role); err != nil {
			t.Fatal(err)
		}
	}
	var people []struct{ ID, Username string }
	read("/api/users", &people)
	second := people[slices.IndexFunc(people, func(u struct{ ID, Username string }) bool { return u.Username == "operator" })].ID
	if _, err := db.Exec(ctx, `UPDATE supply_vex SET created_by_id=$2 WHERE id::text=$1`, first.ID, second); err != nil {
		t.Fatal(err)
	}
	if supply.Tick(ctx); suppressed() != 0 {
		t.Fatal("a statement by someone who is no administrator any more still suppresses")
	}
	var stated []supplychain.VEX
	if read("/api/supply-chain/vex", &stated); !stated[slices.IndexFunc(stated, func(v supplychain.VEX) bool { return v.ID == first.ID })].Lapsed {
		t.Fatalf("%+v", stated)
	}
	setRole(second, "admin")
	if supply.Tick(ctx); suppressed() != 1 {
		t.Fatal("the statement does not count again")
	}
	setRole(second, "operator")
	if _, err := db.Exec(ctx, `UPDATE supply_vex SET created_by_id=(SELECT id::text FROM users WHERE username='owner'),expires_at=now()-interval '1 minute' WHERE id::text=$1`, first.ID); err != nil {
		t.Fatal(err)
	}
	if supply.Tick(ctx); suppressed() != 0 {
		t.Fatal("an expired statement still suppresses")
	}
	if _, err := db.Exec(ctx, `UPDATE supply_vex SET expires_at=now()+interval '1 day' WHERE id::text=$1`, first.ID); err != nil {
		t.Fatal(err)
	}
	if supply.Tick(ctx); suppressed() != 1 {
		t.Fatal("not suppressed again")
	}
	// A newer statement replaces it, and removing that one brings it back.
	newer := state("affected", nil)
	if suppressed() != 0 {
		t.Fatal("still suppressed after a newer statement")
	}
	call(admin, "DELETE", "/api/supply-chain/vex/"+newer.ID, nil, 200)
	if suppressed() != 1 {
		t.Fatal("the older statement does not count again")
	}
	call(admin, "DELETE", "/api/supply-chain/vex/"+first.ID, nil, 200)
	if suppressed() != 0 {
		t.Fatal("suppressed without a statement")
	}
	// Exceptions that need a second person wait for one, from here too.
	var governance map[string]any
	read("/api/vulnerabilities/policy", &governance)
	governance["secondApprover"] = true
	call(admin, "PUT", "/api/vulnerabilities/policy", governance, 200)
	document := `{"@context":"https://openvex.dev/ns/v0.2.0","author":"Example","timestamp":"2026-01-01T00:00:00Z","statements":[{"vulnerability":{"name":"CVE-2026-1000"},"products":[{"@id":"` + web + `@` + digest + `"}],"status":"not_affected","justification":"component_not_present"}]}`
	var taken supplychain.VEXImport
	if err := json.Unmarshal(call(admin, "POST", "/api/supply-chain/vex/import", map[string]string{"content": document}, 200), &taken); err != nil || taken.Added != 1 {
		t.Fatalf("%v %+v", err, taken)
	}
	if err := json.Unmarshal(call(admin, "POST", "/api/supply-chain/vex/import", map[string]string{"content": document}, 200), &taken); err != nil || taken.Added != 0 || taken.Known != 1 {
		t.Fatalf("%v %+v", err, taken)
	}
	call(admin, "POST", "/api/supply-chain/vex/import", map[string]string{"content": `{"a":1}`}, 400)
	var statements []supplychain.VEX
	read("/api/supply-chain/vex", &statements)
	at := slices.IndexFunc(statements, func(v supplychain.VEX) bool { return v.Author == "Example" })
	if at < 0 || statements[at].Pending != 1 || statements[at].Applied != 0 || suppressed() != 0 {
		t.Fatalf("an import skipped the second approver: %+v", statements)
	}

	// --- Server scope ------------------------------------------------------------
	var users []struct{ ID, Username string }
	read("/api/users", &users)
	who := users[slices.IndexFunc(users, func(u struct{ ID, Username string }) bool { return u.Username == "viewer" })].ID
	read("/api/vulnerabilities/policy", &governance)
	governance["access"] = map[string][]string{who: {}}
	call(admin, "PUT", "/api/vulnerabilities/policy", governance, 200)
	// Someone limited to some Servers cannot say what other images are made of.
	limited := users[slices.IndexFunc(users, func(u struct{ ID, Username string }) bool { return u.Username == "operator" })].ID
	governance["access"] = map[string][]string{who: {}, limited: {env}}
	var fresh map[string]any
	read("/api/vulnerabilities/policy", &fresh)
	fresh["access"] = governance["access"]
	call(admin, "PUT", "/api/vulnerabilities/policy", fresh, 200)
	call(operator, "POST", "/api/supply-chain/sboms", map[string]any{"image": built, "content": sbom}, 403)
	call(operator, "POST", "/api/supply-chain/sboms", map[string]any{"image": web + "@" + digest, "content": sbom}, 201)
	if p := search(viewer, "q=openssl"); p.Total != 0 {
		t.Fatalf("out of scope: %+v", p)
	}
	if p := search(viewer, "purl=pkg:npm/@scope/web"); p.Total != 0 {
		t.Fatalf("a pipeline's document out of scope: %+v", p)
	}
	for _, p := range []string{"/images", "/sboms", "/decisions"} {
		if got := strings.TrimSpace(string(call(viewer, "GET", "/api/supply-chain"+p, nil, 200))); got != "[]" {
			t.Fatalf("%s out of scope: %s", p, got)
		}
	}
	if readAs(viewer, "/api/supply-chain", &overview); overview.Images != 0 || overview.WithSBOM != 0 {
		t.Fatalf("overview out of scope: %+v", overview)
	}
	var leaked int
	if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM audit a WHERE a::text LIKE $1)+(SELECT count(*) FROM jobs j WHERE j::text LIKE $1)+(SELECT count(*) FROM supply_checks c WHERE c::text LIKE $1)+(SELECT count(*) FROM supply_decisions d WHERE d::text LIKE $1)`, "%"+supplytest.RegistrySecret+"%").Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("%v: %d places hold the registry's secret", err, leaked)
	}
}
