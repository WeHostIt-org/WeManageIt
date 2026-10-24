package observability

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

const enginePurpose = "observability.engine"

// engineClient talks to an optional engine through the guard.
type engineClient struct {
	base   string
	token  string
	client *http.Client
}

func (m *Module) engine(b Backend, signal string) *engineClient {
	if b.URL == "" {
		return nil
	}
	token := ""
	if b.HasToken {
		var sealed string
		if m.DB.QueryRow(context.Background(), `SELECT coalesce(value->'engineTokens'->>$1,'') FROM obs_settings`, signal).Scan(&sealed) == nil && sealed != "" {
			token, _, _ = m.Vault.OpenFor(enginePurpose, signal, sealed)
		}
	}
	return &engineClient{base: strings.TrimRight(b.URL, "/"), token: token, client: guard.Client(guard.Options{AllowPrivate: b.AllowPrivate, Timeout: 60 * time.Second})}
}

func (c *engineClient) do(ctx context.Context, method, path string, q url.Values, body io.Reader, ctype string) ([]byte, error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, errors.New(guard.Scrub(err.Error()))
	}
	defer resp.Body.Close()
	b, err := guard.ReadLimited(resp.Body, 64<<20)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		msg := string(b)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("%s answered %d: %s", path, resp.StatusCode, guard.Scrub(msg))
	}
	return b, nil
}

// vmBackend stores and queries metrics in VictoriaMetrics.
type vmBackend struct{ c *engineClient }

