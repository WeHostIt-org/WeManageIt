package observability

import (
	"bytes"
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

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
)

// Prometheus- and Loki-compatible read APIs (§9.3), so an existing Grafana
// can use WeManageIt as a data source while people migrate. They read as
// the caller (an API key's owner), scoped like every other query.
func (m *Module) registerCompat(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/prom/api/v1/query", m.promQuery(false))
	mux.HandleFunc("POST /api/prom/api/v1/query", m.promQuery(false))
	mux.HandleFunc("GET /api/prom/api/v1/query_range", m.promQuery(true))
	mux.HandleFunc("POST /api/prom/api/v1/query_range", m.promQuery(true))
	mux.HandleFunc("GET /api/prom/api/v1/query_exemplars", m.promExemplars)
	mux.HandleFunc("POST /api/prom/api/v1/query_exemplars", m.promExemplars)
	mux.HandleFunc("GET /api/prom/api/v1/series", m.promSeries)
	mux.HandleFunc("POST /api/prom/api/v1/series", m.promSeries)
	mux.HandleFunc("GET /api/prom/api/v1/labels", m.promLabels)
	mux.HandleFunc("POST /api/prom/api/v1/labels", m.promLabels)
	mux.HandleFunc("GET /api/prom/api/v1/label/{name}/values", m.promLabelValues)
	mux.HandleFunc("GET /api/prom/api/v1/status/buildinfo", func(w http.ResponseWriter, r *http.Request) {
		promOK(w, map[string]string{"version": "2.53.0", "application": "wemanageit"})
	})
	mux.HandleFunc("GET /api/loki/loki/api/v1/query_range", m.lokiQuery(true))
	mux.HandleFunc("GET /api/loki/loki/api/v1/query", m.lokiQuery(false))
	mux.HandleFunc("GET /api/loki/loki/api/v1/labels", m.lokiLabels)
	mux.HandleFunc("GET /api/loki/loki/api/v1/label/{name}/values", m.lokiLabels)
}

func promOK(w http.ResponseWriter, data any) {
	platform.JSON(w, 200, map[string]any{"status": "success", "data": data})
}

func promErr(w http.ResponseWriter, status int, kind string, err error) {
	platform.JSON(w, status, map[string]any{"status": "error", "errorType": kind, "error": sources.Error(err).Error()})
}

func promTime(s string, def time.Time) (time.Time, error) {
	if s == "" {
		return def, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return time.UnixMilli(int64(math.Round(f * 1000))), nil
	}
	return time.Parse(time.RFC3339Nano, s)
}

func promStep(s string) (time.Duration, error) {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return time.Duration(f * float64(time.Second)), nil
	}
	return promql.ParseDuration(s)
}

func sampleJSON(p model.Sample) []any {
	return []any{float64(p.T) / 1000, strconv.FormatFloat(p.V, 'f', -1, 64)}
}

func (m *Module) promQuery(isRange bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		release, err := m.limiter.acquire(user(r).ID)
		if err != nil {
			promErr(w, 429, "too_many_requests", err)
			return
		}
		defer release()
		expr, err := promql.Parse(r.Form.Get("query"))
		if err != nil {
			promErr(w, 400, "bad_data", err)
			return
		}
		scope, err := query.ScopeFor(r, m.DB, false)
		if err != nil {
			promErr(w, 500, "internal", err)
			return
		}
		if err := promql.Restrict(expr, scope); err != nil {
			promErr(w, 400, "bad_data", err)
			return
		}
		now := time.Now()
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(m.Current().Budgets.TimeoutSeconds)*time.Second)
		defer cancel()
		var res *promql.Result
		if isRange {
			start, err1 := promTime(r.Form.Get("start"), now.Add(-time.Hour))
			end, err2 := promTime(r.Form.Get("end"), now)
			step, err3 := promStep(r.Form.Get("step"))
			if err := errors.Join(err1, err2, err3); err != nil || step <= 0 {
				promErr(w, 400, "bad_data", fmt.Errorf("invalid start, end or step"))
				return
			}
			res, err = m.Engine.PromQL.Range(ctx, m.Engine.Querier(step), expr, start.UnixMilli(), end.UnixMilli(), step)
		} else {
			t, err1 := promTime(r.Form.Get("time"), now)
			if err1 != nil {
				promErr(w, 400, "bad_data", err1)
				return
			}
			res, err = m.Engine.PromQL.Instant(ctx, m.Engine.Querier(0), expr, t.UnixMilli())
		}
		if err != nil {
			promErr(w, 422, "execution", err)
			return
		}
		out := map[string]any{"resultType": string(res.Type)}
		switch res.Type {
		case promql.TypeScalar:
			out["result"] = sampleJSON(res.Scalar[len(res.Scalar)-1])
		case promql.TypeString:
			out["result"] = []any{float64(now.UnixMilli()) / 1000, res.String}
		default:
			items := []map[string]any{}
			for _, s := range res.Series {
				it := map[string]any{"metric": s.Labels.Map()}
				if res.Type == promql.TypeVector {
					it["value"] = sampleJSON(s.Samples[len(s.Samples)-1])
				} else {
					vals := make([][]any, len(s.Samples))
					for i, p := range s.Samples {
						vals[i] = sampleJSON(p)
					}
					it["values"] = vals
				}
				items = append(items, it)
			}
			out["result"] = items
		}
		promOK(w, out)
	}
}

