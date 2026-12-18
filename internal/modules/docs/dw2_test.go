package docs

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// DW2: search, attachments and linking. Many of these are attack tests:
// each tries to learn about, reach or slow down something the caller
// should not.

// setDocs changes Docs settings from their current values.
func setDocs(h *harness, p person, change func(map[string]any)) {
	h.t.Helper()
	s := decode[Settings](h.t, h.call(p, "GET", "/api/docs/settings", nil, 200))
	in := map[string]any{
		"createRole": s.CreateRole, "defaultVisibility": s.DefaultVisibility, "maxPageKb": s.MaxPageKB, "maxImageMb": s.MaxImageMB,
		"maxPageImagesMb": s.MaxPageImagesMB, "maxSpaceImagesMb": s.MaxSpaceImagesMB, "autosaveSeconds": s.AutosaveSeconds,
		"searchLanguage": s.SearchLanguage, "tocMinHeadings": s.TocMinHeadings, "fileTypes": s.FileTypes, "maxFileMb": s.MaxFileMB,
		"svgImages": s.SvgImages, "optimiseImages": s.OptimiseImages, "maxImageWidth": s.MaxImageWidth,
		"scannerAddress": s.ScannerAddress, "scannerRequired": s.ScannerRequired, "unscannedDownload": s.UnscannedDownload, "version": s.Version,
	}
	change(in)
	h.call(p, "PUT", "/api/docs/settings", in, 200)
}

func newPage(h *harness, p person, space, parent, title, body string) Page {
	h.t.Helper()
	return decode[Page](h.t, h.call(p, "POST", "/api/docs/pages", map[string]any{"spaceId": space, "parentId": parent, "title": title, "body": body}, 201))
}

func TestLinkHelpers(t *testing.T) {
	// The same cases as the web's resolvePath.
	for _, c := range []struct{ from, link, want string }{
		{"a/b/c", "x", "a/b/x"},
		{"a/b/c", "./x", "a/b/c/x"},
		{"a/b/c", "../x", "a/x"},
		{"a/b/c", "/x/y", "x/y"},
		{"a", "x.md", "x"},
	} {
		if got, ok := resolveRel(c.from, c.link); !ok || got != c.want {
			t.Errorf("resolveRel(%q,%q) = %q %v, want %q", c.from, c.link, got, ok, c.want)
		}
	}
	if _, ok := resolveRel("a", "../../x"); ok {
		t.Error("climbed above the space")
	}
	body := "See [setup](../setup#install) and [b](beta \"title\"), ![pic](/api/docs/attachments/x), [web](https://example.com), [top](#heading),\n" +
		"[other](#docs/handbook/start), [space](#docs/handbook), `[code](not-a-link)`\n```\n[fenced](nope)\n```\n[dup](beta)"
	got := pageLinks(body)
	want := []string{"../setup#install", "beta", "#docs/handbook/start"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("pageLinks = %q, want %q", got, want)
	}
	if lastSegment("../setup#install") != "setup" || lastSegment("#docs/handbook/a%20b/start?h=x") != "start" || lastSegment("..") != "" {
		t.Error("lastSegment")
	}
	// Linear: a page made of link openings is read quickly and its links
	// capped.
	start := time.Now()
	many := pageLinks(strings.Repeat("[a](x", 200000) + strings.Repeat("[b](p", 1) + "\n" + strings.Repeat("](", 300000))

	if time.Since(start) > 2*time.Second || len(many) > maxLinksPerPage {
		t.Fatalf("pageLinks took %v for %d links", time.Since(start), len(many))
	}
	links := strings.Builder{}
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&links, "[l](p%d) ", i)
	}
	if n := len(pageLinks(links.String())); n != maxLinksPerPage {
		t.Fatalf("kept %d links", n)
	}
	if tags, err := cleanTags([]string{" On Call ", "on-call", "DNS", ""}); err != nil || strings.Join(tags, ",") != "dns,on-call" {
		t.Fatalf("cleanTags %v %v", tags, err)
	}
	if _, err := cleanTags([]string{"<script>"}); err == nil {
		t.Error("a tag with markup")
	}
}

