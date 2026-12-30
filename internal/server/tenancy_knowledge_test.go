package server

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

const knowledgeRoute = "/api/tenant/knowledge"

type tenantStore struct {
	On     bool
	State  string
	Error  string
	Stored map[string]int
}

// store reads a tenant's Knowledge store once it is not indexing.
func (f *tenancyFixture) store(c *http.Client) (s tenantStore) {
	f.t.Helper()
	until(f.t, "the index", func() bool {
		s = tenantStore{}
		f.decode(f.expect(c, "GET", knowledgeRoute, nil, nil, 200, ""), &s)
		return s.State != "running"
	})
	return s
}

// means searches a tenant's Knowledge store.
func (f *tenancyFixture) means(c *http.Client, q string) (refs []string, text string) {
	f.t.Helper()
	b := f.expect(c, "GET", knowledgeRoute+"/search?q="+url.QueryEscape(q), nil, nil, 200, "")
	var hits []struct{ Ref string }
	f.decode(b, &hits)
	for _, h := range hits {
		refs = append(refs, h.Ref)
	}
	return refs, string(b)
}

// tenantKnowledge covers the routes of AI Knowledge inside tenants: who
// may do what, and that nothing of another tenant is found.
func (f *tenancyFixture) tenantKnowledge(cover func(...string), clean func(who, what string, body []byte), ann, otto, vera, ben *http.Client) {
	f.t.Helper()
	cover("GET /api/tenant/knowledge", "PUT /api/tenant/knowledge", "POST /api/tenant/knowledge/index", "GET /api/tenant/knowledge/search")
	f.expect(ann, "GET", knowledgeRoute+"/search?q=shop", nil, nil, 409, "")
	f.expect(ann, "POST", knowledgeRoute+"/index", nil, nil, 409, "")
	for _, c := range []*http.Client{otto, vera} {
		f.expect(c, "GET", knowledgeRoute, nil, nil, 200, "")
		f.expect(c, "PUT", knowledgeRoute, map[string]any{"on": true}, nil, 403, "")
		f.expect(c, "POST", knowledgeRoute+"/index", nil, nil, 403, "")
	}
	f.expect(f.admin, "GET", knowledgeRoute, nil, nil, 404, "")
	f.expect(ann, "PUT", knowledgeRoute, map[string]any{"on": true}, nil, 200, "")
	f.store(ann)
	clean("ann", "knowledge", f.expect(ann, "GET", knowledgeRoute, nil, nil, 200, ""))
	clean("ann", "knowledge search", f.expect(ann, "GET", knowledgeRoute+"/search?q=bravo", nil, nil, 200, ""))
	// Another tenant's stays off, and turning Ann's off keeps nothing.
	f.expect(ben, "GET", knowledgeRoute+"/search?q=shop", nil, nil, 409, "")
	f.expect(ann, "PUT", knowledgeRoute, map[string]any{"on": false}, nil, 200, "")
}

