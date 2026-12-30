package search

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/search/query"
)

// TextQuery is a text search handed to a source: the query without in:,
// the time range and the source's position.
type TextQuery struct {
	Node query.Node
	// Words are positive free-text words and phrases, for highlights.
	Words    []string
	Regexes  []*regexp.Regexp
	From, To time.Time
	Limit    int
	// After continues below this position (newest first).
	After sourceCursor
}

// TextItem is one record, execution or log line.
type TextItem struct {
	Source string    `json:"source"`
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Level  string    `json:"level,omitempty"`
	Title  string    `json:"title,omitempty"`
	Line   string    `json:"line"`
	// Server is shown only when the caller can see it.
	Server  *Ref              `json:"server,omitempty"`
	Fields  map[string]string `json:"fields,omitempty"`
	Matches [][2]int          `json:"matches,omitempty"`
	Link    string            `json:"link,omitempty"`
	// Live marks lines read from the server just now rather than stored.
	Live bool `json:"live,omitempty"`
}

// TextPage answers a text search.
type TextPage struct {
	Items      []TextItem `json:"items"`
	Histogram  *Histogram `json:"histogram,omitempty"`
	Partial    bool       `json:"partial"`
	NextCursor string     `json:"nextCursor,omitempty"`
	// Notes explain what was not searched (a source still building its
	// index, live logs from one server only).
	Notes []string `json:"notes"`
}

// Histogram counts matches over time.
type Histogram struct {
	From   time.Time `json:"from"`
	Step   string    `json:"step"`
	Counts []int     `json:"counts"`
}

// TextSource is a searchable stream of records or lines. Other modules
// (incidents, compliance findings, Observability's logs) register theirs.
type TextSource struct {
	Name   string
	Label  string
	Fields []Field
	// Allowed says whether the caller may search the source at all;
	// otherwise in:<name> is reported as an unknown source.
	Allowed func(r *http.Request, s *Scope) bool
	// Search returns up to q.Limit items older than q.After, newest
	// first, in the caller's scope.
	Search func(ctx context.Context, s *Scope, q TextQuery) ([]TextItem, error)
	// Count counts matches per bucket, for the histogram (optional).
	Count func(ctx context.Context, s *Scope, q TextQuery, step time.Duration) ([]int, error)
}

type textSource = *TextSource

func (t *TextSource) allowed(r *http.Request, s *Scope) bool {
	// Text sources (the audit trail, alerts, incidents, logs, executions,
	// scripts, plugins' sources) do not filter by tenant, so inside a
	// tenant none answers: a search that cannot be shown to be limited to
	// the tenant is refused, with the answer an unknown source gets.
	if s != nil && s.InTenant() {
		return false
	}
	return t.Allowed == nil || t.Allowed(r, s)
}

// RegisterTextSource adds or replaces a text source.
func (m *Module) RegisterTextSource(src *TextSource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, s := range m.sources {
		if s.Name == src.Name {
			m.sources[i] = src
			return
		}
	}
	m.sources = append(m.sources, src)
}

func (m *Module) textSources() []*TextSource {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*TextSource{}, m.sources...)
}

func (m *Module) sourceNames(r *http.Request, s *Scope) []string {
	var out []string
	for _, src := range m.textSources() {
		if src.allowed(r, s) {
			out = append(out, src.name())
		}
	}
	return out
}

func (t *TextSource) name() string { return t.Name }

const textLimit = 100