func matchersString(ms []*promql.Matcher) string {
	parts := make([]string, len(ms))
	for i, m := range ms {
		parts[i] = m.String()
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func (v vmBackend) Write(ctx context.Context, ss []model.Series) error {
	body, err := ingest.EncodeRemoteWrite(ingest.Batch{Series: ss})
	if err != nil {
		return err
	}
	_, err = v.c.do(ctx, "POST", "/api/v1/write", nil, bytes.NewReader(body), "application/x-protobuf")
	return err
}

func (v vmBackend) Select(ctx context.Context, mint, maxt int64, ms []*promql.Matcher) ([]model.Series, error) {
	q := url.Values{"match[]": {matchersString(ms)}, "start": {strconv.FormatInt(mint/1000, 10)}, "end": {strconv.FormatInt(maxt/1000+1, 10)}}
	b, err := v.c.do(ctx, "GET", "/api/v1/export", q, nil, "")
	if err != nil {
		return nil, err
	}
	var out []model.Series
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var line struct {
			Metric     map[string]string `json:"metric"`
			Values     []float64         `json:"values"`
			Timestamps []int64           `json:"timestamps"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		s := model.Series{Labels: model.FromMap(line.Metric)}
		for i := range line.Values {
			if i < len(line.Timestamps) && line.Timestamps[i] >= mint && line.Timestamps[i] <= maxt {
				s.Samples = append(s.Samples, model.Sample{T: line.Timestamps[i], V: line.Values[i]})
			}
		}
		if len(s.Samples) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

func (v vmBackend) Query(ctx context.Context, expr string, start, end time.Time, step time.Duration, extra []string) (*promql.Result, error) {
	q := url.Values{"query": {expr}}
	for _, f := range extra {
		q.Add("extra_filters[]", f)
	}
	path := "/api/v1/query"
	if step > 0 && end.After(start) {
		path = "/api/v1/query_range"
		q.Set("start", strconv.FormatFloat(float64(start.UnixMilli())/1000, 'f', 3, 64))
		q.Set("end", strconv.FormatFloat(float64(end.UnixMilli())/1000, 'f', 3, 64))
		q.Set("step", strconv.FormatFloat(step.Seconds(), 'f', 3, 64))
	} else {
		q.Set("time", strconv.FormatFloat(float64(end.UnixMilli())/1000, 'f', 3, 64))
	}
	b, err := v.c.do(ctx, "POST", path, nil, strings.NewReader(q.Encode()), "application/x-www-form-urlencoded")
	if err != nil {
		return nil, err
	}
	return parsePromResponse(b)
}

func parsePromResponse(b []byte) (*promql.Result, error) {
	var resp struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			ResultType string          `json:"resultType"`
			Result     json.RawMessage `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		return nil, err
	}
	if resp.Status != "success" {
		return nil, errors.New(resp.Error)
	}
	val := func(x []any) (model.Sample, bool) {
		if len(x) != 2 {
			return model.Sample{}, false
		}
		ts, _ := x[0].(float64)
		s, _ := x[1].(string)
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			f = math.NaN()
		}
		return model.Sample{T: int64(math.Round(ts * 1000)), V: f}, true
	}
	res := &promql.Result{}
	switch resp.Data.ResultType {
	case "matrix", "vector":
		var items []struct {
			Metric map[string]string `json:"metric"`
			Values [][]any           `json:"values"`
			Value  []any             `json:"value"`
		}
		if err := json.Unmarshal(resp.Data.Result, &items); err != nil {
			return nil, err
		}
		res.Type = promql.TypeMatrix
		if resp.Data.ResultType == "vector" {
			res.Type = promql.TypeVector
		}
		for _, it := range items {
			s := model.Series{Labels: model.FromMap(it.Metric)}
			if it.Value != nil {
				if p, ok := val(it.Value); ok {
					s.Samples = append(s.Samples, p)
				}
			}
			for _, x := range it.Values {
				if p, ok := val(x); ok {
					s.Samples = append(s.Samples, p)
				}
			}
			res.Series = append(res.Series, s)
		}
	case "scalar":
		var x []any
		_ = json.Unmarshal(resp.Data.Result, &x)
		if p, ok := val(x); ok {
			res.Type, res.Scalar = promql.TypeScalar, []model.Sample{p}
		}
	}
	return res, nil
}

// vlBackend stores logs in VictoriaLogs and reads raw lines from it; the
// LogQL pipeline still runs in Core, so queries mean the same thing.
type vlBackend struct{ c *engineClient }

func (v vlBackend) Write(ctx context.Context, lines []model.LogLine) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	fields := map[string]bool{}
	for _, l := range lines {
		rec := map[string]any{"_msg": l.Body, "_time": time.Unix(0, l.T).UTC().Format(time.RFC3339Nano), "level": l.Severity}
		for _, lb := range l.Labels {
			rec[lb.Name] = lb.Value
			fields[lb.Name] = true
		}
		for k, a := range l.Attrs {
			if _, clash := rec[k]; !clash {
				rec["attr."+k] = a
			}
		}
		if l.TraceID != "" {
			rec["trace_id"], rec["span_id"] = l.TraceID, l.SpanID
		}
		if err := enc.Encode(rec); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(fields))
	for k := range fields {
		names = append(names, k)
	}
	sort.Strings(names)
	q := url.Values{"_stream_fields": {strings.Join(names, ",")}, "_msg_field": {"_msg"}, "_time_field": {"_time"}}
	_, err := v.c.do(ctx, "POST", "/insert/jsonline", q, &buf, "application/stream+json")
	return err
}

func logsqlString(s string) string { return strconv.Quote(s) }

