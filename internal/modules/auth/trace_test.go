package auth

import (
	"net/url"
	"strings"
	"testing"
)

// ask traces one operation and checks the answer against the real request.
func (p permFixture) ask(t *testing.T, id, method, path, server string) AccessTrace {
	t.Helper()
	q := url.Values{"method": {method}, "path": {path}}
	if server != "" {
		q.Set("server", server)
	}
	return decode[AccessTrace](t, p.call(t, "GET", "/api/iam/users/"+id+"/trace?"+q.Encode(), nil, p.admin, 200))
}

func TestAccessTraceNamesTheRule(t *testing.T) {
	p := newPermFixture(t)
	id, viewer := p.addUser(t, "vera", "viewer")
	stack, other := p.stacks["app-prod-1"], p.stacks["app-dev-1"]
	prod, dev := p.servers["prod-1"], p.servers["dev-1"]
	deploy := "/api/stacks/" + stack + "/deploy"

	// Denied: no rule, and what would allow it.
	got := p.ask(t, id, "POST", deploy, "")
	if got.Allowed || got.Rule != "none" || got.Needs != "admin" || got.Role != "viewer" || !strings.Contains(strings.Join(got.Ways, "|"), "A permission: execute") {
		t.Fatalf("%+v", got)
	}
	p.call(t, "POST", deploy, nil, viewer, 403)

	// The role is enough.
	if got = p.ask(t, id, "GET", "/api/environments/"+prod+"/health", ""); !got.Allowed || got.Rule != "role" || len(got.Sources) != 1 {
		t.Fatalf("%+v", got)
	}
	if got = p.ask(t, p.id, "POST", deploy, ""); !got.Allowed || got.Rule != "role" || got.Role != "admin" {
		t.Fatalf("%+v", got)
	}

	// A permission on one stack, named with where it comes from.
	p.grant(t, "user:"+id, "stack", stack, "execute")
	got = p.ask(t, id, "POST", deploy, "")
	if !got.Allowed || got.Rule != "permission" || !strings.Contains(got.Reason, "execute access to app-prod-1") || len(got.Sources) == 0 {
		t.Fatalf("%+v", got)
	}
	p.call(t, "POST", deploy, nil, viewer, 200)
	if got = p.ask(t, id, "POST", "/api/stacks/"+other+"/deploy", ""); got.Allowed {
		t.Fatalf("%+v", got)
	}
	// The list opens, filtered.
	if got = p.ask(t, id, "GET", "/api/stacks", ""); !got.Allowed || got.Rule != "list" {
		t.Fatalf("%+v", got)
	}
	// Creating depends on the Server.
	if got = p.ask(t, id, "POST", "/api/stacks", ""); got.Allowed || len(got.Notes) == 0 {
		t.Fatalf("%+v", got)
	}
	p.grant(t, "user:"+id, "server", prod, "write")
	if got = p.ask(t, id, "POST", "/api/stacks", prod); !got.Allowed || got.Rule != "permission" {
		t.Fatalf("%+v", got)
	}
	if got = p.ask(t, id, "POST", "/api/stacks", dev); got.Allowed {
		t.Fatalf("%+v", got)
	}

	// Resource mode refuses what the role alone allowed before.
	p.settings(t, func(s *AccessSettings) { s.Mode = "resources" })
	if got = p.ask(t, id, "GET", "/api/environments/"+dev+"/health", ""); got.Allowed || got.Rule != "resource-mode" || got.Reason == "" {
		t.Fatalf("%+v", got)
	}
	p.call(t, "GET", "/api/environments/"+dev+"/health", nil, viewer, 403)
	p.settings(t, func(s *AccessSettings) { s.Mode = "roles" })

	// A suspended account may do nothing.
	p.call(t, "PUT", "/api/authentication/users/"+id, map[string]string{"status": "suspended", "reason": "test"}, p.admin, 200)
	if got = p.ask(t, id, "POST", deploy, ""); got.Allowed || got.Rule != "status" {
		t.Fatalf("%+v", got)
	}
}

func TestAccessTraceRefusesBadQuestions(t *testing.T) {
	p := newPermFixture(t)
	id, viewer := p.addUser(t, "vera", "viewer")
	base := "/api/iam/users/" + id + "/trace?method=GET&path="
	p.call(t, "GET", base+url.QueryEscape("/api/stacks"), nil, viewer, 403)
	p.call(t, "GET", base+url.QueryEscape("/api/stacks/{id}"), nil, p.admin, 400)
	p.call(t, "GET", base+"stacks", nil, p.admin, 400)
	p.call(t, "GET", base+url.QueryEscape("/api/nothing"), nil, p.admin, 404)
	p.call(t, "GET", "/api/iam/users/nobody/trace?method=GET&path="+url.QueryEscape("/api/stacks"), nil, p.admin, 404)
}
