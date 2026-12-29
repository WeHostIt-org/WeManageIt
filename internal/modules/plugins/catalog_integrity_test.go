package plugins

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

// Every catalog, not only the official one, is read again on a schedule: not
// before it is due, sooner after a failure, and one that fails does not hold
// up the next.
func TestCatalogsRefreshOnSchedule(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	pub, priv, _ := pluginkit.GenerateKey(rand.Reader)
	var serial, reads atomic.Int64
	var down atomic.Bool
	serial.Store(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if name == "a" && down.Load() {
			w.WriteHeader(503)
			return
		}
		raw, _ := json.Marshal(pluginkit.Index{Name: name, Channel: "stable", Serial: serial.Load(), Expires: later, Plugins: []pluginkit.Entry{}})
		if file == "index.json" {
			reads.Add(1)
			w.Write(raw)
			return
		}
		sig, _ := pluginkit.Sign(raw, priv)
		io.WriteString(w, sig)
	}))
	defer srv.Close()
	ids := map[string]string{}
	for _, name := range []string{"a", "b"} {
		w := serve(t, m.addCatalog, "POST", "/", CatalogInput{Name: name, URL: srv.URL + "/" + name + "/index.json", PublicKey: pub, Tier: TierPrivate}, nil)
		var added map[string]string
		if json.Unmarshal(w.Body.Bytes(), &added); w.Code != 200 {
			t.Fatalf("add %s: %d %s", name, w.Code, w.Body)
		}
		ids[name] = added["id"]
	}
	age := func(d time.Duration) {
		t.Helper()
		if _, err := m.DB.Exec(ctx, `UPDATE plugin_catalogs SET checked_at=now()-make_interval(secs=>$1::float8) WHERE NOT official`, d.Seconds()); err != nil {
			t.Fatal(err)
		}
	}
	want := func(when, name string, serial int64, failed bool) {
		t.Helper()
		c, err := m.catalog(ctx, ids[name])
		if err != nil || c.Serial != serial || (c.Error != "") != failed {
			t.Fatalf("%s: %s has serial %d, error %q, %v; want %d, failed %v", when, name, c.Serial, c.Error, err, serial, failed)
		}
	}
	serial.Store(2)
	reads.Store(0)
	age(refreshAfter - time.Minute)
	m.refreshDue(ctx)
	if reads.Load() != 0 {
		t.Fatal("a catalog was read before it was due")
	}
	down.Store(true)
	age(refreshAfter + time.Minute)
	m.refreshDue(ctx)
	want("one down", "a", 1, true)
	want("one down", "b", 2, false)
	// A failure is not retried at once, but before the next regular read.
	down.Store(false)
	reads.Store(0)
	m.refreshDue(ctx)
	if reads.Load() != 0 {
		t.Fatal("a failed catalog was read again at once")
	}
	serial.Store(3)
	age(retryAfter + time.Minute)
	m.refreshDue(ctx)
	want("back", "a", 3, false)
	want("back", "b", 2, false)
	// Two Core replicas read a due catalog once between them.
	age(refreshAfter + time.Minute)
	reads.Store(0)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); m.refreshDue(ctx) }()
	}
	wg.Wait()
	if n := reads.Load(); n != 2 {
		t.Fatalf("two replicas read two catalogs %d times", n)
	}
	// A catalog from before checks were recorded is due by its last read.
	if _, err := m.DB.Exec(ctx, `UPDATE plugin_catalogs SET checked_at=NULL,fetched_at=now()-interval '7 hours' WHERE NOT official`); err != nil {
		t.Fatal(err)
	}
	serial.Store(4)
	m.refreshDue(ctx)
	want("upgraded", "a", 4, false)
	want("upgraded", "b", 4, false)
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

// An index larger than WeManageIt reads is refused before it is parsed,
// with the limit in the message, whether or not the answer says its size.
func TestIndexLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/declared/index.json" {
			w.Header().Set("Content-Length", strconv.Itoa(maxIndex+1))
		}
		w.(http.Flusher).Flush() // without a declared size, the body is chunked
		chunk := make([]byte, 1<<20)
		for n := 0; n <= maxIndex; n += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		w.Write([]byte("x"))
	}))
	defer srv.Close()
	m := &Module{HTTP: &http.Client{Timeout: 30 * time.Second}}
	pub, _, _ := pluginkit.GenerateKey(rand.Reader)
	for _, path := range []string{"/declared/index.json", "/chunked/index.json"} {
		_, err := m.load(context.Background(), access{url: srv.URL + path}, pub)
		if err == nil || !strings.Contains(err.Error(), "larger than the 64 MiB WeManageIt reads") {
			t.Errorf("%s: %v", path, err)
		}
	}
	if sizeLabel(4<<10) != "4 KiB" || sizeLabel(10) != "10 bytes" {
		t.Fatal(sizeLabel(4<<10), sizeLabel(10))
	}
}