// promExemplars is Prometheus' query_exemplars: the exemplars of the
// query's series selectors between start and end (default: the last hour).
func (m *Module) promExemplars(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	release, err := m.limiter.acquire(user(r).ID)
	if err != nil {
		promErr(w, 429, "too_many_requests", err)
		return
	}
	defer release()
	now := time.Now()
	start, err1 := promTime(r.Form.Get("start"), now.Add(-time.Hour))
	end, err2 := promTime(r.Form.Get("end"), now)
	if err := errors.Join(err1, err2); err != nil || end.Before(start) {
		promErr(w, 400, "bad_data", fmt.Errorf("invalid start or end"))
		return
	}
	scope, err := query.ScopeFor(r, m.DB, false)
	if err != nil {
		promErr(w, 500, "internal", err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(m.Current().Budgets.TimeoutSeconds)*time.Second)
	defer cancel()
	list, err := m.Engine.Exemplars(ctx, r.Form.Get("query"), scope, start, end)
	if err != nil {
		promErr(w, 400, "bad_data", err)
		return
	}
	out := []map[string]any{}
	for _, s := range list {
		ex := make([]map[string]any, len(s.Exemplars))
		for i, e := range s.Exemplars {
			ex[i] = map[string]any{"labels": e.Labels.Map(), "value": strconv.FormatFloat(e.V, 'f', -1, 64), "timestamp": float64(e.T) / 1000}
		}
		out = append(out, map[string]any{"seriesLabels": s.Labels.Map(), "exemplars": ex})
	}
	promOK(w, out)
}

func (m *Module) seriesFor(r *http.Request) ([]model.Labels, error) {
	_ = r.ParseForm()
	scope, err := query.ScopeFor(r, m.DB, false)
	if err != nil {
		return nil, err
	}
	matches := r.Form["match[]"]
	if len(matches) == 0 {
		matches = []string{`{__name__=~".+"}`}
	}
	since := time.Now().Add(-6 * time.Hour)
	if t, err := promTime(r.Form.Get("start"), since); err == nil {
		since = t
	}
	var out []model.Labels
	seen := map[string]bool{}
	for _, mt := range matches {
		e, err := promql.Parse(mt)
		if err != nil {
			return nil, err
		}
		vs, ok := e.(*promql.VectorSelector)
		if !ok {
			return nil, errors.New("match[] must be series selectors")
		}
		ms := append(vs.Matchers, scope.Matchers()...)
		rows, err := m.Store.FindSeries(r.Context(), ms, since)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if k := row.Labels.Key(); !seen[k] {
				seen[k] = true
				out = append(out, row.Labels)
			}
		}
	}
	return out, nil
}

func (m *Module) promSeries(w http.ResponseWriter, r *http.Request) {
	ls, err := m.seriesFor(r)
	if err != nil {
		promErr(w, 400, "bad_data", err)
		return
	}
	out := make([]map[string]string, len(ls))
	for i, l := range ls {
		out[i] = l.Map()
	}
	promOK(w, out)
}

func (m *Module) promLabels(w http.ResponseWriter, r *http.Request) {
	ls, err := m.seriesFor(r)
	if err != nil {
		promErr(w, 400, "bad_data", err)
		return
	}
	set := map[string]bool{}
	for _, l := range ls {
		for _, x := range l {
			set[x.Name] = true
		}
	}
	promOK(w, sortedSet(set))
}

