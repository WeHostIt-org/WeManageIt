package docs

import (
	"io"
	"testing"

	"wemanageit/internal/backup"
)

// legacySearchTrigger is the search trigger schema versions 3 and 4
// created, as version 4 left it.
const legacySearchTrigger = `
CREATE OR REPLACE FUNCTION docs_pages_search() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE lang text;
BEGIN
 SELECT search_language INTO lang FROM docs_settings WHERE tenant_id=NEW.tenant_id;
 IF lang IS NULL THEN lang := 'simple'; END IF;
 NEW.search := setweight(to_tsvector(lang::regconfig,NEW.title),'A') || setweight(to_tsvector(lang::regconfig,array_to_string(NEW.tags,' ')),'B') || setweight(to_tsvector(lang::regconfig,left(NEW.body,200000)),'C');
 NEW.search_lang := lang;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS docs_pages_search ON docs_pages;
CREATE TRIGGER docs_pages_search BEFORE INSERT OR UPDATE OF title,tags,body,search_lang ON docs_pages FOR EACH ROW EXECUTE FUNCTION docs_pages_search();`

// TestUpgradeRemovesSearchTrigger: a database with the search trigger of
// schema versions 3 and 4 loses it on start, keeps its search vectors and
// their index, can be snapshotted, and pages an older Core adds without
// the trigger are indexed by the background work.
func TestUpgradeRemovesSearchTrigger(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Upgrade"}, 201))
	kept := newPage(h, root, s.ID, "", "Kept", "zebra kept")
	if _, err := h.m.DB.Exec(h.ctx, legacySearchTrigger); err != nil {
		t.Fatal(err)
	}
	var legacy string
	if err := h.m.DB.QueryRow(h.ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,slug,title,body) VALUES(gen_random_uuid(),1,$1,'legacy','Legacy','zebra legacy') RETURNING id::text`, s.ID).Scan(&legacy); err != nil {
		t.Fatal(err)
	}

	m, err := New(h.ctx, h.m.DB)
	if err != nil {
		t.Fatalf("start on a version 4 database: %v", err)
	}
	var functions, triggers int
	var index bool
	if err = h.m.DB.QueryRow(h.ctx, `SELECT
 (SELECT count(*) FROM pg_proc WHERE pronamespace=current_schema()::regnamespace AND proname='docs_pages_search'),
 (SELECT count(*) FROM pg_trigger WHERE tgname='docs_pages_search' AND tgrelid=to_regclass('docs_pages')),
 to_regclass('docs_pages_search') IS NOT NULL`).Scan(&functions, &triggers, &index); err != nil {
		t.Fatal(err)
	}
	if functions != 0 || triggers != 0 || !index {
		t.Fatalf("after the upgrade: %d functions, %d triggers, index %v", functions, triggers, index)
	}
	// Starting again changes nothing.
	if _, err = New(h.ctx, h.m.DB); err != nil {
		t.Fatal(err)
	}

	conn, err := h.m.DB.Acquire(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = backup.Dump(h.ctx, conn.Conn(), io.Discard, "test"); err != nil {
		t.Fatalf("snapshot after the upgrade: %v", err)
	}
	conn.Release()

	count := func(q string) int {
		return len(decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q="+q, nil, 200)))
	}
	if n := count("zebra"); n != 2 {
		t.Fatalf("found %d pages indexed before the upgrade, want 2 (%s, %s)", n, kept.ID, legacy)
	}
	// An older Core, still running during a rolling update, adds a page.
	if _, err = h.m.DB.Exec(h.ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,slug,title,body) VALUES(gen_random_uuid(),1,$1,'late','Late','zebra late')`, s.ID); err != nil {
		t.Fatal(err)
	}
	if err = m.Drain(h.ctx); err != nil {
		t.Fatal(err)
	}
	if n := count("zebra"); n != 3 {
		t.Fatalf("found %d pages after the background work, want 3", n)
	}
	// Changing the tags or text indexes the page again.
	h.call(root, "PUT", "/api/docs/pages/"+kept.ID+"/properties", map[string]any{"tags": []string{"okapi"}}, 200)
	if got := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q=okapi", nil, 200)); len(got) != 1 || got[0].PageID != kept.ID {
		t.Fatalf("search by a new tag word: %+v", got)
	}
}