// text answers GET /api/search/text.
func (m *Module) text(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	raw := strings.TrimSpace(q.Get("q"))
	if !m.allow(w, r, true) {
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
	names := query.Fields(n, "in")
	if len(names) == 0 {
		platform.JSON(w, 400, map[string]any{"error": "Choose what to search with in: (" + strings.Join(m.sourceNames(r, s), ", ") + ")", "at": 0})
		return
	}
	var sources []*TextSource
	for _, name := range names {
		var found *TextSource
		for _, src := range m.textSources() {
			if src.Name == strings.ToLower(name) && src.allowed(r, s) {
				found = src
			}
		}
		if found == nil {
			// The same answer for a source that does not exist and one the
			// caller may not search.
			platform.JSON(w, 400, map[string]any{"error": "Unknown source " + name + suggest(name, m.sourceNames(r, s)), "at": strings.Index(raw, name)})
			return
		}
		if !containsSource(sources, found) {
			sources = append(sources, found)
		}
	}
	limit := textLimit
	if v := q.Get("limit"); v != "" {
		l, err := strconv.Atoi(v)
		if err != nil || l < 1 || l > 500 {
			platform.Error(w, 400, "limit is 1–500")
			return
		}
		limit = l
	}
	now := time.Now()
	tq, err := textQuery(n, now)
	if err != nil {
		queryError(w, err)
		return
	}
	for _, p := range []struct {
		name string
		at   *time.Time
		end  bool
	}{{"from", &tq.From, false}, {"to", &tq.To, true}} {
		if v := q.Get(p.name); v != "" {
			t, err := query.Time(v, now, p.end)
			if err != nil {
				platform.Error(w, 400, p.name+": "+err.Error())
				return
			}
			*p.at = t
		}
	}
	if tq.To.IsZero() {
		tq.To = now
	}
	if tq.From.IsZero() {
		tq.From = tq.To.Add(-24 * time.Hour)
	}
	if !tq.From.Before(tq.To) {
		platform.Error(w, 400, "from must be before to")
		return
	}
	tq.Limit = limit
	var cur cursor
	if c := q.Get("cursor"); c != "" && !m.openCursor(c, raw, &cur) {
		platform.Error(w, 400, "The cursor does not belong to this search")
		return
	}
	// The whole search is time-boxed; sources that run out of time leave
	// the page partial, with a cursor to continue.
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	out := TextPage{Items: []TextItem{}, Notes: []string{}}
	type result struct {
		src   *TextSource
		items []TextItem
	}
	var results []result
	for _, src := range sources {
		pos := cur.Sources[src.Name]
		if pos.Done {
			continue
		}
		sq := tq
		sq.After = pos
		items, err := src.Search(ctx, s, sq)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				out.Partial = true
				continue
			}
			var e *query.Error
			if errors.As(err, &e) {
				queryError(w, err)
				return
			}
			var note *Note
			if errors.As(err, &note) {
				out.Notes = append(out.Notes, note.Text)
				continue
			}
			platform.Error(w, 500, "Search failed")
			return
		}
		results = append(results, result{src, items})
	}
	// Merge newest first and keep where each source stopped.
	var all []TextItem
	for _, res := range results {
		all = append(all, res.items...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].At.Equal(all[j].At) {
			return all[i].ID > all[j].ID
		}
		return all[i].At.After(all[j].At)
	})
	if len(all) > limit {
		all = all[:limit]
	}
	next := cursor{Sources: map[string]sourceCursor{}}
	for k, v := range cur.Sources {
		next.Sources[k] = v
	}
	more := out.Partial
	for _, res := range results {
		last, used := sourceCursor{}, 0
		for _, it := range all {
			if it.Source == res.src.Name {
				last, used = sourceCursor{At: it.At, ID: it.ID}, used+1
			}
		}
		switch {
		case used == 0 && len(res.items) == 0:
			next.Sources[res.src.Name] = sourceCursor{Done: true}
		case used == 0:
			more = true
		case used < len(res.items) || len(res.items) >= limit:
			next.Sources[res.src.Name] = last
			more = true
		default:
			next.Sources[res.src.Name] = sourceCursor{At: last.At, ID: last.ID, Done: len(res.items) < limit}
			more = more || len(res.items) >= limit
		}
	}
	out.Items = all
	for i := range out.Items {
		if out.Items[i].Matches == nil {
			out.Items[i].Matches = matchSpans(out.Items[i].Line, tq.Words, tq.Regexes)
		}
	}
	m.nameServers(ctx, s, out.Items)
	if more {
		out.NextCursor = m.sealCursor(raw, next)
	}
	if q.Get("histogram") == "1" && cur.Sources == nil {
		out.Histogram = m.histogram(ctx, s, sources, tq)
	}
	platform.JSON(w, 200, out)
}

func containsSource(list []*TextSource, s *TextSource) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Note is a source's explanation of what it could not search, shown with
// the results rather than failing the search.
type Note struct{ Text string }

func (n *Note) Error() string { return n.Text }