func (m *Module) promLabelValues(w http.ResponseWriter, r *http.Request) {
	ls, err := m.seriesFor(r)
	if err != nil {
		promErr(w, 400, "bad_data", err)
		return
	}
	name := r.PathValue("name")
	set := map[string]bool{}
	for _, l := range ls {
		if v := l.Get(name); v != "" {
			set[v] = true
		}
	}
	promOK(w, sortedSet(set))
}

func sortedSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func lokiTime(s string, def time.Time) time.Time {
	if s == "" {
		return def
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1e15 {
			return time.Unix(0, n)
		}
		return time.Unix(n, 0)
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	return def
}

func (m *Module) lokiQuery(isRange bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		now := time.Now()
		end := lokiTime(q.Get("end"), now)
		if !isRange {
			end = lokiTime(q.Get("time"), now)
		}
		start := lokiTime(q.Get("start"), end.Add(-time.Hour))
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		step, _ := promStep(q.Get("step"))
		if step <= 0 {
			step = end.Sub(start) / 300
			if step < time.Second {
				step = time.Second
			}
		}
		scope, err := query.ScopeFor(r, m.DB, true)
		if err != nil {
			promErr(w, 500, "internal", err)
			return
		}
		parsed, err := logql.Parse(q.Get("query"))
		if err != nil {
			promErr(w, 400, "bad_data", err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if parsed.IsMetric() {
			frames, err := m.Engine.RunLogQL(ctx, "A", scope, q.Get("query"), "", start, end, step, limit, false)
			if err != nil {
				promErr(w, 400, "bad_data", err)
				return
			}
			var items []map[string]any
			for _, f := range frames {
				if len(f.Fields) < 2 {
					continue
				}
				vals := [][]any{}
				for i := range f.Fields[0].Values {
					t, _ := f.Fields[0].Values[i].(int64)
					v, ok := f.Fields[1].Values[i].(float64)
					if ok {
						vals = append(vals, []any{float64(t) / 1000, strconv.FormatFloat(v, 'f', -1, 64)})
					}
				}
				items = append(items, map[string]any{"metric": f.Fields[1].Labels, "values": vals})
			}
			promOK(w, map[string]any{"resultType": "matrix", "result": items})
			return
		}
		page, err := m.Engine.SelectLogs(ctx, scope, parsed.Log, query.LogQuery{From: start, To: end, Limit: limit, Forward: q.Get("direction") == "forward"})
		if err != nil {
			promErr(w, 400, "bad_data", err)
			return
		}
		streams := map[string]*struct {
			Stream map[string]string `json:"stream"`
			Values [][2]string       `json:"values"`
		}{}
		var order []string
		for _, l := range page.Lines {
			k := l.Labels.Key()
			s := streams[k]
			if s == nil {
				s = &struct {
					Stream map[string]string `json:"stream"`
					Values [][2]string       `json:"values"`
				}{Stream: l.Labels.Map()}
				streams[k] = s
				order = append(order, k)
			}
			s.Values = append(s.Values, [2]string{strconv.FormatInt(l.T, 10), l.Body})
		}
		var out []any
		for _, k := range order {
			out = append(out, streams[k])
		}
		promOK(w, map[string]any{"resultType": "streams", "result": out})
	}
}

func (m *Module) lokiLabels(w http.ResponseWriter, r *http.Request) {
	scope, err := query.ScopeFor(r, m.DB, true)
	if err != nil {
		promErr(w, 500, "internal", err)
		return
	}
	vals, err := m.Store.LogLabels(r.Context(), scope.Matchers(), r.PathValue("name"))
	if err != nil {
		promErr(w, 400, "bad_data", err)
		return
	}
	if vals == nil {
		vals = []string{}
	}
	promOK(w, vals)
}

// ---- Built-in inventory and events sources ----

// inventoryPaths map entity names to API list endpoints.
var inventoryPaths = map[string]string{
	"servers":         "/api/environments",
	"alerts":          "/api/alerts?state=open",
	"monitors":        "/api/uptime/monitors",
	"stacks":          "/api/stacks",
	"jobs":            "/api/jobs",
	"agents":          "/api/agents",
	"images":          "/api/image-updates",
	"vulnerabilities": "/api/vulnerabilities/findings",
	"inventory":       "/api/inventory/graph",
	"incidents":       "/api/incidents?state=all",
}

// InventoryEntities lists what the inventory source offers.
func InventoryEntities() []string {
	out := make([]string, 0, len(inventoryPaths))
	for k := range inventoryPaths {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// inventorySource reads WeManageIt's own lists as the viewer, in process,
// through the full authorization chain (like dashboard widgets).
type inventorySource struct {
	m *Module
	r *http.Request
}

func (s inventorySource) get(ctx context.Context, path string) (any, error) {
	if s.m.API == nil {
		return nil, errors.New("the inventory source is not available")
	}
	if !strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/api/observe/") || strings.HasPrefix(path, "/api/auth") ||
		strings.HasPrefix(path, "/api/users") || strings.HasPrefix(path, "/api/me/") || strings.Contains(path, "..") {
		return nil, errors.New("that path cannot be read by the inventory source")
	}
	u, err := url.Parse(path)
	if err != nil {
		return nil, err
	}
	req := s.r.Clone(ctx)
	req.Method, req.URL, req.RequestURI, req.Body, req.ContentLength = "GET", u, "", http.NoBody, 0
	req.Header.Del("Content-Type")
	rec := &capture{header: http.Header{}, status: 200}
	s.m.API.ServeHTTP(rec, req)
	if rec.status == 403 {
		return nil, errForbidden
	}
	if rec.status >= 300 {
		return nil, fmt.Errorf("%s answered %d", u.Path, rec.status)
	}
	var v any
	if err := json.Unmarshal(rec.body.Bytes(), &v); err != nil {
		return nil, err
	}
	return v, nil
}

type capture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capture) Header() http.Header  { return c.header }
func (c *capture) WriteHeader(code int) { c.status = code }
func (c *capture) Write(b []byte) (int, error) {
	if c.body.Len() > 32<<20 {
		return 0, errors.New("response too large")
	}
	return c.body.Write(b)
}

func (s inventorySource) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var out []model.Frame
	for _, q := range req.Queries {
		var t struct {
			Entity string `json:"entity"`
			Path   string `json:"path"`
			Root   string `json:"root"` // field holding the list, when wrapped
		}
		_ = q.Decode(&t)
		path := t.Path
		if t.Entity != "" {
			p, ok := inventoryPaths[t.Entity]
			if !ok {
				return nil, fmt.Errorf("unknown inventory entity %q", t.Entity)
			}
			if !s.m.serves(inventoryModules[t.Entity]) {
				return nil, inventoryNotIncluded(t.Entity)
			}
			path = p
		}
		v, err := s.get(ctx, path)
		if err != nil {
			return nil, err
		}
		if t.Entity == "inventory" {
			out = append(out, graphFrames(q.RefID, v)...)
			continue
		}
		if t.Root != "" {
			if mm, ok := v.(map[string]any); ok {
				v = mm[t.Root]
			}
		}
		out = append(out, tableOf(q.RefID, v))
	}
	return out, nil
}

// tableOf turns a JSON list of objects into a table frame (scalar fields
// as columns, nested values as JSON).
func tableOf(refID string, v any) model.Frame {
	list, ok := v.([]any)
	if !ok {
		if mm, ok2 := v.(map[string]any); ok2 {
			for _, k := range []string{"items", "results", "data", "list"} {
				if l, ok3 := mm[k].([]any); ok3 {
					list = l
					break
				}
			}
			if list == nil {
				list = []any{mm}
			}
		}
	}
	colSet := map[string]bool{}
	var cols []string
	for _, it := range list {
		if mm, ok := it.(map[string]any); ok {
			keys := make([]string, 0, len(mm))
			for k := range mm {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if !colSet[k] {
					colSet[k] = true
					cols = append(cols, k)
				}
			}
		}
	}
	types := make([]model.FieldType, len(cols))
	for i, c := range cols {
		types[i] = model.FieldOther
		for _, it := range list {
			if mm, ok := it.(map[string]any); ok && mm[c] != nil {
				switch mm[c].(type) {
				case string:
					types[i] = model.FieldString
				case float64:
					types[i] = model.FieldNumber
				case bool:
					types[i] = model.FieldBoolean
				}
				break
			}
		}
	}
	var rows [][]any
	for _, it := range list {
		mm, _ := it.(map[string]any)
		row := make([]any, len(cols))
		for i, c := range cols {
			row[i] = mm[c]
		}
		rows = append(rows, row)
	}
	return model.TableFrame(refID, cols, types, rows)
}

func (s inventorySource) Metadata(context.Context, sources.MetaRequest) ([]string, error) {
	return s.m.inventoryEntities(), nil
}

func (inventorySource) Health(context.Context) error { return nil }

// eventsSource provides annotations: native ones, open and resolved
// alerts, and finished jobs, read as the viewer.
type eventsSource struct {
	m *Module
	r *http.Request
}

func (s eventsSource) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var out []model.Frame
	for _, q := range req.Queries {
		var t struct {
			Type string   `json:"type"` // native, alerts, jobs, deploys, incidents, changes
			Tags []string `json:"tags"`
			eventFilter
		}
		_ = q.Decode(&t)
		s.resolve(ctx, &t.eventFilter)
		var rows [][]any
		switch t.Type {
		case "", "native":
			list, err := s.m.annotationsIn(ctx, req.From.UnixMilli(), req.To.UnixMilli(), "", t.Tags, req.Scope)
			if err != nil {
				return nil, err
			}
			for _, a := range list {
				if t.Environment != "" && a.EnvironmentID != t.Environment {
					continue
				}
				rows = append(rows, []any{a.Time, a.TimeEnd, "", a.Text, strings.Join(a.Tags, ",")})
			}
		case "alerts", "jobs", "deploys", "incidents":
			var list []any
			if t.Type == "jobs" || t.Type == "deploys" {
				var err error
				if list, err = s.jobsIn(ctx, req.From, req.To, t.jobResource(t.Type)); err != nil {
					return nil, err
				}
			} else {
				path := map[string]string{"alerts": "/api/alerts?limit=500",
					"incidents": fmt.Sprintf("/api/incidents?from=%d&to=%d&state=all", req.From.UnixMilli(), req.To.UnixMilli())}[t.Type]
				v, err := inventorySource{s.m, s.r}.get(ctx, path)
				if err != nil {
					return nil, err
				}
				list, _ = v.([]any)
			}
			for _, it := range list {
				mm, _ := it.(map[string]any)
				switch t.Type {
				case "deploys":
					kind, _ := mm["kind"].(string)
					if !deployKind(kind) || !t.jobMatches(mm) {
						continue
					}
				case "jobs":
					if !t.jobMatches(mm) {
						continue
					}
				case "alerts":
					if !t.alertMatches(mm) {
						continue
					}
				}
				start := tsOf(mm, "startedAt", "createdAt", "started_at", "triggeredAt")
				if start == 0 || start < req.From.UnixMilli() || start > req.To.UnixMilli() {
					continue
				}
				end := tsOf(mm, "resolvedAt", "finishedAt", "resolved_at")
				title, _ := mm["message"].(string)
				if title == "" {
					title, _ = mm["title"].(string)
				}
				if title == "" {
					title, _ = mm["label"].(string)
				}
				if title == "" {
					title, _ = mm["kind"].(string)
				}
				var endv any
				if end > 0 {
					endv = end
				}
				rows = append(rows, []any{start, endv, title, fmt.Sprint(mm["state"]), t.Type})
			}
		case "changes":
			var err error
			if rows, err = s.changesIn(ctx, req.From, req.To, t.eventFilter); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unknown event type %q", t.Type)
		}
		f := model.TableFrame(q.RefID, []string{"time", "timeEnd", "title", "text", "tags"},
			[]model.FieldType{model.FieldTime, model.FieldTime, model.FieldString, model.FieldString, model.FieldString}, rows)
		out = append(out, f)
	}
	return out, nil
}

func tsOf(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return t.UnixMilli()
			}
		}
	}
	return 0
}

