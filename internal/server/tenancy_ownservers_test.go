package server

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
	"wemanageit/internal/tenancy/workload"
)

// ownServersCovered names the routes TestTenantOwnServers and
// TestTenantImagePulls try, for TestTenancyOpenModules.
func (f tenancyFixture) ownServersCovered(cover func(...string), otto, vera *http.Client) {
	cover("GET /api/tenant/servers/enrolment", "POST /api/tenant/servers/enrolment", "DELETE /api/tenant/servers/enrolment/{id}", "POST /api/tenant/servers/{id}/remove",
		"GET /api/tenant/registries", "GET /api/tenant/stacks/{id}/versions")
	none := "00000000-0000-4000-8000-000000000000"
	for _, c := range []*http.Client{otto, vera} {
		f.expect(c, "GET", "/api/tenant/servers/enrolment", nil, nil, 403, "")
		f.expect(c, "POST", "/api/tenant/servers/enrolment", map[string]any{"name": "x"}, nil, 403, "")
		f.expect(c, "DELETE", "/api/tenant/servers/enrolment/"+none, nil, nil, 403, "")
		f.expect(c, "POST", "/api/tenant/servers/"+none+"/remove", map[string]any{"confirm": "x"}, nil, 403, "")
		f.expect(c, "GET", "/api/tenant/stacks/"+none+"/versions", nil, nil, 404, "")
	}
}

