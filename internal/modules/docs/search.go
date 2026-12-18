package docs

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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
// to pages carrying all of them). Words also match as the start of longer
// ones ("back" finds "backups"), through the same search index. Rights are
// part of the query: the pages the caller may read are worked out first
// (readableIn) and the database only ever returns those, so the limit
// counts readable pages, in a stable order (rank, last change, ID). Text
// around the matches is worked out only for the pages returned. record=1
// keeps the search in the caller's recent searches.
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
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM docs_spaces WHERE tenant_id=$1 AND deleted_at IS NULL ORDER BY id`, t)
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
	rd := m.readableIn(ctx, v, ids)
	out := []SearchResult{}
	if len(rd.spaces) == 0 && len(rd.pages) == 0 {
		platform.JSON(w, 200, out)
		return
	}
	lang := m.settingsOrDefault(ctx).SearchLanguage
	rows, err := m.DB.Query(ctx, `WITH x AS (SELECT CASE WHEN $3='' THEN NULL ELSE websearch_to_tsquery($7::regconfig,$3) END AS tq,
 CASE WHEN $2='' THEN NULL ELSE to_tsquery($7::regconfig,$2) END AS pq)
 SELECT p.id::text,p.space_id::text,p.title,p.tags FROM docs_pages p,x
 WHERE p.tenant_id=$1 AND (p.space_id=ANY($4::uuid[]) OR p.id=ANY($5::uuid[])) AND p.deleted_at IS NULL
 AND ($3='' OR p.search @@ x.tq OR (x.pq IS NOT NULL AND p.search @@ x.pq)) AND (cardinality($8::text[])=0 OR p.tags @> $8::text[])
 ORDER BY COALESCE(ts_rank_cd(p.search,x.tq,32),0)+COALESCE(ts_rank_cd(p.search,x.pq,32),0)/2 DESC,p.updated_at DESC,p.id
 LIMIT $6`, t, prefixQuery(q), q, rd.spaces, rd.pages, maxResults, lang, tags)
	if err != nil {
		fail(w, err, "Search")
		return
	}
	for rows.Next() {
		var res SearchResult
		if err := rows.Scan(&res.PageID, &res.SpaceID, &res.Title, &res.Tags); err != nil {
			rows.Close()
			fail(w, err, "Search")
			return
		}
		wd := rd.worlds[res.SpaceID]
		if wd == nil {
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
	if err := m.snippets(r, out, q, lang); err != nil {
		fail(w, err, "Search")
		return
	}
	platform.JSON(w, 200, out)
}

// maxResults is how many pages a search returns.
const maxResults = 50

var wordPattern = regexp.MustCompile(`[\p{L}\p{N}]+`)

// prefixQuery is a tsquery matching the words of q as the start of longer
// words ("back:* & up:*"), or "" for none. Only letters and digits reach
// it, at most 8 words of 50 characters.
func prefixQuery(q string) string {
	words := wordPattern.FindAllString(strings.ToLower(q), 8)
	parts := make([]string, 0, len(words))
	for _, w := range words {
		if r := []rune(w); len(r) > 50 {
			w = string(r[:50])
		}
		parts = append(parts, w+":*")
	}
	return strings.Join(parts, " & ")
}

// readable is what a reader may read, in a form a query can filter on:
// spaces where they may read every page, and in the other spaces the pages
// they may read.
type readable struct {
	worlds map[string]*world
	spaces []string
	pages  []string
}

// readableIn works out what v may read in the spaces named.
func (m *Module) readableIn(ctx context.Context, v Viewer, ids []string) readable {
	rd := readable{worlds: map[string]*world{}, spaces: []string{}, pages: []string{}}
	for _, id := range ids {
		wd, err := m.loadWorld(ctx, v, id, false)
		if err != nil || !wd.reach {
			continue
		}
		rd.add(wd)
	}
	return rd
}

func (rd *readable) add(wd *world) {
	if _, ok := rd.worlds[wd.space.ID]; ok {
		return
	}
	rd.worlds[wd.space.ID] = wd
	all := true
	var some []string
	for id, n := range wd.nodes {
		if n.Deleted {
			continue
		}
		if wd.level(id) >= View {
			some = append(some, id)
		} else {
			all = false
		}
	}
	if all {
		rd.spaces = append(rd.spaces, wd.space.ID)
	} else {
		rd.pages = append(rd.pages, some...)
	}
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

// searchVector is how a page's search vector is made: its title (weight
// A), tags (B) and the first 200,000 characters of its text (C), in the
// tenant's search language. Core sets it whenever it changes a page's
// title, tags or text (indexPages), not a trigger: snapshots carry tables,
// not functions, so the schema holds none of its own.
const searchVector = `setweight(to_tsvector(l.lang::regconfig,p.title),'A')||setweight(to_tsvector(l.lang::regconfig,array_to_string(p.tags,' ')),'B')||setweight(to_tsvector(l.lang::regconfig,left(p.body,200000)),'C')`

// execer is the pool or a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// indexPages sets the search vector and search language of the pages that
// pick chooses: a condition on q (docs_pages) and s (the tenant's
// docs_settings, if any), with what may follow a WHERE clause (LIMIT,
// FOR UPDATE). It returns how many pages it indexed.
func indexPages(ctx context.Context, db execer, pick string, args ...any) (int64, error) {
	tag, err := db.Exec(ctx, `UPDATE docs_pages p SET search=`+searchVector+`,search_lang=l.lang
 FROM (SELECT q.tenant_id,q.id,COALESCE(s.search_language,'simple') AS lang FROM docs_pages q LEFT JOIN docs_settings s ON s.tenant_id=q.tenant_id
 WHERE `+pick+`) l WHERE p.tenant_id=l.tenant_id AND p.id=l.id`, args...)
	return tag.RowsAffected(), err
}

// indexPage indexes one page again after its title, tags or text changed.
func indexPage(ctx context.Context, db execer, tenant int64, id string) error {
	_, err := indexPages(ctx, db, `q.tenant_id=$1 AND q.id=$2::uuid`, tenant, id)
	return err
}
