package pluginkit

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"
)

const sample = `{
  "id": "dev.example.hello", "name": "Hello", "version": "1.2.3", "publisher": "Example", "summary": "Says hello",
  "category": "other", "license": "MIT", "api": 1,
  "connection": {"fields": [{"id": "url", "label": "Address", "type": "url", "required": true}, {"id": "token", "label": "Token", "type": "secret"}], "test": "ping"},
  "egress": ["{url}", "api.example.com:8443"],
  "handlers": {
    "ping": {"file": "main.ts", "export": "ping", "mode": "read"},
    "items": {"file": "main.ts", "export": "items", "mode": "read"},
    "remove": {"file": "main.ts", "export": "remove", "mode": "write"}
  },
  "page": {"title": "Hello", "tabs": [{"id": "items", "label": "Items", "sections": [
    {"type": "table", "source": "items", "columns": [{"key": "name", "label": "Name"}, {"key": "state", "label": "State", "format": "status", "tones": {"ok": "good"}}],
     "actions": [{"label": "Remove", "handler": "remove", "bind": {"name": "name"}, "danger": true}]}
  ]}]}
}`

func sampleFS() fstest.MapFS {
	return fstest.MapFS{
		"plugin.json":    {Data: []byte(sample)},
		"main.ts":        {Data: []byte("export const ping = () => ({ok: true});")},
		".git/config":    {Data: []byte("skipped")},
		"docs/readme.md": {Data: []byte("# Hello")},
	}
}

func TestLoadPackRead(t *testing.T) {
	b, err := Load(sampleFS())
	if err != nil {
		t.Fatal(err)
	}
	if _, hidden := b.Files[".git/config"]; hidden {
		t.Fatal("hidden files must not be packed")
	}
	one, err := b.Pack()
	if err != nil {
		t.Fatal(err)
	}
	two, _ := b.Pack()
	if !bytes.Equal(one, two) {
		t.Fatal("packing the same files must give the same bytes")
	}
	back, err := Read(one)
	if err != nil {
		t.Fatal(err)
	}
	if back.Manifest.Digest() != b.Manifest.Digest() || len(back.Files) != 3 {
		t.Fatalf("round trip changed the plugin: %v", back.Files)
	}
	if got := back.Manifest.Hosts(map[string]string{"url": "https://mail.example.com:444/x"}); strings.Join(got, ",") != "mail.example.com:444,api.example.com:8443" {
		t.Fatalf("hosts: %v", got)
	}
	if got := back.Manifest.Hosts(map[string]string{"url": "not a url"}); strings.Join(got, ",") != "api.example.com:8443" {
		t.Fatalf("an invalid url must not add a host: %v", got)
	}
	if back.Manifest.Writes() != 1 {
		t.Fatal("one write handler")
	}
}

func TestProblems(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal([]byte(sample), &m); err != nil {
		t.Fatal(err)
	}
	if p := m.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("valid manifest: %v", p)
	}
	for name, change := range map[string]func(*Manifest){
		"id":             func(m *Manifest) { m.ID = "Bad ID" },
		"version":        func(m *Manifest) { m.Version = "1.0" },
		"api":            func(m *Manifest) { m.API = API + 1 },
		"permissions v1": func(m *Manifest) { m.Permissions = &Permissions{Operations: []string{"listEnvironments"}} },
		"agent field v1": func(m *Manifest) {
			m.Connection.Fields = append(m.Connection.Fields, Field{ID: "server", Label: "Server", Type: "agent"})
		},
		"via v1":         func(m *Manifest) { m.Egress = []string{"{url} via {server}"} },
		"category":       func(m *Manifest) { m.Category = "Games!" },
		"missing file":   func(m *Manifest) { m.Handlers["ping"] = Handler{File: "other.ts", Export: "ping", Mode: "read"} },
		"escaping file":  func(m *Manifest) { m.Handlers["ping"] = Handler{File: "../x.ts", Export: "ping", Mode: "read"} },
		"egress scheme":  func(m *Manifest) { m.Egress = []string{"https://api.example.com"} },
		"egress field":   func(m *Manifest) { m.Egress = []string{"{token}"} },
		"read action":    func(m *Manifest) { m.Page.Tabs[0].Sections[0].Actions[0].Handler = "items" },
		"write source":   func(m *Manifest) { m.Page.Tabs[0].Sections[0].Source = "remove" },
		"unknown source": func(m *Manifest) { m.Page.Tabs[0].Sections[0].Source = "nope" },
		"tone":           func(m *Manifest) { m.Page.Tabs[0].Sections[0].Columns[1].Tones = map[string]string{"ok": "green"} },
		"field type":     func(m *Manifest) { m.Connection.Fields[0].Type = "colour" },
		"view type":      func(m *Manifest) { m.Page.Tabs[0].Sections[0].Type = "chart" },
	} {
		var c Manifest
		_ = json.Unmarshal([]byte(sample), &c)
		change(&c)
		if p := c.Problems(map[string]bool{"main.ts": true}); len(p) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
	if _, err := Parse([]byte(`{"id":"x","typo":1}`)); err == nil {
		t.Fatal("unknown fields must be refused")
	}
}

