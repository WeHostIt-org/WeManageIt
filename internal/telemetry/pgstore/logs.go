package pgstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// Write stores a batch (ingest.Writer). Labels must already be stamped.
func (s *Store) Write(ctx context.Context, from ingest.Sender, b ingest.Batch) error {
	if len(b.Series) > 0 {
		if err := s.AppendSeries(ctx, from.Source, b.Series, b.Exemplars); err != nil {
			return err
		}
	}
	for _, m := range b.Metadata {
		if err := s.SaveMetadata(ctx, m.Metric, m.Type, m.Unit, m.Help); err != nil {
			return err
		}
	}
	if len(b.Logs) > 0 {
		if err := s.WriteLogs(ctx, b.Logs); err != nil {
			return err
		}
	}
	if len(b.Spans) > 0 {
		if err := s.WriteSpans(ctx, b.Spans); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) streamID(ctx context.Context, ls model.Labels) (int64, error) {
	k := "log:" + seriesKey(ls)
	s.mu.Lock()
	id, ok := s.series[k]
	s.mu.Unlock()
	if ok {
		return id, nil
	}
	labels, _ := json.Marshal(ls.Map())
	err := s.DB.QueryRow(ctx, `INSERT INTO obs_log_streams(labels, labels_hash, environment_id, tenant) VALUES($1,$2,$3,$4)
		ON CONFLICT (labels_hash) DO UPDATE SET last_seen=now() RETURNING id`,
		labels, ls.Hash(), ls.Get(model.Environment), ls.Get(model.Tenant)).Scan(&id)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	s.series[k] = id
	s.mu.Unlock()
	return id, nil
}

// WriteLogs stores log lines.
func (s *Store) WriteLogs(ctx context.Context, lines []model.LogLine) error {
	days := map[int64]bool{}
	rows := make([][]any, 0, len(lines))
	for _, l := range lines {
		id, err := s.streamID(ctx, l.Labels)
		if err != nil {
			return err
		}
		days[l.T/int64(24*time.Hour)] = true
		var attrs any
		if len(l.Attrs) > 0 {
			attrs, _ = json.Marshal(l.Attrs)
		}
		body := l.Body
		if len(body) > 64<<10 {
			body = body[:64<<10]
		}
		rows = append(rows, []any{l.T, id, int16(model.SeverityNumber(l.Severity)), strings.ToValidUTF8(strings.ReplaceAll(body, "\x00", ""), "�"), attrs, l.TraceID, l.SpanID})
	}
	for d := range days {
		t := time.Unix(0, d*int64(24*time.Hour))
		if err := ensure(ctx, s.DB, logParts, t, t); err != nil {
			return err
		}
	}
	if _, err := s.DB.CopyFrom(ctx, pgx.Identifier{"obs_logs"}, []string{"ts_ns", "stream_id", "severity", "body", "attrs", "trace_id", "span_id"}, pgx.CopyFromRows(rows)); err != nil {
		return err
	}
	s.Stats.LinesWritten.Add(int64(len(rows)))
	if s.OnLogs != nil {
		s.OnLogs(lines)
	}
	return nil
}

// streams returns the streams matching ms.
func (s *Store) streams(ctx context.Context, ms []*promql.Matcher) (map[int64]model.Labels, error) {
	contains := map[string]string{}
	for _, m := range ms {
		if m.Type == promql.MatchEqual && m.Value != "" {
			contains[m.Name] = m.Value
		}
	}
	q := `SELECT id, labels FROM obs_log_streams`
	var args []any
	if len(contains) > 0 {
		b, _ := json.Marshal(contains)
		q += ` WHERE labels @> $1`
		args = append(args, b)
	}
	q += ` LIMIT 100001`
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]model.Labels{}
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var m map[string]string
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		ls := model.FromMap(m)
		if promql.MatchLabels(ms, ls) {
			out[id] = ls
		}
	}
	if len(out) > 100000 {
		return nil, fmt.Errorf("the selector matches more than 100 000 log streams; add label filters")
	}
	return out, rows.Err()
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Logs implements logql.Store. Scope matchers must already be part of
// req.Matchers, so the stream list (and every count) is the caller's own.
func (s *Store) Logs(ctx context.Context, req logql.Request) (logql.Page, error) {
	streams, err := s.streams(ctx, req.Matchers)
	if err != nil {
		return logql.Page{}, err
	}
	if len(streams) == 0 {
		return logql.Page{}, nil
	}
	ids := make([]int64, 0, len(streams))
	for id := range streams {
		ids = append(ids, id)
	}
	args := []any{ids, req.From, req.To}
	where := `stream_id = ANY($1) AND ts_ns BETWEEN $2 AND $3`
	// Push line filters down: substrings become LIKE, which the trigram
	// index serves. Regular expressions are applied in Go (Go and Postgres
	// regular expressions differ).
	for _, f := range req.Filters {
		if f.Op != "|=" && f.Op != "!=" {
			continue
		}
		var parts []string
		for _, v := range f.Values {
			args = append(args, "%"+likeEscape(v)+"%")
			parts = append(parts, fmt.Sprintf(`body LIKE $%d`, len(args)))
		}
		if len(parts) == 0 {
			continue
		}
		clause := "(" + strings.Join(parts, " OR ") + ")"
		if f.Op == "!=" {
			clause = "NOT " + clause
		}
		where += " AND " + clause
	}
	order := "DESC"
	cmp := "<"
	if req.Forward {
		order, cmp = "ASC", ">"
	}
	if req.Cursor != "" {
		ts, id, ok := parseCursor(req.Cursor)
		if !ok {
			return logql.Page{}, fmt.Errorf("invalid cursor")
		}
		args = append(args, ts, id)
		where += fmt.Sprintf(` AND (ts_ns, id) %s ($%d, $%d)`, cmp, len(args)-1, len(args))
	}
	limit := req.Limit
	if limit <= 0 || limit > 10000 {
		limit = 10000
	}
	args = append(args, limit+1)
	q := fmt.Sprintf(`SELECT id, ts_ns, stream_id, severity, body, attrs, trace_id, span_id FROM obs_logs WHERE %s ORDER BY ts_ns %s, id %s LIMIT $%d`,
		where, order, order, len(args))
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return logql.Page{}, err
	}
	defer rows.Close()
	var page logql.Page
	var lastTS, lastID int64
	for rows.Next() {
		var id, ts, sid int64
		var sev int16
		var body, tid, spid string
		var attrs []byte
		if err := rows.Scan(&id, &ts, &sid, &sev, &body, &attrs, &tid, &spid); err != nil {
			return logql.Page{}, err
		}
		page.Scanned++
		if len(page.Lines) == limit {
			page.Cursor = formatCursor(lastTS, lastID)
			break
		}
		l := model.LogLine{T: ts, Labels: streams[sid], Severity: model.SeverityText(int(sev)), Body: body, TraceID: tid, SpanID: spid}
		if len(attrs) > 0 {
			_ = json.Unmarshal(attrs, &l.Attrs)
		}
		page.Bytes += int64(len(body))
		page.Lines = append(page.Lines, l)
		lastTS, lastID = ts, id
		page.After = append(page.After, formatCursor(ts, id))
	}
	return page, rows.Err()
}

