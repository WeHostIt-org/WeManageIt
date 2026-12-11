package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestSavedQueries covers the query library's rights: owners, user and
// group shares to view or edit, administrators, and that people without a
// share learn nothing about a query.
func TestSavedQueries(t *testing.T) {
	m, db := testModule(t)
	h, _ := mux(m)
	ctx := context.Background()
	in := map[string]any{"title": "Errors by route", "description": "5xx share", "datasourceUid": "wmi-metrics", "datasourceType": "prometheus",
		"queries": []map[string]any{{"refId": "A", "expr": `sum by (route) (rate(http_requests_total{code=~"5.."}[5m]))`}}, "tags": []string{"http", "HTTP", "errors"}}
	w := call(t, h, "POST", "/api/observe/queries", in, operatorUser, nil)
	if w.Code != 201 {
		t.Fatalf("create %d %s", w.Code, w.Body)
	}
	var q SavedQuery
	_ = json.Unmarshal(w.Body.Bytes(), &q)
	if !q.Mine || !q.CanEdit || q.Shared || len(q.Tags) != 2 || q.Version != 1 {
		t.Fatalf("created %+v", q)
	}
	// The viewer has no share: not listed, not readable, not changeable.
	if w := call(t, h, "GET", "/api/observe/queries", nil, viewerUser, nil); strings.Contains(w.Body.String(), q.ID) {
		t.Fatal("an unshared query was listed")
	}
	for _, c := range []struct{ method, path string }{{"GET", ""}, {"PUT", ""}, {"DELETE", ""}, {"GET", "/shares"}, {"PUT", "/shares"}} {
		var body any = in
		if c.path == "/shares" {
			body = SavedQueryShares{}
		}
		if w := call(t, h, c.method, "/api/observe/queries/"+q.ID+c.path, body, viewerUser, nil); w.Code != 404 {
			t.Errorf("%s %s without a share: %d", c.method, c.path, w.Code)
		}
	}

	// A view share through a group.
	group := "00000000-0000-0000-0000-00000000aa01"
	if _, err := db.Exec(ctx, `INSERT INTO iam_group_members VALUES($1,$2)`, group, viewerUser.ID); err != nil {
		t.Fatal(err)
	}
	shares := []SavedQueryShare{{Principal: "group:" + group}}
	if w := call(t, h, "PUT", "/api/observe/queries/"+q.ID+"/shares", SavedQueryShares{Shares: shares}, operatorUser, nil); w.Code != 200 {
		t.Fatalf("share %d %s", w.Code, w.Body)
	}
	w = call(t, h, "GET", "/api/observe/queries?owner=shared", nil, viewerUser, nil)
	var seen []SavedQuery
	_ = json.Unmarshal(w.Body.Bytes(), &seen)
	if len(seen) != 1 || seen[0].Mine || seen[0].CanEdit || !seen[0].Shared {
		t.Fatalf("shared view %s", w.Body)
	}
	if w := call(t, h, "PUT", "/api/observe/queries/"+q.ID, in, viewerUser, nil); w.Code != 403 {
		t.Errorf("view share edited: %d", w.Code)
	}
	if w := call(t, h, "DELETE", "/api/observe/queries/"+q.ID, nil, viewerUser, nil); w.Code != 403 {
		t.Errorf("view share deleted: %d", w.Code)
	}
	if w := call(t, h, "GET", "/api/observe/queries/"+q.ID+"/shares", nil, viewerUser, nil); w.Code != 404 {
		t.Errorf("view share read the shares: %d", w.Code)
	}

	// An edit share for the person: edits, but cannot delete or reshare.
	shares = []SavedQueryShare{{Principal: "user:" + viewerUser.ID, CanEdit: true}}
	if w := call(t, h, "PUT", "/api/observe/queries/"+q.ID+"/shares", SavedQueryShares{Shares: shares}, operatorUser, nil); w.Code != 200 {
		t.Fatalf("reshare %d", w.Code)
	}
	in["title"], in["version"] = "Errors by route (5m)", 1
	w = call(t, h, "PUT", "/api/observe/queries/"+q.ID, in, viewerUser, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"version":2`) {
		t.Fatalf("edit share %d %s", w.Code, w.Body)
	}
	if w := call(t, h, "PUT", "/api/observe/queries/"+q.ID, in, operatorUser, nil); w.Code != 409 {
		t.Errorf("stale version: %d", w.Code)
	}
	if w := call(t, h, "PUT", "/api/observe/queries/"+q.ID+"/shares", SavedQueryShares{Shares: []SavedQueryShare{}}, viewerUser, nil); w.Code != 403 {
		t.Errorf("edit share reshared: %d", w.Code)
	}
	// Search by text and tag.
	for _, qs := range []string{"?q=route", "?q=5..", "?tag=errors", "?datasource=wmi-metrics"} {
		w := call(t, h, "GET", "/api/observe/queries"+qs, nil, viewerUser, nil)
		if !strings.Contains(w.Body.String(), q.ID) {
			t.Errorf("search %s missed: %s", qs, w.Body)
		}
	}
	if w := call(t, h, "GET", "/api/observe/queries?q=100%25", nil, viewerUser, nil); strings.Contains(w.Body.String(), q.ID) {
		t.Error("a % in the search matched everything")
	}
	// Bad input.
	for _, bad := range []map[string]any{{"title": "", "datasourceUid": "x", "queries": []any{map[string]any{}}},
		{"title": "x", "datasourceUid": "x", "queries": []any{}}, {"title": "x", "datasourceUid": "x", "queries": []any{1}},
		{"title": "x", "datasourceUid": "x", "queries": []any{map[string]any{}}, "tags": []string{"<b>"}}} {
		if w := call(t, h, "POST", "/api/observe/queries", bad, viewerUser, nil); w.Code != 400 {
			t.Errorf("%v: %d", bad, w.Code)
		}
	}
	if w := call(t, h, "PUT", "/api/observe/queries/"+q.ID+"/shares", SavedQueryShares{Shares: []SavedQueryShare{{Principal: "user:bob"}}}, operatorUser, nil); w.Code != 400 {
		t.Errorf("bad principal: %d", w.Code)
	}
	big := map[string]any{"title": "x", "datasourceUid": "x", "queries": []any{map[string]any{"expr": strings.Repeat("x", 300<<10)}}}
	if w := call(t, h, "POST", "/api/observe/queries", big, viewerUser, nil); w.Code < 400 {
		t.Errorf("oversized body: %d", w.Code)
	}
	// Administrators see and delete everything; deleting drops the shares.
	if w := call(t, h, "GET", "/api/observe/queries/"+q.ID, nil, adminUser, nil); w.Code != 200 {
		t.Errorf("admin read %d", w.Code)
	}
	if w := call(t, h, "DELETE", "/api/observe/queries/"+q.ID, nil, adminUser, nil); w.Code != 200 {
		t.Fatalf("admin delete %d", w.Code)
	}
	var left int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM obs_saved_query_shares`).Scan(&left)
	if left != 0 {
		t.Errorf("%d shares left", left)
	}
}