// TestTenantKnowledge is AI Knowledge inside tenants
// (docs/AI-ASSISTANT.md, "Inside a Tenant").
func TestTenantKnowledge(t *testing.T) {
	f, alpha, bravo, ann, ben := ownServersFixture(t, "tenantknowledge")
	db := f.app.Auth.DB
	vera := f.join(ann, "viewer", "vera")
	ids := map[*http.Client][]string{}
	for i, c := range []*http.Client{ann, ben} {
		word := []string{"alphaonly", "bravoonly"}[i]
		_, open := f.docsSpace(c, "ops", "internal", "Restart the shop after an outage "+word)
		_, private := f.docsSpace(c, "sec", "restricted", "Restart the shop vault after an outage "+word)
		var book struct {
			ID      string
			Version int
		}
		f.decode(f.expect(c, "POST", "/api/runbooks", map[string]any{"name": "Shop outage restart " + word, "draft": map[string]any{"steps": []map[string]any{{"id": "look", "kind": "instruction", "title": "Look"}}}}, nil, 201, ""), &book)
		f.expect(c, "POST", "/api/runbooks/"+book.ID+"/publish", map[string]any{"version": book.Version}, nil, 200, "")
		f.expect(c, "POST", "/api/incidents", map[string]any{"title": "Shop outage " + word, "severity": 3}, nil, 201, "")
		ids[c] = []string{open.ID, private.ID, book.ID}
		f.expect(c, "PUT", knowledgeRoute, map[string]any{"on": true}, nil, 200, "")
		if s := f.store(c); !s.On || s.State != "done" || s.Stored["docs"] < 2 || s.Stored["runbook"] < 1 || s.Stored["incident"] < 1 {
			t.Fatalf("the store holds %+v", s)
		}
	}
	const q = "restart the shop after an outage"
	for i, c := range []*http.Client{ann, ben} {
		got, text := f.means(c, q)
		for _, id := range ids[c] {
			if !slices.Contains(got, id) {
				t.Errorf("%s is not in %v", id, got)
			}
		}
		if len(got) != 4 || strings.Contains(text, []string{"bravoonly", "alphaonly"}[i]) {
			t.Errorf("tenant %d finds %d items: %s", i, len(got), text)
		}
	}

	// A Viewer finds what a Viewer opens, not Ann's restricted space, and
	// nothing of a kind hidden from Viewers.
	if got, _ := f.means(vera, q); len(got) != 3 || slices.Contains(got, ids[ann][1]) {
		t.Errorf("vera finds %v", got)
	}
	f.expect(ann, "PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{"operator": {}, "billing": {}, "viewer": {"tenant/runbooks"}}}, nil, 200, "")
	if got, _ := f.means(vera, q); len(got) != 2 || slices.Contains(got, ids[ann][2]) {
		t.Errorf("without Runbooks vera finds %v", got)
	}

	// A page that changed or went is never quoted, and the store follows.
	f.expect(ann, "DELETE", "/api/docs/pages/"+ids[ann][0], nil, nil, 200, "")
	if got, _ := f.means(ann, q); slices.Contains(got, ids[ann][0]) {
		t.Error("a deleted page is still found")
	}
	until(t, "the store to follow", func() bool {
		var n int
		return db.QueryRow(f.ctx, `SELECT count(*) FROM ai_knowledge WHERE tenant_id=$1 AND ref=$2`, alpha, ids[ann][0]).Scan(&n) == nil && n == 0
	})

	// Opening each result is not counted against the tenant's requests.
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/quota", bravo), map[string]any{"overrides": map[string]any{"api_requests": map[string]any{"hard": 60}}, "version": 0}, nil, 200, "")
	for range 20 {
		f.means(ben, q)
	}
	// The hourly limit is each person's.
	if _, err := db.Exec(f.ctx, `INSERT INTO ai_knowledge_searches(tenant_id,user_id) SELECT $1,id::text FROM users, generate_series(1,120) WHERE username='ben'`, bravo); err == nil {
		f.expect(ben, "GET", knowledgeRoute+"/search?q=shop", nil, nil, 429, "")
	} else {
		t.Error(err)
	}
	f.expect(ann, "POST", knowledgeRoute+"/index", nil, nil, 409, "")

	// Off keeps nothing; the other tenant's stays, and the platform's was
	// never touched.
	f.expect(ann, "PUT", knowledgeRoute, map[string]any{"on": false}, nil, 200, "")
	var mine, other, platform int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE tenant_id=$1),count(*) FILTER (WHERE tenant_id=$2),count(*) FILTER (WHERE tenant_id=1) FROM ai_knowledge`, alpha, bravo).Scan(&mine, &other, &platform); err != nil || mine != 0 || other == 0 || platform != 0 {
		t.Errorf("passages: %d here, %d there, %d of the platform (%v)", mine, other, platform, err)
	}
	f.expect(ann, "GET", "/api/ai/knowledge", nil, nil, 404, "")
}
