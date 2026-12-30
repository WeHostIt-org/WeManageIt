package startpage

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/platform"
)

// Definition is what a page shows.
type Definition struct {
	// Density is comfortable or compact.
	Density string `json:"density" yaml:"density,omitempty"`
	// Auto adds a group with the installed apps the viewer may see that are
	// not on the page yet.
	Auto    bool     `json:"auto" yaml:"auto,omitempty"`
	Groups  []Group  `json:"groups" yaml:"groups"`
	Widgets []Widget `json:"widgets" yaml:"widgets,omitempty"`
}

// Group is a named row of tiles.
type Group struct {
	Name  string `json:"name" yaml:"name"`
	Tiles []Tile `json:"tiles" yaml:"tiles"`
}

// Tile opens an app or a page.
type Tile struct {
	ID    string `json:"id" yaml:"-"`
	Title string `json:"title" yaml:"title"`
	// URL is an http or https address, or a page of WeManageIt as #/….
	URL  string `json:"url" yaml:"url"`
	Note string `json:"note" yaml:"note,omitempty"`
	// Icon is a built-in icon's name, or a small image as a data: URI.
	Icon string `json:"icon" yaml:"icon,omitempty"`
	// MonitorID is the monitor whose state the tile shows. Without one, a
	// monitor of the same address is used.
	MonitorID string `json:"monitorId" yaml:"monitorId,omitempty"`
}

// Widget shows something WeManageIt knows, as far as the viewer may see it.
type Widget struct {
	Kind  string `json:"kind" yaml:"kind"`
	Title string `json:"title" yaml:"title,omitempty"`
	// Text is an announcement's text.
	Text string `json:"text" yaml:"text,omitempty"`
}

const (
	maxGroups   = 30
	maxTiles    = 200
	maxWidgets  = 12
	maxIcon     = 32 << 10
	maxDocument = 1 << 20
)

// Kinds are the widgets there are.
var Kinds = []string{"announcement", "services", "alerts", "changes", "calendar", "gauges", "backups", "news"}

