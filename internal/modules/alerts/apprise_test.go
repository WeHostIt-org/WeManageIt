package alerts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAppriseType(t *testing.T) {
	for _, c := range []struct{ event, level, want string }{
		{"open", "info", "info"},
		{"open", "warning", "warning"},
		{"open", "critical", "failure"},
		{"escalate", "critical", "failure"},
		{"resolve", "critical", "success"},
		{"acknowledge", "critical", "info"},
		{"test", "warning", "info"},
		{"open", "", "info"},
	} {
		if got := appriseType(Notification{Event: c.event, Alert: Alert{Level: c.level}}); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.event, c.level, got, c.want)
		}
	}
}

func TestApprisePayload(t *testing.T) {
	n := Notification{Event: "open", Alert: Alert{Level: "critical", Title: "Disk full on db1", Message: "/var is 99% full", StartedAt: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)},
		Links: []Link{{Kind: "open", Label: "Open", URL: "https://wmi.example/#incident/42"}}}
	p := apprisePayload(n, Destination{URL: "http://apprise:8000/notify", Targets: "matrix://u:p@m.example/!r,\n signal://s.example/+1555"})
	if p["title"] != "🔴 CRITICAL: Disk full on db1" || p["type"] != "failure" || p["format"] != "text" {
		t.Errorf("payload %v", p)
	}
	if body := p["body"].(string); !strings.HasPrefix(body, "/var is 99% full\n") || !strings.HasSuffix(body, "\nOpen: https://wmi.example/#incident/42") {
		t.Errorf("body %q", body)
	}
	if p["urls"] != "matrix://u:p@m.example/!r,signal://s.example/+1555" {
		t.Errorf("urls %v", p["urls"])
	}
	if _, ok := p["tag"]; ok {
		t.Error("tag without one set")
	}
	p = apprisePayload(Notification{Event: "resolve", Alert: Alert{Level: "warning", Title: "x"}}, Destination{URL: "http://apprise:8000/notify/alerts", Tag: " devops, oncall "})
	if p["tag"] != "devops, oncall" || p["type"] != "success" || p["urls"] != nil {
		t.Errorf("keyed payload %v", p)
	}
}

func TestCheckApprise(t *testing.T) {
	ok := []Destination{
		{URL: "http://apprise:8000/notify/alerts"},
		{URL: "http://wmi:pw@apprise:8000/notify/alerts", Tag: "devops after-hours, oncall"},
		{URL: "https://apprise.example/sub/notify/", Targets: "msteams://a/b/c gotify://g.example/token"},
		{URL: "http://apprise:8000/notify/key", Targets: "mailto://x"},
	}
	for _, d := range ok {
		if err := ValidateDestination("apprise", d); err != nil {
			t.Errorf("%+v: %v", d, err)
		}
	}
	for d, want := range map[*Destination]string{
		{URL: "http://apprise:8000/notify"}:                                     "needs Apprise URLs",
		{URL: "http://apprise:8000/notify", Targets: "json://h", Tag: "a"}:      "saved configuration",
		{URL: "http://apprise:8000/notify/k", Targets: "not a url secret-word"}: "look like",
		{URL: "http://apprise:8000/notify/k", Tag: "bad;tag"}:                   "A tag",
		{URL: "ftp://apprise/notify/k"}:                                         "http or https",
	} {
		err := ValidateDestination("apprise", *d)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", *d, err, want)
		}
		if err != nil && strings.Contains(err.Error(), "secret-word") {
			t.Errorf("the error echoes a target: %v", err)
		}
	}
	if err := ValidateDestination("ntfy", Destination{URL: "https://ntfy.example/t", Tag: "x"}); err == nil {
		t.Error("ntfy accepted a tag")
	}
}

func TestRedactURLs(t *testing.T) {
	got := RedactURLs(`HTTP 424 failed: matrix://ada:hunter2@m.example/!room, signal://s.example/+1555 and https://x:y@h/notify`)
	if strings.Contains(got, "hunter2") || strings.Contains(got, "+1555") || strings.Contains(got, "x:y") || got != "HTTP 424 failed: [url] [url] and [url]" {
		t.Errorf("redacted %q", got)
	}
}

// Delivery to an Apprise API: the request, its Basic Auth from the
// address, and an error that does not echo the Apprise URLs it got back.
func TestAppriseSend(t *testing.T) {
	var got struct {
		path, user, pass string
		body             map[string]any
	}
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.URL.Path
		got.user, got.pass, _ = r.BasicAuth()
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got.body)
		if fail {
			w.WriteHeader(424)
			_, _ = w.Write([]byte("Failed to send to matrix://ada:hunter2@m.example/!room"))
		}
	}))
	defer srv.Close()
	address := strings.Replace(srv.URL, "http://", "http://wmi:pw123@", 1) + "/notify/alerts"
	a := Alerter{Name: "apprise", Kind: "apprise", Destination: Destination{URL: address, Tag: "oncall"}}
	n := Notification{Event: "open", Alert: Alert{Level: "warning", Title: "CPU high", StartedAt: time.Now()}}
	if err := Send(context.Background(), srv.Client(), a, n); err != nil {
		t.Fatal(err)
	}
	if got.path != "/notify/alerts" || got.user != "wmi" || got.pass != "pw123" || got.body["type"] != "warning" || got.body["tag"] != "oncall" || got.body["title"] != "⚠️ WARNING: CPU high" {
		t.Errorf("request %+v", got)
	}
	fail = true
	err := Send(context.Background(), srv.Client(), a, n)
	if err == nil || strings.Contains(err.Error(), "hunter2") || !strings.Contains(err.Error(), "HTTP 424") {
		t.Errorf("error %v", err)
	}
}
