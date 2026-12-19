package search

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform/shared"
	"wemanageit/internal/search/query"
)

// The log query layer belongs to the Observability workspace
// (internal/telemetry/query, docs/design/observability-workspace.md §6.3).
// Search calls it through LogSource and keeps no copy of log lines. Until
// that store exists, Core's own service logs are the stored logs, and a
// container's lines can be read live from its server.

// LogQuery asks the log layer for lines: free text becomes line filters,
// labels a selector. The scope goes with it and is applied inside the
// store's query, before the limit and the stats.
type LogQuery struct {
	Text     []string
	Exclude  []string
	Regexes  []*regexp.Regexp
	Labels   map[string]string
	From, To time.Time
	Limit    int
	Cursor   string
}

// LogLine is one log line. Matches are UTF-16 offsets for the web app.
type LogLine struct {
	ID      string            `json:"id"`
	At      time.Time         `json:"at"`
	Line    string            `json:"line"`
	Level   string            `json:"level"`
	Labels  map[string]string `json:"labels"`
	Matches [][2]int          `json:"matches,omitempty"`
}

// LogPage is a page of lines, newest first.
type LogPage struct {
	Lines   []LogLine
	Partial bool
	Cursor  string
}

// LogSource is the log layer as Search uses it.
type LogSource interface {
	Logs(ctx context.Context, s *Scope, q LogQuery) (LogPage, error)
	Tail(ctx context.Context, s *Scope, q LogQuery) (<-chan LogLine, error)
	Count(ctx context.Context, s *Scope, q LogQuery, step time.Duration) ([]int, error)
	// Labels are the labels the source accepts as fields.
	LabelNames() []string
}

// logQuery turns a text query into a LogQuery: words are line filters
// (|= "word"), NOT words exclusions (!=), regular expressions |~, and
// fields labels.
func logQuery(q TextQuery, labels []string) (LogQuery, error) {
	lq := LogQuery{Labels: map[string]string{}, From: q.From, To: q.To, Limit: q.Limit, Regexes: q.Regexes}
	var err error
	var walk func(n query.Node, neg bool)
	walk = func(n query.Node, neg bool) {
		if err != nil {
			return
		}
		switch n := n.(type) {
		case *query.Or:
			err = query.Errorf(0, "OR is not supported in log searches yet; run one search per alternative or use a regular expression (/a|b/)")
		case *query.And:
			for _, x := range n.Nodes {
				walk(x, neg)
			}
		case *query.Not:
			walk(n.Node, !neg)
		case *query.Term:
			switch {
			case n.Field == "" && n.Op == query.Regex:
				if neg {
					err = query.Errorf(n.At, "Excluding a regular expression is not supported yet")
				}
			case n.Field == "":
				if neg {
					lq.Exclude = append(lq.Exclude, n.Value)
				} else {
					lq.Text = append(lq.Text, n.Value)
				}
			case contains(labels, aliasLabel(n.Field)):
				if neg || (n.Op != query.Match && n.Op != query.Phrase) {
					err = query.Errorf(n.At, "%s: takes one value here", n.Field)
					return
				}
				lq.Labels[aliasLabel(n.Field)] = n.Value
			default:
				err = query.Errorf(n.At, "Unknown field %s: for logs (fields: %s)%s", n.Field, strings.Join(labels, ", "), suggest(n.Field, labels))
			}
		}
	}
	if q.Node != nil {
		walk(q.Node, false)
	}
	return lq, err
}

// aliasLabel maps Search's field names to log labels.
func aliasLabel(f string) string {
	switch f {
	case "severity":
		return "level"
	}
	return f
}

