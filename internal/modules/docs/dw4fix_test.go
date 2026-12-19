package docs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Regression tests for the DW4 security review.

// fakeWiki is a Wiki.js GraphQL API whose pages and Guests group a test
// changes between imports.
type fakeWiki struct {
	mu    sync.Mutex
	pages map[int][2]string // path, content
	group string
	// history is each page's earlier versions, newest first, as Wiki.js
	// lists them.
	history map[int][]map[string]any
	// historyAsked counts history reads.
	historyAsked int
}

func (f *fakeWiki) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var q struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&q)
		switch {
		case strings.Contains(q.Query, "list(limit"):
			var list []string
			for id, p := range f.pages {
				list = append(list, fmt.Sprintf(`{"id":%d,"path":%q,"locale":"en","isPublished":true,"isPrivate":false,"tags":[]}`, id, p[0]))
			}
			fmt.Fprintf(w, `{"data":{"pages":{"list":[%s]}}}`, strings.Join(list, ","))
		case strings.Contains(q.Query, "groups"):
			fmt.Fprintf(w, `{"data":{"groups":{"single":%s}}}`, f.group)
		case strings.Contains(q.Query, "single(id"):
			p := f.pages[int(q.Variables["id"].(float64))]
			b, _ := json.Marshal(map[string]any{"path": p[0], "title": p[0], "content": p[1], "editor": "markdown", "isPublished": true, "authorName": "Ann", "creatorName": "Ann", "tags": []any{}})
			fmt.Fprintf(w, `{"data":{"pages":{"single":%s}}}`, b)
		case strings.Contains(q.Query, "history(id"):
			f.historyAsked++
			id := int(q.Variables["id"].(float64))
			var trail []map[string]any
			for i, v := range f.history[id] {
				trail = append(trail, map[string]any{"versionId": i + 1, "versionDate": v["versionDate"]})
			}
			b, _ := json.Marshal(map[string]any{"trail": trail, "total": len(trail)})
			fmt.Fprintf(w, `{"data":{"pages":{"history":%s}}}`, b)
		case strings.Contains(q.Query, "version(pageId"):
			v := f.history[int(q.Variables["p"].(float64))][int(q.Variables["v"].(float64))-1]
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, `{"data":{"pages":{"version":%s}}}`, b)
		case strings.Contains(q.Query, "assets"):
			fmt.Fprint(w, `{"data":{"assets":{"folders":[],"list":[]}}}`)
		default:
			w.WriteHeader(400)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

const guestsAll = `{"permissions":["read:pages"],"pageRules":[{"deny":false,"match":"START","roles":["read:pages"],"path":"","locales":[]}]}`

