package search

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/search/query"
)

// Ref is another resource a hit belongs to, shown only when the caller can
// see it.
type Ref struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Hit is one entity match.
type Hit struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Context []Ref  `json:"context"`
	// Detail is a short second line: an image, a domain, a description.
	Detail    string     `json:"detail,omitempty"`
	Highlight [][2]int   `json:"highlight,omitempty"`
	Nav       Navigation `json:"nav"`
	Source    string     `json:"source"`
	// Status, Tags, Snippet, Fields and Changed are sent when the level
	// of detail asked for includes them (detail.go).
	Status  string     `json:"status,omitempty"`
	Tags    []string   `json:"tags,omitempty"`
	Snippet *Snippet   `json:"snippet,omitempty"`
	Fields  []KeyValue `json:"fields,omitempty"`
	Changed *time.Time `json:"changed,omitempty"`
	// What the document holds, for shape.
	keywords  []string
	body      string
	facets    map[string]any
	changedAt time.Time
	score     float64
	refs      []string
	acl       [3][]string
	minRole   string
	grantable bool
}

// Navigation carries what the web app needs to open a hit.
type Navigation struct {
	EnvironmentID string `json:"environmentId,omitempty"`
	StackID       string `json:"stackId,omitempty"`
	Container     string `json:"container,omitempty"`
	WorkspaceID   string `json:"workspaceId,omitempty"`
	Plugin        string `json:"plugin,omitempty"`
	Tab           string `json:"tab,omitempty"`
	// Connection is the plugin connection a live hit came from (plugin
	// API 17), for its link.
	Connection string `json:"connection,omitempty"`
	Link       string `json:"link,omitempty"`
}

// Group is a type's hits in the palette.
type Group struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	Icon  string `json:"icon"`
	Hits  []Hit  `json:"hits"`
	// More is set when the type has more matches in the caller's scope.
	More bool `json:"more"`
}

// SearchResults answers the palette.
type SearchResults struct {
	Groups   []Group   `json:"groups"`
	Commands []Command `json:"commands"`
	// Rebuilding is set while the index is being rebuilt.
	Rebuilding bool `json:"rebuilding"`
}

// SearchPage answers the search page.
type SearchPage struct {
	Hits       []Hit              `json:"hits"`
	Total      int                `json:"total"`
	NextCursor string             `json:"nextCursor,omitempty"`
	Facets     map[string][]Facet `json:"facets,omitempty"`
	Rebuilding bool               `json:"rebuilding"`
}

// Facet is one facet value with its count in the caller's scope.
type Facet struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

const (
	perGroup  = 8
	pageLimit = 25
)

// parse reads q and splits off in: terms.
func parseQuery(w http.ResponseWriter, raw string) (query.Node, bool) {
	n, err := query.Parse(raw)
	if err != nil {
		var e *query.Error
		if errors.As(err, &e) {
			platform.JSON(w, 400, map[string]any{"error": e.Message, "at": e.At})
		} else {
			platform.Error(w, 400, err.Error())
		}
		return nil, false
	}
	return n, true
}

func queryError(w http.ResponseWriter, err error) {
	var e *query.Error
	if errors.As(err, &e) {
		platform.JSON(w, 400, map[string]any{"error": e.Message, "at": e.At})
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		platform.Error(w, 503, "The search took too long; narrow it down")
		return
	}
	slog.Error("Search failed", "error", err)
	platform.Error(w, 500, "Search failed")
}

// empty reports an index that has not been built yet.
func (m *Module) empty(ctx context.Context) bool {
	var some bool
	_ = m.read.QueryRow(ctx, `SELECT rebuilding AND NOT EXISTS(SELECT 1 FROM search_docs) FROM search_state`).Scan(&some)
	return some
}

// markUnsettled says an answer must not be kept (docs/PERFORMANCE.md)
// while the index is rebuilding or has changes queued: it may miss them.
func (m *Module) markUnsettled(w http.ResponseWriter, ctx context.Context) {
	settled := false
	_ = m.read.QueryRow(ctx, `SELECT NOT rebuilding AND NOT EXISTS(SELECT 1 FROM search_outbox) FROM search_state`).Scan(&settled)
	if !settled {
		w.Header().Set(perfcache.NotKeptHeader, "1")
	}
}

