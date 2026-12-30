package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// keyCall calls the API with a key instead of a session.
func (p permFixture) keyCall(t *testing.T, key, method, path string, body any, want int) *httptest.ResponseRecorder {
	t.Helper()
	text := ""
	if body != nil {
		b, _ := json.Marshal(body)
		text = string(b)
	}
	r := httptest.NewRequest(method, path, strings.NewReader(text))
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("X-WMI-Request", "1")
	w := httptest.NewRecorder()
	p.handler.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s with a key: %d, want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w
}

// TestKeysThatManageAccess: only a service account a super administrator
// lets manage access changes groups and roles with its keys, and only
// within what it holds itself.
func TestKeysThatManageAccess(t *testing.T) {
	p := newPermFixture(t)
	olive, _ := p.addUser(t, "olive", "viewer")
	adminTwo, _ := p.addUser(t, "second-admin", "admin")
	account := map[string]any{"name": "terraform", "purpose": "Access as code", "role": "operator", "ownerId": p.id}
	svc := decode[ServiceAccount](t, p.call(t, "POST", "/api/iam/service-accounts", account, p.admin, 200))
	keys := "/api/iam/service-accounts/" + svc.ID + "/keys"
	key := decode[NewServiceKey](t, p.call(t, "POST", keys, map[string]any{"name": "tf", "days": 30}, p.admin, 201)).Key
	low := decode[NewServiceKey](t, p.call(t, "POST", keys, map[string]any{"name": "low", "role": "viewer", "days": 30}, p.admin, 201)).Key

	// Off by default, for reads too.
	p.keyCall(t, key, "GET", "/api/iam/groups", nil, 403)
	p.keyCall(t, key, "POST", "/api/iam/groups", map[string]any{"name": "Web"}, 403)

	// Another administrator, who is not a super administrator, neither
	// turns it on nor makes keys for the account once it is.
	second := findCookie(t, p.login(t, "second-admin", 200), "wmi_session")
	account["manageAccess"] = true
	p.call(t, "PUT", "/api/iam/service-accounts/"+svc.ID, account, second, 403)
	svc = decode[ServiceAccount](t, p.call(t, "PUT", "/api/iam/service-accounts/"+svc.ID, account, p.admin, 200))
	if !svc.ManageAccess {
		t.Fatalf("%+v", svc)
	}
	p.call(t, "POST", keys, map[string]any{"name": "mine", "days": 30}, second, 403)
	p.call(t, "PUT", "/api/iam/service-accounts/"+svc.ID, account, second, 403)

	// The account may give away what it holds: read on one server, and
	// nothing else.
	server := p.servers["prod-1"]
	p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + svc.ID, "kind": "server", "target": server, "level": "read"}, p.admin, 200)

	group := decode[Group](t, p.keyCall(t, key, "POST", "/api/iam/groups", map[string]any{"name": "Web", "role": "operator"}, 200))
	group = decode[Group](t, p.keyCall(t, key, "PUT", "/api/iam/groups/"+group.ID, map[string]any{"name": "Web Team", "role": "operator", "version": group.Version}, 200))
	found := decode[AccessPrincipal](t, p.keyCall(t, key, "GET", "/api/iam/principals?name=OLIVE", nil, 200))
	if found.Principal != "user:"+olive || found.Kind != "person" {
		t.Fatalf("%+v", found)
	}
	p.keyCall(t, key, "GET", "/api/iam/principals?name=nobody", nil, 404)
	if g := decode[AccessPrincipal](t, p.keyCall(t, key, "GET", "/api/iam/principals?kind=group&name=web+team", nil, 200)); g.Principal != "group:"+group.ID {
		t.Fatalf("%+v", g)
	}
	member := "/api/iam/groups/" + group.ID + "/members/"
	p.keyCall(t, key, "PUT", member+olive, nil, 200)
	grant := map[string]any{"principal": "group:" + group.ID, "kind": "server", "target": server, "level": "read"}
	permission := decode[Permission](t, p.keyCall(t, key, "POST", "/api/iam/permissions", grant, 200))
	if permission.CreatedBy != "terraform" {
		t.Fatalf("%+v", permission)
	}
	role := decode[RoleTemplate](t, p.keyCall(t, key, "POST", "/api/iam/roles", map[string]any{"name": "Reader", "permissions": []any{map[string]any{"kind": "server", "target": server, "level": "read"}}}, 200))
	p.keyCall(t, key, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]any{"principal": "user:" + olive}, 200)
	p.keyCall(t, key, "DELETE", "/api/iam/roles/"+role.ID+"/assignments/user:"+olive, nil, 200)

	// More than it holds, itself, and administrators are out of reach.
	grant["level"] = "write"
	p.keyCall(t, key, "POST", "/api/iam/permissions", grant, 403)
	p.keyCall(t, key, "POST", "/api/iam/roles", map[string]any{"name": "Strong", "rights": []string{"infrastructure.admin"}}, 403)
	p.keyCall(t, key, "POST", "/api/iam/groups", map[string]any{"name": "Admins", "role": "admin"}, 403)
	p.keyCall(t, key, "PUT", member+svc.ID, nil, 403)
	p.keyCall(t, key, "PUT", member+adminTwo, nil, 403)
	p.keyCall(t, key, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + svc.ID, "kind": "server", "target": server, "level": "read"}, 403)
	p.keyCall(t, key, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]any{"principal": "user:" + svc.ID}, 403)

	// Nor a group that gives more than it holds, even one it manages.
	strong := decode[Group](t, p.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Writers"}, p.admin, 200))
	p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": "group:" + strong.ID, "kind": "server", "target": "*", "level": "write"}, p.admin, 200)
	p.keyCall(t, key, "PUT", "/api/iam/groups/"+strong.ID+"/members/"+olive, nil, 403)
	p.keyCall(t, key, "PUT", "/api/iam/groups/"+strong.ID, map[string]any{"name": "Writers", "managers": []string{olive}, "version": strong.Version}, 403)
	p.call(t, "PUT", "/api/iam/groups/"+strong.ID, map[string]any{"name": "Writers", "managers": []string{svc.ID}, "version": strong.Version}, p.admin, 200)
	p.keyCall(t, key, "PUT", "/api/iam/groups/"+strong.ID+"/members/"+olive, nil, 403)

	// Everything else about accounts stays closed, whatever its spelling.
	for _, x := range [][2]string{{"GET", "/api/iam/service-accounts"}, {"POST", keys}, {"GET", "/api/iam/settings"}, {"PUT", "/api/iam/settings"},
		{"PUT", "/api/iam/users/" + olive + "/super-admin"}, {"PUT", "/api/iam/users/" + olive + "/devops"}, {"GET", "/api/iam/jwt-issuers"},
		{"GET", "/api/iam/scim"}, {"GET", "/api/users"}, {"POST", "/api/me/api-keys"}} {
		p.keyCall(t, key, x[0], x[1], nil, 403)
	}
	// A key below its account's role does not have it, nor a person's key.
	p.keyCall(t, low, "GET", "/api/iam/groups", nil, 403)
	mine := decode[struct{ Key string }](t, p.call(t, "POST", "/api/me/api-keys", map[string]any{"name": "mine", "role": "admin", "days": 1}, p.admin, http.StatusCreated)).Key
	p.keyCall(t, mine, "GET", "/api/iam/groups", nil, 403)

	// It takes back what it gave, and stops when the switch goes off.
	p.keyCall(t, key, "DELETE", member+olive, nil, 200)
	p.keyCall(t, key, "DELETE", "/api/iam/permissions/"+permission.ID, nil, 200)
	p.keyCall(t, key, "DELETE", "/api/iam/roles/"+role.ID, nil, 200)
	p.keyCall(t, key, "DELETE", "/api/iam/groups/"+group.ID, nil, 200)
	account["manageAccess"] = false
	p.call(t, "PUT", "/api/iam/service-accounts/"+svc.ID, account, p.admin, 200)
	p.keyCall(t, key, "GET", "/api/iam/groups", nil, 403)
}

