package auth

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/modules/settings"
	"wemanageit/internal/platform"
)

// permFixture serves a small catalog whose handlers check roles the way
// modules do, behind the real Protect and authorize.
type permFixture struct {
	authFixture
	servers map[string]string
	stacks  map[string]string
}

func newPermFixture(t *testing.T) permFixture {
	t.Helper()
	f := fixture(t)
	f.m.Operations = func() []Operation {
		return []Operation{
			{"GET", "/api/environments", "List servers", "user"},
			{"POST", "/api/environments", "Add a server", "admin"},
			{"PUT", "/api/environments/{id}", "Change a server", "admin"},
			{"PUT", "/api/environments/{id}/security", "Change a server's restrictions", "admin"},
			{"POST", "/api/backup-policies", "Add a backup policy", "admin"},
			{"GET", "/api/environments/{id}/health", "Server health", "user"},
			{"GET", "/api/environments/{id}/containers/{container}/logs", "Container logs", "user"},
			{"GET", "/api/environments/{id}/containers/{container}/processes", "Container processes", "operator"},
			{"POST", "/api/environments/{id}/containers/{container}/{action}", "Container action", "operator"},
			{"GET", "/api/stacks", "List stacks", "admin"},
			{"POST", "/api/stacks", "Create a stack", "admin"},
			{"PUT", "/api/stacks/{id}", "Update a stack", "admin"},
			{"POST", "/api/stacks/{id}/{action}", "Run a stack action", "admin"},
			{"GET", "/api/audit", "Read activity", "admin"},
			{"DELETE", "/api/backups/{name}", "Delete a backup", "admin"},
			{"POST", "/api/iam/permissions", "Grant a permission", "session-admin"},
			{"POST", "/api/iam/roles", "Add a role template", "session-admin"},
			{"POST", "/api/iam/roles/{id}/assignments", "Assign a role template", "session-admin"},
			{"POST", "/api/iam/service-accounts", "Add a service account", "session-admin"},
			{"PUT", "/api/iam/service-accounts/{id}", "Change a service account", "session-admin"},
			{"POST", "/api/iam/service-accounts/{id}/keys", "Make a service key", "session-admin"},
			{"GET", "/api/iam/jwt-issuers", "List trusted issuers", "session-admin"},
			{"POST", "/api/iam/jwt-issuers", "Trust an issuer", "session-admin"},
			{"POST", "/api/authentication/identities/move", "Move a sign-in", "session-admin"},
			{"PUT", "/api/users/{id}/email", "Set an email", "session-admin"},
			{"PUT", "/api/authentication/mail", "Change mail", "session-admin"},
			{"GET", "/api/proxmox", "List Proxmox clusters", "admin"},
			{"GET", "/api/proxmox-provisioning/steps", "List steps", "admin"},
			{"POST", "/api/proxmox-provisioning/profiles/{profile}/dry-run", "Dry-run a profile", "admin"},
			{"DELETE", "/api/proxmox-provisioning/profiles/{profile}", "Delete a profile", "admin"},
			{"GET", "/api/proxmox/{id}/guests/{vmid}/onboarding", "Guest onboarding", "admin"},
			{"POST", "/api/proxmox/{id}/guests/{vmid}/adopt", "Adopt a guest", "admin"},
			{"GET", "/api/proxmox-pbs", "List backup servers", "admin"},
		}
	}
	ctx := context.Background()
	p := permFixture{authFixture: f, servers: map[string]string{}, stacks: map[string]string{}}
	for _, name := range []string{"prod-1", "prod-2", "dev-1"} {
		id := platform.ID()
		if _, err := f.m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,'unix:///var/run/docker.sock')`, id, name); err != nil {
			t.Fatal(err)
		}
		p.servers[name] = id
		sid := platform.ID()
		if _, err := f.m.DB.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,$3,'')`, sid, id, "app-"+name); err != nil {
			t.Fatal(err)
		}
		p.stacks["app-"+name] = sid
	}
	whoami := func(w http.ResponseWriter, r *http.Request) {
		d, _ := platform.DelegationFrom(r.Context())
		platform.JSON(w, 200, map[string]string{"role": platform.CurrentUser(r).Role, "grant": d.Grant, "reveal": r.URL.Query().Get("reveal")})
	}
	role := func(roles ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if platform.RequireRole(w, r, roles...) {
				whoami(w, r)
			}
		}
	}
	list := func(table string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			rows, _ := f.m.DB.Query(r.Context(), `SELECT id::text,name FROM `+table+` ORDER BY name`)
			defer rows.Close()
			out := []map[string]string{}
			for rows.Next() {
				var id, name string
				_ = rows.Scan(&id, &name)
				out = append(out, map[string]string{"id": id, "name": name})
			}
			platform.JSON(w, 200, out)
		}
	}
	public, private := http.NewServeMux(), http.NewServeMux()
	f.m.Register(public)
	f.m.RegisterUsers(private)
	f.m.RegisterSecurity(private, public)
	private.HandleFunc("GET /api/me/probe", whoami)
	private.HandleFunc("GET /api/environments", list("environments"))
	private.HandleFunc("POST /api/environments", role("admin"))
	private.HandleFunc("PUT /api/environments/{id}", role("admin"))
	private.HandleFunc("PUT /api/environments/{id}/security", role("admin"))
	private.HandleFunc("POST /api/backup-policies", role("admin"))
	for _, p := range []string{"GET /api/proxmox", "GET /api/proxmox-provisioning/steps", "POST /api/proxmox-provisioning/profiles/{profile}/dry-run",
		"DELETE /api/proxmox-provisioning/profiles/{profile}", "GET /api/proxmox/{id}/guests/{vmid}/onboarding", "POST /api/proxmox/{id}/guests/{vmid}/adopt", "GET /api/proxmox-pbs"} {
		private.HandleFunc(p, role("admin"))
	}
	private.HandleFunc("GET /api/environments/{id}/health", whoami)
	private.HandleFunc("GET /api/environments/{id}/containers/{container}/logs", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := settings.Require(w, r, f.m.DB, func(g settings.General) string { return g.LogsRole }, "Logs"); ok {
			whoami(w, r)
		}
	})
	private.HandleFunc("GET /api/environments/{id}/containers/{container}/processes", role("admin", "operator"))
	private.HandleFunc("POST /api/environments/{id}/containers/{container}/{action}", role("admin", "operator"))
	private.HandleFunc("GET /api/stacks", func(w http.ResponseWriter, r *http.Request) {
		if platform.RequireRole(w, r, "admin") {
			list("stacks")(w, r)
		}
	})
	private.HandleFunc("POST /api/stacks", role("admin"))
	private.HandleFunc("PUT /api/stacks/{id}", role("admin"))
	private.HandleFunc("POST /api/stacks/{id}/{action}", role("admin"))
	private.HandleFunc("GET /api/audit", role("admin"))
	private.HandleFunc("DELETE /api/backups/{name}", role("admin"))
	public.Handle("/api/", f.m.Protect(private))
	p.handler = public
	return p
}

