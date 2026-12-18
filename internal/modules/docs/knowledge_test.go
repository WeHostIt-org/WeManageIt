package docs

import (
	"net/http"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestKnowledgeDraft: an article drafted from a service desk request is
// kept from the portal and from everyone who may read the public space,
// until a space administrator publishes it; only people who may add pages
// to the space draft one.
func TestKnowledgeDraft(t *testing.T) {
	h := newHarness(t)
	owner := h.person("owner", "operator", "")
	reader := h.person("reader", "viewer", "")
	s := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Help"}, 201))
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_spaces SET visibility='public' WHERE id::text=$1`, s.ID); err != nil {
		t.Fatal(err)
	}
	as := func(p person) *http.Request {
		r := newRequest(p, "POST", "/api/work/issues/HELP-1/article")
		return r.WithContext(tenant.With(platform.WithUser(r.Context(), platform.User{ID: p.id, Username: p.name, Role: p.role}), tenant.Platform))
	}
	ctx := tenant.With(h.ctx, tenant.Platform)
	if _, err := h.m.KnowledgeDraft(ctx, as(reader), s.ID, "Printer", "x"); err == nil {
		t.Fatal("a reader drafted an article")
	}
	id, err := h.m.KnowledgeDraft(ctx, as(owner), s.ID, "Printer Jams", "Open the tray.")
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.m.KnowledgeDraft(ctx, as(owner), s.ID, "Printer Jams", "Again.")
	if err != nil || second == id {
		t.Fatalf("a second draft: %s %v", second, err)
	}
	list, err := h.m.KnowledgeSearch(ctx, s.ID, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("drafts reached the portal: %+v", list)
	}
	if _, err := h.m.KnowledgeArticle(ctx, s.ID, id); err == nil {
		t.Fatal("the portal read a draft")
	}
	h.call(reader, "GET", "/api/docs/pages/"+id, nil, 404)
	if p := decode[Page](t, h.call(owner, "GET", "/api/docs/pages/"+id, nil, 200)); p.Title != "Printer Jams" {
		t.Fatalf("the owner's draft: %+v", p)
	}
}
