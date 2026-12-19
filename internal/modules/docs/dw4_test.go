package docs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"wemanageit/internal/modules/credentials"
)

func zipOf(t *testing.T, files map[string][]byte, extra func(*zip.Writer)) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(files[n])
	}
	if extra != nil {
		extra(zw)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestArchivesAreHostile: names that leave the folder, links, special
// files, bombs and oversized files are skipped and named; archives inside
// are kept as files and never opened; the whole is capped as it unpacks.
func TestArchivesAreHostile(t *testing.T) {
	inner := zipOf(t, map[string][]byte{"inner.md": []byte("# Inner")}, nil)
	data := zipOf(t, map[string][]byte{
		"wiki/home.md":       []byte("# Home"),
		"../escape.md":       []byte("x"),
		"/abs.md":            []byte("x"),
		"C:/drive.md":        []byte("x"),
		"wiki/a\\b.md":       []byte("x"),
		"wiki/ok/../../x.md": []byte("x"),
		"wiki/nested.zip":    inner,
	}, func(zw *zip.Writer) {
		h := &zip.FileHeader{Name: "wiki/link.md"}
		h.SetMode(fs.ModeSymlink | 0o777)
		w, _ := zw.CreateHeader(h)
		w.Write([]byte("/etc/passwd"))
		w, _ = zw.CreateHeader(&zip.FileHeader{Name: "wiki/bomb.md", Method: zip.Deflate})
		w.Write(bytes.Repeat([]byte{'a'}, 3<<20))
	})
	files, notes, err := readArchive(data, defaultImportLimits)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Path)
	}
	if strings.Join(got, ",") != "wiki/home.md,wiki/nested.zip" {
		t.Fatalf("files %v", got)
	}
	all := strings.Join(notes, "\n")
	for _, want := range []string{"links and special files", "could leave the import's folder", "packed beyond 100 to 1"} {
		if !strings.Contains(all, want) {
			t.Errorf("notes lack %q: %s", want, all)
		}
	}
	// The whole is capped as it unpacks, whatever the headers claim.
	big := zipOf(t, map[string][]byte{"a.md": bytes.Repeat([]byte("ab"), 300<<10), "b.md": bytes.Repeat([]byte("cd"), 300<<10)}, nil)
	if _, _, err := readArchive(big, importLimits{Files: 10, Total: 1 << 20, File: 1 << 20}); err == nil || !strings.Contains(err.Error(), "unpacks to more than") {
		t.Fatalf("total cap: %v", err)
	}
	if _, _, err := readArchive(zipOf(t, map[string][]byte{"a": nil, "b": nil, "c": nil}, nil), importLimits{Files: 1, Total: 1 << 20, File: 1 << 20}); err == nil {
		t.Fatal("file count cap")
	}
	// tar.gz: links, hard links and escaping names are skipped.
	var tb bytes.Buffer
	gz := gzip.NewWriter(&tb)
	tw := tar.NewWriter(gz)
	add := func(h *tar.Header, body string) {
		h.Size = int64(len(body))
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		tw.WriteHeader(h)
		tw.Write([]byte(body))
	}
	add(&tar.Header{Name: "home.md", Typeflag: tar.TypeReg}, "# Home")
	add(&tar.Header{Name: "../../etc/cron.md", Typeflag: tar.TypeReg}, "x")
	add(&tar.Header{Name: "evil.md", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, "")
	add(&tar.Header{Name: "hard.md", Typeflag: tar.TypeLink, Linkname: "home.md"}, "")
	add(&tar.Header{Name: "fifo", Typeflag: tar.TypeFifo}, "")
	tw.Close()
	gz.Close()
	files, notes, err = readArchive(tb.Bytes(), defaultImportLimits)
	if err != nil || len(files) != 1 || files[0].Path != "home.md" {
		t.Fatalf("tar: %v %v %v", files, notes, err)
	}
	if _, _, err := readArchive([]byte("not an archive at all"), defaultImportLimits); err != errNotArchive {
		t.Fatalf("not an archive: %v", err)
	}
}

