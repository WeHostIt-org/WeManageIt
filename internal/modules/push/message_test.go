package push

import (
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/webpush"
)

func shown(t *testing.T, msg Message, detail bool) payload {
	t.Helper()
	raw := msg.payload(detail)
	if len(raw) > webpush.MaxPayload {
		t.Fatalf("a payload of %d bytes", len(raw))
	}
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMessageNamesNothingWithoutDetails(t *testing.T) {
	n := alerts.Notification{Event: "open", Alert: alerts.Alert{Type: "alert.container_state", Level: "critical", Title: "db-02.example.com is down", Message: "exit 137"},
		Links: []alerts.Link{{Kind: "open", URL: "https://manage.example.com/#Alerts"}}}
	msg := FromNotification(n, "https://manage.example.com")
	if p := shown(t, msg, false); p.Title != "Critical Alert" || strings.Contains(p.Title+p.Body, "db-02") || p.URL != "/#Alerts" {
		t.Fatalf("plain %+v", p)
	}
	if p := shown(t, msg, true); p.Title != "db-02.example.com is down" || p.Body != "exit 137" {
		t.Fatalf("detailed %+v", p)
	}
	msg.Title, msg.Body, msg.Path = strings.Repeat("é", 9000), strings.Repeat("ü", 9000), "/#"+strings.Repeat("x", 5000)
	if p := shown(t, msg, true); p.URL != "/" || p.Title == "" {
		t.Fatalf("too long %+v", p)
	}
}

func TestLinksStayInTheApp(t *testing.T) {
	for in, want := range map[string]string{
		"#My%20on-call":                       "/#My%20on-call",
		"/a?b=1#c":                            "/a?b=1#c",
		"https://manage.example.com/x":        "/x",
		"https://evil.example.net/x":          "",
		"//evil.example.net/x":                "",
		"javascript:alert(1)":                 "",
		"ftp://manage.example.com/x":          "",
		"https://manage.example.com//evil.io": "",
	} {
		if got := local(in, "https://manage.example.com"); got != want {
			t.Errorf("local(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestKinds(t *testing.T) {
	for in, want := range map[string]string{"alert.backup_run": "alert", "alert.change_freeze": "change", "approval.waiting": "approval",
		"work.issue.assigned": "work", "oncall.swap": "oncall", "gitlab.push": "other"} {
		if got := kindOf(in); got != want {
			t.Errorf("%s is %s, want %s", in, got, want)
		}
		if plainTitles[want] == "" {
			t.Errorf("%s has no title", want)
		}
	}
}
