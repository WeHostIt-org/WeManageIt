package elasticsearch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

// readNDJSON decodes an _msearch body into its lines.
func readNDJSON(t *testing.T, b []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("line %q is not JSON: %v", sc.Text(), err)
		}
		out = append(out, m)
	}
	if !bytes.HasSuffix(b, []byte("\n")) {
		t.Fatal("an _msearch body must end with a newline")
	}
	return out
}

type recorder struct {
	path, method, auth, contentType string
	lines                           []map[string]any
}

func server(t *testing.T, rec *recorder, response string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec.path, rec.method, rec.auth, rec.contentType = r.URL.Path, r.Method, r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		if r.Method == http.MethodPost {
			rec.lines = readNDJSON(t, b)
		}
		_, _ = w.Write([]byte(response))
	}))
}

func dig(t *testing.T, v any, path ...string) any {
	t.Helper()
	for _, p := range path {
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("no %q in %v", p, v)
		}
		v = m[p]
	}
	return v
}

const histogramResponse = `{"took":12,"responses":[{"took":11,"timed_out":false,"hits":{"total":{"value":40,"relation":"eq"},"hits":[]},
"aggregations":{"3":{"doc_count_error_upper_bound":0,"sum_other_doc_count":0,"buckets":[
 {"key":"web-1","doc_count":25,"2":{"buckets":[
   {"key_as_string":"1759316400000","key":1759316400000,"doc_count":10,"1":{"values":{"95.0":120.5,"99.0":180}},"4":{"value":42.5}},
   {"key_as_string":"1759316460000","key":1759316460000,"doc_count":15,"1":{"values":{"95.0":130,"99.0":null}},"4":{"value":null}}]}},
 {"key":"web-2","doc_count":15,"2":{"buckets":[
   {"key_as_string":"1759316400000","key":1759316400000,"doc_count":7,"1":{"values":{"95.0":99,"99.0":101}},"4":{"value":12}}]}}
]}},"status":200}]}`

