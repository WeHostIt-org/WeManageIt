package docs

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/platform"
)

// fakeCore stands in for Core's API behind authorization: each item names
// the people who may read it, and every call is recorded with the person
// it was made as.
type fakeCore struct {
	mu    sync.Mutex
	calls []string
	runs  []map[string]any
	can   map[string]map[string]bool
}

func (f *fakeCore) allow(path string, ids ...string) {
	if f.can[path] == nil {
		f.can[path] = map[string]bool{}
	}
	for _, id := range ids {
		f.can[path][id] = true
	}
}

func (f *fakeCore) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	path := r.URL.Path
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+path+" "+u.ID)
	f.mu.Unlock()
	item := path
	for _, s := range []string{"/stats", "/report", "/runs", "/run"} {
		item = strings.TrimSuffix(item, s)
	}
	if path == "/api/runbooks" && r.Method == "POST" {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.runs = append(f.runs, map[string]any{"path": path, "user": u.ID, "body": body})
		f.mu.Unlock()
		platform.JSON(w, 201, map[string]any{"id": "rb-new", "name": body["name"]})
		return
	}
	if !f.can[item][u.ID] {
		platform.Error(w, 404, "Not found")
		return
	}
	if r.Method == "POST" {
		body, _ := io.ReadAll(r.Body)
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		f.mu.Lock()
		f.runs = append(f.runs, map[string]any{"path": path, "user": u.ID, "body": in})
		f.mu.Unlock()
		platform.JSON(w, 202, map[string]any{"id": "job-1"})
		return
	}
	switch path {
	case "/api/inventory/assets/asset-1":
		platform.JSON(w, 200, map[string]any{"id": "asset-1", "name": "web-01", "kind": "server", "health": "healthy", "state": "active", "facts": map[string]any{"password": "fact-secret-1"}})
	case "/api/inventory/assets/hidden":
		platform.JSON(w, 200, map[string]any{"id": "hidden", "name": "vault-01", "kind": "server"})
	case "/api/uptime/monitors/mon-1":
		platform.JSON(w, 200, map[string]any{"id": "mon-1", "name": "Shop", "type": "http", "active": true, "pushToken": "push-secret-2", "secrets": []string{"vault-secret-3"},
			"spec": map[string]any{"url": "https://user:spec-secret-4@example.org"}, "state": map[string]any{"status": "up", "latencyMs": 42, "uptime24h": 0.999}})
	case "/api/uptime/monitors/mon-1/stats":
		platform.JSON(w, 200, map[string]any{"buckets": []map[string]any{{"avg": 40.4}, {"avg": nil}, {"avg": 44}}})
	case "/api/runbooks/rb-1":
		platform.JSON(w, 200, map[string]any{"id": "rb-1", "name": "Restart Shop", "published": 2, "openRuns": 0, "can": []string{"view", "run"},
			"definition": map[string]any{"steps": []map[string]any{{"id": "a", "body": "definition-secret-5"}}}})
	case "/api/runbooks/rb-2":
		platform.JSON(w, 200, map[string]any{"id": "rb-2", "name": "Read Only", "published": 1, "can": []string{"view"}})
	case "/api/actions/act-1":
		platform.JSON(w, 200, map[string]any{"id": "act-1", "name": "Clear Cache", "version": 3, "workspaceId": "ws-1", "script": "echo script-secret-6"})
	case "/api/flows/flow-1":
		platform.Error(w, 500, "Database is down")
	case "/api/recovery/plans/big":
		platform.JSON(w, 200, map[string]any{"id": "big", "name": strings.Repeat("x", maxLiveBody)})
	default:
		platform.Error(w, 404, "Not found")
	}
}

func newFakeCore(h *harness) *fakeCore {
	f := &fakeCore{can: map[string]map[string]bool{}}
	h.m.API = f
	return f
}

func liveBody(refs ...string) string {
	var b strings.Builder
	b.WriteString("Live data below.\n\n")
	for _, r := range refs {
		b.WriteString("```live\n" + r + "\n```\n\n")
	}
	return b.String()
}

