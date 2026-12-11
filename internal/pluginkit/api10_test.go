package pluginkit

import (
	"strconv"
	"strings"
	"testing"
)

// api10Manifest is a panel with two Core-held keys on one host, one per
// part of its API, and an address that may be private only when an
// administrator says so.
func api10Manifest(api int, auth, fields string) string {
	return `{"id":"dev.example.panel","name":"Panel","version":"1.0.0","publisher":"Example","summary":"Panel","category":"other","license":"MIT","api":` +
		strconv.Itoa(api) + `,
 "connection":{"fields":[{"id":"url","label":"Address","type":"url","required":true` + fields + `},
   {"id":"internal","label":"Internal","type":"boolean"},
   {"id":"appKey","label":"Application key","type":"secret"},{"id":"clientKey","label":"Client key","type":"secret"}],
  "auth":` + auth + `},
 "egress":["{url}"],
 "handlers":{"ping":{"file":"main.ts","export":"ping","mode":"read"}}}`
}

const twoKeys = `[{"host":"{url}","type":"bearer","token":"{appKey}","path":"/api/application/"},
 {"host":"{url}","type":"bearer","token":"{clientKey}","path":"/api/client/"}]`

func TestAPI10Manifest(t *testing.T) {
	if API < 10 {
		t.Fatalf("API is %d", API)
	}
	files := map[string]bool{"main.ts": true}
	for name, c := range map[string]struct {
		api          int
		auth, fields string
		want         string
	}{
		"a key per path":          {10, twoKeys, `,"private":"internal"`, ""},
		"path before api 10":      {9, twoKeys, "", "path needs api 10"},
		"private before api 10":   {9, `[]`, `,"private":"internal"`, "private needs api 10"},
		"private names a secret":  {10, `[]`, `,"private":"appKey"`, "private names a boolean field"},
		"two keys, one path":      {10, `[{"host":"{url}","type":"bearer","token":"{appKey}","path":"/api/"},{"host":"{url}","type":"bearer","token":"{clientKey}","path":"/api/"}]`, "", "has one credential"},
		"one key without a path":  {10, `[{"host":"{url}","type":"bearer","token":"{appKey}"},{"host":"{url}","type":"bearer","token":"{clientKey}","path":"/api/client/"}]`, "", "has one credential"},
		"a path with dot segment": {10, `[{"host":"{url}","type":"bearer","token":"{appKey}","path":"/api/../x/"}]`, "", "without dot segments"},
		"a path without slashes":  {10, `[{"host":"{url}","type":"bearer","token":"{appKey}","path":"api"}]`, "", "starts and ends with /"},
		"a path with a query":     {10, `[{"host":"{url}","type":"bearer","token":"{appKey}","path":"/a?b/"}]`, "", "without dot segments, a query"},
	} {
		m, err := Parse([]byte(api10Manifest(c.api, c.auth, c.fields)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		p := strings.Join(m.Problems(files), "; ")
		if c.want == "" && p != "" || c.want != "" && !strings.Contains(p, c.want) {
			t.Errorf("%s: got %q, want %q", name, p, c.want)
		}
	}
	// private on a field outside the connection is refused.
	bad := strings.Replace(api10Manifest(10, `[]`, ""), `"handlers"`, `"page":{"title":"P","tabs":[{"id":"t","label":"T","sections":[{"type":"form","handler":"ping","fields":[{"id":"u","label":"U","type":"url","private":"internal"}]}]}]},"handlers"`, 1)
	if m, err := Parse([]byte(bad)); err != nil || !strings.Contains(strings.Join(m.Problems(files), ";"), "private is for url fields of the connection") {
		t.Fatalf("private outside the connection: %v", err)
	}
}

func TestAuthForRequest(t *testing.T) {
	m, err := Parse([]byte(api10Manifest(10, twoKeys, `,"private":"internal"`)))
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"url": "https://panel.example.com", "appKey": "a", "clientKey": "c"}
	for path, want := range map[string]string{
		"/api/application/servers":                "{appKey}",
		"/api/client/servers/abc/resources":       "{clientKey}",
		"/api/client/../application/users":        "{appKey}",
		"/api/clientside":                         "",
		"/":                                       "",
		"/api/application/../client/account":      "{clientKey}",
		"/api/application/./nodes":                "{appKey}",
		"/api/client/../../api/application/nodes": "{appKey}",
	} {
		_, a := m.AuthForRequest("panel.example.com", path, values)
		got := ""
		if a != nil {
			got = a.Token
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
	if _, a := m.AuthForRequest("other.example.com", "/api/client/", values); a != nil {
		t.Fatal("another host gets no credential")
	}
	// An entry without a path still covers every path (API 6 manifests).
	one, _ := Parse([]byte(api10Manifest(10, `[{"host":"{url}","type":"bearer","token":"{appKey}"}]`, "")))
	if _, a := one.AuthForRequest("panel.example.com", "/anything", values); a == nil {
		t.Fatal("an entry without a path covers the host")
	}
}

func TestPrivateURLs(t *testing.T) {
	m, err := Parse([]byte(api10Manifest(10, twoKeys, `,"private":"internal"`)))
	if err != nil {
		t.Fatal(err)
	}
	off := map[string]string{"url": "http://10.0.0.5:8080"}
	if len(m.NamedURLs(off)) != 1 || len(m.PrivateURLs(off)) != 0 {
		t.Fatalf("switch off: named %v, private %v", m.NamedURLs(off), m.PrivateURLs(off))
	}
	on := map[string]string{"url": "http://10.0.0.5:8080", "internal": "true"}
	if len(m.PrivateURLs(on)) != 1 {
		t.Fatalf("switch on: %v", m.PrivateURLs(on))
	}
	// Without the switch an address an administrator typed may be private,
	// as before API 10.
	plain, _ := Parse([]byte(api10Manifest(10, `[]`, "")))
	if len(plain.PrivateURLs(off)) != 1 {
		t.Fatal("no switch: the typed address may be private")
	}
}