// textQuery splits a query into the parts text sources share.
func textQuery(n query.Node, now time.Time) (TextQuery, error) {
	tq := TextQuery{Node: query.Without(n, "in", "at")}
	var err error
	query.Walk(n, func(t *query.Term, neg bool) {
		if err != nil {
			return
		}
		switch {
		case t.Field == "at" && !neg:
			from, to, e := query.Bounds(t, now)
			if e != nil {
				err = e
				return
			}
			if !from.IsZero() && (tq.From.IsZero() || from.After(tq.From)) {
				tq.From = from
			}
			if !to.IsZero() && (tq.To.IsZero() || to.Before(tq.To)) {
				tq.To = to
			}
		case t.Field == "at":
			err = query.Errorf(t.At, "at: cannot be negated; give the range you want")
		case t.Field == "" && !neg && t.Op == query.Regex:
			re, e := regexp.Compile("(?i)" + t.Value)
			if e != nil {
				err = query.Errorf(t.At, "Invalid regular expression: %s", e.Error())
				return
			}
			tq.Regexes = append(tq.Regexes, re)
		case t.Field == "" && !neg:
			tq.Words = append(tq.Words, t.Value)
		}
	})
	return tq, err
}

// matchSpans finds words and regular expressions in a line, as UTF-16
// offsets.
func matchSpans(line string, words []string, res []*regexp.Regexp) [][2]int {
	spans := Highlight(line, words)
	for _, re := range res {
		for _, loc := range re.FindAllStringIndex(line, 20) {
			spans = append(spans, [2]int{utf16Len(line[:loc[0]]), utf16Len(line[:loc[1]])})
		}
	}
	return spans
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += len(utf16.Encode([]rune{r}))
	}
	return n
}