// Logs implements logql.Store over VictoriaLogs' LogsQL.
func (v vlBackend) Logs(ctx context.Context, req logql.Request) (logql.Page, error) {
	var parts []string
	var stream []string
	for _, m := range req.Matchers {
		switch m.Type {
		case promql.MatchEqual:
			stream = append(stream, m.Name+"="+logsqlString(m.Value))
		case promql.MatchNotEqual:
			stream = append(stream, m.Name+"!="+logsqlString(m.Value))
		case promql.MatchRegexp:
			stream = append(stream, m.Name+"=~"+logsqlString(m.Value))
		case promql.MatchNotRegexp:
			stream = append(stream, m.Name+"!~"+logsqlString(m.Value))
		}
	}
	if len(stream) > 0 {
		parts = append(parts, "{"+strings.Join(stream, ",")+"}")
	}
	to := req.To
	from := req.From
	if req.Cursor != "" {
		if ts, err := strconv.ParseInt(req.Cursor, 10, 64); err == nil {
			if req.Forward {
				from = ts + 1
			} else {
				to = ts - 1
			}
		}
	}
	parts = append(parts, fmt.Sprintf("_time:[%s, %s]", time.Unix(0, from).UTC().Format(time.RFC3339Nano), time.Unix(0, to).UTC().Format(time.RFC3339Nano)))
	for _, f := range req.Filters {
		var alts []string
		for _, val := range f.Values {
			alts = append(alts, "i("+logsqlString(val)+")")
		}
		clause := "(" + strings.Join(alts, " OR ") + ")"
		if f.Op == "!=" {
			clause = "NOT " + clause
		}
		if f.Op == "|=" || f.Op == "!=" {
			parts = append(parts, clause)
		}
	}
	order := "desc"
	if req.Forward {
		order = "asc"
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 1000
	}
	q := strings.Join(parts, " ") + fmt.Sprintf(" | sort by (_time) %s | limit %d", order, limit+1)
	b, err := v.c.do(ctx, "POST", "/select/logsql/query", nil, strings.NewReader(url.Values{"query": {q}}.Encode()), "application/x-www-form-urlencoded")
	if err != nil {
		return logql.Page{}, err
	}
	var page logql.Page
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var rec map[string]string
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			continue
		}
		page.Scanned++
		t, err := time.Parse(time.RFC3339Nano, rec["_time"])
		if err != nil {
			continue
		}
		if len(page.Lines) == limit {
			page.Cursor = strconv.FormatInt(page.Lines[len(page.Lines)-1].T, 10)
			break
		}
		l := model.LogLine{T: t.UnixNano(), Body: rec["_msg"], Severity: rec["level"], TraceID: rec["trace_id"], SpanID: rec["span_id"]}
		labels := map[string]string{}
		for k, val := range rec {
			switch {
			case k == "_msg" || k == "_time" || k == "_stream" || k == "_stream_id" || k == "level" || k == "trace_id" || k == "span_id":
			case strings.HasPrefix(k, "attr."):
				if l.Attrs == nil {
					l.Attrs = map[string]string{}
				}
				l.Attrs[strings.TrimPrefix(k, "attr.")] = val
			default:
				labels[k] = val
			}
		}
		l.Labels = model.FromMap(labels)
		page.Bytes += int64(len(l.Body))
		page.Lines = append(page.Lines, l)
		page.After = append(page.After, strconv.FormatInt(l.T, 10))
	}
	return page, nil
}

// spanBackend sends spans over OTLP/HTTP JSON to Jaeger v2 or VictoriaTraces.
type spanBackend struct {
	c    *engineClient
	kind string
}

func (s spanBackend) Write(ctx context.Context, spans []model.Span) error {
	body := encodeOTLPTraces(spans)
	path := "/v1/traces"
	if s.kind == "victoriatraces" {
		path = "/insert/opentelemetry/v1/traces"
	}
	_, err := s.c.do(ctx, "POST", path, nil, bytes.NewReader(body), "application/json")
	return err
}

// encodeOTLPTraces writes spans as OTLP JSON, one resource per service and
// scope labels as resource attributes.
func encodeOTLPTraces(spans []model.Span) []byte {
	type kv struct {
		Key   string         `json:"key"`
		Value map[string]any `json:"value"`
	}
	attrs := func(m map[string]string) []kv {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]kv, 0, len(keys))
		for _, k := range keys {
			out = append(out, kv{k, map[string]any{"stringValue": m[k]}})
		}
		return out
	}
	byRes := map[string][]map[string]any{}
	resAttrs := map[string]map[string]string{}
	for _, sp := range spans {
		res := map[string]string{"service.name": sp.Service}
		for k, v := range sp.Resource {
			res[k] = v
		}
		for _, l := range sp.Labels {
			res[l.Name] = l.Value
		}
		key := fmt.Sprint(attrs(res))
		resAttrs[key] = res
		var events []map[string]any
		for _, e := range sp.Events {
			events = append(events, map[string]any{"timeUnixNano": strconv.FormatInt(e.T, 10), "name": e.Name, "attributes": attrs(e.Attrs)})
		}
		byRes[key] = append(byRes[key], map[string]any{
			"traceId": sp.TraceID, "spanId": sp.SpanID, "parentSpanId": sp.ParentSpanID, "name": sp.Name, "kind": sp.Kind,
			"startTimeUnixNano": strconv.FormatInt(sp.Start, 10), "endTimeUnixNano": strconv.FormatInt(sp.Start+sp.Duration, 10),
			"attributes": attrs(sp.Attrs), "events": events, "status": map[string]any{"code": sp.Status, "message": sp.StatusText},
		})
	}
	var rs []map[string]any
	for key, ss := range byRes {
		rs = append(rs, map[string]any{"resource": map[string]any{"attributes": attrs(resAttrs[key])},
			"scopeSpans": []map[string]any{{"scope": map[string]any{"name": "wemanageit"}, "spans": ss}}})
	}
	b, _ := json.Marshal(map[string]any{"resourceSpans": rs})
	return b
}