func (m *Module) rebuilding(ctx context.Context) bool {
	var b bool
	_ = m.read.QueryRow(ctx, `SELECT rebuilding FROM search_state`).Scan(&b)
	return b
}

// palette answers GET /api/search.
func (m *Module) palette(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("q"))
	if n := utf8.RuneCountInString(raw); n < 1 || n > 200 {
		platform.Error(w, 400, "Search for 1 to 200 characters")
		return
	}
	d, err := ParseDetail(r.URL.Query())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.allow(w, r, false) {
		return
	}
	// The old palette is not scoped by tenant: inside a tenant an empty
	// index answers from the index (nothing) instead.
	if m.Legacy != nil && tenant.Of(r.Context()) == tenant.Platform && m.empty(r.Context()) && utf8.RuneCountInString(raw) >= 2 && utf8.RuneCountInString(raw) <= 100 {
		m.Legacy(w, r)
		return
	}
	n, ok := parseQuery(w, raw)
	if !ok {
		return
	}
	s, err := m.scope(r)
	if err != nil {
		platform.Error(w, 500, "Search failed")
		return
	}
	out := SearchResults{Groups: []Group{}, Commands: []Command{}, Rebuilding: m.rebuilding(r.Context())}
	m.markUnsettled(w, r.Context())
	kinds := splitList(r.URL.Query().Get("kinds"))
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	single := utf8.RuneCountInString(raw) < 2
	hits, more, err := m.entities(ctx, s, n, kinds, single, perGroup, d)
	if err != nil {
		queryError(w, err)
		return
	}
	byType := map[string]*Group{}
	var order []string
	for _, h := range hits {
		g := byType[h.Type]
		if g == nil {
			t := m.types.get(h.Type)
			g = &Group{Type: h.Type, Label: h.Type, Hits: []Hit{}, More: more[h.Type]}
			if t != nil {
				g.Label, g.Icon = t.Label, t.Icon
			}
			byType[h.Type] = g
			order = append(order, h.Type)
		}
		g.Hits = append(g.Hits, h)
	}
	for _, typ := range order {
		out.Groups = append(out.Groups, *byType[typ])
	}
	if !single {
		for _, g := range m.liveHits(ctx, s, raw) {
			for i := range g.Hits {
				m.shape(&g.Hits[i], d, liveWords(n))
			}
			if s.typeShown(g.Type) {
				out.Groups = append(out.Groups, g)
			}
		}
	}
	out.Commands = m.matchCommands(r, s, raw, hits)
	platform.JSON(w, 200, out)
}

