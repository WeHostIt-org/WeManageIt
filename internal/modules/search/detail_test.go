package search

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseDetail(t *testing.T) {
	get := func(raw string) Detail {
		t.Helper()
		q, _ := url.ParseQuery(raw)
		d, err := ParseDetail(q)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		return d
	}
	if d := get(""); !d.legacy || !d.Location || !d.Description || d.Status {
		t.Fatalf("no level %+v", d)
	}
	if d := get("detail=minimal"); d != (Detail{}) {
		t.Fatalf("minimal %+v", d)
	}
	// Each tier includes the one before.
	prev := Detail{}
	for _, tier := range Tiers[1:] {
		d := get("detail=" + tier)
		for _, pair := range [][2]bool{{prev.Location, d.Location}, {prev.Status, d.Status}, {prev.Snippet, d.Snippet}, {prev.Tags, d.Tags}, {prev.Keys, d.Keys}, {prev.Changed, d.Changed}} {
			if pair[0] && !pair[1] {
				t.Fatalf("%s drops what the tier before shows", tier)
			}
		}
		if d == prev {
			t.Fatalf("%s adds nothing", tier)
		}
		prev = d
	}
	if d := get("detail=standard"); !d.Location || !d.Status || d.Snippet || d.Tags {
		t.Fatalf("standard %+v", d)
	}
	if d := get("detail=detailed"); !d.Snippet || !d.Tags || d.Keys || d.Changed {
		t.Fatalf("detailed %+v", d)
	}
	if d := get("detail=full"); !d.Keys || !d.Changed || !d.Description {
		t.Fatalf("full %+v", d)
	}
	if d := get("detail=custom&fields=name,type,id,tags,changed"); d != (Detail{Tags: true, Changed: true}) {
		t.Fatalf("custom %+v", d)
	}
	for _, bad := range []string{"detail=huge", "detail=custom&fields=secret"} {
		q, _ := url.ParseQuery(bad)
		if _, err := ParseDetail(q); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
}

func TestHighlightCaseAndAccents(t *testing.T) {
	for _, c := range []struct {
		text, word string
		want       [][2]int
	}{
		{"Café Ops", "cafe", [][2]int{{0, 4}}},
		{"cafe ops", "CAFÉ", [][2]int{{0, 4}}},
		{"Ångström lab", "angstrom", [][2]int{{0, 8}}},
		{"İstanbul", "istanbul", [][2]int{{0, 8}}},
		{"naïve résumé", "resume", [][2]int{{6, 12}}},
	} {
		if got := Highlight(c.text, []string{c.word}); !slices.Equal(got, c.want) {
			t.Fatalf("%q in %q: %v", c.word, c.text, got)
		}
	}
}

func TestSnippetAndStatus(t *testing.T) {
	m := &Module{}
	m.types.add(&Type{Name: "container", Fields: []Field{serverRef, {Name: "image", Kind: "keyword", Label: "Image"}, {Name: "state", Kind: "enum"}}})
	if f := m.types.get("container").Fields; f[0].Key || !f[1].Key || f[2].Key {
		t.Fatalf("key fields %+v", f)
	}
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	hit := func() Hit {
		return Hit{Type: "container", Name: "shop-web", keywords: []string{"nginx:1.27"}, body: "Serves the shop",
			facets: map[string]any{"image": "Nginx:1.27", "state": "running", "server": "id-1", "tag": []any{"prod"}, "folder": "Web"}, changedAt: at}
	}
	h := hit()
	m.shape(&h, Detail{}, []string{"nginx"})
	if h.Status != "" || h.Tags != nil || h.Snippet != nil || h.Fields != nil || h.Changed != nil || h.Detail != "" || len(h.Context) != 0 {
		t.Fatalf("minimal %+v", h)
	}
	h = hit()
	m.shape(&h, tierDetail["full"], []string{"nginx"})
	if h.Status != "running" || !slices.Equal(h.Tags, []string{"prod"}) || h.Changed == nil || !h.Changed.Equal(at) {
		t.Fatalf("full %+v", h)
	}
	// The server reference is never a key field, so its ID never shows.
	if len(h.Fields) != 1 || h.Fields[0] != (KeyValue{"image", "Nginx:1.27"}) {
		t.Fatalf("fields %+v", h.Fields)
	}
	if h.Snippet == nil || h.Snippet.Field != "image" || h.Snippet.Text != "Nginx:1.27" || !slices.Equal(h.Snippet.Matches, [][2]int{{0, 5}}) {
		t.Fatalf("snippet %+v", h.Snippet)
	}
	if len(h.Context) != 1 || h.Context[0].Name != "Web" {
		t.Fatalf("folder %+v", h.Context)
	}
	// The old answer keeps the container's state in its detail line.
	h = hit()
	m.shape(&h, Detail{Location: true, Description: true, legacy: true}, nil)
	if h.Detail != "nginx:1.27 · running" || h.Status != "" {
		t.Fatalf("legacy %+v", h)
	}
	for facets, want := range map[string]string{"active=no,state=up": "paused", "state=down": "down", "enabled=no": "disabled", "status=active": "active", "": ""} {
		f := map[string]any{}
		for _, kv := range strings.Split(facets, ",") {
			if k, v, ok := strings.Cut(kv, "="); ok {
				f[k] = v
			}
		}
		if got := statusOf(f); got != want {
			t.Fatalf("%s: %q", facets, got)
		}
	}
}

func TestExcerpt(t *testing.T) {
	long := strings.Repeat("alpha ", 40) + "the Needle here " + strings.Repeat("omega ", 40)
	got := excerpt(long, []string{"needle"})
	if !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") || !strings.Contains(got, "Needle") {
		t.Fatalf("excerpt %q", got)
	}
	if n := len([]rune(got)); n > snippetLen+2 {
		t.Fatalf("excerpt is %d long", n)
	}
	if got := excerpt("short text", []string{"text"}); got != "short text" {
		t.Fatalf("short %q", got)
	}
}

func TestPrefsNormalize(t *testing.T) {
	p, err := Prefs{}.Normalize()
	if err != nil || p.Level != "minimal" || !slices.Equal(p.Items, []string{"name"}) {
		t.Fatalf("default %+v %v", p, err)
	}
	p, err = Prefs{Level: "Custom", Items: []string{"tags", "key:container/image", "tags", "key:plugin:peers:peer/ip"}}.Normalize()
	if err != nil || p.Level != "custom" || !slices.Equal(p.Items, []string{"name", "tags", "key:container/image", "key:plugin:peers:peer/ip"}) {
		t.Fatalf("custom %+v %v", p, err)
	}
	for _, bad := range []Prefs{{Level: "huge"}, {Items: []string{"secret"}}, {Items: []string{"key:/x"}}, {Items: make([]string, 301)}} {
		if _, err := bad.Normalize(); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
}