func formatCursor(ts, id int64) string {
	return strconv.FormatInt(ts, 36) + "." + strconv.FormatInt(id, 36)
}

func parseCursor(c string) (int64, int64, bool) {
	a, b, ok := strings.Cut(c, ".")
	if !ok {
		return 0, 0, false
	}
	ts, err1 := strconv.ParseInt(a, 36, 64)
	id, err2 := strconv.ParseInt(b, 36, 64)
	return ts, id, err1 == nil && err2 == nil
}

// LogVolume counts lines per level per bucket, for Explore's histogram.
func (s *Store) LogVolume(ctx context.Context, ms []*promql.Matcher, from, to int64, buckets int) ([]model.Series, error) {
	streams, err := s.streams(ctx, ms)
	if err != nil || len(streams) == 0 {
		return nil, err
	}
	ids := make([]int64, 0, len(streams))
	for id := range streams {
		ids = append(ids, id)
	}
	if buckets <= 0 {
		buckets = 100
	}
	width := (to - from) / int64(buckets)
	if width < int64(time.Second) {
		width = int64(time.Second)
	}
	rows, err := s.DB.Query(ctx, `SELECT (ts_ns - $2) / $4 AS b, severity, count(*) FROM obs_logs WHERE stream_id = ANY($1) AND ts_ns BETWEEN $2 AND $3 GROUP BY 1, 2 ORDER BY 1`,
		ids, from, to, width)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byLevel := map[string]*model.Series{}
	var order []string
	for rows.Next() {
		var b, n int64
		var sev int16
		if err := rows.Scan(&b, &sev, &n); err != nil {
			return nil, err
		}
		lvl := model.SeverityText(int(sev))
		if lvl == "" {
			lvl = "unknown"
		}
		sr := byLevel[lvl]
		if sr == nil {
			sr = &model.Series{Labels: model.Labels{{Name: "level", Value: lvl}}}
			byLevel[lvl] = sr
			order = append(order, lvl)
		}
		sr.Samples = append(sr.Samples, model.Sample{T: (from + b*width) / int64(time.Millisecond), V: float64(n)})
	}
	out := make([]model.Series, 0, len(order))
	for _, l := range order {
		out = append(out, *byLevel[l])
	}
	return out, rows.Err()
}

// LabelNames and LabelValues serve log label browsers.
func (s *Store) LogLabels(ctx context.Context, ms []*promql.Matcher, label string) ([]string, error) {
	streams, err := s.streams(ctx, ms)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, ls := range streams {
		for _, l := range ls {
			if label == "" {
				set[l.Name] = true
			} else if l.Name == label {
				set[l.Value] = true
			}
		}
	}
	return sortedKeys(set), nil
}
