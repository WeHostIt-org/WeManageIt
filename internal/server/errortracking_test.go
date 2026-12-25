package server

import (
	"net/http"
	"strconv"
	"strings"
)

// sendError posts an error the way a client library does: no session, only
// the project's key.
func (f *infraFixture) sendError(number int64, key, message string) int {
	f.t.Helper()
	return f.send("/hooks/errors/api/"+strconv.FormatInt(number, 10)+"/envelope/",
		"{}\n{\"type\":\"event\"}\n{\"message\":\""+message+"\",\"release\":\"1.0\"}\n",
		map[string]string{"X-Sentry-Auth": "Sentry sentry_version=7, sentry_key=" + key, "Content-Type": "application/x-sentry-envelope"})
}

// tenantErrors checks that a tenant's Errors projects are its own.
func (f tenancyFixture) tenantErrors(cover func(...string), clean func(string, string, []byte), bravoID int64, ann, otto, vera, ben *http.Client) {
	f.t.Helper()
	const projects, issues = "/api/errors/projects", "/api/errors/issues"
	cover("GET "+projects, "POST "+projects, "PUT "+projects+"/{id}", "DELETE "+projects+"/{id}",
		"GET "+projects+"/{id}/keys", "POST "+projects+"/{id}/keys", "DELETE "+projects+"/{id}/keys/{key}",
		"GET "+projects+"/{id}/releases", "POST "+projects+"/{id}/releases",
		"GET "+projects+"/{id}/sourcemaps", "POST "+projects+"/{id}/sourcemaps", "DELETE "+projects+"/{id}/sourcemaps/{map}",
		"GET "+issues, "GET "+issues+"/{id}", "PUT "+issues+"/{id}", "DELETE "+issues+"/{id}",
		"GET "+issues+"/{id}/events", "GET "+issues+"/{id}/events/{event}", "POST "+issues+"/{id}/merge", "POST "+issues+"/{id}/split")
	type project struct {
		ID       string
		Number   int64
		Revision int
	}
	type key struct{ ID, Key string }
	type issue struct {
		ID       string
		Revision int
		Status   string
	}
	type page struct{ Items []issue }
	var own, other project
	f.decode(f.expect(ann, "POST", projects, map[string]any{"name": "Shop"}, nil, 201, ""), &own)
	f.decode(f.expect(ben, "POST", projects, map[string]any{"name": "bravo app"}, nil, 201, ""), &other)
	for _, c := range []*http.Client{otto, vera} {
		f.expect(c, "POST", projects, map[string]any{"name": "Mine"}, nil, 403, "")
	}
	mine, theirs := projects+"/"+own.ID, projects+"/"+other.ID
	var ownKeys, otherKeys []key
	f.decode(f.expect(ann, "GET", mine+"/keys", nil, nil, 200, ""), &ownKeys)
	f.decode(f.expect(ben, "GET", theirs+"/keys", nil, nil, 200, ""), &otherKeys)
	f.expect(vera, "GET", mine+"/keys", nil, nil, 403, "")

	// Events are written as the project's tenant, and a key opens only its
	// own project.
	if got := f.sendError(own.Number, ownKeys[0].Key, "alpha failed"); got != 200 {
		f.t.Errorf("an error: %d", got)
	}
	if got := f.sendError(other.Number, otherKeys[0].Key, "bravo failed"); got != 200 {
		f.t.Errorf("an error: %d", got)
	}
	if got := f.sendError(other.Number, ownKeys[0].Key, "alpha failed"); got != 403 {
		f.t.Errorf("another project's key: %d", got)
	}
	var n int
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT count(*) FROM error_events e JOIN error_issues i ON i.id=e.issue_id JOIN error_hours h ON h.issue_id=i.id JOIN error_groups g ON g.issue_id=i.id JOIN error_releases r ON r.project_id=i.project_id WHERE $1=ALL(ARRAY[e.tenant_id,i.tenant_id,h.tenant_id,g.tenant_id,r.tenant_id])`, bravoID).Scan(&n); err != nil || n != 1 {
		f.t.Errorf("bravo's events %d %v", n, err)
	}

	clean("alpha", projects, f.expect(vera, "GET", projects, nil, nil, 200, ""))
	listed := f.expect(vera, "GET", issues, nil, nil, 200, "")
	clean("alpha", issues, listed)
	var a, b page
	f.decode(listed, &a)
	f.decode(f.expect(ben, "GET", issues, nil, nil, 200, ""), &b)
	if len(a.Items) != 1 || len(b.Items) != 1 {
		f.t.Fatalf("issues %+v %+v", a, b)
	}
	one, foreign := issues+"/"+a.Items[0].ID, issues+"/"+b.Items[0].ID
	for _, p := range []string{"", "/events", "/events/latest"} {
		f.expect(vera, "GET", one+p, nil, nil, 200, "")
		clean("alpha", p, f.expect(ann, "GET", foreign+p, nil, nil, 404, ""))
	}
	for _, p := range []string{"/releases", "/sourcemaps"} {
		f.expect(vera, "GET", mine+p, nil, nil, 200, "")
		f.expect(ann, "GET", theirs+p, nil, nil, 404, "")
	}
	resolve := map[string]any{"status": "resolved", "assignee": "", "revision": a.Items[0].Revision}
	hash := map[string]any{"hash": strings.Repeat("0", 64)}
	for _, x := range []struct {
		method, path string
		body         any
	}{
		{"PUT", theirs, map[string]any{"name": "Taken", "revision": other.Revision}}, {"DELETE", theirs, nil},
		{"GET", theirs + "/keys", nil}, {"POST", theirs + "/keys", map[string]any{"name": "x"}}, {"DELETE", theirs + "/keys/" + otherKeys[0].ID, nil},
		{"POST", theirs + "/releases", map[string]any{"version": "2"}}, {"POST", theirs + "/sourcemaps?release=1&file=a.js", nil}, {"DELETE", theirs + "/sourcemaps/" + own.ID, nil},
		{"PUT", foreign, resolve}, {"DELETE", foreign, nil}, {"POST", foreign + "/merge", map[string]any{"issues": []string{a.Items[0].ID}}}, {"POST", foreign + "/split", hash},
		// Another tenant's key and issue, named below one's own.
		{"DELETE", mine + "/keys/" + otherKeys[0].ID, nil}, {"POST", one + "/merge", map[string]any{"issues": []string{b.Items[0].ID}}},
	} {
		clean("alpha", x.method+x.path, f.expect(ann, x.method, x.path, x.body, nil, 404, ""))
	}
	f.expect(vera, "PUT", one, resolve, nil, 403, "")
	// Someone of another tenant cannot be given an issue.
	stranger := map[string]any{"status": "unresolved", "assignee": "ben", "revision": a.Items[0].Revision}
	f.expect(otto, "PUT", one, stranger, nil, 400, "")
	var done issue
	f.decode(f.expect(otto, "PUT", one, resolve, nil, 200, ""), &done)
	if done.Status != "resolved" {
		f.t.Errorf("%+v", done)
	}
	f.expect(otto, "POST", one+"/split", hash, nil, 400, "")
	f.expect(otto, "DELETE", one, nil, nil, 403, "")
	f.expect(ann, "POST", mine+"/releases", map[string]any{"version": "1.1", "deployed": true}, nil, 200, "")
	f.expect(ann, "DELETE", one, nil, nil, 200, "")
	f.expect(ann, "DELETE", mine, nil, nil, 200, "")
	f.expect(ben, "GET", foreign, nil, nil, 200, "")
}
