// Package loki is the Loki data source: LogQL passed through to Loki's HTTP
// API, with dashboard ad hoc filters added to every stream selector. Log
// results become logs frames and metric results time series frames.
package loki

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/prometheus"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "loki",
		Name:          "Loki",
		Description:   "Search and chart logs stored in Grafana Loki with LogQL. Log queries show lines; metric queries such as rate or count_over_time draw time series. Dashboard filters are added to every stream selector.",
		Caps:          sources.Capabilities{Logs: true, Metrics: true, Tables: true, Annotations: true, Alerting: true, AdHoc: true},
		QueryLanguage: "logql",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: append([]sources.SettingField{
			{Name: "orgID", Label: "Tenant (X-Scope-OrgID)", Type: "string", Help: "Sent as the X-Scope-OrgID header for multi-tenant Loki."},
			{Name: "maxLines", Label: "Maximum lines", Type: "number", Help: "Default line limit for log queries (1000; at most 5000)."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, sourceutil.AuthSettings()...),
		URLRequired: true,
		New:         New,
	})
}

// MaxLines is the most lines a log query returns.
const MaxLines = 5000

// Source is a Loki data source.
type Source struct {
	cfg sources.Config
	c   *sourceutil.Client
}

// New builds a Loki source.
func New(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
	c := sourceutil.NewClient(cfg, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	if org := strings.TrimSpace(cfg.Setting("orgID")); org != "" {
		if strings.ContainsAny(org, "\r\n") {
			return nil, errors.New("the tenant must be a single line")
		}
		c.Headers = map[string]string{"X-Scope-OrgID": org}
	}
	return &Source{cfg: cfg, c: c}, nil
}

// Target is a Loki panel target.
type Target struct {
	Expr         string `json:"expr"`
	LegendFormat string `json:"legendFormat"`
	QueryType    string `json:"queryType"`
	MaxLines     int    `json:"maxLines"`
	Direction    string `json:"direction"`
	Instant      bool   `json:"instant"`
}

type envelope struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
	Error  string          `json:"error"`
}

// Query runs every visible target.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		fs, err := s.query(ctx, req, q)
		if err != nil {
			return nil, s.c.Scrub(err)
		}
		frames = append(frames, fs...)
	}
	return frames, nil
}

func (s *Source) query(ctx context.Context, req sources.Request, q sources.Query) ([]model.Frame, error) {
	var t Target
	if err := sourceutil.Decode(q, &t); err != nil {
		return nil, err
	}
	refID := sourceutil.RefID(q)
	if strings.TrimSpace(t.Expr) == "" {
		return nil, nil
	}
	step := req.Step(q)
	expr := prometheus.Macros(strings.ReplaceAll(t.Expr, "$__auto", "$__interval"), step, 0, req.From, req.To)
	sent, skipped := Inject(expr, req.AdHoc)
	limit := t.MaxLines
	if limit <= 0 {
		limit = int(s.cfg.Number("maxLines", 1000))
	}
	if limit <= 0 || limit > MaxLines {
		limit = MaxLines
	}
	dir := t.Direction
	if dir != "forward" {
		dir = "backward"
	}
	p := url.Values{"query": {sent}, "limit": {strconv.Itoa(limit)}, "direction": {dir}}
	path := "loki/api/v1/query_range"
	if t.QueryType == "instant" || t.Instant {
		path = "loki/api/v1/query"
		p.Set("time", strconv.FormatInt(req.To.UnixNano(), 10))
	} else {
		p.Set("start", strconv.FormatInt(req.From.UnixNano(), 10))
		p.Set("end", strconv.FormatInt(req.To.UnixNano(), 10))
		p.Set("step", strconv.FormatFloat(step.Seconds(), 'f', -1, 64))
	}
	data, err := s.get(ctx, path, p)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", refID, err)
	}
	frames, err := Frames(refID, data, t.LegendFormat, limit)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", refID, err)
	}
	for i := range frames {
		frames[i].Meta.ExecutedQuery = sent
	}
	if len(skipped) > 0 {
		frames[0].Meta.Notices = append(frames[0].Meta.Notices, model.Notice{Severity: "warning", Text: "Dashboard filters with < or > were not applied: LogQL stream selectors cannot compare numbers."})
	}
	return frames, nil
}

