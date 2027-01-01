package docs

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests come from the security review of DW1: each one failed
// before its fix.

func putRules(h *harness, p person, url string, rules []map[string]string, want int) {
	h.t.Helper()
	cur := decode[Rules](h.t, h.call(p, "GET", url, nil, 200))
	h.call(p, "PUT", url, map[string]any{"fingerprint": cur.Fingerprint, "rules": rules}, want)
}

func rawCall(h *harness, p person, method, path string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("X-Test-User", p.id)
	req.Header.Set("X-Test-Name", p.name)
	req.Header.Set("X-Test-Role", p.role)
	req.Header.Set("X-Test-Tenant", p.tenant)
	return serve(h, req)
}

// TestDeepTreeIsLinear: deciding rights and paths over a very deep tree
// (made directly in the database, past the depth limit) takes time in
// proportion to its size, not its depth cubed; and new pages, moves and
// restores keep within the depth limit.
func TestDeepTreeIsLinear(t *testing.T) {
	h := newHarness(t)
	owner := h.person("owner", "operator", "1")
	reader := h.person("reader", "viewer", "1")
	s := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Deep"}, 201))
	putRules(h, owner, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": reader.id, "access": "view"}}, 200)
	parent, top := "", ""
	// In one transaction: a commit for each page takes minutes on a slow disk.
	tx, err := h.m.DB.Begin(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	for i := 0; i < 2000; i++ {
		var id string
		var p any
		if parent != "" {
			p = parent
		}
		if err := tx.QueryRow(h.ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,slug,title) VALUES(gen_random_uuid(),1,$1,$2,'p','p') RETURNING id::text`, s.ID, p).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if top == "" {
			top = id
		}
		parent = id
	}
	if err = tx.Commit(h.ctx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	tree := decode[[]TreeNode](t, h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/tree", nil, 200))
	h.call(reader, "GET", "/api/docs/spaces", nil, 200)
	h.call(reader, "GET", "/api/docs/pages/"+parent, nil, 200)
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("a 2000-deep tree took %v", took)
	}
	if len(tree) != 2000 {
		t.Fatalf("tree has %d pages", len(tree))
	}
	// The depth limit: 20 pages from the top.
	s2 := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Limit"}, 201))
	chain := []Page{}
	under := ""
	for i := 0; i < maxDepth; i++ {
		p := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s2.ID, "parentId": under, "title": fmt.Sprintf("Level %d", i+1)}, 201))
		chain = append(chain, p)
		under = p.ID
	}
	h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s2.ID, "parentId": under, "title": "Too Deep"}, 400)
	side := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s2.ID, "title": "Side"}, 201))
	sideChild := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s2.ID, "parentId": side.ID, "title": "Side Child"}, 201))
	// Side with its child under level 19 would end at level 21.
	h.call(owner, "POST", "/api/docs/pages/"+side.ID+"/move", map[string]any{"parentId": chain[maxDepth-2].ID}, 400)
	h.call(owner, "POST", "/api/docs/pages/"+side.ID+"/move", map[string]any{"parentId": chain[maxDepth-3].ID}, 200)
	// A deleted page cannot come back under a page at level 20.
	h.call(owner, "DELETE", "/api/docs/pages/"+chain[maxDepth-1].ID, nil, 200)
	h.call(owner, "POST", "/api/docs/pages/"+chain[maxDepth-1].ID+"/restore", map[string]any{"parentId": sideChild.ID}, 400)
	h.call(owner, "POST", "/api/docs/pages/"+chain[maxDepth-1].ID+"/restore", nil, 200)
}

// TestMoveCannotTakeOverRights: an editor of a page who administers
// another page may not move the first under the second to take over its
// rights and lift a deny its owner set.
func TestMoveCannotTakeOverRights(t *testing.T) {
	h := newHarness(t)
	owner := h.person("owner", "operator", "1")
	ed := h.person("ed", "viewer", "1")
	victim := h.person("victim", "viewer", "1")
	s := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Esc", "visibility": "internal"}, 201))
	putRules(h, owner, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": ed.id, "access": "edit"}}, 200)
	q := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Team Q"}, 201))
	c := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Hidden C", "body": "secret"}, 201))
	plain := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Plain"}, 201))
	putRules(h, owner, "/api/docs/pages/"+q.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": ed.id, "access": "admin"}}, 200)
	putRules(h, owner, "/api/docs/pages/"+c.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": victim.id, "access": "deny"}}, 200)
	h.call(ed, "POST", "/api/docs/pages/"+c.ID+"/move", map[string]any{"parentId": q.ID, "position": 0}, 403)
	h.call(ed, "GET", "/api/docs/pages/"+c.ID+"/permissions", nil, 403)
	h.call(victim, "GET", "/api/docs/pages/"+c.ID, nil, 404)
	// A move that changes no one's rights needs only Edit.
	h.call(ed, "POST", "/api/docs/pages/"+c.ID+"/move", map[string]any{"parentId": plain.ID, "position": 0}, 200)
	// The space's administrator may make the move: they gain nothing.
	h.call(owner, "POST", "/api/docs/pages/"+c.ID+"/move", map[string]any{"parentId": q.ID, "position": 0}, 200)
	h.call(victim, "GET", "/api/docs/pages/"+c.ID, nil, 404)
	// Moving another page under Q would make ed its administrator.
	other := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Other"}, 201))
	h.call(ed, "POST", "/api/docs/pages/"+other.ID+"/move", map[string]any{"parentId": q.ID}, 403)
}

// TestMovesDoNotMakeCycles: two moves at once, each page under the other,
// leave no loop; one of them is refused.
func TestMovesDoNotMakeCycles(t *testing.T) {
	h := newHarness(t)
	owner := h.person("owner", "operator", "1")
	s := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Cyc"}, 201))
	for attempt := 0; attempt < 30; attempt++ {
		a := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": fmt.Sprintf("A%d", attempt)}, 201))
		b := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": fmt.Sprintf("B%d", attempt)}, 201))
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, pair := range [][2]string{{a.ID, b.ID}, {b.ID, a.ID}} {
			wg.Add(1)
			go func(i int, pair [2]string) {
				defer wg.Done()
				body, _ := json.Marshal(map[string]any{"parentId": pair[1], "position": 0})
				codes[i] = rawCall(h, owner, "POST", "/api/docs/pages/"+pair[0]+"/move", body).Code
			}(i, pair)
		}
		wg.Wait()
		if codes[0] == 200 && codes[1] == 200 {
			t.Fatalf("attempt %d: both moves succeeded, making a loop", attempt)
		}
		var loops int
		if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_pages x JOIN docs_pages y ON x.parent_id=y.id AND y.parent_id=x.id`).Scan(&loops); err != nil || loops != 0 {
			t.Fatalf("attempt %d: %d pages in a loop (%v)", attempt, loops, err)
		}
	}
	// A page under one being deleted at the same time is not left live
	// under a page in the trash.
	for attempt := 0; attempt < 20; attempt++ {
		p := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": fmt.Sprintf("P%d", attempt)}, 201))
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			body, _ := json.Marshal(map[string]any{"spaceId": s.ID, "parentId": p.ID, "title": "Child"})
			rawCall(h, owner, "POST", "/api/docs/pages", body)
		}()
		go func() {
			defer wg.Done()
			rawCall(h, owner, "DELETE", "/api/docs/pages/"+p.ID, nil)
		}()
		wg.Wait()
		var orphans int
		if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_pages c JOIN docs_pages p ON c.parent_id=p.id WHERE c.deleted_at IS NULL AND p.deleted_at IS NOT NULL`).Scan(&orphans); err != nil || orphans != 0 {
			t.Fatalf("attempt %d: %d live pages under pages in the trash (%v)", attempt, orphans, err)
		}
	}
}

// TestRestoreKeepsTheParentsDeny: a page whose parent is in the trash does
// not come back at the top, out of its parent's deny. It returns with its
// parents, or at a place an administrator chooses.
func TestRestoreKeepsTheParentsDeny(t *testing.T) {
	h := newHarness(t)
	owner := h.person("owner", "operator", "1")
	ed := h.person("ed", "viewer", "1")
	r := h.person("r", "viewer", "1")
	s := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Res", "visibility": "internal"}, 201))
	putRules(h, owner, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": ed.id, "access": "edit"}}, 200)
	p := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "HR"}, 201))
	c := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "parentId": p.ID, "title": "Salaries", "body": "x"}, 201))
	putRules(h, owner, "/api/docs/pages/"+p.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": r.id, "access": "deny"}}, 200)
	h.call(r, "GET", "/api/docs/pages/"+c.ID, nil, 404)
	h.call(owner, "DELETE", "/api/docs/pages/"+c.ID, nil, 200)
	h.call(owner, "DELETE", "/api/docs/pages/"+p.ID, nil, 200)
	refused := decode[map[string]string](t, h.call(owner, "POST", "/api/docs/pages/"+c.ID+"/restore", nil, 409))
	if refused["code"] != "parent_in_trash" {
		t.Fatalf("restore answered %+v", refused)
	}
	trash := decode[Trash](t, h.call(owner, "GET", "/api/docs/trash", nil, 200))
	for _, item := range trash.Pages {
		if item.PageID == c.ID && !item.ParentInTrash {
			t.Fatalf("trash item %+v", item)
		}
	}
	// An editor may not choose a new place that leaves the deny behind.
	h.call(ed, "POST", "/api/docs/pages/"+c.ID+"/restore", map[string]any{"parentId": ""}, 403)
	// With its parents, it comes back under the deny.
	h.call(ed, "POST", "/api/docs/pages/"+c.ID+"/restore", map[string]any{"withParents": true}, 200)
	h.call(r, "GET", "/api/docs/pages/"+c.ID, nil, 404)
	h.call(r, "GET", "/api/docs/pages/"+p.ID, nil, 404)
	// An administrator may choose the top: a choice made knowingly.
	h.call(owner, "DELETE", "/api/docs/pages/"+c.ID, nil, 200)
	h.call(owner, "DELETE", "/api/docs/pages/"+p.ID, nil, 200)
	h.call(owner, "POST", "/api/docs/pages/"+c.ID+"/restore", map[string]any{"parentId": ""}, 200)
	h.call(r, "GET", "/api/docs/pages/"+c.ID, nil, 200)
}

// TestNothingHiddenShows: a space in the trash looks like no space to
// people who may not see it; a page below hidden pages shows no hidden
// slug; refusals do not tell of hidden pages; and the trash lists exactly
// what the caller may restore.
func TestNothingHiddenShows(t *testing.T) {
	h := newHarness(t)
	owner := h.person("owner", "operator", "1")
	out := h.person("out", "viewer", "1")
	ed := h.person("ed", "viewer", "1")
	gone := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Acquisition Target X"}, 201))
	h.call(owner, "DELETE", "/api/docs/spaces/"+gone.ID, map[string]any{"version": gone.Version}, 200)
	a := rawCall(h, out, "DELETE", "/api/docs/spaces/"+gone.Key, []byte(`{"version":1}`))
	b := rawCall(h, out, "DELETE", "/api/docs/spaces/no-such-space", []byte(`{"version":1}`))
	if a.Code != 404 || a.Code != b.Code {
		t.Fatalf("deleted space: %d %s; missing space: %d %s", a.Code, a.Body, b.Code, b.Body)
	}
	if strings.Contains(a.Body.String(), "trash") {
		t.Fatalf("deleted space answer tells of the trash: %s", a.Body)
	}
	s := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "PL"}, 201))
	p := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Layoffs March"}, 201))
	c := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "parentId": p.ID, "title": "FAQ"}, 201))
	putRules(h, owner, "/api/docs/pages/"+c.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": out.id, "access": "view"}}, 200)
	got := decode[Page](t, h.call(out, "GET", "/api/docs/pages/"+c.ID, nil, 200))
	if strings.Contains(got.Path, "layoffs") || len(got.Breadcrumbs) != 0 {
		t.Fatalf("outsider sees path %q, breadcrumbs %+v", got.Path, got.Breadcrumbs)
	}
	tree := decode[[]TreeNode](t, h.call(out, "GET", "/api/docs/spaces/"+s.ID+"/tree", nil, 200))
	if len(tree) != 1 || strings.Contains(tree[0].Path, "layoffs") {
		t.Fatalf("outsider tree %+v", tree)
	}
	res := decode[Resolved](t, h.call(out, "GET", "/api/docs/spaces/"+s.Key+"/resolve?path="+got.Path, nil, 200))
	if res.PageID != c.ID {
		t.Fatalf("resolve %+v", res)
	}
	if owned := decode[Page](t, h.call(owner, "GET", "/api/docs/pages/"+c.ID, nil, 200)); owned.Path != "layoffs-march/faq" {
		t.Fatalf("owner path %q", owned.Path)
	}
	// ed edits the space, but a page under P is denied to ed.
	putRules(h, owner, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": ed.id, "access": "edit"}}, 200)
	putRules(h, owner, "/api/docs/pages/"+c.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": ed.id, "access": "deny"}}, 200)
	refusal := rawCall(h, ed, "DELETE", "/api/docs/pages/"+p.ID, nil)
	if refusal.Code != 403 || strings.Contains(refusal.Body.String(), "A page under this one") {
		t.Fatalf("delete refusal: %d %s", refusal.Code, refusal.Body)
	}
	h.call(owner, "DELETE", "/api/docs/pages/"+p.ID, nil, 200)
	trash := decode[Trash](t, h.call(ed, "GET", "/api/docs/trash", nil, 200))
	if len(trash.Pages) != 0 {
		t.Fatalf("ed's trash lists %+v, which ed may not restore", trash.Pages)
	}
	h.call(ed, "POST", "/api/docs/pages/"+p.ID+"/restore", nil, 403)
	// A taken key does not say a space has it.
	if body := string(h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "x", "key": gone.Key}, 409)); strings.Contains(body, "Another space") {
		t.Fatalf("create answers %s", body)
	}
}

// TestSearchReadsOnlyReadableSpaces: many newer matches in a space the
// caller may not read do not hide the one they may.
func TestSearchReadsOnlyReadableSpaces(t *testing.T) {
	h := newHarness(t)
	owner := h.person("owner", "operator", "1")
	r := h.person("r", "viewer", "1")
	pub := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Pub", "visibility": "internal"}, 201))
	want := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": pub.ID, "title": "Readable", "body": "zebra"}, 201))
	priv := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Priv"}, 201))
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,slug,title,body) SELECT gen_random_uuid(),1,$1,'p'||i,'x','zebra' FROM generate_series(0,500) i`, priv.ID); err != nil {
		t.Fatal(err)
	}
	// Unreadable matches in a space the reader reaches, too: a deny on a
	// page with many newer matches under it.
	deny := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": pub.ID, "title": "Closed"}, 201))
	putRules(h, owner, "/api/docs/pages/"+deny.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": r.id, "access": "deny"}}, 200)
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,slug,title,body) SELECT gen_random_uuid(),1,$1,$2,'q'||i,'x','zebra' FROM generate_series(0,449) i`, pub.ID, deny.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := indexPages(h.ctx, h.m.DB, `q.search IS NULL`); err != nil {
		t.Fatal(err)
	}
	got := decode[[]SearchResult](t, h.call(r, "GET", "/api/docs/search?q=zebra", nil, 200))
	if len(got) != 1 || got[0].PageID != want.ID {
		t.Fatalf("reader found %d pages, want the one readable", len(got))
	}
}

// TestPeopleAndGroupsOfTheTenant: Applies To offers and accepts only the
// caller's tenant's groups and people.
func TestPeopleAndGroupsOfTheTenant(t *testing.T) {
	h := newHarness(t)
	one := h.person("platform-admin", "admin", "1")
	two := h.person("tenant-admin", "admin", "2")
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO tenant_members(tenant_id,user_id) VALUES(2,$1)`, two.id); err != nil {
		t.Fatal(err)
	}
	group := "6a1b0c9e-0000-4000-8000-000000000009"
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO iam_groups(id,name,tenant_id) VALUES($1,'Platform Staff',1)`, group); err != nil {
		t.Fatal(err)
	}
	got := decode[Principals](t, h.call(two, "GET", "/api/docs/principals", nil, 200))
	for _, g := range got.Groups {
		if g.ID == group {
			t.Fatalf("tenant 2 offered the platform's group")
		}
	}
	for _, p := range got.People {
		if p.ID == one.id {
			t.Fatalf("tenant 2 offered a platform person")
		}
	}
	s := decode[Space](t, h.call(two, "POST", "/api/docs/spaces", map[string]any{"name": "T2"}, 201))
	putRules(h, two, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "group", "principalId": group, "access": "view"}}, 400)
	putRules(h, two, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": one.id, "access": "view"}}, 400)
	mine := decode[Principals](t, h.call(one, "GET", "/api/docs/principals", nil, 200))
	found := false
	for _, p := range mine.People {
		found = found || p.ID == one.id
		if p.ID == two.id {
			t.Fatalf("the platform offered a person of tenant 2 only")
		}
	}
	if !found {
		t.Fatalf("the platform's people %+v", mine.People)
	}
}

// pngOf is a PNG header of the given size, padded to n bytes: enough for
// the type and size checks, which read no pixels.
func pngOf(width, height uint32, n int) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], width)
	binary.BigEndian.PutUint32(ihdr[4:], height)
	ihdr[8], ihdr[9] = 8, 6
	chunk := append([]byte("IHDR"), ihdr...)
	out := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d")
	out = append(out, chunk...)
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(chunk))
	if len(out) < n {
		out = append(out, make([]byte, n-len(out))...)
	}
	return out
}

// TestImageLimits: an image that opens to too many pixels is refused, and
// the images of a page and of a space are capped as Docs settings say.
func TestImageLimits(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Img"}, 201))
	p := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Pics"}, 201))
	q := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "More"}, 201))
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=bomb.png", pngOf(60000, 60000, 100), 413)
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=bad.png", []byte("\x89PNG\r\n\x1a\nnot really"), 415)
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00"), 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
	webp = append(webp, make([]byte, 20)...)
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=bomb.webp", webp, 413)
	set := decode[Settings](t, h.call(root, "GET", "/api/docs/settings", nil, 200))
	if set.MaxPageImagesMB != 50 || set.MaxSpaceImagesMB != 1024 {
		t.Fatalf("defaults %+v", set)
	}
	h.call(root, "PUT", "/api/docs/settings", map[string]any{"createRole": "operator", "defaultVisibility": "restricted", "maxPageKb": 1024, "maxImageMb": 1, "maxPageImagesMb": 1, "maxSpaceImagesMb": 10, "autosaveSeconds": 5, "version": set.Version, "searchLanguage": "simple", "tocMinHeadings": 3, "fileTypes": []string{"pdf", "txt"}, "maxFileMb": 25, "svgImages": true, "optimiseImages": true, "maxImageWidth": 2400, "scannerRequired": true}, 200)
	img := pngOf(10, 10, 600<<10)
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=a.png", img, 201)
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=b.png", img, 413)
	h.call(root, "POST", "/api/docs/pages/"+q.ID+"/attachments?name=b.png", img, 201)
}

// TestLargePagesFitTheBody: a page at the size limit is accepted even when
// JSON escaping makes the request larger than the usual body limit.
func TestLargePagesFitTheBody(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	set := decode[Settings](t, h.call(root, "GET", "/api/docs/settings", nil, 200))
	h.call(root, "PUT", "/api/docs/settings", map[string]any{"createRole": "operator", "defaultVisibility": "restricted", "maxPageKb": 1536, "maxImageMb": 5, "maxPageImagesMb": 50, "maxSpaceImagesMb": 1024, "autosaveSeconds": 5, "version": set.Version, "searchLanguage": "simple", "tocMinHeadings": 3, "fileTypes": []string{"pdf", "txt"}, "maxFileMb": 25, "svgImages": true, "optimiseImages": true, "maxImageWidth": 2400, "scannerRequired": true}, 200)
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Big"}, 201))
	body := strings.Repeat(`"\`, 700<<10)
	p := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Quotes", "body": body}, 201))
	h.call(root, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": "Quotes", "body": body + "x", "baseRevision": 1}, 200)
	h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/draft", map[string]any{"title": "Quotes", "body": body, "baseRevision": 2}, 200)
	h.call(root, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": "Quotes", "body": body + strings.Repeat("y", 200<<10), "baseRevision": 2}, 413)
}