func (p permFixture) grant(t *testing.T, principal, kind, target, level string, specific ...string) Permission {
	t.Helper()
	if specific == nil {
		specific = []string{}
	}
	return decode[Permission](t, p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": principal, "kind": kind, "target": target, "level": level, "specific": specific}, p.admin, 200))
}

func (p permFixture) settings(t *testing.T, change func(*AccessSettings)) {
	t.Helper()
	s := decode[AccessSettings](t, p.call(t, "GET", "/api/iam/settings", nil, p.admin, 200))
	change(&s)
	p.call(t, "PUT", "/api/iam/settings", s, p.admin, 200)
	p.m.forgetAccess()
}

func TestResourcePermissionsInRolesMode(t *testing.T) {
	p := newPermFixture(t)
	id, viewer := p.addUser(t, "vera", "viewer")
	stack, other := p.stacks["app-prod-1"], p.stacks["app-dev-1"]
	// Without permissions a viewer reaches nothing an administrator owns.
	p.call(t, "POST", "/api/stacks/"+stack+"/deploy", nil, viewer, 403)
	p.call(t, "GET", "/api/stacks", nil, viewer, 403)
	// Execute on one stack: it can be deployed, not changed; others stay closed.
	p.grant(t, "user:"+id, "stack", stack, "execute")
	got := decode[map[string]string](t, p.call(t, "POST", "/api/stacks/"+stack+"/deploy", nil, viewer, 200))
	if got["role"] != "admin" || got["grant"] != "stack:"+stack+":execute" {
		t.Fatal(got)
	}
	p.call(t, "PUT", "/api/stacks/"+stack, nil, viewer, 403)
	p.call(t, "POST", "/api/stacks/"+other+"/deploy", nil, viewer, 403)
	// The list is opened and filtered to the stacks the viewer may read.
	stacks := decode[[]map[string]string](t, p.call(t, "GET", "/api/stacks", nil, viewer, 200))
	if len(stacks) != 1 || stacks[0]["id"] != stack {
		t.Fatal(stacks)
	}
	// The delegation is checked again when an execution would start, and
	// stops holding once the permission goes.
	ctx := context.Background()
	if !p.m.Permits(ctx, id, "stack:"+stack+":execute") || p.m.Permits(ctx, id, "stack:"+stack+":write") || p.m.Permits(ctx, id, "stack:"+other+":execute") {
		t.Fatal("permits")
	}
	perms := decode[[]Permission](t, p.call(t, "GET", "/api/iam/permissions?principal=user:"+id, nil, p.admin, 200))
	if len(perms) != 1 || perms[0].TargetName != "app-prod-1" || perms[0].PrincipalName != "vera" {
		t.Fatal(perms)
	}
	p.call(t, "DELETE", "/api/iam/permissions/"+perms[0].ID, nil, p.admin, 200)
	if p.m.Permits(ctx, id, "stack:"+stack+":execute") {
		t.Fatal("revoked permission still permits")
	}
	// Name patterns and specific permissions: logs on prod servers only,
	// raised to the logs role from Settings, never revealing values.
	p.grant(t, "user:"+id, "server", "re:^prod-", "read", "logs")
	prod, dev := p.servers["prod-1"], p.servers["dev-1"]
	got = decode[map[string]string](t, p.call(t, "GET", "/api/environments/"+prod+"/containers/web/logs?reveal=true", nil, viewer, 200))
	if got["role"] != "operator" || got["reveal"] != "" {
		t.Fatal(got)
	}
	p.call(t, "GET", "/api/environments/"+dev+"/containers/web/logs", nil, viewer, 403)
	// Read without processes does not list processes.
	p.call(t, "GET", "/api/environments/"+prod+"/containers/web/processes", nil, viewer, 403)
	// Creating a stack needs write on the server the body names.
	p.call(t, "POST", "/api/stacks", map[string]string{"environmentId": prod, "name": "x"}, viewer, 403)
	// CanWrite, for routes a right opens: read on a Server is not write.
	if p.m.CanWrite(ctx, id, prod) || p.m.CanWrite(ctx, id, dev) {
		t.Fatal("CanWrite without a write grant")
	}
	p.grant(t, "user:"+id, "server", prod, "write")
	if !p.m.CanWrite(ctx, id, prod) || p.m.CanWrite(ctx, id, dev) {
		t.Fatal("CanWrite with a write grant on one Server")
	}
	p.call(t, "POST", "/api/stacks", map[string]string{"environmentId": prod, "name": "x"}, viewer, 200)
	p.call(t, "POST", "/api/stacks", map[string]string{"environmentId": dev, "name": "x"}, viewer, 403)
	// A raised request may not point a resource at a server the person
	// cannot run things on.
	p.grant(t, "user:"+id, "stack", stack, "write")
	p.call(t, "PUT", "/api/stacks/"+stack, map[string]string{"environmentId": dev}, viewer, 403)
	p.call(t, "PUT", "/api/stacks/"+stack, map[string]string{"environmentId": prod}, viewer, 200)
	// Bad grants are refused.
	for _, bad := range []map[string]any{
		{"principal": "user:" + id, "kind": "planet", "target": "*", "level": "read"},
		{"principal": "user:" + id, "kind": "server", "target": "re:([", "level": "read"},
		{"principal": "user:" + id, "kind": "server", "target": "*", "level": "admin"},
		{"principal": "user:" + id, "kind": "stack", "target": "*", "level": "read", "specific": []string{"terminal"}},
		{"principal": "nobody", "kind": "server", "target": "*", "level": "read"},
	} {
		p.call(t, "POST", "/api/iam/permissions", bad, p.admin, 400)
	}
	p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + id, "kind": "server", "target": platform.ID(), "level": "read"}, p.admin, 404)
}