func (m *Module) logSource() *TextSource {
	src := &TextSource{Name: "logs", Label: "Logs",
		Fields: []Field{{Name: "source", Kind: "keyword"}, {Name: "level", Kind: "enum"}, {Name: "server", Kind: "ref", Ref: "server"}, {Name: "container", Kind: "keyword"}},
		Allowed: func(r *http.Request, s *Scope) bool {
			// Without Observability's store, the stored logs are Core's own
			// (administrators); live container logs need the server.
			return m.Logs != nil || workspaces.Caller(r.Context()).Role == "admin" || m.ContainerLogs != nil
		},
	}
	src.Search = func(ctx context.Context, s *Scope, q TextQuery) ([]TextItem, error) {
		ls := m.logs()
		lq, err := logQuery(q, ls.LabelNames())
		if err != nil {
			return nil, err
		}
		if !q.After.At.IsZero() {
			lq.Cursor = q.After.At.Format(time.RFC3339Nano) + "|" + q.After.ID
		}
		// A server and a container name a live read when no store holds
		// container logs.
		if lq.Labels["container"] != "" && m.Logs == nil {
			return m.liveContainer(ctx, s, lq)
		}
		page, err := ls.Logs(ctx, s, lq)
		if err != nil {
			return nil, err
		}
		out := make([]TextItem, 0, len(page.Lines))
		for _, l := range page.Lines {
			it := TextItem{Source: "logs", ID: l.ID, At: l.At, Line: l.Line, Level: l.Level, Fields: l.Labels, Matches: l.Matches}
			if srv := l.Labels["server"]; srv != "" {
				it.Server = &Ref{Type: "server", ID: srv}
			}
			out = append(out, it)
		}
		if page.Partial && len(out) == 0 {
			return nil, context.DeadlineExceeded
		}
		return out, nil
	}
	src.Count = func(ctx context.Context, s *Scope, q TextQuery, step time.Duration) ([]int, error) {
		ls := m.logs()
		lq, err := logQuery(q, ls.LabelNames())
		if err != nil || lq.Labels["container"] != "" && m.Logs == nil {
			return nil, err
		}
		return ls.Count(ctx, s, lq, step)
	}
	return src
}

func (m *Module) logs() LogSource {
	if m.Logs != nil {
		return m.Logs
	}
	return &serviceLogs{m: m}
}

// liveContainer reads a container's latest lines from its server and
// filters them; nothing is stored.
func (m *Module) liveContainer(ctx context.Context, s *Scope, lq LogQuery) ([]TextItem, error) {
	server := lq.Labels["server"]
	if server == "" || m.ContainerLogs == nil {
		return nil, &Note{Text: "Container logs are read live from one server: add server: and container:."}
	}
	// The server is named as the caller can see it, or not at all.
	var id string
	cond, args := s.predicate("d", 3)
	_ = m.read.QueryRow(ctx, `SELECT d.id FROM search_docs d WHERE d.type='server' AND (lower(d.name)=lower($1) OR d.id=$2) AND `+cond, append([]any{server, server}, args...)...).Scan(&id)
	if id == "" || !s.Allows("server/"+id) {
		return nil, &Note{Text: "No server matches " + server + "."}
	}
	// Reading logs has its own role (Settings → logs role), as on the
	// container's page.
	if s.req != nil && m.CanRun != nil && !m.CanRun(s.req, "GET", "/api/environments/"+id+"/containers/"+url.PathEscape(lq.Labels["container"])+"/logs") {
		return nil, &Note{Text: "You cannot read that container's logs."}
	}
	lines, err := m.ContainerLogs(ctx, id, lq.Labels["container"], 2000)
	if err != nil {
		return nil, &Note{Text: "The container's logs could not be read: " + err.Error()}
	}
	var out []TextItem
	now := time.Now()
	for i := len(lines) - 1; i >= 0 && len(out) < lq.Limit; i-- {
		line := lines[i]
		if !lineMatches(line, lq) {
			continue
		}
		at := now
		// Docker timestamps lead the line when requested.
		if ts, rest, ok := strings.Cut(line, " "); ok {
			if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
				at, line = t, rest
			}
		}
		if at.Before(lq.From) || at.After(lq.To) {
			continue
		}
		out = append(out, TextItem{Source: "logs", ID: strconv.Itoa(i), At: at, Line: line, Level: levelOf(line), Live: true,
			Server: &Ref{Type: "server", ID: id}, Fields: map[string]string{"container": lq.Labels["container"]}})
	}
	return out, nil
}

