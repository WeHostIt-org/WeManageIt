package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"
)

type detailHit struct {
	Type, ID, Name string
	Context        []struct{ Type, ID, Name string }
	Detail         string
	Status         string
	Tags           []string
	Snippet        *struct {
		Field, Text string
		Matches     [][2]int
	}
	Fields  []struct{ Name, Value string }
	Changed *time.Time
}

// searchDetail covers the levels of detail of search results (detail.go):
// what each level carries, that Minimal is the smallest answer, Custom,
// and each person's saved choice. Called from TestSearch, which seeds web-01
// (a server), shop (a stack on it) and vera (a viewer).
func searchDetail(t *testing.T, core *testInstance, root, vera *http.Client, web string) {
	t.Helper()
	ctx, call := context.Background(), core.call
	if _, err := core.db.Exec(ctx, `UPDATE environments SET tags=ARRAY['Prod','eu'] WHERE id=$1`, web); err != nil {
		t.Fatal(err)
	}
	core.app.Search.Touch(ctx, nil, "server", web)
	hitOf := func(c *http.Client, path, name string) (detailHit, int) {
		t.Helper()
		raw := call(c, "GET", path, nil, 200)
		var p struct {
			Groups []struct{ Hits []detailHit }
			Hits   []detailHit
		}
		json.Unmarshal(raw, &p)
		for _, g := range p.Groups {
			p.Hits = append(p.Hits, g.Hits...)
		}
		for _, h := range p.Hits {
			if h.Name == name {
				return h, len(raw)
			}
		}
		t.Fatalf("%s: no %s in %s", path, name, raw)
		return detailHit{}, 0
	}
	waitFor(t, func() bool {
		h, _ := hitOf(root, "/api/search?detail=full&q=web-01", "web-01")
		return len(h.Tags) == 2
	})

	// Minimal is name, type and ID only, and the smallest answer.
	min, minSize := hitOf(root, "/api/search?detail=minimal&q=web", "web-01")
	if len(min.Context) != 0 || min.Detail != "" || min.Status != "" || min.Tags != nil || min.Snippet != nil || min.Fields != nil || min.Changed != nil || min.ID != web {
		t.Fatalf("minimal %+v", min)
	}
	full, fullSize := hitOf(root, "/api/search?detail=full&q=web", "web-01")
	if !slices.Equal(full.Tags, []string{"Prod", "eu"}) || full.Changed == nil || len(full.Fields) != 1 || full.Fields[0].Name != "kind" || full.Fields[0].Value != "docker" {
		t.Fatalf("full %+v", full)
	}
	if minSize >= fullSize {
		t.Fatalf("minimal is %d bytes and full %d", minSize, fullSize)
	}
	t.Logf("web: minimal %d bytes, full %d bytes", minSize, fullSize)

	// Basic adds where it is; Minimal leaves it out.
	if h, _ := hitOf(root, "/api/search?detail=minimal&q=shop", "shop"); len(h.Context) != 0 {
		t.Fatalf("minimal stack %+v", h)
	}
	if h, _ := hitOf(root, "/api/search?detail=basic&q=shop", "shop"); len(h.Context) != 1 || h.Context[0].Name != "web-01" || h.Status != "" {
		t.Fatalf("basic stack %+v", h)
	}
	// Standard adds the status.
	if h, _ := hitOf(root, "/api/search?detail=standard&q=vera", "vera"); h.Status != "active" || h.Tags != nil {
		t.Fatalf("standard person %+v", h)
	}
	// Detailed adds the text that matched, in bold, whatever its case.
	h, _ := hitOf(root, "/api/search?detail=detailed&q=DOCKER", "web-01")
	if h.Snippet == nil || h.Snippet.Field != "kind" || h.Snippet.Text != "docker" || !slices.Equal(h.Snippet.Matches, [][2]int{{0, 6}}) || len(h.Tags) != 2 || h.Fields != nil {
		t.Fatalf("detailed %+v", h)
	}
	// The search page takes the same levels.
	if h, _ := hitOf(root, "/api/search/results?detail=full&q=web", "web-01"); len(h.Fields) != 1 {
		t.Fatalf("results full %+v", h)
	}
	// Custom: exactly the items asked for.
	if h, _ := hitOf(root, "/api/search?detail=custom&fields=tags&q=web", "web-01"); len(h.Tags) != 2 || len(h.Context) != 0 || h.Changed != nil {
		t.Fatalf("custom %+v", h)
	}
	// Without a level, the answer is what it was before levels.
	if h, _ := hitOf(root, "/api/search?q=shop", "shop"); len(h.Context) != 1 || h.Tags != nil {
		t.Fatalf("no level %+v", h)
	}
	call(root, "GET", "/api/search?detail=huge&q=web", nil, 400)
	call(root, "GET", "/api/search/results?fields=secret&q=web", nil, 400)

	// Each person's choice is their own, Minimal until they choose.
	var p struct {
		Level string
		Items []string
	}
	json.Unmarshal(call(vera, "GET", "/api/me/search", nil, 200), &p)
	if p.Level != "minimal" {
		t.Fatalf("default %+v", p)
	}
	call(vera, "PUT", "/api/me/search", map[string]any{"level": "huge"}, 400)
	call(vera, "PUT", "/api/me/search", map[string]any{"level": "custom", "items": []string{"secret"}}, 400)
	call(vera, "PUT", "/api/me/search", map[string]any{"level": "custom", "items": []string{"type", "tags", "key:server/kind"}}, 200)
	json.Unmarshal(call(vera, "GET", "/api/me/search", nil, 200), &p)
	if p.Level != "custom" || !slices.Equal(p.Items, []string{"name", "type", "tags", "key:server/kind"}) {
		t.Fatalf("saved %+v", p)
	}
	json.Unmarshal(call(root, "GET", "/api/me/search", nil, 200), &p)
	if p.Level != "minimal" {
		t.Fatalf("root's %+v", p)
	}
	call(&http.Client{}, "GET", "/api/me/search", nil, 401)
}
