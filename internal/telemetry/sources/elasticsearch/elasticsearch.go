// Package elasticsearch is the Elasticsearch and OpenSearch data source. It
// is read-only: it sends only _msearch, _mapping and _field_caps requests,
// and builds every search body itself from the panel's Lucene query string,
// metric aggregations and group-by buckets. User-supplied query DSL is never
// passed through, and anything that would run a script is refused.
package elasticsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

func init() {
	sources.Register(sources.Kind{
		ID:   "elasticsearch",
		Name: "Elasticsearch / OpenSearch",
		Description: "Search an Elasticsearch or OpenSearch index with a Lucene query string. Count, average, sum, minimum, maximum, percentiles or unique values over time or by field, " +
			"or read the matching documents as logs or raw rows. The source only reads: it never writes to the cluster and refuses scripts.",
		Caps:          sources.Capabilities{Metrics: true, Logs: true, Tables: true, Annotations: true, Alerting: true, AdHoc: true},
		QueryLanguage: "lucene",
		SecretFields:  append(sourceutil.AuthSecrets(), "apiKey"),
		SettingFields: append([]sources.SettingField{
			{Name: "flavor", Label: "Server", Type: "select", Options: []string{"elasticsearch", "opensearch"}, Help: "Elasticsearch or OpenSearch."},
			{Name: "index", Label: "Index", Type: "string", Help: "An index name or pattern, such as logs-* or metrics-a,metrics-b."},
			{Name: "timeField", Label: "Time field", Type: "string", Help: "The date field the time range applies to. @timestamp by default."},
			{Name: "messageField", Label: "Message field", Type: "string", Help: "The field shown as the log line. message by default."},
			{Name: "levelField", Label: "Level field", Type: "string", Help: "The field holding the log level, if any."},
			{Name: "maxConcurrentShardRequests", Label: "Concurrent shard requests", Type: "number", Help: "How many shards each search may query at once."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, sourceutil.AuthSettings()...),
		URLRequired: true,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			return New(cfg, deps)
		},
	})
}

// Defaults and limits.
const (
	DefaultTimeField    = "@timestamp"
	DefaultMessageField = "message"
	DefaultSize         = 500
	MaxSize             = 10000
	valuesSize          = 500
)

// Source is an Elasticsearch or OpenSearch data source.
type Source struct {
	cfg          sources.Config
	c            *sourceutil.Client
	index        string
	timeField    string
	messageField string
	levelField   string
}

// New builds a source; the index setting is checked here.
func New(cfg sources.Config, deps sources.Deps) (*Source, error) {
	index := strings.TrimSpace(cfg.Setting("index"))
	if err := ValidIndex(index); err != nil {
		return nil, err
	}
	c := sourceutil.NewClient(cfg, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	c.Auth = func(req *http.Request) {
		sourceutil.ApplyAuth(req, cfg)
		if k := cfg.Secrets["apiKey"]; k != "" {
			req.Header.Set("Authorization", "ApiKey "+k)
		}
	}
	s := &Source{cfg: cfg, c: c, index: index,
		timeField: setting(cfg, "timeField", DefaultTimeField), messageField: setting(cfg, "messageField", DefaultMessageField),
		levelField: strings.TrimSpace(cfg.Setting("levelField"))}
	return s, nil
}

func setting(cfg sources.Config, name, fallback string) string {
	if v := strings.TrimSpace(cfg.Setting(name)); v != "" {
		return v
	}
	return fallback
}

// ValidIndex accepts index names and patterns (wildcards, commas) and
// refuses anything that could reach another endpoint.
func ValidIndex(index string) error {
	if index == "" {
		return errors.New("an index name or pattern is required")
	}
	if strings.ContainsAny(index, "/?#%\\") || strings.IndexFunc(index, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return fmt.Errorf("the index %q may not contain slashes, question marks, hashes or spaces", index)
	}
	for _, part := range strings.Split(index, ",") {
		p := strings.TrimPrefix(part, "-")
		if p == "" || strings.HasPrefix(p, "_") || p == "." || p == ".." {
			return fmt.Errorf("the index %q is not a valid index name or pattern", index)
		}
	}
	return nil
}

// Metric is one metric aggregation of a target.
type Metric struct {
	ID           string         `json:"id"`
	Type         string         `json:"type"`
	Field        string         `json:"field"`
	Hide         bool           `json:"hide"`
	Settings     map[string]any `json:"settings"`
	InlineScript any            `json:"inlineScript"`
	Script       any            `json:"script"`
}

// BucketAgg is one group-by aggregation of a target.
type BucketAgg struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Field    string         `json:"field"`
	Settings map[string]any `json:"settings"`
	Script   any            `json:"script"`
}

// Target is an Elasticsearch panel target.
type Target struct {
	Query      string      `json:"query"`
	QueryType  string      `json:"queryType"`
	Metrics    []Metric    `json:"metrics"`
	BucketAggs []BucketAgg `json:"bucketAggs"`
	Size       any         `json:"size"`
	TimeField  string      `json:"timeField"`
}

var metricTypes = map[string]string{
	"count": "Count", "avg": "Average", "sum": "Sum", "min": "Min", "max": "Max",
	"percentiles": "Percentiles", "cardinality": "Unique Count",
}

// errScript is the refusal for anything that would run a script.
var errScript = errors.New("scripts are not allowed in Elasticsearch queries")

// checkNoScript refuses settings that would run a script, at any depth.
func checkNoScript(v any) error {
	switch t := v.(type) {
	case map[string]any:
		for k, vv := range t {
			if strings.Contains(strings.ToLower(k), "script") {
				return errScript
			}
			if err := checkNoScript(vv); err != nil {
				return err
			}
		}
	case []any:
		for _, vv := range t {
			if err := checkNoScript(vv); err != nil {
				return err
			}
		}
	}
	return nil
}

func present(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(t) != ""
	}
	return true
}

