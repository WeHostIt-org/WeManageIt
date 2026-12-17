package docs

import (
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// SearchResult is a page that matches a search.
type SearchResult struct {
	PageID    string   `json:"pageId"`
	SpaceID   string   `json:"spaceId"`
	SpaceKey  string   `json:"spaceKey"`
	SpaceName string   `json:"spaceName"`
	Title     string   `json:"title"`
	Path      string   `json:"path"`
	Tags      []string `json:"tags"`
	// Snippet is text around the matches; the matched words are between
	// U+0002 and U+0003, which a page's own text never holds.
	Snippet string `json:"snippet"`
}

// RecentSearch is a search the caller made, newest first.
type RecentSearch struct {
	Query      string    `json:"query"`
	Space      string    `json:"space"`
	Tags       []string  `json:"tags"`
	SearchedAt time.Time `json:"searchedAt"`
}

const (
	markStart = "\u0002"
	// maxRecent is how many searches are kept for each person.
	maxRecent = 10
)

func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// snippet is about 160 characters of text around the first match, for
// pages whose text full-text search could not mark.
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

// search finds pages by full-text search over their title (weighted
// highest), tags and text, in the tenant's search language, ranked, in the
// spaces the caller may read (space filters to one; tags, comma-separated,
// to pages carrying all of them). Only spaces where the caller may read
// something are searched, in SQL; matches are read a batch at a time until
// enough of them pass the page's rights, and text around the matches is
// worked out only for the pages returned. record=1 keeps the search in the
// caller's recent searches.
func (m *Module) search(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	tags, err := cleanTags(strings.Split(r.URL.Query().Get("tags"), ","))
	if err != nil {
		fail(w, err, "Search")
		return
	}
	if len(q) > 200 || (utf8.RuneCountInString(q) < 2 && len(tags) == 0) {
		platform.Error(w, 400, "Search for 2 to 200 characters, or choose a tag")
		return
	}
	t := tenantOf(ctx)
	spaceRef := r.URL.Query().Get("space")
	var ids []string
	if spaceRef != "" {
		s, err := m.spaceByRef(ctx, spaceRef)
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
	if q != "" && r.URL.Query().Get("record") == "1" && v.UserID != "" {
		m.remember(r, v.UserID, q, spaceRef, tags)
	}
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
	lang := m.settingsOrDefault(ctx).SearchLanguage
	const batch, enough, most = 200, 50, 10000
	for offset := 0; offset < most && len(out) < enough; offset += batch {
		rows, err := m.DB.Query(ctx, `WITH x AS (SELECT CASE WHEN $3='' THEN NULL ELSE websearch_to_tsquery($7::regconfig,$3) END AS tq)
 SELECT p.id::text,p.space_id::text,p.title,p.tags FROM docs_pages p,x
 WHERE p.tenant_id=$1 AND p.space_id::text=ANY($4) AND p.deleted_at IS NULL
 AND ($3='' OR p.search @@ x.tq OR p.title ILIKE $2) AND (cardinality($8::text[])=0 OR p.tags @> $8::text[])
 ORDER BY (CASE WHEN $3='' THEN 0 ELSE ts_rank_cd(p.search,x.tq,32) END + CASE WHEN $3<>'' AND p.title ILIKE $2 THEN 1 ELSE 0 END) DESC,p.updated_at DESC,p.id
 LIMIT $5 OFFSET $6`, t, likePattern(q), q, readable, batch, offset, lang, tags)
		if err != nil {
			fail(w, err, "Search")
			return
		}
		n := 0
		for rows.Next() {
			n++
			var res SearchResult
			if rows.Scan(&res.PageID, &res.SpaceID, &res.Title, &res.Tags) != nil {
				continue
			}
			wd := worlds[res.SpaceID]
			if wd == nil || wd.level(res.PageID) < View || len(out) >= enough {
				continue
			}
			res.SpaceKey, res.SpaceName, res.Path = wd.space.Key, wd.space.Name, wd.shownPath(res.PageID)
			out = append(out, res)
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
	if err := m.snippets(r, out, q, lang); err != nil {
		fail(w, err, "Search")
		return
	}
	platform.JSON(w, 200, out)
}

// snippets fills in the text around the matches, for the pages returned
// only, from the first 100,000 characters of each.
func (m *Module) snippets(r *http.Request, out []SearchResult, q, lang string) error {
	if len(out) == 0 {
		return nil
	}
	ctx := r.Context()
	ids := make([]string, len(out))
	byID := map[string]int{}
	for i, res := range out {
		ids[i] = res.PageID
		byID[res.PageID] = i
	}
	rows, err := m.DB.Query(ctx, `WITH x AS (SELECT CASE WHEN $3='' THEN NULL ELSE websearch_to_tsquery($4::regconfig,$3) END AS tq),
 b AS (SELECT id,translate(left(body,100000),chr(2)||chr(3),'') AS body FROM docs_pages WHERE tenant_id=$1 AND id::text=ANY($2))
 SELECT b.id::text,CASE WHEN x.tq IS NULL OR numnode(x.tq)=0 THEN '' ELSE ts_headline($4::regconfig,b.body,x.tq,'StartSel='||chr(2)||',StopSel='||chr(3)||',MaxWords=35,MinWords=15,MaxFragments=2,FragmentDelimiter=" … "') END,
 left(b.body,20000) FROM b,x`, tenantOf(ctx), ids, q, lang)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, head, start string
		if err := rows.Scan(&id, &head, &start); err != nil {
			return err
		}
		i, ok := byID[id]
		if !ok {
			continue
		}
		head = plainText(head)
		if !strings.Contains(head, markStart) {
			// No word of the text matched (a title or tag match): the text
			// around a partial match, or the start of the page.
			head = plainText(snippet(start, q))
		}
		out[i].Snippet = head
	}
	return rows.Err()
}

// remember keeps a search in the person's recent searches (the newest
// maxRecent). It is best effort: a search works without it.
func (m *Module) remember(r *http.Request, user, q, space string, tags []string) {
	ctx := r.Context()
	t := tenantOf(ctx)
	key := strings.ToLower(q) + "\x1f" + space + "\x1f" + strings.Join(tags, ",")
	if len(key) > 1000 {
		return
	}
	_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO docs_recent_searches(tenant_id,user_id,key,query,space,tags) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant_id,user_id,key) DO UPDATE SET query=EXCLUDED.query,searched_at=now()`, t, user, key, q, space, tags); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM docs_recent_searches WHERE tenant_id=$1 AND user_id=$2 AND key NOT IN
 (SELECT key FROM docs_recent_searches WHERE tenant_id=$1 AND user_id=$2 ORDER BY searched_at DESC LIMIT $3)`, t, user, maxRecent)
		return err
	})
}

