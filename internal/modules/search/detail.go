package search

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Detail is what each hit carries beyond its name, type, ID and where it
// opens (docs/SEARCH.md, "Levels of detail"). The client asks for the
// level it shows, so Minimal stays the smallest and fastest answer.
type Detail struct {
	// Location is the hit's server, stack, workspace or folder.
	Location bool
	// Status is a state such as running, paused or disabled.
	Status bool
	// Snippet is the text other than the name that matched, with offsets.
	Snippet bool
	Tags    bool
	// Keys are the type's key fields (an image, a kind, a domain).
	Keys bool
	// Description is the short second line: a description, an address.
	Description bool
	// Changed is when the indexed content last changed.
	Changed bool
	// legacy answers callers that ask for no level as before: location
	// and description, with a container's state in the description.
	legacy bool
}

// Tiers are the named levels; each adds to the one before.
var Tiers = []string{"minimal", "basic", "standard", "detailed", "full"}

var tierDetail = map[string]Detail{
	"minimal":  {},
	"basic":    {Location: true},
	"standard": {Location: true, Status: true},
	"detailed": {Location: true, Status: true, Snippet: true, Tags: true},
	"full":     {Location: true, Status: true, Snippet: true, Tags: true, Keys: true, Description: true, Changed: true},
}

// DetailItems are the items fields= takes. name, type and id are always in
// a hit (they are shown or not by the client) and are accepted as no-ops.
var DetailItems = []string{"location", "status", "snippet", "tags", "keys", "description", "changed"}

// ParseDetail reads detail= (a tier, or custom) and fields= (a list of
// items, added to the tier's). Neither gives the answer callers had
// before levels existed.
func ParseDetail(q url.Values) (Detail, error) {
	tier := strings.ToLower(strings.TrimSpace(q.Get("detail")))
	list := splitList(strings.ToLower(q.Get("fields")))
	if tier == "" && len(list) == 0 {
		return Detail{Location: true, Description: true, legacy: true}, nil
	}
	var d Detail
	if tier != "" && tier != "custom" {
		t, ok := tierDetail[tier]
		if !ok {
			return d, fmt.Errorf("detail is one of %s or custom", strings.Join(Tiers, ", "))
		}
		d = t
	}
	for _, f := range list {
		switch f {
		case "name", "type", "id":
		case "location":
			d.Location = true
		case "status":
			d.Status = true
		case "snippet":
			d.Snippet = true
		case "tags":
			d.Tags = true
		case "keys":
			d.Keys = true
		case "description":
			d.Description = true
		case "changed":
			d.Changed = true
		default:
			return d, fmt.Errorf("Unknown field %s (fields: name, type, id, %s)", f, strings.Join(DetailItems, ", "))
		}
	}
	return d, nil
}

// Snippet is the text of a hit, other than its name, that matched.
type Snippet struct {
	// Field names where the text is: a key field's name, keyword or
	// description.
	Field string `json:"field"`
	Text  string `json:"text"`
	// Matches are [start, end) offsets in UTF-16 code units.
	Matches [][2]int `json:"matches"`
}

// KeyValue is one key field of a hit.
type KeyValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// statusFields are the facets a hit's status is read from; they are not
// key fields.
var statusFields = map[string]bool{"status": true, "state": true, "active": true, "enabled": true}

// keyField reports whether a type's field is shown as a key field: not a
// reference (shown as the location, by name, only when the caller sees
// it), not the status, the folder or the tags.
func keyField(f Field) bool {
	return f.Kind != "ref" && !statusFields[f.Name] && f.Name != "folder" && f.Name != "tag" && f.Name != "is" && f.Name != "has"
}

// statusOf reads a hit's status from its facets.
func statusOf(f map[string]any) string {
	str := func(k string) string { v, _ := f[k].(string); return v }
	if str("active") == "no" {
		return "paused"
	}
	for _, k := range []string{"status", "state"} {
		if v := str(k); v != "" {
			return v
		}
	}
	switch str("enabled") {
	case "yes":
		return "enabled"
	case "no":
		return "disabled"
	}
	return ""
}