// TestSearchRanksAndFilters: title matches rank above text matches, tags
// filter, the search language stems words, and a page cannot fake the
// marks around matched words.
func TestSearchRanksAndFilters(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	inText := newPage(h, root, s.ID, "", "Weekly Notes", "We talked about the firewall and other things.")
	inTitle := newPage(h, root, s.ID, "", "Firewall Rules", "Inbound and outbound.")
	faker := newPage(h, root, s.ID, "", "Faker", "firewall \u0002fake\u0003 marks")
	got := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q=firewall", nil, 200))
	if len(got) != 3 || got[0].PageID != inTitle.ID {
		t.Fatalf("ranking %+v", got)
	}
	for _, r := range got {
		if r.PageID == inText.ID && !strings.Contains(r.Snippet, "\u0002firewall\u0003") {
			t.Fatalf("snippet %q", r.Snippet)
		}
		if r.PageID == faker.ID && strings.Contains(r.Snippet, "\u0002fake") {
			t.Fatalf("a page faked a match: %q", r.Snippet)
		}
	}
	h.call(root, "PUT", "/api/docs/pages/"+inText.ID+"/properties", map[string]any{"tags": []string{"Network", "weekly"}}, 200)
	if got := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q=firewall&tags=network", nil, 200)); len(got) != 1 || got[0].PageID != inText.ID {
		t.Fatalf("tag filter %+v", got)
	}
	if got := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?tags=network,weekly", nil, 200)); len(got) != 1 {
		t.Fatalf("tags alone %+v", got)
	}
	// Stemming once the language is English: "rules" finds "rule".
	newPage(h, root, s.ID, "", "Naming", "Every rule has an owner.")
	if got := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q=owners", nil, 200)); len(got) != 0 {
		t.Fatalf("simple stemmed %+v", got)
	}
	setDocs(h, root, func(m map[string]any) { m["searchLanguage"] = "english" })
	if got := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q=owners", nil, 200)); len(got) != 1 {
		t.Fatalf("english did not stem %+v", got)
	}
	h.call(root, "GET", "/api/docs/search?q=x", nil, 400)
	h.call(root, "GET", "/api/docs/search?tags=%3Cb%3E", nil, 400)
	// Odd queries are words, never syntax errors.
	for _, q := range []string{"a%26%7C!(", "%22unclosed", "-or-", "%5C%5C"} {
		h.call(root, "GET", "/api/docs/search?q="+q, nil, 200)
	}
}