func TestMetricsHistogramTermsPercentiles(t *testing.T) {
	var rec recorder
	srv := server(t, &rec, histogramResponse)
	defer srv.Close()
	cfg := sourcetest.Config("elasticsearch", srv.URL+"/es", map[string]any{"index": "logs-*,metrics-a", "timeField": "ts", "maxConcurrentShardRequests": 3.0},
		map[string]string{"apiKey": "c2VjcmV0a2V5"})
	s := sourcetest.Open(t, cfg)
	target := map[string]any{
		"query": `status:500 AND host:"web-*"`,
		"metrics": []any{
			map[string]any{"id": "1", "type": "percentiles", "field": "latency", "settings": map[string]any{"percents": []any{"95", "99"}}},
			map[string]any{"id": "4", "type": "avg", "field": "cpu"},
			map[string]any{"id": "5", "type": "count"},
		},
		"bucketAggs": []any{
			map[string]any{"id": "3", "type": "terms", "field": "host", "settings": map[string]any{"size": "5", "order": "desc", "orderBy": "4"}},
			map[string]any{"id": "2", "type": "date_histogram", "field": "ts", "settings": map[string]any{"interval": "auto", "min_doc_count": "0"}},
		},
	}
	req := sourcetest.Request(sourcetest.Query("A", target))
	req.AdHoc = []sources.AdHocFilter{{Key: "env", Operator: "=", Value: "prod"}, {Key: "dc", Operator: "!~", Value: "eu-.*"}, {Key: "bytes", Operator: ">", Value: "10"}}
	frames, err := s.Query(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if rec.method != http.MethodPost || rec.path != "/es/logs-*,metrics-a/_msearch" {
		t.Fatalf("bad request %s %s", rec.method, rec.path)
	}
	if rec.auth != "ApiKey c2VjcmV0a2V5" || rec.contentType != "application/x-ndjson" {
		t.Fatalf("bad headers %q %q", rec.auth, rec.contentType)
	}
	if len(rec.lines) != 2 {
		t.Fatalf("want header and body, got %d lines", len(rec.lines))
	}
	h := rec.lines[0]
	if h["index"] != "logs-*,metrics-a" || h["ignore_unavailable"] != true || h["max_concurrent_shard_requests"] != 3.0 {
		t.Fatalf("bad header %v", h)
	}
	body := rec.lines[1]
	if body["size"] != 0.0 {
		t.Fatalf("size %v", body["size"])
	}
	filters := dig(t, body, "query", "bool", "filter").([]any)
	rng := dig(t, filters[0], "range", "ts").(map[string]any)
	from, to := sourcetest.Range()
	if rng["gte"] != float64(from.UnixMilli()) || rng["lte"] != float64(to.UnixMilli()) || rng["format"] != "epoch_millis" {
		t.Fatalf("bad range %v", rng)
	}
	if dig(t, filters[1], "query_string", "query") != `status:500 AND host:"web-*"` || dig(t, filters[1], "query_string", "analyze_wildcard") != true {
		t.Fatalf("bad query string %v", filters[1])
	}
	if dig(t, filters[2], "term", "env") != "prod" || dig(t, filters[3], "range", "bytes", "gt") != "10" {
		t.Fatalf("bad ad hoc filters %v", filters)
	}
	if mn := dig(t, body, "query", "bool", "must_not").([]any); dig(t, mn[0], "regexp", "dc") != "eu-.*" {
		t.Fatalf("bad must_not %v", mn)
	}
	terms := dig(t, body, "aggs", "3", "terms").(map[string]any)
	if terms["field"] != "host" || terms["size"] != 5.0 || dig(t, terms, "order", "_order_4") != "desc" {
		t.Fatalf("bad terms %v", terms)
	}
	if dig(t, body, "aggs", "3", "aggs", "_order_4", "avg", "field") != "cpu" {
		t.Fatal("ordering metric missing from the terms aggregation")
	}
	hist := dig(t, body, "aggs", "3", "aggs", "2", "date_histogram").(map[string]any)
	if hist["field"] != "ts" || hist["fixed_interval"] != "36s" || hist["min_doc_count"] != 0.0 {
		t.Fatalf("bad histogram %v", hist)
	}
	if dig(t, body, "aggs", "3", "aggs", "2", "aggs", "1", "percentiles", "field") != "latency" ||
		dig(t, body, "aggs", "3", "aggs", "2", "aggs", "4", "avg", "field") != "cpu" {
		t.Fatal("metric aggregations missing")
	}
	if _, ok := dig(t, body, "aggs", "3", "aggs", "2", "aggs").(map[string]any)["5"]; ok {
		t.Fatal("count must not be an aggregation")
	}
	// web-1: p95, p99, avg, count; web-2: the same.
	if len(frames) != 8 {
		t.Fatalf("want 8 frames, got %d", len(frames))
	}
	names := []string{}
	for _, f := range frames {
		names = append(names, f.Fields[1].Config["displayNameFromDS"].(string))
	}
	want := []string{"web-1 p95 latency", "web-1 p99 latency", "web-1 Average cpu", "web-1 Count", "web-2 p95 latency"}
	for i, w := range want {
		if names[i] != w {
			t.Fatalf("names %v", names)
		}
	}
	f := frames[0]
	if f.Meta.Type != "timeseries-multi" || f.RefID != "A" || f.Fields[0].Values[1] != int64(1759316460000) || f.Fields[1].Values[0] != 120.5 {
		t.Fatalf("bad frame %+v", f)
	}
	if f.Fields[1].Labels["host"] != "web-1" || f.Fields[1].Labels["metric"] != "percentiles" {
		t.Fatalf("labels %v", f.Fields[1].Labels)
	}
	if frames[1].Fields[1].Values[1] != nil || frames[2].Fields[1].Values[1] != nil {
		t.Fatal("null values should stay null")
	}
	if frames[3].Fields[1].Values[0] != 10.0 || frames[3].Fields[1].Values[1] != 15.0 {
		t.Fatalf("count %v", frames[3].Fields[1].Values)
	}
}

func TestTableWithoutHistogram(t *testing.T) {
	var rec recorder
	srv := server(t, &rec, `{"responses":[{"hits":{"total":{"value":9}},"aggregations":{"2":{"buckets":[
	 {"key":"GET","doc_count":6,"1":{"value":3.5}},{"key":"POST","doc_count":3,"1":{"value":1}}]}}}]}`)
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("elasticsearch", srv.URL, map[string]any{"index": "web"}, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("B", map[string]any{
		"metrics":    []any{map[string]any{"id": "1", "type": "max", "field": "dur"}, map[string]any{"id": "3", "type": "count"}},
		"bucketAggs": []any{map[string]any{"id": "2", "type": "terms", "field": "method", "settings": map[string]any{"orderBy": "_term", "order": "asc"}}},
	})))
	if err != nil {
		t.Fatal(err)
	}
	if dig(t, rec.lines[1], "query", "bool", "filter").([]any)[1].(map[string]any)["query_string"].(map[string]any)["query"] != "*" {
		t.Fatal("an empty query should be *")
	}
	if dig(t, rec.lines[1], "aggs", "2", "terms", "order", "_key") != "asc" {
		t.Fatal("term order")
	}
	if len(frames) != 1 || frames[0].Meta.Type != "table" {
		t.Fatalf("frames %+v", frames)
	}
	f := frames[0]
	if got := strings.Join(sourcetest.Names(f), "|"); got != "method|Max dur|Count" {
		t.Fatal(got)
	}
	if f.Fields[0].Values[1] != "POST" || f.Fields[1].Values[0] != 3.5 || f.Fields[2].Values[1] != 3.0 {
		t.Fatalf("rows %+v", f.Fields)
	}
}