// TestReviewReimportKeepsPrivate: importing again makes a page private
// when a secret was added to it or the Guests rule for it went, in the
// same step as its text; folders are private unless a page under them is
// readable; preview and result agree.
func TestReviewReimportKeepsPrivate(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	reader := h.person("reader", "viewer", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Again", "visibility": "internal"}, 201))
	wiki := &fakeWiki{pages: map[int][2]string{1: {"guide/a", "plain a"}, 2: {"guide/b", "plain b"}, 3: {"team/notes", "team only"}},
		group: `{"permissions":["read:pages"],"pageRules":[{"deny":false,"match":"START","roles":["read:pages"],"path":"guide","locales":[]}]}`}
	srv := wiki.server(t)
	h.m.Credentials = &fakeCredentials{}
	cred := "6f1c0d7e-1234-4abc-8def-0123456789ab"
	run := func() ImportJob {
		job := decode[ImportJob](t, h.call(root, "POST", "/api/docs/imports", map[string]any{"spaceId": s.ID, "source": "api", "url": srv.URL, "locale": "en", "workspaceId": "w", "credentialId": cred}, 202))
		h.drain()
		preview := decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+job.ID, nil, 200))
		if preview.State != "ready" {
			t.Fatalf("preview %s %s", preview.State, preview.Error)
		}
		h.call(root, "POST", "/api/docs/imports/"+job.ID+"/start", nil, 200)
		h.drain()
		return preview
	}
	first := run()
	if first.Counts.Private != 2 { // team/notes and its folder
		t.Fatalf("first preview %+v", first.Counts)
	}
	h.pageAt(reader, s.ID, "guide/a", 200)
	h.pageAt(reader, s.ID, "guide/b", 200)
	h.pageAt(reader, s.ID, "guide", 200)
	// The folder above a private page only is private too.
	h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=team", nil, 404)

	// A secret added to a, and the Guests rule for b removed (b's text is
	// unchanged).
	wiki.mu.Lock()
	wiki.pages[1] = [2]string{"guide/a", "now with aws AKIAIOSFODNN7EXAMPLE"}
	wiki.group = `{"permissions":["read:pages"],"pageRules":[{"deny":false,"match":"START","roles":["read:pages"],"path":"guide","locales":[]},{"deny":true,"match":"EXACT","roles":["read:pages"],"path":"guide/b","locales":[]}]}`
	wiki.mu.Unlock()
	second := run()
	private := 0
	for _, it := range second.Items {
		if it.Private {
			private++
		}
		if (it.SourcePath == "guide/a" || it.SourcePath == "guide/b") && !it.Private {
			t.Fatalf("preview does not show %s private: %+v", it.SourcePath, it)
		}
	}
	if private != second.Counts.Private {
		t.Fatalf("preview items %d private, counts %d", private, second.Counts.Private)
	}
	h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=guide/a", nil, 404)
	h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=guide/b", nil, 404)
	if res := string(h.call(reader, "GET", "/api/docs/search?q=AKIA", nil, 200)); strings.Contains(res, "guide") {
		t.Fatalf("search shows the secret: %s", res)
	}
}

// TestReviewGuestsRights: guests read a page only with read:pages in the
// group's global permissions and a matching rule; anything unknown is
// private.
func TestReviewGuestsRights(t *testing.T) {
	p := apiListed{Path: "hr/secret", IsPublished: true, Locale: "en"}
	allow := []guestRule{{Match: "START", Roles: []string{"read:pages"}, Path: ""}}
	cases := []struct {
		name  string
		g     guestGroup
		known bool
		want  bool
	}{
		{"global read and a rule", guestGroup{Permissions: []string{"read:pages"}, PageRules: allow}, true, true},
		{"no global read (the reviewer's case)", guestGroup{PageRules: allow}, true, false},
		{"other global rights only", guestGroup{Permissions: []string{"read:assets"}, PageRules: allow}, true, false},
		{"group not readable", guestGroup{Permissions: []string{"read:pages"}, PageRules: allow}, false, false},
		{"pattern rule", guestGroup{Permissions: []string{"read:pages"}, PageRules: []guestRule{{Match: "REGEX", Roles: []string{"read:pages"}, Path: ".*"}}}, true, false},
		{"unknown match", guestGroup{Permissions: []string{"read:pages"}, PageRules: []guestRule{{Match: "SOMETHING", Roles: []string{"read:pages"}}}}, true, false},
		{"no rule", guestGroup{Permissions: []string{"read:pages"}}, true, false},
	}
	for _, c := range cases {
		if got := guestsRead(c.g, c.known, p); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// A group the API returns as null (or turned off) makes every page
	// private.
	wiki := &fakeWiki{pages: map[int][2]string{1: {"a", "x"}}, group: `null`}
	srv := wiki.server(t)
	h := newHarness(t)
	root := h.person("root", "admin", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Null Guests", "visibility": "internal"}, 201))
	h.m.Credentials = &fakeCredentials{}
	job := decode[ImportJob](t, h.call(root, "POST", "/api/docs/imports", map[string]any{"spaceId": s.ID, "source": "api", "url": srv.URL, "locale": "en", "workspaceId": "w", "credentialId": "6f1c0d7e-1234-4abc-8def-0123456789ab"}, 202))
	h.drain()
	job = decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+job.ID, nil, 200))
	if job.State != "ready" || job.Counts.Private != job.Counts.Pages+job.Counts.Folders {
		t.Fatalf("null group: %s %+v", job.State, job.Counts)
	}
}