func TestLiveBlockParsing(t *testing.T) {
	got := liveBlocks("```live\nasset a1\n```\n~~~~ live\n\n runbook   r-2 \n~~~~\n```go\nlive x\n```\n    ```live\n    asset indented\n    ```\n```live\nnot three words here\n```")
	want := []LiveRef{{"asset", "a1"}, {"runbook", "r-2"}, {}}
	if len(got) != len(want) {
		t.Fatalf("blocks %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("block %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if checkLiveBlocks(liveBody("asset a1", "slo s-1")) != nil {
		t.Fatal("good blocks refused")
	}
	for _, bad := range []string{liveBody("secret a1"), liveBody("asset ../etc"), liveBody("asset"), liveBody("asset a1 extra")} {
		if checkLiveBlocks(bad) == nil {
			t.Fatalf("refused nothing in %q", bad)
		}
	}
	many := make([]string, maxLiveBlocks+1)
	for i := range many {
		many[i] = "asset a1"
	}
	if checkLiveBlocks(liveBody(many...)) == nil {
		t.Fatal("too many blocks accepted")
	}
	for k := range liveKinds {
		if LivePublic(k) {
			t.Fatalf("%s may appear on a public site", k)
		}
	}
}

// TestLiveBlocksAsReader: a block shows each reader what they may see
// themselves, never the author's view; hidden, missing and failed items
// answer alike; no secret of an item reaches the answer, and nothing a
// block resolves is stored with the page.
func TestLiveBlocksAsReader(t *testing.T) {
	h := newHarness(t)
	f := newFakeCore(h)
	root := h.person("root", "admin", "1")
	ann := h.person("ann", "operator", "1")
	bob := h.person("bob", "viewer", "1")
	f.allow("/api/inventory/assets/asset-1", root.id, ann.id)
	f.allow("/api/uptime/monitors/mon-1", root.id)
	f.allow("/api/runbooks/rb-1", root.id, ann.id)
	f.allow("/api/actions/act-1", root.id)
	f.allow("/api/flows/flow-1", root.id, ann.id)
	f.allow("/api/recovery/plans/big", root.id, ann.id)
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	refs := []string{"asset asset-1", "monitor mon-1", "runbook rb-1", "action act-1", "flow flow-1", "recovery-plan big", "asset nope"}
	p := newPage(h, root, s.ID, "", "Shop", liveBody(refs...))
	blocks := liveBlocks(p.Body)
	ask := func(who person) []LiveCard {
		return decode[[]LiveCard](t, h.call(who, "POST", "/api/docs/live", LiveInput{Blocks: blocks}, 200))
	}
	all := ask(root)
	for i, c := range all[:4] {
		if !c.Available || c.Title == "" {
			t.Fatalf("root block %d: %+v", i, c)
		}
	}
	if all[1].Status != "Up" || len(all[1].Points) != 3 || all[1].Points[0] != 40 || all[1].Points[1] != 0 {
		t.Fatalf("check card %+v", all[1])
	}
	if all[2].Run == nil || all[2].Run.Version != 2 || all[3].Run == nil || all[3].Run.Version != 3 {
		t.Fatalf("run offers %+v %+v", all[2].Run, all[3].Run)
	}
	raw := string(h.call(root, "POST", "/api/docs/live", LiveInput{Blocks: blocks}, 200))
	for _, secret := range []string{"fact-secret-1", "push-secret-2", "vault-secret-3", "spec-secret-4", "definition-secret-5", "script-secret-6", "password", "Database is down"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("answer holds %q: %s", secret, raw)
		}
	}
	// Failed (flow), too large (plan) and missing (nope) answer as hidden does.
	unavailable := func(c LiveCard) string {
		b, _ := json.Marshal(LiveCard{Available: c.Available, Title: c.Title, Status: c.Status, Facts: c.Facts, Points: c.Points, Run: c.Run, Link: c.Link})
		return string(b)
	}
	none := unavailable(LiveCard{})
	for _, c := range all[4:] {
		if unavailable(c) != none {
			t.Fatalf("not the same answer: %+v", c)
		}
	}
	got := ask(ann)
	if !got[0].Available || got[1].Available || !got[2].Available || got[3].Available {
		t.Fatalf("ann sees %+v", got)
	}
	if unavailable(got[1]) != none || unavailable(got[3]) != none {
		t.Fatalf("hidden differs from missing: %+v %+v", got[1], got[3])
	}
	for _, c := range ask(bob) {
		if unavailable(c) != none {
			t.Fatalf("bob sees %+v", c)
		}
	}
	// Each call was made as the reader asking.
	if f.count("GET /api/uptime/monitors/mon-1 "+bob.id) != 1 || f.count("GET /api/uptime/monitors/mon-1 "+root.id) != 1 {
		t.Fatalf("calls %v", f.calls)
	}
	// Nothing resolved is kept with the page, its versions, search or export.
	for _, path := range []string{"/api/docs/pages/" + p.ID, "/api/docs/pages/" + p.ID + "/versions/1", "/api/docs/pages/" + p.ID + "/export", "/api/docs/search?q=web"} {
		if b := string(h.call(root, "GET", path, nil, 200)); strings.Contains(b, "web-01") || strings.Contains(b, "Restart Shop") {
			t.Fatalf("%s holds resolved data: %s", path, b)
		}
	}
	// Limits: blocks a request and a page.
	many := make([]LiveRef, maxLiveBlocks+1)
	for i := range many {
		many[i] = LiveRef{"asset", "asset-1"}
	}
	h.call(root, "POST", "/api/docs/live", LiveInput{Blocks: many}, 400)
	manyRefs := make([]string, maxLiveBlocks+1)
	for i := range manyRefs {
		manyRefs[i] = "asset asset-1"
	}
	h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Too Many", "body": liveBody(manyRefs...)}, 400)
	h.call(root, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": "Shop", "body": liveBody("secret thing"), "baseRevision": p.Revision}, 400)
}

// TestLiveCache: answers are kept per reader, never shared, so a second
// look costs no calls and another reader's look is their own.
func TestLiveCache(t *testing.T) {
	h := newHarness(t)
	f := newFakeCore(h)
	root := h.person("root", "admin", "1")
	ann := h.person("ann", "operator", "1")
	f.allow("/api/inventory/assets/asset-1", root.id)
	cards = &liveCache{entries: map[string]liveEntry{}}
	in := LiveInput{Blocks: []LiveRef{{"asset", "asset-1"}}}
	for i := 0; i < 3; i++ {
		h.call(root, "POST", "/api/docs/live", in, 200)
	}
	if n := f.count("GET /api/inventory/assets/asset-1 " + root.id); n != 1 {
		t.Fatalf("%d calls for one reader", n)
	}
	if c := decode[[]LiveCard](t, h.call(ann, "POST", "/api/docs/live", in, 200)); c[0].Available {
		t.Fatal("ann got root's cached card")
	}
	if n := f.count("GET /api/inventory/assets/asset-1 " + ann.id); n != 1 {
		t.Fatalf("ann's look made %d calls", n)
	}
}

// TestRunFromPage: a run needs confirming, is made as the reader through
// the item's own run endpoint, with the version they confirmed and no
// input from the page; a changed item is refused.
func TestRunFromPage(t *testing.T) {
	h := newHarness(t)
	f := newFakeCore(h)
	root := h.person("root", "admin", "1")
	ann := h.person("ann", "operator", "1")
	f.allow("/api/runbooks/rb-1", ann.id)
	f.allow("/api/runbooks/rb-2", ann.id)
	f.allow("/api/actions/act-1", root.id)
	h.call(ann, "POST", "/api/docs/live/run", LiveRunInput{Kind: "runbook", Ref: "rb-1", Version: 2}, 400)
	h.call(ann, "POST", "/api/docs/live/run", LiveRunInput{Kind: "asset", Ref: "asset-1", Version: 1, Confirm: true}, 400)
	h.call(ann, "POST", "/api/docs/live/run", LiveRunInput{Kind: "runbook", Ref: "rb-1", Version: 1, Confirm: true}, 409)
	h.call(ann, "POST", "/api/docs/live/run", LiveRunInput{Kind: "runbook", Ref: "rb-2", Version: 1, Confirm: true}, 404)
	h.call(ann, "POST", "/api/docs/live/run", LiveRunInput{Kind: "action", Ref: "act-1", Version: 3, Confirm: true}, 404)
	if len(f.runs) != 0 {
		t.Fatalf("ran %v", f.runs)
	}
	res := decode[LiveRunResult](t, h.call(ann, "POST", "/api/docs/live/run", LiveRunInput{Kind: "runbook", Ref: "rb-1", Version: 2, Confirm: true}, 200))
	if res.Status != 202 || len(f.runs) != 1 || f.runs[0]["user"] != ann.id || f.runs[0]["path"] != "/api/runbooks/rb-1/runs" {
		t.Fatalf("run %+v %v", res, f.runs)
	}
	h.call(root, "POST", "/api/docs/live/run", LiveRunInput{Kind: "action", Ref: "act-1", Version: 3, Confirm: true}, 200)
	body := f.runs[1]["body"].(map[string]any)
	if body["version"] != float64(3) || body["arguments"] != nil {
		t.Fatalf("action run body %v", body)
	}
}

func TestTemplatesAndRunbookFromPage(t *testing.T) {
	h := newHarness(t)
	f := newFakeCore(h)
	root := h.person("root", "admin", "1")
	list := decode[[]Template](t, h.call(root, "GET", "/api/docs/templates", nil, 200))
	if len(list) != 5 {
		t.Fatalf("%d templates", len(list))
	}
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	for _, tp := range list {
		p := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": tp.Title, "template": tp.Key}, 201))
		if p.Body != tp.Body {
			t.Fatalf("%s: body not the template's", tp.Key)
		}
	}
	h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "X", "template": "nope"}, 400)
	p := newPage(h, root, s.ID, "", "Restart", "## Prepare\n\nTell the team.\n\n## Do It\n\n1. Stop the app\n2. Start it\n- [ ] Check the page loads\n\n```sh\nsystemctl restart app\n```\n")
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/runbook", map[string]any{"workspaceId": "ws-1"}, 201)
	draft := f.runs[0]["body"].(map[string]any)
	steps := draft["draft"].(map[string]any)["steps"].([]any)
	if draft["name"] != "Restart" || draft["workspaceId"] != "ws-1" || len(steps) != 4 {
		t.Fatalf("runbook %v", draft)
	}
	first, last := steps[0].(map[string]any), steps[3].(map[string]any)
	if first["title"] != "Prepare" || first["section"] != "Prepare" || first["body"] != "Tell the team." || last["kind"] != "check" || steps[1].(map[string]any)["section"] != "Do It" {
		t.Fatalf("steps %v", steps)
	}
	empty := newPage(h, root, s.ID, "", "Empty", "")
	h.call(root, "POST", "/api/docs/pages/"+empty.ID+"/runbook", map[string]any{}, 400)
}