func checkField(f string) error {
	l := strings.ToLower(strings.TrimSpace(f))
	if strings.HasPrefix(l, "doc[") || strings.HasPrefix(l, "params.") || strings.Contains(l, "script") {
		return errScript
	}
	return nil
}

// Validate checks a target: known aggregation types, required fields, no
// scripts.
func (t *Target) Validate() error {
	for _, m := range t.Metrics {
		if present(m.InlineScript) || present(m.Script) {
			return errScript
		}
		if err := checkNoScript(m.Settings); err != nil {
			return err
		}
		if err := checkField(m.Field); err != nil {
			return err
		}
		if _, ok := metricTypes[m.Type]; !ok {
			if strings.Contains(strings.ToLower(m.Type), "script") {
				return errScript
			}
			return fmt.Errorf("the metric %q is not supported", m.Type)
		}
		if m.Type != "count" && strings.TrimSpace(m.Field) == "" {
			return fmt.Errorf("the %s metric needs a field", strings.ToLower(metricTypes[m.Type]))
		}
	}
	for i, b := range t.BucketAggs {
		if present(b.Script) {
			return errScript
		}
		if err := checkNoScript(b.Settings); err != nil {
			return err
		}
		if err := checkField(b.Field); err != nil {
			return err
		}
		switch b.Type {
		case "date_histogram":
			if i != len(t.BucketAggs)-1 {
				return errors.New("the date histogram must be the last group by")
			}
		case "terms":
			if strings.TrimSpace(b.Field) == "" {
				return errors.New("the terms group by needs a field")
			}
		default:
			return fmt.Errorf("the group by %q is not supported", b.Type)
		}
	}
	return nil
}

func (s *Source) target(q sources.Query) (Target, error) {
	var t Target
	if err := sourceutil.Decode(q, &t); err != nil {
		return t, err
	}
	// The raw target is checked too, so script settings under names the
	// struct does not know are refused rather than ignored.
	var raw map[string]any
	if json.Unmarshal(q.Raw, &raw) == nil {
		for _, k := range []string{"metrics", "bucketAggs"} {
			if err := checkNoScript(raw[k]); err != nil {
				return t, err
			}
		}
		for k := range raw {
			if strings.Contains(strings.ToLower(k), "script") {
				return t, errScript
			}
		}
	}
	if t.QueryType == "" {
		t.QueryType = "metrics"
	}
	switch t.QueryType {
	case "metrics", "logs", "raw_data":
	default:
		return t, fmt.Errorf("the query type %q is not supported", t.QueryType)
	}
	if t.QueryType == "metrics" {
		if len(t.Metrics) == 0 {
			t.Metrics = []Metric{{ID: "1", Type: "count"}}
		}
		if len(t.BucketAggs) == 0 && !hasNonCount(t.Metrics) {
			t.BucketAggs = []BucketAgg{{ID: "2", Type: "date_histogram", Field: s.timeField, Settings: map[string]any{"interval": "auto"}}}
		}
		for i := range t.Metrics {
			if t.Metrics[i].ID == "" {
				t.Metrics[i].ID = "m" + strconv.Itoa(i+1)
			}
		}
		for i := range t.BucketAggs {
			if t.BucketAggs[i].ID == "" {
				t.BucketAggs[i].ID = "b" + strconv.Itoa(i+1)
			}
			if t.BucketAggs[i].Type == "date_histogram" && t.BucketAggs[i].Field == "" {
				t.BucketAggs[i].Field = s.timeField
			}
		}
	}
	if err := t.Validate(); err != nil {
		return t, err
	}
	return t, nil
}

