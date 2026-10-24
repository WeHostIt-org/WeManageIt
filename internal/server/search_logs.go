package server

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

// observeLogs is Search's log layer over the Observe workspace's log store
// (Observability decision Q13: Observability owns the store and the LogQL
// engine; Search calls query.Logs). The scope is the caller's, with the
// logs permission on each server, applied inside the store's query.
type observeLogs struct {
	engine *query.Engine
	db     *pgxpool.Pool
}

// Search's log fields, as stream labels. server is the reserved
// environment label; level is the line's severity.
var observeLabels = map[string]string{"source": "source", "container": "container", "image": "image", "unit": "unit", "job": "job", "service": "service_name", "plugin": "plugin"}

func (o observeLogs) LabelNames() []string {
	return []string{"source", "level", "server", "container", "image", "unit", "job", "service", "plugin"}
}

// scope is the caller's log scope. Without a request (an in-process
// caller) only administrators read logs: Search fails closed.
func (o observeLogs) scope(s *search.Scope) (promql.Scope, error) {
	if r := s.Request(); r != nil {
		return query.ScopeFor(r, o.db, true)
	}
	if s.All {
		return promql.Scope{All: true, Instance: true}, nil
	}
	return promql.Scope{}, errors.New("Logs are searched as a person")
}

// expr builds the LogQL expression for a Search log query: labels as the
// selector, words and exclusions as case-insensitive line filters.
func (o observeLogs) expr(ctx context.Context, q search.LogQuery) (*logql.LogExpr, error) {
	var b strings.Builder
	b.WriteString("{")
	first := true
	add := func(name, value string) {
		if !first {
			b.WriteString(",")
		}
		first = false
		b.WriteString(name + "=" + strconv.Quote(value))
	}
	for k, v := range q.Labels {
		switch k {
		case "level", "":
		case "server":
			id, err := o.serverID(ctx, v)
			if err != nil {
				return nil, err
			}
			add(model.Environment, id)
		default:
			if l, ok := observeLabels[k]; ok {
				add(l, v)
			}
		}
	}
	b.WriteString("}")
	for _, t := range q.Text {
		b.WriteString(" |~ " + strconv.Quote("(?i)"+regexp.QuoteMeta(t)))
	}
	for _, t := range q.Exclude {
		b.WriteString(" !~ " + strconv.Quote("(?i)"+regexp.QuoteMeta(t)))
	}
	for _, re := range q.Regexes {
		b.WriteString(" |~ " + strconv.Quote(re.String()))
	}
	parsed, err := logql.Parse(b.String())
	if err != nil {
		return nil, err
	}
	if parsed.Log == nil {
		return nil, errors.New("not a log query")
	}
	return parsed.Log, nil
}

// serverID is a server named by ID or name; unknown names match nothing.
func (o observeLogs) serverID(ctx context.Context, v string) (string, error) {
	var id string
	err := o.db.QueryRow(ctx, `SELECT id::text FROM environments WHERE id::text=$1 OR lower(name)=lower($1) ORDER BY (id::text=$1) DESC LIMIT 1`, v).Scan(&id)
	if err != nil {
		return "-", nil
	}
	return id, nil
}

// window applies Search's cursor ("<time>|<id>", newest first): lines
// strictly older than the last one shown.
func window(q search.LogQuery) (from, to time.Time) {
	from, to = q.From, q.To
	if at, _, ok := strings.Cut(q.Cursor, "|"); ok {
		if t, err := time.Parse(time.RFC3339Nano, at); err == nil && t.Before(to) {
			to = t.Add(-time.Nanosecond)
		}
	}
	return from, to
}

func (o observeLogs) Logs(ctx context.Context, s *search.Scope, q search.LogQuery) (search.LogPage, error) {
	sc, err := o.scope(s)
	if err != nil {
		return search.LogPage{}, err
	}
	le, err := o.expr(ctx, q)
	if err != nil {
		return search.LogPage{}, err
	}
	from, to := window(q)
	limit := q.Limit
	level := q.Labels["level"]
	if level != "" {
		// Severity is not a stream label: read more and keep the level.
		limit *= 4
	}
	page, err := o.engine.SelectLogs(ctx, sc, le, query.LogQuery{From: from, To: to, Limit: limit, Budget: 2 * time.Second})
	if err != nil {
		return search.LogPage{}, err
	}
	out := search.LogPage{Partial: page.Partial}
	for _, l := range page.Lines {
		if level != "" && !levelMatches(l.Severity, level) {
			continue
		}
		if len(out.Lines) == q.Limit && q.Limit > 0 {
			break
		}
		out.Lines = append(out.Lines, searchLine(l))
	}
	return out, nil
}

func (o observeLogs) Tail(ctx context.Context, s *search.Scope, q search.LogQuery) (<-chan search.LogLine, error) {
	sc, err := o.scope(s)
	if err != nil {
		return nil, err
	}
	le, err := o.expr(ctx, q)
	if err != nil {
		return nil, err
	}
	in, err := o.engine.TailExpr(ctx, sc, le)
	if err != nil {
		return nil, err
	}
	out := make(chan search.LogLine, 64)
	level := q.Labels["level"]
	go func() {
		defer close(out)
		for l := range in {
			if level != "" && !levelMatches(l.Severity, level) {
				continue
			}
			select {
			case out <- searchLine(l):
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// Count buckets matching lines by step for the histogram, over at most
// 5,000 lines (the store's page limit).
func (o observeLogs) Count(ctx context.Context, s *search.Scope, q search.LogQuery, step time.Duration) ([]int, error) {
	if step <= 0 || !q.To.After(q.From) {
		return nil, nil
	}
	q.Limit, q.Cursor = 5000, ""
	page, err := o.Logs(ctx, s, q)
	if err != nil {
		return nil, err
	}
	n := int(q.To.Sub(q.From)/step) + 1
	counts := make([]int, n)
	for _, l := range page.Lines {
		if i := int(l.At.Sub(q.From) / step); i >= 0 && i < n {
			counts[i]++
		}
	}
	return counts, nil
}

// levelMatches keeps a line at a level; warn also keeps errors, as
// Search's own log layer does.
func levelMatches(severity, level string) bool {
	sev := strings.ToLower(severity)
	if strings.HasPrefix(sev, "warn") {
		sev = "warn"
	}
	return sev == level || (level == "warn" && (sev == "error" || sev == "fatal"))
}

// searchLine is a stored line as Search shows it: the server label is
// the environment, and matches are UTF-16 offsets for the web app.
func searchLine(l model.LogLine) search.LogLine {
	labels := map[string]string{}
	for _, lb := range l.Labels {
		switch lb.Name {
		case model.Environment:
			labels["server"] = lb.Value
		case model.Tenant, model.Source, model.Agent:
		default:
			labels[lb.Name] = lb.Value
		}
	}
	out := search.LogLine{ID: strconv.FormatInt(l.T, 10), At: time.Unix(0, l.T), Line: l.Body, Level: strings.ToLower(l.Severity), Labels: labels}
	for _, m := range l.Matches {
		out.Matches = append(out.Matches, [2]int{utf16Offset(l.Body, m.Start), utf16Offset(l.Body, m.End)})
	}
	return out
}

// utf16Offset converts a byte offset in s to UTF-16 code units.
func utf16Offset(s string, byteOffset int) int {
	if byteOffset > len(s) {
		byteOffset = len(s)
	}
	n := 0
	for i := 0; i < byteOffset; {
		r, size := utf8.DecodeRuneInString(s[i:])
		n += len(utf16.Encode([]rune{r}))
		i += size
	}
	return n
}
