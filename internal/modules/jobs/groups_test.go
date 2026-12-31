package jobs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestGroups: executions are grouped by job and target, with jobs that fail
// now apart from those whose failures are past.
func TestGroups(t *testing.T) {
	m, u := fixture(t)
	ctx := context.Background()
	mux := http.NewServeMux()
	m.Register(mux)
	get := func(path string, user platform.User, out any) int {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), user)))
		if out != nil && (w.Code != 200 || json.Unmarshal(w.Body.Bytes(), out) != nil) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w.Code
	}
	add := func(kind, resource, label, state, age string, resolved bool) {
		t.Helper()
		if _, err := m.DB.Exec(ctx, `INSERT INTO jobs(id,kind,resource,label,actor,actor_id,state,payload,created_at,finished_at,resolved_at) VALUES($1,$2,$3,$4,'ada',$8,$5,'',now()-$6::interval,
 CASE WHEN $5 IN ('pending','running') THEN NULL ELSE now()-$6::interval END,CASE WHEN $7 THEN now() END)`, platform.ID(), kind, resource, label, state, age, resolved, u.ID); err != nil {
			t.Fatal(err)
		}
	}
	add("action.run", "action:old", "Too old", "failed", "30 days", false)
	// Fails again and again, and runs now.
	for _, age := range []string{"5 hours", "4 hours", "3 hours"} {
		add("action.run", "action:a", "Sync mirrors", "failed", age, false)
	}
	add("action.run", "action:a", "Sync mirrors", "running", "1 minute", false)
	// Failed, then worked.
	add("stack.deploy", "stack:s", "Deploy shop", "failed", "2 hours", false)
	add("stack.deploy", "stack:s", "Deploy shop", "succeeded", "1 hour", false)
	// The last failure was resolved by a person.
	add("stack.deploy", "stack:t", "Deploy blog", "failed", "2 hours", true)
	// The same target, another job; and work about no resource, by label.
	add("stack.pull", "stack:s", "Pull shop", "succeeded", "30 minutes", false)
	add("prune", "", "Prune images", "failed", "20 minutes", false)
	add("prune", "", "Prune volumes", "succeeded", "10 minutes", false)

	names := func(p JobGroupPage) string {
		out := []string{}
		for _, g := range p.Groups {
			out = append(out, g.Latest.Label)
		}
		return strings.Join(out, "|")
	}
	var p JobGroupPage
	get("/api/jobs/groups", u, &p)
	if got := names(p); got != "Prune images|Sync mirrors|Deploy blog|Deploy shop|Prune volumes|Pull shop" || p.Total != 6 || p.Failing != 2 || p.Recovered != 2 {
		t.Fatalf("%s (%d, %d failing, %d recovered)", got, p.Total, p.Failing, p.Recovered)
	}
	sync := p.Groups[1]
	if !sync.Current || sync.Runs != 4 || sync.Failed != 3 || sync.Unresolved != 3 || sync.FailedAt == nil || sync.Latest.State != "running" || p.Groups[3].Current {
		t.Fatalf("sync %+v", sync)
	}
	// A filter on failures does not make a recovered job look failing.
	get("/api/jobs/groups?state=failed&limit=3&offset=1", u, &p)
	if got := names(p); got != "Sync mirrors|Deploy blog|Deploy shop" || p.Total != 4 || p.Failing != 2 {
		t.Fatalf("failed only: %s %+v", got, p)
	}
	get("/api/jobs/groups?q=SHOP&kind=stack.deploy", u, &p)
	if names(p) != "Deploy shop" || p.Groups[0].Runs != 2 {
		t.Fatalf("search %+v", p)
	}
	get("/api/jobs/groups?from=2020-01-01T00:00:00Z&resource=action:old", u, &p)
	if names(p) != "Too old" {
		t.Fatalf("from %+v", p)
	}
	// A group expands to its runs.
	var page struct{ Items []Job }
	get("/api/jobs?group="+sync.Key, u, &page)
	if len(page.Items) != 4 || page.Items[3].Resource != "action:a" {
		t.Fatalf("expanded %+v", page.Items)
	}
	// A workspace has its own kinds: backups of a Proxmox cluster are not
	// Infrastructure's, whatever family they come from.
	add("proxmox.guest", "guest:1", "Start guest", "succeeded", "5 minutes", false)
	add("proxmox.backup", "guest:1", "Back up guest", "succeeded", "4 minutes", false)
	add("compose.up", "stack:s", "Start shop", "succeeded", "3 minutes", false)
	get("/api/jobs/groups?workspace=infrastructure", u, &p)
	if got := names(p); got != "Start shop|Start guest" || p.Total != 2 || p.Groups[0].Latest.Workspace != "infrastructure" {
		t.Fatalf("workspace groups %s %+v", got, p)
	}
	get("/api/jobs?workspace=backup-recovery", u, &page)
	if len(page.Items) != 1 || page.Items[0].Label != "Back up guest" || page.Items[0].Workspace != "backup-recovery" {
		t.Fatalf("workspace %+v", page.Items)
	}
	get("/api/jobs?workspace=observe", u, &page)
	if len(page.Items) != 0 {
		t.Fatalf("empty workspace %+v", page.Items)
	}
	if code := get("/api/jobs?workspace=nowhere", u, nil); code != 400 {
		t.Fatalf("unknown workspace %d", code)
	}
	for _, q := range []string{"?workspace=nowhere", "?state=lost", "?from=yesterday", "?resolved=maybe", "?limit=0", "?offset=x"} {
		if code := get("/api/jobs/groups"+q, u, nil); code != 400 {
			t.Fatalf("%s: %d", q, code)
		}
	}
	u.Role = "operator"
	if code := get("/api/jobs/groups", u, nil); code != 403 {
		t.Fatalf("operator %d", code)
	}
}
