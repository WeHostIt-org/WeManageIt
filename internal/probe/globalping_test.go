package probe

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
)

func TestGlobalping(t *testing.T) {
	globalpingPoll = 10 * time.Millisecond
	probe := func(city, result string) string {
		return `{"probe":{"city":"` + city + `","country":"XX"},"result":` + result + `}`
	}
	tests := []struct {
		name    string
		spec    Spec
		results []string
		up      bool
		msg     string
		check   func(t *testing.T, req map[string]any)
	}{
		{name: "ping", spec: Spec{Hostname: "example.com", PingCount: 3, Globalping: &Globalping{Measurement: "ping", Locations: []string{"Europe", "New York"}, Token: "secret-token"}},
			results: []string{
				probe("London", `{"status":"finished","stats":{"avg":12.2,"loss":0}}`),
				probe("Frankfurt", `{"status":"finished","stats":{"avg":18,"loss":33.3}}`),
				probe("New York", `{"status":"finished","stats":{"avg":81.4,"loss":0}}`),
			},
			up: true, msg: "3 probes: London 12 ms, Frankfurt 18 ms, New York 81 ms",
			check: func(t *testing.T, req map[string]any) {
				if req["type"] != "ping" || req["target"] != "example.com" || req["limit"] != 3.0 {
					t.Fatalf("request %v", req)
				}
				locs := req["locations"].([]any)
				if len(locs) != 2 || locs[1].(map[string]any)["magic"] != "New York" {
					t.Fatalf("locations %v", locs)
				}
				if req["measurementOptions"].(map[string]any)["packets"] != 3.0 {
					t.Fatalf("options %v", req["measurementOptions"])
				}
			}},
		{name: "ping lost", spec: Spec{Hostname: "example.com", Globalping: &Globalping{Measurement: "ping", Limit: 2}},
			results: []string{
				probe("London", `{"status":"finished","stats":{"avg":12,"loss":0}}`),
				probe("Tokyo", `{"status":"finished","stats":{"avg":null,"loss":100}}`),
			},
			msg: "1 of 2 probes failed: London 12 ms, Tokyo 100% packet loss"},
		{name: "probe offline", spec: Spec{Hostname: "example.com", Globalping: &Globalping{Measurement: "ping"}},
			results: []string{probe("Paris", `{"status":"offline"}`)},
			msg:     "1 of 1 probe failed: Paris offline"},
		{name: "http", spec: Spec{URL: "https://example.com:8443/health?x=1", Method: "head", Globalping: &Globalping{Measurement: "http"}},
			results: []string{
				probe("London", `{"status":"finished","statusCode":200,"statusCodeName":"OK","timings":{"total":120}}`),
			},
			up: true, msg: "1 probe: London 120 ms",
			check: func(t *testing.T, req map[string]any) {
				o := req["measurementOptions"].(map[string]any)
				r := o["request"].(map[string]any)
				if req["target"] != "example.com" || o["protocol"] != "HTTPS" || o["port"] != 8443.0 || r["path"] != "/health" || r["query"] != "x=1" || r["method"] != "HEAD" {
					t.Fatalf("request %v", req)
				}
			}},
		{name: "http status", spec: Spec{URL: "http://example.com/", Globalping: &Globalping{Measurement: "http"}},
			results: []string{probe("London", `{"status":"finished","statusCode":503,"statusCodeName":"Service Unavailable","timings":{"total":5}}`)},
			msg:     "1 of 1 probe failed: London HTTP 503 Service Unavailable"},
		{name: "dns", spec: Spec{Hostname: "example.com", DNSResolveType: "AAAA", Globalping: &Globalping{Measurement: "dns"}},
			results: []string{
				probe("Sydney", `{"status":"finished","answers":[{"type":"AAAA","value":"2001:db8::1"}],"timings":{"total":31}}`),
				probe("Lima", `{"status":"finished","answers":[],"timings":{"total":40}}`),
			},
			msg: "1 of 2 probes failed: Sydney 31 ms, Lima no answers",
			check: func(t *testing.T, req map[string]any) {
				q := req["measurementOptions"].(map[string]any)["query"].(map[string]any)
				if q["type"] != "AAAA" {
					t.Fatalf("query %v", q)
				}
			}},
		{name: "no probes", spec: Spec{Hostname: "example.com", Globalping: &Globalping{Measurement: "ping", Locations: []string{"Atlantis"}}},
			msg: "no Globalping probe matched the locations"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var req map[string]any
			var auth string
			polls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/v1/measurements":
					b, _ := io.ReadAll(r.Body)
					json.Unmarshal(b, &req)
					auth = r.Header.Get("Authorization")
					w.WriteHeader(http.StatusAccepted)
					io.WriteString(w, `{"id":"m1","probesCount":3}`)
				case r.Method == http.MethodGet && r.URL.Path == "/v1/measurements/m1":
					polls++
					if polls < 3 {
						io.WriteString(w, `{"id":"m1","status":"in-progress","results":[]}`)
						return
					}
					io.WriteString(w, `{"id":"m1","status":"finished","results":[`+strings.Join(tt.results, ",")+`]}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			s := tt.spec
			s.Type = "globalping"
			if err := Validate(&s); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			r := Run(context.Background(), &s, &Env{Globalping: srv.URL})
			if r.Up != tt.up || r.Message != tt.msg {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, tt.up, tt.msg)
			}
			mu.Lock()
			defer mu.Unlock()
			if want := ""; s.Globalping.Token != "" {
				want = "Bearer " + s.Globalping.Token
				if auth != want {
					t.Fatalf("Authorization %q, want %q", auth, want)
				}
			} else if auth != "" {
				t.Fatalf("Authorization %q without a token", auth)
			}
			if strings.Contains(r.Message, "secret-token") {
				t.Fatalf("message leaks the token: %q", r.Message)
			}
			if tt.check != nil {
				tt.check(t, req)
			}
		})
	}
}

func TestGlobalpingErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"type":"rate_limit_exceeded","message":"API rate limit exceeded."}}`)
	}))
	defer srv.Close()
	s := Spec{Type: "globalping", Hostname: "example.com", Globalping: &Globalping{Measurement: "ping"}}
	r := Run(context.Background(), &s, &Env{Globalping: srv.URL})
	if want := "Globalping: API rate limit exceeded. (429 Too Many Requests)"; r.Up || r.Message != want {
		t.Fatalf("got up=%v %q, want %q", r.Up, r.Message, want)
	}

	// A measurement that never finishes ends with the check's time limit.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			io.WriteString(w, `{"id":"m2"}`)
			return
		}
		io.WriteString(w, `{"id":"m2","status":"in-progress"}`)
	}))
	defer slow.Close()
	s.TimeoutMs = 300
	r = Run(context.Background(), &s, &Env{Globalping: slow.URL})
	if r.Up || !strings.Contains(r.Message, "timed out") {
		t.Fatalf("got up=%v %q, want a timeout", r.Up, r.Message)
	}

	for _, s := range []Spec{
		{Type: "globalping", Hostname: "x"},
		{Type: "globalping", Hostname: "x", Globalping: &Globalping{Measurement: "mtr"}},
		{Type: "globalping", Globalping: &Globalping{Measurement: "ping"}},
		{Type: "globalping", URL: "ftp://x", Globalping: &Globalping{Measurement: "http"}},
		{Type: "globalping", Hostname: "x", Globalping: &Globalping{Measurement: "ping", Limit: 500}},
	} {
		if Validate(&s) == nil {
			t.Fatalf("Validate(%+v) passed", s)
		}
	}
}
