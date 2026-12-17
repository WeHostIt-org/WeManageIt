package docs

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// SearchResult is a page that matches a search.
type SearchResult struct {
	PageID    string `json:"pageId"`
	SpaceID   string `json:"spaceId"`
	SpaceKey  string `json:"spaceKey"`
	SpaceName string `json:"spaceName"`
	Title     string `json:"title"`
	Path      string `json:"path"`
	Snippet   string `json:"snippet"`
}

func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// snippet is about 160 characters of text around the first match.
func snippet(body, q string) string {
	text := strings.Join(strings.Fields(body), " ")
	i := strings.Index(strings.ToLower(text), strings.ToLower(q))
	if i < 0 {
		i = 0
	}
	start := max(i-60, 0)
	for start > 0 && !utf8.RuneStart(text[start]) {
		start--
	}
	end := min(start+160, len(text))
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end++
	}
	out := text[start:end]
	if start > 0 {
		out = "…" + out
	}
	if end < len(text) {
		out += "…"
	}
	return out
}

// search finds pages by title and text in the spaces the caller may read
// (space filters to one). Every match is checked against the page's
// rights before it is listed; full-text ranking comes with DW2.
func (m *Module) search(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) < 2 || len(q) > 200 {
		platform.Error(w, 400, "Search for 2 to 200 characters")
		return
	}
	space := r.URL.Query().Get("space")
	args := []any{tenantOf(ctx), likePattern(q)}
	filter := ""
	if space != "" {
		s, err := m.spaceByRef(ctx, space)
		if err != nil {
			platform.JSON(w, 200, []SearchResult{})
			return
		}
		args = append(args, s.ID)
		filter = " AND p.space_id::text=$3"
	}
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.space_id::text,p.title,p.body FROM docs_pages p JOIN docs_spaces s ON s.id=p.space_id AND s.tenant_id=p.tenant_id
 WHERE p.tenant_id=$1 AND p.deleted_at IS NULL AND s.deleted_at IS NULL AND (p.title ILIKE $2 OR p.body ILIKE $2)`+filter+`
 ORDER BY (p.title ILIKE $2) DESC,p.updated_at DESC LIMIT 500`, args...)
	if err != nil {
		fail(w, err, "Search")
		return
	}
	type hit struct{ id, space, title, body string }
	var hits []hit
	for rows.Next() {
		var h hit
		if rows.Scan(&h.id, &h.space, &h.title, &h.body) == nil {
			hits = append(hits, h)
		}
	}
	rows.Close()
	v := m.viewer(r)
	worlds := map[string]*world{}
	out := []SearchResult{}
	for _, h := range hits {
		wd, ok := worlds[h.space]
		if !ok {
			wd, _ = m.loadWorld(ctx, v, h.space, false)
			worlds[h.space] = wd
		}
		if wd == nil || wd.level(h.id) < View {
			continue
		}
		out = append(out, SearchResult{PageID: h.id, SpaceID: wd.space.ID, SpaceKey: wd.space.Key, SpaceName: wd.space.Name, Title: h.title, Path: wd.path(h.id), Snippet: snippet(h.body, q)})
		if len(out) == 50 {
			break
		}
	}
	platform.JSON(w, 200, out)
}
