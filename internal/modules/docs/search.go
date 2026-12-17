package docs

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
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
// (space filters to one). Only spaces where the caller may read something
// are searched, only a snippet of each page is read, and matches are read
// a batch at a time until enough of them pass the page's rights; full-text
// ranking comes with DW2.
func (m *Module) search(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) < 2 || len(q) > 200 {
		platform.Error(w, 400, "Search for 2 to 200 characters")
		return
	}
	t := tenantOf(ctx)
	var ids []string
	if space := r.URL.Query().Get("space"); space != "" {
		s, err := m.spaceByRef(ctx, space)
		if err != nil || s.deleted {
			platform.JSON(w, 200, []SearchResult{})
			return
		}
		ids = []string{s.ID}
	} else {
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM docs_spaces WHERE tenant_id=$1 AND deleted_at IS NULL`, t)
		if err != nil {
			fail(w, err, "Search")
			return
		}
		if ids, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			fail(w, err, "Search")
			return
		}
	}
	v := m.viewer(r)
	worlds := map[string]*world{}
	readable := []string{}
	for _, id := range ids {
		wd, err := m.loadWorld(ctx, v, id, false)
		if err != nil || !wd.reach {
			continue
		}
		worlds[wd.space.ID] = wd
		readable = append(readable, wd.space.ID)
	}
	out := []SearchResult{}
	if len(readable) == 0 {
		platform.JSON(w, 200, out)
		return
	}
	const batch, enough, most = 200, 50, 10000
	for offset := 0; offset < most && len(out) < enough; offset += batch {
		rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.space_id::text,p.title,
 substr(p.body,greatest(strpos(lower(p.body),lower($3))-200,1),600)
 FROM docs_pages p WHERE p.tenant_id=$1 AND p.space_id::text=ANY($4) AND p.deleted_at IS NULL AND (p.title ILIKE $2 OR p.body ILIKE $2)
 ORDER BY (p.title ILIKE $2) DESC,p.updated_at DESC,p.id LIMIT $5 OFFSET $6`, t, likePattern(q), q, readable, batch, offset)
		if err != nil {
			fail(w, err, "Search")
			return
		}
		n := 0
		for rows.Next() {
			n++
			var id, space, title, text string
			if rows.Scan(&id, &space, &title, &text) != nil {
				continue
			}
			wd := worlds[space]
			if wd == nil || wd.level(id) < View || len(out) >= enough {
				continue
			}
			out = append(out, SearchResult{PageID: id, SpaceID: wd.space.ID, SpaceKey: wd.space.Key, SpaceName: wd.space.Name, Title: title, Path: wd.shownPath(id), Snippet: snippet(text, q)})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			fail(w, err, "Search")
			return
		}
		if n < batch {
			break
		}
	}
	platform.JSON(w, 200, out)
}