func lineMatches(line string, lq LogQuery) bool {
	lower := strings.ToLower(line)
	for _, t := range lq.Text {
		if !strings.Contains(lower, strings.ToLower(t)) {
			return false
		}
	}
	for _, t := range lq.Exclude {
		if strings.Contains(lower, strings.ToLower(t)) {
			return false
		}
	}
	for _, re := range lq.Regexes {
		if !re.MatchString(line) {
			return false
		}
	}
	if lv := lq.Labels["level"]; lv != "" && levelOf(line) != lv && !(lv == "warn" && levelOf(line) == "error") {
		return false
	}
	return true
}

func levelOf(line string) string {
	lower := strings.ToLower(line)
	switch {
	case strings.Contains(lower, "panic") || strings.Contains(lower, "fatal") || strings.Contains(lower, "error") || strings.Contains(lower, "failed"):
		return "error"
	case strings.Contains(lower, "warn"):
		return "warn"
	}
	return "info"
}

// serviceLogs is the stored log layer until Observability's: Core's and
// its workers' service logs, read by administrators.
type serviceLogs struct{ m *Module }

func (l *serviceLogs) LabelNames() []string {
	return []string{"source", "level", "server", "container"}
}

func (l *serviceLogs) where(b *sqlBuilder, s *Scope, q LogQuery) string {
	conds := []string{"at>=" + b.arg(q.From), "at<=" + b.arg(q.To)}
	if !s.All {
		// Core's own logs are for administrators.
		conds = append(conds, "false")
	}
	for _, t := range q.Text {
		conds = append(conds, "message ILIKE "+b.arg("%"+likeEscape(t)+"%"))
	}
	for _, t := range q.Exclude {
		conds = append(conds, "message NOT ILIKE "+b.arg("%"+likeEscape(t)+"%"))
	}
	for _, re := range q.Regexes {
		// Checked in Go as well; PostgreSQL's regular expressions agree
		// with RE2 on the common subset, and the Go check removes the rest.
		conds = append(conds, "message ~* "+b.arg(strings.TrimPrefix(re.String(), "(?i)")))
	}
	if v := q.Labels["source"]; v != "" {
		conds = append(conds, "source="+b.arg(v))
	}
	if v := q.Labels["level"]; v != "" {
		conds = append(conds, "(level="+b.arg(v)+" OR ("+b.arg(v)+"='warn' AND level='error'))")
	}
	if q.Labels["server"] != "" || q.Labels["container"] != "" {
		// Service logs are Core's; they belong to no server or container.
		conds = append(conds, "false")
	}
	return strings.Join(conds, " AND ")
}

func (l *serviceLogs) Logs(ctx context.Context, s *Scope, q LogQuery) (LogPage, error) {
	var page LogPage
	b := &sqlBuilder{}
	where := l.where(b, s, q)
	if q.Cursor != "" {
		if _, id, ok := strings.Cut(q.Cursor, "|"); ok {
			if n, err := strconv.ParseInt(id, 10, 64); err == nil {
				where += " AND id<" + b.arg(n)
			}
		}
	}
	// Newest first, in widening windows, so recent matches come back fast
	// and a long range stops at the time budget.
	to := q.To
	window := time.Hour
	for len(page.Lines) < q.Limit {
		from := to.Add(-window)
		if from.Before(q.From) {
			from = q.From
		}
		bb := &sqlBuilder{args: append([]any{}, b.args...)}
		rows, err := l.m.read.Query(ctx, `SELECT id,at,source,level,message FROM service_logs WHERE `+where+` AND at>=`+bb.arg(from)+` AND at<=`+bb.arg(to)+
			` ORDER BY id DESC LIMIT `+strconv.Itoa(q.Limit-len(page.Lines)), bb.args...)
		if err != nil {
			if ctx.Err() != nil {
				page.Partial = true
				return page, nil
			}
			return page, err
		}
		for rows.Next() {
			var id int64
			var line LogLine
			var source string
			if rows.Scan(&id, &line.At, &source, &line.Level, &line.Line) == nil && lineMatchesRegex(line.Line, q.Regexes) {
				line.ID = strconv.FormatInt(id, 10)
				line.Labels = map[string]string{"source": source}
				page.Lines = append(page.Lines, line)
			}
		}
		rows.Close()
		if !from.After(q.From) {
			break
		}
		to, window = from, window*4
	}
	return page, nil
}