func hasNonCount(ms []Metric) bool {
	for _, m := range ms {
		if m.Type != "count" {
			return true
		}
	}
	return false
}

// num reads a numeric setting given as a number or a string.
func num(v any, fallback float64) float64 {
	if n, ok := sourceutil.Number(v).(float64); ok && !math.IsNaN(n) {
		return n
	}
	return fallback
}

func (t Target) size() int {
	n := int(num(t.Size, DefaultSize))
	if n <= 0 {
		n = DefaultSize
	}
	if n > MaxSize {
		n = MaxSize
	}
	return n
}

// filters builds the bool query: the time range, the query string and the
// dashboard's ad hoc filters.
func (s *Source) filters(query string, from, to time.Time, adhoc []sources.AdHocFilter) (map[string]any, error) {
	if strings.TrimSpace(query) == "" {
		query = "*"
	}
	filter := []any{}
	if !from.IsZero() && !to.IsZero() {
		filter = append(filter, map[string]any{"range": map[string]any{s.timeField: map[string]any{
			"gte": from.UnixMilli(), "lte": to.UnixMilli(), "format": "epoch_millis"}}})
	}
	filter = append(filter, map[string]any{"query_string": map[string]any{"analyze_wildcard": true, "query": query}})
	mustNot := []any{}
	for _, f := range adhoc {
		if f.Key == "" {
			continue
		}
		if err := checkField(f.Key); err != nil {
			return nil, err
		}
		switch f.Operator {
		case "=":
			filter = append(filter, map[string]any{"term": map[string]any{f.Key: f.Value}})
		case "!=":
			mustNot = append(mustNot, map[string]any{"term": map[string]any{f.Key: f.Value}})
		case "=~":
			filter = append(filter, map[string]any{"regexp": map[string]any{f.Key: f.Value}})
		case "!~":
			mustNot = append(mustNot, map[string]any{"regexp": map[string]any{f.Key: f.Value}})
		case "<":
			filter = append(filter, map[string]any{"range": map[string]any{f.Key: map[string]any{"lt": f.Value}}})
		case ">":
			filter = append(filter, map[string]any{"range": map[string]any{f.Key: map[string]any{"gt": f.Value}}})
		default:
			return nil, fmt.Errorf("the filter operator %q is not supported", f.Operator)
		}
	}
	b := map[string]any{"filter": filter}
	if len(mustNot) > 0 {
		b["must_not"] = mustNot
	}
	return map[string]any{"bool": b}, nil
}

var fixedInterval = regexp.MustCompile(`^[1-9][0-9]*(ms|s|m|h|d)$`)

var calendarIntervals = map[string]bool{"1w": true, "1M": true, "1q": true, "1y": true,
	"week": true, "month": true, "quarter": true, "year": true}

// interval chooses the date histogram interval: auto follows the panel's
// width.
func interval(v any, step time.Duration) (key, value string, err error) {
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if s == "" || s == "auto" || strings.HasPrefix(s, "$__interval") {
		if step < time.Second {
			step = time.Second
		}
		if step%time.Second == 0 {
			return "fixed_interval", strconv.FormatInt(int64(step/time.Second), 10) + "s", nil
		}
		return "fixed_interval", strconv.FormatInt(step.Milliseconds(), 10) + "ms", nil
	}
	if calendarIntervals[s] {
		return "calendar_interval", s, nil
	}
	if fixedInterval.MatchString(s) {
		return "fixed_interval", s, nil
	}
	return "", "", fmt.Errorf("the interval %q is not valid", s)
}

// percents reads a percentiles metric's percents (default 25 50 75 95 99).
func percents(m Metric) []float64 {
	var out []float64
	if ps, ok := m.Settings["percents"].([]any); ok {
		for _, p := range ps {
			if f, ok := sourceutil.Number(p).(float64); ok {
				out = append(out, f)
			}
		}
	}
	if len(out) == 0 {
		out = []float64{25, 50, 75, 95, 99}
	}
	return out
}

func metricAgg(m Metric) map[string]any {
	if m.Type == "percentiles" {
		return map[string]any{"percentiles": map[string]any{"field": m.Field, "percents": percents(m)}}
	}
	return map[string]any{m.Type: map[string]any{"field": m.Field}}
}

