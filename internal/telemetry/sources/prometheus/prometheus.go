// Package prometheus is the Prometheus data source: PromQL passed through
// to a server's HTTP API v1, parsed first so dashboard ad hoc filters are
// added to every selector as label matchers. VictoriaMetrics reuses it.
package prometheus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "prometheus",
		Name:          "Prometheus",
		Description:   "Query a Prometheus server (or a compatible one such as Thanos or Mimir) with PromQL. Dashboard filters are added to every series selector before the query is sent.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Annotations: true, Alerting: true, AdHoc: true},
		QueryLanguage: "promql",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: SettingFields(),
		URLRequired:   true,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			return New(cfg, deps, Options{}), nil
		},
	})
}

// SettingFields are the settings shared by Prometheus-compatible kinds.
func SettingFields() []sources.SettingField {
	return append([]sources.SettingField{
		{Name: "timeInterval", Label: "Scrape interval", Type: "string", Help: "The server's scrape interval, such as 15s. It is the smallest query step and the base of $__rate_interval."},
		{Name: "httpMethod", Label: "HTTP method", Type: "select", Options: []string{"POST", "GET"}, Help: "POST keeps long queries out of URLs. Use GET when a proxy refuses POST."},
		{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
	}, sourceutil.AuthSettings()...)
}

// Options adapt the source to Prometheus-compatible servers.
type Options struct {
	// ExtraLabel is sent as extra_label (VictoriaMetrics' tenant filter),
	// in the form name=value.
	ExtraLabel string
	// ExtraFilters lets ad hoc filters travel as extra_filters[] when a
	// query is not PromQL (VictoriaMetrics' MetricsQL).
	ExtraFilters bool
}

// Source is a Prometheus-compatible data source.
type Source struct {
	cfg  sources.Config
	c    *sourceutil.Client
	opts Options
}

// New builds a Prometheus-compatible source. VictoriaMetrics calls it with
// its options.
func New(cfg sources.Config, deps sources.Deps, opts Options) *Source {
	c := sourceutil.NewClient(cfg, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	return &Source{cfg: cfg, c: c, opts: opts}
}

// Target is a Prometheus panel target.
type Target struct {
	Expr         string `json:"expr"`
	LegendFormat string `json:"legendFormat"`
	Instant      bool   `json:"instant"`
	Range        *bool  `json:"range"`
	Interval     string `json:"interval"`
	Format       string `json:"format"`
	Exemplar     bool   `json:"exemplar"`
}

// Rewrite adds ad hoc filters to every selector of a PromQL expression.
// It returns the expression to send, whether it parsed as PromQL, and the
// filters it could not apply. An expression with no filters to add is
// returned unchanged, so the server sees exactly what the user wrote.
func Rewrite(expr string, adhoc []sources.AdHocFilter) (out string, parsed bool, skipped []sources.AdHocFilter, err error) {
	var ms []*promql.Matcher
	for _, f := range adhoc {
		t := promql.MatchType(f.Operator)
		switch t {
		case promql.MatchEqual, promql.MatchNotEqual, promql.MatchRegexp, promql.MatchNotRegexp:
		default:
			skipped = append(skipped, f)
			continue
		}
		if f.Key == "" {
			continue
		}
		m, err := promql.NewMatcher(t, f.Key, f.Value)
		if err != nil {
			return "", false, nil, err
		}
		ms = append(ms, m)
	}
	e, perr := promql.Parse(expr)
	if perr != nil {
		return expr, false, append(skipped, matchersToFilters(ms)...), nil
	}
	if len(ms) == 0 {
		return expr, true, skipped, nil
	}
	for _, s := range promql.Selectors(e) {
		s.Matchers = append(s.Matchers, ms...)
	}
	return e.String(), true, skipped, nil
}

func matchersToFilters(ms []*promql.Matcher) []sources.AdHocFilter {
	out := make([]sources.AdHocFilter, len(ms))
	for i, m := range ms {
		out[i] = sources.AdHocFilter{Key: m.Name, Operator: string(m.Type), Value: m.Value}
	}
	return out
}

// Selector renders filters as a series selector {a="b", c=~"d"}.
func Selector(fs []sources.AdHocFilter) string {
	parts := make([]string, 0, len(fs))
	for _, f := range fs {
		parts = append(parts, f.Key+f.Operator+strconv.Quote(f.Value))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// scrapeInterval is the configured scrape interval, 15 s by default.
func (s *Source) scrapeInterval() time.Duration {
	if d, err := promql.ParseDuration(strings.TrimSpace(s.cfg.Setting("timeInterval"))); err == nil && d > 0 {
		return d
	}
	return 15 * time.Second
}

// Step is the query step for a target.
func (s *Source) Step(req sources.Request, q sources.Query, t Target) time.Duration {
	step := req.Step(q)
	if d, err := promql.ParseDuration(strings.TrimSpace(t.Interval)); err == nil && d > step {
		step = d
	}
	if si := s.scrapeInterval(); s.cfg.Setting("timeInterval") != "" && si > step {
		step = si
	}
	return step
}

// Macros replaces Grafana's interval and range macros the caller left in.
func Macros(expr string, step, scrape time.Duration, from, to time.Time) string {
	if !strings.Contains(expr, "$__") {
		return expr
	}
	rate := step + scrape
	if m := 4 * scrape; m > rate {
		rate = m
	}
	rng := to.Sub(from)
	r := strings.NewReplacer(
		"$__rate_interval_ms", strconv.FormatInt(rate.Milliseconds(), 10),
		"$__rate_interval", promql.FormatDuration(rate),
		"$__interval_ms", strconv.FormatInt(step.Milliseconds(), 10),
		"$__interval", promql.FormatDuration(step),
		"$__range_ms", strconv.FormatInt(rng.Milliseconds(), 10),
		"$__range_s", strconv.FormatInt(int64(rng.Seconds()), 10),
		"$__range", promql.FormatDuration(rng.Round(time.Second)),
	)
	return r.Replace(expr)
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
	step := s.Step(req, q, t)
	expr := Macros(t.Expr, step, s.scrapeInterval(), req.From, req.To)
	sent, parsed, skipped, err := Rewrite(expr, req.AdHoc)
	if err != nil {
		return nil, fmt.Errorf("query %s: %v", refID, err)
	}
	var notices []model.Notice
	params := url.Values{}
	if !parsed && s.opts.ExtraFilters && len(skipped) > 0 {
		var extra, rest []sources.AdHocFilter
		for _, f := range skipped {
			switch f.Operator {
			case "=", "!=", "=~", "!~":
				extra = append(extra, f)
			default:
				rest = append(rest, f)
			}
		}
		if len(extra) > 0 {
			params.Set("extra_filters[]", Selector(extra))
		}
		skipped = rest
	}
	if len(skipped) > 0 {
		notices = append(notices, model.Notice{Severity: "warning", Text: "Some dashboard filters were not applied: the query could not be read as PromQL or uses an operator PromQL lacks."})
	}
	if s.opts.ExtraLabel != "" {
		params.Set("extra_label", s.opts.ExtraLabel)
	}
	instant := t.Instant
	rangeQ := t.Range == nil && !t.Instant || t.Range != nil && *t.Range
	var frames []model.Frame
	if rangeQ {
		p := cloneValues(params)
		start := time.UnixMilli(req.From.UnixMilli() / step.Milliseconds() * step.Milliseconds())
		p.Set("query", sent)
		p.Set("start", sourceutil.FormatFloatSeconds(start))
		p.Set("end", sourceutil.FormatFloatSeconds(req.To))
		p.Set("step", strconv.FormatFloat(step.Seconds(), 'f', -1, 64))
		res, err := s.api(ctx, "api/v1/query_range", p)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", refID, err)
		}
		fs, err := s.frames(refID, t, res, sent)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", refID, err)
		}
		frames = append(frames, fs...)
		if t.Exemplar {
			ex, err := s.exemplars(ctx, refID, sent, start, req.To)
			if err != nil {
				notices = append(notices, model.Notice{Severity: "warning", Text: "Exemplars could not be loaded: " + err.Error()})
			} else {
				frames = append(frames, ex...)
			}
		}
	}
	if instant {
		p := cloneValues(params)
		p.Set("query", sent)
		p.Set("time", sourceutil.FormatFloatSeconds(req.To))
		res, err := s.api(ctx, "api/v1/query", p)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", refID, err)
		}
		fs, err := s.frames(refID, t, res, sent)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", refID, err)
		}
		frames = append(frames, fs...)
	}
	if len(frames) == 0 {
		frames = append(frames, model.Frame{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: sent}})
	}
	if len(notices) > 0 {
		frames[0].Meta.Notices = append(frames[0].Meta.Notices, notices...)
	}
	return frames, nil
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