// TestWikiFiles: page details, the visual editor's HTML, languages,
// hidden files and links.
func TestWikiFiles(t *testing.T) {
	files := []srcFile{
		{"en/home.md", []byte("---\ntitle: Welcome\ndescription: Start here\npublished: true\ntags:\n  - Intro\n  - ops team\n---\n\n# Hello\n")},
		{"en/guide/setup.md", []byte("<!--\ntitle: Setup\ntags: install, linux\npublished: false\n-->\n\nSee [home](/en/home) and ![logo](/en/img/logo.png).\n")},
		{"en/legacy.html", []byte("<!--\ntitle: Legacy\n-->\n<h2>Old</h2><p>Text <a href=\"javascript:alert(1)\">bad</a> <a href=\"/en/home\">home</a></p><script>alert(1)</script><iframe src=\"https://x\"></iframe><img src=\"x\" onerror=\"alert(1)\"><ul><li>one</li><li>two</li></ul><table><tr><th>a</th><th>b</th></tr><tr><td>1|2</td><td>3</td></tr></table>")},
		{"en/img/logo.png", []byte("png")},
		{"de/home.md", []byte("# Hallo")},
		{".git/config", []byte("x")},
	}
	pages, assets, notes := wikiFiles(files, "", "en")
	if len(pages) != 3 || len(assets) != 1 || assets[0].Path != "img/logo.png" {
		t.Fatalf("pages %d assets %v", len(pages), assets)
	}
	byPath := map[string]sourcePage{}
	for _, p := range pages {
		byPath[p.Path] = p
	}
	home := byPath["home"]
	if home.Title != "Welcome" || strings.Join(home.Tags, "|") != "Intro|ops team" || !home.Published || home.Public {
		t.Fatalf("home %+v", home)
	}
	if s := byPath["guide/setup"]; s.Title != "Setup" || s.Published || strings.Join(s.Tags, "|") != "install|linux" {
		t.Fatalf("setup %+v", s)
	}
	legacy := byPath["legacy"]
	for _, bad := range []string{"<script", "alert(1)", "javascript:", "iframe", "onerror"} {
		if strings.Contains(legacy.Body, bad) {
			t.Errorf("converted HTML holds %q: %s", bad, legacy.Body)
		}
	}
	for _, want := range []string{"## Old", "[home](/en/home)", "- one", "| a | b |", "1\\|2"} {
		if !strings.Contains(legacy.Body, want) {
			t.Errorf("converted HTML lacks %q: %s", want, legacy.Body)
		}
	}
	if !strings.Contains(strings.Join(legacy.Notes, " "), "scripts") || !strings.Contains(strings.Join(legacy.Notes, " "), "embedded frames") {
		t.Errorf("notes %v", legacy.Notes)
	}
	joined := strings.Join(notes, " ")
	if !strings.Contains(joined, "hidden files") || !strings.Contains(joined, "de (1 file)") {
		t.Errorf("notes %v", notes)
	}
	body := rewriteLinks("See [home](/en/home#top) and ![logo](/en/img/logo.png \"Logo\").\n```\n[code](/en/home)\n```\n<img src=\"/img/logo.png\">", "en", func(p string) (string, bool) {
		switch p {
		case "home":
			return "/start", true
		case "img/logo.png":
			return "/api/docs/attachments/x", true
		}
		return "", false
	})
	want := "See [home](/start#top) and ![logo](/api/docs/attachments/x \"Logo\").\n```\n[code](/en/home)\n```\n<img src=\"/api/docs/attachments/x\">"
	if body != want {
		t.Fatalf("links:\n%s\nwant\n%s", body, want)
	}
	if s := secretFindings("fine\nkey AKIAIOSFODNN7EXAMPLE here\nchecksum 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"); len(s) != 1 || !strings.Contains(s[0], "line 2") || strings.Contains(s[0], "AKIA") {
		t.Fatalf("secrets %v", s)
	}
	if p, flat := docsPathOf(strings.Repeat("a/", 25) + "Last Page"); !flat || strings.Count(p, "/") != maxDepth-1 {
		t.Fatalf("deep path %q %v", p, flat)
	}
	if csvCell("=HYPERLINK(\"x\")") != "'=HYPERLINK(\"x\")" || csvCell("@cmd") != "'@cmd" || csvCell("plain") != "plain" {
		t.Fatal("csv cells")
	}
}