func TestAPI2(t *testing.T) {
	v2 := func() Manifest {
		var m Manifest
		_ = json.Unmarshal([]byte(sample), &m)
		m.API = 2
		m.Permissions = &Permissions{Operations: []string{"listEnvironments", "getEnvironment"}}
		m.Connection.Fields = append(m.Connection.Fields, Field{ID: "server", Label: "Server", Type: "agent"})
		m.Egress = []string{"{url} via {server}", "127.0.0.1:8080 via {server}", "api.example.com"}
		return m
	}
	m := v2()
	if p := m.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("valid api 2 manifest: %v", p)
	}
	routes := m.Routes(map[string]string{"url": "https://mail.internal", "server": "env-1"})
	want := []Route{{"mail.internal", "env-1", ""}, {"127.0.0.1:8080", "env-1", ""}, {"api.example.com", "", ""}}
	if len(routes) != len(want) {
		t.Fatalf("routes: %v", routes)
	}
	for i := range want {
		if routes[i] != want[i] {
			t.Fatalf("routes: %v", routes)
		}
	}
	if r := m.Routes(map[string]string{"url": "https://mail.internal"}); r[0].Via != "" {
		t.Fatalf("an empty agent field must route directly: %v", r)
	}
	for name, change := range map[string]func(*Manifest){
		"duplicate operation": func(m *Manifest) { m.Permissions.Operations = []string{"listEnvironments", "listEnvironments"} },
		"bad operation":       func(m *Manifest) { m.Permissions.Operations = []string{"GET /api/environments"} },
		"via a url field":     func(m *Manifest) { m.Egress = []string{"api.example.com via {url}"} },
		"via unknown":         func(m *Manifest) { m.Egress = []string{"api.example.com via {nope}"} },
		"agent in a form":     func(m *Manifest) { m.Page.Tabs[0].Sections[0].Filters = []Field{{ID: "s", Label: "S", Type: "agent"}} },
	} {
		c := v2()
		change(&c)
		if p := c.Problems(map[string]bool{"main.ts": true}); len(p) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
}

func tarball(t *testing.T, entries map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestReadRefusesUnsafeBundles(t *testing.T) {
	for _, name := range []string{"../evil.ts", "/abs.ts", "a/../../b.ts"} {
		if _, err := Read(tarball(t, map[string]string{"plugin.json": sample, "main.ts": "", name: "x"})); err == nil {
			t.Errorf("%s: expected refusal", name)
		}
	}
	if _, err := Read([]byte("not gzip")); err == nil {
		t.Fatal("garbage must be refused")
	}
	if _, err := Read(tarball(t, map[string]string{"main.ts": ""})); err == nil {
		t.Fatal("a bundle without plugin.json must be refused")
	}
}

func TestSignVerify(t *testing.T) {
	pub, priv, err := GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	_ = json.Unmarshal([]byte(sample), &m)
	index, _ := json.Marshal(Index{Name: "Example", Plugins: []Entry{{Manifest: m, Bundle: "hello-1.2.3.wmip", SHA256: strings.Repeat("a", 64), Size: 10}}})
	sig, err := Sign(index, priv)
	if err != nil {
		t.Fatal(err)
	}
	x, err := Verify(index, sig, pub)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Plugins) != 1 || x.Plugins[0].Manifest.Digest() != m.Digest() {
		t.Fatal("verified index lost its entry")
	}
	tampered := bytes.Replace(index, []byte("Says hello"), []byte("Says hullo"), 1)
	if _, err = Verify(tampered, sig, pub); err == nil {
		t.Fatal("a changed index must fail verification")
	}
	// An entry for a newer plugin API is skipped, not fatal.
	future := m
	future.ID, future.API = "dev.example.future", API+1
	index2, _ := json.Marshal(Index{Name: "Example", Plugins: []Entry{{Manifest: m, Bundle: "a.wmip", SHA256: strings.Repeat("a", 64)}, {Manifest: future, Bundle: "b.wmip", SHA256: strings.Repeat("b", 64)}}})
	sig2, _ := Sign(index2, priv)
	if x, err := Verify(index2, sig2, pub); err != nil || len(x.Plugins) != 1 || len(x.Skipped) != 1 || !strings.Contains(x.Skipped[0], "dev.example.future") {
		t.Fatalf("future entry: %+v %v", x, err)
	}
	other, _, _ := GenerateKey(rand.Reader)
	if _, err = Verify(index, sig, other); err == nil {
		t.Fatal("another key must fail verification")
	}
	if _, err = ParsePublicKey("ed25519:short"); err == nil {
		t.Fatal("a malformed key must be refused")
	}
}

func TestVersionsAndLoopback(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.0.0", "1.0.0", 0}, {"1.2.0", "1.10.0", -1}, {"2.0.0", "1.99.99", 1}} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s: %d", c.a, c.b, got)
		}
	}
	if !Loopback("http://127.0.0.1:8080/index.json") || !Loopback("http://localhost/x") || Loopback("http://example.com/x") {
		t.Fatal("loopback detection")
	}
}