// apiResponse is the Prometheus API envelope.
type apiResponse struct {
	Status    string          `json:"status"`
	Data      json.RawMessage `json:"data"`
	ErrorType string          `json:"errorType"`
	Error     string          `json:"error"`
	Warnings  []string        `json:"warnings"`
	Infos     []string        `json:"infos"`
}

// api sends a query endpoint request (POST form by default) and returns
// the envelope.
func (s *Source) api(ctx context.Context, path string, p url.Values) (*apiResponse, error) {
	var (
		req *http.Request
		err error
	)
	if strings.EqualFold(s.cfg.Setting("httpMethod"), "GET") {
		req, err = s.c.NewRequest(ctx, http.MethodGet, path, p, nil)
	} else {
		req, err = s.c.NewRequest(ctx, http.MethodPost, path, nil, strings.NewReader(p.Encode()))
		if req != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	}
	if err != nil {
		return nil, err
	}
	return s.send(ctx, req)
}

func (s *Source) get(ctx context.Context, path string, p url.Values) (*apiResponse, error) {
	req, err := s.c.NewRequest(ctx, http.MethodGet, path, p, nil)
	if err != nil {
		return nil, err
	}
	return s.send(ctx, req)
}

func (s *Source) send(ctx context.Context, req *http.Request) (*apiResponse, error) {
	b, err := s.c.Do(ctx, req)
	var res apiResponse
	if jerr := json.Unmarshal(b, &res); jerr == nil && res.Status == "error" && res.Error != "" {
		return nil, errors.New(s.c.Redact(res.Error))
	}
	if err != nil {
		return nil, err
	}
	if res.Status != "success" {
		return nil, errors.New("the server did not answer like a Prometheus API")
	}
	return &res, nil
}

