package startpage

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

var png = "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))

func TestCheckLink(t *testing.T) {
	for _, s := range []string{"https://wiki.example.com", "http://192.0.2.10:8080/a?b=c#d", "#Monitors", "#/Dashboard"} {
		if err := CheckLink(s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{"", "javascript:alert(1)", "JaVaScRiPt:alert(1)", " javascript:alert(1)", "java\nscript:alert(1)", "data:text/html,x", "vbscript:x", "file:///etc/passwd",
		"//evil.example.com", "/api/auth/logout", "https://", "https://user:pw@example.com", "https://a.example.com/\"onclick=x", "#<script>", "#", "#javascript:alert(1)//<", "https://example.com/\u202e"} {
		if CheckLink(s) == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}

func TestCheckIcon(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString
	for _, s := range []string{"", "globe", png, "data:image/x-icon;base64," + enc([]byte{0, 0, 1, 0, 1, 0, 16, 16})} {
		if err := CheckIcon(s); err != nil {
			t.Errorf("%.40s: %v", s, err)
		}
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)
	for name, s := range map[string]string{
		"SVG":              "data:image/svg+xml;base64," + enc(svg),
		"SVG as PNG":       "data:image/png;base64," + enc(svg),
		"HTML":             "data:text/html;base64," + enc([]byte("<script>")),
		"a remote address": "https://example.com/i.png",
		"not base64":       "data:image/png;base64,%%%",
		"too large":        "data:image/png;base64," + enc(append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, maxIcon)...)),
	} {
		if CheckIcon(s) == nil {
			t.Errorf("%s was accepted", name)
		}
		if safeIcon(s) != "" {
			t.Errorf("%s was kept", name)
		}
	}
}

func TestClean(t *testing.T) {
	page := func() Definition {
		return Definition{Groups: []Group{{Name: " Team ", Tiles: []Tile{{ID: "x", Title: " Wiki ", URL: "https://wiki.example.com"}, {ID: "x", Title: "Mail", URL: "https://mail.example.com"}}}}}
	}
	d := page()
	if err := d.clean(false); err != nil {
		t.Fatal(err)
	}
	a, b := d.Groups[0].Tiles[0], d.Groups[0].Tiles[1]
	if d.Density != "comfortable" || d.Groups[0].Name != "Team" || a.Title != "Wiki" || a.ID == b.ID || !idPattern.MatchString(a.ID) {
		t.Fatalf("%+v", d)
	}
	for name, change := range map[string]func(*Definition){
		"density":      func(d *Definition) { d.Density = "huge" },
		"no title":     func(d *Definition) { d.Groups[0].Tiles[0].Title = " " },
		"script":       func(d *Definition) { d.Groups[0].Tiles[0].URL = "javascript:alert(1)" },
		"direction":    func(d *Definition) { d.Groups[0].Tiles[0].Title = "a\u202eb" },
		"monitor":      func(d *Definition) { d.Groups[0].Tiles[0].MonitorID = "1 OR 1=1" },
		"widget":       func(d *Definition) { d.Widgets = []Widget{{Kind: "iframe"}} },
		"empty notice": func(d *Definition) { d.Widgets = []Widget{{Kind: "announcement"}} },
		"many tiles":   func(d *Definition) { d.Groups[0].Tiles = make([]Tile, maxTiles+1) },
		"many groups":  func(d *Definition) { d.Groups = make([]Group, maxGroups+1) },
	} {
		d := page()
		change(&d)
		if d.clean(false) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// A tenant's page has links and announcements only.
	d = page()
	d.Auto, d.Widgets = true, []Widget{{Kind: "announcement", Text: "Hello"}}
	if err := d.clean(true); err != nil || d.Auto {
		t.Fatal(err, d.Auto)
	}
	d.Groups[0].Tiles[0].MonitorID = platform.ID()
	if d.clean(true) == nil {
		t.Error("a tenant's tile chose a monitor")
	}
	d = page()
	d.Widgets = []Widget{{Kind: "alerts"}}
	if d.clean(true) == nil {
		t.Error("a tenant's page has an alerts widget")
	}
}

func TestDocument(t *testing.T) {
	d := Definition{Density: "compact", Auto: true, Groups: []Group{{Name: "Team", Tiles: []Tile{{ID: platform.ID(), Title: "Wiki", URL: "https://wiki.example.com", Icon: png}}}}, Widgets: []Widget{{Kind: "announcement", Text: "One\nTwo"}}}
	b, err := encode("Office", d)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := parse(string(b))
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	d.Groups[0].Tiles[0].ID = ""
	want, _ := json.Marshal(d)
	got, _ := json.Marshal(doc.Definition)
	if doc.Name != "Office" || string(want) != string(got) {
		t.Fatalf("%s\n%s", want, got)
	}
	for name, s := range map[string]string{
		"an unknown field": "schemaVersion: 1\nname: x\nscript: y\ngroups: []\n",
		"an alias":         "schemaVersion: 1\nname: &a x\ngroups: [{name: *a, tiles: []}]\n",
		"two documents":    "schemaVersion: 1\nname: x\ngroups: []\n---\nname: y\n",
		"another version":  "schemaVersion: 2\nname: x\ngroups: []\n",
		"no YAML":          "\tx: [",
		"a large file":     strings.Repeat("#", maxDocument+1),
	} {
		if _, err := parse(s); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
