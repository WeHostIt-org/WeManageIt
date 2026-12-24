package server

import (
	"net/http"
	"strings"
	"testing"
)

// send posts as a machine or a visitor's browser does: no session, and
// only the headers given.
func (f *infraFixture) send(path, body string, header map[string]string) int {
	f.t.Helper()
	r, err := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	for k, v := range header {
		r.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		f.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

const visitorAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"

// What other systems and other sites' pages send reaches its module through
// the whole of Core: the check that keeps other origins from the API must
// not stop it.
func TestOutsideSenders(t *testing.T) {
	f := newInfraFixture(t, "outside", nil)

	var source struct{ ID, Secret, Path string }
	f.decode(f.call(f.admin, "POST", "/api/delivery-metrics/sources", map[string]any{"name": "Pipeline", "kind": "generic", "enabled": true}, 201), &source)
	path := "/hooks/delivery-metrics/" + source.ID
	event := `{"id":"1","service":"shop","environment":"production","state":"succeeded","at":"2026-12-01T10:00:00Z"}`
	if got := f.send(path, event, map[string]string{"Authorization": "Bearer " + source.Secret, "Content-Type": "application/json"}); got != 200 {
		t.Errorf("a pipeline's deployment: %d", got)
	}
	if got := f.send(path, event, map[string]string{"Authorization": "Bearer wrong"}); got != 401 {
		t.Errorf("a wrong secret: %d", got)
	}

	var site struct{ ID, Key, Secret string }
	f.decode(f.call(f.admin, "POST", "/api/web-analytics/sites", map[string]any{"name": "Shop", "domains": []string{"example.com"}, "enabled": true}, 201), &site)
	hit := `{"site":"` + site.Key + `","kind":"view","url":"https://www.example.com/"}`
	browser := map[string]string{"Origin": "https://www.example.com", "User-Agent": visitorAgent, "Content-Type": "text/plain;charset=UTF-8"}
	if got := f.send("/hooks/web-analytics/collect", hit, browser); got != 204 {
		t.Errorf("a visitor's page view: %d", got)
	}
	server := `{"site":"` + site.Key + `","kind":"event","name":"signup","url":"https://www.example.com/","address":"198.51.100.7","userAgent":"` + visitorAgent + `"}`
	if got := f.send("/hooks/web-analytics/events", server, map[string]string{"Authorization": "Bearer " + site.Secret}); got != 204 {
		t.Errorf("a site's server: %d", got)
	}
	if got := f.send("/hooks/web-analytics/events", server, nil); got != 401 {
		t.Errorf("without the secret: %d", got)
	}

	var project struct {
		ID     string
		Number int64
	}
	f.decode(f.call(f.admin, "POST", "/api/errors/projects", map[string]any{"name": "Shop"}, 201), &project)
	var keys []struct{ Key string }
	f.decode(f.call(f.admin, "GET", "/api/errors/projects/"+project.ID+"/keys", nil, 200), &keys)
	if got := f.sendError(project.Number, keys[0].Key, "it failed"); got != 200 {
		t.Errorf("an application's error: %d", got)
	}
	if got := f.sendError(project.Number, strings.Repeat("0", 32), "it failed"); got != 403 {
		t.Errorf("a wrong key: %d", got)
	}

	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "HKS", "name": "Hooks", "template": "software"}, 201)
	var hook struct{ ID, Secret, Endpoint string }
	f.decode(f.call(f.admin, "POST", "/api/work/projects/HKS/hooks", map[string]any{"name": "GitLab", "kind": "gitlab", "enabled": true}, 201), &hook)
	push := `{"object_kind":"push","ref":"refs/heads/main","project":{"web_url":"https://gitlab.example.com/ops/app"},"commits":[]}`
	gitlab := map[string]string{"X-Gitlab-Token": hook.Secret, "X-Gitlab-Event": "Push Hook"}
	if got := f.send(hook.Endpoint, push, gitlab); got != 200 {
		t.Errorf("GitLab's push to a Work project: %d", got)
	}
	if got := f.send(hook.Endpoint, push, map[string]string{"X-Gitlab-Token": "wrong"}); got != 404 {
		t.Errorf("a wrong token: %d", got)
	}
	// The earlier address is below /api, so it needs Core's own header.
	earlier := "/api/work/hooks/" + hook.ID
	if got := f.send(earlier, push, gitlab); got != 403 {
		t.Errorf("the earlier address: %d", got)
	}
	gitlab["X-WMI-Request"] = "1"
	if got := f.send(earlier, push, gitlab); got != 200 {
		t.Errorf("the earlier address with the header: %d", got)
	}

	res, err := http.Get(f.srv.URL + "/hooks/web-analytics/script.js")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") || res.Header.Get("Cross-Origin-Resource-Policy") != "cross-origin" {
		t.Errorf("the script: %d %v", res.StatusCode, res.Header)
	}
	var report struct {
		Totals struct{ Visitors, Views, Events int64 }
	}
	f.decode(f.call(f.admin, "GET", "/api/web-analytics/sites/"+site.ID+"/report?days=7", nil, 200), &report)
	if report.Totals.Views != 1 || report.Totals.Events != 1 {
		t.Errorf("counted %+v", report.Totals)
	}
}

