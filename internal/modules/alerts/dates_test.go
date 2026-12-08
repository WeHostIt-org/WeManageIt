package alerts

import (
	"strings"
	"testing"
	"time"

	"wemanageit/internal/datetime"
)

// TestNotificationDates writes the time in a message with the recipient's
// date and time preferences, and UTC with an ISO date by default.
func TestNotificationDates(t *testing.T) {
	started := time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC)
	n := Notification{Event: "open", Alert: Alert{Title: "Disk full", Message: "Disk is 95% full", StartedAt: started}}
	if body := n.body(); !strings.Contains(body, "Time: 2026-03-29 01:30 UTC") {
		t.Fatalf("default %q", body)
	}
	n.Dates = datetime.Prefs{TimeZone: "Europe/Berlin", DateFormat: "dmony", Clock: "12"}
	if body := n.body(); !strings.Contains(body, "Time: 29 Mar 2026 3:30 AM CEST") {
		t.Fatalf("Berlin %q", body)
	}
	if chatTime(n) != "29 Mar 2026 3:30 AM CEST" {
		t.Fatalf("chat %q", chatTime(n))
	}
	// A resolved alert shows when it was resolved.
	resolved := started.Add(26 * time.Hour)
	n.Event, n.Alert.ResolvedAt = "resolve", &resolved
	n.Dates = datetime.Prefs{DateFormat: "mdy"}
	if !strings.Contains(n.body(), "Time: 03/30/2026 03:30 UTC") {
		t.Fatalf("resolved %q", n.body())
	}
}