// TestSearchHidesWhatYouCannotRead: pages hidden by a deny are not found,
// do not count in tags, and many hidden matches neither hide the readable
// ones nor slow the search down.
func TestSearchHidesWhatYouCannotRead(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	reader := h.person("reader", "viewer", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Mixed", "visibility": "internal"}, 201))
	secret := newPage(h, root, s.ID, "", "Secret Plan", "zebra crossing")
	h.call(root, "PUT", "/api/docs/pages/"+secret.ID+"/properties", map[string]any{"tags": []string{"hidden-tag"}}, 200)
	putRules(h, root, "/api/docs/pages/"+secret.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": reader.id, "access": "deny"}}, 200)
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,slug,title,body) SELECT gen_random_uuid(),1,$1,$2,'h'||g,'Hidden '||g,'zebra hidden' FROM generate_series(1,3000) g`, s.ID, secret.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := indexPages(h.ctx, h.m.DB, `q.search IS NULL`); err != nil {
		t.Fatal(err)
	}
	open := newPage(h, root, s.ID, "", "Open", "zebra in the open")
	start := time.Now()
	got := decode[[]SearchResult](t, h.call(reader, "GET", "/api/docs/search?q=zebra", nil, 200))
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("search took %v", took)
	}
	if len(got) != 1 || got[0].PageID != open.ID {
		t.Fatalf("reader found %d pages: %+v", len(got), got[:min(len(got), 2)])
	}
	if got := decode[[]SearchResult](t, h.call(reader, "GET", "/api/docs/search?tags=hidden-tag", nil, 200)); len(got) != 0 {
		t.Fatalf("a hidden page's tag found %+v", got)
	}
	if tags := decode[[]TagCount](t, h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/tags", nil, 200)); len(tags) != 0 {
		t.Fatalf("hidden tags listed %+v", tags)
	}
	if tags := decode[[]TagCount](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/tags", nil, 200)); len(tags) != 1 || tags[0].Count != 1 {
		t.Fatalf("admin tags %+v", tags)
	}
}

// TestRecentSearchesArePrivate: each person sees only their own recent
// searches, the newest ten, and can clear them.
func TestRecentSearchesArePrivate(t *testing.T) {
	h := newHarness(t)
	ann := h.person("ann", "viewer", "1")
	bob := h.person("bob", "viewer", "1")
	other := h.person("other", "admin", "2")
	for i := 0; i < 12; i++ {
		h.call(ann, "GET", fmt.Sprintf("/api/docs/search?q=query%d&record=1", i), nil, 200)
	}
	h.call(ann, "GET", "/api/docs/search?q=not+kept", nil, 200)
	mine := decode[[]RecentSearch](t, h.call(ann, "GET", "/api/docs/recent-searches", nil, 200))
	if len(mine) != maxRecent || mine[0].Query != "query11" {
		t.Fatalf("ann's recent %+v", mine)
	}
	if got := decode[[]RecentSearch](t, h.call(bob, "GET", "/api/docs/recent-searches", nil, 200)); len(got) != 0 {
		t.Fatalf("bob sees %+v", got)
	}
	if got := decode[[]RecentSearch](t, h.call(other, "GET", "/api/docs/recent-searches", nil, 200)); len(got) != 0 {
		t.Fatalf("another tenant sees %+v", got)
	}
	h.call(ann, "DELETE", "/api/docs/recent-searches", nil, 204)
	if got := decode[[]RecentSearch](t, h.call(ann, "GET", "/api/docs/recent-searches", nil, 200)); len(got) != 0 {
		t.Fatalf("not cleared %+v", got)
	}
}

// TestBacklinksAndBrokenLinks: links are found from where pages are now,
// across renames and spaces; and a hidden page neither shows as a backlink
// nor shows as existing in the broken-link check.
func TestBacklinksAndBrokenLinks(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	reader := h.person("reader", "viewer", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Handbook", "visibility": "internal"}, 201))
	o := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Other", "visibility": "internal"}, 201))
	target := newPage(h, root, s.ID, "", "Setup", "How to set up.")
	from := newPage(h, root, s.ID, "", "Guide", "Start with [setup](setup) then [gone](missing-page).")
	newPage(h, root, o.ID, "", "Elsewhere", "See [setup](#docs/"+s.Key+"/setup).")
	hidden := newPage(h, root, s.ID, "", "Hidden", "Also links [setup](setup) and [secret](hidden/inner).")
	newPage(h, root, s.ID, hidden.ID, "Inner", "")
	putRules(h, root, "/api/docs/pages/"+hidden.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": reader.id, "access": "deny"}}, 200)
	back := decode[[]LinkedPage](t, h.call(root, "GET", "/api/docs/pages/"+target.ID+"/backlinks", nil, 200))
	if len(back) != 3 {
		t.Fatalf("admin backlinks %+v", back)
	}
	back = decode[[]LinkedPage](t, h.call(reader, "GET", "/api/docs/pages/"+target.ID+"/backlinks", nil, 200))
	if len(back) != 2 || back[0].Title != "Elsewhere" || back[1].PageID != from.ID {
		t.Fatalf("reader backlinks %+v", back)
	}
	// A rename keeps the old address, and links through it still count.
	h.call(root, "PUT", "/api/docs/pages/"+target.ID, map[string]any{"title": "Setup", "slug": "getting-started", "body": "How to set up.", "baseRevision": 1}, 200)
	if back := decode[[]LinkedPage](t, h.call(reader, "GET", "/api/docs/pages/"+target.ID+"/backlinks", nil, 200)); len(back) != 2 {
		t.Fatalf("after rename %+v", back)
	}
	broken := decode[[]BrokenLink](t, h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/links", nil, 200))
	if len(broken) != 1 || broken[0].Href != "missing-page" {
		t.Fatalf("reader broken links %+v", broken)
	}
	// A link the reader sees to a page hidden from them reads as broken to
	// them, the same as a missing page.
	h.call(root, "PUT", "/api/docs/pages/"+from.ID, map[string]any{"title": "Guide", "body": "[x](missing-page) [y](hidden/inner)", "baseRevision": 1}, 200)
	broken = decode[[]BrokenLink](t, h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/links", nil, 200))
	if len(broken) != 2 {
		t.Fatalf("reader broken links %+v", broken)
	}
	if adminBroken := decode[[]BrokenLink](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/links", nil, 200)); len(adminBroken) != 1 {
		t.Fatalf("admin broken links %+v", adminBroken)
	}
	h.call(reader, "GET", "/api/docs/pages/"+hidden.ID+"/backlinks", nil, 404)
	outsider := h.person("outsider", "admin", "2")
	h.call(outsider, "GET", "/api/docs/pages/"+target.ID+"/backlinks", nil, 404)
	h.call(outsider, "GET", "/api/docs/spaces/"+s.ID+"/links", nil, 404)
}

// TestAliases: an alias leads to its page; it cannot take an address that
// already leads somewhere for its author; moves do not take an alias over.
// (Hidden pages: TestAliasesIgnoreHiddenPages.)
func TestAliases(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	editor := h.person("editor", "viewer", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Wiki"}, 201))
	putRules(h, root, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": editor.id, "access": "edit"}}, 200)
	page := newPage(h, root, s.ID, "", "Runbook", "")
	secret := newPage(h, root, s.ID, "", "Secret", "")
	putRules(h, root, "/api/docs/pages/"+secret.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": editor.id, "access": "deny"}}, 200)
	h.call(editor, "POST", "/api/docs/pages/"+page.ID+"/aliases", map[string]any{"path": "KB/Run Book"}, 400)
	h.call(editor, "POST", "/api/docs/pages/"+page.ID+"/aliases", map[string]any{"path": "kb/run-book"}, 201)
	if r := decode[Resolved](t, h.call(editor, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=kb/run-book", nil, 200)); r.PageID != page.ID {
		t.Fatalf("alias leads to %+v", r)
	}
	h.call(editor, "POST", "/api/docs/pages/"+page.ID+"/aliases", map[string]any{"path": "runbook"}, 409)
	_ = secret
	other := newPage(h, root, s.ID, "", "Other", "")
	h.call(editor, "POST", "/api/docs/pages/"+other.ID+"/aliases", map[string]any{"path": "kb/run-book"}, 409)
	// Renaming a page away from a path keeps that path as an old address,
	// but never over an alias.
	h.call(root, "PUT", "/api/docs/pages/"+other.ID, map[string]any{"title": "Other", "slug": "kb", "body": "", "baseRevision": 1}, 200)
	if r := decode[Resolved](t, h.call(editor, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=kb/run-book", nil, 200)); r.PageID != page.ID {
		t.Fatalf("alias taken over: %+v", r)
	}
	if got := decode[[]Alias](t, h.call(editor, "GET", "/api/docs/pages/"+page.ID+"/aliases", nil, 200)); len(got) != 1 {
		t.Fatalf("aliases %+v", got)
	}
	viewer := h.person("viewer", "viewer", "1")
	h.call(viewer, "POST", "/api/docs/pages/"+page.ID+"/aliases", map[string]any{"path": "x"}, 404)
	h.call(editor, "DELETE", "/api/docs/pages/"+page.ID+"/aliases?path=kb/run-book", nil, 204)
	h.call(editor, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=kb/run-book", nil, 404)
}

// TestProperties: tags, owner and review-by date are checked; only people
// who may edit set them; the owner is a person of the tenant.
func TestProperties(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	viewer := h.person("viewer", "viewer", "1")
	foreign := h.person("foreign", "admin", "2")
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO tenant_members(tenant_id,user_id) VALUES(2,$1)`, foreign.id); err != nil {
		t.Fatal(err)
	}
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Props", "visibility": "internal"}, 201))
	p := newPage(h, root, s.ID, "", "Page", "")
	got := decode[Page](t, h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/properties", map[string]any{"tags": []string{"DNS", "on call"}, "ownerId": root.id, "reviewBy": "2027-03-01"}, 200))
	if strings.Join(got.Tags, ",") != "dns,on-call" || got.OwnerName != "root" || got.ReviewBy != "2027-03-01" {
		t.Fatalf("properties %+v", got)
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf("t%d", i)
	}
	h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/properties", map[string]any{"tags": many}, 400)
	h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/properties", map[string]any{"ownerId": foreign.id}, 400)
	h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/properties", map[string]any{"reviewBy": "tomorrow"}, 400)
	h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/properties", map[string]any{"reviewBy": "1999-12-31"}, 400)
	h.call(viewer, "PUT", "/api/docs/pages/"+p.ID+"/properties", map[string]any{"tags": []string{"x"}}, 403)
	h.call(foreign, "PUT", "/api/docs/pages/"+p.ID+"/properties", map[string]any{"tags": []string{"x"}}, 404)
	h.call(root, "DELETE", "/api/docs/pages/"+p.ID, map[string]any{}, 200)
	h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/properties", map[string]any{"tags": []string{"x"}}, 409)
}

// fakeScanner is a clamd that finds the EICAR test string, or closes the
// connection when broken.
func fakeScanner(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				cmd, _ := r.ReadString(0)
				if cmd != "zINSTREAM\x00" {
					return
				}
				var data []byte
				size := make([]byte, 4)
				for {
					if _, err := io.ReadFull(r, size); err != nil {
						return
					}
					n := binary.BigEndian.Uint32(size)
					if n == 0 {
						break
					}
					part := make([]byte, n)
					if _, err := io.ReadFull(r, part); err != nil {
						return
					}
					data = append(data, part...)
				}
				if bytes.Contains(data, []byte("EICAR-STANDARD-ANTIVIRUS-TEST-FILE")) {
					c.Write([]byte("stream: Eicar-Test-Signature FOUND\x00"))
				} else {
					c.Write([]byte("stream: OK\x00"))
				}
			}(c)
		}
	}()
	return l.Addr().String()
}