// TestDelegatesRaiseNoGroupAboveThemselves: identity administration gives a
// group no role above its holder's, and names nobody who could add people
// to a group that gives more than its holder has.
func TestDelegatesRaiseNoGroupAboveThemselves(t *testing.T) {
	p := newPermFixture(t)
	ops := p.m.Operations
	p.m.Operations = func() []Operation {
		return append(ops(), Operation{"POST", "/api/iam/groups", "Add a group", "session-admin"}, Operation{"PUT", "/api/iam/groups/{id}", "Change a group", "session-admin"})
	}
	idaID, _ := p.addUser(t, "ida", "viewer")
	olive, _ := p.addUser(t, "olive", "viewer")
	for _, r := range decode[[]RoleTemplate](t, p.call(t, "GET", "/api/iam/roles", nil, p.admin, 200)) {
		if r.Name == "Identity administrator" {
			p.call(t, "POST", "/api/iam/roles/"+r.ID+"/assignments", map[string]string{"principal": "user:" + idaID}, p.admin, 200)
		}
	}
	strong := decode[Group](t, p.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Writers"}, p.admin, 200))
	p.call(t, "POST", "/api/iam/permissions", map[string]any{"principal": "group:" + strong.ID, "kind": "server", "target": "*", "level": "write"}, p.admin, 200)
	ida := findCookie(t, p.login(t, "ida", 200), "wmi_session")
	p.call(t, "PUT", "/api/iam/groups/"+strong.ID, map[string]any{"name": "Writers", "managers": []string{olive}, "version": strong.Version}, ida, 403)
	p.call(t, "PUT", "/api/iam/groups/"+strong.ID, map[string]any{"name": "Writers", "description": "Write everywhere", "version": strong.Version}, ida, 200)
	p.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Operators", "role": "operator"}, ida, 403)
	p.call(t, "POST", "/api/iam/groups", map[string]any{"name": "Readers", "role": "viewer"}, ida, 200)
}