// nameServers fills the server of items whose server the caller can see,
// and removes it otherwise.
func (m *Module) nameServers(ctx context.Context, s *Scope, items []TextItem) {
	var ids []string
	for _, it := range items {
		if it.Server != nil {
			ids = append(ids, it.Server.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	names := map[string]string{}
	cond, args := s.predicate("d", 2)
	rows, err := m.read.Query(ctx, `SELECT d.id,d.name,d.acl_any,d.acl_all,d.min_role,d.grantable FROM search_docs d WHERE d.type='server' AND d.id=ANY($1) AND `+cond, append([]any{ids}, args...)...)
	if err == nil {
		for rows.Next() {
			var id, name, role string
			var any, all []string
			var grantable bool
			if rows.Scan(&id, &name, &any, &all, &role, &grantable) == nil && s.Sees(any, all, role, grantable) {
				names[id] = name
			}
		}
		rows.Close()
	}
	for i := range items {
		if items[i].Server == nil {
			continue
		}
		if name, ok := names[items[i].Server.ID]; ok {
			items[i].Server.Name = name
		} else {
			items[i].Server = nil
		}
	}
}

func (m *Module) histogram(ctx context.Context, s *Scope, sources []*TextSource, tq TextQuery) *Histogram {
	span := tq.To.Sub(tq.From)
	step := time.Minute
	for _, d := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 12 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour} {
		step = d
		if span/d <= 120 {
			break
		}
	}
	h := &Histogram{From: tq.From, Step: step.String(), Counts: make([]int, int(span/step)+1)}
	counted := false
	for _, src := range sources {
		if src.Count == nil {
			continue
		}
		counts, err := src.Count(ctx, s, tq, step)
		if err != nil {
			continue
		}
		counted = true
		for i, c := range counts {
			if i < len(h.Counts) {
				h.Counts[i] += c
			}
		}
	}
	if !counted {
		return nil
	}
	return h
}

// recordQuery compiles the parts of a text query a record table shares:
// words through a tsvector expression (indexed when the expression index
// exists), fields through columns.
type recordSpec struct {
	tsv string
	// columns maps a field to a SQL column; a field ending in * in the
	// query (action:stack.*) becomes a prefix match.
	columns map[string]string
	// lower lists columns compared case-insensitively.
	lower map[string]bool
}

func compileRecord(b *sqlBuilder, n query.Node, spec recordSpec) (string, error) {
	var walk func(query.Node) (string, error)
	walk = func(n query.Node) (string, error) {
		switch n := n.(type) {
		case nil:
			return "true", nil
		case *query.Not:
			inner, err := walk(n.Node)
			return "NOT (" + inner + ")", err
		case *query.And, *query.Or:
			var nodes []query.Node
			sep := " AND "
			if o, ok := n.(*query.Or); ok {
				nodes, sep = o.Nodes, " OR "
			} else {
				nodes = n.(*query.And).Nodes
			}
			parts := make([]string, len(nodes))
			for i, x := range nodes {
				p, err := walk(x)
				if err != nil {
					return "", err
				}
				parts[i] = p
			}
			return "(" + strings.Join(parts, sep) + ")", nil
		case *query.Term:
			if n.Field == "" {
				switch n.Op {
				case query.Phrase:
					return spec.tsv + " @@ phraseto_tsquery('simple'," + b.arg(n.Value) + ")", nil
				case query.Prefix:
					if !tsWord(n.Value) {
						return "", query.Errorf(n.At, "Prefixes work on plain words here")
					}
					return spec.tsv + " @@ to_tsquery('simple'," + b.arg(strings.ToLower(n.Value)+":*") + ")", nil
				case query.Regex:
					return "", query.Errorf(n.At, "Regular expressions work in logs; use words or a phrase here")
				}
				return spec.tsv + " @@ plainto_tsquery('simple'," + b.arg(n.Value) + ")", nil
			}
			col, ok := spec.columns[n.Field]
			if !ok {
				names := make([]string, 0, len(spec.columns))
				for k := range spec.columns {
					names = append(names, k)
				}
				sort.Strings(names)
				return "", query.Errorf(n.At, "Unknown field %s: here (fields: %s)%s", n.Field, strings.Join(names, ", "), suggest(n.Field, names))
			}
			v := n.Value
			if spec.lower[n.Field] {
				col, v = "lower("+col+")", strings.ToLower(v)
			}
			switch n.Op {
			case query.Prefix:
				return col + " LIKE " + b.arg(likeEscape(v)+"%"), nil
			case query.Match, query.Phrase:
				return col + "=" + b.arg(v), nil
			}
			return "", query.Errorf(n.At, "%s: takes a value or a prefix", n.Field)
		}
		return "true", nil
	}
	return walk(n)
}

// Keyed lists the IDs of a permission kind the scope allows (for a text
// source's SQL filter); nil means every resource of the kind (for
// administrators, and outside resource mode).
func (s *Scope) Keyed(kind string) []string {
	if s.All || contains(s.kinds, kind) {
		return nil
	}
	if ids := s.keyed(kind); ids != nil {
		return ids
	}
	return []string{}
}

// Request is the request the scope was built for, for sources whose own
// visibility check takes one (nil outside a request).
func (s *Scope) Request() *http.Request { return s.req }

// keyed lists the IDs of a permission kind the scope allows, from its keys.
func (s *Scope) keyed(kind string) []string {
	var out []string
	for _, k := range s.allowed {
		if id, ok := strings.CutPrefix(k, kind+"/"); ok {
			out = append(out, id)
		}
	}
	return out
}

// After-cursor condition on (at, id) columns, newest first.
func after(b *sqlBuilder, at, id string, c sourceCursor) string {
	if c.At.IsZero() {
		return "true"
	}
	return "(" + at + "," + id + ")<(" + b.arg(c.At) + "," + b.arg(c.ID) + ")"
}

func (m *Module) defaultSources() []*TextSource {
	return []*TextSource{m.auditSource(), m.alertSource(), m.incidentSource(), m.executionSource(), m.scriptSource(), m.logSource()}
}

const auditTSV = `to_tsvector('simple',actor||' '||action||' '||resource||' '||outcome||' '||address||' '||COALESCE(details::text,''))`

func (m *Module) auditSource() *TextSource {
	spec := recordSpec{tsv: auditTSV, columns: map[string]string{"actor": "actor", "action": "action", "resource": "resource", "outcome": "outcome", "address": "address", "category": "category"},
		lower: map[string]bool{"actor": true}}
	where := func(b *sqlBuilder, q TextQuery) (string, error) {
		cond, err := compileRecord(b, q.Node, spec)
		if err != nil {
			return "", err
		}
		return cond + " AND created_at>=" + b.arg(q.From) + " AND created_at<=" + b.arg(q.To), nil
	}
	return &TextSource{Name: "audit", Label: "Audit trail",
		Fields: []Field{{Name: "actor", Kind: "keyword"}, {Name: "action", Kind: "keyword"}, {Name: "resource", Kind: "keyword"}, {Name: "outcome", Kind: "keyword"}, {Name: "category", Kind: "enum"}},
		// As GET /api/audit: administrators.
		Allowed: func(r *http.Request, s *Scope) bool { return workspaces.Caller(r.Context()).Role == "admin" },
		Search: func(ctx context.Context, s *Scope, q TextQuery) ([]TextItem, error) {
			b := &sqlBuilder{}
			cond, err := where(b, q)
			if err != nil {
				return nil, err
			}
			rows, err := m.read.Query(ctx, `SELECT id::text,created_at,actor,action,resource,outcome,address FROM audit WHERE `+cond+` AND `+after(b, "created_at", "id::text", q.After)+
				` ORDER BY created_at DESC,id DESC LIMIT `+strconv.Itoa(q.Limit), b.args...)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []TextItem
			for rows.Next() {
				var it TextItem
				var actor, action, resource, outcome, address string
				if err := rows.Scan(&it.ID, &it.At, &actor, &action, &resource, &outcome, &address); err != nil {
					return nil, err
				}
				it.Source, it.Title = "audit", action
				it.Line = strings.TrimSpace(actor + " " + action + " " + resource + " → " + outcome)
				it.Fields = map[string]string{"actor": actor, "action": action, "resource": resource, "outcome": outcome, "address": address}
				if outcome != "success" && outcome != "accepted" && outcome != "started" {
					it.Level = "warn"
				}
				out = append(out, it)
			}
			return out, rows.Err()
		},
		Count: func(ctx context.Context, s *Scope, q TextQuery, step time.Duration) ([]int, error) {
			b := &sqlBuilder{}
			cond, err := where(b, q)
			if err != nil {
				return nil, err
			}
			return m.bucketCounts(ctx, "audit", "created_at", cond, b, q, step)
		},
	}
}

func (m *Module) bucketCounts(ctx context.Context, table, at, cond string, b *sqlBuilder, q TextQuery, step time.Duration) ([]int, error) {
	stepArg := b.arg(step.String())
	fromArg := b.arg(q.From)
	rows, err := m.read.Query(ctx, `SELECT floor(extract(epoch FROM `+at+`-`+fromArg+`::timestamptz)/extract(epoch FROM `+stepArg+`::interval))::int b,count(*) FROM `+table+` WHERE `+cond+` GROUP BY b ORDER BY b`, b.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make([]int, int(q.To.Sub(q.From)/step)+1)
	for rows.Next() {
		var i, n int
		if rows.Scan(&i, &n) == nil && i >= 0 && i < len(counts) {
			counts[i] = n
		}
	}
	return counts, rows.Err()
}

const alertTSV = `to_tsvector('simple',title||' '||message||' '||resource_name)`

// alertScope is the resource-mode filter of GET /api/alerts: an alert's
// server and its stack, swarm or monitor; alerts about Core itself stay.
func alertScope(b *sqlBuilder, s *Scope) string {
	if s.All {
		return "true"
	}
	return `(environment_id IS NULL OR ` + s.idIn(b, "server", "environment_id::text") + `) AND (COALESCE(resource_kind,'')='' OR resource_kind NOT IN ('stack','swarm','monitor','uptime-monitor')
 OR (resource_kind='stack' AND ` + s.idIn(b, "stack", "resource_id") + `) OR (resource_kind='swarm' AND ` + s.idIn(b, "swarm", "resource_id") + `)
 OR (resource_kind IN ('monitor','uptime-monitor') AND ` + s.idIn(b, "uptime-monitor", "resource_id") + `))`
}

// idIn is the SQL condition that the ID in col is of a resource of kind the
// caller reaches.
func (s *Scope) idIn(b *sqlBuilder, kind, col string) string {
	if s.All || contains(s.kinds, kind) {
		return "true"
	}
	return col + "=ANY(" + b.arg(s.keyed(kind)) + "::text[])"
}

// idsIn is the condition that every ID in the array col is reachable.
func (s *Scope) idsIn(b *sqlBuilder, kind, col string) string {
	if s.All || contains(s.kinds, kind) {
		return "true"
	}
	return col + " <@ " + b.arg(s.keyed(kind)) + "::text[]"
}

func (m *Module) alertSource() *TextSource {
	spec := recordSpec{tsv: alertTSV, columns: map[string]string{"level": "level", "severity": "level", "type": "type", "key": "key", "state": "CASE WHEN resolved_at IS NULL THEN 'open' ELSE 'resolved' END"}}
	where := func(b *sqlBuilder, s *Scope, q TextQuery) (string, error) {
		cond, err := compileRecord(b, q.Node, spec)
		if err != nil {
			return "", err
		}
		return cond + " AND " + alertScope(b, s) + " AND started_at>=" + b.arg(q.From) + " AND started_at<=" + b.arg(q.To), nil
	}
	return &TextSource{Name: "alerts", Label: "Alert history",
		Fields:  []Field{{Name: "level", Kind: "enum"}, {Name: "severity", Kind: "enum"}, {Name: "type", Kind: "keyword"}, {Name: "state", Kind: "enum"}},
		Allowed: func(r *http.Request, s *Scope) bool { return hasTable(r.Context(), m.DB, "alerts") },
		Search: func(ctx context.Context, s *Scope, q TextQuery) ([]TextItem, error) {
			b := &sqlBuilder{}
			cond, err := where(b, s, q)
			if err != nil {
				return nil, err
			}
			rows, err := m.read.Query(ctx, `SELECT id::text,started_at,level,title,message,COALESCE(environment_id::text,''),resolved_at FROM alerts WHERE `+cond+` AND `+after(b, "started_at", "id::text", q.After)+
				` ORDER BY started_at DESC,id DESC LIMIT `+strconv.Itoa(q.Limit), b.args...)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []TextItem
			for rows.Next() {
				var it TextItem
				var env string
				var resolved *time.Time
				if err := rows.Scan(&it.ID, &it.At, &it.Level, &it.Title, &it.Line, &env, &resolved); err != nil {
					return nil, err
				}
				it.Source = "alerts"
				if it.Line == "" {
					it.Line = it.Title
				}
				it.Fields = map[string]string{"state": "open"}
				if resolved != nil {
					it.Fields["state"] = "resolved"
				}
				if env != "" {
					it.Server = &Ref{Type: "server", ID: env}
				}
				out = append(out, it)
			}
			return out, rows.Err()
		},
		Count: func(ctx context.Context, s *Scope, q TextQuery, step time.Duration) ([]int, error) {
			b := &sqlBuilder{}
			cond, err := where(b, s, q)
			if err != nil {
				return nil, err
			}
			return m.bucketCounts(ctx, "alerts", "started_at", cond, b, q, step)
		},
	}
}

// incidentSource covers status-page incidents and their updates. An
// incident is visible when the caller reads every page and monitor it
// names. The Incidents module registers its own incidents as another
// source.
func (m *Module) incidentSource() *TextSource {
	tsv := `to_tsvector('simple',i.title||' '||COALESCE((SELECT string_agg(u.body,' ') FROM uptime_incident_updates u WHERE u.incident_id=i.id),''))`
	spec := recordSpec{tsv: tsv, columns: map[string]string{"state": "i.state", "style": "i.style"}}
	return &TextSource{Name: "incidents", Label: "Incidents",
		Fields:  []Field{{Name: "state", Kind: "enum"}, {Name: "style", Kind: "enum"}},
		Allowed: func(r *http.Request, s *Scope) bool { return hasTable(r.Context(), m.DB, "uptime_incidents") },
		Search: func(ctx context.Context, s *Scope, q TextQuery) ([]TextItem, error) {
			b := &sqlBuilder{}
			cond, err := compileRecord(b, q.Node, spec)
			if err != nil {
				return nil, err
			}
			scope := "true"
			if !s.All {
				scope = s.idsIn(b, "status-page", "i.page_ids::text[]") + ` AND ` + s.idsIn(b, "uptime-monitor", "i.monitor_ids::text[]")
			}
			rows, err := m.read.Query(ctx, `SELECT i.id::text,i.started_at,i.state,i.title FROM uptime_incidents i WHERE i.tenant_id=1 AND `+cond+` AND `+scope+
				` AND i.started_at>=`+b.arg(q.From)+` AND i.started_at<=`+b.arg(q.To)+` AND `+after(b, "i.started_at", "i.id::text", q.After)+` ORDER BY i.started_at DESC,i.id DESC LIMIT `+strconv.Itoa(q.Limit), b.args...)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []TextItem
			for rows.Next() {
				var it TextItem
				var state string
				if err := rows.Scan(&it.ID, &it.At, &state, &it.Title); err != nil {
					return nil, err
				}
				it.Source, it.Line, it.Fields = "incidents", it.Title, map[string]string{"state": state}
				out = append(out, it)
			}
			return out, rows.Err()
		},
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