// Frames converts a query result: streams to one logs frame, matrices and
// vectors to time series frames.
func Frames(refID string, data json.RawMessage, legend string, limit int) ([]model.Frame, error) {
	var d struct {
		ResultType string          `json:"resultType"`
		Result     json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, errors.New("Loki's result could not be read")
	}
	if d.ResultType != "streams" {
		series, _, err := prometheus.Series(data)
		if err != nil {
			return nil, err
		}
		model.SortSeries(series)
		frames := prometheus.SeriesFrames(refID, series, legend)
		if len(frames) == 0 {
			frames = []model.Frame{{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi"}}}
		}
		return frames, nil
	}
	var streams []struct {
		Stream map[string]string   `json:"stream"`
		Values [][]json.RawMessage `json:"values"`
	}
	if err := json.Unmarshal(d.Result, &streams); err != nil {
		return nil, errors.New("Loki's log result could not be read")
	}
	var lines []model.LogLine
	for _, st := range streams {
		ls := model.FromMap(st.Stream)
		sev := level(st.Stream)
		for _, v := range st.Values {
			if len(v) < 2 {
				continue
			}
			var tsText, body string
			if json.Unmarshal(v[0], &tsText) != nil || json.Unmarshal(v[1], &body) != nil {
				continue
			}
			ts, err := strconv.ParseInt(tsText, 10, 64)
			if err != nil {
				continue
			}
			l := model.LogLine{T: ts, Labels: ls, Severity: sev, Body: body}
			if len(v) > 2 {
				var meta map[string]any
				if json.Unmarshal(v[2], &meta) == nil {
					l.Attrs = flatMeta(meta)
					if l.Severity == "" {
						l.Severity = level(l.Attrs)
					}
					l.TraceID = l.Attrs["trace_id"]
				}
			}
			lines = append(lines, l)
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].T > lines[j].T })
	f := model.LogsFrame(refID, lines)
	if limit > 0 && len(lines) >= limit {
		f.Meta.Notices = append(f.Meta.Notices, model.Notice{Severity: "info", Text: fmt.Sprintf("The line limit of %d was reached; narrow the query or the time range to see older lines.", limit)})
	}
	return []model.Frame{f}, nil
}

// flatMeta flattens structured metadata, which Loki returns either as a
// flat map or, with categorized labels, as {structuredMetadata, parsed}.
func flatMeta(m map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		switch x := v.(type) {
		case string:
			out[k] = x
		case map[string]any:
			for kk, vv := range x {
				out[kk] = sourceutil.Text(vv)
			}
		default:
			out[k] = sourceutil.Text(v)
		}
	}
	return out
}

func level(m map[string]string) string {
	for _, k := range []string{"level", "detected_level", "severity", "lvl", "loglevel"} {
		if v := m[k]; v != "" {
			return strings.ToLower(v)
		}
	}
	return ""
}

// Inject adds ad hoc filters (=, !=, =~, !~) to every stream selector of a
// LogQL query, leaving the rest of the text as written. Filters with other
// operators are returned as skipped.
func Inject(expr string, adhoc []sources.AdHocFilter) (string, []sources.AdHocFilter) {
	var add []string
	var skipped []sources.AdHocFilter
	for _, f := range adhoc {
		switch f.Operator {
		case "=", "!=", "=~", "!~":
			if f.Key != "" {
				add = append(add, f.Key+f.Operator+strconv.Quote(f.Value))
			}
		default:
			skipped = append(skipped, f)
		}
	}
	if len(add) == 0 {
		return expr, skipped
	}
	extra := strings.Join(add, ", ")
	var b strings.Builder
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch c {
		case '"', '`':
			j := skipString(expr, i)
			b.WriteString(expr[i:j])
			i = j - 1
		case '{':
			end := closing(expr, i)
			if end < 0 {
				b.WriteString(expr[i:])
				return b.String(), skipped
			}
			inner := expr[i+1 : end]
			if strings.TrimSpace(inner) == "" {
				b.WriteString("{" + extra + "}")
			} else {
				b.WriteString("{" + inner + ", " + extra + "}")
			}
			i = end
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), skipped
}