func (eventsSource) Metadata(context.Context, sources.MetaRequest) ([]string, error) {
	return []string{"native", "alerts", "jobs", "deploys", "incidents", "changes"}, nil
}

func (eventsSource) Health(context.Context) error { return nil }

// Annotation is a native annotation.
type Annotation struct {
	ID            int64    `json:"id"`
	DashboardID   string   `json:"dashboardId"`
	PanelID       string   `json:"panelId"`
	Time          int64    `json:"time"`
	TimeEnd       *int64   `json:"timeEnd"`
	Tags          []string `json:"tags"`
	Text          string   `json:"text"`
	EnvironmentID string   `json:"environmentId"`
	CreatedBy     string   `json:"createdBy"`
}

// AnnotationFilter narrows an annotation read the way Grafana's API does:
// tags must all match unless MatchAny, an optional panel, and a limit.
type AnnotationFilter struct {
	Tags     []string
	MatchAny bool
	PanelID  string
	Limit    int
}

// annotationsIn reads native annotations in a range, scoped. A region
// (time to timeEnd) is returned when any part of it overlaps the range.
func (m *Module) annotationsIn(ctx context.Context, from, to int64, dashboard string, tags []string, scope promql.Scope) ([]Annotation, error) {
	return m.annotationsFiltered(ctx, from, to, dashboard, AnnotationFilter{Tags: tags, MatchAny: true}, scope)
}