// TestFilesAndScanner: files are accepted only for the types settings list
// and only when their bytes match; they are always downloads; SVG is
// cleaned of anything active; the malware scanner refuses what it finds
// and, when required, uploads wait for it.
func TestFilesAndScanner(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Files"}, 201))
	p := newPage(h, root, s.ID, "", "Files", "")
	up := "/api/docs/pages/" + p.ID + "/attachments?name="
	pdf := decode[Attachment](t, h.call(root, "POST", up+"report.pdf", []byte("%PDF-1.7\n..."), 201))
	if pdf.Kind != "file" {
		t.Fatalf("pdf %+v", pdf)
	}
	h.call(root, "POST", up+"fake.pdf", []byte("MZ\x90\x00 an executable"), 415)
	h.call(root, "POST", up+"page.html", []byte("<script>alert(1)</script>"), 415)
	h.call(root, "POST", up+"tool.exe", []byte("MZ\x90\x00"), 415)
	h.call(root, "POST", up+"notes.yaml", []byte("a: 1"), 415)
	rec := rawCall(h, root, "GET", pdf.URL, nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("file served as %d %v", rec.Code, rec.Header())
	}
	evil := `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY x "boom">]><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" onload="alert(1)" width="10">
<script>alert(2)</script><foreignObject><div xmlns="http://www.w3.org/1999/xhtml">hi</div></foreignObject>
<a xlink:href="javascript:alert(3)"><rect width="5" height="5" style="fill:url(https://tracker.example/x)"/></a>
<use href="https://elsewhere.example/a.svg#x"/><circle r="2" fill="url(#g)"/><style>@import url(https://x.example/a.css);</style></svg>`
	h.call(root, "POST", up+"evil.svg", []byte(evil), 415)
	evil = strings.Replace(evil, "<style>@import url(https://x.example/a.css);</style>", "<style>.a{fill:red}</style>", 1)
	svg := decode[Attachment](t, h.call(root, "POST", up+"drawing.svg", []byte(evil), 201))
	rec = rawCall(h, root, "GET", svg.URL, nil)
	served := rec.Body.String()
	for _, bad := range []string{"onload", "<script", "alert", "foreignObject", "tracker.example", "elsewhere.example", "DOCTYPE", "ENTITY"} {
		if strings.Contains(served, bad) {
			t.Fatalf("SVG kept %q: %s", bad, served)
		}
	}
	if !strings.Contains(served, `fill="url(#g)"`) || rec.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("SVG served %v %s", rec.Header(), served)
	}
	deep := "<svg xmlns=\"http://www.w3.org/2000/svg\">" + strings.Repeat("<g>", 100) + strings.Repeat("</g>", 100) + "</svg>"
	h.call(root, "POST", up+"deep.svg", []byte(deep), 415)
	setDocs(h, root, func(m map[string]any) { m["svgImages"] = false })
	h.call(root, "POST", up+"drawing.svg", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"/>"), 415)

	addr := fakeScanner(t)
	setDocs(h, root, func(m map[string]any) { m["scannerAddress"] = addr })
	eicar := []byte(`X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`)
	h.call(root, "POST", up+"eicar.txt", eicar, 422)
	if a := decode[Attachment](t, h.call(root, "POST", up+"clean.txt", []byte("all good"), 201)); a.Scan != "clean" {
		t.Fatalf("scan %+v", a)
	}
	// A scanner that cannot be reached: required refuses, otherwise the
	// upload is kept and marked.
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := dead.Addr().String()
	dead.Close()
	setDocs(h, root, func(m map[string]any) { m["scannerAddress"] = deadAddr })
	h.call(root, "POST", up+"clean.txt", []byte("all good"), 503)
	setDocs(h, root, func(m map[string]any) { m["scannerRequired"] = false })
	if a := decode[Attachment](t, h.call(root, "POST", up+"clean.txt", []byte("all good"), 201)); a.Scan != "unscanned" {
		t.Fatalf("scan %+v", a)
	}
	setDocs(h, root, func(m map[string]any) { m["scannerRequired"] = true })
	for _, bad := range []string{"http://scanner:3310", "scanner", "scanner:99999", "a b:1", "169.254.169.254:3310", "[fd00:ec2::254]:3310", "[::ffff:169.254.169.254]:3310"} {
		cur := decode[Settings](t, h.call(root, "GET", "/api/docs/settings", nil, 200))
		in := map[string]any{"createRole": cur.CreateRole, "defaultVisibility": cur.DefaultVisibility, "maxPageKb": cur.MaxPageKB, "maxImageMb": cur.MaxImageMB, "maxPageImagesMb": cur.MaxPageImagesMB, "maxSpaceImagesMb": cur.MaxSpaceImagesMB, "autosaveSeconds": cur.AutosaveSeconds, "searchLanguage": "simple", "tocMinHeadings": 3, "fileTypes": []string{"pdf"}, "maxFileMb": 25, "maxImageWidth": 2400, "scannerAddress": bad, "version": cur.Version}
		h.call(root, "PUT", "/api/docs/settings", in, 400)
	}
	cur := decode[Settings](t, h.call(root, "GET", "/api/docs/settings", nil, 200))
	h.call(root, "PUT", "/api/docs/settings", map[string]any{"createRole": "operator", "defaultVisibility": "restricted", "maxPageKb": 1024, "maxImageMb": 5, "maxPageImagesMb": 50, "maxSpaceImagesMb": 1024, "autosaveSeconds": 5, "searchLanguage": "klingon", "tocMinHeadings": 3, "fileTypes": []string{"pdf"}, "maxFileMb": 25, "maxImageWidth": 2400, "version": cur.Version}, 400)
	h.call(root, "PUT", "/api/docs/settings", map[string]any{"createRole": "operator", "defaultVisibility": "restricted", "maxPageKb": 1024, "maxImageMb": 5, "maxPageImagesMb": 50, "maxSpaceImagesMb": 1024, "autosaveSeconds": 5, "searchLanguage": "simple", "tocMinHeadings": 3, "fileTypes": []string{"exe"}, "maxFileMb": 25, "maxImageWidth": 2400, "version": cur.Version}, 400)
	// Files of a page are listed only to people who may read it.
	reader := h.person("reader", "viewer", "1")
	h.call(reader, "GET", "/api/docs/pages/"+p.ID+"/attachments", nil, 404)
	h.call(reader, "GET", pdf.URL, nil, 404)
	if list := decode[[]Attachment](t, h.call(root, "GET", "/api/docs/pages/"+p.ID+"/attachments", nil, 200)); len(list) < 3 {
		t.Fatalf("list %+v", list)
	}
}

