package vulnerabilities

import (
	"testing"
	"time"
)

func TestFullScanSlots(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data")
	}
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		name, mode, clock string
		day               int
		loc               *time.Location
		now               string
		last, next        string
	}{
		{"daily, after today's time", "daily", "03:00", 0, time.UTC, "2026-12-09T10:00:00Z", "2026-12-09T03:00:00Z", "2026-12-10T03:00:00Z"},
		{"daily, before today's time", "daily", "03:00", 0, time.UTC, "2026-12-09T02:59:00Z", "2026-12-08T03:00:00Z", "2026-12-09T03:00:00Z"},
		{"daily, exactly at it", "daily", "03:00", 0, time.UTC, "2026-12-09T03:00:00Z", "2026-12-09T03:00:00Z", "2026-12-10T03:00:00Z"},
		// 03:00 in Berlin is 02:00 UTC in winter.
		{"daily, in the instance time zone", "daily", "03:00", 0, berlin, "2026-12-09T02:30:00Z", "2026-12-09T02:00:00Z", "2026-12-10T02:00:00Z"},
		// 2026-12-09 is a Wednesday; Sundays are the 6th and the 13th.
		{"weekly on Sunday", "weekly", "22:30", 0, time.UTC, "2026-12-09T10:00:00Z", "2026-12-06T22:30:00Z", "2026-12-13T22:30:00Z"},
		{"weekly on today, later", "weekly", "22:30", 3, time.UTC, "2026-12-09T10:00:00Z", "2026-12-02T22:30:00Z", "2026-12-09T22:30:00Z"},
		// Daylight saving: 03:00 in Berlin is 01:00 UTC in summer.
		{"daily across a clock change", "daily", "03:00", 0, berlin, "2026-03-29T12:00:00Z", "2026-03-29T01:00:00Z", "2026-03-30T01:00:00Z"},
	} {
		last, next := fullScanSlots(c.mode, c.clock, c.day, c.loc, at(c.now))
		if last == nil || next == nil || !last.Equal(at(c.last)) || !next.Equal(at(c.next)) {
			t.Errorf("%s: %v %v", c.name, last, next)
		}
	}
	if last, next := fullScanSlots("off", "03:00", 0, time.UTC, time.Now()); last != nil || next != nil {
		t.Fatal("off has a schedule")
	}
	if last, _ := fullScanSlots("daily", "3am", 0, time.UTC, time.Now()); last != nil {
		t.Fatal("a bad time has a schedule")
	}
}

func TestFullScanStagger(t *testing.T) {
	// Ten minutes apart, closer for many servers so a round fits in three
	// hours.
	if staggerOffset(0, 5) != 0 || staggerOffset(1, 5) != 10*time.Minute || staggerOffset(4, 5) != 40*time.Minute {
		t.Fatal("small round")
	}
	if got := staggerOffset(99, 100); got >= 3*time.Hour || got < 2*time.Hour {
		t.Fatalf("100 servers: last at %v", got)
	}
	if staggerOffset(0, 1) != 0 {
		t.Fatal("one server")
	}
	// One pass may start enough scans for a round to fit in three hours.
	for n, want := range map[int]int{0: 1, 1: 1, 36: 1, 37: 2, 100: 3} {
		if got := passBudget(n); got != want {
			t.Errorf("passBudget(%d) = %d, want %d", n, got, want)
		}
	}
}

func TestFullScanTurn(t *testing.T) {
	slot := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	ptr := func(t time.Time) *time.Time { return &t }
	for _, c := range []struct {
		name               string
		offset             time.Duration
		now                time.Time
		attempted, scanned *time.Time
		want               string
	}{
		{"its turn", 0, slot.Add(time.Minute), nil, nil, "scan"},
		{"before its turn", 20 * time.Minute, slot.Add(10 * time.Minute), nil, nil, "wait"},
		{"handled this round", 0, slot.Add(time.Hour), ptr(slot.Add(time.Minute)), nil, "done"},
		{"handled last round", 0, slot.Add(time.Hour), ptr(slot.Add(-23 * time.Hour)), ptr(slot.Add(-23 * time.Hour)), "scan"},
		{"scanned two hours before its turn", 0, slot.Add(time.Minute), nil, ptr(slot.Add(-2 * time.Hour)), "recent"},
		{"scanned seven hours before its turn", 0, slot.Add(time.Minute), nil, ptr(slot.Add(-7 * time.Hour)), "scan"},
		{"scanned after the round started", 30 * time.Minute, slot.Add(40 * time.Minute), nil, ptr(slot.Add(5 * time.Minute)), "recent"},
	} {
		if got := fullScanTurn(slot, c.offset, c.now, c.attempted, c.scanned); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