// aggs builds the nested aggregations of a metrics target.
func (t Target) aggs(from, to time.Time, step time.Duration) (map[string]any, error) {
	leaf := map[string]any{}
	for _, m := range t.Metrics {
		if m.Type != "count" {
			leaf[m.ID] = metricAgg(m)
		}
	}
	inner := leaf
	for i := len(t.BucketAggs) - 1; i >= 0; i-- {
		b := t.BucketAggs[i]
		var agg map[string]any
		switch b.Type {
		case "date_histogram":
			key, val, err := interval(b.Settings["interval"], step)
			if err != nil {
				return nil, err
			}
			agg = map[string]any{"date_histogram": map[string]any{
				"field": b.Field, key: val, "min_doc_count": int(num(b.Settings["min_doc_count"], 0)),
				"format": "epoch_millis", "extended_bounds": map[string]any{"min": from.UnixMilli(), "max": to.UnixMilli()},
			}}
		case "terms":
			size := int(num(b.Settings["size"], 10))
			if size <= 0 {
				size = valuesSize
			}
			dir := "desc"
			if o, _ := b.Settings["order"].(string); o == "asc" {
				dir = "asc"
			}
			terms := map[string]any{"field": b.Field, "size": size}
			if mdc, ok := sourceutil.Number(b.Settings["min_doc_count"]).(float64); ok && mdc >= 0 {
				terms["min_doc_count"] = int(mdc)
			}
			orderBy, _ := b.Settings["orderBy"].(string)
			sub := map[string]any{}
			switch orderBy {
			case "", "_count":
				terms["order"] = map[string]any{"_count": dir}
			case "_term", "_key":
				terms["order"] = map[string]any{"_key": dir}
			default:
				m, ok := t.metric(orderBy)
				if !ok {
					return nil, fmt.Errorf("the terms group by is ordered by metric %q, which the query does not have", orderBy)
				}
				switch m.Type {
				case "count":
					terms["order"] = map[string]any{"_count": dir}
				case "percentiles":
					return nil, errors.New("a terms group by cannot be ordered by percentiles")
				default:
					terms["order"] = map[string]any{"_order_" + m.ID: dir}
					sub["_order_"+m.ID] = metricAgg(m)
				}
			}
			agg = map[string]any{"terms": terms}
			for k, v := range sub {
				inner[k] = v
			}
		}
		if len(inner) > 0 {
			agg["aggs"] = inner
		}
		inner = map[string]any{b.ID: agg}
	}
	return inner, nil
}

func (t Target) metric(id string) (Metric, bool) {
	for _, m := range t.Metrics {
		if m.ID == id {
			return m, true
		}
	}
	return Metric{}, false
}

// search is one search of an _msearch request.
type search struct {
	body map[string]any
}

