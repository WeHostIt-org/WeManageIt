package query

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/pgstore"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/sources"
)

// Built-in data source UIDs.
const (
	UIDMetrics     = "wmi-metrics"
	UIDLogs        = "wmi-logs"
	UIDTraces      = "wmi-traces"
	UIDInventory   = "wmi-inventory"
	UIDAnnotations = "wmi-annotations"
	// UIDProfiles is listed while a Pyroscope add-on is the profile store.
	UIDProfiles = "wmi-profiles"
)

func init() {
	builtin := func(id, name, desc, lang string, caps sources.Capabilities) {
		sources.Register(sources.Kind{ID: id, Name: name, Description: desc, Builtin: true, QueryLanguage: lang, Caps: caps,
			New: func(sources.Config, sources.Deps) (sources.Source, error) {
				return nil, fmt.Errorf("%s is built in and cannot be added again", name)
			}})
	}
	builtin(UIDMetrics, "WeManageIt metrics", "Metrics WeManageIt stores: agents, Core, scraped targets, OpenTelemetry and remote write, plus server, Kubernetes and uptime history.", "promql",
		sources.Capabilities{Metrics: true, Alerting: true, AdHoc: true, Annotations: true})
	builtin(UIDLogs, "WeManageIt logs", "Logs WeManageIt stores: Core's service logs, agent and container logs, OpenTelemetry logs.", "logql",
		sources.Capabilities{Logs: true, Metrics: true, Alerting: true, Annotations: true})
	builtin(UIDTraces, "WeManageIt traces", "Traces WeManageIt stores: Core's own spans and spans sent over OpenTelemetry.", "traceql",
		sources.Capabilities{Traces: true})
	builtin(UIDInventory, "WeManageIt inventory", "Servers, containers, stacks, monitors, alerts and other things WeManageIt manages, as tables.", "inventory",
		sources.Capabilities{Tables: true})
	builtin(UIDAnnotations, "WeManageIt events", "Deploys, jobs, alerts, maintenance windows and other events, for annotations.", "annotations",
		sources.Capabilities{Annotations: true})
	builtin(UIDProfiles, "WeManageIt profiles", "Continuous profiles in the Pyroscope add-on: flame graphs of CPU, memory, goroutines, mutex and block time, and their totals over time.", "profiles",
		sources.Capabilities{Metrics: true})
}

// BuiltinSource returns the built-in source for a UID (not inventory or
// annotations, which the module provides).
func (e *Engine) BuiltinSource(uid string) (sources.Source, bool) {
	switch uid {
	case UIDMetrics:
		return metricsSource{e}, true
	case UIDLogs:
		return logsSource{e}, true
	case UIDTraces:
		return tracesSource{e}, true
	}
	return nil, false
}

type metricsSource struct{ e *Engine }

func (s metricsSource) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var out []model.Frame
	for _, q := range req.Queries {
		if q.Hide {
			continue
		}
		var t struct {
			Expr         string `json:"expr"`
			LegendFormat string `json:"legendFormat"`
			Instant      bool   `json:"instant"`
			Range        *bool  `json:"range"`
			Format       string `json:"format"`
			Interval     string `json:"interval"`
			// Exemplar adds the selectors' exemplars as an "exemplar" frame.
			Exemplar bool `json:"exemplar"`
		}
		_ = q.Decode(&t)
		if strings.TrimSpace(t.Expr) == "" {
			continue
		}
		step := req.Step(q)
		if t.Interval != "" {
			if d, err := promql.ParseDuration(strings.TrimPrefix(t.Interval, ">")); err == nil && d > step {
				step = d
			}
		}
		instant := t.Instant && (t.Range == nil || !*t.Range)
		frames, err := s.e.Metrics(ctx, q.RefID, MetricQuery{Expr: t.Expr, Legend: t.LegendFormat, Instant: instant, Format: t.Format,
			Start: req.From, End: req.To, Step: step, Scope: req.Scope, AdHoc: req.AdHoc})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", q.RefID, err)
		}
		out = append(out, frames...)
		if t.Exemplar && !instant {
			ex, err := s.e.Exemplars(ctx, t.Expr, req.Scope, req.From, req.To)
			if err != nil {
				return nil, fmt.Errorf("%s: exemplars: %w", q.RefID, err)
			}
			if len(ex) > 0 {
				out = append(out, ExemplarFrame(q.RefID, ex))
			}
		}
	}
	return out, nil
}

func (s metricsSource) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	return s.e.MetricMetadata(ctx, req)
}

func (s metricsSource) Health(context.Context) error { return nil }