const hitsResponse = `{"responses":[{"hits":{"total":{"value":2},"hits":[
 {"_index":"logs-2026.10.01","_id":"a1","_source":{"ts":"2026-10-01T11:59:00.250Z","log":{"message":"disk full","level":"ERROR"},"host":{"name":"web-1"},"bytes":512,"tags":["x","y"]},"fields":{"ts":["1759319940250"]}},
 {"_index":"logs-2026.10.01","_id":"a2","_source":{"ts":"2026-10-01T11:58:00Z","log":{"message":"ok","level":"info"},"host":{"name":"web-2"}}}
]}}]}`

func TestLogsMode(t *testing.T) {
	var rec recorder
	srv := server(t, &rec, hitsResponse)
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("elasticsearch", srv.URL, map[string]any{"index": "logs-*", "timeField": "ts", "messageField": "log.message", "levelField": "log.level", "basicAuthUser": "reader"},
		map[string]string{"basicAuthPassword": "pw-123"}))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "logs", "query": "error", "size": 50000})))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rec.auth, "Basic ") {
		t.Fatalf("auth %q", rec.auth)
	}
	body := rec.lines[1]
	if body["size"] != float64(MaxSize) || dig(t, body["sort"].([]any)[0], "ts", "order") != "desc" {
		t.Fatalf("body %v", body)
	}
	if _, ok := body["aggs"]; ok {
		t.Fatal("logs mode sends no aggregations")
	}
	f := frames[0]
	if f.Meta.Type != "logs" {
		t.Fatal(f.Meta.Type)
	}
	if sourcetest.Field(t, f, "body").Values[0] != "disk full" || sourcetest.Field(t, f, "severity").Values[0] != "error" {
		t.Fatalf("%+v", f.Fields)
	}
	if sourcetest.Field(t, f, "timestamp").Values[0] != int64(1759319940250) || sourcetest.Field(t, f, "timestamp").Values[1] != time.Date(2026, 10, 1, 11, 58, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("times %v", sourcetest.Field(t, f, "timestamp").Values)
	}
	labels := sourcetest.Field(t, f, "labels").Values[0].(map[string]string)
	if labels["host.name"] != "web-1" || labels["bytes"] != "512" || labels["_id"] != "a1" || labels["tags"] != `["x","y"]` {
		t.Fatalf("labels %v", labels)
	}
	if _, ok := labels["log.message"]; ok {
		t.Fatal("the message is not a label")
	}
}