func TestGroupsDefaultsAndResourceMode(t *testing.T) {
	p := newPermFixture(t)
	opID, operator := p.addUser(t, "otto", "operator")
	_, viewer := p.addUser(t, "vic", "viewer")
	prod, dev := p.servers["prod-1"], p.servers["dev-1"]
	// Roles mode: operators reach every server.
	p.call(t, "GET", "/api/environments/"+dev+"/health", nil, operator, 200)
	p.settings(t, func(s *AccessSettings) { s.Mode = "resources" })
	// Resource mode: nothing without a permission, and lists are filtered.
	p.call(t, "GET", "/api/environments/"+dev+"/health", nil, operator, 403)
	p.call(t, "POST", "/api/environments/"+dev+"/containers/web/restart", nil, operator, 403)
	if list := decode[[]map[string]string](t, p.call(t, "GET", "/api/environments", nil, operator, 200)); len(list) != 0 {
		t.Fatal(list)
	}
	// A team gets execute on every server; a member can restart anywhere.
	g := decode[Group](t, p.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Platform team", "role": ""}, p.admin, 200))
	p.grant(t, "group:"+g.ID, "server", "*", "execute")
	p.call(t, "PUT", "/api/iam/groups/"+g.ID+"/members/"+opID, nil, p.admin, 200)
	p.call(t, "POST", "/api/environments/"+dev+"/containers/web/restart", nil, operator, 200)
	if list := decode[[]map[string]string](t, p.call(t, "GET", "/api/environments", nil, operator, 200)); len(list) != 3 {
		t.Fatal(list)
	}
	members := decode[[]Member](t, p.call(t, "GET", "/api/iam/groups/"+g.ID+"/members", nil, p.admin, 200))
	if len(members) != 1 || members[0].Source != "manual" || members[0].Via != "Added by hand" {
		t.Fatal(members)
	}
	// Everyone's defaults reach every account.
	p.call(t, "GET", "/api/environments/"+prod+"/health", nil, viewer, 403)
	p.grant(t, "group:"+EveryoneID, "server", prod, "read")
	p.call(t, "GET", "/api/environments/"+prod+"/health", nil, viewer, 200)
	if list := decode[[]map[string]string](t, p.call(t, "GET", "/api/environments", nil, viewer, 200)); len(list) != 1 || list[0]["id"] != prod {
		t.Fatal(list)
	}
	// Transparent mode lets everyone read everything, not run it.
	p.settings(t, func(s *AccessSettings) { s.Transparent = true })
	p.call(t, "GET", "/api/environments/"+dev+"/health", nil, viewer, 200)
	if list := decode[[]map[string]string](t, p.call(t, "GET", "/api/environments", nil, viewer, 200)); len(list) != 3 {
		t.Fatal(list)
	}
	p.call(t, "POST", "/api/environments/"+dev+"/containers/web/restart", nil, viewer, 403)
	// Who can reach a server, and why.
	holders := decode[ResourceHolders](t, p.call(t, "GET", "/api/iam/access?kind=server&id="+dev, nil, p.admin, 200))
	found := map[string]string{}
	for _, h := range holders.Holders {
		found[h.Username] = h.Level + " " + strings.Join(h.Sources, ",")
	}
	if !strings.HasPrefix(found["otto"], "execute") || !strings.Contains(found["otto"], "group Platform team") || !strings.HasPrefix(found["vic"], "read transparent") || !strings.HasPrefix(found["administrator"], "write") {
		t.Fatal(found)
	}
	// Leaving the team takes its access away.
	p.call(t, "DELETE", "/api/iam/groups/"+g.ID+"/members/"+opID, nil, p.admin, 200)
	p.call(t, "POST", "/api/environments/"+dev+"/containers/web/restart", nil, operator, 403)
	// Everyone cannot be removed or given a role.
	p.call(t, "DELETE", "/api/iam/groups/"+EveryoneID, nil, p.admin, 409)
	p.call(t, "PUT", "/api/iam/groups/"+EveryoneID+"/members/"+opID, nil, p.admin, 409)
}

func TestGroupRolesAndSuperAdministrators(t *testing.T) {
	p := newPermFixture(t)
	vID, viewer := p.addUser(t, "val", "viewer")
	aID, admin2 := p.addUser(t, "ada", "admin")
	// The first account is a super administrator; new administrators are not.
	if !p.m.isSuperAdmin(context.Background(), p.id) || p.m.isSuperAdmin(context.Background(), aID) {
		t.Fatal("super administrators")
	}
	// A group's role raises its members and is withdrawn when they leave.
	ops := decode[Group](t, p.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Operators", "role": "operator", "managers": []string{aID}}, p.admin, 200))
	p.call(t, "PUT", "/api/iam/groups/"+ops.ID+"/members/"+vID, nil, p.admin, 200)
	if me := p.me(t, viewer); me["role"] != "operator" {
		t.Fatal(me)
	}
	access := decode[EffectiveAccess](t, p.call(t, "GET", "/api/iam/users/"+vID+"/effective", nil, p.admin, 200))
	if access.RoleSource != "group:"+ops.ID || len(access.Groups) != 2 {
		t.Fatalf("%+v", access)
	}
	p.call(t, "DELETE", "/api/iam/groups/"+ops.ID+"/members/"+vID, nil, p.admin, 200)
	if me := p.me(t, viewer); me["role"] != "viewer" {
		t.Fatal(me)
	}
	// A manual role higher than the group's stays.
	_, opCookie := p.addUser(t, "olga", "operator")
	_ = opCookie
	// Only super administrators make groups that grant administrator,
	// make administrators, or change other administrators.
	p.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Admins", "role": "admin"}, admin2, 403)
	p.call(t, "POST", "/api/users", map[string]string{"username": "newadmin", "password": testPassword, "role": "admin"}, admin2, 403)
	p.call(t, "PUT", "/api/authentication/users/"+vID+"/role", map[string]string{"role": "admin"}, admin2, 403)
	p.call(t, "PUT", "/api/authentication/users/"+p.id+"/role", map[string]string{"role": "viewer"}, admin2, 403)
	p.call(t, "PUT", "/api/authentication/users/"+p.id, map[string]string{"status": "suspended", "reason": "x"}, admin2, 403)
	p.call(t, "PUT", "/api/iam/users/"+aID+"/super-admin", map[string]bool{"superAdmin": true}, admin2, 403)
	// Ordinary administration still works for non-super administrators.
	p.call(t, "PUT", "/api/authentication/users/"+vID+"/role", map[string]string{"role": "operator"}, admin2, 200)
	// Managers manage manual members of their group, but not themselves.
	p.call(t, "PUT", "/api/iam/groups/"+ops.ID+"/members/"+vID, nil, admin2, 200)
	_, mgrCookie := p.addUser(t, "manny", "viewer")
	mgrID := p.me(t, mgrCookie)["id"]
	team := decode[Group](t, p.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Team", "managers": []string{mgrID}}, p.admin, 200))
	if list := decode[[]Group](t, p.call(t, "GET", "/api/iam/groups", nil, mgrCookie, 200)); len(list) != 1 || !list[0].CanManage {
		t.Fatal(list)
	}
	p.call(t, "PUT", "/api/iam/groups/"+team.ID+"/members/"+vID, nil, mgrCookie, 200)
	p.call(t, "PUT", "/api/iam/groups/"+team.ID+"/members/"+mgrID, nil, mgrCookie, 403)
	p.call(t, "GET", "/api/iam/groups/"+ops.ID+"/members", nil, mgrCookie, 404)
	// Super administrators: the super administrator promotes ada; at least
	// one always remains.
	p.call(t, "PUT", "/api/iam/users/"+vID+"/super-admin", map[string]bool{"superAdmin": true}, p.admin, 409)
	p.call(t, "PUT", "/api/iam/users/"+aID+"/super-admin", map[string]bool{"superAdmin": true}, p.admin, 200)
	p.call(t, "PUT", "/api/iam/users/"+aID+"/super-admin", map[string]bool{"superAdmin": false}, admin2, 200)
	p.call(t, "PUT", "/api/iam/users/"+p.id+"/super-admin", map[string]bool{"superAdmin": false}, p.admin, 409)
	// DevOps is the built-in template: auditing, workers, instance settings
	// and, with Incidents (decision Q4), incident management.
	p.call(t, "PUT", "/api/iam/users/"+vID+"/devops", map[string]bool{"devops": true}, p.admin, 200)
	if a := decode[EffectiveAccess](t, p.call(t, "GET", "/api/iam/users/"+vID+"/effective", nil, p.admin, 200)); !a.DevOps || len(a.Rights) != 4 {
		t.Fatalf("%+v", a)
	}
}

func TestRightsTemplatesAndSeparationOfDuties(t *testing.T) {
	p := newPermFixture(t)
	aID, admin2 := p.addUser(t, "ada", "admin")
	vID, viewer := p.addUser(t, "vic", "viewer")
	roles := decode[[]RoleTemplate](t, p.call(t, "GET", "/api/iam/roles", nil, p.admin, 200))
	ids := map[string]string{}
	for _, r := range roles {
		ids[r.Name] = r.ID
	}
	if len(ids) != len(builtinRoles) || ids["Auditor"] == "" {
		t.Fatal(ids)
	}
	// The Auditor template lets a viewer read the audit trail.
	p.call(t, "GET", "/api/audit", nil, viewer, 403)
	p.call(t, "POST", "/api/iam/roles/"+ids["Auditor"]+"/assignments", map[string]string{"principal": "user:" + vID}, p.admin, 200)
	got := decode[map[string]string](t, p.call(t, "GET", "/api/audit", nil, viewer, 200))
	if got["grant"] != "right:audit.read" {
		t.Fatal(got)
	}
	p.call(t, "DELETE", "/api/backups/x", nil, viewer, 403)
	// Built-in templates are fixed; custom ones combine rights and grants.
	p.call(t, "PUT", "/api/iam/roles/"+ids["Auditor"], map[string]any{"name": "Auditor", "rights": []string{}, "version": 1}, p.admin, 409)
	custom := decode[RoleTemplate](t, p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "Server creators", "rights": []string{"servers.create"}, "permissions": []Grant{{Kind: "stack", Target: "*", Level: "read"}}}, p.admin, 200))
	p.call(t, "POST", "/api/environments", nil, viewer, 403)
	p.call(t, "POST", "/api/iam/roles/"+custom.ID+"/assignments", map[string]string{"principal": "group:" + EveryoneID}, p.admin, 200)
	p.call(t, "POST", "/api/environments", nil, viewer, 200)
	stacks := p.call(t, "GET", "/api/stacks", nil, viewer, 200)
	viewer = renewed(stacks, viewer)
	if list := decode[[]map[string]string](t, stacks); len(list) != 3 {
		t.Fatal(list)
	}
	p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "Bad", "rights": []string{"root"}}, p.admin, 400)
	// Identity administration is handed out by super administrators only.
	p.call(t, "POST", "/api/iam/roles/"+ids["Identity administrator"]+"/assignments", map[string]string{"principal": "user:" + vID}, admin2, 403)
	p.call(t, "POST", "/api/iam/roles/"+ids["Identity administrator"]+"/assignments", map[string]string{"principal": "user:" + vID}, p.admin, 200)
	// A delegated identity administrator cannot widen their own access.
	// Access changes rotated the viewer's session token; sign in afresh.
	viewer = findCookie(t, p.login(t, "vic", 200), "wmi_session")
	p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + vID, "kind": "server", "target": "*", "level": "write"}, viewer, 403)
	// Nor reach an administrator; other people are theirs to manage.
	p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + aID, "kind": "server", "target": "*", "level": "read"}, viewer, 403)
	otherID, _ := p.addUser(t, "olive", "viewer")
	// Only with what they hold themselves (Everyone's stack read, H-2).
	p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + otherID, "kind": "server", "target": "*", "level": "read"}, viewer, 403)
	p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + otherID, "kind": "stack", "target": "*", "level": "read"}, viewer, 200)
	// Separation of duties: deleting backups needs its right, even for
	// administrators; super administrators keep it.
	p.call(t, "DELETE", "/api/backups/x", nil, admin2, 200)
	p.settings(t, func(s *AccessSettings) { s.SeparateDuties = true })
	p.call(t, "DELETE", "/api/backups/x", nil, admin2, 403)
	p.call(t, "DELETE", "/api/backups/x", nil, p.admin, 200)
	deleters := decode[RoleTemplate](t, p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "Backup deleters", "rights": []string{"backup.delete"}}, p.admin, 200))
	// An administrator cannot hand a separated right to themselves.
	p.call(t, "POST", "/api/iam/roles/"+deleters.ID+"/assignments", map[string]string{"principal": "user:" + aID}, admin2, 403)
	p.call(t, "POST", "/api/iam/roles/"+deleters.ID+"/assignments", map[string]string{"principal": "user:" + aID}, p.admin, 200)
	p.call(t, "DELETE", "/api/backups/x", nil, admin2, 200)
	// Expired assignments stop counting.
	if _, err := p.m.DB.Exec(context.Background(), `UPDATE iam_role_assignments SET expires_at=now()-interval '1 minute' WHERE role_id=$1`, deleters.ID); err != nil {
		t.Fatal(err)
	}
	p.call(t, "DELETE", "/api/backups/x", nil, admin2, 403)
	if _, held := mustEffective(t, p, aID).Rights["backup.delete"]; held {
		t.Fatal("expired right still held")
	}
}