// skipString returns the index after the string literal starting at i.
func skipString(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		if q == '"' && s[j] == '\\' {
			j++
			continue
		}
		if s[j] == q {
			return j + 1
		}
	}
	return len(s)
}

// closing returns the index of the } that closes the { at i.
func closing(s string, i int) int {
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '"', '`':
			j = skipString(s, j) - 1
		case '}':
			return j
		}
	}
	return -1
}

func (s *Source) get(ctx context.Context, path string, p url.Values) (json.RawMessage, error) {
	req, err := s.c.NewRequest(ctx, http.MethodGet, path, p, nil)
	if err != nil {
		return nil, err
	}
	b, err := s.c.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	var env envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, errors.New("the server did not answer like Loki")
	}
	if env.Status != "success" {
		if env.Error != "" {
			return nil, errors.New(s.c.Redact(env.Error))
		}
		return nil, errors.New("the server did not answer like Loki")
	}
	return env.Data, nil
}

// Metadata answers labels, values (of Label) and series (for Match).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	out, err := s.metadata(ctx, req)
	return out, s.c.Scrub(err)
}

func (s *Source) metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	p := url.Values{}
	if !req.From.IsZero() {
		p.Set("start", strconv.FormatInt(req.From.UnixNano(), 10))
	}
	if !req.To.IsZero() {
		p.Set("end", strconv.FormatInt(req.To.UnixNano(), 10))
	}
	if req.Match != "" {
		p.Set("query", req.Match)
	}
	var out []string
	switch req.What {
	case "labels":
		data, err := s.get(ctx, "loki/api/v1/labels", p)
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal(data, &out)
	case "values":
		if req.Label == "" {
			return nil, errors.New("choose a label")
		}
		data, err := s.get(ctx, "loki/api/v1/label/"+url.PathEscape(req.Label)+"/values", p)
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal(data, &out)
	case "series":
		if req.Match == "" {
			return nil, errors.New("a stream selector is required")
		}
		p.Del("query")
		p.Set("match[]", req.Match)
		data, err := s.get(ctx, "loki/api/v1/series", p)
		if err != nil {
			return nil, err
		}
		var sets []map[string]string
		_ = json.Unmarshal(data, &sets)
		for _, m := range sets {
			out = append(out, model.FromMap(m).String())
		}
	default:
		return nil, fmt.Errorf("unknown metadata %q", req.What)
	}
	if req.Search != "" {
		needle := strings.ToLower(req.Search)
		kept := out[:0]
		for _, v := range out {
			if strings.Contains(strings.ToLower(v), needle) {
				kept = append(kept, v)
			}
		}
		out = kept
	}
	sort.Strings(out)
	return out, nil
}

// Health checks /ready, then the labels API (which also checks auth).
func (s *Source) Health(ctx context.Context) error {
	p := url.Values{"start": {strconv.FormatInt(time.Now().Add(-time.Hour).UnixNano(), 10)}}
	_, err := s.get(ctx, "loki/api/v1/labels", p)
	if err == nil {
		return nil
	}
	var he *sourceutil.HTTPError
	if errors.As(err, &he) && (he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden) {
		return s.c.Scrub(err)
	}
	req, rerr := s.c.NewRequest(ctx, http.MethodGet, "ready", nil, nil)
	if rerr != nil {
		return s.c.Scrub(rerr)
	}
	req.Header.Set("Accept", "text/plain")
	if _, rerr := s.c.Do(ctx, req); rerr == nil {
		return nil
	}
	return s.c.Scrub(err)
}