func TestRawData(t *testing.T) {
	var rec recorder
	srv := server(t, &rec, hitsResponse)
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("elasticsearch", srv.URL, map[string]any{"index": "logs-*", "timeField": "ts"}, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "raw_data"})))
	if err != nil {
		t.Fatal(err)
	}
	if rec.lines[1]["size"] != float64(DefaultSize) {
		t.Fatal("default size")
	}
	f := frames[0]
	if got := strings.Join(sourcetest.Names(f), "|"); got != "ts|_id|_index|bytes|host.name|log.level|log.message|tags" {
		t.Fatal(got)
	}
	if sourcetest.Field(t, f, "bytes").Type != model.FieldNumber || sourcetest.Field(t, f, "bytes").Values[1] != nil {
		t.Fatal("bytes column")
	}
	if sourcetest.Field(t, f, "_id").Values[1] != "a2" || sourcetest.Field(t, f, "host.name").Values[0] != "web-1" {
		t.Fatalf("%+v", f.Fields)
	}
}

func TestPerResponseError(t *testing.T) {
	var rec recorder
	srv := server(t, &rec, `{"responses":[{"error":{"root_cause":[{"type":"query_shard_exception","reason":"Failed to parse query [a:(]"}],"type":"search_phase_execution_exception","reason":"all shards failed"},"status":400}]}`)
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("elasticsearch", srv.URL, map[string]any{"index": "logs"}, nil))
	_, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"query": "a:("})))
	if err == nil || !strings.Contains(err.Error(), "Failed to parse query") {
		t.Fatalf("want the root cause, got %v", err)
	}
}

func TestScriptsRejected(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("elasticsearch", srv.URL, map[string]any{"index": "logs"}, nil))
	cases := []map[string]any{
		{"metrics": []any{map[string]any{"id": "1", "type": "avg", "field": "x", "settings": map[string]any{"script": "doc['x'].value * 2"}}}},
		{"metrics": []any{map[string]any{"id": "1", "type": "sum", "field": "doc['x'].value"}}},
		{"metrics": []any{map[string]any{"id": "1", "type": "avg", "field": "x", "inlineScript": "_value * 2"}}},
		{"metrics": []any{map[string]any{"id": "1", "type": "bucket_script", "field": "x"}}},
		{"bucketAggs": []any{map[string]any{"id": "2", "type": "terms", "field": "x", "settings": map[string]any{"order": map[string]any{"inline_SCRIPT": "1"}}}}},
		{"metrics": []any{map[string]any{"id": "1", "type": "max", "field": "x"}}, "bucketAggs": []any{map[string]any{"id": "2", "type": "terms", "field": "x", "script": map[string]any{"source": "1"}}}},
	}
	for i, c := range cases {
		_, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", c)))
		if err == nil || !strings.Contains(err.Error(), "script") {
			t.Fatalf("case %d: want a script refusal, got %v", i, err)
		}
	}
	if hit {
		t.Fatal("a refused query reached the server")
	}
}