// tenantWebAnalytics checks that a tenant's sites are its own.
func (f tenancyFixture) tenantWebAnalytics(cover func(...string), clean func(string, string, []byte), bravoID int64, ann, otto, vera, ben *http.Client) {
	f.t.Helper()
	const sites = "/api/web-analytics/sites"
	cover("GET "+sites, "POST "+sites, "PUT "+sites+"/{id}", "DELETE "+sites+"/{id}", "POST "+sites+"/{id}/rotate",
		"GET "+sites+"/{id}/report", "GET "+sites+"/{id}/breakdown", "GET "+sites+"/{id}/live", "GET "+sites+"/{id}/export",
		"POST "+sites+"/{id}/import", "GET "+sites+"/{id}/shares", "POST "+sites+"/{id}/shares", "DELETE "+sites+"/{id}/shares/{share}",
		"GET "+sites+"/{id}/views", "POST "+sites+"/{id}/views", "DELETE "+sites+"/{id}/views/{view}")
	type site struct {
		ID, Key  string
		Revision int64
	}
	input := func(name, domain string, revision int64) map[string]any {
		return map[string]any{"name": name, "domains": []string{domain}, "enabled": true, "revision": revision}
	}
	var own, other site
	f.decode(f.expect(ann, "POST", sites, input("Shop", "example.com", 0), nil, 201, ""), &own)
	f.decode(f.expect(ben, "POST", sites, input("bravo site", "example.org", 0), nil, 201, ""), &other)
	for _, c := range []*http.Client{otto, vera} {
		f.expect(c, "POST", sites, input("Mine", "example.com", 0), nil, 403, "")
	}
	// A tenant never reads a server's access log.
	logged := input("Logs", "example.com", 0)
	logged["logServer"] = "00000000-0000-0000-0000-0000000000a1"
	if code, _ := f.do(ann, "POST", sites, logged, nil); code != 400 && code != 403 {
		f.t.Errorf("a tenant chose an access log: %d", code)
	}

	// Visits are written as the site's tenant.
	for _, v := range []struct{ key, origin string }{{own.Key, "https://example.com"}, {other.Key, "https://example.org"}} {
		if got := f.send("/hooks/web-analytics/collect", `{"site":"`+v.key+`","kind":"view","url":"`+v.origin+`/bravo-page"}`, map[string]string{"Origin": v.origin, "User-Agent": visitorAgent}); got != 204 {
			f.t.Errorf("a visit: %d", got)
		}
	}
	var n int
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT count(*) FROM web_analytics_visits v JOIN web_analytics_sites s ON s.id=v.site_id WHERE v.tenant_id=s.tenant_id AND s.tenant_id=$1`, bravoID).Scan(&n); err != nil || n != 1 {
		f.t.Errorf("bravo's visits %d %v", n, err)
	}

	clean("alpha", sites, f.expect(vera, "GET", sites, nil, nil, 200, ""))
	mine, theirs := sites+"/"+own.ID, sites+"/"+other.ID
	reads := []string{"/report?days=7", "/breakdown?dimension=page", "/live", "/export", "/views"}
	for _, p := range reads {
		f.expect(vera, "GET", mine+p, nil, nil, 200, "")
		clean("alpha", p, f.expect(ann, "GET", theirs+p, nil, nil, 404, ""))
	}
	f.expect(ann, "GET", mine+"/shares", nil, nil, 200, "")
	f.expect(vera, "GET", mine+"/shares", nil, nil, 403, "")
	f.expect(ann, "GET", theirs+"/shares", nil, nil, 404, "")

	var share, view, theirShare, theirView struct{ ID string }
	f.decode(f.expect(ann, "POST", mine+"/shares", map[string]any{"name": "Client", "days": 7}, nil, 201, ""), &share)
	f.decode(f.expect(ann, "POST", mine+"/views", map[string]any{"name": "Phones", "query": "device=Phone"}, nil, 201, ""), &view)
	f.decode(f.expect(ben, "POST", theirs+"/shares", map[string]any{"name": "Client", "days": 7}, nil, 201, ""), &theirShare)
	f.decode(f.expect(ben, "POST", theirs+"/views", map[string]any{"name": "Phones", "query": "device=Phone"}, nil, 201, ""), &theirView)
	for _, x := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "", input("Taken", "example.com", other.Revision)}, {"DELETE", "", nil}, {"POST", "/rotate", nil}, {"POST", "/import", nil},
		{"POST", "/shares", map[string]any{"name": "Client", "days": 7}}, {"DELETE", "/shares/" + theirShare.ID, nil},
		{"POST", "/views", map[string]any{"name": "Mine", "query": ""}}, {"DELETE", "/views/" + theirView.ID, nil},
	} {
		clean("alpha", x.method+x.path, f.expect(ann, x.method, theirs+x.path, x.body, nil, 404, ""))
	}
	// Another tenant's link and view, named below one's own site.
	f.expect(ann, "DELETE", mine+"/shares/"+theirShare.ID, nil, nil, 404, "")
	f.expect(ann, "DELETE", mine+"/views/"+theirView.ID, nil, nil, 404, "")
	f.expect(ann, "DELETE", mine+"/shares/"+share.ID, nil, nil, 200, "")
	f.expect(ann, "DELETE", mine+"/views/"+view.ID, nil, nil, 200, "")
	f.expect(ann, "POST", mine+"/rotate", nil, nil, 200, "")
	f.expect(ann, "PUT", mine, input("Shop Two", "example.com", own.Revision+1), nil, 200, "")
	f.expect(ann, "DELETE", mine, nil, nil, 200, "")
	f.expect(ben, "GET", theirs+"/report?days=7", nil, nil, 200, "")
}