type sampleSeries struct {
	Metric map[string]string `json:"metric"`
	Values [][2]any          `json:"values"`
	Value  *[2]any           `json:"value"`
}

type queryData struct {
	ResultType string          `json:"resultType"`
	Result     json.RawMessage `json:"result"`
}

func pointOf(p [2]any) (model.Sample, bool) {
	ts, ok := p[0].(float64)
	if !ok {
		return model.Sample{}, false
	}
	vs, _ := p[1].(string)
	return model.Sample{T: int64(math.Round(ts * 1000)), V: sourceutil.ParseFloat(vs)}, true
}

// Series decodes a matrix, vector or scalar result into series.
func Series(data json.RawMessage) ([]model.Series, string, error) {
	var d queryData
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, "", errors.New("the server's result could not be read")
	}
	switch d.ResultType {
	case "matrix", "vector":
		var raw []sampleSeries
		if err := json.Unmarshal(d.Result, &raw); err != nil {
			return nil, "", errors.New("the server's result could not be read")
		}
		out := make([]model.Series, 0, len(raw))
		for _, r := range raw {
			s := model.Series{Labels: model.FromMap(r.Metric)}
			if r.Value != nil {
				if p, ok := pointOf(*r.Value); ok {
					s.Samples = append(s.Samples, p)
				}
			}
			for _, v := range r.Values {
				if p, ok := pointOf(v); ok {
					s.Samples = append(s.Samples, p)
				}
			}
			out = append(out, s)
		}
		return out, d.ResultType, nil
	case "scalar":
		var p [2]any
		if err := json.Unmarshal(d.Result, &p); err != nil {
			return nil, "", errors.New("the server's result could not be read")
		}
		smp, _ := pointOf(p)
		return []model.Series{{Samples: []model.Sample{smp}}}, "scalar", nil
	case "string":
		var p [2]any
		_ = json.Unmarshal(d.Result, &p)
		return nil, "string", nil
	}
	return nil, d.ResultType, fmt.Errorf("unsupported result type %q", d.ResultType)
}