func TestIndexValidation(t *testing.T) {
	for _, bad := range []string{"", "_all", "logs/_delete_by_query", "a?b", "a#b", "a b", "logs,_security", "a%2fb"} {
		if ValidIndex(bad) == nil {
			t.Errorf("%q should be refused", bad)
		}
		if _, err := sources.Open(sourcetest.Config("elasticsearch", "http://127.0.0.1:9200", map[string]any{"index": bad}, nil), sources.Deps{}); err == nil {
			t.Errorf("open with %q should fail", bad)
		}
	}
	for _, good := range []string{"logs-*", "logs-2026.10.*,metrics", "my_index", ".ds-logs-*", "-excluded,logs-*"} {
		if err := ValidIndex(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

func TestMetadataFieldsAndValues(t *testing.T) {
	var gotQuery string
	var lines []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/logs-*/_field_caps":
			gotQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"indices":["logs-1"],"fields":{
			 "@timestamp":{"date":{"type":"date","searchable":true,"aggregatable":true}},
			 "bytes":{"long":{"type":"long"},"integer":{"type":"integer"}},
			 "host.name":{"keyword":{"type":"keyword"}},
			 "message":{"text":{"type":"text"}},
			 "host":{"object":{"type":"object"}},
			 "_id":{"_id":{"type":"_id"}}}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/logs-*/_msearch":
			b, _ := io.ReadAll(r.Body)
			lines = readNDJSON(t, b)
			_, _ = w.Write([]byte(`{"responses":[{"aggregations":{"values":{"buckets":[{"key":"web-2","doc_count":1},{"key":"web-1","doc_count":4}]}}}]}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("elasticsearch", srv.URL, map[string]any{"index": "logs-*"}, nil))
	all, err := s.Metadata(context.Background(), sources.MetaRequest{What: "fields"})
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "fields=%2A" {
		t.Fatalf("query %q", gotQuery)
	}
	if strings.Join(all, ",") != "@timestamp,bytes,host.name,message" {
		t.Fatal(all)
	}
	nums, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "fields", Params: map[string]string{"type": "number"}})
	dates, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "fields", Params: map[string]string{"type": "date"}})
	kw, _ := s.Metadata(context.Background(), sources.MetaRequest{What: "fields", Params: map[string]string{"type": "keyword"}})
	if strings.Join(nums, ",") != "bytes" || strings.Join(dates, ",") != "@timestamp" || strings.Join(kw, ",") != "host.name" {
		t.Fatal(nums, dates, kw)
	}
	from, to := sourcetest.Range()
	vals, err := s.Metadata(context.Background(), sources.MetaRequest{What: "values", Label: "host.name", From: from, To: to})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(vals, ",") != "web-1,web-2" {
		t.Fatal(vals)
	}
	if dig(t, lines[1], "aggs", "values", "terms", "size") != 500.0 || dig(t, lines[1], "aggs", "values", "terms", "field") != "host.name" {
		t.Fatalf("values body %v", lines[1])
	}
	if len(dig(t, lines[1], "query", "bool", "filter").([]any)) != 2 {
		t.Fatal("the time range should apply")
	}
}

func TestHealth(t *testing.T) {
	mapping := `{"logs-1":{"mappings":{"properties":{"event":{"properties":{"created":{"type":"date"}}},"msg":{"type":"text"}}}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/logs-*/_mapping" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(mapping))
	}))
	defer srv.Close()
	ok := sourcetest.Open(t, sourcetest.Config("elasticsearch", srv.URL, map[string]any{"index": "logs-*", "timeField": "event.created"}, nil))
	if err := ok.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	missing := sourcetest.Open(t, sourcetest.Config("elasticsearch", srv.URL, map[string]any{"index": "logs-*"}, nil))
	if err := missing.Health(context.Background()); err == nil || !strings.Contains(err.Error(), "time field") || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("want time field not found, got %v", err)
	}
	notDate := sourcetest.Open(t, sourcetest.Config("elasticsearch", srv.URL, map[string]any{"index": "logs-*", "timeField": "msg"}, nil))
	if err := notDate.Health(context.Background()); err == nil || !strings.Contains(err.Error(), "not a date") {
		t.Fatalf("got %v", err)
	}
}

func TestRefusesPrivate(t *testing.T) {
	sourcetest.RefusesPrivate(t, sourcetest.Config("elasticsearch", "", map[string]any{"index": "logs"}, nil), func(ctx context.Context, s sources.Source) error {
		_, err := s.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"query": "*"})))
		return err
	})
}
