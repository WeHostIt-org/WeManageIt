package pluginkit

import (
	"regexp"
	"strconv"
	"strings"
)

// SearchType is a kind of thing a plugin makes searchable (Core search,
// docs/design/search.md §10). Its documents become "plugin:<id>:<type>".
//
// In indexed mode a background handler sends documents with
// ctx.search.upsert and ctx.search.remove (host "search"). In live mode
// Search calls Handler (a read handler) with {query, limit} and shows what
// it answers in the palette only, within 300 ms.
type SearchType struct {
	Type   string        `json:"type"`
	Label  string        `json:"label"`
	Icon   string        `json:"icon,omitempty"`
	Fields []SearchField `json:"fields,omitempty"`
	// Access says who sees the documents: a Core permission kind and the
	// document field holding the resource's ID (server and serverId: those
	// who can read that server). Left out, documents are for
	// administrators only. A plugin cannot make documents public.
	Access *SearchAccess `json:"access,omitempty"`
	// Link is the plugin route a result opens, with {id} for the
	// document's ID, such as "peers/{id}".
	Link string `json:"link,omitempty"`
	// Mode is "indexed" (the default) or "live".
	Mode    string `json:"mode,omitempty"`
	Handler string `json:"handler,omitempty"`
	// PerConnection runs a live type's handler on each instance connection
	// of a plugin with several connections, naming the connection in each
	// hit and its link (API 17).
	PerConnection bool `json:"perConnection,omitempty"`
}

// SearchField is a field the query language accepts for the type.
type SearchField struct {
	Name string `json:"name"`
	// Kind is keyword, enum, text, number or time.
	Kind  string `json:"kind"`
	Facet bool   `json:"facet,omitempty"`
}

// SearchAccess maps documents to a Core permission kind.
type SearchAccess struct {
	Kind string `json:"kind"`
	From string `json:"from"`
}

// SearchAccessKinds are the permission kinds a plugin's documents may be
// scoped by.
var SearchAccessKinds = map[string]bool{"server": true, "stack": true, "uptime-monitor": true, "backup-policy": true}

// SearchFieldKinds are the field kinds a search type may declare.
var SearchFieldKinds = map[string]bool{"keyword": true, "enum": true, "text": true, "number": true, "time": true}

var searchName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// reservedSearchFields are fields every type has, or that Core reads.
var reservedSearchFields = map[string]bool{"type": true, "name": true, "tag": true, "is": true, "has": true, "in": true, "at": true, "server": true, "workspace": true}

func (m *Manifest) searchProblems(c *Contributes, handler func(where, name, mode string), bad func(string, ...any)) {
	if len(c.Search) == 0 {
		return
	}
	if m.API < 5 {
		bad("contributes.search needs api 5")
	}
	if len(c.Search) > 10 {
		bad("contributes.search: up to 10 types")
	}
	indexed := false
	types := map[string]bool{}
	for _, t := range c.Search {
		w := "search type " + strconv.Quote(t.Type)
		if !tabPattern.MatchString(t.Type) || types[t.Type] || strings.TrimSpace(t.Label) == "" || len(t.Label) > 40 {
			bad("%s: types are unique lowercase letters, digits and hyphens, with a label of up to 40 characters", w)
		}
		types[t.Type] = true
		if len(t.Fields) > 20 {
			bad("%s: up to 20 fields", w)
		}
		fields := map[string]bool{}
		for _, f := range t.Fields {
			if !searchName.MatchString(f.Name) || fields[f.Name] || reservedSearchFields[f.Name] || !SearchFieldKinds[f.Kind] {
				bad("%s: field %q: names are unique lowercase words that Core does not use, kinds are keyword, enum, text, number or time", w, f.Name)
			}
			fields[f.Name] = true
		}
		if a := t.Access; a != nil && (!SearchAccessKinds[a.Kind] || !searchName.MatchString(a.From)) {
			bad("%s: access names a kind (%s) and the document field holding its ID", w, "server, stack, uptime-monitor or backup-policy")
		}
		if len(t.Link) > 200 || strings.Contains(t.Link, "://") || strings.HasPrefix(t.Link, "/") {
			bad("%s: link is a route inside the plugin's page, such as peers/{id}", w)
		}
		switch t.Mode {
		case "", "indexed":
			indexed = true
			if t.Handler != "" {
				bad("%s: indexed types are filled by ctx.search.upsert; handler is for live types", w)
			}
		case "live":
			handler(w, t.Handler, "read")
		default:
			bad("%s: mode is indexed or live", w)
		}
	}
	if indexed && !m.HostAllowed("search") {
		bad("contributes.search: add \"search\" to host to send documents")
	}
}
