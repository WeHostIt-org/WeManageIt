package plugins

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/pluginkit"
)

// later is an expiry tests' indexes are still fresh at.
var later = time.Now().Add(24 * time.Hour)

func TestFresh(t *testing.T) {
	legacy := &pluginkit.Index{}
	v := func(channel string, serial int64, expires time.Time) *pluginkit.Index {
		return &pluginkit.Index{Channel: channel, Serial: serial, Expires: expires}
	}
	for _, c := range []struct {
		name   string
		x      *pluginkit.Index
		pin    Catalog
		expect string
		want   string
	}{
		{"legacy, first read", legacy, Catalog{}, "", ""},
		{"legacy after a serial", legacy, Catalog{Serial: 3, Channel: "v2"}, "", "rolled back"},
		{"first serial", v("v2", 3, later), Catalog{}, "", ""},
		{"same serial again", v("v2", 3, later), Catalog{Serial: 3, Channel: "v2"}, "", ""},
		{"newer serial", v("v2", 4, later), Catalog{Serial: 3, Channel: "v2"}, "", ""},
		{"older serial", v("v2", 2, later), Catalog{Serial: 3, Channel: "v2"}, "", "rolled back"},
		{"pinned channel", v("stable", 4, later), Catalog{Serial: 3, Channel: "v2"}, "", `"stable" channel`},
		{"expected channel", v("stable", 1, later), Catalog{}, "v2", `"stable" channel`},
		{"expired", v("v2", 4, time.Now().Add(-time.Minute)), Catalog{Serial: 3, Channel: "v2"}, "", "expired"},
	} {
		err := fresh(c.x, c.pin, c.expect)
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	// After the transition, an index without a serial is refused.
	defer func(f func() time.Time) { now = f }(now)
	now = func() time.Time { return legacyUntil.Add(time.Hour) }
	if err := fresh(legacy, Catalog{}, ""); err == nil || !strings.Contains(err.Error(), "refuses") {
		t.Fatalf("legacy after the transition: %v", err)
	}
}

func TestTrustedKeys(t *testing.T) {
	a, _, _ := pluginkit.GenerateKey(rand.Reader)
	b, _, _ := pluginkit.GenerateKey(rand.Reader)
	defer func(r []string) { RevokedKeys = r }(RevokedKeys)
	RevokedKeys = []string{a}
	if got, err := trustedKeys(a + ", " + b); err != nil || got != b {
		t.Fatalf("a revoked key is dropped: %q %v", got, err)
	}
	if _, err := trustedKeys(a); err == nil {
		t.Fatal("a catalog whose only key is revoked must be refused")
	}
}

// A catalog's read token must not follow a redirect to another host, and
// redirects to plain http are refused.
func TestRedirectDropsToken(t *testing.T) {
	var mu sync.Mutex
	got := http.Header{}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = r.Header.Clone()
		mu.Unlock()
		io.WriteString(w, "bundle")
	}))
	defer other.Close()
	var self *httptest.Server
	self = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, other.URL+"/blob", http.StatusFound)
		case "/plain":
			http.Redirect(w, r, "http://catalog.example.com/index.json", http.StatusFound)
		case "/here":
			http.Redirect(w, r, self.URL+"/blob", http.StatusFound)
		case "/blob":
			if r.Header.Get("PRIVATE-TOKEN") == "" {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, "bundle")
		}
	}))
	defer self.Close()
	m := &Module{HTTP: &http.Client{Timeout: 10 * time.Second}}
	ctx := context.Background()
	for _, typ := range []string{"deploy", "private", "bearer"} {
		if _, err := m.fetch(ctx, self.URL+"/away", 100, access{self.URL + "/index.json", "read-token", typ}); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		for _, h := range []string{"Deploy-Token", "Private-Token", "Authorization"} {
			if got.Get(h) != "" {
				t.Errorf("%s token followed a redirect to another host in %s", typ, h)
			}
		}
		mu.Unlock()
	}
	// On the same host the token is kept.
	if b, err := m.fetch(ctx, self.URL+"/here", 100, access{self.URL + "/index.json", "read-token", "private"}); err != nil || string(b) != "bundle" {
		t.Fatalf("same-host redirect: %q %v", b, err)
	}
	if _, err := m.fetch(ctx, self.URL+"/plain", 100, access{self.URL + "/index.json", "read-token", "deploy"}); err == nil || !strings.Contains(err.Error(), "not https") {
		t.Fatalf("a redirect to http must be refused: %v", err)
	}
}