// ownServersFixture is two tenants, alpha (ann, with otto as operator) and
// bravo (ben), and a Core that offers tenants work.
func ownServersFixture(t *testing.T, name string) (f tenancyFixture, alpha, bravo int64, ann, ben *http.Client) {
	f = tenancyFixture{newInfraFixture(t, name, nil)}
	for _, q := range []string{`UPDATE tenancy_settings SET enabled=true`, `UPDATE auth_settings SET public_url='https://core.invalid'`} {
		if _, err := f.app.Auth.DB.Exec(f.ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	a, b := f.createTenant("alpha"), f.createTenant("bravo")
	f.accept(a.Invitation.Token, "ann")
	f.accept(b.Invitation.Token, "ben")
	saved := agentprotocol.Tenancy
	agentprotocol.Tenancy = strconv.Itoa(workload.Version)
	t.Cleanup(func() { agentprotocol.Tenancy = saved })
	return f, a.Tenant.ID, b.Tenant.ID, f.login("ann", "alpha", 200), f.login("ben", "bravo", 200)
}

// limits changes some of a tenant's limits.
func (f tenancyFixture) limits(id int64, change map[string]any) {
	f.t.Helper()
	path := fmt.Sprintf("/api/tenants/%d/limits", id)
	var cur map[string]any
	f.decode(f.expect(f.admin, "GET", path, nil, nil, 200, ""), &cur)
	for k, v := range change {
		cur[k] = v
	}
	f.expect(f.admin, "PUT", path, cur, nil, 200, "")
}

// TestTenantOwnServers covers the servers a tenant connects itself: only
// where the platform allows it, with a one-use command, dedicated to the
// tenant in name and identity from the first moment, and nobody else's.
func TestTenantOwnServers(t *testing.T) {
	f, alpha, bravo, ann, ben := ownServersFixture(t, "tenantownservers")
	db := f.app.Auth.DB
	const route = "/api/tenant/servers/enrolment"
	var state tenancy.Enrolment
	f.decode(f.expect(ann, "GET", route, nil, nil, 200, ""), &state)
	if state.Allowed {
		t.Fatal("a tenant may connect servers without the platform's leave")
	}
	f.expect(ann, "POST", route, map[string]any{"name": "web-1"}, nil, 403, "Your provider does not let your tenant connect servers of its own")
	f.limits(alpha, map[string]any{"ownServers": true})
	f.limits(bravo, map[string]any{"ownServers": true})
	f.expect(ann, "POST", route, map[string]any{"name": " "}, nil, 400, "")
	f.expect(ann, "POST", route, map[string]any{"name": "web-1", "hours": 169}, nil, 400, "")
	f.expect(ann, "POST", route, map[string]any{"name": "web-1", "hostManagement": true}, nil, 400, "")

	exported := regexp.MustCompile(`export \w+='?([^';]+)'?;`)
	command := func(c *http.Client, name string) (tenancy.EnrolCommand, string) {
		t.Helper()
		var out tenancy.EnrolCommand
		f.decode(f.expect(c, "POST", route, map[string]any{"name": name}, nil, 201, ""), &out)
		m := exported.FindStringSubmatch(out.Command)
		if m == nil {
			t.Fatalf("no key in %q", out.Command)
		}
		for _, flag := range []string{"--host-management", "--terminal", "--host-scripts", "--backup-commands", "--plugin-relay", "--no-docker-restricted"} {
			if strings.Contains(out.Command, flag) {
				t.Fatalf("a tenant's command has %s", flag)
			}
		}
		return out, m[1]
	}
	enroll := func(key, name string, status int) agentprotocol.Identity {
		t.Helper()
		csr, _ := newCSRKey(t)
		var id agentprotocol.Identity
		body := f.expect(anonymous(), "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: key, Name: name, CSR: csr}, nil, status, "")
		if status == 201 {
			f.decode(body, &id)
		}
		return id
	}

	// The platform has a server of the same name: alpha's gets another, and
	// is not told.
	if _, err := db.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES(gen_random_uuid(),'web-1','agent://x','{}')`); err != nil {
		t.Fatal(err)
	}
	first, key := command(ann, "web-1")
	f.decode(f.expect(ann, "GET", route, nil, nil, 200, ""), &state)
	if !state.Allowed || len(state.Pending) != 1 || state.Pending[0].ID != first.ID {
		t.Fatalf("pending %+v", state)
	}
	f.decode(f.expect(ben, "GET", route, nil, nil, 200, ""), &state)
	if len(state.Pending) != 0 {
		t.Fatalf("bravo sees alpha's command: %+v", state)
	}
	f.expect(ben, "DELETE", route+"/"+first.ID, nil, nil, 404, "Install command not found")
	agent := f.runFakeAgent("web-1", key)
	id := agent.identity.ID
	enroll(key, "web-1", 401)
	f.decode(f.expect(ann, "GET", route, nil, nil, 200, ""), &state)
	if len(state.Pending) != 0 {
		t.Fatalf("a used command is still pending: %+v", state)
	}

	type server struct {
		ID, Name, Mode string
		Own, Ready     bool
	}
	servers := func(c *http.Client) (out []server) {
		t.Helper()
		f.decode(f.expect(c, "GET", "/api/tenant/servers", nil, nil, 200, ""), &out)
		return out
	}
	if got := servers(ann); len(got) != 1 || got[0] != (server{id, "web-1 alpha", "dedicated", true, true}) {
		t.Fatalf("alpha's servers %+v", got)
	}
	if got := servers(ben); len(got) != 0 {
		t.Fatalf("bravo's servers %+v", got)
	}
	// Its certificate names the tenant, and one that names nobody or
	// another is not its identity.
	block, _ := pem.Decode([]byte(agent.identity.Certificate))
	var der []byte
	if block != nil {
		der = block.Bytes
	} else {
		der, _ = base64.StdEncoding.DecodeString(agent.identity.Certificate)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil || !slices.Contains(cert.Subject.OrganizationalUnit, fmt.Sprintf("tenant:%d", alpha)) {
		t.Fatalf("certificate %v %v", cert, err)
	}
	if status, _ := agent.signed(f.ctx, "result", agentprotocol.Result{ID: "none"}); status == 401 || status == 403 {
		t.Fatalf("the server's own certificate: %d", status)
	}
	if _, err := db.Exec(f.ctx, `UPDATE agent_certificates SET for_tenant=$2 WHERE agent_id::text=$1`, id, bravo); err != nil {
		t.Fatal(err)
	}
	if status, _ := agent.signed(f.ctx, "result", agentprotocol.Result{ID: "none"}); status != 401 && status != 403 {
		t.Fatalf("a certificate of another tenant's: %d", status)
	}
	if _, err := db.Exec(f.ctx, `UPDATE agent_certificates SET for_tenant=$2 WHERE agent_id::text=$1`, id, alpha); err != nil {
		t.Fatal(err)
	}

	// The platform cannot hand it on, and even a wrong offer opens nothing.
	f.expect(f.admin, "PUT", "/api/tenancy/nodes/"+id, map[string]any{"mode": "dedicated", "tenantId": bravo, "version": 1, "confirm": "web-1 alpha"}, nil, 409, "This server was enrolled for one tenant and its identity belongs to it. To use it elsewhere, revoke it and enroll it again.")
	f.expect(f.admin, "PUT", "/api/tenancy/nodes/"+id, map[string]any{"mode": "shared", "share": true, "version": 1, "confirm": "web-1 alpha"}, nil, 409, "")
	if err := f.app.Agents.TenantNode(f.ctx, id, tenant.ID(alpha)); err != nil {
		t.Fatalf("alpha's own server: %v", err)
	}
	if _, err := db.Exec(f.ctx, `UPDATE tenant_nodes SET mode='shared',tenant_id=NULL WHERE environment_id::text=$1`, id); err != nil {
		t.Fatal(err)
	}
	if f.app.Agents.TenantNode(f.ctx, id, tenant.ID(bravo)) == nil {
		t.Fatal("bravo reached alpha's server through a wrong offer")
	}
	if _, err := db.Exec(f.ctx, `UPDATE tenant_nodes SET mode='dedicated',tenant_id=$2 WHERE environment_id::text=$1`, id, alpha); err != nil {
		t.Fatal(err)
	}

	// The limit holds when the command is made and when it is used; two
	// commands do not take one last place twice.
	_, second := command(ann, "web-2")
	_, third := command(ann, "web-3")
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_quotas(tenant_id,overrides) VALUES($1,'{"servers":{"soft":null,"hard":2}}') ON CONFLICT(tenant_id) DO UPDATE SET overrides=EXCLUDED.overrides`, alpha); err != nil {
		t.Fatal(err)
	}
	enroll(second, "web-2", 201)
	if body := f.expect(anonymous(), "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: third, Name: "web-3", CSR: func() string { c, _ := newCSRKey(t); return c }()}, nil, 403, ""); !strings.Contains(string(body), "limit of 2 servers") {
		t.Fatalf("the refusal at the server: %s", body)
	}
	f.expect(ann, "POST", route, map[string]any{"name": "web-4"}, nil, 409, "")
	if got := servers(ann); len(got) != 2 {
		t.Fatalf("a refused server stayed: %+v", got)
	}
	if _, err := db.Exec(f.ctx, `DELETE FROM tenant_quotas WHERE tenant_id=$1`, alpha); err != nil {
		t.Fatal(err)
	}

	// Cancelled, and suspended.
	fourth, key4 := command(ann, "web-4")
	f.expect(ann, "DELETE", route+"/"+fourth.ID, nil, nil, 204, "")
	enroll(key4, "web-4", 401)
	_, key5 := command(ben, "bravo-1")
	if _, err := db.Exec(f.ctx, `UPDATE tenants SET status='suspended' WHERE id=$1`, bravo); err != nil {
		t.Fatal(err)
	}
	enroll(key5, "bravo-1", 403)
	if _, err := db.Exec(f.ctx, `UPDATE tenants SET status='active' WHERE id=$1`, bravo); err != nil {
		t.Fatal(err)
	}

	// Removing it takes its name typed, and ends its identity.
	f.expect(ben, "POST", "/api/tenant/servers/"+id+"/remove", map[string]any{"confirm": "web-1 alpha"}, nil, 404, "Server not found")
	f.expect(ann, "POST", "/api/tenant/servers/"+id+"/remove", map[string]any{"confirm": "web-1"}, nil, 400, "Type the server's name to confirm")
	f.expect(ann, "POST", "/api/tenant/servers/"+id+"/remove", map[string]any{"confirm": "web-1 alpha"}, nil, 204, "")
	if status, _ := agent.signed(context.Background(), "result", agentprotocol.Result{ID: "none"}); status != 401 && status != 403 {
		t.Fatalf("a removed server still speaks: %d", status)
	}
	if got := servers(ann); len(got) != 1 {
		t.Fatalf("after removal %+v", got)
	}
	var seen int
	_ = db.QueryRow(f.ctx, `SELECT count(DISTINCT action) FROM audit WHERE tenant_id=$1 AND action IN ('tenancy.server.command','tenancy.server.command.cancel','tenancy.server.enrol','tenancy.server.remove')`, alpha).Scan(&seen)
	if seen != 4 {
		t.Fatalf("%d of 4 steps are in the tenant's activity", seen)
	}
}

// TestTenantImagePulls covers the images Core pulls for a tenant (only
// from its list, as nobody) and the newer versions its Stacks could run.
func TestTenantImagePulls(t *testing.T) {
	f, alpha, bravo, ann, ben := ownServersFixture(t, "tenantimagepulls")
	agent := f.startFakeAgent("pulls")
	id := agent.identity.ID
	if _, err := f.app.Auth.DB.Exec(f.ctx, `INSERT INTO tenant_nodes(environment_id,mode) VALUES($1::uuid,'shared')`, id); err != nil {
		t.Fatal(err)
	}
	agent.registry = map[string]bool{"ghcr.io/acme/web:1.0.0": true, "ghcr.io/acme/web:1.2.0": true, "ghcr.io/other/web:1.0.0": true, "redis:7": true}
	pulled := func(want ...string) {
		t.Helper()
		agent.mu.Lock()
		defer agent.mu.Unlock()
		if !slices.Equal(agent.pulled, want) {
			t.Fatalf("pulled %v, want %v", agent.pulled, want)
		}
	}
	box := func(name, image string) map[string]any {
		return map[string]any{"name": name, "image": image, "memoryMb": 64, "cpus": 0.1, "pids": 50}
	}
	stack := func(images ...string) string {
		out := "services:\n"
		for i, image := range images {
			out += fmt.Sprintf("  s%d:\n    image: %s # keep\n    mem_limit: 64m\n    cpus: 0.1\n    pids_limit: 50\n", i, image)
		}
		return out
	}
	base := "/api/tenant/servers/" + id + "/containers"
	// Nothing is pulled by default.
	f.expect(ann, "POST", base, box("a", "ghcr.io/acme/web:1.0.0"), nil, 400, "")
	pulled()
	for _, bad := range []string{"*", "library/*", "ghcr.io/a b", "*.io/x", "ghcr.io/x@y"} {
		var cur map[string]any
		path := fmt.Sprintf("/api/tenants/%d/limits", alpha)
		f.decode(f.expect(f.admin, "GET", path, nil, nil, 200, ""), &cur)
		cur["pullRegistries"] = []string{bad}
		f.expect(f.admin, "PUT", path, cur, nil, 400, "")
	}
	f.limits(alpha, map[string]any{"pullRegistries": []string{" GHCR.io/acme/* ", "docker.io"}})
	var list tenancy.PullList
	f.decode(f.expect(ann, "GET", "/api/tenant/registries", nil, nil, 200, ""), &list)
	if !slices.Equal(list.Registries, []string{"ghcr.io/acme/*", "docker.io/*"}) {
		t.Fatalf("list %v", list)
	}
	f.expect(ann, "POST", base, box("a", "ghcr.io/acme/web:1.0.0"), nil, 201, "")
	pulled("ghcr.io/acme/web:1.0.0")
	// What is on the server is not pulled again; another path of the same
	// registry, and another tenant, get nothing.
	f.expect(ann, "POST", base, box("b", "ghcr.io/acme/web:1.0.0"), nil, 201, "")
	f.expect(ann, "POST", base, box("c", "ghcr.io/other/web:1.0.0"), nil, 400, "")
	f.expect(ann, "POST", base, box("c", "ghcr.io/acme/../other/web:1.0.0"), nil, 400, "")
	f.expect(ben, "POST", base, box("d", "redis:7"), nil, 400, "")
	pulled("ghcr.io/acme/web:1.0.0")
	// A Stack pulls what it lacks; one image off the list stops it before
	// it is saved.
	code, _ := f.do(ann, "POST", "/api/tenant/stacks", map[string]any{"serverId": id, "name": "bad", "definition": stack("redis:7", "ghcr.io/other/web:1.0.0")}, nil)
	if code != 400 {
		t.Fatalf("a Stack with an image off the list: %d", code)
	}
	var s struct {
		ID       string
		Version  int
		Deployed bool
	}
	agent.mu.Lock()
	agent.pulled = nil
	delete(agent.images, "redis:7")
	agent.mu.Unlock()
	f.decode(f.expect(ann, "POST", "/api/tenant/stacks", map[string]any{"serverId": id, "name": "shop", "definition": stack("ghcr.io/acme/web:1.0.0", "redis:7", "nginx:1.27")}, nil, 201, ""), &s)
	if !s.Deployed {
		t.Fatal("the Stack did not deploy")
	}
	pulled("redis:7")
	// Update asks again for each image on the list whose tag may have moved.
	agent.mu.Lock()
	agent.pulled, agent.registry["nginx:1.27"] = nil, true
	agent.mu.Unlock()
	f.expect(ann, "POST", "/api/tenant/stacks/"+s.ID+"/deploy", nil, nil, 200, "")
	pulled()
	f.expect(ann, "POST", "/api/tenant/stacks/"+s.ID+"/update", nil, nil, 200, "")
	pulled("ghcr.io/acme/web:1.0.0", "nginx:1.27", "redis:7")

	// An hour's pulls are counted; what is there already is not.
	if _, err := f.app.Auth.DB.Exec(f.ctx, `INSERT INTO audit(actor,action,resource,outcome,tenant_id) SELECT 'ann','tenancy.image.pull','x','success',$1 FROM generate_series(1,30)`, alpha); err != nil {
		t.Fatal(err)
	}
	f.expect(ann, "POST", base, box("e", "ghcr.io/acme/web:1.2.0"), nil, 409, "Your tenant pulled 30 images in the last hour. Try again later")
	f.expect(ann, "POST", base, box("e", "ghcr.io/acme/web:1.0.0"), nil, 201, "")

	// Newer versions, read as nobody and only from the list.
	asked := []string{}
	m := f.app.Tenancy
	m.ImageTags = func(ctx context.Context, _, image string) ([]string, error) {
		if tenant.Of(ctx) != tenant.ID(alpha) {
			t.Errorf("tags of %s read as tenant %v", image, tenant.Of(ctx))
		}
		asked = append(asked, image)
		if strings.Contains(image, "nginx") {
			return nil, errors.New("secret internal address")
		}
		return []string{"0.9.0", "1.0.0", "1.2.0", "latest", "7", "bad tag"}, nil
	}
	var v tenancy.StackVersions
	f.decode(f.expect(ann, "GET", "/api/tenant/stacks/"+s.ID+"/versions", nil, nil, 200, ""), &v)
	if len(v.Images) != 3 || v.Images[0].State != "newer" || v.Images[0].Target != "ghcr.io/acme/web:1.2.0" || v.Images[2].State != "unknown" || strings.Contains(v.Images[2].Message, "secret") {
		t.Fatalf("versions %+v", v)
	}
	if !strings.Contains(v.Definition, "image: ghcr.io/acme/web:1.2.0 # keep") || !strings.Contains(v.Definition, "image: redis:7 # keep") {
		t.Fatalf("the proposed file:\n%s", v.Definition)
	}
	f.expect(ben, "GET", "/api/tenant/stacks/"+s.ID+"/versions", nil, nil, 404, "")
	f.limits(alpha, map[string]any{"pullRegistries": []string{}})
	asked = nil
	f.decode(f.expect(ann, "GET", "/api/tenant/stacks/"+s.ID+"/versions", nil, nil, 200, ""), &v)
	if len(asked) != 0 || v.Images[0].State != "unknown" {
		t.Fatalf("a registry off the list was read: %v", asked)
	}
	_ = bravo
	agent.mu.Lock()
	defer agent.mu.Unlock()
	if len(agent.violations) > 0 {
		t.Fatalf("violations: %v", agent.violations)
	}
}