// recentSearches lists the caller's own recent searches.
func (m *Module) recentSearches(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	rows, err := m.DB.Query(ctx, `SELECT query,space,tags,searched_at FROM docs_recent_searches WHERE tenant_id=$1 AND user_id=$2 ORDER BY searched_at DESC LIMIT $3`, tenantOf(ctx), u.ID, maxRecent)
	if err != nil {
		fail(w, err, "Recent searches")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (RecentSearch, error) {
		var s RecentSearch
		return s, row.Scan(&s.Query, &s.Space, &s.Tags, &s.SearchedAt)
	})
	if err != nil {
		fail(w, err, "Recent searches")
		return
	}
	platform.JSON(w, 200, out)
}

// clearRecentSearches forgets the caller's recent searches.
func (m *Module) clearRecentSearches(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, err := m.DB.Exec(ctx, `DELETE FROM docs_recent_searches WHERE tenant_id=$1 AND user_id=$2`, tenantOf(ctx), platform.CurrentUser(r).ID); err != nil {
		fail(w, err, "Recent searches")
		return
	}
	w.WriteHeader(204)
}

var (
	// linkTail is a Markdown link's address, which says nothing to a
	// reader of a snippet: "[text](address)" reads as "text".
	linkTail  = regexp.MustCompile(`\]\([^)]*\)?`)
	rules     = regexp.MustCompile(`-{3,}|={3,}`)
	markupSet = strings.NewReplacer("[", "", "]", "", "#", "", "|", " ", "*", "", "`", "", "> ", "")
)

// plainText takes Markdown syntax out of a snippet, keeping the match
// marks, in time proportional to its length.
func plainText(s string) string {
	s = linkTail.ReplaceAllString(s, "")
	s = rules.ReplaceAllString(s, " ")
	s = markupSet.Replace(s)
	return strings.Join(strings.Fields(s), " ")
}
