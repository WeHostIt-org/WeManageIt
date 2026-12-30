package pluginkit

import "strings"

// Card shows a table's rows as cards instead of lines (API 24), for the few
// things somebody looks after themselves, such as a customer's game
// servers. Title, Text and Status name row keys; every other column becomes
// a line of the card, a meter one a bar, and the row actions its buttons.
type Card struct {
	Title  string `json:"title"`
	Text   string `json:"text,omitempty"`
	Status string `json:"status,omitempty"`
}

// The least and most seconds between two reads of a table that refreshes.
const (
	minRefresh = 30
	maxRefresh = 3600
)

// layoutProblems checks what API 24 adds to how sections are laid out:
// cards, refresh, meters, a detail as a page with tabs, and tabs only
// tenants see.
func (m *Manifest) layoutProblems(bad func(string, ...any)) {
	if m.Page == nil {
		return
	}
	uses := false
	var walk func(w string, list []View, page bool)
	walk = func(w string, list []View, page bool) {
		for _, v := range list {
			if v.Card != nil {
				uses = true
				keys := map[string]string{}
				for _, c := range v.Columns {
					keys[c.Key] = c.Format
				}
				if v.Type != "table" {
					bad("%s: card is for tables", w)
				}
				for name, key := range map[string]string{"title": v.Card.Title, "text": v.Card.Text, "status": v.Card.Status} {
					if _, ok := keys[key]; !ok && (key != "" || name == "title") {
						bad("%s: card %s names a column of the table", w, name)
					}
				}
				if v.Card.Status != "" && keys[v.Card.Status] != "status" {
					bad("%s: card status names a status column", w)
				}
			}
			if v.Refresh != 0 {
				uses = true
				if v.Type != "table" && v.Type != "facts" || v.Refresh < minRefresh || v.Refresh > maxRefresh {
					bad("%s: refresh is %d-%d seconds, for tables and facts", w, minRefresh, maxRefresh)
				}
			}
			for _, c := range append(append([]Column{}, v.Columns...), v.Items...) {
				uses = uses || c.Format == "meter"
			}
			if v.Tab != "" {
				uses = true
				if !page || strings.TrimSpace(v.Tab) == "" || len(v.Tab) > 30 {
					bad("%s: tab, up to 30 characters, is for the sections of a detail page", w)
				}
			}
			if v.Detail != nil {
				uses = uses || v.Detail.Page
				walk(w+" detail", v.Detail.Sections, v.Detail.Page)
			}
		}
	}
	for _, t := range m.Page.Tabs {
		w := "tab \"" + t.ID + "\""
		if t.TenantsOnly {
			uses = true
			if m.TenantMode() == "" {
				bad("%s: tenantsOnly needs tenancy", w)
			}
		}
		walk(w, t.Sections, false)
	}
	if uses && m.API < 24 {
		bad("page: card, refresh, meter columns, detail pages and tenantsOnly need api 24")
	}
}