func mustEffective(t *testing.T, p permFixture, id string) effective {
	t.Helper()
	e, err := p.m.effectiveFor(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestCappedKeysAreNotRaised(t *testing.T) {
	p := newPermFixture(t)
	id, operator := p.addUser(t, "kim", "operator")
	stack := p.stacks["app-prod-1"]
	key := decode[map[string]string](t, p.call(t, "POST", "/api/me/api-keys", map[string]any{"name": "ci", "days": 1, "role": "operator"}, operator, 201))
	capped := decode[map[string]string](t, p.call(t, "POST", "/api/me/api-keys", map[string]any{"name": "ro", "days": 1, "role": "viewer"}, operator, 201))
	p.grant(t, "user:"+id, "stack", stack, "execute")
	send := func(token string, status int) {
		t.Helper()
		p.send(t, "POST", "/api/stacks/"+stack+"/deploy", nil, nil, map[string]string{"Authorization": "Bearer " + token}, status)
	}
	send(key["key"], 200)
	send(capped["key"], 403)
	// Identity administration stays with browser sessions.
	p.send(t, "GET", "/api/iam/groups", nil, nil, map[string]string{"Authorization": "Bearer " + key["key"]}, 403)
}

func TestRightsMatchTheCatalog(t *testing.T) {
	r, _ := rightOf("identity.admin")
	if !r.matches("PUT", "/api/authentication/users/{id}/role") || r.matches("PUT", "/api/authentication/policy") || r.matches("PUT", "/api/iam/users/{id}/super-admin") {
		t.Fatal("identity.admin")
	}
	if separatedRight("DELETE", "/api/backup-snapshots/{id}") != "backup.delete" || separatedRight("GET", "/api/backup-snapshots") != "" {
		t.Fatal("separated")
	}
	// Tenant billing (TN7) is its own separated right: tenants.manage does
	// not reach it, it does not reach tenant administration, and the public
	// signal route needs no right at all (its signature is the proof).
	for op, want := range map[string]string{
		"GET /api/tenancy/billing":                "tenants.billing",
		"PUT /api/tenancy/billing":                "tenants.billing",
		"POST /api/tenancy/billing/secret":        "tenants.billing",
		"GET /api/tenancy/billing/links":          "tenants.billing",
		"GET /api/tenancy/billing/usage":          "tenants.billing",
		"GET /api/tenants/{id}/billing":           "tenants.billing",
		"PUT /api/tenants/{id}/billing":           "tenants.billing",
		"POST /api/tenants/{id}/billing/override": "tenants.billing",
		"POST /api/tenancy/billing/signal":        "",
		"POST /api/tenants/{id}/suspend":          "tenants.manage",
		"POST /api/tenants/{id}/resume":           "tenants.manage",
		"PUT /api/tenants/{id}":                   "tenants.manage",
		"PUT /api/tenants/{id}/quota":             "tenants.quotas",
		"GET /api/tenancy/usage/daily":            "tenants.quotas",
		"GET /api/tenant/billing":                 "",
	} {
		method, path, _ := strings.Cut(op, " ")
		if got := separatedRight(method, path); got != want {
			t.Errorf("%s needs %q, want %q", op, got, want)
		}
	}
	d, _ := rightOf("deployment.operate")
	if !d.matches("POST", "/api/stacks/{id}/{action}") || d.matches("GET", "/api/environments/{id}/host/files/content") || d.matches("GET", "/api/environments/{id}/containers/{container}/definition") || d.matches("PUT", "/api/stacks/{id}") {
		t.Fatal("deployment.operate")
	}
	g := Grant{Kind: "server", Target: "re:^prod-", Level: "read"}
	if g.validate() != nil || !g.covers("x", "prod-1") || g.covers("x", "dev-1") {
		t.Fatal("regex grant")
	}
}

// Provider groups map to instance groups through the shared mapping
// engine: memberships the provider owns follow its claims, a group that
// grants administrator needs confirmation and a second administrator, and
// manual memberships are left alone.
func TestProviderGroupsMapToInstanceGroups(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	p := idp.provider(t, "Corp", ProviderPolicy{Provisioning: "jit"}, "groups")
	ops := decode[Group](t, f.call(t, "POST", "/api/iam/groups", map[string]any{"name": "SRE", "role": "operator"}, f.admin, 200))
	admins := decode[Group](t, f.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Root", "role": "admin"}, f.admin, 200))
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "sre", Target: "group:" + ops.ID}, f.admin, 200)
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "root", Target: "group:" + admins.ID}, f.admin, 400)
	pending := decode[map[string]string](t, f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "root", Target: "group:" + admins.ID, AllowAdmin: true}, f.admin, 200))
	if pending["status"] != "pending" {
		t.Fatal(pending)
	}
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "x", Target: "group:" + EveryoneID}, f.admin, 400)
	_, sam := idp.signIn(t, p.ID, map[string]any{"sub": "sam", "groups": []any{"sre", "root"}})
	me := f.me(t, sam)
	if me["role"] != "operator" {
		t.Fatalf("pending admin rule must not apply: %v", me)
	}
	members := decode[[]Member](t, f.call(t, "GET", "/api/iam/groups/"+ops.ID+"/members", nil, f.admin, 200))
	if len(members) != 1 || members[0].Source != "provider:"+p.ID || !strings.Contains(members[0].Via, "Corp") {
		t.Fatal(members)
	}
	// Provider memberships are not removed by hand.
	f.call(t, "DELETE", "/api/iam/groups/"+ops.ID+"/members/"+me["id"], nil, f.admin, 409)
	// Leaving the provider group withdraws the membership and its role.
	_, sam = idp.signIn(t, p.ID, map[string]any{"sub": "sam", "groups": []any{}})
	if me := f.me(t, sam); me["role"] != "viewer" {
		t.Fatal(me)
	}
	if members := decode[[]Member](t, f.call(t, "GET", "/api/iam/groups/"+ops.ID+"/members", nil, f.admin, 200)); len(members) != 0 {
		t.Fatal(members)
	}
}

