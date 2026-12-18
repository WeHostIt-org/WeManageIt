package docs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Tests for the DW3 security review: each fails without its fix.

// TestLiveBlockFixtures: Core decides what a live block is exactly as the
// app does, from the fixtures both test against.
func TestLiveBlockFixtures(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "src", "modules", "docs", "live-blocks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name   string     `json:"name"`
		Body   string     `json:"body"`
		Blocks [][]string `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 20 {
		t.Fatalf("%d fixtures", len(cases))
	}
	for _, c := range cases {
		got := liveBlocks(c.Body)
		var want []LiveRef
		for _, b := range c.Blocks {
			want = append(want, LiveRef{Kind: b[0], Ref: b[1]})
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: got %v, want %v", c.Name, got, want)
		}
	}
}

// TestLiveCodeBlocksNeverRefused: a page or draft with an ordinary code
// block in a language called live, a block being typed, upper case, or
// more live blocks than a page shows is saved; it is code, not live.
func TestLiveCodeBlocksNeverRefused(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Notes"}, 201))
	legacy := "# Migration notes\n\n```live\nlive migration of db-01 to the new host, see ticket 42\n```\n"
	p := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Migration", "body": legacy}, 201))
	if got := liveBlocks(legacy); len(got) != 0 {
		t.Fatalf("legacy code read as live: %v", got)
	}
	rev := p.Revision
	for _, body := range []string{"text\n```live\n", "text\n```live\nrunbook\n", "text\n```live\nrunbook \n```",
		"```LIVE\nnot a ref at all\n```", "```live x\nbogus words\n```", strings.Repeat("```live\nasset a1\n```\n\n", maxLiveBlocks+5)} {
		h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/draft", map[string]any{"title": "Migration", "body": body, "baseRevision": rev}, 200)
		rev = decode[Page](t, h.call(root, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": "Migration", "body": body, "baseRevision": rev}, 200)).Revision
	}
}

// countingAPI answers every asset, refusing a scoped key, and counts calls.
type countingAPI struct {
	calls, scoped atomic.Int64
}

func (c *countingAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.calls.Add(1)
	if len(platform.ScopesFrom(r.Context())) > 0 || len(platform.RunCapsFrom(r.Context())) > 0 {
		c.scoped.Add(1)
		platform.Error(w, 403, "scope")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/inventory/assets/")
	platform.JSON(w, 200, map[string]any{"id": id, "name": "secret-db " + id, "kind": "server"})
}

// TestLiveCacheKeepsCredentials: a card a browser session read is never
// served to the same person's scoped key or capped run.
func TestLiveCacheKeepsCredentials(t *testing.T) {
	api := &countingAPI{}
	m := &Module{API: api, Now: time.Now}
	u := platform.User{ID: "u-" + platform.ID(), Role: "operator"}
	b := LiveRef{Kind: "asset", Ref: "asset-9"}
	session := httptest.NewRequest("POST", "/api/docs/live", nil).WithContext(platform.WithUser(context.Background(), u))
	if c := m.card(session.Context(), session, b); !c.Available {
		t.Fatalf("session card %+v", c)
	}
	scoped := httptest.NewRequest("POST", "/api/docs/live", nil).WithContext(platform.WithScopes(platform.WithUser(context.Background(), u), []string{"docs:write"}))
	if c := m.card(scoped.Context(), scoped, b); c.Available {
		t.Fatalf("a scoped key got the session's cached card: %+v", c)
	}
	keyed := httptest.NewRequest("POST", "/api/docs/live", nil).WithContext(platform.WithUser(context.Background(), u))
	keyed.Header.Set("Authorization", "Bearer x")
	before := api.calls.Load()
	m.card(keyed.Context(), keyed, b)
	if api.calls.Load() == before {
		t.Fatal("a key request was answered from the session's cache")
	}
	capped := httptest.NewRequest("POST", "/api/docs/live", nil).WithContext(platform.WithRunCaps(platform.WithUser(context.Background(), u), []string{"someone"}))
	if c := m.card(capped.Context(), capped, b); c.Available {
		t.Fatalf("a capped run got the session's cached card: %+v", c)
	}
}

// TestLiveLimitsPerPerson: one person's cards are at most livePerPerson,
// the oldest going first, and their requests are limited a minute.
func TestLiveLimitsPerPerson(t *testing.T) {
	api := &countingAPI{}
	m := &Module{API: api, Now: time.Now}
	u := platform.User{ID: "u-" + platform.ID(), Role: "operator"}
	r := httptest.NewRequest("POST", "/api/docs/live", nil).WithContext(platform.WithUser(context.Background(), u))
	for i := 0; i < 250; i++ {
		m.card(r.Context(), r, LiveRef{Kind: "asset", Ref: fmt.Sprintf("a-%d", i)})
	}
	before := api.calls.Load()
	m.card(r.Context(), r, LiveRef{Kind: "asset", Ref: "a-0"})
	if api.calls.Load() == before {
		t.Fatal("the oldest of 250 cards is still kept for one person")
	}
	before = api.calls.Load()
	m.card(r.Context(), r, LiveRef{Kind: "asset", Ref: "a-249"})
	if api.calls.Load() != before {
		t.Fatal("the newest card was not kept")
	}

	h := newHarness(t)
	h.m.API = api
	ann := h.person("ann", "operator", "1")
	in, _ := json.Marshal(LiveInput{Blocks: []LiveRef{{"asset", "a-1"}}})
	limited := false
	for i := 0; i < 80 && !limited; i++ {
		rec := rawCall(h, ann, "POST", "/api/docs/live", in)
		limited = rec.Code == 429
	}
	if !limited {
		t.Fatal("80 live requests in a minute were all served")
	}
}

// TestRunFromPageNamesPage: a run starts only from a page the reader may
// read that holds the block, and an Action run names the page as its
// source; a reader who may not run an Action is not offered Run.
func TestRunFromPageNamesPage(t *testing.T) {
	h := newHarness(t)
	f := newFakeCore(h)
	root := h.person("root", "admin", "1")
	ann := h.person("ann", "operator", "1")
	f.allow("/api/actions/act-1", root.id, ann.id)
	f.allow("/api/runbooks/rb-1", root.id)
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	p := newPage(h, root, s.ID, "", "Cache", liveBody("action act-1", "runbook rb-1"))
	other := newPage(h, root, s.ID, "", "Other", "No blocks here.")
	run := func(who person, page string, kind, ref string, version int, want int) {
		t.Helper()
		h.call(who, "POST", "/api/docs/live/run", map[string]any{"page": page, "kind": kind, "ref": ref, "version": version, "confirm": true}, want)
	}
	run(root, other.ID, "action", "act-1", 3, 404)
	if len(f.runs) != 0 {
		t.Fatalf("ran from a page without the block: %v", f.runs)
	}
	run(root, p.ID, "action", "act-1", 3, 200)
	if body := f.runs[0]["body"].(map[string]any); body["source"] != "docs:"+p.ID {
		t.Fatalf("source %v", body["source"])
	}
	run(root, p.ID, "runbook", "rb-1", 2, 200)
	if body := f.runs[1]["body"].(map[string]any); body["version"] != float64(2) {
		t.Fatalf("runbook run body %v", body)
	}
	cards = newLiveCache()
	got := decode[[]LiveCard](t, h.call(ann, "POST", "/api/docs/live", LiveInput{Blocks: []LiveRef{{"action", "act-1"}}}, 200))
	if !got[0].Available || got[0].Run != nil {
		t.Fatalf("ann may read but not run the Action: %+v", got[0])
	}
}

// TestRunbookFromPageKeepsText: nothing on the page is dropped: list
// continuation lines, callouts, tables and closing text land in the
// nearest step; cuts fall on character boundaries and are named.
func TestRunbookFromPageKeepsText(t *testing.T) {
	h := newHarness(t)
	f := newFakeCore(h)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops"}, 201))
	body := "Read this first.\n\n## Restart\n\n1. Stop the service.\n   Wait until the port is closed.\n2. Start it.\n\n> [!WARNING]\n> Never do this on the primary during business hours.\n\n| Host | Port |\n| --- | --- |\n| db-01 | 5432 |\n\n~~~\n## not a heading\n- not an item\n~~~\n\nIf the port stays open, call the database team.\n\n## Empty\n## Check\n\n- [ ] It answers\n"
	p := newPage(h, root, s.ID, "", "Restart", body)
	out := decode[map[string]any](t, h.call(root, "POST", "/api/docs/pages/"+p.ID+"/runbook", map[string]any{}, 201))
	if cut, ok := out["cut"].([]any); !ok || len(cut) != 0 {
		t.Fatalf("answer %v", out)
	}
	steps := f.runs[0]["body"].(map[string]any)["draft"].(map[string]any)["steps"].([]any)
	var all strings.Builder
	for _, s := range steps {
		st := s.(map[string]any)
		all.WriteString(fmt.Sprint(st["title"], "\n", st["body"], "\n", st["section"], "\n"))
	}
	for _, kept := range []string{"Read this first", "Wait until the port is closed", "Never do this on the primary", "db-01", "## not a heading", "- not an item", "call the database team", "Empty", "It answers"} {
		if !strings.Contains(all.String(), kept) {
			t.Errorf("lost %q: %s", kept, all.String())
		}
	}
	// Overview, the two items and the check (Empty joins Check's section).
	if n := len(steps); n != 4 {
		t.Errorf("%d steps: %v", n, steps)
	}

	// Too long: cut on a character boundary, and said.
	long := "## " + strings.Repeat("é", 100) + "\n\n- " + strings.Repeat("ü", 100) + "\n" + strings.Repeat("ß", 10000) + "\n"
	p2 := newPage(h, root, s.ID, "", "Long", long)
	out = decode[map[string]any](t, h.call(root, "POST", "/api/docs/pages/"+p2.ID+"/runbook", map[string]any{}, 201))
	if cut, _ := out["cut"].([]any); len(cut) == 0 {
		t.Fatalf("nothing named as cut: %v", out)
	}
	steps = f.runs[1]["body"].(map[string]any)["draft"].(map[string]any)["steps"].([]any)
	for _, s := range steps {
		st := s.(map[string]any)
		for _, k := range []string{"title", "body", "section"} {
			v, _ := st[k].(string)
			if !utf8Valid(v) || (k != "body" && len(v) > 120) || len(v) > 16<<10 {
				t.Fatalf("%s %q is not a whole, short enough text", k, v)
			}
		}
	}
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "�") == s }

// TestUploadReservesAsItArrives: an upload claiming a large length but
// sending little reserves only what arrives.
func TestUploadReservesAsItArrives(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Files"}, 201))
	p := newPage(h, root, s.ID, "", "Files", "")
	uploads.mu.Lock()
	uploads.peak = 0
	uploads.mu.Unlock()
	req := newRequest(root, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=a.txt")
	req.Body = io.NopCloser(bytes.NewReader([]byte("small")))
	req.ContentLength = 8 << 20
	rec := serve(h, req)
	uploads.mu.Lock()
	peak := uploads.peak
	uploads.mu.Unlock()
	if peak >= 4<<20 {
		t.Fatalf("a 5-byte upload claiming 8 MB reserved %d bytes (answer %d)", peak, rec.Code)
	}
}

// TestRescansOutsideTransaction: files are scanned with no lock held on
// their rows, and a cycle sends at most jobRescans files.
func TestRescansOutsideTransaction(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Files"}, 201))
	p := newPage(h, root, s.ID, "", "Files", "")
	for i := 0; i < 12; i++ {
		h.call(root, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=f.txt", []byte(fmt.Sprintf("file %d", i)), 201)
	}
	var locked atomic.Int64
	addr := scannerWith(t, func() {
		// While a file is being scanned, its row is free.
		err := pgx.BeginFunc(context.Background(), h.m.DB, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.Background(), `SET LOCAL lock_timeout='200ms'`)
			if err == nil {
				_, err = tx.Exec(context.Background(), `SELECT id FROM docs_attachments WHERE scan='unscanned' FOR UPDATE NOWAIT`)
			}
			return err
		})
		if err != nil {
			locked.Add(1)
		}
	})
	setDocs(h, root, func(m map[string]any) { m["scannerAddress"] = addr })
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_attachments SET scan='unscanned',scanned_at=NULL`); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Drain(platform.WithUser(h.ctx, platform.User{ID: root.id, Role: "admin"})); err != nil {
		t.Fatal(err)
	}
	var left int
	h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_attachments WHERE scan='unscanned'`).Scan(&left)
	if left < 12-jobRescans {
		t.Fatalf("one cycle scanned %d files", 12-left)
	}
	if locked.Load() != 0 {
		t.Fatalf("rows were locked during %d scans", locked.Load())
	}
}

// scannerWith is a clamd answering as fakeScanner does, calling during
// before it answers.
func scannerWith(t *testing.T, during func()) string {
	addr := fakeScanner(t)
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
			go func() {
				defer c.Close()
				during()
				up, err := net.Dial("tcp", addr)
				if err != nil {
					return
				}
				defer up.Close()
				go io.Copy(up, c)
				io.Copy(c, up)
			}()
		}
	}()
	return l.Addr().String()
}

// TestFailingPageSkipped: a page whose links cannot be recorded is marked
// and skipped, so the other pages are done; it is tried again later.
func TestFailingPageSkipped(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops"}, 201))
	good := newPage(h, root, s.ID, "", "Good", "See [bad](bad).")
	bad := newPage(h, root, s.ID, "", "Bad", "See [good](good).")
	for _, sql := range []string{
		`UPDATE docs_pages SET links_indexed=false`,
		`CREATE FUNCTION docs_test_fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.page_id='` + bad.ID + `' THEN RAISE EXCEPTION 'broken page'; END IF; RETURN NEW; END $$`,
		`CREATE TRIGGER docs_test_fail BEFORE INSERT ON docs_links FOR EACH ROW EXECUTE FUNCTION docs_test_fail()`,
	} {
		if _, err := h.m.DB.Exec(h.ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.m.Drain(h.ctx); err != nil {
		t.Fatalf("one broken page stopped the work: %v", err)
	}
	var goodDone, badDone bool
	h.m.DB.QueryRow(h.ctx, `SELECT links_indexed FROM docs_pages WHERE id=$1`, good.ID).Scan(&goodDone)
	h.m.DB.QueryRow(h.ctx, `SELECT links_indexed FROM docs_pages WHERE id=$1`, bad.ID).Scan(&badDone)
	if !goodDone || badDone {
		t.Fatalf("good page done %v, broken page done %v", goodDone, badDone)
	}
}

// TestUploadRefusedWhenScannerUnreadable: when Docs settings require every
// file to be scanned and the installation's scanner setting cannot be read,
// an upload is refused rather than taken unscanned.
func TestUploadRefusedWhenScannerUnreadable(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	addr := fakeScanner(t)
	setDocs(h, root, func(m map[string]any) { m["scannerAddress"] = addr; m["scannerRequired"] = true })
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Files"}, 201))
	p := newPage(h, root, s.ID, "", "Files", "")
	up := "/api/docs/pages/" + p.ID + "/attachments?name="
	if a := decode[Attachment](t, h.call(root, "POST", up+"a.txt", []byte("all good"), 201)); a.Scan != "clean" {
		t.Fatalf("scan %+v", a)
	}
	if _, err := h.m.DB.Exec(h.ctx, `ALTER TABLE docs_settings RENAME COLUMN scanner_max_mb TO scanner_max_mb_gone`); err != nil {
		t.Fatal(err)
	}
	h.call(root, "POST", up+"b.txt", []byte("not checked"), 503)
}