func (s *Source) frames(refID string, t Target, res *apiResponse, executed string) ([]model.Frame, error) {
	series, _, err := Series(res.Data)
	if err != nil {
		return nil, err
	}
	var frames []model.Frame
	switch t.Format {
	case "table":
		frames = []model.Frame{TableFrame(refID, series)}
	case "heatmap":
		frames = []model.Frame{HeatmapFrame(refID, series)}
	default:
		frames = SeriesFrames(refID, series, t.LegendFormat)
	}
	if len(frames) == 0 {
		frames = []model.Frame{{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi"}}}
	}
	for i := range frames {
		frames[i].Meta.ExecutedQuery = executed
	}
	for _, w := range res.Warnings {
		frames[0].Meta.Notices = append(frames[0].Meta.Notices, model.Notice{Severity: "warning", Text: w})
	}
	for _, w := range res.Infos {
		frames[0].Meta.Notices = append(frames[0].Meta.Notices, model.Notice{Severity: "info", Text: w})
	}
	return frames, nil
}

// SeriesFrames returns one timeseries-multi frame per series.
func SeriesFrames(refID string, series []model.Series, legend string) []model.Frame {
	frames := make([]model.Frame, 0, len(series))
	for _, s := range series {
		f := model.SeriesFrame(refID, s, model.Legend(legend, s.Labels))
		if legend == "" || legend == "__auto" {
			if len(s.Labels) > 0 {
				f.Fields[1].Config = map[string]any{"displayNameFromDS": s.Labels.String()}
			}
		}
		frames = append(frames, f)
	}
	return frames
}

// TableFrame returns the series as a table: Time, every label, Value.
func TableFrame(refID string, series []model.Series) model.Frame {
	names := map[string]bool{}
	for _, s := range series {
		for _, l := range s.Labels {
			names[l.Name] = true
		}
	}
	labels := make([]string, 0, len(names))
	for n := range names {
		labels = append(labels, n)
	}
	sort.Strings(labels)
	cols := append(append([]string{"Time"}, labels...), "Value")
	types := make([]model.FieldType, len(cols))
	types[0] = model.FieldTime
	for i := 1; i < len(cols)-1; i++ {
		types[i] = model.FieldString
	}
	types[len(cols)-1] = model.FieldNumber
	var rows [][]any
	for _, s := range series {
		for _, p := range s.Samples {
			row := make([]any, 0, len(cols))
			row = append(row, p.T)
			for _, l := range labels {
				row = append(row, s.Labels.Get(l))
			}
			row = append(row, model.Num(p.V))
			rows = append(rows, row)
		}
	}
	return model.TableFrame(refID, cols, types, rows)
}

// HeatmapFrame turns cumulative histogram buckets (series with an le
// label) into one frame of per-bucket counts: Time, then one column per
// bucket upper bound in ascending order.
func HeatmapFrame(refID string, series []model.Series) model.Frame {
	type bucket struct {
		le   float64
		name string
		vals map[int64]float64
	}
	var bs []bucket
	times := map[int64]bool{}
	for _, s := range series {
		le := s.Labels.Get("le")
		if le == "" {
			continue
		}
		b := bucket{le: sourceutil.ParseFloat(le), name: le, vals: map[int64]float64{}}
		for _, p := range s.Samples {
			b.vals[p.T] += p.V
			times[p.T] = true
		}
		bs = append(bs, b)
	}
	sort.Slice(bs, func(i, j int) bool { return bs[i].le < bs[j].le })
	ts := make([]int64, 0, len(times))
	for t := range times {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	fields := []model.Field{{Name: "Time", Type: model.FieldTime, Values: make([]any, len(ts))}}
	for i, t := range ts {
		fields[0].Values[i] = t
	}
	for bi, b := range bs {
		f := model.Field{Name: b.name, Type: model.FieldNumber, Labels: map[string]string{"le": b.name}, Values: make([]any, len(ts))}
		for i, t := range ts {
			v := b.vals[t]
			if bi > 0 {
				v -= bs[bi-1].vals[t]
			}
			if v < 0 {
				v = 0
			}
			f.Values[i] = model.Num(v)
		}
		fields = append(fields, f)
	}
	return model.Frame{RefID: refID, Meta: model.FrameMeta{Type: "heatmap-rows", PreferredVisual: "heatmap"}, Fields: fields}
}

func (s *Source) exemplars(ctx context.Context, refID, expr string, from, to time.Time) ([]model.Frame, error) {
	p := url.Values{"query": {expr}, "start": {sourceutil.FormatFloatSeconds(from)}, "end": {sourceutil.FormatFloatSeconds(to)}}
	res, err := s.api(ctx, "api/v1/query_exemplars", p)
	if err != nil {
		return nil, err
	}
	var data []struct {
		SeriesLabels map[string]string `json:"seriesLabels"`
		Exemplars    []struct {
			Labels    map[string]string `json:"labels"`
			Value     string            `json:"value"`
			Timestamp float64           `json:"timestamp"`
		} `json:"exemplars"`
	}
	if err := json.Unmarshal(res.Data, &data); err != nil {
		return nil, errors.New("the exemplar result could not be read")
	}
	names := map[string]bool{}
	for _, d := range data {
		for k := range d.SeriesLabels {
			names[k] = true
		}
		for _, e := range d.Exemplars {
			for k := range e.Labels {
				names[k] = true
			}
		}
	}
	if len(data) == 0 {
		return nil, nil
	}
	labels := make([]string, 0, len(names))
	for n := range names {
		labels = append(labels, n)
	}
	sort.Strings(labels)
	cols := append([]string{"Time", "Value"}, labels...)
	types := []model.FieldType{model.FieldTime, model.FieldNumber}
	for range labels {
		types = append(types, model.FieldString)
	}
	var rows [][]any
	for _, d := range data {
		for _, e := range d.Exemplars {
			row := []any{int64(math.Round(e.Timestamp * 1000)), model.Num(sourceutil.ParseFloat(e.Value))}
			for _, l := range labels {
				v := e.Labels[l]
				if v == "" {
					v = d.SeriesLabels[l]
				}
				row = append(row, v)
			}
			rows = append(rows, row)
		}
	}
	f := model.TableFrame(refID, cols, types, rows)
	f.Name = "exemplar"
	f.Meta.Custom = map[string]any{"resultType": "exemplar"}
	return []model.Frame{f}, nil
}

// Metadata answers the query editor and variables: metrics, labels,
// values (of Label), series and metadata (name, type and help, tab
// separated).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	out, err := s.metadata(ctx, req)
	return out, s.c.Scrub(err)
}

func (s *Source) metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	p := url.Values{}
	if req.Match != "" {
		p.Set("match[]", req.Match)
	}
	if !req.From.IsZero() {
		p.Set("start", sourceutil.FormatFloatSeconds(req.From))
	}
	if !req.To.IsZero() {
		p.Set("end", sourceutil.FormatFloatSeconds(req.To))
	}
	if s.opts.ExtraLabel != "" {
		p.Set("extra_label", s.opts.ExtraLabel)
	}
	var out []string
	switch req.What {
	case "metrics":
		res, err := s.get(ctx, "api/v1/label/__name__/values", p)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(res.Data, &out); err != nil {
			return nil, errors.New("the server's answer could not be read")
		}
	case "labels":
		res, err := s.get(ctx, "api/v1/labels", p)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(res.Data, &out); err != nil {
			return nil, errors.New("the server's answer could not be read")
		}
	case "values":
		if req.Label == "" {
			return nil, errors.New("choose a label")
		}
		res, err := s.get(ctx, "api/v1/label/"+url.PathEscape(req.Label)+"/values", p)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(res.Data, &out); err != nil {
			return nil, errors.New("the server's answer could not be read")
		}
	case "series":
		if req.Match == "" {
			return nil, errors.New("a series selector is required")
		}
		res, err := s.get(ctx, "api/v1/series", p)
		if err != nil {
			return nil, err
		}
		var sets []map[string]string
		if err := json.Unmarshal(res.Data, &sets); err != nil {
			return nil, errors.New("the server's answer could not be read")
		}
		for _, m := range sets {
			out = append(out, model.FromMap(m).String())
		}
	case "metadata":
		q := url.Values{}
		if req.Search != "" && !strings.ContainsAny(req.Search, "*?[") {
			q.Set("metric", req.Search)
		}
		res, err := s.get(ctx, "api/v1/metadata", q)
		if err != nil {
			return nil, err
		}
		var md map[string][]struct {
			Type string `json:"type"`
			Help string `json:"help"`
		}
		if err := json.Unmarshal(res.Data, &md); err != nil {
			return nil, errors.New("the server's answer could not be read")
		}
		for name, entries := range md {
			typ, help := "", ""
			if len(entries) > 0 {
				typ, help = entries[0].Type, entries[0].Help
			}
			out = append(out, name+"\t"+typ+"\t"+help)
		}
	default:
		return nil, fmt.Errorf("unknown metadata %q", req.What)
	}
	return filter(out, req.Search), nil
}

func filter(vals []string, search string) []string {
	if search != "" {
		s := strings.ToLower(search)
		out := vals[:0]
		for _, v := range vals {
			if strings.Contains(strings.ToLower(v), s) {
				out = append(out, v)
			}
		}
		vals = out
	}
	sort.Strings(vals)
	return vals
}

// Health checks build information, then readiness, then a trivial query.
func (s *Source) Health(ctx context.Context) error {
	var first error
	try := func(err error) bool {
		if err == nil {
			return true
		}
		if first == nil {
			first = err
		}
		return false
	}
	_, err := s.get(ctx, "api/v1/status/buildinfo", nil)
	if try(err) {
		return nil
	}
	if denied(err) {
		return s.c.Scrub(err)
	}
	if req, rerr := s.c.NewRequest(ctx, http.MethodGet, "-/ready", nil, nil); rerr == nil {
		req.Header.Set("Accept", "text/plain")
		if _, err := s.c.Do(ctx, req); try(err) {
			return nil
		}
	}
	p := url.Values{"query": {"1"}, "time": {sourceutil.FormatFloatSeconds(time.Now())}}
	if s.opts.ExtraLabel != "" {
		p.Set("extra_label", s.opts.ExtraLabel)
	}
	if _, err := s.api(ctx, "api/v1/query", p); err != nil {
		return s.c.Scrub(err)
	}
	return nil
}

func denied(err error) bool {
	var he *sourceutil.HTTPError
	return errors.As(err, &he) && (he.Status == http.StatusUnauthorized || he.Status == http.StatusForbidden)
}