// TestSavedQueryListBudget measures listing with 1,000 queries of which
// the viewer may read a third through group shares.
func TestSavedQueryListBudget(t *testing.T) {
	m, db := testModule(t)
	h, _ := mux(m)
	ctx := context.Background()
	group := "00000000-0000-0000-0000-00000000aa02"
	_, _ = db.Exec(ctx, `INSERT INTO iam_group_members VALUES($1,$2)`, group, viewerUser.ID)
	for i := range 1000 {
		id := fmt.Sprintf("00000000-0000-0000-0001-%012d", i)
		if _, err := db.Exec(ctx, `INSERT INTO obs_saved_queries(id, owner_id, title, datasource_uid, queries) VALUES($1,$2,$3,'wmi-metrics','[{"expr":"up"}]')`,
			id, operatorUser.ID, fmt.Sprint("Query ", i)); err != nil {
			t.Fatal(err)
		}
		if i%3 == 0 {
			_, _ = db.Exec(ctx, `INSERT INTO obs_saved_query_shares VALUES($1,$2,false)`, id, "group:"+group)
		}
	}
	_, _ = db.Exec(ctx, `ANALYZE obs_saved_queries; ANALYZE obs_saved_query_shares`)
	var took []time.Duration
	for range 10 {
		start := time.Now()
		w := call(t, h, "GET", "/api/observe/queries", nil, viewerUser, nil)
		took = append(took, time.Since(start))
		var out []SavedQuery
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if len(out) != 334 {
			t.Fatalf("%d visible", len(out))
		}
	}
	best := took[0]
	for _, d := range took {
		best = min(best, d)
	}
	t.Logf("listing 334 of 1000 saved queries: best %v", best)
	if best > 300*time.Millisecond && !raceEnabled {
		t.Errorf("listing took %v, budget 300ms", best)
	}
}