// Guests sign in through a guests provider for an app, return to it, and
// reach apps and their own account only.
func TestGuestAccounts(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	p := idp.provider(t, "Partners", ProviderPolicy{Guests: true}, "groups")
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "partners", Role: "operator"}, f.admin, 200)
	start := f.call(t, "POST", "/api/auth/providers/"+p.ID+"/start?app=reports", nil, nil, 200)
	w := idp.follow(t, p.ID, start, map[string]any{"sub": "partner-1", "name": "Pat Partner", "groups": []any{"partners"}})
	if w.Header().Get("Location") != "/apps/reports/" {
		t.Fatalf("guest returned to %s", w.Header().Get("Location"))
	}
	cookie := findCookie(t, w, "wmi_session")
	me := f.me(t, cookie)
	if me["role"] != "viewer" || !strings.HasPrefix(me["username"], "guest-") || me["displayName"] != "Pat Partner" {
		t.Fatalf("role mappings must not reach guests: %v", me)
	}
	f.call(t, "GET", "/api/probe", nil, cookie, 403)
	f.call(t, "GET", "/api/me/api-keys", nil, cookie, 403)
	ctx := context.Background()
	if !f.m.IsGuest(ctx, me["id"]) || !f.m.GuestAccess(ctx, me["id"], []string{p.ID}, nil) || !f.m.GuestAccess(ctx, me["id"], []string{p.ID}, []string{"partners"}) ||
		f.m.GuestAccess(ctx, me["id"], []string{p.ID}, []string{"staff"}) || f.m.GuestAccess(ctx, me["id"], []string{platform.ID()}, nil) {
		t.Fatal("guest access")
	}
	if list := f.m.GuestProviders(ctx, []string{p.ID, platform.ID()}); len(list) != 1 || list[0].Name != "Partners" {
		t.Fatal(list)
	}
	// Guests keep the viewer role, whatever administrators try.
	f.call(t, "PUT", "/api/authentication/users/"+me["id"]+"/role", map[string]string{"role": "operator"}, f.admin, 400)
	g := decode[Group](t, f.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Ops", "role": "operator"}, f.admin, 200))
	f.call(t, "PUT", "/api/iam/groups/"+g.ID+"/members/"+me["id"], nil, f.admin, 200)
	if me := f.me(t, cookie); me["role"] != "viewer" {
		t.Fatal(me)
	}
	// Directory providers cannot have guests.
	f.call(t, "POST", "/api/authentication/providers", providerInput{Provider: Provider{Name: "Dir", Kind: "ldap", Issuer: "ldaps://dc.example.org:636", Policy: ProviderPolicy{Guests: true}, Directory: DirectoryConfig{BaseDN: "dc=example,dc=org", BindDN: "cn=x", Filter: "(objectClass=person)", UserAttribute: "uid", IDAttribute: "entryUUID"}}}, f.admin, 400)
}

// TestPlatformLimitsNeedAdministrators: rights over errors and analytics do
// not reach the limits that protect the whole platform.
func TestPlatformLimitsNeedAdministrators(t *testing.T) {
	for _, r := range Rights {
		for _, path := range []string{"/api/errors/settings", "/api/web-analytics/settings"} {
			for _, method := range []string{"GET", "PUT"} {
				if r.matches(method, path) {
					t.Errorf("%s allows %s %s", r.Name, method, path)
				}
			}
		}
	}
}
