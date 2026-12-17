package search

import (
	"context"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/search/query"
)

// TestSearchTotalCountsOnlyVisible: a page's total leaves out every
// document its type's re-check drops, not only those on the page, so the
// total never tells how many hidden documents match.
func TestSearchTotalCountsOnlyVisible(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	m, err := New(ctx, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.read.Close)
	const user = "00000000-0000-0000-0000-0000000000f2"
	m.types.add(&Type{Name: "gadget", Label: "Gadgets",
		Load: func(context.Context, []string) ([]Doc, error) {
			var out []Doc
			for _, id := range []string{"g1", "g2", "g3", "g4", "g5"} {
				out = append(out, Doc{Type: "gadget", ID: id, Name: "gadget " + id, ACLAny: []string{"user/" + user}, MinRole: "viewer"})
			}
			return out, nil
		},
		Visible: func(_ context.Context, _ *Scope, ids []string) map[string]bool {
			out := map[string]bool{}
			for _, id := range ids {
				out[id] = id == "g1" || id == "g2"
			}
			return out
		}})
	m.Start()
	if err := m.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := m.ScopeFor(ctx, platform.User{ID: user, Role: "viewer"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := query.Parse("gadget")
	hits, total, err := m.page(ctx, s, n, []string{"gadget"}, 1, 0, Detail{})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || total != 2 {
		t.Fatalf("%d hits, total %d; want 1 hit of 2", len(hits), total)
	}
}
