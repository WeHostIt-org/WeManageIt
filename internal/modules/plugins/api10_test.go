package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// api10Manifest is a panel taking one key on /api/application/ and another
// on /api/client/, at an address that may be private only while Internal
// is on.
const api10Manifest = `{"id":"dev.example.panel","name":"Panel","version":"1.0.0","publisher":"Example","summary":"API 10 fixture","category":"other","license":"MIT","api":10,
 "connection":{"fields":[{"id":"url","label":"Address","type":"url","required":true,"private":"internal"},
   {"id":"internal","label":"Internal","type":"boolean"},
   {"id":"appKey","label":"Application key","type":"secret","required":true},{"id":"clientKey","label":"Client key","type":"secret"}],
  "auth":[{"host":"{url}","type":"bearer","token":"{appKey}","path":"/api/application/"},
   {"host":"{url}","type":"bearer","token":"{clientKey}","path":"/api/client/"}]},
 "egress":["{url}"],
 "handlers":{"both":{"file":"main.ts","export":"both","mode":"read"}}}`

const api10Handlers = `
export async function both(_, ctx) {
  const out = {};
  for (const p of ["/api/application/servers", "/api/client/servers", "/other"]) {
    const res = await fetch(ctx.connection.url + p);
    out[p] = await res.text();
  }
  return { out, sees: Object.keys(ctx.connection).sort() };
}`

// TestAPI10 checks a Core-held credential per path, and that an address
// whose private switch is off is not reached on this machine.
func TestAPI10(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x','admin')`, admin.ID, admin.Username); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	seen := map[string]string{}
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Get("Authorization")
		mu.Unlock()
		w.Write([]byte("ok"))
	}))
	defer panel.Close()
	core := http.NewServeMux()
	core.HandleFunc("POST /api/plugin-runtime/relay", func(w http.ResponseWriter, r *http.Request) {
		u, status, message := m.VerifyToken(r, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if status != 0 {
			platform.Error(w, status, message)
			return
		}
		m.relayCall(w, r.WithContext(platform.WithUser(r.Context(), u)))
	})
	coreServer := httptest.NewServer(core)
	defer coreServer.Close()
	m.APIBase = func() string { return coreServer.URL }

	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(api10Manifest)}, "main.ts": {Data: []byte(api10Handlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	save := func(internal string) {
		t.Helper()
		cur, _, err := m.Plugin(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		in := ConnectionInput{Revision: cur.Revision, Values: map[string]string{"url": panel.URL, "internal": internal, "appKey": "ptla_app_secret", "clientKey": "ptlc_client_secret"}}
		if w := serve(t, m.saveConnection, "PUT", "/", in, map[string]string{"id": p.ID}); w.Code != 200 {
			t.Fatalf("save: %d %s", w.Code, w.Body)
		}
	}
	call := func() (*httptest.ResponseRecorder, Result) {
		t.Helper()
		w := serve(t, m.call, "POST", "/", CallInput{}, map[string]string{"id": p.ID, "handler": "both"})
		var res Result
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		return w, res
	}

	// 1. The switch off: the panel on this machine is not reached, and
	//    neither key leaves Core.
	save("false")
	w, res := call()
	if res.Error == "" {
		t.Fatalf("a loopback panel with the private switch off was reached: %d %s", w.Code, w.Body)
	}
	if len(seen) != 0 {
		t.Fatalf("requests reached the panel: %v", seen)
	}
	if strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("a key is in the answer: %s", w.Body)
	}

	// 2. The switch on: each part of the API gets its own key, a path under
	//    neither gets none, and the handler never sees either key.
	save("true")
	var outcome string
	db.QueryRow(ctx, `SELECT outcome FROM audit WHERE action='plugin.connection' ORDER BY id DESC LIMIT 1`).Scan(&outcome)
	if !strings.Contains(outcome, "turned on internal") {
		t.Fatalf("the private switch is not in the audit trail: %q", outcome)
	}
	w, res = call()
	if w.Code != 200 || res.Error != "" {
		t.Fatalf("call: %d %s", w.Code, w.Body)
	}
	if seen["/api/application/servers"] != "Bearer ptla_app_secret" || seen["/api/client/servers"] != "Bearer ptlc_client_secret" || seen["/other"] != "" {
		t.Fatalf("credentials by path: %v", seen)
	}
	if strings.Contains(w.Body.String(), "ptla_") || strings.Contains(w.Body.String(), "ptlc_") || strings.Contains(w.Body.String(), "appKey") {
		t.Fatalf("the handler saw a key: %s", w.Body)
	}

	// 3. Whoever may change the address cannot point the saved keys at a
	//    server of their own: a new scheme, host or port keeps no saved
	//    secret. The same address keeps them.
	for _, moved := range []string{"https://attacker.example", strings.Replace(panel.URL, "http://", "https://", 1), panel.URL + "1"} {
		cur, _, _ := m.Plugin(ctx, p.ID)
		in := ConnectionInput{Revision: cur.Revision, Values: map[string]string{"url": moved, "internal": "true"}}
		if w := serve(t, m.saveConnection, "PUT", "/", in, map[string]string{"id": p.ID}); w.Code != 400 || !strings.Contains(w.Body.String(), "enter Application key again") {
			t.Fatalf("moved to %s with the saved keys: %d %s", moved, w.Code, w.Body)
		}
	}
	cur, _, _ := m.Plugin(ctx, p.ID)
	in := ConnectionInput{Revision: cur.Revision, Values: map[string]string{"url": panel.URL + "/", "internal": "true"}}
	if w := serve(t, m.saveConnection, "PUT", "/", in, map[string]string{"id": p.ID}); w.Code != 200 {
		t.Fatalf("the same address: %d %s", w.Code, w.Body)
	}
}