// The official catalog reads v3. While v3 has no index yet it reads the
// frozen v2 beside it, installing v2's bundles from v2's address and
// showing v2's note asking to update; once v3 is read, v2 never is again.
// A truncated or tampered index is refused and the last one is kept.
func TestOfficialV3(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	b := helloBundle(t, "1.0.0", "export const ping = () => ({});")
	packed, _ := b.Pack()
	pub, priv, _ := pluginkit.GenerateKey(rand.Reader)
	hello := pluginkit.Entry{Manifest: *b.Manifest, Bundle: "hello.wmip", SHA256: pluginkit.SHA256(packed), Size: len(packed)}
	note := pluginkit.Entry{Manifest: pluginkit.Manifest{ID: "wemanageit.newer-plugins", Name: "Newer plugins", Version: "1.0.0", API: 999}}
	var mu sync.Mutex
	files := map[string][]byte{}
	publish := func(channel string, serial int64, entries ...pluginkit.Entry) []byte {
		raw, _ := json.Marshal(pluginkit.Index{Name: "WeManageIt", Channel: channel, Serial: serial, Expires: later, Plugins: entries})
		sig, _ := pluginkit.Sign(raw, priv)
		mu.Lock()
		files["/catalog/"+channel+"/index.json"], files["/catalog/"+channel+"/index.json.sig"] = raw, []byte(sig)
		mu.Unlock()
		return raw
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if b, ok := files[r.URL.Path]; ok {
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	m.OfficialURL, m.OfficialKey = srv.URL+"/catalog/v3/index.json", pub
	official := func() Catalog {
		c, err := m.catalog(ctx, OfficialID)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// v3 is not published yet: the frozen v2 is read.
	publish("v2", 10, hello, note)
	if err := m.refresh(ctx, official()); err != nil {
		t.Fatal(err)
	}
	if c := official(); c.Channel != "v2" || c.Serial != 10 {
		t.Fatalf("read v2: %+v", c)
	}
	offers, _, notes, err := m.Offers(ctx)
	if err != nil || len(offers) != 1 || offers[0].entry.Bundle != srv.URL+"/catalog/v2/hello.wmip" {
		t.Fatalf("v2 offers its bundles from its own address: %+v %v", offers, err)
	}
	if !strings.Contains(strings.Join(notes, "\n"), "wemanageit.newer-plugins 1.0.0 needs plugin API 999; update WeManageIt") {
		t.Fatalf("v2's note: %v", notes)
	}

	// v3 is published, with a serial below v2's: it is read all the same.
	v3 := publish("v3", 9, hello)
	if err := m.refresh(ctx, official()); err != nil {
		t.Fatal(err)
	}
	if c := official(); c.Channel != "v3" || c.Serial != 9 {
		t.Fatalf("moved to v3: %+v", c)
	}
	if offers, _, notes, _ := m.Offers(ctx); len(offers) != 1 || offers[0].entry.Bundle != "hello.wmip" || len(notes) != 0 {
		t.Fatalf("v3 offers: %+v %v", offers, notes)
	}

	// From now on a missing, truncated or tampered v3 is refused, v2 is not
	// read, and the v3 index read last is kept.
	mu.Lock()
	sig := files["/catalog/v3/index.json.sig"]
	delete(files, "/catalog/v3/index.json")
	mu.Unlock()
	for _, c := range []struct {
		name  string
		index []byte
		want  string
	}{
		{"missing", nil, "404"},
		{"truncated", v3[:len(v3)/2], "signature"},
		{"tampered", bytes.Replace(v3, []byte(`"serial":9`), []byte(`"serial":8`), 1), "signature"},
	} {
		mu.Lock()
		if c.index != nil {
			files["/catalog/v3/index.json"], files["/catalog/v3/index.json.sig"] = c.index, sig
		}
		mu.Unlock()
		if err := m.refresh(ctx, official()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s v3: %v", c.name, err)
		}
		if got := official(); got.Channel != "v3" || got.Serial != 9 || got.Plugins != 1 {
			t.Errorf("%s v3 kept the last index: %+v", c.name, got)
		}
	}
}

// TestPublishedIndex reads an index written by wemanageit-plugins'
// scripts/catalog.ts, signed with a test key, as this Core reads the
// official catalog. Set WMI_CATALOG_INDEX to the directory holding
// index.json and index.json.sig, and WMI_CATALOG_KEY to the public key.
func TestPublishedIndex(t *testing.T) {
	dir, key := os.Getenv("WMI_CATALOG_INDEX"), os.Getenv("WMI_CATALOG_KEY")
	if dir == "" || key == "" {
		t.Skip("WMI_CATALOG_INDEX and WMI_CATALOG_KEY not set")
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()
	m := &Module{HTTP: &http.Client{Timeout: time.Minute}}
	x, err := m.load(context.Background(), access{url: srv.URL + "/index.json"}, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh(x, Catalog{}, os.Getenv("WMI_CATALOG_CHANNEL")); err != nil {
		t.Fatal(err)
	}
	t.Logf("channel %s, serial %d: %d entries offered, %d left out", x.Channel, x.Serial, len(x.Plugins), len(x.Skipped))
	for _, s := range x.Skipped {
		t.Log("left out:", s)
	}
}