var (
	iconName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	ownPage  = regexp.MustCompile(`^#/?[A-Za-z0-9][A-Za-z0-9 _/?=&%.,:+-]{0,1000}$`)
	// IDPattern matches ids Core makes.
	idPattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

// checkText accepts one line of plain text (or several) without control or
// direction-changing characters.
func checkText(what, s string, most int, lines bool) error {
	if utf8.RuneCountInString(s) > most {
		return fmt.Errorf("%s is at most %d characters", what, most)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%s is not text", what)
	}
	for _, r := range s {
		if (r == '\n' && lines) || r == '\u200d' {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return fmt.Errorf("%s holds a character that cannot be shown", what)
		}
	}
	return nil
}

// CheckLink accepts an http or https address without credentials, or a
// page of WeManageIt. Nothing else opens from a tile: no javascript: and
// no data: address.
func CheckLink(s string) error {
	if strings.HasPrefix(s, "#") {
		if !ownPage.MatchString(s) {
			return errors.New("That is not a page of WeManageIt")
		}
		return nil
	}
	if len(s) > 2000 || checkText("The address", s, 2000, false) != nil || strings.ContainsAny(s, " \\<>\"'`") {
		return errors.New("Enter a web address, such as https://wiki.example.com")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("Enter a web address that starts with http:// or https://")
	}
	if u.User != nil {
		return errors.New("Leave user names and passwords out of the address")
	}
	return nil
}

// images are the types an uploaded or fetched icon may have. SVG is not
// one: it can carry scripts and links.
var images = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/x-icon": true}

// CheckIcon accepts a built-in icon's name or an image whose bytes are what
// its type says.
func CheckIcon(s string) error {
	if s == "" || iconName.MatchString(s) {
		return nil
	}
	kind, data, ok := strings.Cut(strings.TrimPrefix(s, "data:"), ";base64,")
	if !strings.HasPrefix(s, "data:") || !ok || !images[kind] {
		return errors.New("Use a PNG, JPEG, GIF, WebP or ICO image")
	}
	if base64.StdEncoding.DecodedLen(len(data)) > maxIcon+3 {
		return errors.New("An icon is at most 32 KiB")
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(b) == 0 {
		return errors.New("That icon cannot be read")
	}
	if found := http.DetectContentType(b); found != kind && !(kind == "image/x-icon" && (found == "image/vnd.microsoft.icon" || bytes.HasPrefix(b, []byte{0, 0, 1, 0}))) {
		return errors.New("That icon is not the kind of image it says it is")
	}
	return nil
}

// safeIcon turns an icon fetched by the page check into one a tile may
// have; "" when it is not.
func safeIcon(s string) string {
	s = strings.Replace(s, "data:image/vnd.microsoft.icon;", "data:image/x-icon;", 1)
	if !strings.HasPrefix(s, "data:") || CheckIcon(s) != nil {
		return ""
	}
	return s
}

// clean checks a definition and gives every tile an id. A tenant's page has
// links and announcements only.
func (d *Definition) clean(tenant bool) error {
	if d.Density == "" {
		d.Density = "comfortable"
	}
	if d.Density != "comfortable" && d.Density != "compact" {
		return errors.New("The density is comfortable or compact")
	}
	if len(d.Groups) > maxGroups {
		return fmt.Errorf("A page has at most %d groups", maxGroups)
	}
	if len(d.Widgets) > maxWidgets {
		return fmt.Errorf("A page has at most %d widgets", maxWidgets)
	}
	if d.Groups == nil {
		d.Groups = []Group{}
	}
	if d.Widgets == nil {
		d.Widgets = []Widget{}
	}
	if tenant {
		d.Auto = false
	}
	count, seen := 0, map[string]bool{}
	for g := range d.Groups {
		group := &d.Groups[g]
		group.Name = strings.TrimSpace(group.Name)
		if err := checkText("A group's name", group.Name, 80, false); err != nil {
			return err
		}
		if group.Tiles == nil {
			group.Tiles = []Tile{}
		}
		for i := range group.Tiles {
			t := &group.Tiles[i]
			if count++; count > maxTiles {
				return fmt.Errorf("A page has at most %d tiles", maxTiles)
			}
			t.Title, t.Note, t.URL = strings.TrimSpace(t.Title), strings.TrimSpace(t.Note), strings.TrimSpace(t.URL)
			if t.Title == "" {
				return errors.New("Give every tile a title")
			}
			err := errors.Join(checkText("A title", t.Title, 80, false), checkText("A note", t.Note, 200, false))
			if err == nil {
				err = CheckLink(t.URL)
			}
			if err == nil {
				err = CheckIcon(t.Icon)
			}
			if err == nil && t.MonitorID != "" && (tenant || !idPattern.MatchString(t.MonitorID)) {
				err = errors.New("Choose a monitor from the list")
			}
			if err != nil {
				return fmt.Errorf("%s: %w", t.Title, err)
			}
			if !idPattern.MatchString(t.ID) || seen[t.ID] {
				t.ID = platform.ID()
			}
			seen[t.ID] = true
		}
	}
	for i := range d.Widgets {
		w := &d.Widgets[i]
		w.Title, w.Text = strings.TrimSpace(w.Title), strings.TrimSpace(w.Text)
		if !slices.Contains(Kinds, w.Kind) || (tenant && w.Kind != "announcement") {
			return errors.New("Choose a widget from the list")
		}
		if err := errors.Join(checkText("A widget's title", w.Title, 80, false), checkText("An announcement", w.Text, 1000, true)); err != nil {
			return err
		}
		if w.Kind == "announcement" && w.Text == "" {
			return errors.New("Write the announcement's text")
		}
		if w.Kind != "announcement" {
			w.Text = ""
		}
	}
	if b, err := json.Marshal(d); err != nil || len(b) > maxDocument {
		return errors.New("The page is larger than 1 MiB; use fewer or smaller icons")
	}
	return nil
}

// Document is an exported page.
type Document struct {
	SchemaVersion int    `yaml:"schemaVersion"`
	Name          string `yaml:"name"`
	Definition    `yaml:",inline"`
}

func encode(name string, d Definition) ([]byte, error) {
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	err := e.Encode(Document{SchemaVersion: 1, Name: name, Definition: d})
	return b.Bytes(), err
}

// parse reads an exported page strictly: one document, known fields only
// and no aliases, which can make a small file huge.
func parse(raw string) (Document, error) {
	var doc Document
	if len(raw) > maxDocument {
		return doc, errors.New("The file is larger than 1 MiB")
	}
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &node); err != nil {
		return doc, errors.New("The file is not YAML")
	}
	var plain func(n *yaml.Node, depth int) bool
	plain = func(n *yaml.Node, depth int) bool {
		if n.Kind == yaml.AliasNode || n.Anchor != "" || depth > 12 {
			return false
		}
		return !slices.ContainsFunc(n.Content, func(c *yaml.Node) bool { return !plain(c, depth+1) })
	}
	if !plain(&node, 0) {
		return doc, errors.New("The file uses YAML anchors or aliases; write it out")
	}
	d := yaml.NewDecoder(strings.NewReader(raw))
	d.KnownFields(true)
	if err := d.Decode(&doc); err != nil {
		return doc, errors.New("The file is not a Start page: " + strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return doc, errors.New("The file holds more than one page")
	}
	if doc.SchemaVersion != 1 {
		return doc, errors.New("This version of the file is not known; it is schemaVersion 1")
	}
	return doc, nil
}
