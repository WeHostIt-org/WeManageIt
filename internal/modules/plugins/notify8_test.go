package plugins

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"wemanageit/internal/pluginkit"
)

// TestNotifyHandlers runs an API 8 plugin's handlers as Notifications
// does: without a connection, reaching only the hosts it is given, and
// with secrets kept out of its errors.
func TestNotifyHandlers(t *testing.T) {
	m, _ := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	ctx := context.Background()
	var got string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = r.Header.Get("Authorization") + " " + string(b)
		io.WriteString(w, `{"ok":true}`)
	}))
	defer relay.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"leak":true}`) }))
	defer other.Close()

	manifest, err := os.ReadFile("../../pluginkit/testdata/notify/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	code := `export const poll = (args) => ({events: [{type: "panel.server.offline", title: "seen " + (args.state?.n ?? 0)}], state: {n: (args.state?.n ?? 0) + 1}});
export const map = () => ({events: []});
export const send = async (args) => {
  const r = await fetch(args.fields.url, {method: "POST", headers: {Authorization: "Bearer " + args.fields.token}, body: args.message.title});
  if (args.message.title === "fail") throw new Error("refused with token " + args.fields.token);
  if (args.message.title === "other") await fetch(` + "`" + other.URL + "`" + `);
  return {status: r.status};
};`
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: manifest}, "handlers/main.ts": {Data: []byte(code)}, "docs/setup.md": {Data: []byte("1. Create an API key.")}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)

	list, err := m.NotifyPlugins(ctx)
	if err != nil || len(list) != 1 || list[0].ID != p.ID || len(list[0].Notify.Providers) != 1 || list[0].Setup["docs/setup.md"] != "1. Create an API key." {
		t.Fatalf("notify plugins: %+v %v", list, err)
	}

	// A poll needs no connection and no network.
	raw, err := m.RunNotify(ctx, NotifyRun{Plugin: p.ID, Handler: "poll", Args: map[string]any{"settings": map[string]any{}, "state": map[string]any{"n": 2}}})
	if err != nil || !strings.Contains(string(raw), `"seen 2"`) || !strings.Contains(string(raw), `"n":3`) {
		t.Fatalf("poll: %s %v", raw, err)
	}

	// Send reaches the Channel's host.
	send := func(title string) (json.RawMessage, error) {
		return m.RunNotify(ctx, NotifyRun{Plugin: p.ID, Handler: "send", Hosts: []string{relay.URL}, Secrets: []string{"tok-secret-99"},
			Args: map[string]any{"message": map[string]any{"title": title}, "fields": map[string]any{"url": relay.URL, "token": "tok-secret-99"}}})
	}
	if raw, err := send("hello"); err != nil || string(raw) != `{"status":200}` || got != "Bearer tok-secret-99 hello" {
		t.Fatalf("send: %s %v (%q)", raw, err, got)
	}
	// No other host, and secrets never leave in errors.
	if _, err := send("other"); err == nil {
		t.Fatal("a provider reached a host its Channel does not name")
	}
	if _, err := send("fail"); err == nil || strings.Contains(err.Error(), "tok-secret-99") || !strings.Contains(err.Error(), "refused with token ••••") {
		t.Fatalf("error: %v", err)
	}
	if _, err := m.RunNotify(ctx, NotifyRun{Plugin: p.ID, Handler: "send", Hosts: []string{"*.example.com"}}); err == nil {
		t.Fatal("a wildcard host must be refused")
	}

	for in, want := range map[string]string{"https://relay.example/x": "relay.example:443", "http://10.0.0.5:8080": "10.0.0.5:8080", "relay.example": "relay.example:443"} {
		if hp, err := NotifyHost(in); err != nil || hp != want {
			t.Errorf("%s: %s %v", in, hp, err)
		}
	}
	for _, bad := range []string{"", "ftp://x", "https://user:pw@x", "a b", "x/y"} {
		if _, err := NotifyHost(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}
