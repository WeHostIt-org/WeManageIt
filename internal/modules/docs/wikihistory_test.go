package docs

import (
	"strings"
	"testing"
)

// TestImportWikiHistory: with History, a new page brings its earlier
// versions from Wiki.js first, oldest first, with their authors and dates
// and links pointing at the imported pages; a version that looks like it
// holds a secret is left out and named; without History none are read.
func TestImportWikiHistory(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "History", "visibility": "internal"}, 201))
	wiki := &fakeWiki{pages: map[int][2]string{1: {"guide/a", "third text, see [b](/en/guide/b)"}, 2: {"guide/b", "plain b"}}, group: guestsAll,
		history: map[int][]map[string]any{1: {
			{"title": "A two", "content": "second text, see [b](/en/guide/b)", "editor": "markdown", "authorName": "Bo", "versionDate": "2024-03-02T10:00:00Z"},
			// Too large to convert: left out before conversion.
			{"title": "A huge", "content": strings.Repeat("<p>x</p>", 2*maxOldVersionBytes/8+1), "editor": "ckeditor", "authorName": "Di", "versionDate": "2024-02-15T10:00:00Z"},
			{"title": "A leaked", "content": "key AKIAIOSFODNN7EXAMPLE", "editor": "markdown", "authorName": "Cy", "versionDate": "2024-02-01T10:00:00Z"},
			{"title": "A one", "content": "<p>first <b>text</b></p>", "editor": "ckeditor", "authorName": "Ann", "versionDate": "2024-01-01T10:00:00Z"},
		}}}
	srv := wiki.server(t)
	h.m.Credentials = &fakeCredentials{}
	in := map[string]any{"spaceId": s.ID, "source": "api", "url": srv.URL, "locale": "en", "workspaceId": "w", "credentialId": "6f1c0d7e-1234-4abc-8def-0123456789ab", "history": true}
	job := decode[ImportJob](t, h.call(root, "POST", "/api/docs/imports", in, 202))
	h.drain()
	preview := decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+job.ID, nil, 200))
	if preview.State != "ready" {
		t.Fatalf("preview %s %s", preview.State, preview.Error)
	}
	var notes string
	for _, it := range preview.Items {
		if it.SourcePath == "guide/a" {
			notes = strings.Join(it.Notes, "; ")
		}
	}
	// The versions are kept apart from the item's meta, which lists and
	// the report read.
	var inMeta, kept int
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FILTER (WHERE meta ? 'history'), count(*) FILTER (WHERE history IS NOT NULL AND history_bytes>0) FROM docs_import_items WHERE job_id::text=$1`, job.ID).Scan(&inMeta, &kept); err != nil || inMeta != 0 || kept != 1 {
		t.Fatalf("history kept in meta %d, apart %d, %v", inMeta, kept, err)
	}
	if !strings.Contains(notes, "Left out 1 earlier version that looked like it held a secret") || !strings.Contains(notes, "Brings 2 earlier versions") || !strings.Contains(notes, "Left out 1 earlier version too large to keep") || strings.Contains(notes, "AKIA") {
		t.Fatalf("notes: %s", notes)
	}
	h.call(root, "POST", "/api/docs/imports/"+job.ID+"/start", nil, 200)
	h.drain()
	pg := h.pageAt(root, s.ID, "guide/a", 200)
	// Once the page is made, the import keeps no copy of its versions.
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_import_items WHERE job_id::text=$1 AND history IS NOT NULL`, job.ID).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("history kept after the run: %d %v", kept, err)
	}
	if pg.Revision != 3 {
		t.Fatalf("revision %d", pg.Revision)
	}
	vs := decode[[]PageVersion](t, h.call(root, "GET", "/api/docs/pages/"+pg.ID+"/versions", nil, 200))
	if len(vs) != 3 {
		t.Fatalf("versions %+v", vs)
	}
	byRev := map[int]PageVersion{}
	for _, v := range vs {
		byRev[v.Revision] = v
	}
	if v := byRev[1]; v.Title != "A one" || v.AuthorName != "Wiki.js: Ann" || v.Kind != "create" || v.CreatedAt.Year() != 2024 {
		t.Fatalf("first %+v", v)
	}
	if v := byRev[2]; v.Title != "A two" || v.AuthorName != "Wiki.js: Bo" || v.Kind != "edit" {
		t.Fatalf("second %+v", v)
	}
	if v := byRev[3]; v.Kind != "edit" || v.AuthorName != "root" {
		t.Fatalf("now %+v", v)
	}
	for _, v := range vs {
		if strings.Contains(v.Title, "leaked") {
			t.Fatalf("a version with a secret was kept: %+v", v)
		}
	}
	two := decode[PageVersion](t, h.call(root, "GET", "/api/docs/pages/"+pg.ID+"/versions/2", nil, 200))
	if !strings.Contains(two.Body, "(/guide/b)") {
		t.Fatalf("old link not pointed at the imported page: %s", two.Body)
	}
	one := decode[PageVersion](t, h.call(root, "GET", "/api/docs/pages/"+pg.ID+"/versions/1", nil, 200))
	if !strings.Contains(one.Body, "**text**") {
		t.Fatalf("visual editor version not converted: %s", one.Body)
	}

	// Without History nothing is asked for.
	asked := wiki.historyAsked
	s2 := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Plain", "visibility": "internal"}, 201))
	in["spaceId"], in["history"] = s2.ID, false
	job = decode[ImportJob](t, h.call(root, "POST", "/api/docs/imports", in, 202))
	h.drain()
	if wiki.historyAsked != asked {
		t.Fatal("history read without being asked for")
	}
	// A preview that is cancelled keeps no earlier versions.
	s3 := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Cancelled", "visibility": "internal"}, 201))
	in["spaceId"], in["history"] = s3.ID, true
	job = decode[ImportJob](t, h.call(root, "POST", "/api/docs/imports", in, 202))
	h.drain()
	var held int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_import_items WHERE job_id::text=$1 AND history IS NOT NULL`, job.ID).Scan(&held)
	if held == 0 {
		t.Fatal("the preview holds no history to clear")
	}
	h.call(root, "POST", "/api/docs/imports/"+job.ID+"/cancel", nil, 200)
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_import_items WHERE job_id::text=$1 AND history IS NOT NULL`, job.ID).Scan(&held)
	if held != 0 {
		t.Fatalf("a cancelled import keeps %d histories", held)
	}
}