// msearch sends searches in one _msearch request and returns each
// response; a per-search error is returned as an error.
func (s *Source) msearch(ctx context.Context, searches []search) ([]map[string]any, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, sr := range searches {
		header := map[string]any{"index": s.index, "ignore_unavailable": true}
		if n := s.cfg.Number("maxConcurrentShardRequests", 0); n > 0 {
			header["max_concurrent_shard_requests"] = int(n)
		}
		if err := enc.Encode(header); err != nil {
			return nil, err
		}
		if err := enc.Encode(sr.body); err != nil {
			return nil, err
		}
	}
	req, err := s.c.NewRequest(ctx, http.MethodPost, s.index+"/_msearch", nil, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	b, err := s.c.Do(ctx, req)
	if err != nil {
		var he *sourceutil.HTTPError
		if errors.As(err, &he) {
			if msg := errorText(b); msg != "" {
				return nil, errors.New(s.c.Redact(msg))
			}
		}
		return nil, err
	}
	var res struct {
		Responses []map[string]any `json:"responses"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return nil, errors.New("the server did not answer like Elasticsearch")
	}
	if len(res.Responses) != len(searches) {
		return nil, errors.New("the server answered a different number of searches than were sent")
	}
	for _, r := range res.Responses {
		if e, ok := r["error"]; ok && e != nil {
			return nil, errors.New(s.c.Redact(errorReason(e)))
		}
	}
	return res.Responses, nil
}

// errorText reads an Elasticsearch error body.
func errorText(b []byte) string {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	if e, ok := m["error"]; ok && e != nil {
		return errorReason(e)
	}
	return ""
}

// errorReason renders an Elasticsearch error object: the root cause's
// reason when there is one.
func errorReason(e any) string {
	switch t := e.(type) {
	case string:
		return t
	case map[string]any:
		reason, _ := t["reason"].(string)
		if rc, ok := t["root_cause"].([]any); ok && len(rc) > 0 {
			if m, ok := rc[0].(map[string]any); ok {
				if r, _ := m["reason"].(string); r != "" && r != reason {
					if reason == "" || strings.Contains(reason, "all shards failed") {
						reason = r
					}
				}
			}
		}
		if cb, ok := t["caused_by"].(map[string]any); ok && reason == "" {
			reason, _ = cb["reason"].(string)
		}
		if reason == "" {
			reason, _ = t["type"].(string)
		}
		if reason != "" {
			return "Elasticsearch: " + reason
		}
	}
	return "Elasticsearch refused the search"
}

// Query runs every visible target in one _msearch request.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	frames, err := s.query(ctx, req)
	if err != nil {
		return nil, s.c.Scrub(err)
	}
	return frames, nil
}

type planned struct {
	refID string
	t     Target
}

func (s *Source) query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var (
		plans    []planned
		searches []search
	)
	for _, q := range sourceutil.Visible(req.Queries) {
		refID := sourceutil.RefID(q)
		t, err := s.target(q)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", refID, err)
		}
		bq, err := s.filters(t.Query, req.From, req.To, req.AdHoc)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", refID, err)
		}
		body := map[string]any{"query": bq}
		switch t.QueryType {
		case "metrics":
			aggs, err := t.aggs(req.From, req.To, req.Step(q))
			if err != nil {
				return nil, fmt.Errorf("query %s: %w", refID, err)
			}
			body["size"] = 0
			body["aggs"] = aggs
		default:
			body["size"] = t.size()
			body["sort"] = []any{map[string]any{s.timeField: map[string]any{"order": "desc", "unmapped_type": "boolean"}}}
			body["docvalue_fields"] = []any{map[string]any{"field": s.timeField, "format": "epoch_millis"}}
		}
		plans = append(plans, planned{refID: refID, t: t})
		searches = append(searches, search{body: body})
	}
	if len(searches) == 0 {
		return nil, nil
	}
	responses, err := s.msearch(ctx, searches)
	if err != nil {
		return nil, err
	}
	var frames []model.Frame
	for i, p := range plans {
		var fs []model.Frame
		switch p.t.QueryType {
		case "metrics":
			fs, err = MetricFrames(p.refID, p.t, responses[i])
		case "logs":
			fs = []model.Frame{s.logsFrame(p.refID, responses[i])}
		case "raw_data":
			fs = []model.Frame{s.rawFrame(p.refID, responses[i])}
		}
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", p.refID, err)
		}
		q := p.t.Query
		if strings.TrimSpace(q) == "" {
			q = "*"
		}
		for j := range fs {
			fs[j].Meta.ExecutedQuery = q
		}
		frames = append(frames, fs...)
	}
	return frames, nil
}

// MetricFrames turns a metrics search response into frames: time series
// when the innermost group by is a date histogram, else a table.
func MetricFrames(refID string, t Target, resp map[string]any) ([]model.Frame, error) {
	aggs, _ := resp["aggregations"].(map[string]any)
	hasHistogram := len(t.BucketAggs) > 0 && t.BucketAggs[len(t.BucketAggs)-1].Type == "date_histogram"
	if hasHistogram {
		var frames []model.Frame
		if aggs != nil {
			walkSeries(refID, t, aggs, 0, nil, &frames)
		}
		if len(frames) == 0 {
			frames = []model.Frame{{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi"}}}
		}
		return frames, nil
	}
	cols, types := []string{}, []model.FieldType{}
	for _, b := range t.BucketAggs {
		cols = append(cols, b.Field)
		types = append(types, model.FieldString)
	}
	for _, m := range t.Metrics {
		if m.Hide {
			continue
		}
		for _, name := range metricColumns(m) {
			cols = append(cols, name)
			types = append(types, model.FieldNumber)
		}
	}
	var rows [][]any
	if len(t.BucketAggs) == 0 {
		total := hitsTotal(resp)
		row := []any{}
		for _, m := range t.Metrics {
			if m.Hide {
				continue
			}
			row = append(row, metricValues(m, aggs, total)...)
		}
		rows = append(rows, row)
	} else if aggs != nil {
		walkTable(t, aggs, 0, nil, &rows)
	}
	return []model.Frame{model.TableFrame(refID, cols, types, rows)}, nil
}

func hitsTotal(resp map[string]any) float64 {
	hits, _ := resp["hits"].(map[string]any)
	switch v := hits["total"].(type) {
	case float64:
		return v
	case map[string]any:
		f, _ := v["value"].(float64)
		return f
	}
	return 0
}

type term struct{ field, value string }

func buckets(aggs map[string]any, id string) []map[string]any {
	a, _ := aggs[id].(map[string]any)
	var out []map[string]any
	switch bs := a["buckets"].(type) {
	case []any:
		for _, b := range bs {
			if m, ok := b.(map[string]any); ok {
				out = append(out, m)
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(bs))
		for k := range bs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if m, ok := bs[k].(map[string]any); ok {
				if _, has := m["key"]; !has {
					m["key"] = k
				}
				out = append(out, m)
			}
		}
	}
	return out
}

func bucketKey(b map[string]any) string {
	if s, ok := b["key_as_string"].(string); ok && s != "" {
		return s
	}
	return sourceutil.Text(b["key"])
}

func walkTable(t Target, aggs map[string]any, level int, path []term, rows *[][]any) {
	if level == len(t.BucketAggs) {
		row := make([]any, 0, len(path)+len(t.Metrics))
		for _, p := range path {
			row = append(row, p.value)
		}
		count, _ := aggs["doc_count"].(float64)
		for _, m := range t.Metrics {
			if !m.Hide {
				row = append(row, metricValues(m, aggs, count)...)
			}
		}
		*rows = append(*rows, row)
		return
	}
	b := t.BucketAggs[level]
	for _, bk := range buckets(aggs, b.ID) {
		walkTable(t, bk, level+1, append(append([]term(nil), path...), term{b.Field, bucketKey(bk)}), rows)
	}
}

func metricColumns(m Metric) []string {
	switch m.Type {
	case "count":
		return []string{"Count"}
	case "percentiles":
		var out []string
		for _, p := range percents(m) {
			out = append(out, "p"+formatPercent(p)+" "+m.Field)
		}
		return out
	}
	return []string{metricTypes[m.Type] + " " + m.Field}
}

func formatPercent(p float64) string { return strconv.FormatFloat(p, 'f', -1, 64) }

// metricValues reads a metric's value(s) from a bucket (or the top-level
// aggregations); count is the bucket's document count.
func metricValues(m Metric, bucket map[string]any, count float64) []any {
	switch m.Type {
	case "count":
		return []any{model.Num(count)}
	case "percentiles":
		ps := percents(m)
		out := make([]any, len(ps))
		agg, _ := bucket[m.ID].(map[string]any)
		vals := percentileValues(agg)
		for i, p := range ps {
			if v, ok := vals[p]; ok {
				out[i] = v
			}
		}
		return out
	}
	agg, _ := bucket[m.ID].(map[string]any)
	return []any{numCell(agg["value"])}
}

func numCell(v any) any {
	if f, ok := v.(float64); ok {
		return model.Num(f)
	}
	return nil
}

// percentileValues reads {"values": {"95.0": v}} (or the keyed=false list
// form) into percent → cell.
func percentileValues(agg map[string]any) map[float64]any {
	out := map[float64]any{}
	switch vs := agg["values"].(type) {
	case map[string]any:
		for k, v := range vs {
			if strings.HasSuffix(k, "_as_string") {
				continue
			}
			if p, err := strconv.ParseFloat(k, 64); err == nil {
				out[p] = numCell(v)
			}
		}
	case []any:
		for _, e := range vs {
			if m, ok := e.(map[string]any); ok {
				if p, ok := m["key"].(float64); ok {
					out[p] = numCell(m["value"])
				}
			}
		}
	}
	return out
}

func walkSeries(refID string, t Target, aggs map[string]any, level int, path []term, frames *[]model.Frame) {
	b := t.BucketAggs[level]
	bs := buckets(aggs, b.ID)
	if level < len(t.BucketAggs)-1 {
		for _, bk := range bs {
			walkSeries(refID, t, bk, level+1, append(append([]term(nil), path...), term{b.Field, bucketKey(bk)}), frames)
		}
		return
	}
	times := make([]any, len(bs))
	for i, bk := range bs {
		k, _ := bk["key"].(float64)
		times[i] = int64(k)
	}
	labels := map[string]string{}
	prefix := make([]string, 0, len(path))
	for _, p := range path {
		labels[p.field] = p.value
		prefix = append(prefix, p.value)
	}
	for _, m := range t.Metrics {
		if m.Hide {
			continue
		}
		for vi, name := range metricColumns(m) {
			vals := make([]any, len(bs))
			for i, bk := range bs {
				count, _ := bk["doc_count"].(float64)
				vals[i] = metricValues(m, bk, count)[vi]
			}
			ls := map[string]string{}
			for k, v := range labels {
				ls[k] = v
			}
			ls["metric"] = m.Type
			if m.Field != "" {
				ls["field"] = m.Field
			}
			display := name
			if m.Type != "count" && m.Type != "percentiles" {
				display = metricTypes[m.Type] + " " + m.Field
			}
			if len(prefix) > 0 {
				display = strings.Join(prefix, " ") + " " + display
			}
			*frames = append(*frames, model.Frame{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi"}, Fields: []model.Field{
				{Name: "Time", Type: model.FieldTime, Values: append([]any(nil), times...)},
				{Name: "Value", Type: model.FieldNumber, Labels: ls, Config: map[string]any{"displayNameFromDS": display}, Values: vals},
			}})
		}
	}
}

// hit is one document of a search response.
type hit struct {
	id, index string
	t         int64 // ms
	flat      map[string]any
}

func (s *Source) hits(resp map[string]any) []hit {
	h, _ := resp["hits"].(map[string]any)
	list, _ := h["hits"].([]any)
	out := make([]hit, 0, len(list))
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		src, _ := m["_source"].(map[string]any)
		flat := map[string]any{}
		Flatten("", src, flat)
		x := hit{id: sourceutil.Text(m["_id"]), index: sourceutil.Text(m["_index"]), flat: flat}
		if fs, ok := m["fields"].(map[string]any); ok {
			if vs, ok := fs[s.timeField].([]any); ok && len(vs) > 0 {
				x.t, _ = parseTime(vs[0])
			}
		}
		if x.t == 0 {
			x.t, _ = parseTime(flat[s.timeField])
		}
		out = append(out, x)
	}
	return out
}

// Flatten turns nested objects into dotted keys; arrays stay as they are.
func Flatten(prefix string, v map[string]any, out map[string]any) {
	for k, vv := range v {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		if m, ok := vv.(map[string]any); ok {
			Flatten(key, m, out)
			continue
		}
		out[key] = vv
	}
}

// parseTime reads epoch milliseconds (number or string) or an ISO 8601
// date.
func parseTime(v any) (int64, bool) {
	switch t := v.(type) {
	case float64:
		return int64(t), true
	case string:
		if n, err := strconv.ParseFloat(t, 64); err == nil {
			return int64(n), true
		}
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999", "2006-01-02"} {
			if tm, err := time.Parse(layout, t); err == nil {
				return tm.UnixMilli(), true
			}
		}
	case []any:
		if len(t) > 0 {
			return parseTime(t[0])
		}
	}
	return 0, false
}

func (s *Source) logsFrame(refID string, resp map[string]any) model.Frame {
	hits := s.hits(resp)
	lines := make([]model.LogLine, 0, len(hits))
	for _, h := range hits {
		labels := map[string]string{}
		for k, v := range h.flat {
			if k == s.messageField || k == s.timeField {
				continue
			}
			labels[k] = sourceutil.Text(v)
		}
		labels["_id"] = h.id
		labels["_index"] = h.index
		body := sourceutil.Text(h.flat[s.messageField])
		if _, ok := h.flat[s.messageField]; !ok {
			b, _ := json.Marshal(h.flat)
			body = string(b)
		}
		var level string
		if s.levelField != "" {
			level = strings.ToLower(sourceutil.Text(h.flat[s.levelField]))
		}
		lines = append(lines, model.LogLine{T: h.t * int64(time.Millisecond), Labels: model.FromMap(labels), Severity: level, Body: body})
	}
	return model.LogsFrame(refID, lines)
}

func (s *Source) rawFrame(refID string, resp map[string]any) model.Frame {
	hits := s.hits(resp)
	keys := map[string]bool{}
	for _, h := range hits {
		for k := range h.flat {
			keys[k] = true
		}
	}
	delete(keys, s.timeField)
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	cols := append([]string{s.timeField, "_id", "_index"}, names...)
	types := []model.FieldType{model.FieldTime, model.FieldString, model.FieldString}
	for _, n := range names {
		typ := model.FieldNumber
		seen := false
		for _, h := range hits {
			v, ok := h.flat[n]
			if !ok || v == nil {
				continue
			}
			seen = true
			if _, isNum := v.(float64); !isNum {
				typ = model.FieldString
				break
			}
		}
		if !seen {
			typ = model.FieldString
		}
		types = append(types, typ)
	}
	rows := make([][]any, 0, len(hits))
	for _, h := range hits {
		row := []any{h.t, h.id, h.index}
		for i, n := range names {
			v, ok := h.flat[n]
			switch {
			case !ok || v == nil:
				row = append(row, nil)
			case types[i+3] == model.FieldNumber:
				row = append(row, numCell(v))
			default:
				row = append(row, sourceutil.Text(v))
			}
		}
		rows = append(rows, row)
	}
	return model.TableFrame(refID, cols, types, rows)
}

// fieldTypes groups Elasticsearch field types for the type filter.
var fieldTypes = map[string][]string{
	"number":  {"long", "integer", "short", "byte", "double", "float", "half_float", "scaled_float", "unsigned_long"},
	"date":    {"date", "date_nanos"},
	"keyword": {"keyword", "constant_keyword", "wildcard"},
	"string":  {"keyword", "constant_keyword", "wildcard", "text", "match_only_text"},
}

// Metadata answers the query editor and variables: fields (Params["type"]
// filters by type: number, date, keyword, string or an exact type) and
// values (of Label, by a terms aggregation; Match is a Lucene query).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	out, err := s.metadata(ctx, req)
	return out, s.c.Scrub(err)
}

func (s *Source) metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var out []string
	switch req.What {
	case "fields":
		caps, err := s.fieldCaps(ctx)
		if err != nil {
			return nil, err
		}
		want := req.Params["type"]
		allowed := map[string]bool{}
		if want != "" {
			if group, ok := fieldTypes[want]; ok {
				for _, t := range group {
					allowed[t] = true
				}
			} else {
				allowed[want] = true
			}
		}
		for name, types := range caps {
			if strings.HasPrefix(name, "_") {
				continue
			}
			ok := want == ""
			for typ := range types {
				if typ == "object" || typ == "nested" {
					ok = false
					break
				}
				if allowed[typ] {
					ok = true
				}
			}
			if ok {
				out = append(out, name)
			}
		}
	case "values":
		if req.Label == "" {
			return nil, errors.New("choose a field")
		}
		if err := checkField(req.Label); err != nil {
			return nil, err
		}
		bq, err := s.filters(req.Match, req.From, req.To, nil)
		if err != nil {
			return nil, err
		}
		body := map[string]any{"size": 0, "query": bq, "aggs": map[string]any{"values": map[string]any{
			"terms": map[string]any{"field": req.Label, "size": valuesSize, "order": map[string]any{"_key": "asc"}}}}}
		resp, err := s.msearch(ctx, []search{{body: body}})
		if err != nil {
			return nil, err
		}
		aggs, _ := resp[0]["aggregations"].(map[string]any)
		for _, b := range buckets(aggs, "values") {
			out = append(out, bucketKey(b))
		}
	default:
		return nil, fmt.Errorf("unknown metadata %q", req.What)
	}
	return filter(out, req.Search), nil
}

// fieldCaps returns field name → set of types.
func (s *Source) fieldCaps(ctx context.Context) (map[string]map[string]bool, error) {
	var res struct {
		Fields map[string]map[string]json.RawMessage `json:"fields"`
	}
	if err := s.c.JSON(ctx, http.MethodGet, s.index+"/_field_caps", url.Values{"fields": {"*"}}, nil, &res); err != nil {
		return nil, err
	}
	out := make(map[string]map[string]bool, len(res.Fields))
	for name, types := range res.Fields {
		set := map[string]bool{}
		for t := range types {
			set[t] = true
		}
		out[name] = set
	}
	return out, nil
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

// Health reads the index mapping and checks the time field is a date in
// at least one matching index.
func (s *Source) Health(ctx context.Context) error {
	return s.c.Scrub(s.health(ctx))
}

func (s *Source) health(ctx context.Context) error {
	var res map[string]struct {
		Mappings map[string]any `json:"mappings"`
	}
	if err := s.c.JSON(ctx, http.MethodGet, s.index+"/_mapping", nil, nil, &res); err != nil {
		return err
	}
	if len(res) == 0 {
		return fmt.Errorf("no index matches %q", s.index)
	}
	found := ""
	for _, idx := range res {
		props := []map[string]any{}
		if p, ok := idx.Mappings["properties"].(map[string]any); ok {
			props = append(props, p)
		} else {
			// Mappings with a type name (Elasticsearch 6).
			for _, v := range idx.Mappings {
				if m, ok := v.(map[string]any); ok {
					if p, ok := m["properties"].(map[string]any); ok {
						props = append(props, p)
					}
				}
			}
		}
		for _, p := range props {
			if typ, ok := lookupField(p, s.timeField); ok {
				if typ == "date" || typ == "date_nanos" {
					return nil
				}
				found = typ
			}
		}
	}
	if found != "" {
		return fmt.Errorf("the time field %q is a %s field, not a date", s.timeField, found)
	}
	return fmt.Errorf("the time field %q was not found in the mapping of %q", s.timeField, s.index)
}

// lookupField finds a dotted field path in mapping properties and returns
// its type.
func lookupField(props map[string]any, path string) (string, bool) {
	if f, ok := props[path].(map[string]any); ok {
		if t, ok := f["type"].(string); ok {
			return t, true
		}
		return "object", true
	}
	// A dotted path may also name an object's sub-field.
	for i := 0; i < len(path); i++ {
		if path[i] != '.' {
			continue
		}
		obj, _ := props[path[:i]].(map[string]any)
		if sub, ok := obj["properties"].(map[string]any); ok {
			if t, ok := lookupField(sub, path[i+1:]); ok {
				return t, true
			}
		}
	}
	return "", false
}
