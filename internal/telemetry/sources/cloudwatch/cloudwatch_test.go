package cloudwatch

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

// fake is a recorded-style AWS endpoint: every service on one URL, routed
// by X-Amz-Target (or the STS Action).
type fake struct {
	t        *testing.T
	mu       sync.Mutex
	calls    []string
	bodies   map[string][]map[string]any
	headers  map[string][]http.Header
	replies  map[string][]string
	statuses map[string]int
}

func newFake(t *testing.T) (*fake, *httptest.Server) {
	f := &fake{t: t, bodies: map[string][]map[string]any{}, headers: map[string][]http.Header{}, replies: map[string][]string{}, statuses: map[string]int{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fake) reply(op string, bodies ...string) { f.replies[op] = append(f.replies[op], bodies...) }

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := r.Header.Get("X-Amz-Target")
	if op == "" {
		op = r.URL.Query().Get("Action")
	}
	f.calls = append(f.calls, op)
	f.headers[op] = append(f.headers[op], r.Header.Clone())
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	f.bodies[op] = append(f.bodies[op], m)
	rs := f.replies[op]
	if len(rs) == 0 {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"__type":"InternalFailure","message":"no fixture for ` + op + `"}`))
		return
	}
	body := rs[0]
	if len(rs) > 1 {
		f.replies[op] = rs[1:]
	}
	if st := f.statuses[op]; st != 0 {
		w.WriteHeader(st)
	}
	_, _ = w.Write([]byte(body))
}

func (f *fake) count(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == op {
			n++
		}
	}
	return n
}

func config(endpoint string, settings map[string]any) sources.Config {
	s := map[string]any{"region": "us-east-1", "endpoint": endpoint}
	for k, v := range settings {
		s[k] = v
	}
	return sourcetest.Config("cloudwatch", "", s, map[string]string{"accessKey": "AKIDTESTKEY", "secretKey": "very-secret-key"})
}

const metricData = `{"MetricDataResults":[{"Id":"q_A","Label":"CPUUtilization","Timestamps":[1759316460,1759316400],"Values":[20.5,10],"StatusCode":"Complete"}],"Messages":[]}`

func TestMetricStatQuery(t *testing.T) {
	f, srv := newFake(t)
	f.reply("GraniteServiceVersion20100801.GetMetricData", metricData)
	s := sourcetest.Open(t, config(srv.URL, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{
		"namespace": "AWS/EC2", "metricName": "CPUUtilization", "dimensions": map[string]any{"InstanceId": "i-123"}, "period": "auto",
	})))
	if err != nil {
		t.Fatal(err)
	}
	h := f.headers["GraniteServiceVersion20100801.GetMetricData"][0]
	if h.Get("Content-Type") != "application/x-amz-json-1.0" {
		t.Fatalf("content type %q", h.Get("Content-Type"))
	}
	if a := h.Get("Authorization"); !strings.HasPrefix(a, "AWS4-HMAC-SHA256 Credential=AKIDTESTKEY/") || !strings.Contains(a, "/us-east-1/monitoring/aws4_request") ||
		!strings.Contains(a, "SignedHeaders=content-type;host;x-amz-date;x-amz-target,") {
		t.Fatalf("authorization %q", a)
	}
	date := h.Get("X-Amz-Date")
	if !strings.Contains(h.Get("Authorization"), "Credential=AKIDTESTKEY/"+date[:8]+"/") {
		t.Fatal("credential scope date does not match X-Amz-Date")
	}
	body := f.bodies["GraniteServiceVersion20100801.GetMetricData"][0]
	if body["ScanBy"] != "TimestampAscending" || body["StartTime"] != float64(1790852400) || body["EndTime"] != float64(1790856000) {
		t.Fatalf("body %v", body)
	}
	q := body["MetricDataQueries"].([]any)[0].(map[string]any)
	ms := q["MetricStat"].(map[string]any)
	m := ms["Metric"].(map[string]any)
	dims := m["Dimensions"].([]any)[0].(map[string]any)
	if q["Id"] != "q_A" || q["ReturnData"] != true || m["Namespace"] != "AWS/EC2" || m["MetricName"] != "CPUUtilization" ||
		dims["Name"] != "InstanceId" || dims["Value"] != "i-123" || ms["Period"] != float64(60) || ms["Stat"] != "Average" {
		t.Fatalf("query %v", q)
	}
	if len(frames) != 1 {
		t.Fatalf("frames %d", len(frames))
	}
	fr := frames[0]
	if fr.Meta.Type != "timeseries-multi" || fr.Fields[0].Values[0] != int64(1759316400000) || fr.Fields[1].Values[0] != 10.0 {
		t.Fatalf("frame not sorted by time: %+v", fr)
	}
	if fr.Fields[1].Config["displayNameFromDS"] != "CPUUtilization" || fr.Fields[1].Labels["InstanceId"] != "i-123" {
		t.Fatalf("value field %+v", fr.Fields[1])
	}
}

func TestSearchAndPagination(t *testing.T) {
	f, srv := newFake(t)
	f.reply("GraniteServiceVersion20100801.GetMetricData",
		`{"MetricDataResults":[{"Id":"q_B","Label":"i-1","Timestamps":[1759316400],"Values":[1],"StatusCode":"PartialData"}],"NextToken":"page2"}`,
		`{"MetricDataResults":[{"Id":"q_B","Label":"i-1","Timestamps":[1759316460],"Values":[2],"StatusCode":"Complete"},{"Id":"q_B","Label":"i-2","Timestamps":[1759316400],"Values":[3],"StatusCode":"Complete"}]}`)
	s := sourcetest.Open(t, config(srv.URL, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("B", map[string]any{
		"namespace": "AWS/EC2", "metricName": "CPUUtilization", "dimensions": map[string]any{"InstanceId": "*"}, "statistic": "Maximum", "period": 300,
	})))
	if err != nil {
		t.Fatal(err)
	}
	bodies := f.bodies["GraniteServiceVersion20100801.GetMetricData"]
	if len(bodies) != 2 || bodies[1]["NextToken"] != "page2" {
		t.Fatalf("pagination %v", bodies)
	}
	q := bodies[0]["MetricDataQueries"].([]any)[0].(map[string]any)
	want := `REMOVE_EMPTY(SEARCH('{"AWS/EC2","InstanceId"} MetricName="CPUUtilization"', 'Maximum', 300))`
	if q["Expression"] != want || q["MetricStat"] != nil {
		t.Fatalf("expression %v", q["Expression"])
	}
	if len(frames) != 2 || len(frames[0].Fields[0].Values) != 2 || frames[1].Fields[1].Config["displayNameFromDS"] != "i-2" {
		t.Fatalf("frames %+v", frames)
	}
}

func TestExpressionAndAWSError(t *testing.T) {
	f, srv := newFake(t)
	f.statuses["GraniteServiceVersion20100801.GetMetricData"] = 400
	f.reply("GraniteServiceVersion20100801.GetMetricData", `{"__type":"com.amazonaws.cloudwatch#InvalidParameterValueException","message":"bad expression for AKIDTESTKEY very-secret-key"}`)
	s := sourcetest.Open(t, config(srv.URL, nil))
	_, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("C", map[string]any{"id": "m1", "expression": "SUM(METRICS())"})))
	if err == nil || !strings.Contains(err.Error(), "InvalidParameterValueException: bad expression") || strings.Contains(err.Error(), "very-secret-key") || strings.Contains(err.Error(), "AKIDTESTKEY") {
		t.Fatalf("error %v", err)
	}
	q := f.bodies["GraniteServiceVersion20100801.GetMetricData"][0]["MetricDataQueries"].([]any)[0].(map[string]any)
	if q["Id"] != "m1" || q["Expression"] != "SUM(METRICS())" || q["ReturnData"] != true {
		t.Fatalf("query %v", q)
	}
}

func TestLogsInsights(t *testing.T) {
	old := pollInterval
	pollInterval = time.Millisecond
	defer func() { pollInterval = old }()
	f, srv := newFake(t)
	f.reply("Logs_20140328.StartQuery", `{"queryId":"qid-1"}`)
	f.reply("Logs_20140328.GetQueryResults",
		`{"status":"Running","results":[]}`,
		`{"status":"Complete","results":[[{"field":"@timestamp","value":"2026-10-01 11:30:00.123"},{"field":"@message","value":"error: disk full"},{"field":"@logStream","value":"web-1"},{"field":"@log","value":"123456789012:/app/web"},{"field":"@ptr","value":"xyz"}]],"statistics":{"recordsMatched":1,"recordsScanned":10,"bytesScanned":100}}`)
	s := sourcetest.Open(t, config(srv.URL, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("D", map[string]any{
		"queryMode": "Logs", "logGroupNames": []string{"/app/web"}, "expression": "fields @timestamp, @message | filter @message like /error/",
	})))
	if err != nil {
		t.Fatal(err)
	}
	h := f.headers["Logs_20140328.StartQuery"][0]
	if h.Get("Content-Type") != "application/x-amz-json-1.1" || !strings.Contains(h.Get("Authorization"), "/us-east-1/logs/aws4_request") {
		t.Fatalf("headers %v", h)
	}
	start := f.bodies["Logs_20140328.StartQuery"][0]
	if start["startTime"] != float64(1790852400) || start["endTime"] != float64(1790856000) || start["queryString"] == "" || start["logGroupNames"].([]any)[0] != "/app/web" {
		t.Fatalf("start %v", start)
	}
	if f.count("Logs_20140328.GetQueryResults") != 2 || f.bodies["Logs_20140328.GetQueryResults"][0]["queryId"] != "qid-1" {
		t.Fatalf("polls %v", f.calls)
	}
	fr := frames[0]
	if fr.Meta.Type != "logs" {
		t.Fatalf("type %s", fr.Meta.Type)
	}
	if sourcetest.Field(t, fr, "timestamp").Values[0] != time.Date(2026, 10, 1, 11, 30, 0, 123e6, time.UTC).UnixMilli() {
		t.Fatal("timestamp")
	}
	if sourcetest.Field(t, fr, "body").Values[0] != "error: disk full" {
		t.Fatal("body")
	}
	labels := sourcetest.Field(t, fr, "labels").Values[0].(map[string]string)
	if labels["@logStream"] != "web-1" || labels["@log"] == "" || labels["@ptr"] != "" {
		t.Fatalf("labels %v", labels)
	}
}

func TestLogsTableAndTimeout(t *testing.T) {
	// The timeout is also each request's HTTP timeout (Source.client), so
	// it must outlast a slow request on a loaded machine: a second, with
	// polls far enough apart that the second query still stops itself.
	old := pollInterval
	pollInterval = 300 * time.Millisecond
	defer func() { pollInterval = old }()
	f, srv := newFake(t)
	f.reply("Logs_20140328.StartQuery", `{"queryId":"q1"}`, `{"queryId":"q2"}`)
	f.reply("Logs_20140328.GetQueryResults",
		`{"status":"Complete","results":[[{"field":"bin(5m)","value":"2026-10-01 11:30:00.000"},{"field":"count()","value":"42"}]]}`,
		`{"status":"Running"}`)
	f.reply("Logs_20140328.StopQuery", `{"success":true}`)
	s := sourcetest.Open(t, config(srv.URL, map[string]any{"timeout": 1}))
	target := map[string]any{"queryMode": "Logs", "logGroupNames": []string{"/app"}, "expression": "stats count() by bin(5m)"}
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("E", target)))
	if err != nil {
		t.Fatal(err)
	}
	if frames[0].Meta.Type != "table" || sourcetest.Field(t, frames[0], "count()").Values[0] != "42" {
		t.Fatalf("table %+v", frames[0])
	}
	_, err = s.Query(context.Background(), sourcetest.Request(sourcetest.Query("E", target)))
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("want timeout, got %v", err)
	}
	if f.count("Logs_20140328.StopQuery") != 1 || f.bodies["Logs_20140328.StopQuery"][0]["queryId"] != "q2" {
		t.Fatalf("StopQuery not called: %v", f.calls)
	}
}

const stsResponse = `<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/">
  <AssumeRoleResult>
    <AssumedRoleUser><Arn>arn:aws:sts::123456789012:assumed-role/reader/wemanageit</Arn><AssumedRoleId>AROA:wemanageit</AssumedRoleId></AssumedRoleUser>
    <Credentials>
      <AccessKeyId>ASIATEMPKEY</AccessKeyId>
      <SecretAccessKey>temp-secret</SecretAccessKey>
      <SessionToken>temp-session-token</SessionToken>
      <Expiration>2099-01-01T00:00:00Z</Expiration>
    </Credentials>
  </AssumeRoleResult>
  <ResponseMetadata><RequestId>1</RequestId></ResponseMetadata>
</AssumeRoleResponse>`

func TestAssumeRole(t *testing.T) {
	f, srv := newFake(t)
	f.reply("AssumeRole", stsResponse)
	f.reply("GraniteServiceVersion20100801.GetMetricData", metricData)
	cfg := config(srv.URL, map[string]any{"authType": "assumeRole", "assumeRoleArn": "arn:aws:iam::123456789012:role/reader", "externalId": "ext-1"})
	s := sourcetest.Open(t, cfg)
	req := sourcetest.Request(sourcetest.Query("A", map[string]any{"namespace": "AWS/EC2", "metricName": "CPUUtilization"}))
	for i := 0; i < 2; i++ {
		if _, err := s.Query(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.count("AssumeRole"); n != 1 {
		t.Fatalf("STS called %d times, want 1 (cached)", n)
	}
	sh := f.headers["AssumeRole"][0]
	if !strings.Contains(sh.Get("Authorization"), "Credential=AKIDTESTKEY/") || !strings.Contains(sh.Get("Authorization"), "/us-east-1/sts/aws4_request") {
		t.Fatalf("sts auth %q", sh.Get("Authorization"))
	}
	for _, h := range f.headers["GraniteServiceVersion20100801.GetMetricData"] {
		if !strings.HasPrefix(h.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=ASIATEMPKEY/") ||
			!strings.Contains(h.Get("Authorization"), "x-amz-security-token") || h.Get("X-Amz-Security-Token") != "temp-session-token" {
			t.Fatalf("metrics call not signed with the role: %v", h)
		}
	}
}

func TestAssumeRoleRequest(t *testing.T) {
	var got http.Header
	var q map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, q = r.Header.Clone(), r.URL.Query()
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`<ErrorResponse><Error><Type>Sender</Type><Code>AccessDenied</Code><Message>not authorized</Message></Error></ErrorResponse>`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, config(srv.URL, map[string]any{"authType": "assumeRole", "assumeRoleArn": "arn:aws:iam::123456789012:role/reader", "externalId": "ext-1"}))
	err := s.Health(context.Background())
	if err == nil || !strings.Contains(err.Error(), "AccessDenied: not authorized") {
		t.Fatalf("error %v", err)
	}
	if q["Action"][0] != "AssumeRole" || q["Version"][0] != "2011-06-15" || q["RoleSessionName"][0] != "wemanageit" ||
		q["ExternalId"][0] != "ext-1" || q["DurationSeconds"][0] != "3600" || q["RoleArn"][0] != "arn:aws:iam::123456789012:role/reader" {
		t.Fatalf("query %v", q)
	}
	if got.Get("Authorization") == "" {
		t.Fatal("STS call not signed")
	}
}

func TestMetadataAndHealth(t *testing.T) {
	f, srv := newFake(t)
	lm := `{"Metrics":[{"Namespace":"Custom/App","MetricName":"Latency","Dimensions":[{"Name":"Service","Value":"api"}]},{"Namespace":"Custom/App","MetricName":"Latency","Dimensions":[{"Name":"Service","Value":"web"},{"Name":"Stage","Value":"prod"}]}]}`
	f.reply("GraniteServiceVersion20100801.ListMetrics", `{"Metrics":[{"Namespace":"Custom/App","MetricName":"Errors"}],"NextToken":"t2"}`, lm)
	f.reply("Logs_20140328.DescribeLogGroups", `{"logGroups":[{"logGroupName":"/app/web"},{"logGroupName":"/app/api"}]}`)
	s := sourcetest.Open(t, config(srv.URL, nil))
	ctx := context.Background()
	got, err := s.Metadata(ctx, sources.MetaRequest{What: "metrics", Params: map[string]string{"namespace": "Custom/App"}})
	if err != nil || strings.Join(got, ",") != "Errors,Latency" {
		t.Fatalf("metrics %v %v", got, err)
	}
	if b := f.bodies["GraniteServiceVersion20100801.ListMetrics"]; b[0]["Namespace"] != "Custom/App" || b[1]["NextToken"] != "t2" {
		t.Fatalf("list bodies %v", b)
	}
	got, err = s.Metadata(ctx, sources.MetaRequest{What: "dimensions", Params: map[string]string{"namespace": "Custom/App", "metricName": "Latency"}})
	if err != nil || strings.Join(got, ",") != "Service,Stage" {
		t.Fatalf("dimensions %v %v", got, err)
	}
	got, err = s.Metadata(ctx, sources.MetaRequest{What: "dimensionValues", Label: "Service", Params: map[string]string{"namespace": "Custom/App", "metricName": "Latency"}})
	if err != nil || strings.Join(got, ",") != "api,web" {
		t.Fatalf("values %v %v", got, err)
	}
	got, err = s.Metadata(ctx, sources.MetaRequest{What: "namespaces", Search: "custom"})
	if err != nil || strings.Join(got, ",") != "Custom/App" {
		t.Fatalf("namespaces %v %v", got, err)
	}
	got, err = s.Metadata(ctx, sources.MetaRequest{What: "logGroups", Search: "/app"})
	if err != nil || len(got) != 2 || f.bodies["Logs_20140328.DescribeLogGroups"][0]["logGroupNamePrefix"] != "/app" {
		t.Fatalf("log groups %v %v", got, err)
	}
	if err := s.Health(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsValidation(t *testing.T) {
	for name, settings := range map[string]map[string]any{
		"no region":      {"region": ""},
		"host injection": {"region": "evil.com/x"},
		"region dots":    {"region": "us-east-1.attacker.com"},
		"bad endpoint":   {"endpoint": "ftp://x"},
		"bad role":       {"authType": "assumeRole", "assumeRoleArn": "nope"},
		"unknown auth":   {"authType": "magic"},
	} {
		cfg := config("", settings)
		if _, err := sources.Open(cfg, sources.Deps{}); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	for _, r := range []string{"us-east-1", "us-gov-west-1", "us-isob-east-1", "cn-north-1", "ap-southeast-4"} {
		if !regionPattern.MatchString(r) {
			t.Errorf("region %s refused", r)
		}
	}
	s, err := New(sourcetest.Config("cloudwatch", "", map[string]any{"region": "cn-north-1"}, nil), sources.Deps{})
	if err != nil || s.serviceURL("monitoring") != "https://monitoring.cn-north-1.amazonaws.com.cn" {
		t.Fatal("china endpoint")
	}
}

func TestPeriod(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for raw, want := range map[string]int{`"auto"`: 60, `""`: 60, `300`: 300, `"5m"`: 300, `90`: 120, `10`: 10, `45`: 60} {
		if got := Period(json.RawMessage(raw), from, from.Add(time.Hour)); got != want {
			t.Errorf("period %s = %d, want %d", raw, got, want)
		}
	}
	if got := Period(nil, from, from.Add(7*24*time.Hour)); got != 420 {
		t.Errorf("auto week = %d", got)
	}
}

func TestRefusesPrivate(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()
	cfg := config(srv.URL, nil)
	cfg.AllowPrivate = false
	s, err := sources.Open(cfg, sources.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"namespace": "AWS/EC2", "metricName": "CPUUtilization"})))
	if err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("want a private network refusal, got %v", err)
	}
	if hit {
		t.Fatal("the loopback server was reached")
	}
}
