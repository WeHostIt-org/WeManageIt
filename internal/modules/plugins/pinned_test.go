package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

func TestCheckRoutes(t *testing.T) {
	m := &pluginkit.Manifest{API: 4, Egress: []string{"{url} pin {pin} via {server}"}}
	fp := strings.Repeat("ab", 32)
	for values, ok := range map[[3]string]bool{
		{"https://a.example", fp, ""}:      true,
		{"https://a.example", "", "env-1"}: true,
		{"https://a.example", "", ""}:      true,
		{"https://a.example", fp, "env-1"}: false,
	} {
		err := checkRoutes(m, map[string]string{"url": values[0], "pin": values[1], "server": values[2]})
		if (err == nil) != ok {
			t.Errorf("%v: %v", values, err)
		}
	}
}

// TestPinnedHost runs a handler against a service with a self-signed
// certificate: Core relays its requests and trusts only the pinned
// certificate, and the handler cannot reach the host itself.
func TestPinnedHost(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,role,password_hash) VALUES($1,'admin','admin','')`, admin.ID); err != nil {
		t.Fatal(err)
	}
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("hello from " + r.URL.Path + " with " + r.Header.Get("X-Key")))
	}))
	defer service.Close()
	sum := sha256.Sum256(service.Certificate().Raw)
	pin := hex.EncodeToString(sum[:])
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		u, status, message := m.VerifyToken(r, token)
		if status != 0 {
			platform.Error(w, status, message)
			return
		}
		m.relayCall(w, r.WithContext(platform.WithUser(r.Context(), u)))
	}))
	defer core.Close()
	m.APIBase = func() string { return core.URL }

	manifest := `{"id":"dev.example.pinned","name":"Pinned","version":"1.0.0","publisher":"Example","summary":"Self-signed","category":"other","license":"MIT","api":4,
	 "connection":{"fields":[{"id":"url","label":"Address","type":"url","required":true},{"id":"pin","label":"Certificate fingerprint","type":"fingerprint"}]},
	 "egress":["{url} pin {pin}"],
	 "handlers":{"hello":{"file":"main.ts","export":"hello","mode":"read"}}}`
	handlers := `export async function hello(_, ctx) {
  const res = await fetch(ctx.connection.url + "/hello", { headers: { "X-Key": "k1" } });
  return { status: res.status, text: await res.text() };
}`
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(manifest)}, "main.ts": {Data: []byte(handlers)}})
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	save := func(fp string) int {
		w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"url": service.URL, "pin": fp}, Revision: p.Revision}, map[string]string{"id": p.ID})
		if w.Code == 200 {
			p.Revision++
		}
		return w.Code
	}
	run := func() Result {
		t.Helper()
		res, err := m.Run(platform.WithUser(ctx, admin), p.ID, "hello", nil)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if code := save("not a fingerprint"); code != 400 {
		t.Fatalf("an invalid fingerprint must be refused: %d", code)
	}
	// Entered with colons and in capitals, as certificate viewers show it.
	var colons []string
	for i := 0; i < len(pin); i += 2 {
		colons = append(colons, strings.ToUpper(pin[i:i+2]))
	}
	if code := save(strings.Join(colons, ":")); code != 200 {
		t.Fatalf("connection: %d", code)
	}
	if res := run(); res.Error != "" || string(res.Result) != `{"status":200,"text":"hello from /hello with k1"}` {
		t.Fatalf("pinned: %s %s %s", res.Result, res.Error, res.Logs)
	}
	other := sha256.Sum256([]byte("another certificate"))
	if code := save(hex.EncodeToString(other[:])); code != 200 {
		t.Fatalf("connection: %d", code)
	}
	if res := run(); !strings.Contains(res.Error, "is not the pinned one") {
		t.Fatalf("a different certificate must be refused: %s %s", res.Result, res.Error)
	}
	// Without a pin the host is reached directly, and Deno does not trust
	// the self-signed certificate.
	if code := save(""); code != 200 {
		t.Fatalf("connection: %d", code)
	}
	if res := run(); res.Error == "" {
		t.Fatalf("an unpinned self-signed host must fail: %s", res.Result)
	}
}
