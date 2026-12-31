package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/tenancy"
	"wemanageit/internal/tenancy/workload"
)

// TestTenantRoles covers a tenant's own roles and its groups: what a role
// opens and closes, that it never does more than the one it is based on,
// and a group whose role holds on some servers only.
func TestTenantRoles(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenantroles", nil)}
	db := f.app.Auth.DB
	if _, err := db.Exec(f.ctx, `UPDATE tenancy_settings SET enabled=true`); err != nil {
		t.Fatal(err)
	}
	alpha, bravo := f.createTenant("alpha"), f.createTenant("bravo")
	f.accept(alpha.Invitation.Token, "ann")
	f.accept(bravo.Invitation.Token, "ben")
	ann, ben := f.login("ann", "alpha", 200), f.login("ben", "bravo", 200)
	join := func(role, name string) *http.Client {
		f.accept(f.invite(ann, role), name)
		return f.login(name, "alpha", 200)
	}

	server := func(name, mode string, owner any) string {
		var id string
		if err := db.QueryRow(f.ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES(gen_random_uuid(),$1,'agent://x','{}') RETURNING id::text`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(f.ctx, `INSERT INTO tenant_nodes(environment_id,mode,tenant_id) VALUES($1::uuid,$2,$3)`, id, mode, owner); err != nil {
			t.Fatal(err)
		}
		return id
	}
	one, two, other := server("one", "dedicated", alpha.Tenant.ID), server("two", "dedicated", alpha.Tenant.ID), server("ben-box", "dedicated", bravo.Tenant.ID)
	stack := func(server, name string) string {
		var id string
		sealed := f.app.Auth.Vault.Seal("services:\n  web:\n    image: nginx\n")
		if err := db.QueryRow(f.ctx, `INSERT INTO stacks(id,environment_id,name,definition,tenant_id) VALUES(gen_random_uuid(),$1::uuid,$2,$3,$4) RETURNING id::text`, server, workload.Prefix(alpha.Tenant.ID)+name, sealed, alpha.Tenant.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	stackOne, stackTwo := stack(one, "a"), stack(two, "b")

	// Roles: only Owners and Admins, and never more than the base.
	var roles tenancy.TenantRoles
	role := func(name, base string, areas map[string]string) string {
		f.decode(f.expect(ann, "POST", "/api/tenant/roles", tenancy.RoleInput{Name: name, Base: base, Areas: areas}, nil, 200, ""), &roles)
		return roles.Roles[slices.IndexFunc(roles.Roles, func(r tenancy.TenantRole) bool { return r.Name == name })].ID
	}
	for _, bad := range []tenancy.RoleInput{
		{Name: "x", Base: "admin"}, {Name: "", Base: "viewer"},
		{Name: "x", Base: "viewer", Areas: map[string]string{"servers": "change"}},
		{Name: "x", Base: "operator", Areas: map[string]string{"secrets": "change"}},
		{Name: "x", Base: "operator", Areas: map[string]string{"members": "see"}},
		{Name: "x", Base: "operator", Areas: map[string]string{"servers": "all"}},
	} {
		f.expect(ann, "POST", "/api/tenant/roles", bad, nil, 400, "")
	}
	deployer := role("Deployer", "operator", map[string]string{"servers": "change", "network": "see", "errors": "none", "advertising": "see"})
	f.expect(ann, "POST", "/api/tenant/roles", tenancy.RoleInput{Name: "deployer", Base: "viewer"}, nil, 409, "That name is taken")
	closed := role("Closed", "viewer", map[string]string{})

	// An invitation can carry it; another tenant's cannot be used.
	f.expect(ben, "POST", "/api/tenant/invitations", map[string]any{"role": deployer, "days": 1}, nil, 400, "Choose a role of owner, admin, operator, billing or viewer, or one of the tenant's own")
	f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "custom-nope", "days": 1}, nil, 400, "Choose a role of owner, admin, operator, billing or viewer, or one of the tenant's own")
	dee := join(deployer, "dee")
	var view tenancy.TenantView
	f.decode(f.expect(dee, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if view.Tenant.Role != "operator" || view.Tenant.RoleName != "Deployer" || !view.Can["servers"].Change || !view.Can["network"].See || view.Can["network"].Change || view.Can["errors"].See || view.Can["secrets"].See {
		t.Fatalf("dee: %+v", view)
	}
	for _, s := range []string{"tenant/errors", "tenant/secrets", "tenant/logs", "tenant/web-analytics", "tenant/roles", "tenant/groups"} {
		if slices.Contains(view.Sections, s) {
			t.Errorf("dee sees %s", s)
		}
	}
	for _, s := range []string{"tenant/servers", "tenant/stacks", "tenant/network", "tenant/members", "tenant/overview"} {
		if !slices.Contains(view.Sections, s) {
			t.Errorf("dee does not see %s", s)
		}
	}
	const refused = "Your role in this tenant does not allow this"
	for _, path := range []string{"/api/errors/projects", "/api/tenant/secrets", "/api/tenant/logs", "/api/tenant/metrics?query=up", "/api/web-analytics/sites", "/api/tenant/roles", "/api/tenant/groups", "/api/tenant/usage"} {
		f.expect(dee, "GET", path, nil, nil, 403, "")
	}
	f.expect(dee, "GET", "/api/ipam/kinds", nil, nil, 200, "")
	f.expect(dee, "POST", "/api/ipam/objects/prefixes", map[string]any{}, nil, 403, refused)
	f.expect(dee, "GET", "/api/tenant/stacks/"+stackOne, nil, nil, 200, "")
	// The gate lets the change through: its handler refuses the empty body.
	f.expect(dee, "PUT", "/api/tenant/stacks/"+stackOne, map[string]any{}, nil, 400, "")
	f.expect(dee, "POST", "/api/tenant/roles", tenancy.RoleInput{Name: "x", Base: "operator"}, nil, 403, "")

	// Advertising: a tenant reads what ran for it, and nothing else of the
	// workspace.
	if _, err := db.Exec(f.ctx, `INSERT INTO advertising_client_reports(account_id,data,at,tenant_id) VALUES(gen_random_uuid(),'{"account":"Shop EU"}',now(),$1)`, alpha.Tenant.ID); err != nil {
		t.Fatal(err)
	}
	for who, want := range map[*http.Client]int{dee: 1, ben: 0} {
		var mine struct{ Accounts []struct{ Account string } }
		f.decode(f.expect(who, "GET", "/api/advertising/client", nil, nil, 200, ""), &mine)
		if len(mine.Accounts) != want {
			t.Errorf("the ads of a tenant's member: %+v, want %d", mine, want)
		}
	}
	f.expect(dee, "GET", "/api/advertising/client/pictures/"+one, nil, nil, 404, "")
	for _, path := range []string{"/api/advertising", "/api/advertising/accounts", "/api/advertising/library", "/api/advertising/report", "/api/advertising/clients"} {
		f.expect(ann, "GET", path, nil, nil, 404, "")
	}

	// Their key does no more than they do.
	var key struct{ Key string }
	f.decode(f.expect(dee, "POST", "/api/me/api-keys", map[string]any{"name": "k", "role": "operator", "days": 1}, nil, 201, ""), &key)
	bearer := map[string]string{"Authorization": "Bearer " + key.Key}
	f.expect(anonymous(), "GET", "/api/errors/projects", nil, bearer, 403, refused)
	f.expect(anonymous(), "GET", "/api/tenant/stacks", nil, bearer, 200, "")

	// A role somebody has stays; changing it applies at once.
	f.expect(ann, "DELETE", "/api/tenant/roles/"+deployer, nil, nil, 409, "Members, groups, invitations or provider groups still use this role; give them another one first")
	f.expect(ben, "DELETE", "/api/tenant/roles/"+closed, nil, nil, 404, "Role not found")
	f.expect(ann, "PUT", "/api/tenant/roles/"+deployer, tenancy.RoleInput{Name: "Deployer", Base: "operator", Areas: map[string]string{"errors": "see"}, Version: 9}, nil, 409, "This changed since you opened it; reload and try again")
	f.expect(ann, "PUT", "/api/tenant/roles/"+deployer, tenancy.RoleInput{Name: "Deployer", Base: "viewer", Areas: map[string]string{"errors": "see"}, Version: 1}, nil, 200, "")
	f.expect(dee, "GET", "/api/errors/projects", nil, nil, 200, "")
	f.expect(dee, "GET", "/api/tenant/stacks", nil, nil, 403, refused)
	f.expect(anonymous(), "GET", "/api/tenant/stacks", nil, bearer, 403, refused)

	// Groups. Noor's own role opens nothing; the group makes Noor an
	// Operator of one server.
	noor := join(closed, "noor")
	noorID, annID, benID := f.memberID(alpha.Tenant.ID, "noor"), f.memberID(alpha.Tenant.ID, "ann"), f.memberID(bravo.Tenant.ID, "ben")
	f.expect(noor, "GET", "/api/tenant/servers", nil, nil, 403, refused)
	group := tenancy.GroupInput{Name: "Night Shift", Role: "operator", Servers: []string{one}, Members: []string{noorID}}
	for _, c := range []struct {
		change func(g *tenancy.GroupInput)
		status int
	}{
		{func(g *tenancy.GroupInput) { g.Role = "admin" }, 400},
		{func(g *tenancy.GroupInput) { g.Role = "owner" }, 400},
		{func(g *tenancy.GroupInput) { g.Role = "custom-" + noorID }, 400},
		{func(g *tenancy.GroupInput) { g.Servers = []string{} }, 400},
		{func(g *tenancy.GroupInput) { g.Servers = []string{other} }, 404},
		{func(g *tenancy.GroupInput) { g.Members = []string{benID} }, 404},
	} {
		g := group
		c.change(&g)
		f.expect(ann, "POST", "/api/tenant/groups", g, nil, c.status, "")
	}
	var groups []tenancy.TenantGroup
	f.decode(f.expect(ann, "POST", "/api/tenant/groups", group, nil, 200, ""), &groups)
	if len(groups) != 1 || groups[0].Servers[0] != one || len(groups[0].Members) != 1 {
		t.Fatalf("groups %+v", groups)
	}
	var servers []tenancy.TenantServer
	f.decode(f.expect(noor, "GET", "/api/tenant/servers", nil, nil, 200, ""), &servers)
	if len(servers) != 1 || servers[0].ID != one || !servers[0].CanChange {
		t.Fatalf("noor's servers %+v", servers)
	}
	var stacks []tenancy.TenantStack
	f.decode(f.expect(noor, "GET", "/api/tenant/stacks", nil, nil, 200, ""), &stacks)
	if len(stacks) != 1 || stacks[0].ID != stackOne {
		t.Fatalf("noor's Stacks %+v", stacks)
	}
	f.expect(noor, "GET", "/api/tenant/stacks/"+stackTwo, nil, nil, 404, "")
	f.expect(noor, "PUT", "/api/tenant/stacks/"+stackTwo, map[string]any{"definition": "services: {}", "version": 1}, nil, 404, "")
	f.expect(noor, "DELETE", "/api/tenant/stacks/"+stackTwo, map[string]any{"confirm": "b"}, nil, 404, "")
	f.expect(noor, "GET", "/api/tenant/servers/"+two+"/containers", nil, nil, 404, "Server not found")
	f.expect(noor, "POST", "/api/tenant/servers/"+two+"/containers/x/stop", nil, nil, 404, "Server not found")
	f.expect(noor, "POST", "/api/tenant/servers/"+two+"/containers", map[string]any{"name": "x", "image": "nginx"}, nil, 404, "Server not found")
	// Outside servers a group limited to some gives nothing.
	f.expect(noor, "GET", "/api/ipam/kinds", nil, nil, 403, refused)
	f.expect(noor, "GET", "/api/errors/projects", nil, nil, 403, refused)
	// Logs and metrics are read for those servers only.
	scope, err := query.TenantScope(tenant.WithServers(f.ctx, []string{one, other}), db, tenant.ID(alpha.Tenant.ID))
	if err != nil || !slices.Equal(scope.Environments, []string{one}) {
		t.Fatalf("scope %+v %v", scope, err)
	}
	f.expect(noor, "GET", "/api/tenant/logs", nil, nil, 200, "")

	// A Viewer in the group looks everywhere and changes there only.
	vic := join("viewer", "vic")
	group.Members, group.Version = []string{noorID, f.memberID(alpha.Tenant.ID, "vic")}, 1
	f.expect(ann, "PUT", "/api/tenant/groups/"+groups[0].ID, group, nil, 200, "")
	f.expect(ben, "PUT", "/api/tenant/groups/"+groups[0].ID, tenancy.GroupInput{Name: "x", Role: "viewer", Version: 2}, nil, 409, "")
	f.expect(ben, "DELETE", "/api/tenant/groups/"+groups[0].ID, nil, nil, 404, "Group not found")
	f.decode(f.expect(vic, "GET", "/api/tenant/servers", nil, nil, 200, ""), &servers)
	if len(servers) != 2 || !servers[0].CanChange || servers[1].CanChange {
		t.Fatalf("vic's servers %+v", servers)
	}
	f.expect(vic, "PUT", "/api/tenant/stacks/"+stackOne, map[string]any{}, nil, 400, "")
	f.expect(vic, "PUT", "/api/tenant/stacks/"+stackTwo, map[string]any{"definition": "services: {}", "version": 1}, nil, 404, "")

	// People the identity provider lists in a group belong to it too.
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_identity_providers(id,tenant_id,name,kind,issuer,client_id,secret,enabled) VALUES(gen_random_uuid(),$1,'x','oidc','https://x','c','',true)`, alpha.Tenant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_identities(id,tenant_id,provider_id,user_id,subject,groups) SELECT gen_random_uuid(),tenant_id,id,$2::uuid,'s','{it}' FROM tenant_identity_providers WHERE tenant_id=$1`, alpha.Tenant.ID, f.memberID(alpha.Tenant.ID, "dee")); err != nil {
		t.Fatal(err)
	}
	f.decode(f.expect(ann, "POST", "/api/tenant/groups", tenancy.GroupInput{Name: "IT", Role: "billing", ProviderGroup: "it", Members: []string{}}, nil, 200, ""), &groups)
	if groups[0].Name != "IT" || groups[0].FromProvider != 1 {
		t.Fatalf("groups %+v", groups)
	}
	f.expect(dee, "GET", "/api/tenant/usage", nil, nil, 200, "")
	f.decode(f.expect(dee, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if !slices.Contains(view.Sections, "tenant/usage") || slices.Contains(view.Sections, "tenant/roles") {
		t.Fatalf("dee sees %v", view.Sections)
	}

	// Leaving the tenant leaves its groups: coming back does not bring the
	// group's role back.
	f.expect(ann, "DELETE", "/api/tenant/members/"+noorID, nil, nil, 200, "")
	var n int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM tenant_group_members WHERE user_id=$1::uuid`, noorID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("noor is still in %d groups %v", n, err)
	}
	// An Owner stays one whatever the groups say, and a removed group takes
	// its role away at once.
	group.Members, group.Version = []string{annID}, 2
	f.expect(ann, "PUT", "/api/tenant/groups/"+f.groupID("Night Shift"), group, nil, 200, "")
	f.expect(ann, "GET", "/api/tenant/roles", nil, nil, 200, "")
	f.expect(vic, "PUT", "/api/tenant/stacks/"+stackOne, map[string]any{}, nil, 403, refused)
	f.expect(ann, "DELETE", "/api/tenant/groups/"+f.groupID("IT"), nil, nil, 200, "")
	f.expect(dee, "GET", "/api/tenant/usage", nil, nil, 403, refused)
	f.expect(ann, "DELETE", "/api/tenant/roles/"+closed, nil, nil, 200, "")

	// A role that vanished anyway gives nothing at all.
	if _, err := db.Exec(f.ctx, `DELETE FROM tenant_roles`); err != nil {
		t.Fatal(err)
	}
	f.expect(dee, "GET", "/api/tenant", nil, nil, 403, refused)
}

func (f tenancyFixture) groupID(name string) string {
	f.t.Helper()
	var id string
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id::text FROM tenant_groups WHERE name=$1`, name).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// tenantRoles keeps two tenants' roles and groups apart
// (TestTenancyOpenModules).
func (f tenancyFixture) tenantRoles(cover func(...string), clean func(string, string, []byte), ann, vera, ben *http.Client) {
	cover("GET /api/tenant/roles", "POST /api/tenant/roles", "PUT /api/tenant/roles/{role}", "DELETE /api/tenant/roles/{role}",
		"GET /api/tenant/groups", "POST /api/tenant/groups", "PUT /api/tenant/groups/{group}", "DELETE /api/tenant/groups/{group}")
	var roles tenancy.TenantRoles
	f.decode(f.expect(ben, "POST", "/api/tenant/roles", tenancy.RoleInput{Name: "bravo-secret role", Base: "viewer", Areas: map[string]string{"servers": "see"}}, nil, 200, ""), &roles)
	var groups []tenancy.TenantGroup
	f.decode(f.expect(ben, "POST", "/api/tenant/groups", tenancy.GroupInput{Name: "bravo-secret crew", Role: roles.Roles[0].ID, Members: []string{}}, nil, 200, ""), &groups)
	for _, path := range []string{"/api/tenant/roles", "/api/tenant/groups"} {
		clean("alpha", "GET "+path, f.expect(ann, "GET", path, nil, nil, 200, ""))
		f.expect(vera, "GET", path, nil, nil, 403, "")
	}
	f.expect(ann, "PUT", "/api/tenant/roles/"+roles.Roles[0].ID, tenancy.RoleInput{Name: "x", Base: "viewer", Version: 1}, nil, 409, "")
	f.expect(ann, "DELETE", "/api/tenant/roles/"+roles.Roles[0].ID, nil, nil, 404, "Role not found")
	f.expect(ann, "PUT", "/api/tenant/groups/"+groups[0].ID, tenancy.GroupInput{Name: "x", Role: "viewer", Version: 1}, nil, 409, "")
	f.expect(ann, "DELETE", "/api/tenant/groups/"+groups[0].ID, nil, nil, 404, "Group not found")
	f.expect(ann, "POST", "/api/tenant/groups", tenancy.GroupInput{Name: "x", Role: roles.Roles[0].ID}, nil, 400, "Choose a role of owner, admin, operator, billing or viewer, or one of the tenant's own")
	f.decode(f.expect(ben, "GET", "/api/tenant/groups", nil, nil, 200, ""), &groups)
	if len(groups) != 1 || !strings.HasPrefix(groups[0].Name, "bravo-secret") || groups[0].RoleName != "bravo-secret role" {
		f.t.Fatalf("bravo's groups %+v", groups)
	}
}
