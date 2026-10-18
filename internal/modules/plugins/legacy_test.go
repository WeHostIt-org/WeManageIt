package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"wemanageit/internal/pluginkit"
)

// pbsManifest has the Proxmox Backup Server plugin's connection and install
// step, so the hand-over from the built-in integration is checked without
// the plugin repository. WMI_TEST_PBS_PLUGIN names the real plugin's
// directory to install that instead.
const pbsManifest = `{
 "id":"wemanageit.pbs","name":"Proxmox Backup Server","version":"1.0.0","publisher":"WeHostIt","summary":"PBS","category":"storage","license":"AGPL-3.0-only","api":4,
 "connection":{"multiple":true,"test":"test","fields":[
  {"id":"url","label":"Address","type":"url","required":true},
  {"id":"tokenId","label":"API token ID","type":"text","required":true},
  {"id":"tokenSecret","label":"Token secret","type":"secret","required":true},
  {"id":"fingerprint","label":"Certificate fingerprint","type":"fingerprint"},
  {"id":"allowChanges","label":"Allow changes","type":"boolean"},
  {"id":"server","label":"Reach PBS through","type":"agent"}]},
 "egress":["{url} pin {fingerprint} via {server}"],
 "host":["legacy"],
 "install":"importLegacy",
 "handlers":{
  "test":{"file":"legacy.ts","export":"test","mode":"read"},
  "importLegacy":{"file":"legacy.ts","export":"importLegacy","mode":"job","timeout":600,"label":"Carry over"}},
 "page":{"title":"PBS","tabs":[{"id":"overview","label":"Overview","sections":[{"type":"facts","source":"test","items":[{"key":"ok","label":"OK"}]}]}]}
}`

const pbsHandlers = `
export function test() { return { ok: true }; }
export async function importLegacy(_, ctx) {
  const tables = await ctx.legacy.tables();
  if (!tables.includes("pbs_servers")) return { message: "Nothing to carry over" };
  const lines = [];
  for (const s of await ctx.legacy.rows("pbs_servers")) {
    const values = { url: s.url, tokenId: s.token_id, tokenSecret: await ctx.legacy.unseal(s.token_secret) };
    if (s.fingerprint) values.fingerprint = s.fingerprint;
    const { created } = await ctx.legacy.connection(s.id, s.name, values);
    lines.push(s.name + ": " + created);
  }
  return { message: lines.join("\n") };
}
`

// TestLegacyPBS checks that servers the built-in Proxmox Backup Server
// integration saved are reported as waiting for the plugin, and that
// installing it recreates each as a connection under its old ID with its
// secret and fingerprint, once.
func TestLegacyPBS(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	ctx := context.Background()
	m.Host = Host{Legacy: map[string]string{"wemanageit.pangolin": "pangolin_", "wemanageit.pbs": "pbs_"}}

	// Nothing kept: nothing reported.
	if w := serve(t, m.legacyState, "GET", "/", nil, nil); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("legacy state without tables: %d %s", w.Code, w.Body)
	}
	// The table exactly as the built-in integration created it.
	const id = "6c2f0e4a-1b2c-4d5e-8f90-a1b2c3d4e5f6"
	fingerprint := strings.Repeat("ab", 32)
	for _, s := range []string{
		`CREATE TABLE IF NOT EXISTS pbs_servers(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,token_id text NOT NULL,
 token_secret text NOT NULL,fingerprint text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),
 discovered_at timestamptz,inventory jsonb,last_error text NOT NULL DEFAULT '')`,
	} {
		if _, err := db.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO pbs_servers(id,name,url,token_id,token_secret,fingerprint,inventory) VALUES($1,'pbs-01','https://pbs.example.org:8007','wemanageit@pbs!audit',$2,$3,'{"datastores":[{"name":"store1"}]}')`,
		id, m.Vault.Seal("audit-secret"), fingerprint); err != nil {
		t.Fatal(err)
	}
	var states []LegacyState
	w := serve(t, m.legacyState, "GET", "/", nil, nil)
	json.Unmarshal(w.Body.Bytes(), &states)
	if len(states) != 1 || states[0] != (LegacyState{Plugin: "wemanageit.pbs", Rows: 1}) {
		t.Fatalf("waiting for the plugin: %s", w.Body)
	}

	var plugin fs.FS = fstest.MapFS{"plugin.json": {Data: []byte(pbsManifest)}, "legacy.ts": {Data: []byte(pbsHandlers)}}
	if dir := os.Getenv("WMI_TEST_PBS_PLUGIN"); dir != "" {
		plugin = os.DirFS(dir)
	}
	b, err := pluginkit.Load(plugin)
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	// Only an official plugin reads what was kept; the catalog makes it one.
	db.Exec(ctx, `UPDATE plugins SET tier='official' WHERE id=$1`, p.ID)
	var log bytes.Buffer
	m.afterInstall(ctx, b.Manifest, "admin", &log)
	m.afterInstall(ctx, b.Manifest, "admin", &log)
	if !strings.Contains(log.String(), "pbs-01") || strings.Count(log.String(), "pbs-01") != 2 {
		t.Fatalf("install step: %q", log.String())
	}

	var name string
	var sealed string
	if err := db.QueryRow(ctx, `SELECT name,connection FROM plugin_connections WHERE id=$1 AND plugin='wemanageit.pbs'`, id).Scan(&name, &sealed); err != nil {
		t.Fatalf("connection under the old ID: %v", err)
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]string
	json.Unmarshal([]byte(raw), &values)
	if name != "pbs-01" || values["url"] != "https://pbs.example.org:8007" || values["tokenId"] != "wemanageit@pbs!audit" ||
		values["tokenSecret"] != "audit-secret" || values["fingerprint"] != fingerprint || values["allowChanges"] == "true" {
		t.Fatalf("carried-over connection: %s %v", name, values)
	}
	var count int
	db.QueryRow(ctx, `SELECT count(*) FROM plugin_connections WHERE plugin='wemanageit.pbs'`).Scan(&count)
	if count != 1 {
		t.Fatalf("installing again must not duplicate connections: %d", count)
	}
	// The kept table stays, and the report says the plugin has it.
	states = nil
	w = serve(t, m.legacyState, "GET", "/", nil, nil)
	json.Unmarshal(w.Body.Bytes(), &states)
	if len(states) != 1 || states[0] != (LegacyState{Plugin: "wemanageit.pbs", Rows: 1, Installed: true, Connections: 1}) {
		t.Fatalf("carried over: %s", w.Body)
	}
}