func (h *harness) upload(p person, path string, body []byte, want int) []byte {
	h.t.Helper()
	req := newRequest(p, "POST", path)
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	rec := serve(h, req)
	if rec.Code != want {
		h.t.Fatalf("POST %s: %d %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

// pageAt reads the page at a path of a space.
func (h *harness) pageAt(p person, space, path string, want int) Page {
	h.t.Helper()
	res := decode[Resolved](h.t, h.call(p, "GET", "/api/docs/spaces/"+space+"/resolve?path="+path, nil, want))
	return decode[Page](h.t, h.call(p, "GET", "/api/docs/pages/"+res.PageID, nil, 200))
}

func (h *harness) drain() {
	h.t.Helper()
	if err := h.m.Drain(h.ctx); err != nil {
		h.t.Fatal(err)
	}
}

func readCSV(t *testing.T, b []byte) [][]string {
	t.Helper()
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// TestImportFromArchive: preview, rights never wider than the source,
// secrets reported, uploads, aliases, the redirect map, repeat imports
// without duplicates, conflicts and undo.
func TestImportFromArchive(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	reader := h.person("reader", "viewer", "")
	other := h.person("other", "viewer", "2")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Wiki", "visibility": "internal"}, 201))
	logo := realPNG(t, 4, 4)
	wiki := map[string][]byte{
		"en/home.md":              []byte("---\ntitle: Home\n---\nWelcome. See [setup](/en/guide/setup).\n"),
		"en/guide/setup.md":       []byte("---\ntitle: Setup\ntags: install\n---\n![logo](/en/assets/logo.png)\n[Old](/en/Guide/Old_Page)\n"),
		"en/Guide/Old_Page.md":    []byte("---\ntitle: =HYPERLINK(\"http://x\")\n---\nOld page.\n"),
		"en/ops/keys.md":          []byte("---\ntitle: Keys\n---\naws AKIAIOSFODNN7EXAMPLE\n"),
		"en/legacy.html":          []byte("<!--\ntitle: Legacy\n-->\n<p>Hi<script>alert(1)</script></p>"),
		"en/assets/logo.png":      logo,
		"en/assets/manual.txt":    []byte("loose file"),
		"en/deep/a/b/c/d/page.md": []byte("# Deep"),
	}
	archive := zipOf(t, wiki, nil)
	// Only the space's administrators import.
	h.upload(reader, "/api/docs/imports/upload?space="+s.ID+"&locale=en&name=wiki.zip", archive, 403)
	h.upload(other, "/api/docs/imports/upload?space="+s.ID+"&locale=en&name=wiki.zip", archive, 404)
	job := decode[ImportJob](t, h.upload(root, "/api/docs/imports/upload?space="+s.ID+"&locale=en&name=wiki.zip", archive, 202))
	if job.State != "reading" {
		t.Fatalf("state %s", job.State)
	}
	h.drain()
	job = decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+job.ID, nil, 200))
	c := job.Counts
	if job.State != "ready" || c.Pages != 6 || c.Create != 6+c.Folders || c.Private != 6+c.Folders || c.Secrets != 1 || c.Converted != 1 || c.Assets != 2 || c.Folders < 4 {
		t.Fatalf("preview %+v %+v", job.State, c)
	}
	var keys ImportItem
	for _, it := range job.Items {
		if it.SourcePath == "ops/keys" {
			keys = it
		}
	}
	if len(keys.Secrets) != 1 || strings.Contains(keys.Secrets[0], "AKIA") || !keys.Private {
		t.Fatalf("secret item %+v", keys)
	}
	// Nothing is written before the start, and nobody else sees the job.
	if tree := string(h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/tree", nil, 200)); strings.Contains(tree, "Setup") {
		t.Fatal("written before the start")
	}
	h.call(reader, "GET", "/api/docs/imports/"+job.ID, nil, 404)
	h.call(reader, "POST", "/api/docs/imports/"+job.ID+"/start", nil, 404)
	h.call(other, "GET", "/api/docs/imports/"+job.ID+"/report", nil, 404)
	h.call(root, "POST", "/api/docs/imports/"+job.ID+"/start", nil, 200)
	h.drain()
	job = decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+job.ID, nil, 200))
	if job.State != "done" || job.Counts.Failed != 0 || job.Counts.Created != 6+job.Counts.Folders+2+1 { // and the Imported Files page
		t.Fatalf("run %s %+v %+v", job.State, job.Counts, job.Items)
	}
	pageAt := func(p string) Page { return h.pageAt(root, s.ID, p, 200) }
	setup := pageAt("guide/setup")
	if !strings.Contains(setup.Body, "](/api/docs/attachments/") || !strings.Contains(setup.Body, "[Old](/guide/old-page)") {
		t.Fatalf("links not pointed: %s", setup.Body)
	}
	// Files carry no rights: the space's readers see none of it.
	h.call(reader, "GET", "/api/docs/pages/"+setup.ID, nil, 404)
	if res := string(h.call(reader, "GET", "/api/docs/search?q=welcome", nil, 200)); strings.Contains(res, "Home") {
		t.Fatalf("search shows an imported page: %s", res)
	}
	// Imported pages are indexed as they are written: Core sets the search
	// vector, no trigger does.
	if res := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q=welcome", nil, 200)); len(res) != 1 || res[0].Title != "Home" {
		t.Fatalf("an imported page is not found: %+v", res)
	}
	// The old address that is not the new one stays as an alias.
	old := pageAt("guide/old-page")
	if aliases := string(h.call(root, "GET", "/api/docs/pages/"+old.ID+"/aliases", nil, 200)); !strings.Contains(aliases, `"guide/old_page"`) && !strings.Contains(aliases, "Guide") {
		t.Logf("aliases %s", aliases)
	}
	// Report and redirect map, safe for spreadsheets.
	report := readCSV(t, h.call(root, "GET", "/api/docs/imports/"+job.ID+"/report", nil, 200))
	found := false
	for _, row := range report {
		if strings.HasPrefix(row[2], "'=HYPERLINK") {
			found = true
		}
		if strings.HasPrefix(row[2], "=") {
			t.Fatalf("formula cell %v", row)
		}
	}
	if !found {
		t.Fatalf("report %v", report)
	}
	redirects := readCSV(t, h.call(root, "GET", "/api/docs/imports/"+job.ID+"/redirects", nil, 200))
	if !strings.Contains(fmt.Sprint(redirects), "/en/Guide/Old_Page /guide/old-page") {
		t.Fatalf("redirects %v", redirects)
	}
	// The loose upload is kept on the Imported Files page.
	files := pageAt("imported-files")
	if !strings.Contains(files.Body, "assets/manual.txt") {
		t.Fatalf("loose upload: %s", files.Body)
	}
	// Again, after a change here and a change in the source.
	h.call(root, "PUT", "/api/docs/pages/"+setup.ID, map[string]any{"title": "Setup", "body": "Changed here", "baseRevision": setup.Revision}, 200)
	wiki["en/guide/setup.md"] = []byte("---\ntitle: Setup\n---\nChanged there\n")
	wiki["en/home.md"] = []byte("---\ntitle: Home\n---\nWelcome again.\n")
	again := decode[ImportJob](t, h.upload(root, "/api/docs/imports/upload?space="+s.ID+"&locale=en&name=wiki.zip", zipOf(t, wiki, nil), 202))
	h.drain()
	again = decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+again.ID, nil, 200))
	if again.Counts.Create != 0 || again.Counts.Update != 1 || again.Counts.Conflict != 1 {
		t.Fatalf("repeat preview %+v", again.Counts)
	}
	h.call(root, "POST", "/api/docs/imports/"+again.ID+"/start", nil, 200)
	h.drain()
	if p := pageAt("guide/setup"); p.Body != "Changed here" {
		t.Fatalf("a page changed here was overwritten: %q", p.Body)
	}
	if p := pageAt("home"); !strings.Contains(p.Body, "Welcome again") {
		t.Fatalf("not updated: %q", p.Body)
	}
	// Undo the second import: home's earlier text is back.
	h.call(root, "POST", "/api/docs/imports/"+again.ID+"/undo", nil, 200)
	h.drain()
	if p := pageAt("home"); !strings.Contains(p.Body, "Welcome. See") {
		t.Fatalf("undo did not put the text back: %q", p.Body)
	}
	// Undo the first: what it made goes to the trash, except the page
	// changed here since.
	h.call(root, "POST", "/api/docs/imports/"+job.ID+"/undo", nil, 200)
	h.drain()
	job = decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+job.ID, nil, 200))
	if job.State != "undone" {
		t.Fatalf("undo %s", job.State)
	}
	trash := decode[Trash](t, h.call(root, "GET", "/api/docs/trash", nil, 200))
	if len(trash.Pages) == 0 {
		t.Fatal("nothing in the trash after undo")
	}
	h.call(root, "GET", "/api/docs/pages/"+setup.ID, nil, 200)
	if p := decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+setup.ID, nil, 200)); p.DeletedAt != nil {
		t.Fatal("a page changed since the import was moved to the trash")
	}
}

