package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

const cutoverManifest = `{"id":"dev.example.dns","name":"DNS","version":"1.0.0","publisher":"Example","summary":"API 12 fixture","category":"dns","license":"MIT","api":12,
 "connection":{"multiple":true,"fields":[{"id":"label","label":"Label","type":"text"}]},
 "contributes":{"cutover":{"label":"DNS records","records":"records","apply":"apply","maintenance":"maintenance"}},
 "handlers":{"records":{"file":"main.ts","export":"records","mode":"read"},"apply":{"file":"main.ts","export":"apply","mode":"write"},
  "maintenance":{"file":"main.ts","export":"maintenance","mode":"write"}}}`

const cutoverHandlers = `
export const records = () => ({ zones: [{ id: "z1", name: "example.com", records: [{ id: "r1", type: "A", name: "a.example.com", content: "203.0.113.1", ttl: 60, outside: true }] }] });
export const apply = (args) => ({ results: args.changes.map((c) => ({ zone: c.zone, id: c.id, ok: true, content: c.to, ttl: 60, error: "" })) });
export const maintenance = () => ({});`

// TestCutoverCoreOnly (review L4): cutover handlers run only when
// Recovery runs them through Core; the call route refuses each.
func TestCutoverCoreOnly(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3) ON CONFLICT DO NOTHING`, admin.ID, admin.Username, admin.Role); err != nil {
		t.Fatal(err)
	}
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(cutoverManifest)}, "main.ts": {Data: []byte(cutoverHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"records", "apply", "maintenance"} {
		if b.Manifest.CoreContribution(h) != "cutover" || !b.Manifest.ContributionHandlers()[h] {
			t.Fatalf("%s is not Core-only", h)
		}
	}
	p := installBundle(t, m, b)
	raw, _ := json.Marshal(NamedConnectionInput{Name: "Edge", Values: map[string]string{"label": "x"}})
	r := httptest.NewRequest("POST", "/", bytes.NewReader(raw)).WithContext(platform.WithUser(ctx, admin))
	r.SetPathValue("id", p.ID)
	w := httptest.NewRecorder()
	m.saveNamedConnection(w, r)
	var saved struct{ ID string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
		t.Fatalf("connection: %d %s", w.Code, w.Body)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), admin)))
	}))
	defer core.Close()
	for _, h := range []string{"records", "apply", "maintenance"} {
		body, _ := json.Marshal(CallInput{Connection: saved.ID, Args: map[string]any{"key": "k", "on": true, "changes": []any{}}})
		res, err := http.Post(core.URL+"/api/plugins/"+p.ID+"/call/"+h, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		_, _ = out.ReadFrom(res.Body)
		res.Body.Close()
		if strings.Contains(out.String(), "zones") || !strings.Contains(out.String(), "only WeManageIt runs it") {
			t.Fatalf("calling %s: %d %s", h, res.StatusCode, out.String())
		}
	}
	provider := p.ID + "|" + saved.ID
	zones, err := m.CutoverRecords(ctx, provider)
	if err != nil || len(zones) != 1 {
		t.Fatalf("Core's records: %+v %v", zones, err)
	}
	results, err := m.CutoverApply(ctx, provider, "k", []CutoverChange{{Zone: "z1", ID: "r1", Type: "A", Name: "a.example.com", From: "203.0.113.1", To: "203.0.113.2"}})
	if err != nil || len(results) != 1 || !results[0].OK {
		t.Fatalf("Core's apply: %+v %v", results, err)
	}
	if err := m.CutoverMaintenance(ctx, provider, "k", true, nil); err != nil {
		t.Fatal(err)
	}
}