// backendWriter routes each signal to its configured store.
type routedWriter struct {
	m       *Module
	metrics *vmBackend
	logs    *vlBackend
	spans   *spanBackend
	dual    map[string]bool // also write to Postgres while migrating
}

func (w routedWriter) Write(ctx context.Context, from ingest.Sender, b ingest.Batch) error {
	pg := ingest.Batch{Metadata: b.Metadata}
	var errs []error
	if w.metrics != nil && len(b.Series) > 0 {
		if err := w.metrics.Write(ctx, b.Series); err != nil {
			errs = append(errs, err)
		}
		if w.dual["metrics"] {
			pg.Series, pg.Exemplars = b.Series, b.Exemplars
		}
	} else {
		pg.Series, pg.Exemplars = b.Series, b.Exemplars
	}
	if w.logs != nil && len(b.Logs) > 0 {
		if err := w.logs.Write(ctx, b.Logs); err != nil {
			errs = append(errs, err)
		} else {
			w.m.Engine.Publish(b.Logs)
		}
		if w.dual["logs"] {
			pg.Logs = b.Logs
		}
	} else {
		pg.Logs = b.Logs
	}
	if w.spans != nil && len(b.Spans) > 0 {
		if err := w.spans.Write(ctx, b.Spans); err != nil {
			errs = append(errs, err)
		}
		if w.dual["traces"] {
			pg.Spans = b.Spans
		}
	} else {
		pg.Spans = b.Spans
	}
	if err := w.m.Store.Write(ctx, from, pg); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (m *Module) applyBackends(b Backends) {
	var vm *vmBackend
	var vl *vlBackend
	var sp *spanBackend
	dual := map[string]bool{}
	if b.Metrics.Kind == "victoriametrics" {
		if c := m.engine(b.Metrics, "metrics"); c != nil {
			vm = &vmBackend{c}
			dual["metrics"] = b.Metrics.Migration == "copying"
		}
	}
	if b.Logs.Kind == "victorialogs" {
		if c := m.engine(b.Logs, "logs"); c != nil {
			vl = &vlBackend{c}
			dual["logs"] = b.Logs.Migration == "copying"
		}
	}
	if (b.Traces.Kind == "jaeger") || (b.Traces.Kind == "victoriatraces" && b.Traces.Experimental) {
		if c := m.engine(b.Traces, "traces"); c != nil {
			sp = &spanBackend{c, b.Traces.Kind}
			dual["traces"] = true // trace search stays on Postgres for its retention
		}
	}
	m.mu.Lock()
	m.writer = routedWriter{m: m, metrics: vm, logs: vl, spans: sp, dual: dual}
	m.mu.Unlock()
	// Reads switch once a migration is verified (or for a fresh engine).
	var mb query.MetricsBackend
	if vm != nil && b.Metrics.Migration != "copying" {
		mb = *vm
	}
	var lb query.LogsBackend
	if vl != nil && b.Logs.Migration != "copying" {
		lb = *vl
	}
	m.Engine.SetBackends(mb, lb)
}

func (m *Module) backendWriter() ingest.Writer {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writer.m == nil {
		return m.Store
	}
	return m.writer
}