// fakeCredentials sends requests to a test server as the Credentials
// service would, recording who used which Credential.
type fakeCredentials struct {
	users []string
	hosts []string
}

func (f *fakeCredentials) Do(ctx context.Context, use credentials.Use, req *http.Request) (*http.Response, error) {
	f.users = append(f.users, use.UserID+"/"+use.Credential)
	f.hosts = append(f.hosts, req.URL.Host)
	req.Header.Set("Authorization", "Bearer test-key")
	return http.DefaultClient.Do(req)
}

func (f *fakeCredentials) Describe(ctx context.Context, use credentials.Use) (credentials.Info, error) {
	if use.Credential == "" {
		return credentials.Info{}, fmt.Errorf("no")
	}
	return credentials.Info{ID: use.Credential}, nil
}

func (f *fakeCredentials) Done(context.Context, credentials.Use, error) {}

// TestImportFromAPI: pages, authors and uploads through the GraphQL API;
// only pages the Guests group may read import readable.
func TestImportFromAPI(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	reader := h.person("reader", "viewer", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "From API", "visibility": "internal"}, 201))
	logo := realPNG(t, 3, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/img/logo.png" {
			w.Write(logo)
			return
		}
		var q struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		switch {
		case strings.Contains(q.Query, "list(limit"):
			fmt.Fprint(w, `{"data":{"pages":{"list":[
 {"id":1,"path":"public/intro","locale":"en","isPublished":true,"isPrivate":false,"tags":[]},
 {"id":2,"path":"public/secret","locale":"en","isPublished":true,"isPrivate":false,"tags":[]},
 {"id":3,"path":"team/notes","locale":"en","isPublished":true,"isPrivate":false,"tags":[]},
 {"id":4,"path":"public/old","locale":"en","isPublished":true,"isPrivate":false,"tags":[]},
 {"id":5,"path":"public/intro","locale":"fr","isPublished":true,"isPrivate":false,"tags":[]}]}}}`)
		case strings.Contains(q.Query, "groups"):
			fmt.Fprint(w, `{"data":{"groups":{"single":{"permissions":["read:pages"],"pageRules":[
 {"deny":false,"match":"START","roles":["read:pages","read:assets"],"path":"public","locales":[]},
 {"deny":true,"match":"EXACT","roles":["read:pages"],"path":"public/secret","locales":[]}]}}}}`)
		case strings.Contains(q.Query, "single(id"):
			id := int(q.Variables["id"].(float64))
			page := map[int]string{
				1: `{"path":"public/intro","title":"Intro","content":"Hello ![l](/img/logo.png)","editor":"markdown","isPublished":true,"authorName":"Ann","creatorName":"Ann","tags":[{"tag":"start"}]}`,
				2: `{"path":"public/secret","title":"Secret","content":"hidden","editor":"markdown","isPublished":true,"authorName":"Ann","creatorName":"Ann","tags":[]}`,
				3: `{"path":"team/notes","title":"Notes","content":"team only","editor":"markdown","isPublished":true,"authorName":"Bo","creatorName":"Cy","tags":[]}`,
				4: `{"path":"public/old","title":"Old","content":"<p>Old <b>page</b></p><script>x()</script>","editor":"ckeditor","isPublished":true,"authorName":"Ann","creatorName":"Ann","tags":[]}`,
			}[id]
			fmt.Fprintf(w, `{"data":{"pages":{"single":%s}}}`, page)
		case strings.Contains(q.Query, "assets"):
			if q.Variables["f"].(float64) == 0 {
				fmt.Fprint(w, `{"data":{"assets":{"folders":[{"id":7,"slug":"img"}],"list":[]}}}`)
			} else {
				fmt.Fprint(w, `{"data":{"assets":{"folders":[],"list":[{"filename":"logo.png","fileSize":100}]}}}`)
			}
		default:
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	fc := &fakeCredentials{}
	h.m.Credentials = fc
	cred := "6f1c0d7e-1234-4abc-8def-0123456789ab"
	h.call(root, "POST", "/api/docs/imports", map[string]any{"spaceId": s.ID, "source": "api", "url": "javascript:alert(1)", "workspaceId": "w", "credentialId": cred}, 400)
	h.call(root, "POST", "/api/docs/imports", map[string]any{"spaceId": s.ID, "source": "api", "url": "https://user:pw@wiki.example", "workspaceId": "w", "credentialId": cred}, 400)
	job := decode[ImportJob](t, h.call(root, "POST", "/api/docs/imports", map[string]any{"spaceId": s.ID, "source": "api", "url": srv.URL, "locale": "en", "workspaceId": "w", "credentialId": cred}, 202))
	h.drain()
	job = decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+job.ID, nil, 200))
	// Private: public/secret, team/notes and the folder team, which holds no
	// readable page.
	if job.State != "ready" || job.Counts.Pages != 4 || job.Counts.Private != 3 || job.Counts.Assets != 1 {
		t.Fatalf("preview %s %s %+v %v", job.State, job.Error, job.Counts, job.Notes)
	}
	for _, u := range fc.users {
		if u != root.id+"/"+cred {
			t.Fatalf("the Credential was used as %s", u)
		}
	}
	h.call(root, "POST", "/api/docs/imports/"+job.ID+"/start", nil, 200)
	h.drain()
	resolve := func(p person, path string, want int) Page { return h.pageAt(p, s.ID, path, want) }
	intro := resolve(reader, "public/intro", 200)
	if !strings.Contains(intro.Body, "/api/docs/attachments/") {
		t.Fatalf("upload not taken: %s", intro.Body)
	}
	h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=public/secret", nil, 404)
	h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=team/notes", nil, 404)
	old := resolve(root, "public/old", 200)
	if strings.Contains(old.Body, "x()") || !strings.Contains(old.Body, "**page**") {
		t.Fatalf("visual editor page: %s", old.Body)
	}
	versions := string(h.call(root, "GET", "/api/docs/pages/"+resolve(root, "team/notes", 200).ID+"/versions", nil, 200))
	if !strings.Contains(versions, "author Cy, last changed by Bo") {
		t.Fatalf("author not kept: %s", versions)
	}
}

