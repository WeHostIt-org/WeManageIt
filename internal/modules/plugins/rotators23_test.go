package plugins

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"wemanageit/internal/pluginkit"
)

const rotatorManifest = `{"id":"dev.example.tokens","name":"Tokens","version":"1.0.0","publisher":"Example","summary":"API 23 fixture","category":"other","license":"MIT","api":23,
 "handlers":{"check":{"file":"main.ts","export":"check","mode":"read"},"keep":{"file":"main.ts","export":"keep","mode":"write"},"create":{"file":"main.ts","export":"create","mode":"write"},"revoke":{"file":"main.ts","export":"revoke","mode":"write"}},
 "contributes":{"secretRotators":[{"id":"api-token","label":"Example API Token","settings":[{"name":"url","label":"Address","required":true,"egress":true}],"check":"check","create":"create","revoke":"revoke"}]}}`

const rotatorHandlers = `
const ask = async (args, method, token) => {
  const r = await fetch(args.settings.url + "/token", {method, headers: {Authorization: "Bearer " + token}, body: method === "DELETE" ? args.value : undefined});
  if (!r.ok) throw new Error("refused " + token);
  return await r.text();
};
export const keep = async (args, ctx) => {
  const out = {};
  for (const [name, run] of Object.entries({
    store: () => ctx.store.put("kept", args.value), secret: () => ctx.secrets.put("kept", args.value), search: () => ctx.search.upsert("kept", []),
    list: () => ctx.files.list("any"), write: () => ctx.files.write("any", "a", args.value, {}), alert: () => ctx.alerts.raise({key: "k", title: args.value, type: "t"}),
    audit: () => ctx.audit({action: "a", target: args.value}), metrics: () => ctx.metrics.write([])}))
    try { await run(); out[name] = "allowed"; } catch (e) { out[name] = e.message; }
  await ctx.store.get("kept");
  ctx.log("log " + args.value);
  return out;
};
export const check = async (args) => { await ask(args, "GET", args.value); return {}; };
export const create = async (args) => ({value: await ask(args, "POST", args.value)});
export const revoke = async (args) => { await ask(args, "DELETE", args.with); return {}; };
`

// TestSecretRotatorHandlers: Core runs a rotator's handlers where the
// policy says and nowhere else, only for the plugin the rotation began
// with, and nobody else can run them.
func TestSecretRotatorHandlers(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	ctx := context.Background()
	valid := map[string]bool{"token-number-one": true}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !valid[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] {
			w.WriteHeader(401)
			return
		}
		switch r.Method {
		case "POST":
			valid["token-number-two"] = true
			io.WriteString(w, "token-number-two")
		case "DELETE":
			b, _ := io.ReadAll(r.Body)
			delete(valid, string(b))
		}
	}))
	defer provider.Close()
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(rotatorManifest)}, "main.ts": {Data: []byte(rotatorHandlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	list, err := m.SecretRotators(ctx)
	if err != nil || len(list) != 1 || list[0].Plugin != p.ID || list[0].Rotator.ID != "api-token" || list[0].Digest == "" {
		t.Fatalf("rotators: %+v %v", list, err)
	}
	run := func(handler, value, with string, hosts ...string) (json.RawMessage, error) {
		return m.RunSecretRotator(ctx, p.ID, list[0].Digest, handler, map[string]any{"settings": map[string]string{"url": provider.URL}, "value": value, "with": with}, hosts, []string{value, with})
	}
	if _, err = run("check", "token-number-one", "", provider.URL); err != nil {
		t.Fatal(err)
	}
	if _, err = run("check", "token-number-two", "", provider.URL); err == nil || strings.Contains(err.Error(), "token-number-two") {
		t.Fatalf("a token nobody made: %v", err)
	}
	if raw, err := run("create", "token-number-one", "", provider.URL); err != nil || string(raw) != `{"value":"token-number-two"}` {
		t.Fatalf("create: %v", err)
	}
	if _, err = run("revoke", "token-number-one", "token-number-two", provider.URL); err != nil || valid["token-number-one"] || !valid["token-number-two"] {
		t.Fatalf("revoke: %v %v", valid, err)
	}
	if _, err = run("check", "token-number-two", "", "https://other.example.com"); err == nil {
		t.Fatal("a rotator reached a host the policy does not name")
	}
	if _, err = m.RunSecretRotator(ctx, p.ID, "other", "check", map[string]any{}, nil, nil); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("another bundle than it began with: %v", err)
	}
	// It cannot keep the secret, and what it says is not passed on.
	raw, err := run("keep", "token-number-two", "", provider.URL)
	var kept map[string]string
	if err != nil || json.Unmarshal(raw, &kept) != nil || len(kept) != 8 {
		t.Fatalf("keep: %v %s", err, raw)
	}
	for what, said := range kept {
		if !strings.Contains(said, "not for a rotation") {
			t.Errorf("%s: %s", what, said)
		}
	}
	if _, err = run("check", "token-number-one", "", provider.URL); err == nil || strings.Contains(err.Error(), "refused") || !strings.Contains(err.Error(), "not shown") {
		t.Fatalf("a rotator's own words: %v", err)
	}
	// Every other path is refused, also Core's own for Notifications.
	if _, err = m.RunNotify(ctx, NotifyRun{Plugin: p.ID, Handler: "check", Hosts: []string{provider.URL}, Args: map[string]any{"settings": map[string]string{"url": provider.URL}, "value": "token-number-two"}}); err == nil || !strings.Contains(err.Error(), "only WeManageIt runs it") {
		t.Fatalf("another caller: %v", err)
	}
	if _, err = db.Exec(ctx, `UPDATE plugins SET bundle=bundle||'\x00'::bytea WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = run("check", "token-number-two", "", provider.URL); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("a changed plugin: %v", err)
	}
}