// A catalog refuses an older serial, another channel, an index without a
// serial once it had one, and an expired index; an index that expires
// while stored stops offering plugins but keeps their IDs.
func TestCatalogRollback(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	b := helloBundle(t, "1.0.0", "export const ping = () => ({});")
	packed, _ := b.Pack()
	pub, priv, _ := pluginkit.GenerateKey(rand.Reader)
	entry := pluginkit.Entry{Manifest: *b.Manifest, Bundle: "hello.wmip", SHA256: pluginkit.SHA256(packed), Size: len(packed)}
	var mu sync.Mutex
	var index []byte
	var sig string
	publish := func(x pluginkit.Index) {
		x.Name, x.Plugins = "Example", []pluginkit.Entry{entry}
		raw, _ := json.Marshal(x)
		s, _ := pluginkit.Sign(raw, priv)
		mu.Lock()
		index, sig = raw, s
		mu.Unlock()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/index.json":
			w.Write(index)
		case "/index.json.sig":
			io.WriteString(w, sig)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	publish(pluginkit.Index{Channel: "v2", Serial: 5, Expires: later})
	w := serve(t, m.addCatalog, "POST", "/", CatalogInput{Name: "Example", URL: srv.URL + "/index.json", PublicKey: pub}, nil)
	if w.Code != 200 {
		t.Fatalf("add catalog: %d %s", w.Code, w.Body)
	}
	var added map[string]string
	json.Unmarshal(w.Body.Bytes(), &added)
	refresh := func() error {
		c, err := m.catalog(ctx, added["id"])
		if err != nil {
			t.Fatal(err)
		}
		return m.refresh(ctx, c)
	}
	for name, x := range map[string]pluginkit.Index{
		"older serial":  {Channel: "v2", Serial: 4, Expires: later},
		"other channel": {Channel: "stable", Serial: 6, Expires: later},
		"no serial":     {},
		"expired":       {Channel: "v2", Serial: 6, Expires: time.Now().Add(-time.Hour)},
	} {
		publish(x)
		if err := refresh(); err == nil {
			t.Errorf("%s: expected a refusal", name)
		}
	}
	publish(pluginkit.Index{Channel: "v2", Serial: 7, Expires: later})
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	if c, _ := m.catalog(ctx, added["id"]); c.Serial != 7 || c.Channel != "v2" || c.Expires == nil {
		t.Fatalf("pinned: %+v", c)
	}
	offers, _, _, err := m.Offers(ctx)
	if err != nil || len(offers) != 1 {
		t.Fatalf("offers: %+v %v", offers, err)
	}

	defer func(f func() time.Time) { now = f }(now)
	now = func() time.Time { return later.Add(time.Hour) }
	offers, _, notes, err := m.Offers(ctx)
	if err != nil || len(offers) != 0 || !strings.Contains(strings.Join(notes, "\n"), "Example's index expired") {
		t.Fatalf("an expired index offers nothing: %+v %v %v", offers, notes, err)
	}
}

// Installing an older version than the installed one needs
// allowDowngrade.
func TestDowngradeRefused(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	stage := func(version string) InstallInput {
		b := helloBundle(t, version, "export const ping = () => ({});")
		packed, _ := b.Pack()
		w := serve(t, m.upload, "POST", "/", packed, nil)
		if w.Code != 200 {
			t.Fatalf("upload %s: %d %s", version, w.Code, w.Body)
		}
		var up Upload
		json.Unmarshal(w.Body.Bytes(), &up)
		return InstallInput{Source: up.Source, ID: up.Manifest.ID, Version: version, Digest: up.Digest}
	}
	run := func(in InstallInput) error {
		raw, _ := json.Marshal(installPayload{InstallInput: in, Tier: TierLocal, SourceName: "Uploaded file", Actor: "admin"})
		return m.runInstall(ctx, raw, io.Discard)
	}
	if err := run(stage("1.1.0")); err != nil {
		t.Fatal(err)
	}
	old := stage("1.0.0")
	if w := serve(t, m.install, "POST", "/", old, nil); w.Code != 409 || !strings.Contains(w.Body.String(), "downgrade") {
		t.Fatalf("a downgrade must be refused: %d %s", w.Code, w.Body)
	}
	if err := run(old); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("a queued downgrade must be refused: %v", err)
	}
	old.AllowDowngrade = true
	if err := run(old); err != nil {
		t.Fatalf("an explicit downgrade: %v", err)
	}
	if p, _, err := m.Plugin(ctx, old.ID); err != nil || p.Version != "1.0.0" {
		t.Fatalf("downgraded: %+v %v", p, err)
	}
}
