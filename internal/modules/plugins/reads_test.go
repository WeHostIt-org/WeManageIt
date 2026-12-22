package plugins

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"

	"wemanageit/internal/pluginkit"
)

const readsHandlers = `export function ping(a) { if (a.fail) throw new Error("the service did not answer"); return { hello: 1 }; }
export const steal = ping, env = ping, file = ping;
export function other() { return []; }`

// TestReadsApartFromTests: a connection's last successful read is kept
// apart from its test, by handler, and only for its current settings.
func TestReadsApartFromTests(t *testing.T) {
	m, _ := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	p := installBundle(t, m, helloBundle(t, "1.0.0", readsHandlers))
	id := map[string]string{"id": p.ID}
	get := func() Installed {
		t.Helper()
		w := serve(t, m.get, "GET", "/", nil, id)
		var out Installed
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("get: %d %s", w.Code, w.Body)
		}
		return out
	}
	save := func(revision int) {
		t.Helper()
		if w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"url": "https://hello.example.com", "token": "t"}, Revision: revision}, id); w.Code != 200 {
			t.Fatalf("save: %d %s", w.Code, w.Body)
		}
	}
	call := func(handler string, args map[string]any) {
		t.Helper()
		if w := serve(t, m.call, "POST", "/", CallInput{Args: args}, map[string]string{"id": p.ID, "handler": handler}); w.Code != 200 {
			t.Fatalf("call: %d %s", w.Code, w.Body)
		}
	}
	save(p.Revision)
	if got := get(); got.TestedAt != nil || got.LastReadAt != nil || len(got.Reads) != 0 {
		t.Fatalf("a saved connection: %+v", got)
	}
	// A test is not a read.
	if w := serve(t, m.testConnection, "POST", "/", nil, id); w.Code != 200 {
		t.Fatalf("test: %s", w.Body)
	}
	if got := get(); got.TestOK == nil || !*got.TestOK || got.LastReadAt != nil {
		t.Fatalf("after a test: %+v", got)
	}
	// Changed settings start afresh; a read then counts without a test.
	save(get().Revision)
	call("ping", nil)
	got := get()
	if got.TestedAt != nil || got.LastReadAt == nil || len(got.Reads) != 1 || got.Reads[0].Handler != "ping" || got.Reads[0].Error != "" {
		t.Fatalf("after a read: %+v", got)
	}
	// Each handler has its own outcome; a failure keeps the last success.
	call("other", nil)
	call("ping", map[string]any{"fail": true})
	got = get()
	if len(got.Reads) != 2 || got.LastReadAt == nil {
		t.Fatalf("reads: %+v", got.Reads)
	}
	for _, r := range got.Reads {
		switch r.Handler {
		case "ping":
			if r.OKAt == nil || r.FailedAt == nil || !r.FailedAt.After(*r.OKAt) || !strings.Contains(r.Error, "did not answer") {
				t.Errorf("ping: %+v", r)
			}
		case "other":
			if r.OKAt == nil || r.FailedAt != nil {
				t.Errorf("other: %+v", r)
			}
		}
	}
	// It works again: the newer time is the success.
	call("ping", nil)
	for _, r := range get().Reads {
		if r.Handler == "ping" && (r.OKAt == nil || r.FailedAt == nil || !r.OKAt.After(*r.FailedAt)) {
			t.Errorf("ping again: %+v", r)
		}
	}
	// A read that began with older settings does not count for new ones.
	old := get().Revision
	save(old)
	m.recordRead(context.Background(), p.ID, "", "ping", old, "")
	if got := get(); got.LastReadAt != nil {
		t.Fatalf("after new settings: %+v", got.Reads)
	}
}

// TestNamedConnectionReads: each named connection keeps its own reads, and
// they go with it.
func TestNamedConnectionReads(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	manifest := `{"id":"dev.example.many","name":"Many","version":"1.0.0","publisher":"Example","summary":"Several","category":"other","license":"MIT","api":3,
	 "connection":{"multiple":true,"fields":[{"id":"region","label":"Region","type":"text","required":true}],"test":"ping"},
	 "handlers":{"ping":{"file":"main.ts","export":"ping","mode":"read"}},
	 "page":{"title":"Many","tabs":[{"id":"main","label":"Main","sections":[{"type":"facts","source":"ping","items":[{"key":"hello","label":"Hello"}]}]}]}}`
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(manifest)}, "main.ts": {Data: []byte(readsHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	ids := map[string]string{}
	for _, name := range []string{"one", "two"} {
		w := serve(t, m.saveNamedConnection, "POST", "/", NamedConnectionInput{Name: name, Values: map[string]string{"region": name}}, map[string]string{"id": p.ID})
		var out struct{ ID string }
		if json.Unmarshal(w.Body.Bytes(), &out); w.Code != 200 || out.ID == "" {
			t.Fatalf("connection: %d %s", w.Code, w.Body)
		}
		ids[name] = out.ID
	}
	if w := serve(t, m.call, "POST", "/", CallInput{Connection: ids["one"]}, map[string]string{"id": p.ID, "handler": "ping"}); w.Code != 200 {
		t.Fatalf("call: %s", w.Body)
	}
	if w := serve(t, m.testNamedConnection, "POST", "/", nil, map[string]string{"id": p.ID, "conn": ids["two"]}); w.Code != 200 {
		t.Fatalf("test: %s", w.Body)
	}
	var list []NamedConnection
	json.Unmarshal(serve(t, m.listConnections, "GET", "/", nil, map[string]string{"id": p.ID}).Body.Bytes(), &list)
	for _, c := range list {
		if read, tested := c.LastReadAt != nil, c.TestedAt != nil; read != (c.Name == "one") || tested != (c.Name == "two") {
			t.Errorf("%s: read %v tested %v", c.Name, read, tested)
		}
	}
	if w := serve(t, m.removeNamedConnection, "DELETE", "/", nil, map[string]string{"id": p.ID, "conn": ids["one"]}); w.Code != 200 {
		t.Fatalf("remove: %s", w.Body)
	}
	var left int
	db.QueryRow(context.Background(), `SELECT count(*) FROM plugin_reads`).Scan(&left)
	if left != 0 {
		t.Errorf("%d reads left", left)
	}
}