// TestReviewImportData: an import's data is cleared once it ends, quotas
// count unfinished imports per tenant and person, previews expire, undo
// has a time limit, and the Imported Files page is covered by undo, which
// any space administrator may run and which restores tags.
func TestReviewImportData(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	lead := h.person("lead", "operator", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Data", "visibility": "internal"}, 201))
	rules := decode[Rules](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "user", "principalId": lead.id, "access": "admin"}}, "fingerprint": rules.Fingerprint}, 200)
	upload := func(p person, files map[string][]byte, want int) ImportJob {
		b := h.upload(p, "/api/docs/imports/upload?space="+s.ID+"&name=w.zip", zipOf(t, files, nil), want)
		if want != 202 {
			return ImportJob{}
		}
		return decode[ImportJob](t, b)
	}
	v1 := map[string][]byte{"tagged.md": []byte("---\ntitle: Tagged\ntags: one\n---\nfirst"), "loose.txt": []byte("no page shows me")}
	job := upload(root, v1, 202)
	h.drain()
	// A person has at most two unfinished imports.
	second := upload(root, v1, 202)
	upload(root, v1, 429)
	h.call(root, "POST", "/api/docs/imports/"+second.ID+"/cancel", nil, 200)
	h.call(root, "POST", "/api/docs/imports/"+job.ID+"/start", nil, 200)
	h.drain()
	var left int
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_import_items WHERE job_id=ANY($1::uuid[]) AND (body<>'' OR data IS NOT NULL)`, []string{job.ID, second.ID}).Scan(&left); err != nil || left != 0 {
		t.Fatalf("finished imports keep %d items' data (%v)", left, err)
	}
	var archive bool
	if err := h.m.DB.QueryRow(h.ctx, `SELECT bool_or(archive IS NOT NULL) FROM docs_import_jobs WHERE id=ANY($1::uuid[])`, []string{job.ID, second.ID}).Scan(&archive); err != nil || archive {
		t.Fatalf("archive kept (%v)", err)
	}
	files := h.pageAt(root, s.ID, "imported-files", 200)
	if files.Revision < 2 || !strings.Contains(files.Body, "loose.txt") {
		t.Fatalf("imported files page %d %q", files.Revision, files.Body)
	}
	versions := string(h.call(root, "GET", "/api/docs/pages/"+files.ID+"/versions", nil, 200))
	if strings.Count(versions, `"revision"`) < 2 {
		t.Fatalf("imported files versions %s", versions)
	}
	// Importing again changes the tags; undo by another administrator of
	// the space brings them back.
	v2 := map[string][]byte{"tagged.md": []byte("---\ntitle: Tagged\ntags: two\n---\nsecond")}
	again := upload(root, v2, 202)
	h.drain()
	h.call(root, "POST", "/api/docs/imports/"+again.ID+"/start", nil, 200)
	h.drain()
	if p := h.pageAt(root, s.ID, "tagged", 200); len(p.Tags) != 1 || p.Tags[0] != "two" {
		t.Fatalf("tags after the second import %v", p.Tags)
	}
	h.call(lead, "POST", "/api/docs/imports/"+again.ID+"/undo", nil, 200)
	h.drain()
	if j := decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+again.ID, nil, 200)); j.State != "undone" {
		t.Fatalf("undo by a space administrator: %s %s", j.State, j.Error)
	}
	if p := h.pageAt(root, s.ID, "tagged", 200); len(p.Tags) != 1 || p.Tags[0] != "one" || strings.TrimSpace(p.Body) != "first" {
		t.Fatalf("after undo %v %q", p.Tags, p.Body)
	}
	// Undo of the first import puts the Imported Files page in the trash.
	h.call(root, "POST", "/api/docs/imports/"+job.ID+"/undo", nil, 200)
	h.drain()
	if p := decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+files.ID, nil, 200)); p.DeletedAt == nil {
		t.Fatal("undo left the Imported Files page")
	}
	// Undo is offered for a limited time.
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_import_jobs SET state='done',finished_at=now()-interval '40 days' WHERE id=$1`, again.ID); err != nil {
		t.Fatal(err)
	}
	h.call(root, "POST", "/api/docs/imports/"+again.ID+"/undo", nil, 409)
	// A preview nobody starts expires, with its data.
	stale := upload(lead, v1, 202)
	h.drain()
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_import_jobs SET updated_at=now()-interval '4 days' WHERE id=$1`, stale.ID); err != nil {
		t.Fatal(err)
	}
	h.drain()
	if j := decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+stale.ID, nil, 200)); j.State != "cancelled" {
		t.Fatalf("stale preview %s", j.State)
	}
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_import_items WHERE job_id=$1 AND (body<>'' OR data IS NOT NULL)`, stale.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("expired preview keeps data: %d", left)
	}
}

