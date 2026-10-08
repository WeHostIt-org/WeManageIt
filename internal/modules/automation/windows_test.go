package automation

import (
	"testing"
	"time"
)

func TestChangeWindows(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	weekdays := []Window{{Days: []string{"mon", "tue", "wed", "thu", "fri"}, Start: "09:00", End: "17:00"}}
	overnight := []Window{{Days: []string{"sat"}, Start: "22:00", End: "02:00"}}
	for _, c := range []struct {
		windows []Window
		zone    string
		when    string
		want    bool
	}{
		{nil, "UTC", "2026-10-05T03:00:00Z", true},
		{weekdays, "UTC", "2026-10-05T09:00:00Z", true},  // Monday, start inclusive
		{weekdays, "UTC", "2026-10-05T17:00:00Z", false}, // end exclusive
		{weekdays, "UTC", "2026-10-04T12:00:00Z", false}, // Sunday
		// 07:30 UTC is 09:30 in Berlin (CEST).
		{weekdays, "Europe/Berlin", "2026-10-05T07:30:00Z", true},
		{weekdays, "Europe/Berlin", "2026-10-05T15:30:00Z", false},
		{overnight, "UTC", "2026-10-03T23:00:00Z", true},  // Saturday night
		{overnight, "UTC", "2026-10-04T01:59:00Z", true},  // into Sunday
		{overnight, "UTC", "2026-10-04T02:00:00Z", false}, // window over
		{overnight, "UTC", "2026-10-03T21:59:00Z", false},
		{weekdays, "Not/AZone", "2026-10-05T12:00:00Z", false},
	} {
		if got := open(c.windows, c.zone, at(c.when)); got != c.want {
			t.Errorf("%v %s %s: got %v", c.windows, c.zone, c.when, got)
		}
	}
}

func TestValidateAutomation(t *testing.T) {
	for _, in := range []Input{
		{PollMinutes: 2000},
		{ReconcileMinutes: 2},
		{Timezone: "Mars/Olympus"},
		{Windows: []Window{{Days: []string{"mon"}, Start: "9:00", End: "17:00"}}},
		{Windows: []Window{{Days: []string{"funday"}, Start: "09:00", End: "17:00"}}},
		{Windows: []Window{{Days: []string{"mon"}, Start: "09:00", End: "09:00"}}},
		{Windows: []Window{{Start: "09:00", End: "10:00"}}},
	} {
		if err := validate(&in); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
	in := Input{PollMinutes: 5, Windows: []Window{{Days: []string{"MON"}, Start: "23:00", End: "01:00"}}}
	if err := validate(&in); err != nil || in.Timezone != "UTC" || in.Windows[0].Days[0] != "mon" {
		t.Fatalf("%+v %v", in, err)
	}
}
