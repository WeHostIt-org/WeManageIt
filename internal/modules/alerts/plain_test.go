package alerts

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/datetime"
)

// secretWords are what a public message must never contain.
var secretWords = []string{"503", "HTTP", "200 OK", "vantage", "STAFF01", "panel.example.org", "wemanageit.example.org", "71 ms", "Runbook", "deployed", "prod-01"}

func uptimeNote(typ, event, title string) Notification {
	start := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	end := start.Add(64 * time.Minute)
	n := Notification{Event: event, Alert: Alert{ID: 7, Type: typ, Level: "critical", ResourceKind: "monitor", ResourceID: "prod-01-id", ResourceName: "Panel",
		Environment: "prod-01", Title: title, Message: "Up again: 200 OK", StartedAt: start,
		Details: map[string]string{"Checks": "https://panel.example.org/", "Result": "HTTP 503 (verified by 3 of 3 vantage points: STAFF01)", "Response time": "71 ms"}},
		Links:   []Link{{Kind: "open", Label: "Open", URL: "https://wemanageit.example.org/#Alerts"}, {Kind: "runbook", Label: "Runbook: x", URL: "https://wemanageit.example.org/r"}},
		Changes: []string{"deployed shop"}, Dates: datetime.Prefs{}}
	if event == "resolve" {
		n.Alert.ResolvedAt = &end
	}
	return n
}

// TestPlainMessages: a chat Channel's uptime messages reveal nothing
// internal, whatever the kind's payload looks like.
func TestPlainMessages(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	}))
	defer srv.Close()
	m := &Module{Client: srv.Client(), RunbookLink: func(context.Context, string, string) (string, string) {
		return "x", "https://wemanageit.example.org/r"
	}}
	off := false
	for _, c := range []struct{ typ, event, title, want string }{
		{UptimeMonitor, "open", "Panel is down", "Panel is down"},
		{UptimeMonitor, "open", "Panel is still down", "still unavailable"},
		{UptimeMonitor, "resolve", "Panel is down", "unavailable for 1 hour 4 minutes"},
		{UptimeCertificate, "open", "The certificate for Panel expires in 7 days", "expires in 7 days"},
		{UptimeCertificate, "open", "The certificate for Panel has expired", "Some visitors"},
		{UptimeCertificate, "resolve", "The certificate for Panel expires in 7 days", "renewal complete"},
		{UptimePath, "open", "WeManageIt cannot reach Panel", "The service itself is working"},
		{UptimePath, "resolve", "WeManageIt cannot reach Panel", "not affected"},
		{UptimeCore, "open", "STAFF01 cannot reach WeManageIt", "monitoring is having trouble"},
		{UptimeCore, "resolve", "STAFF01 reaches WeManageIt again", "back to normal"},
	} {
		for _, a := range []Alerter{
			{Kind: "discord", Destination: Destination{URL: srv.URL}},
			{Kind: "slack", Destination: Destination{URL: srv.URL}},
			{Kind: "webhook", Destination: Destination{URL: srv.URL}, TechnicalDetails: &off},
		} {
			got = ""
			if err := m.send(context.Background(), a, uptimeNote(c.typ, c.event, c.title)); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(got, c.want) {
				t.Errorf("%s %s %s: %q lacks %q", a.Kind, c.typ, c.event, got, c.want)
			}
			for _, w := range secretWords {
				if strings.Contains(got, w) {
					t.Errorf("%s %s %s reveals %q: %s", a.Kind, c.typ, c.event, w, got)
				}
			}
		}
	}
	// With details, and for people's own contact methods, nothing is left out.
	on := true
	for _, send := range []func() error{
		func() error {
			return m.send(context.Background(), Alerter{Kind: "discord", Destination: Destination{URL: srv.URL}, TechnicalDetails: &on}, uptimeNote(UptimeMonitor, "resolve", "Panel is down"))
		},
		func() error {
			return Send(context.Background(), srv.Client(), Alerter{Kind: "discord", Destination: Destination{URL: srv.URL}}, uptimeNote(UptimeMonitor, "resolve", "Panel is down"))
		},
	} {
		if err := send(); err != nil || !strings.Contains(got, "STAFF01") {
			t.Fatalf("details missing: %v %s", err, got)
		}
	}
	// Other alert types and a template's own text are left alone.
	n := uptimeNote(ContainerState, "open", "Container stopped: web")
	if p := Plain(n); p.Plain || len(p.Alert.Details) != 3 {
		t.Fatalf("a container alert changed: %+v", p)
	}
	n = uptimeNote(UptimeMonitor, "open", "Panel is down")
	n.Title, n.Body = "Heads up", "We know."
	if p := Plain(n); p.Title != "Heads up" || p.Body != "We know." || len(p.Links) != 0 {
		t.Fatalf("a template's text changed: %+v", p)
	}
}

func TestDetailedDefault(t *testing.T) {
	for kind, want := range map[string]bool{"discord": false, "slack": false, "telegram": false, "teams": false, "chatops": true, "webhook": true, "email": true, "ntfy": true, "pagerduty": true} {
		if got := detailed(Alerter{Kind: kind}); got != want {
			t.Errorf("%s: %v, want %v", kind, got, want)
		}
	}
}