// MetricMetadata lists metric names, label names or label values in scope.
func (e *Engine) MetricMetadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var ms []*promql.Matcher
	if req.Match != "" {
		expr, err := promql.Parse(req.Match)
		if err != nil {
			return nil, err
		}
		if vs, ok := expr.(*promql.VectorSelector); ok {
			ms = vs.Matchers
		} else {
			return nil, fmt.Errorf("match must be a series selector")
		}
	}
	ms = append(ms, req.Scope.Matchers()...)
	if len(ms) == 0 || allEmpty(ms) {
		ms = append(ms, promql.MustMatcher(promql.MatchRegexp, model.MetricName, ".+"))
	}
	from := req.From
	if from.IsZero() {
		from = time.Now().Add(-6 * time.Hour)
	}
	set := map[string]bool{}
	add := func(ls model.Labels) {
		switch req.What {
		case "metrics", "":
			set[ls.Get(model.MetricName)] = true
		case "labels":
			for _, l := range ls {
				if l.Name != model.MetricName {
					set[l.Name] = true
				}
			}
		case "values":
			if v := ls.Get(req.Label); v != "" {
				set[v] = true
			}
		}
	}
	if req.What == "metrics" || req.What == "" {
		for _, f := range e.Families {
			for name := range f.Names() {
				set[name] = true
			}
		}
	}
	if e.Store != nil {
		rows, err := e.Store.FindSeries(ctx, ms, from)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			add(r.Labels)
		}
	}
	// Labels and values of virtual families come from a short read.
	if req.What == "labels" || req.What == "values" {
		now := time.Now().UnixMilli()
		for _, f := range e.Families {
			ss, err := f.Select(ctx, now-15*60*1000, now, ms)
			if err == nil {
				for _, s := range ss {
					add(s.Labels)
				}
			}
		}
	}
	delete(set, "")
	out := make([]string, 0, len(set))
	for k := range set {
		if req.Search == "" || strings.Contains(strings.ToLower(k), strings.ToLower(req.Search)) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	if len(out) > 10000 {
		out = out[:10000]
	}
	return out, nil
}

func allEmpty(ms []*promql.Matcher) bool {
	for _, m := range ms {
		if !m.MatchesEmpty() {
			return false
		}
	}
	return true
}

type logsSource struct{ e *Engine }

func (s logsSource) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var out []model.Frame
	for _, q := range req.Queries {
		if q.Hide {
			continue
		}
		var t struct {
			Expr         string `json:"expr"`
			LegendFormat string `json:"legendFormat"`
			MaxLines     int    `json:"maxLines"`
			Direction    string `json:"direction"`
			QueryType    string `json:"queryType"`
			Cursor       string `json:"cursor"`
		}
		_ = q.Decode(&t)
		if strings.TrimSpace(t.Expr) == "" {
			continue
		}
		if t.MaxLines <= 0 {
			t.MaxLines = 1000
		}
		frames, err := s.e.RunLogQL(ctx, q.RefID, req.LogScope, t.Expr, t.LegendFormat, req.From, req.To, req.Step(q), t.MaxLines, t.Direction == "forward", t.Cursor)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", q.RefID, err)
		}
		out = append(out, frames...)
	}
	return out, nil
}

func (s logsSource) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	if s.e.Store == nil {
		return nil, nil
	}
	ms := req.Scope.Matchers()
	label := ""
	if req.What == "values" {
		label = req.Label
	}
	return s.e.Store.LogLabels(ctx, ms, label)
}

func (s logsSource) Health(context.Context) error { return nil }

type tracesSource struct{ e *Engine }

func traceScope(sc promql.Scope) pgstore.TraceScope {
	return pgstore.TraceScope{All: sc.All, Environments: sc.Environments, Instance: sc.Instance}
}

func (s tracesSource) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	if s.e.Store == nil {
		return nil, nil
	}
	var out []model.Frame
	for _, q := range req.Queries {
		if q.Hide {
			continue
		}
		var t struct {
			Query       string            `json:"query"` // a trace ID or TraceQL
			QueryType   string            `json:"queryType"`
			Service     string            `json:"serviceName"`
			Span        string            `json:"spanName"`
			MinDuration string            `json:"minDuration"`
			MaxDuration string            `json:"maxDuration"`
			Errors      bool              `json:"errorsOnly"`
			Tags        map[string]string `json:"tags"`
			Limit       int               `json:"limit"`
		}
		_ = q.Decode(&t)
		sc := traceScope(req.Scope)
		from, to := req.From.UnixNano(), req.To.UnixNano()
		id := strings.TrimSpace(t.Query)
		if t.QueryType == "serviceMap" {
			edges, err := s.e.Store.ServiceGraph(ctx, sc, from, to)
			if err != nil {
				return nil, err
			}
			out = append(out, nodeGraphFrames(q.RefID, edges)...)
			continue
		}
		if isTraceID(id) {
			spans, err := s.e.Store.Trace(ctx, sc, id, from-int64(24*time.Hour), to+int64(24*time.Hour))
			if err != nil {
				return nil, err
			}
			out = append(out, TraceFrame(q.RefID, spans))
			continue
		}
		search := pgstore.TraceSearch{Service: t.Service, Name: t.Span, ErrorsOnly: t.Errors, Attrs: t.Tags, From: from, To: to, Limit: t.Limit}
		if t.MinDuration != "" {
			search.MinDuration, _ = time.ParseDuration(t.MinDuration)
		}
		if t.MaxDuration != "" {
			search.MaxDuration, _ = time.ParseDuration(t.MaxDuration)
		}
		if id != "" {
			tq, err := ParseTraceQL(id)
			if err != nil {
				return nil, err
			}
			tq.Apply(&search)
		}
		found, err := s.e.Store.SearchTraces(ctx, sc, search)
		if err != nil {
			return nil, err
		}
		out = append(out, traceTable(q.RefID, found))
	}
	return out, nil
}