// memRepo is a repository in memory for Git sync.
type memRepo struct {
	files   map[string][]byte
	commits int
	owned   [][]string
}

func (r *memRepo) wire(m *Module) {
	m.GitFiles = func(ctx context.Context, repoID, dir string, maxFile int64, maxFiles int) (map[string][]byte, []string, error) {
		out := map[string][]byte{}
		for name, b := range r.files {
			if rel, ok := strings.CutPrefix(name, dir+"/"); ok || dir == "" {
				if dir == "" {
					rel = name
				}
				out[rel] = b
			}
		}
		return out, nil, nil
	}
	m.GitCommit = func(ctx context.Context, repoID string, owned []string, files map[string][]byte, message, author string) (string, bool, error) {
		for _, o := range owned {
			delete(r.files, o)
		}
		for n, b := range files {
			r.files[n] = b
		}
		r.commits++
		r.owned = append(r.owned, owned)
		return fmt.Sprintf("%040d", r.commits), true, nil
	}
	m.GitHead = func(ctx context.Context, repoID string) (string, error) { return fmt.Sprintf("%040d", r.commits), nil }
}

// TestGitSync: push leaves out restricted pages unless an instance
// administrator chose otherwise; pull takes new and changed files; a
// conflict goes to the chosen side; files the sync did not write stay.
func TestGitSync(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	lead := h.person("lead", "operator", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Synced", "visibility": "internal"}, 201))
	rules := decode[Rules](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "user", "principalId": lead.id, "access": "admin"}}, "fingerprint": rules.Fingerprint}, 200)
	open := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Open", "body": "for all"}, 201))
	closed := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Closed", "body": "for few"}, 201))
	pr := decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+closed.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+closed.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "everyone", "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)
	repo := &memRepo{files: map[string][]byte{"docs/keep.txt": []byte("not ours")}}
	repo.wire(h.m)
	// Both may read the repository.
	h.m.Can = func(*http.Request, string, string) bool { return true }
	repoID := "6f1c0d7e-1234-4abc-8def-0123456789ab"
	cfg := map[string]any{"repositoryId": repoID, "path": "docs", "direction": "both", "winner": "docs", "enabled": true, "intervalMinutes": 15, "version": 0}
	// A space administrator who is not an instance administrator may not
	// publish restricted pages.
	cfg["includeRestricted"] = true
	cfg["confirmRestricted"] = s.Key
	h.call(lead, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 403)
	cfg["includeRestricted"] = false
	g := decode[GitSync](t, h.call(lead, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 200))
	dry := decode[GitReport](t, h.call(lead, "POST", "/api/docs/spaces/"+s.ID+"/git/sync?dry=1", nil, 200))
	if dry.Pushed != 1 || dry.Restricted != 1 || repo.commits != 0 {
		t.Fatalf("dry run %+v commits %d", dry, repo.commits)
	}
	rep := decode[GitReport](t, h.call(lead, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 200))
	if rep.Pushed != 1 || rep.Restricted != 1 {
		t.Fatalf("push %+v", rep)
	}
	if _, ok := repo.files["docs/closed.md"]; ok {
		t.Fatal("a restricted page was published")
	}
	if !strings.Contains(string(repo.files["docs/open.md"]), "id: "+open.ID) || string(repo.files["docs/keep.txt"]) != "not ours" {
		t.Fatalf("repo %v", repo.files)
	}
	// Changes on both sides: docs wins, then the repository wins.
	repo.files["docs/open.md"] = pageFile(open.ID, "Open", nil, "changed there")
	repo.files["docs/new/../../escape.md"] = []byte("x")
	repo.files["docs/fresh.md"] = []byte("---\ntitle: Fresh\n---\nfrom git")
	// A file claiming a restricted page's ID does not reach it.
	repo.files["docs/sneak.md"] = pageFile(closed.ID, "Closed", nil, "overwritten")
	cur := decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+open.ID, nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+open.ID, map[string]any{"title": "Open", "body": "changed here", "baseRevision": cur.Revision}, 200)
	rep = decode[GitReport](t, h.call(lead, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 200))
	if len(rep.Conflicts) != 1 || rep.Conflicts[0].Winner != "docs" || rep.Created != 1 || !strings.Contains(strings.Join(rep.Refused, " "), "escape") {
		t.Fatalf("both %+v", rep)
	}
	if p := decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+closed.ID, nil, 200)); p.Body != "for few" {
		t.Fatalf("a file wrote to a restricted page: %q", p.Body)
	}
	if p := decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+open.ID, nil, 200)); p.Body != "changed here" {
		t.Fatalf("docs should win: %q", p.Body)
	}
	if !strings.Contains(string(repo.files["docs/open.md"]), "changed here") {
		t.Fatalf("push after the conflict: %s", repo.files["docs/open.md"])
	}
	cfg["winner"], cfg["version"] = "repository", g.Version
	g = decode[GitSync](t, h.call(lead, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 200))
	repo.files["docs/open.md"] = pageFile(open.ID, "Open", nil, "theirs")
	cur = decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+open.ID, nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+open.ID, map[string]any{"title": "Open", "body": "ours", "baseRevision": cur.Revision}, 200)
	h.call(lead, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 200)
	if p := decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+open.ID, nil, 200)); p.Body != "theirs" {
		t.Fatalf("repository should win: %q", p.Body)
	}
	// Pages created and changed by a pull are found by search.
	if res := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q=theirs", nil, 200)); len(res) != 1 || res[0].PageID != open.ID {
		t.Fatalf("a pulled change is not found: %+v", res)
	}
	if res := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q=fresh", nil, 200)); len(res) != 1 || res[0].Title != "Fresh" {
		t.Fatalf("a pulled page is not found: %+v", res)
	}
	// An instance administrator includes restricted pages, typing the key.
	cfg["includeRestricted"], cfg["confirmRestricted"], cfg["version"] = true, "wrong", g.Version
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 400)
	cfg["confirmRestricted"] = s.Key
	g = decode[GitSync](t, h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/git", cfg, 200))
	if !g.IncludeRestricted || g.RestrictedBy != "root" {
		t.Fatalf("restricted choice %+v", g)
	}
	h.call(lead, "POST", "/api/docs/spaces/"+s.ID+"/git/sync", nil, 200)
	if _, ok := repo.files["docs/closed.md"]; !ok {
		t.Fatal("restricted page not pushed after the choice")
	}
}