// results answers GET /api/search/results.
func (m *Module) results(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	raw := strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(raw) > query.MaxLength {
		platform.Error(w, 400, "Queries are limited to 2000 characters")
		return
	}
	d, err := ParseDetail(q)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.allow(w, r, false) {
		return
	}
	n, ok := parseQuery(w, raw)
	if !ok {
		return
	}
	limit := pageLimit
	if v := q.Get("limit"); v != "" {
		if l, err := strconv.Atoi(v); err == nil && l >= 1 && l <= 100 {
			limit = l
		} else {
			platform.Error(w, 400, "limit is 1–100")
			return
		}
	}
	offset := 0
	if c := q.Get("cursor"); c != "" {
		var cur cursor
		if !m.openCursor(c, raw, &cur) {
			platform.Error(w, 400, "The cursor does not belong to this search")
			return
		}
		offset = cur.Offset
	}
	s, err := m.scope(r)
	if err != nil {
		platform.Error(w, 500, "Search failed")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	hits, total, err := m.page(ctx, s, n, splitList(q.Get("kinds")), limit, offset, d)
	if err != nil {
		queryError(w, err)
		return
	}
	out := SearchPage{Hits: hits, Total: total, Rebuilding: m.rebuilding(ctx)}
	m.markUnsettled(w, ctx)
	if offset+len(hits) < total {
		out.NextCursor = m.sealCursor(raw, cursor{Offset: offset + len(hits)})
	}
	if q.Get("facets") == "1" {
		if out.Facets, err = m.facets(ctx, s, n, splitList(q.Get("kinds"))); err != nil {
			queryError(w, err)
			return
		}
	}
	platform.JSON(w, 200, out)
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// base builds the FROM and WHERE of an entity search in scope.
func (m *Module) base(b *sqlBuilder, s *Scope, n query.Node, kinds []string) (entityQuery, string, error) {
	n = query.Without(n, "in")
	q, err := m.compileEntities(b, n, s, time.Now())
	if err != nil {
		return q, "", err
	}
	cond, args := s.predicate("d", len(b.args)+1)
	b.args = append(b.args, args...)
	where := q.where + " AND " + cond + " AND d.source NOT IN (SELECT unnest(" + b.arg(m.disabledSources()) + "::text[]))"
	if len(kinds) > 0 {
		where += " AND d.type=ANY(" + b.arg(kinds) + ")"
	}
	// Results of a type whose section the person hid are left out.
	if hidden := s.hiddenTypes(); len(hidden) > 0 {
		where += " AND d.type<>ALL(" + b.arg(hidden) + ")"
	}
	if !s.typeShown("plugin:") {
		where += " AND d.type NOT LIKE 'plugin:%'"
	}
	return q, where, nil
}

// score ranks a hit (§6.4).
func (m *Module) score(b *sqlBuilder, q entityQuery, userID string) string {
	parts := []string{"0"}
	if len(q.words) > 0 {
		w := strings.Join(q.words, " ")
		ws := b.arg(w)
		parts = append(parts,
			"CASE WHEN lower(d.name)="+ws+" THEN 8 ELSE 0 END",
			"CASE WHEN lower(d.name) LIKE "+b.arg(likeEscape(w)+"%")+" THEN 4 ELSE 0 END",
			"CASE WHEN d.keywords @> ARRAY["+ws+"]::text[] THEN 2 ELSE 0 END",
			"ts_rank_cd("+docText+",plainto_tsquery('simple',"+ws+"),32)")
		if m.trgm != "" {
			parts = append(parts, "3*"+m.trgmFunc("similarity")+"(lower(d.name),"+ws+")")
		}
	}
	// rr is the caller's recents, joined by recentJoin.
	parts = append(parts, "COALESCE(1.5*exp(-extract(epoch FROM now()-rr.last_at)/1209600),0)")
	var weights []string
	for _, t := range m.types.all() {
		if t.Weight != 0 {
			weights = append(weights, "WHEN "+b.arg(t.Name)+" THEN "+strconv.FormatFloat(t.Weight-1, 'f', 2, 64))
		}
	}
	if len(weights) > 0 {
		parts = append(parts, "CASE d.type "+strings.Join(weights, " ")+" ELSE 0 END")
	}
	return strings.Join(parts, "+")
}

// recentJoin joins the caller's recent results as rr, for the score.
func recentJoin(b *sqlBuilder, userID string) string {
	return "LEFT JOIN search_recent rr ON rr.user_id=" + b.arg(userID) + " AND rr.type=d.type AND rr.id=d.id"
}

const hitColumns = `d.type,d.id,d.name,d.keywords,d.body,d.facets,d.refs,d.source,d.acl_any,d.acl_all,d.min_role,d.grantable,d.changed_at`

func scanHit(row interface{ Scan(...any) error }, extra ...any) (Hit, error) {
	var h Hit
	dest := append([]any{&h.Type, &h.ID, &h.Name, &h.keywords, &h.body, &h.facets, &h.refs, &h.Source, &h.acl[0], &h.acl[1], &h.minRole, &h.grantable, &h.changedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return h, err
	}
	str := func(k string) string { v, _ := h.facets[k].(string); return v }
	h.Nav = Navigation{EnvironmentID: str("environmentId"), StackID: str("stackId"), Container: str("container"), WorkspaceID: str("workspace"), Plugin: str("plugin"), Tab: str("tab")}
	return h, nil
}

// liveWords are a query's positive free-text words, for the highlights of
// hits that do not come from the index.
func liveWords(n query.Node) []string {
	var out []string
	query.Walk(n, func(t *query.Term, neg bool) {
		if t.Field == "" && !neg && t.Op != query.Regex {
			out = append(out, strings.ToLower(t.Value))
		}
	})
	return out
}

// entities finds the top hits per type. single limits a one-character
// query to the caller's recent items.
func (m *Module) entities(ctx context.Context, s *Scope, n query.Node, kinds []string, single bool, per int, d Detail) ([]Hit, map[string]bool, error) {
	b := &sqlBuilder{}
	q, where, err := m.base(b, s, n, kinds)
	if err != nil {
		return nil, nil, err
	}
	if single {
		where += " AND EXISTS(SELECT 1 FROM search_recent r WHERE r.user_id=" + b.arg(s.User.ID) + " AND r.type=d.type AND r.id=d.id)"
	}
	score := m.score(b, q, s.User.ID)
	// Rank a capped candidate set, then keep the best per type; more is
	// whether a type has more than it shows among the candidates.
	sql := `WITH c AS (SELECT ` + hitColumns + `,` + score + ` AS score FROM search_docs d ` + recentJoin(b, s.User.ID) + ` WHERE ` + where + ` ORDER BY score DESC LIMIT 2000)
 SELECT ` + hitColumns + `,score,n FROM (SELECT d.*,row_number() OVER (PARTITION BY d.type ORDER BY d.score DESC,lower(d.name)) AS rn,count(*) OVER (PARTITION BY d.type) AS n FROM c d) d
 WHERE rn<=` + strconv.Itoa(per) + ` ORDER BY score DESC,lower(name) LIMIT 200`
	if m.Explain {
		m.explain(ctx, sql, b.args)
	}
	rows, err := m.read.Query(ctx, sql, b.args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var hits []Hit
	more := map[string]bool{}
	for rows.Next() {
		var count int
		var sc float64
		h, err := scanHit(rows, &sc, &count)
		if err != nil {
			return nil, nil, err
		}
		h.score = sc
		if count > per {
			more[h.Type] = true
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows.Close()
	hits = m.verify(ctx, s, hits)
	m.finish(ctx, s, hits, q.words, d)
	return hits, more, nil
}

// page returns one page of hits across types, ranked.
func (m *Module) page(ctx context.Context, s *Scope, n query.Node, kinds []string, limit, offset int, d Detail) ([]Hit, int, error) {
	b := &sqlBuilder{}
	q, where, err := m.base(b, s, n, kinds)
	if err != nil {
		return nil, 0, err
	}
	score := m.score(b, q, s.User.ID)
	rows, err := m.read.Query(ctx, `SELECT `+hitColumns+`,`+score+` AS score,count(*) OVER () FROM search_docs d `+recentJoin(b, s.User.ID)+` WHERE `+where+
		` ORDER BY score DESC,lower(d.name),d.type,d.id LIMIT `+strconv.Itoa(limit)+` OFFSET `+strconv.Itoa(offset), b.args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	hits := []Hit{}
	total := 0
	for rows.Next() {
		var sc float64
		h, err := scanHit(rows, &sc, &total)
		if err != nil {
			return nil, 0, err
		}
		h.score = sc
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	if total == 0 && offset > 0 {
		// Past the end: count without the page.
		b2 := &sqlBuilder{}
		_, where2, err := m.base(b2, s, n, kinds)
		if err == nil {
			_ = m.read.QueryRow(ctx, `SELECT count(*) FROM search_docs d WHERE `+where2, b2.args...).Scan(&total)
		}
	}
	hits = m.verify(ctx, s, hits)
	// The total counts only what the person may see: the documents a
	// type's re-check drops are left out, not only those on this page.
	if total -= m.unseen(ctx, s, n, kinds); total < offset+len(hits) {
		total = offset + len(hits)
	}
	m.finish(ctx, s, hits, q.words, d)
	return hits, total, nil
}

// maxRecheck bounds the documents unseen re-checks for one total.
const maxRecheck = 5000

// unseen counts the documents matching the query that their type's
// Visible re-check drops for s (up to maxRecheck of them).
func (m *Module) unseen(ctx context.Context, s *Scope, n query.Node, kinds []string) int {
	if s.All {
		return 0
	}
	var typed []string
	for _, t := range m.types.all() {
		if t.Visible != nil && (len(kinds) == 0 || slices.Contains(kinds, t.Name)) {
			typed = append(typed, t.Name)
		}
	}
	if len(typed) == 0 {
		return 0
	}
	b := &sqlBuilder{}
	_, where, err := m.base(b, s, n, typed)
	if err != nil {
		return 0
	}
	rows, err := m.read.Query(ctx, `SELECT d.type,d.id FROM search_docs d WHERE `+where+` LIMIT `+strconv.Itoa(maxRecheck), b.args...)
	if err != nil {
		return 0
	}
	byType := map[string][]string{}
	for rows.Next() {
		var typ, id string
		if rows.Scan(&typ, &id) == nil {
			byType[typ] = append(byType[typ], id)
		}
	}
	rows.Close()
	dropped := 0
	for typ, ids := range byType {
		t := m.types.get(typ)
		if t == nil || t.Visible == nil {
			continue
		}
		seen := t.Visible(ctx, s, ids)
		for _, id := range ids {
			if !seen[id] {
				dropped++
			}
		}
	}
	return dropped
}

// verify re-checks every hit in Go, independently of the SQL predicate
// (§9.1, rule 4). A hit that fails is dropped and reported by type and ID
// only.
func (m *Module) verify(ctx context.Context, s *Scope, hits []Hit) []Hit {
	if s.All {
		return hits
	}
	byType := map[string][]string{}
	for _, h := range hits {
		byType[h.Type] = append(byType[h.Type], h.ID)
	}
	extra := map[string]map[string]bool{}
	for typ, ids := range byType {
		if t := m.types.get(typ); t != nil && t.Visible != nil {
			extra[typ] = t.Visible(ctx, s, ids)
		}
	}
	out := hits[:0]
	for _, h := range hits {
		ok := s.Sees(h.acl[0], h.acl[1], h.minRole, h.grantable)
		if v, checked := extra[h.Type]; ok && checked {
			ok = v[h.ID]
		}
		if !ok {
			m.mismatch(ctx, h.Type, h.ID)
			continue
		}
		out = append(out, h)
	}
	return out
}

// mismatch records a hit the SQL scope let through and the re-check did
// not, and re-reads the document so the index catches up.
func (m *Module) mismatch(ctx context.Context, typ, id string) {
	m.mismatches.Add(1)
	slog.WarnContext(ctx, "Search: search.acl_mismatch", "type", typ, "id", id)
	m.Touch(context.WithoutCancel(ctx), nil, typ, id)
}

// finish resolves context references (when d asks for the location; a
// smaller level skips the lookup), highlights and what else d asks for.
func (m *Module) finish(ctx context.Context, s *Scope, hits []Hit, words []string, d Detail) {
	var types, ids []string
	for _, h := range hits {
		if !d.Location {
			break
		}
		for _, ref := range h.refs {
			typ, id, ok := strings.Cut(ref, "/")
			if ok {
				types, ids = append(types, refType(typ)), append(ids, id)
			}
		}
	}
	names := map[string]string{}
	if len(ids) > 0 {
		b := &sqlBuilder{}
		cond, args := s.predicate("d", 3)
		b.args = append([]any{types, ids}, args...)
		rows, err := m.read.Query(ctx, `SELECT d.type,d.id,d.name,d.acl_any,d.acl_all,d.min_role,d.grantable FROM search_docs d
 JOIN unnest($1::text[],$2::text[]) AS r(type,id) ON r.type=d.type AND r.id=d.id WHERE `+cond, b.args...)
		if err == nil {
			for rows.Next() {
				var typ, id, name, role string
				var any, all []string
				var grantable bool
				// The referenced document must itself pass the re-check.
				if rows.Scan(&typ, &id, &name, &any, &all, &role, &grantable) == nil && s.Sees(any, all, role, grantable) {
					names[typ+"/"+id] = name
				}
			}
			rows.Close()
		}
	}
	for i := range hits {
		hits[i].Context = []Ref{}
		for _, ref := range hits[i].refs {
			typ, id, _ := strings.Cut(ref, "/")
			if name, ok := names[refType(typ)+"/"+id]; ok {
				hits[i].Context = append(hits[i].Context, Ref{Type: refType(typ), ID: id, Name: name})
			}
		}
		hits[i].Highlight = Highlight(hits[i].Name, words)
		m.shape(&hits[i], d, words)
	}
}

// refType maps a reference's permission kind to the type that names it.
func refType(kind string) string {
	return kind
}

// facets counts the caller's matches by type and by the facet fields.
func (m *Module) facets(ctx context.Context, s *Scope, n query.Node, kinds []string) (map[string][]Facet, error) {
	out := map[string][]Facet{}
	b := &sqlBuilder{}
	_, where, err := m.base(b, s, n, kinds)
	if err != nil {
		return nil, err
	}
	rows, err := m.read.Query(ctx, `SELECT d.type,count(*) FROM search_docs d WHERE `+where+` GROUP BY d.type ORDER BY count(*) DESC`, b.args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f Facet
		if rows.Scan(&f.Value, &f.Count) == nil {
			f.Label = f.Value
			if t := m.types.get(f.Value); t != nil {
				f.Label = t.Label
			}
			out["type"] = append(out["type"], f)
		}
	}
	rows.Close()
	fields := map[string]Field{}
	for _, t := range m.types.all() {
		for _, f := range append(append([]Field{}, common...), t.Fields...) {
			if f.Facet && f.Name != "type" {
				fields[f.Name] = f
			}
		}
	}
	names := make([]string, 0, len(fields))
	for n := range fields {
		names = append(names, n)
	}
	sort.Strings(names)
	// Every facet field in one pass over the matches (up to 10,000 of
	// them: past that the counts are of the first 10,000).
	b = &sqlBuilder{}
	_, where, err = m.base(b, s, n, kinds)
	if err != nil {
		return nil, err
	}
	rows, err = m.read.Query(ctx, `WITH c AS (SELECT d.facets FROM search_docs d WHERE `+where+` LIMIT 10000),
 v AS (SELECT f.key,x AS value FROM c,jsonb_each(c.facets) f,jsonb_array_elements_text(CASE WHEN jsonb_typeof(f.value)='array' THEN f.value ELSE jsonb_build_array(f.value) END) x
  WHERE f.key=ANY(`+b.arg(names)+`)),
 n AS (SELECT key,value,count(*) AS n,row_number() OVER (PARTITION BY key ORDER BY count(*) DESC,value) AS rn FROM v GROUP BY key,value)
 SELECT key,value,n FROM n WHERE rn<=12 ORDER BY key,rn`, b.args...)
	if err != nil {
		return nil, err
	}
	lists := map[string][]Facet{}
	for rows.Next() {
		var key string
		var fv Facet
		if rows.Scan(&key, &fv.Value, &fv.Count) == nil {
			fv.Label = fv.Value
			lists[key] = append(lists[key], fv)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, name := range names {
		f, list := fields[name], lists[name]
		if f.Kind == "ref" {
			// A reference facet names its values only when the caller can
			// see them; the rest are left out, never shown as IDs.
			list = m.nameRefs(ctx, s, f.Ref, list)
		}
		if len(list) > 0 {
			out[name] = list
		}
	}
	return out, nil
}

func (m *Module) nameRefs(ctx context.Context, s *Scope, typ string, list []Facet) []Facet {
	ids := make([]string, len(list))
	for i, f := range list {
		ids[i] = f.Value
	}
	cond, args := s.predicate("d", 3)
	rows, err := m.read.Query(ctx, `SELECT d.id,d.name,d.acl_any,d.acl_all,d.min_role,d.grantable FROM search_docs d WHERE d.type=$1 AND d.id=ANY($2) AND `+cond, append([]any{typ, ids}, args...)...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	names := map[string]string{}
	for rows.Next() {
		var id, name, role string
		var any, all []string
		var grantable bool
		if rows.Scan(&id, &name, &any, &all, &role, &grantable) == nil && s.Sees(any, all, role, grantable) {
			names[id] = name
		}
	}
	out := list[:0]
	for _, f := range list {
		if name, ok := names[f.Value]; ok {
			f.Label = name
			out = append(out, f)
		}
	}
	return out
}

// TypesResponse lists searchable types and fields.
type TypesResponse struct {
	Types  []*Type `json:"types"`
	Common []Field `json:"common"`
	// Sources are the text sources (in:) the caller may search.
	Sources []string `json:"sources"`
}

func (m *Module) typesHTTP(w http.ResponseWriter, r *http.Request) {
	s, err := m.scope(r)
	if err != nil {
		platform.Error(w, 500, "Search failed")
		return
	}
	out := TypesResponse{Types: []*Type{}, Common: common, Sources: []string{"entities"}}
	for _, t := range m.types.all() {
		if s.typeShown(t.Name) {
			out.Types = append(out.Types, t)
		}
	}
	for _, src := range m.textSources() {
		if src.allowed(r, s) {
			out.Sources = append(out.Sources, src.Name)
		}
	}
	platform.JSON(w, 200, out)
}

// Suggestions are field values for autocomplete.
type Suggestions struct {
	Values []Facet `json:"values"`
}

func (m *Module) suggestHTTP(w http.ResponseWriter, r *http.Request) {
	field := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("field")))
	prefix := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("prefix")))
	if field == "" || len(prefix) > 100 {
		platform.Error(w, 400, "field is required and prefix is at most 100 characters")
		return
	}
	if !m.allow(w, r, false) {
		return
	}
	s, err := m.scope(r)
	if err != nil {
		platform.Error(w, 500, "Search failed")
		return
	}
	out := Suggestions{Values: []Facet{}}
	ctx := r.Context()
	switch {
	case field == "type":
		for _, t := range m.types.all() {
			if strings.HasPrefix(t.Name, prefix) {
				out.Values = append(out.Values, Facet{Value: t.Name, Label: t.Label})
			}
		}
		platform.JSON(w, 200, out)
		return
	case field == "in":
		for _, src := range append([]string{"entities"}, m.sourceNames(r, s)...) {
			if strings.HasPrefix(src, prefix) {
				out.Values = append(out.Values, Facet{Value: src, Label: src})
			}
		}
		platform.JSON(w, 200, out)
		return
	}
	f, ok := m.types.field(m.types.all(), field)
	if !ok {
		platform.JSON(w, 200, out)
		return
	}
	b := &sqlBuilder{}
	cond, args := s.predicate("d", 1)
	b.args = args
	var sql string
	if f.Kind == "ref" {
		sql = `SELECT d.name,d.name,count(*) FROM search_docs d WHERE d.type=` + b.arg(f.Ref) + ` AND lower(d.name) LIKE ` + b.arg(likeEscape(prefix)+"%") + ` AND ` + cond + ` GROUP BY d.name ORDER BY d.name LIMIT 20`
	} else {
		key := b.arg(f.Name)
		sql = `SELECT v,v,count(*) FROM search_docs d,jsonb_array_elements_text(CASE WHEN jsonb_typeof(d.facets->` + key + `)='array' THEN d.facets->` + key +
			` WHEN d.facets ? ` + key + ` THEN jsonb_build_array(d.facets->` + key + `) ELSE '[]'::jsonb END) v WHERE lower(v) LIKE ` + b.arg(likeEscape(prefix)+"%") + ` AND ` + cond + ` GROUP BY v ORDER BY count(*) DESC,v LIMIT 20`
	}
	rows, err := m.read.Query(ctx, sql, b.args...)
	if err != nil {
		platform.Error(w, 500, "Search failed")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var f Facet
		if rows.Scan(&f.Value, &f.Label, &f.Count) == nil {
			out.Values = append(out.Values, f)
		}
	}
	platform.JSON(w, 200, out)
}

// RecentInput records an opened result.
type RecentInput struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func (m *Module) recent(w http.ResponseWriter, r *http.Request) {
	var in RecentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := workspaces.Caller(r.Context())
	if in.Type == "" || in.ID == "" || len(in.Type) > 100 || len(in.ID) > 300 || u.ID == "" {
		platform.Error(w, 400, "type and id are required")
		return
	}
	s, err := m.scope(r)
	if err != nil {
		platform.Error(w, 500, "Could not record it")
		return
	}
	// Only documents the caller can see are recorded, so recents never
	// keep a reference to something hidden.
	var any, all []string
	var role string
	var grantable bool
	if m.read.QueryRow(r.Context(), `SELECT acl_any,acl_all,min_role,grantable FROM search_docs WHERE type=$1 AND id=$2 AND ($3::bigint=0 OR tenant_id=$3)`, in.Type, in.ID, s.Tenant()).Scan(&any, &all, &role, &grantable) != nil || !s.Sees(any, all, role, grantable) {
		// The same answer as for a recorded one.
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	_, _ = m.DB.Exec(r.Context(), `INSERT INTO search_recent(user_id,type,id) VALUES($1,$2,$3) ON CONFLICT(user_id,type,id) DO UPDATE SET hits=search_recent.hits+1,last_at=now()`, u.ID, in.Type, in.ID)
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM search_recent WHERE user_id=$1 AND (type,id) NOT IN (SELECT type,id FROM search_recent WHERE user_id=$1 ORDER BY last_at DESC LIMIT 200)`, u.ID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
