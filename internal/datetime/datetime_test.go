package datetime

import (
	"testing"
	"time"
)

func TestNormalize(t *testing.T) {
	p, err := Prefs{TimeZone: " Europe/Berlin ", DateFormat: "dmy"}.Normalize()
	if err != nil || p != (Prefs{TimeZone: "Europe/Berlin", DateFormat: "dmy", Clock: "auto", WeekStart: "auto"}) {
		t.Fatalf("%+v %v", p, err)
	}
	for _, bad := range []Prefs{{TimeZone: "Mars/Olympus"}, {TimeZone: "Local"}, {DateFormat: "yy"}, {Clock: "13"}, {WeekStart: "friday"}} {
		if _, err := bad.Normalize(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	// Stored values that are no longer valid fall back field by field.
	if got := lenient([]byte(`{"timeZone":"Gone/Zone","clock":"12"}`)); got != (Prefs{TimeZone: "auto", DateFormat: "auto", Clock: "12", WeekStart: "auto"}) {
		t.Fatalf("lenient %+v", got)
	}
}

func TestMerge(t *testing.T) {
	instance := Prefs{TimeZone: "Europe/Berlin", DateFormat: "dmy", Clock: "24", WeekStart: "monday"}
	own := Prefs{TimeZone: "auto", DateFormat: "ymd", Clock: "auto", WeekStart: "sunday"}
	if got := Merge(own, instance); got != (Prefs{TimeZone: "Europe/Berlin", DateFormat: "ymd", Clock: "24", WeekStart: "sunday"}) {
		t.Fatalf("%+v", got)
	}
	if got := Merge(Prefs{}, Prefs{}); got != Auto {
		t.Fatalf("empty %+v", got)
	}
}

func TestFormat(t *testing.T) {
	at := time.Date(2026, 12, 8, 14, 5, 9, 0, time.UTC)
	cases := []struct {
		p    Prefs
		want string
	}{
		{Auto, "2026-12-08 14:05 UTC"},
		{Prefs{DateFormat: "dmy"}, "08/12/2026 14:05 UTC"},
		{Prefs{DateFormat: "mdy", Clock: "12"}, "12/08/2026 2:05 PM UTC"},
		{Prefs{DateFormat: "dmony", TimeZone: "Europe/Berlin"}, "8 Dec 2026 15:05 CET"},
		{Prefs{TimeZone: "Asia/Kolkata"}, "2026-12-08 19:35 IST"},
		// A zone without letters for its abbreviation shows its offset.
		{Prefs{TimeZone: "America/Sao_Paulo"}, "2026-12-08 11:05 UTC-03:00"},
	}
	for _, c := range cases {
		if got := c.p.Format(at); got != c.want {
			t.Errorf("%+v: %q, want %q", c.p, got, c.want)
		}
	}
	// Across a daylight-saving change: clocks in Berlin went forward at
	// 01:00 UTC on 29 March 2026.
	berlin := Prefs{TimeZone: "Europe/Berlin"}
	if got := berlin.Format(time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC)); got != "2026-03-29 01:30 CET" {
		t.Errorf("before %q", got)
	}
	if got := berlin.Format(time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC)); got != "2026-03-29 03:30 CEST" {
		t.Errorf("after %q", got)
	}
	if got := (Prefs{Clock: "12"}).FormatClock(at); got != "2:05 PM" {
		t.Errorf("clock %q", got)
	}
	if berlin.ZoneName() != "Europe/Berlin" || Auto.ZoneName() != "UTC" {
		t.Errorf("zone names %q %q", berlin.ZoneName(), Auto.ZoneName())
	}
}
