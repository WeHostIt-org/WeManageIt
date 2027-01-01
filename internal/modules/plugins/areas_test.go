package plugins

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// areaBundle is an API 9 plugin whose manifest suggests area ("" for none).
func areaBundle(t *testing.T, version, area string) *pluginkit.Bundle {
	t.Helper()
	suggest := ""
	if area != "" {
		suggest = `"area":"` + area + `",`
	}
	api := "9"
	if area == pluginkit.AreaOwn {
		api, suggest = "25", suggest+`"ownArea":{"title":"Placed","line":"A place of its own"},`
	}
	manifest := `{"id":"dev.example.placed","name":"Placed","version":"` + version + `","publisher":"Example","summary":"Has a place","category":"other","license":"MIT","api":` + api + `,` + suggest + `
	 "connection":{"fields":[]},"egress":[],
	 "handlers":{"ping":{"file":"main.ts","export":"ping","mode":"read"}},
	 "page":{"title":"Placed","tabs":[{"id":"main","label":"Main","sections":[{"type":"facts","source":"ping","items":[{"key":"hello","label":"Hello"}]}]}]}}`
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(manifest)}, "main.ts": {Data: []byte(`export async function ping() { return {} }`)}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPluginArea(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	// The test schema's audit table is minimal; give it what AuditTx writes.
	if _, err := db.Exec(ctx, `ALTER TABLE audit ADD COLUMN IF NOT EXISTS actor_id text, ADD COLUMN IF NOT EXISTS category text, ADD COLUMN IF NOT EXISTS address text, ADD COLUMN IF NOT EXISTS details jsonb`); err != nil {
		t.Fatal(err)
	}
	where := func(p Installed) string { return p.Area + "/" + p.AreaChosen + "/" + p.SuggestedArea }

	// Without a suggestion a plugin is under Integrations only.
	hello := installBundle(t, m, helloBundle(t, "1.0.0", `export async function ping() { return {} }`))
	if where(hello) != "integrations//integrations" {
		t.Fatalf("hello: %s", where(hello))
	}
	p := installBundle(t, m, areaBundle(t, "1.0.0", "infrastructure"))
	if where(p) != "infrastructure//infrastructure" {
		t.Fatalf("suggested: %s", where(p))
	}

	put := func(user platform.User, area string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(AreaInput{Area: area})
		req := httptest.NewRequest("PUT", "/api/plugins/"+p.ID+"/area", strings.NewReader(string(raw))).WithContext(platform.WithUser(ctx, user))
		req.SetPathValue("id", p.ID)
		w := httptest.NewRecorder()
		m.saveArea(w, req)
		return w
	}
	read := func() Installed {
		got, _, err := m.Plugin(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	// Only administrators choose, as for the plugin's connection.
	for _, role := range []string{"operator", "viewer"} {
		if w := put(platform.User{ID: platform.ID(), Username: role, Role: role}, "observe"); w.Code != 403 {
			t.Fatalf("%s: %d %s", role, w.Code, w.Body)
		}
	}
	for _, bad := range []string{"", "Observe", "settings", "plugin"} {
		if w := put(admin, bad); w.Code != 400 {
			t.Fatalf("%q: %d %s", bad, w.Code, w.Body)
		}
	}
	if w := put(admin, "observe"); w.Code != 200 {
		t.Fatalf("observe: %d %s", w.Code, w.Body)
	} else {
		var out Installed
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if where(out) != "observe/observe/infrastructure" {
			t.Fatalf("answer: %s", where(out))
		}
	}
	if got := read(); where(got) != "observe/observe/infrastructure" {
		t.Fatalf("chosen: %s", where(got))
	}
	var before, after string
	if err := db.QueryRow(ctx, `SELECT details->'before'->>'area', details->'after'->>'area' FROM audit WHERE action='plugin.area' AND resource=$1 AND actor='admin' ORDER BY id DESC LIMIT 1`, p.ID).Scan(&before, &after); err != nil || before != "infrastructure" || after != "observe" {
		t.Fatalf("audit: %q %q %v", before, after, err)
	}

	// An update keeps the choice.
	p = installBundle(t, m, areaBundle(t, "1.1.0", "status"))
	if where(p) != "observe/observe/status" {
		t.Fatalf("after update: %s", where(p))
	}
	// Choosing the suggestion follows the manifest again.
	if w := put(admin, "status"); w.Code != 200 {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}
	var stored string
	_ = db.QueryRow(ctx, `SELECT area FROM plugins WHERE id=$1`, p.ID).Scan(&stored)
	if got := read(); where(got) != "status//status" || stored != "" {
		t.Fatalf("follows: %s, stored %q", where(got), stored)
	}
	p = installBundle(t, m, areaBundle(t, "1.2.0", "incidents"))
	if where(p) != "incidents//incidents" {
		t.Fatalf("follows the update: %s", where(p))
	}
	// Integrations only.
	if w := put(admin, "integrations"); w.Code != 200 {
		t.Fatalf("integrations: %d %s", w.Code, w.Body)
	}
	if got := read(); where(got) != "integrations/integrations/incidents" {
		t.Fatalf("integrations only: %s", where(got))
	}
	// A choice this Core does not know falls back to the suggestion.
	if _, err := db.Exec(ctx, `UPDATE plugins SET area='retired' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	if got := read(); where(got) != "incidents//incidents" {
		t.Fatalf("unknown choice: %s", where(got))
	}
	// Only a plugin that declares an area of its own (API 25) can have one.
	if w := put(admin, pluginkit.AreaOwn); w.Code != 400 {
		t.Fatalf("own: %d %s", w.Code, w.Body)
	}
	own := areaBundle(t, "1.3.0", pluginkit.AreaOwn)
	p = installBundle(t, m, own)
	if where(p) != "own//own" {
		t.Fatalf("own: %s", where(p))
	}
	if w := put(admin, "observe"); w.Code != 200 {
		t.Fatalf("own, moved: %d %s", w.Code, w.Body)
	}
	if got := read(); where(got) != "observe/observe/own" {
		t.Fatalf("own, moved: %s", where(got))
	}
	if w := put(admin, pluginkit.AreaOwn); w.Code != 200 {
		t.Fatalf("own again: %d %s", w.Code, w.Body)
	}
	if got := read(); where(got) != "own//own" {
		t.Fatalf("own again: %s", where(got))
	}
	// A plugin that is not installed.
	req := httptest.NewRequest("PUT", "/", strings.NewReader(`{"area":"status"}`)).WithContext(platform.WithUser(ctx, admin))
	req.SetPathValue("id", "dev.example.missing")
	w := httptest.NewRecorder()
	m.saveArea(w, req)
	if w.Code != 404 {
		t.Fatalf("missing: %d", w.Code)
	}
}

// TestUnknownCategoryInstalls: a category this Core does not know (a newer
// Core's) installs, kept as written and shelved as other.
func TestUnknownCategoryInstalls(t *testing.T) {
	m, _ := testModule(t)
	manifest := `{"id":"dev.example.games","name":"Games","version":"1.0.0","publisher":"Example","summary":"Plays","category":"games","license":"MIT","api":1,
	 "connection":{"fields":[]},"egress":[],"handlers":{"ping":{"file":"main.ts","export":"ping","mode":"read"}}}`
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(manifest)}, "main.ts": {Data: []byte(`export async function ping() { return {} }`)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	if p.Manifest.Category != "games" || pluginkit.CategoryOf(p.Manifest.Category) != "other" {
		t.Fatalf("category %q", p.Manifest.Category)
	}
	w := serve(t, m.marketplace, "GET", "/api/marketplace", nil, nil)
	var market Market
	if err := json.Unmarshal(w.Body.Bytes(), &market); err != nil || w.Code != 200 || len(market.Categories) != len(pluginkit.CategoryList) {
		t.Fatalf("marketplace: %d %v", w.Code, err)
	}
	// Uploads work without an official catalog, and the Marketplace says why
	// there are no official plugins.
	if m.OfficialURL != "" || !strings.Contains(strings.Join(market.Notes, " "), "WMI_OFFICIAL_CATALOG_URL") {
		t.Fatalf("official catalog %q, notes %v", m.OfficialURL, market.Notes)
	}
}