func (m *Module) annotationsFiltered(ctx context.Context, from, to int64, dashboard string, f AnnotationFilter, scope promql.Scope) ([]Annotation, error) {
	if f.Limit <= 0 || f.Limit > 2000 {
		f.Limit = 2000
	}
	if f.Tags == nil {
		f.Tags = []string{}
	}
	envs := scope.Environments
	if envs == nil {
		envs = []string{}
	}
	// The viewer's environments are checked in the query, before the limit.
	rows, err := m.DB.Query(ctx, `SELECT id, coalesce(dashboard_id::text,''), panel_id, time_ms, time_end_ms, tags, text, coalesce(environment_id::text,''), created_by
		FROM obs_annotations WHERE time_ms <= $2 AND coalesce(time_end_ms, time_ms) >= $1 AND ($3='' OR dashboard_id::text=$3 OR dashboard_id IS NULL)
		AND (cardinality($4::text[])=0 OR (CASE WHEN $5 THEN tags && $4 ELSE tags @> $4 END))
		AND ($6='' OR panel_id=$6 OR panel_id='' OR panel_id IS NULL)
		AND ($7 OR environment_id IS NULL OR environment_id::text = ANY($8::text[]))
		ORDER BY time_ms DESC LIMIT $9`, from, to, dashboard, f.Tags, f.MatchAny, f.PanelID, scope.All, envs, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Annotation
	for rows.Next() {
		var a Annotation
		if err := rows.Scan(&a.ID, &a.DashboardID, &a.PanelID, &a.Time, &a.TimeEnd, &a.Tags, &a.Text, &a.EnvironmentID, &a.CreatedBy); err != nil {
			return nil, err
		}
		if a.EnvironmentID != "" && !scope.All && !contains(scope.Environments, a.EnvironmentID) {
			continue
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func scopeOf(ctx context.Context, m *Module, reach platform.Reach, u platform.User) (promql.Scope, error) {
	return query.ScopeOf(ctx, m.DB, reach, u)
}

// graphFrames turns the service map's {nodes, edges} into node graph frames.
func graphFrames(refID string, v any) []model.Frame {
	mm, _ := v.(map[string]any)
	str := func(x map[string]any, k string) string { s, _ := x[k].(string); return s }
	var nrows, erows [][]any
	nodes, _ := mm["nodes"].([]any)
	for _, n := range nodes {
		x, _ := n.(map[string]any)
		nrows = append(nrows, []any{str(x, "id"), str(x, "name"), str(x, "kind"), str(x, "health")})
	}
	edges, _ := mm["edges"].([]any)
	for _, e := range edges {
		x, _ := e.(map[string]any)
		erows = append(erows, []any{str(x, "id"), str(x, "from"), str(x, "to"), str(x, "type"), str(x, "label")})
	}
	nf := model.TableFrame(refID, []string{"id", "title", "subtitle", "detail__health"}, []model.FieldType{model.FieldString, model.FieldString, model.FieldString, model.FieldString}, nrows)
	nf.Name, nf.Meta.Type, nf.Meta.PreferredVisual = "nodes", "node-graph-nodes", "nodeGraph"
	ef := model.TableFrame(refID, []string{"id", "source", "target", "mainstat", "detail__label"}, []model.FieldType{model.FieldString, model.FieldString, model.FieldString, model.FieldString, model.FieldString}, erows)
	ef.Name, ef.Meta.Type, ef.Meta.PreferredVisual = "edges", "node-graph-edges", "nodeGraph"
	return []model.Frame{nf, ef}
}