// facetText writes a facet value for display: arrays joined by commas.
func facetText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case bool:
		if v {
			return "yes"
		}
		return "no"
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		var parts []string
		for _, x := range v {
			if s := facetText(x); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

func tagsOfFacets(f map[string]any) []string {
	list, _ := f["tag"].([]any)
	var out []string
	for _, t := range list {
		if s, ok := t.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	if s, ok := f["tag"].(string); ok && s != "" {
		out = append(out, s)
	}
	return out
}

const snippetLen = 160

// shape fills what d asks for from the hit's document and leaves the rest
// out. Context is resolved by finish, which runs only when d.Location.
func (m *Module) shape(h *Hit, d Detail, words []string) {
	detail := ""
	switch {
	case len(h.keywords) > 0 && h.keywords[0] != "" && h.Type != "server":
		detail = h.keywords[0]
	case h.body != "":
		detail = h.body
	}
	detail = truncate(detail, snippetLen)
	if d.legacy {
		if s, _ := h.facets["state"].(string); s != "" && h.Type == "container" {
			detail += " · " + s
		}
		h.Detail = detail
		return
	}
	if d.Description {
		// The description itself, else the first keyword that is not a tag
		// (an address, a URL); tags are shown on their own.
		h.Detail = truncate(h.body, snippetLen)
		if h.Detail == "" && h.Type != "server" {
			tags := map[string]bool{}
			for _, t := range tagsOfFacets(h.facets) {
				tags[strings.ToLower(t)] = true
			}
			for _, k := range h.keywords {
				if k != "" && !tags[k] {
					h.Detail = truncate(k, snippetLen)
					break
				}
			}
		}
	}
	if d.Location {
		if folder, _ := h.facets["folder"].(string); folder != "" {
			h.Context = append(h.Context, Ref{Type: "folder", Name: folder})
		}
	}
	if d.Status {
		h.Status = statusOf(h.facets)
	}
	if d.Tags {
		h.Tags = tagsOfFacets(h.facets)
	}
	t := m.types.get(h.Type)
	var keys []KeyValue
	if t != nil && (d.Keys || d.Snippet) {
		for _, f := range t.Fields {
			if !keyField(f) {
				continue
			}
			if v := facetText(h.facets[f.Name]); v != "" {
				keys = append(keys, KeyValue{Name: f.Name, Value: truncate(v, 300)})
			}
		}
	}
	if d.Keys {
		h.Fields = keys
	}
	if d.Changed && !h.changedAt.IsZero() {
		at := h.changedAt.UTC().Truncate(time.Second)
		h.Changed = &at
	}
	if d.Snippet {
		h.Snippet = hitSnippet(h, keys, words)
	}
}

// hitSnippet finds the first text other than the name that holds a query
// word: a key field, then a keyword (tags are shown on their own), then the
// description.
func hitSnippet(h *Hit, keys []KeyValue, words []string) *Snippet {
	if len(words) == 0 {
		return nil
	}
	type cand struct{ field, text string }
	var list []cand
	for _, k := range keys {
		list = append(list, cand{k.Name, k.Value})
	}
	tags := map[string]bool{}
	for _, t := range tagsOfFacets(h.facets) {
		tags[strings.ToLower(t)] = true
	}
	for _, k := range h.keywords {
		if k != "" && !tags[k] {
			list = append(list, cand{"keyword", k})
		}
	}
	if h.body != "" {
		list = append(list, cand{"description", h.body})
	}
	for _, c := range list {
		if Highlight(c.text, words) == nil {
			continue
		}
		text := excerpt(c.text, words)
		return &Snippet{Field: c.field, Text: text, Matches: Highlight(text, words)}
	}
	return nil
}

// excerpt cuts long text to about snippetLen characters around its first
// match, marking cuts with an ellipsis.
func excerpt(text string, words []string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= snippetLen {
		return text
	}
	runes := []rune(text)
	first := len(runes)
	folded := foldRunes(runes)
	for _, w := range words {
		fw := foldRunes([]rune(w))
		if len(fw) == 0 {
			continue
		}
		for i := 0; i+len(fw) <= len(folded); i++ {
			if string(folded[i:i+len(fw)]) == string(fw) {
				first = min(first, i)
				break
			}
		}
	}
	if first == len(runes) {
		first = 0
	}
	start := max(0, first-40)
	end := min(len(runes), start+snippetLen)
	if end == len(runes) {
		start = max(0, end-snippetLen)
	}
	out := string(runes[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out += "…"
	}
	return out
}

// foldRune lowers a rune and drops its accents (é to e), one rune for one,
// so offsets in the folded text are offsets in the original.
func foldRune(r rune) rune {
	r = unicode.ToLower(r)
	if r < utf8.RuneSelf {
		return r
	}
	d := norm.NFD.String(string(r))
	base, size := utf8.DecodeRuneInString(d)
	for _, x := range d[size:] {
		if !unicode.Is(unicode.Mn, x) {
			return r
		}
	}
	return base
}

func foldRunes(rs []rune) []rune {
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = foldRune(r)
	}
	return out
}