func lineMatchesRegex(line string, res []*regexp.Regexp) bool {
	for _, re := range res {
		if !re.MatchString(line) {
			return false
		}
	}
	return true
}

func (l *serviceLogs) Count(ctx context.Context, s *Scope, q LogQuery, step time.Duration) ([]int, error) {
	b := &sqlBuilder{}
	where := l.where(b, s, q)
	return l.m.bucketCounts(ctx, "service_logs", "at", where, b, TextQuery{From: q.From, To: q.To}, step)
}

// Tail follows new service log lines in the shared table, which every
// replica writes. Each replica wakes the tails on every Core when it wrote
// lines (shared.Wake, through Valkey when it is in use), so a tail reads
// once per batch written instead of once a second; it still reads every
// tailPoll (every second without a shared store, which only wakes tails on
// this Core) in case a wake was lost. Whether a shared store is in use is
// checked again before each wait, and a tail reads at most once a second
// however many wakes arrive (tailGap).
func (l *serviceLogs) Tail(ctx context.Context, s *Scope, q LogQuery) (<-chan LogLine, error) {
	out := make(chan LogLine, 256)
	var last int64
	_ = l.m.read.QueryRow(ctx, `SELECT COALESCE(max(id),0) FROM service_logs`).Scan(&last)
	wake, stop := shared.Waiter(ServiceLogsStream)
	go func() {
		defer close(out)
		defer stop()
		var lastRead time.Time
		for {
			if !tailWait(ctx, wake, &lastRead) {
				return
			}
			b := &sqlBuilder{}
			lq := q
			lq.From, lq.To = time.Unix(0, 0), time.Now().Add(time.Hour)
			where := l.where(b, s, lq)
			rows, err := l.m.read.Query(ctx, `SELECT id,at,source,level,message FROM service_logs WHERE `+where+` AND id>`+b.arg(last)+` ORDER BY id LIMIT 500`, b.args...)
			if err != nil {
				return
			}
			for rows.Next() {
				var id int64
				var line LogLine
				var source string
				if rows.Scan(&id, &line.At, &source, &line.Level, &line.Line) != nil {
					continue
				}
				last = max(last, id)
				if !lineMatchesRegex(line.Line, q.Regexes) {
					continue
				}
				line.ID, line.Labels = strconv.FormatInt(id, 10), map[string]string{"source": source}
				select {
				case out <- line:
				default:
				}
			}
			rows.Close()
		}
	}()
	return out, nil
}

// ServiceLogsStream is the name service log writers wake tails with.
const ServiceLogsStream = "service_logs"

// tailPoll is how often a tail reads without a wake when a shared store
// wakes it from every Core.
const tailPoll = 5 * time.Second

// tailGap is the least time between two reads of one tail.
const tailGap = time.Second

// tailWait waits for a wake or the poll interval, and then until tailGap
// has passed since the last read; it reports false when ctx ended.
func tailWait(ctx context.Context, wake <-chan struct{}, lastRead *time.Time) bool {
	every := time.Second
	if shared.Shared() {
		every = tailPoll
	}
	t := time.NewTimer(every)
	select {
	case <-ctx.Done():
		t.Stop()
		return false
	case <-t.C:
	case <-wake:
		t.Stop()
	}
	if wait := tailGap - time.Since(*lastRead); wait > 0 {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wait):
		}
	}
	*lastRead = time.Now()
	return true
}
