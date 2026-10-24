package ingest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
)

const scrapeBody = `# TYPE node_load1 gauge
node_load1 0.5
node_cpu_seconds_total{cpu="0",mode="idle"} 100
node_cpu_seconds_total{cpu="0",mode="user"} 20
labelled{job="from-app",instance="i-app"} 1
go_gc_duration_seconds 0.01
`

func scrapeServer(t *testing.T, ct, body string, seen *http.Header) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = r.Header.Clone()
		}
		if r.URL.Path == "/fail" {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestScrape(t *testing.T) {
	var hdr http.Header
	srv := scrapeServer(t, "text/plain; version=0.0.4", scrapeBody, &hdr)
	start := time.UnixMilli(1700000000000)
	s := &Scraper{Now: func() time.Time { return start }}
	target := Target{
		URL:         srv.URL + "/metrics",
		Job:         "node",
		Instance:    "web-1:9100",
		Labels:      map[string]string{"dc": "eu", model.Environment: "sneaky"},
		BearerToken: "tok",
		Headers:     map[string]string{"X-Extra": "1"},
		MetricRelabel: []RelabelConfig{
			{SourceLabels: []string{"__name__"}, Regex: "go_.*", Action: RelabelDrop},
		},
	}
	b, rep, err := s.Scrape(context.Background(), srv.Client(), target)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Up || rep.SamplesScraped != 5 || rep.SamplesPostRelabel != 4 || !strings.HasPrefix(rep.ContentType, "text/plain") {
		t.Fatalf("report %+v", rep)
	}
	if !strings.Contains(hdr.Get("Accept"), "application/openmetrics-text") || !strings.Contains(hdr.Get("Accept"), "text/plain;version=0.0.4") ||
		hdr.Get("Authorization") != "Bearer tok" || hdr.Get("X-Extra") != "1" || hdr.Get("X-Prometheus-Scrape-Timeout-Seconds") != "10" {
		t.Fatalf("headers %v", hdr)
	}
	id := `dc="eu", instance="web-1:9100", job="node"`
	mustValue(t, b, `node_load1{`+id+`}`, 0.5)
	mustValue(t, b, `node_cpu_seconds_total{cpu="0", `+id+`, mode="user"}`, 20)
	mustValue(t, b, `labelled{dc="eu", exported_instance="i-app", exported_job="from-app", instance="web-1:9100", job="node"}`, 1)
	mustValue(t, b, `up{`+id+`}`, 1)
	mustValue(t, b, `scrape_samples_scraped{`+id+`}`, 5)
	mustValue(t, b, `scrape_samples_post_metric_relabeling{`+id+`}`, 4)
	mustValue(t, b, `scrape_duration_seconds{`+id+`}`, 0)
	for _, ser := range b.Series {
		if ser.Labels.Has(model.Environment) || ser.Labels.Get(model.MetricName) == "go_gc_duration_seconds" {
			t.Fatalf("unexpected series %s", ser.Labels)
		}
		if ser.Samples[0].T != start.UnixMilli() {
			t.Fatalf("%s at %d", ser.Labels, ser.Samples[0].T)
		}
	}

	// honor_labels keeps the scraped job and instance.
	target.HonorLabels = true
	b, _, err = s.Scrape(context.Background(), srv.Client(), target)
	if err != nil {
		t.Fatal(err)
	}
	mustValue(t, b, `labelled{dc="eu", instance="i-app", job="from-app"}`, 1)
}

func TestScrapeFailures(t *testing.T) {
	srv := scrapeServer(t, "text/plain", scrapeBody, nil)
	s := &Scraper{}
	cases := []struct {
		name   string
		s      *Scraper
		target Target
		is     error
	}{
		{"sample limit", s, Target{URL: srv.URL, Job: "j", SampleLimit: 4}, ErrSampleLimit},
		{"http status", s, Target{URL: srv.URL + "/fail", Job: "j"}, nil},
		{"body too large", &Scraper{MaxBodyBytes: 10}, Target{URL: srv.URL, Job: "j"}, nil},
		{"unreachable", s, Target{URL: "http://127.0.0.1:1/metrics", Job: "j", Timeout: time.Second}, nil},
	}
	for _, c := range cases {
		b, rep, err := c.s.Scrape(context.Background(), srv.Client(), c.target)
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if c.is != nil && !errors.Is(err, c.is) {
			t.Errorf("%s: %v", c.name, err)
		}
		if rep.Up || len(b.Series) != 4 {
			t.Errorf("%s: up %v, %d series", c.name, rep.Up, len(b.Series))
		}
		inst := strings.TrimPrefix(strings.TrimPrefix(c.target.URL, "http://"), "")
		inst = strings.SplitN(inst, "/", 2)[0]
		mustValue(t, b, `up{instance="`+inst+`", job="j"}`, 0)
	}
	// The sample limit counts after relabelling, as in Prometheus.
	_, rep, err := s.Scrape(context.Background(), srv.Client(), Target{URL: srv.URL, Job: "j", SampleLimit: 4,
		MetricRelabel: []RelabelConfig{{SourceLabels: []string{"__name__"}, Regex: "go_.*", Action: RelabelDrop}}})
	if err != nil || rep.SamplesScraped != 5 || rep.SamplesPostRelabel != 4 {
		t.Fatalf("%v %+v", err, rep)
	}
}

func TestScrapeOpenMetricsBasicAuth(t *testing.T) {
	var hdr http.Header
	srv := scrapeServer(t, "application/openmetrics-text; version=1.0.0", "# TYPE c counter\nc_total 3 # {trace_id=\"t\"} 1\nc_created 5\n# EOF\n", &hdr)
	b, _, err := (&Scraper{}).Scrape(context.Background(), srv.Client(), Target{URL: srv.URL, Job: "om", BasicAuthUser: "u", BasicAuthPassword: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if u, p, ok := (&http.Request{Header: hdr}).BasicAuth(); !ok || u != "u" || p != "p" {
		t.Fatal("no basic auth")
	}
	inst := strings.TrimPrefix(srv.URL, "http://")
	mustValue(t, b, `c_total{instance="`+inst+`", job="om"}`, 3)
	n := 0
	for i, s := range b.Series {
		if len(b.Exemplars[i]) > 0 {
			n++
			if s.Labels.Get(model.MetricName) != "c_total" {
				t.Fatalf("exemplar on %s", s.Labels)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d exemplar series", n)
	}
}
