package cloudmonitoring

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

func keyFile(t *testing.T, tokenURI string) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	b, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "demo-project-1", "client_email": "reader@demo-project-1.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": tokenURI})
	return string(b)
}

func TestTimeSeriesList(t *testing.T) {
	var tokens atomic.Int32
	var seen url.Values
	var path, auth string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			b, _ := io.ReadAll(r.Body)
			f, _ := url.ParseQuery(string(b))
			if f.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || strings.Count(f.Get("assertion"), ".") != 2 {
				http.Error(w, "bad grant", 400)
				return
			}
			tokens.Add(1)
			_, _ = io.WriteString(w, `{"access_token":"ya29.test-token","expires_in":3600}`)
		case strings.HasSuffix(r.URL.Path, "/timeSeries"):
			path, auth, seen = r.URL.Path, r.Header.Get("Authorization"), r.URL.Query()
			_, _ = io.WriteString(w, `{"timeSeries":[{"metric":{"type":"compute.googleapis.com/instance/cpu/utilization","labels":{"instance_name":"web-1"}},
				"resource":{"type":"gce_instance","labels":{"zone":"europe-west1-b"}},"unit":"10^2.%","points":[
				{"interval":{"endTime":"2026-10-01T11:02:00Z"},"value":{"doubleValue":0.5}},
				{"interval":{"endTime":"2026-10-01T11:01:00Z"},"value":{"doubleValue":0.25}}]}]}`)
		case strings.HasSuffix(r.URL.Path, "/metricDescriptors"):
			_, _ = io.WriteString(w, `{"metricDescriptors":[{"type":"compute.googleapis.com/instance/cpu/utilization","labels":[{"key":"instance_name"}]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := monitoringURL
	monitoringURL = srv.URL
	defer func() { monitoringURL = old }()

	cfg := sourcetest.Config("cloudmonitoring", "", nil, map[string]string{"serviceAccountKey": keyFile(t, srv.URL+"/token")})
	deps := sources.Deps{HTTP: func(guard.Options) *http.Client { return srv.Client() }}
	src, err := sources.Open(cfg, deps)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := src.Health(ctx); err != nil {
		t.Fatal(err)
	}
	frames, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "timeSeriesList", "timeSeriesList": map[string]any{
		"filters":          []string{"metric.type", "=", "compute.googleapis.com/instance/cpu/utilization", "AND", "resource.label.zone", "=~", "europe-.*"},
		"perSeriesAligner": "ALIGN_MEAN", "crossSeriesReducer": "REDUCE_MAX", "groupBys": []string{"resource.label.zone"}, "alignmentPeriod": "+300s",
	}})))
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v3/projects/demo-project-1/timeSeries" || auth != "Bearer ya29.test-token" {
		t.Fatalf("path %s auth %s", path, auth)
	}
	want := `metric.type = "compute.googleapis.com/instance/cpu/utilization" AND resource.label.zone = monitoring.regex.full_match("europe-.*")`
	if seen.Get("filter") != want || seen.Get("aggregation.alignmentPeriod") != "300s" || seen.Get("aggregation.crossSeriesReducer") != "REDUCE_MAX" ||
		seen.Get("aggregation.groupByFields") != "resource.label.zone" || seen.Get("interval.startTime") != "2026-10-01T11:00:00Z" {
		t.Fatalf("params %v", seen)
	}
	f := frames[0]
	if f.Len() != 2 || f.Fields[0].Values[0] != time.Date(2026, 10, 1, 11, 1, 0, 0, time.UTC).UnixMilli() || f.Fields[1].Values[1] != 0.5 {
		t.Fatalf("frame %+v", f.Fields)
	}
	if f.Fields[1].Labels["resource.label.zone"] != "europe-west1-b" || f.Fields[1].Config["unit"] != "percent" {
		t.Fatalf("field %+v", f.Fields[1])
	}
	if tokens.Load() != 1 {
		t.Fatalf("the token was fetched %d times", tokens.Load())
	}
	labels, err := src.Metadata(ctx, sources.MetaRequest{What: "labels", Params: map[string]string{"metricType": "compute.googleapis.com/instance/cpu/utilization"}})
	if err != nil || len(labels) != 1 || labels[0] != "metric.label.instance_name" {
		t.Fatalf("labels %v %v", labels, err)
	}
	if _, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "timeSeriesQuery", "timeSeriesQuery": map[string]any{"query": "fetch x"}}))); err == nil {
		t.Fatal("MQL ran")
	}
}

func TestFilterAndAlignment(t *testing.T) {
	got, err := Filter("custom.googleapis.com/x", []string{"metric.label.a", "!=", `q"x`, "AND", "resource.label.b", "!=~", "y.*"})
	if err != nil {
		t.Fatal(err)
	}
	if got != `metric.type = "custom.googleapis.com/x" AND NOT metric.label.a = "q\"x" AND NOT resource.label.b = monitoring.regex.full_match("y.*")` {
		t.Fatal(got)
	}
	for _, bad := range [][]string{{"a", "="}, {"a b", "=", "c"}, {"a", "<", "1"}} {
		if _, err := Filter("", bad); err == nil {
			t.Errorf("%v: want an error", bad)
		}
	}
	from := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	if Alignment("cloud-monitoring-auto", from, from.Add(48*time.Hour), 0) != 5*time.Minute || Alignment("grafana-auto", from, from.Add(time.Hour), 30*time.Second) != time.Minute ||
		Alignment("", from, from.Add(30*24*time.Hour), 0) != time.Hour {
		t.Fatal("alignment")
	}
}

func TestKeyAndGuard(t *testing.T) {
	if _, err := sources.Open(sourcetest.Config("cloudmonitoring", "", nil, map[string]string{"serviceAccountKey": `{"type":"authorized_user"}`}), sources.Deps{}); err == nil {
		t.Fatal("a user key was accepted")
	}
	k := keyFile(t, "http://169.254.169.254/token")
	if _, err := sources.Open(sourcetest.Config("cloudmonitoring", "", nil, map[string]string{"serviceAccountKey": k}), sources.Deps{}); err == nil {
		t.Fatal("a plain http token URI was accepted")
	}
	// With the default deps the token request goes through the guard: a
	// private token address is refused and the key is never shown.
	var hit atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Store(true) }))
	defer srv.Close()
	cfg := sourcetest.Config("cloudmonitoring", "", map[string]any{"defaultProject": "demo-project-1"}, map[string]string{"serviceAccountKey": keyFile(t, srv.URL+"/token")})
	cfg.AllowPrivate = false
	src, err := sources.Open(cfg, sources.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	err = src.Health(context.Background())
	if err == nil || !strings.Contains(err.Error(), "private network") || strings.Contains(err.Error(), "PRIVATE KEY") {
		t.Fatalf("want a private network refusal, got %v", err)
	}
	if hit.Load() {
		t.Fatal("the private token server was reached")
	}
}