// TestReviewGitSyncFiles: one path form everywhere; pull-only and failed
// pushes with a folder set; a push removes only files the sync wrote in
// its folder; a file never replaces a page the sync never wrote; group
// denies count as restricted; secrets stay out; owner rights, branch and
// deploy checks; Sync Now is limited and claims the space.
func TestReviewGitSyncFiles(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Paths", "visibility": "internal"}, 201))
	existing := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Existing", "body": "ours"}, 201))
	group := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Group", "body": "for most"}, 201))
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO iam_groups(id,name,tenant_id) VALUES('6f1c0d7e-0000-4abc-8def-0123456789ab','Contractors',1)`); err != nil {
		t.Fatal(err)
	}
	pr := decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+group.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+group.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "group", "principalId": "6f1c0d7e-0000-4abc-8def-0123456789ab", "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)
	decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Keys", "body": "aws AKIAIOSFODNN7EXAMPLE"}, 201))
	repo := &memRepo{files: map[string][]byte{
		"docs/existing.md": pageFile("", "Existing", nil, "theirs"),
		"docs/fresh.md":    []byte("---\ntitle: Fresh\n---\nfrom git"),
		"other/outside.md": []byte("not ours"),
	}}
	repo.wire(h.m)
	h.m.Can = func(*http.Request, string, string) bool { return true }
	repoID := "6f1c0d7e-1234-4abc-8def-0123456789ac"
	// Pushing is refused where things deploy from the branch.
	h.m.GitDeploys = func(context.Context, string) []string { return []string{"stack web"} }
	cfg := map[string]any{"repositoryId": repoID, "path": "docs", "direction": "both", "winner": "repository", "enabled": true, "intervalMinutes": 15, "version": 0}
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 409)
	cfg["direction"] = "pull"
	g := decode[GitSync](t, h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 200))
	h.m.GitDeploys = nil
	rep := decode[GitReport](t, h.call(root, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 200))
	// A file never replaces a page the sync never wrote, even when the
	// repository wins: a conflict, once.
	if p := decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+existing.ID, nil, 200)); p.Body != "ours" || len(rep.Conflicts) != 1 {
		t.Fatalf("pull over a page never synced: %q %+v", p.Body, rep)
	}
	rep = decode[GitReport](t, h.call(root, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 200))
	if len(rep.Conflicts) != 0 {
		t.Fatalf("conflict reported again %+v", rep)
	}
	files := map[string]bool{}
	rows, _ := h.m.DB.Query(h.ctx, `SELECT file,written FROM docs_git_files WHERE space_id=$1`, s.ID)
	for rows.Next() {
		var f string
		var w bool
		_ = rows.Scan(&f, &w)
		files[f] = w
		if !strings.HasPrefix(f, "docs/") || w {
			t.Fatalf("pull recorded %s written=%v", f, w)
		}
	}
	rows.Close()
	if len(files) != 2 {
		t.Fatalf("pull states %v", files)
	}
	// A stray state outside the folder is never owned.
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO docs_git_files(space_id,tenant_id,page_id,file,here_hash,repo_hash,written) VALUES($1,$2,$3,'other/outside.md','x','x',true)`, s.ID, tenantOf(h.ctx), group.ID); err != nil {
		t.Fatal(err)
	}
	// A failed push records nothing as written.
	cfg["direction"], cfg["version"] = "push", g.Version
	g = decode[GitSync](t, h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 200))
	commit := h.m.GitCommit
	h.m.GitCommit = func(context.Context, string, []string, map[string][]byte, string, string) (string, bool, error) {
		return "", false, errors.New("remote refused")
	}
	h.call(root, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 502)
	var written int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_git_files WHERE space_id=$1 AND written AND file<>'other/outside.md'`, s.ID).Scan(&written)
	if written != 0 {
		t.Fatalf("a failed push marked %d files written", written)
	}
	h.m.GitCommit = commit
	// The fresh page moves: its old file was only read, so it stays.
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_pages SET slug='fresh-moved' WHERE space_id=$1 AND slug='fresh'`, s.ID); err != nil {
		t.Fatal(err)
	}
	rep = decode[GitReport](t, h.call(root, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 200))
	last := repo.owned[len(repo.owned)-1]
	for _, o := range last {
		if !strings.HasPrefix(o, "docs/") || o == "docs/fresh.md" {
			t.Fatalf("push owned %s (%v)", o, last)
		}
	}
	if _, ok := repo.files["docs/fresh.md"]; !ok {
		t.Fatal("a file the sync only read was removed")
	}
	if string(repo.files["other/outside.md"]) != "not ours" {
		t.Fatal("a file outside the folder was touched")
	}
	if _, ok := repo.files["docs/group.md"]; ok || rep.Restricted != 1 {
		t.Fatalf("a page with a group deny was pushed: %+v", rep)
	}
	if _, ok := repo.files["docs/keys.md"]; ok || len(rep.Secrets) != 1 || strings.Contains(rep.Secrets[0], "AKIA") {
		t.Fatalf("secret page: %+v", rep.Secrets)
	}
	if _, ok := repo.files["docs/fresh-moved.md"]; !ok {
		t.Fatalf("moved page not pushed: %v", repo.files)
	}
	// Including restricted pages is asked again when the folder changes.
	cfg["includeRestricted"], cfg["confirmRestricted"], cfg["version"] = true, s.Key, g.Version
	g = decode[GitSync](t, h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 200))
	cfg["path"], cfg["confirmRestricted"], cfg["version"] = "wiki", "", g.Version
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 400)
	// The branch changing turns the choice off at the next run.
	h.m.GitBranch = func(context.Context, string) string { return "other" }
	rep = decode[GitReport](t, h.call(root, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 200))
	if _, ok := repo.files["docs/group.md"]; ok || rep.Restricted != 1 {
		t.Fatalf("restricted pages pushed to another branch: %+v", rep)
	}
	h.m.GitBranch = nil
	// The owner losing the right to change the repository turns it off.
	h.m.UserCan = func(context.Context, string, string, string, []byte) bool { return false }
	h.call(root, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 502)
	if cur := decode[GitSync](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/git", nil, 200)); cur.Enabled || !strings.Contains(cur.Error, "turned off") {
		t.Fatalf("sync after the owner lost rights %+v", cur)
	}
	h.m.UserCan = nil
	// Sync Now waits for a running sync, and is limited.
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_git_sync SET running_until=now()+interval '5 minutes' WHERE space_id=$1`, s.ID); err != nil {
		t.Fatal(err)
	}
	h.call(root, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 409)
	limited := false
	for i := 0; i < 8; i++ {
		rec := serve(h, newRequest(root, "POST", "/api/docs/spaces/"+s.ID+"/git/sync?dry=1"))
		if rec.Code == 429 {
			limited = true
		}
	}
	if !limited {
		t.Fatal("Sync Now is not limited")
	}
}

// TestReviewExports: one export at a time per person, a few per tenant.
func TestReviewExports(t *testing.T) {
	done, err := startExport(1, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := startExport(1, "a"); err == nil {
		t.Fatal("a second export of the same person started")
	}
	var dones []func()
	for _, u := range []string{"b", "c"} {
		d, err := startExport(1, u)
		if err != nil {
			t.Fatal(err)
		}
		dones = append(dones, d)
	}
	if _, err := startExport(1, "d"); err == nil {
		t.Fatal("more exports than the tenant may make")
	}
	if d, err := startExport(2, "a"); err != nil {
		t.Fatal("another tenant was held back")
	} else {
		d()
	}
	done()
	for _, d := range dones {
		d()
	}
	if d, err := startExport(1, "a"); err != nil {
		t.Fatal("an export did not give its place back")
	} else {
		d()
	}
}