// TestPagesOnAssets: a page linked to an asset shows on the asset, only to
// readers who may read both, and a link names only assets the editor may
// see.
func TestPagesOnAssets(t *testing.T) {
	h := newHarness(t)
	f := newFakeCore(h)
	root := h.person("root", "admin", "1")
	ann := h.person("ann", "operator", "1")
	bob := h.person("bob", "viewer", "1")
	f.allow("/api/inventory/assets/asset-1", root.id, ann.id, bob.id)
	f.allow("/api/inventory/assets/hidden", root.id)
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	open := newPage(h, root, s.ID, "", "Open Notes", "")
	secret := newPage(h, root, s.ID, "", "Secret Notes", "")
	putRules(h, root, "/api/docs/pages/"+secret.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": bob.id, "access": "deny"}}, 200)
	putRules(h, root, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": ann.id, "access": "edit"}}, 200)
	h.call(ann, "POST", "/api/docs/pages/"+open.ID+"/services", ServiceInput{AssetID: "hidden"}, 404)
	h.call(bob, "POST", "/api/docs/pages/"+open.ID+"/services", ServiceInput{AssetID: "asset-1"}, 403)
	h.call(ann, "POST", "/api/docs/pages/"+open.ID+"/services", ServiceInput{AssetID: "asset-1"}, 200)
	h.call(root, "POST", "/api/docs/pages/"+secret.ID+"/services", ServiceInput{AssetID: "asset-1"}, 200)
	h.call(root, "POST", "/api/docs/pages/"+secret.ID+"/services", ServiceInput{AssetID: "hidden"}, 200)
	if got := decode[[]LinkedPage](t, h.call(bob, "GET", "/api/docs/services/asset-1/pages", nil, 200)); len(got) != 1 || got[0].PageID != open.ID {
		t.Fatalf("bob sees %+v", got)
	}
	if got := decode[[]LinkedPage](t, h.call(root, "GET", "/api/docs/services/asset-1/pages", nil, 200)); len(got) != 2 {
		t.Fatalf("root sees %+v", got)
	}
	h.call(ann, "GET", "/api/docs/services/hidden/pages", nil, 404)
	h.call(ann, "GET", "/api/docs/services/nope/pages", nil, 404)
	list := decode[[]PageService](t, h.call(ann, "GET", "/api/docs/pages/"+secret.ID+"/services", nil, 200))
	if len(list) != 2 || !list[0].Available || list[0].Name != "web-01" || list[1].Available || list[1].Name != "" {
		t.Fatalf("ann's list %+v", list)
	}
	h.call(ann, "DELETE", "/api/docs/pages/"+open.ID+"/services/asset-1", nil, 200)
	h.call(ann, "DELETE", "/api/docs/pages/"+open.ID+"/services/asset-1", nil, 404)
	h.call(root, "DELETE", "/api/docs/pages/"+secret.ID, nil, 200)
	if got := decode[[]LinkedPage](t, h.call(root, "GET", "/api/docs/services/asset-1/pages", nil, 200)); len(got) != 0 {
		t.Fatalf("trashed page listed %+v", got)
	}
}