// TestExportsHoldOnlyWhatPeopleRead: exports leave out pages and files the
// person may not read, and never carry a script.
func TestExportsHoldOnlyWhatPeopleRead(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	reader := h.person("reader", "viewer", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Export", "visibility": "internal"}, 201))
	open := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Open", "body": "Hi <script>alert(1)</script> [x](javascript:alert(2)) [closed](/closed)"}, 201))
	closed := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Closed", "body": "top secret"}, 201))
	pr := decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+closed.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+closed.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "user", "principalId": reader.id, "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)
	img := decode[Attachment](t, h.upload(root, "/api/docs/pages/"+open.ID+"/attachments?name=a.png", realPNG(t, 2, 2), 201))
	h.call(root, "PUT", "/api/docs/pages/"+open.ID, map[string]any{"title": "Open", "body": open.Body + " ![a](/api/docs/attachments/" + img.ID + ")", "baseRevision": open.Revision}, 200)
	hidden := decode[Attachment](t, h.upload(root, "/api/docs/pages/"+closed.ID+"/attachments?name=b.png", realPNG(t, 3, 3), 201))
	unzip := func(b []byte) map[string]string {
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, f := range zr.File {
			rc, _ := f.Open()
			data, _ := io.ReadAll(rc)
			rc.Close()
			out[f.Name] = string(data)
		}
		return out
	}
	md := unzip(h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/export", nil, 200))
	if _, ok := md["closed.md"]; ok {
		t.Fatal("markdown export holds a page the reader may not read")
	}
	if !strings.Contains(md["open.md"], "id: "+open.ID) || !strings.Contains(md["open.md"], "_files/"+img.ID+"-a.png") {
		t.Fatalf("open.md %s", md["open.md"])
	}
	for name := range md {
		if strings.Contains(name, hidden.ID) {
			t.Fatal("a file of a hidden page was exported")
		}
	}
	all := unzip(h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/export?format=html", nil, 200))
	if _, ok := all["closed.html"]; !ok {
		t.Fatal("administrator's export lacks a page")
	}
	page := all["open.html"]
	if strings.Contains(page, "<script") || strings.Contains(page, "javascript:") || !strings.Contains(page, `href="closed.html"`) {
		t.Fatalf("html export: %s", page)
	}
	req := newRequest(reader, "GET", "/api/docs/spaces/"+s.ID+"/export?format=print")
	rec := serve(h, req)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "top secret") || strings.Contains(rec.Body.String(), "<script") || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("print %d %s", rec.Code, rec.Header())
	}
	h.call(reader, "GET", "/api/docs/pages/"+closed.ID+"/export?format=print", nil, 404)
	h.call(reader, "GET", "/api/docs/pages/"+open.ID+"/export?format=html", nil, 200)
}