func (s tracesSource) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	if s.e.Store == nil {
		return nil, nil
	}
	to := time.Now()
	return s.e.Store.Services(ctx, traceScope(req.Scope), to.Add(-24*time.Hour).UnixNano(), to.UnixNano())
}

func (s tracesSource) Health(context.Context) error { return nil }

func isTraceID(s string) bool {
	if len(s) != 32 && len(s) != 16 {
		return false
	}
	for _, c := range strings.ToLower(s) {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// TraceFrame is Grafana's trace frame shape.
func TraceFrame(refID string, spans []model.Span) model.Frame {
	cols := []string{"traceID", "spanID", "parentSpanID", "operationName", "serviceName", "startTime", "duration", "statusCode", "statusMessage", "tags", "serviceTags", "logs", "kind"}
	types := []model.FieldType{model.FieldString, model.FieldString, model.FieldString, model.FieldString, model.FieldString, model.FieldNumber, model.FieldNumber, model.FieldNumber, model.FieldString, model.FieldOther, model.FieldOther, model.FieldOther, model.FieldString}
	kinds := []string{"unspecified", "internal", "server", "client", "producer", "consumer"}
	var rows [][]any
	for _, sp := range spans {
		kv := func(m map[string]string) []map[string]string {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			out := make([]map[string]string, 0, len(keys))
			for _, k := range keys {
				out = append(out, map[string]string{"key": k, "value": m[k]})
			}
			return out
		}
		var logs []map[string]any
		for _, ev := range sp.Events {
			logs = append(logs, map[string]any{"timestamp": float64(ev.T) / 1e6, "name": ev.Name, "fields": kv(ev.Attrs)})
		}
		kind := "unspecified"
		if sp.Kind >= 0 && sp.Kind < len(kinds) {
			kind = kinds[sp.Kind]
		}
		// The sending Server travels with the resource, so a span can lead
		// to its Server's logs and metrics.
		res := sp.Resource
		if env := sp.Labels.Get(model.Environment); env != "" && res[model.Environment] == "" {
			res = make(map[string]string, len(sp.Resource)+1)
			for k, v := range sp.Resource {
				res[k] = v
			}
			res[model.Environment] = env
		}
		rows = append(rows, []any{sp.TraceID, sp.SpanID, sp.ParentSpanID, sp.Name, sp.Service, float64(sp.Start) / 1e6, float64(sp.Duration) / 1e6,
			float64(sp.Status), sp.StatusText, kv(sp.Attrs), kv(res), logs, kind})
	}
	f := model.TableFrame(refID, cols, types, rows)
	f.Meta.Type = "trace"
	f.Meta.PreferredVisual = "trace"
	return f
}

func traceTable(refID string, found []pgstore.TraceSummary) model.Frame {
	cols := []string{"traceID", "start", "rootService", "rootName", "durationMs", "spans", "errors", "services"}
	types := []model.FieldType{model.FieldString, model.FieldTime, model.FieldString, model.FieldString, model.FieldNumber, model.FieldNumber, model.FieldNumber, model.FieldString}
	var rows [][]any
	for _, t := range found {
		rows = append(rows, []any{t.TraceID, t.Start / 1e6, t.RootService, t.RootName, float64(t.DurationNs) / 1e6, float64(t.Spans), float64(t.Errors), strings.Join(t.Services, ", ")})
	}
	f := model.TableFrame(refID, cols, types, rows)
	f.Fields[0].Config = map[string]any{"links": []map[string]any{{"title": "Open trace", "internal": map[string]any{"datasourceUid": UIDTraces, "query": map[string]any{"query": "${__value.raw}"}}}}}
	return f
}

func nodeGraphFrames(refID string, edges []pgstore.Edge) []model.Frame {
	nodes := map[string]bool{}
	var erows [][]any
	for i, e := range edges {
		nodes[e.Client], nodes[e.Server] = true, true
		erows = append(erows, []any{strconv.Itoa(i), e.Client, e.Server, float64(e.Requests), float64(e.Errors), e.P95Ms})
	}
	var nrows [][]any
	names := sortedNames(nodes)
	for _, n := range names {
		var in, errs float64
		for _, e := range edges {
			if e.Server == n {
				in += float64(e.Requests)
				errs += float64(e.Errors)
			}
		}
		rate := 0.0
		if in > 0 {
			rate = errs / in
		}
		nrows = append(nrows, []any{n, n, in, rate})
	}
	nf := model.TableFrame(refID, []string{"id", "title", "mainstat", "arc__errors"}, []model.FieldType{model.FieldString, model.FieldString, model.FieldNumber, model.FieldNumber}, nrows)
	nf.Name, nf.Meta.Type, nf.Meta.PreferredVisual = "nodes", "node-graph-nodes", "nodeGraph"
	ef := model.TableFrame(refID, []string{"id", "source", "target", "mainstat", "secondarystat", "detail__p95_ms"},
		[]model.FieldType{model.FieldString, model.FieldString, model.FieldString, model.FieldNumber, model.FieldNumber, model.FieldNumber}, erows)
	ef.Name, ef.Meta.Type, ef.Meta.PreferredVisual = "edges", "node-graph-edges", "nodeGraph"
	return []model.Frame{nf, ef}
}

func sortedNames(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TraceQL is the parsed subset: one span set filter of conditions joined
// by && (structural operators and pipelines beyond count are refused).
type TraceQL struct {
	Conds []TraceCond
}

// TraceCond is one condition.
type TraceCond struct {
	Field string // name, status, duration, resource.service.name, resource.wmi_environment, resource.<attr>, span.<attr>, .<attr>
	Op    string
	Value string
}

// ParseTraceQL parses `{ a = "x" && duration > 500ms }`.
func ParseTraceQL(s string) (*TraceQL, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, fmt.Errorf(`TraceQL queries look like { resource.service.name = "web" && duration > 500ms }`)
	}
	body := strings.TrimSpace(s[1 : len(s)-1])
	if strings.Contains(body, "||") || strings.Contains(s, ">>") || strings.Contains(s, "} |") {
		return nil, fmt.Errorf("only && between conditions is supported in WeManageIt's TraceQL")
	}
	q := &TraceQL{}
	if body == "" {
		return q, nil
	}
	for _, part := range strings.Split(body, "&&") {
		part = strings.TrimSpace(part)
		var op string
		for _, o := range []string{"=~", "!~", "!=", ">=", "<=", "=", ">", "<"} {
			if i := strings.Index(part, o); i > 0 {
				op = o
				break
			}
		}
		if op == "" {
			return nil, fmt.Errorf("cannot read condition %q", part)
		}
		i := strings.Index(part, op)
		field := strings.TrimSpace(part[:i])
		val := strings.TrimSpace(part[i+len(op):])
		if uq, err := strconv.Unquote(val); err == nil {
			val = uq
		}
		q.Conds = append(q.Conds, TraceCond{Field: field, Op: op, Value: val})
	}
	return q, nil
}

// Apply narrows a store search with the conditions it can push down.
func (q *TraceQL) Apply(s *pgstore.TraceSearch) {
	for _, c := range q.Conds {
		switch {
		case c.Field == "resource.service.name" && c.Op == "=":
			s.Service = c.Value
		case c.Field == "resource."+model.Environment && c.Op == "=":
			s.Environment = c.Value
		case strings.HasPrefix(c.Field, "resource.") && c.Op == "=":
			if s.Resource == nil {
				s.Resource = map[string]string{}
			}
			s.Resource[strings.TrimPrefix(c.Field, "resource.")] = c.Value
		case c.Field == "name" && c.Op == "=":
			s.Name = c.Value
		case c.Field == "status" && c.Op == "=" && c.Value == "error":
			s.ErrorsOnly = true
		case c.Field == "duration" && (c.Op == ">" || c.Op == ">="):
			s.MinDuration, _ = time.ParseDuration(c.Value)
		case c.Field == "duration" && (c.Op == "<" || c.Op == "<="):
			s.MaxDuration, _ = time.ParseDuration(c.Value)
		case (strings.HasPrefix(c.Field, "span.") || strings.HasPrefix(c.Field, ".")) && c.Op == "=":
			if s.Attrs == nil {
				s.Attrs = map[string]string{}
			}
			s.Attrs[strings.TrimPrefix(strings.TrimPrefix(c.Field, "span"), ".")] = c.Value
		}
	}
}

// MarshalFrames encodes frames as JSON (for API clients and tests).
func MarshalFrames(frames []model.Frame) ([]byte, error) { return json.Marshal(frames) }