func realPNG(t *testing.T, w, hgt int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, hgt))
	for y := 0; y < hgt; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{uint8(x), uint8(y), 99, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestImagesOptimisedAndShared: a wide image is shown as a smaller copy,
// the original stays available, and the same bytes are stored once.
func TestImagesOptimisedAndShared(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Pics"}, 201))
	p := newPage(h, root, s.ID, "", "Pics", "")
	q := newPage(h, root, s.ID, "", "Again", "")
	wide := realPNG(t, 3000, 40)
	a := decode[Attachment](t, h.call(root, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=wide.png", wide, 201))
	if !a.Optimised || a.Width != 3000 {
		t.Fatalf("attachment %+v", a)
	}
	shown := rawCall(h, root, "GET", a.URL, nil)
	cfg, err := png.DecodeConfig(bytes.NewReader(shown.Body.Bytes()))
	if err != nil || cfg.Width != 2400 {
		t.Fatalf("shown copy %+v %v", cfg, err)
	}
	orig := rawCall(h, root, "GET", a.URL+"?original=1", nil)
	if !bytes.Equal(orig.Body.Bytes(), wide) {
		t.Fatal("original changed")
	}
	h.call(root, "POST", "/api/docs/pages/"+q.ID+"/attachments?name=same.png", wide, 201)
	var blobs int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_blobs`).Scan(&blobs)
	if blobs != 2 {
		t.Fatalf("%d blobs for one image and its copy", blobs)
	}
	small := realPNG(t, 20, 20)
	if b := decode[Attachment](t, h.call(root, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=small.png", small, 201)); b.Optimised {
		t.Fatalf("small image copied %+v", b)
	}
}

func TestJPEGOrientation(t *testing.T) {
	// A JPEG with an EXIF orientation of 6 (turned a quarter).
	exif := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	seg := append([]byte{0xff, 0xe1, 0, byte(len(exif) + 2)}, exif...)
	data := append(append([]byte{0xff, 0xd8}, seg...), 0xff, 0xda)
	if o := jpegOrientation(data); o != 6 {
		t.Fatalf("orientation %d", o)
	}
	if o := jpegOrientation([]byte{0xff, 0xd8, 0xff, 0xe1, 0xff, 0xff}); o != 1 {
		t.Fatalf("truncated %d", o)
	}
	// A scaled copy keeps the orientation as its only metadata.
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	var enc bytes.Buffer
	if err := png.Encode(&enc, img); err != nil {
		t.Fatal(err)
	}
	turned := withOrientation("image/png", enc.Bytes(), 6)
	if clean := stripMetadata("image/png", turned); !bytes.Equal(clean, turned) {
		t.Fatal("orientation dropped from a PNG")
	}
}

func TestPlainSnippets(t *testing.T) {
	got := plainText("## Schedule | Target | --- | see [\u0002Backups\u0003](../backups) and **bold** `code` [cut](net")
	want := "Schedule Target see \u0002Backups\u0003 and bold code cut"
	if got != want {
		t.Fatalf("plainText = %q, want %q", got, want)
	}
}
