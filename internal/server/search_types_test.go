package server

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestSearchTypeQueries loads every query-backed search type against the
// full schema, all of it and by ids: a query that leaves out the $1 id
// filter (as plugin-page once did, which left the index in error) or names
// a column that is gone fails here, not on a live Core.
func TestSearchTypeQueries(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, "", "searchtypes", 53)
	// A plugin with a page and tabs, so plugin-page has rows to filter.
	if _, err := core.db.Exec(ctx, `INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by) VALUES('pages','1.0.0','community','upload','test',$1,'d','\x00','s','root')`,
		`{"name":"Pages","api":5,"page":{"title":"Pages","tabs":[{"id":"one","title":"One"},{"id":"two","title":"Two"}]}}`); err != nil {
		t.Fatal(err)
	}
	for name, err := range core.app.Search.Probe(ctx, []string{"pages/one", "00000000-0000-0000-0000-000000000000"}) {
		t.Errorf("search type %s: %v", name, err)
	}
}
