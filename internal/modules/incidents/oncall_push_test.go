package incidents

import (
	"testing"
	"time"
)

// Someone unavailable is covered by the next person of the rotation, who
// comes back exactly when the span ends, also across a clock change; an
// override by someone unavailable does not count.
func TestUnavailablePeopleAreCovered(t *testing.T) {
	loc := mustZone(t, "Europe/London")
	l := Layer{ID: "l", Rotation: "daily", Handoff: time.Date(2026, 3, 27, 9, 0, 0, 0, loc), Participants: []string{"a", "b", "c"}}
	day := func(d, h int) time.Time { return time.Date(2026, 3, d, h, 0, 0, 0, loc) }
	// b is on call from the 28th 09:00 to the 29th 09:00, 23 hours.
	r := roster{loc: loc, layers: []Layer{l}, away: []Unavailable{{UserID: "b", Starts: day(28, 12), Ends: day(29, 6)}}}
	for _, c := range []struct {
		at   time.Time
		want string
	}{{day(28, 11), "b"}, {day(28, 12), "c"}, {day(29, 5), "c"}, {day(29, 6), "b"}, {day(29, 9), "c"}} {
		if got := r.mustAt(t, c.at); got != c.want {
			t.Errorf("at %s: %q, want %q", c.at, got, c.want)
		}
	}
	if got := r.after(day(28, 10), "b"); got != "c" {
		t.Errorf("after b comes %q", got)
	}
	r.overrides = []Override{{UserID: "b", Starts: day(28, 12), Ends: day(28, 20)}}
	if got := r.mustAt(t, day(28, 13)); got != "c" {
		t.Errorf("an unavailable person's override holds: %q", got)
	}
	r.away = append(r.away, Unavailable{UserID: "a", Starts: day(28, 12), Ends: day(29, 6)}, Unavailable{UserID: "c", Starts: day(28, 12), Ends: day(29, 6)})
	if got := r.mustAt(t, day(28, 13)); got != "" {
		t.Errorf("everyone is unavailable, yet %q is on call", got)
	}
	if !(roster{loc: loc, layers: []Layer{l}}).covers("b", day(28, 9), day(29, 9)) || r.covers("b", day(28, 9), day(29, 9)) {
		t.Error("covers does not follow the schedule")
	}
}

// Office hours are local to their zone, whatever the clocks do.
func TestOfficeHoursFollowTheZone(t *testing.T) {
	mustZone(t, "America/New_York")
	s := Settings{OfficeTimezone: "America/New_York"}
	if err := s.checkOffice(); err != nil || s.OfficeStart != "08:00" || s.OfficeEnd != "20:00" {
		t.Fatalf("defaults %+v %v", s, err)
	}
	for at, off := range map[time.Time]bool{
		time.Date(2026, 1, 14, 12, 59, 0, 0, time.UTC): true,  // 07:59 EST
		time.Date(2026, 1, 14, 13, 0, 0, 0, time.UTC):  false, // 08:00 EST
		time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC):  false, // 08:00 EDT
		time.Date(2026, 7, 16, 0, 0, 0, 0, time.UTC):   true,  // 20:00 EDT
		time.Date(2026, 7, 18, 16, 0, 0, 0, time.UTC):  true,  // a Saturday
	} {
		if s.offHours(at) != off {
			t.Errorf("%s is off-hours: %v, want %v", at, !off, off)
		}
	}
	for _, bad := range []Settings{{OfficeStart: "20:00", OfficeEnd: "08:00"}, {OfficeStart: "8"}, {OfficeTimezone: "Mars/Base"}} {
		if bad.checkOffice() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestLoads(t *testing.T) {
	s := Settings{OfficeWeekends: true}
	if err := s.checkOffice(); err != nil {
		t.Fatal(err)
	}
	noon := time.Date(2026, 6, 3, 12, 0, 0, 0, time.UTC)
	ack := func(d time.Duration) *time.Time { at := noon.Add(d); return &at }
	got := loads([]pagedRow{
		{user: "ann", incident: "1", at: noon, acknowledged: ack(time.Minute)},
		{user: "ann", incident: "1", at: noon.Add(30 * time.Second)},
		{user: "ann", incident: "2", at: noon.Add(12 * time.Hour), failed: true},
		{user: "ben", incident: "2", at: noon},
	}, s)
	if len(got) != 2 || got[0] != (PersonLoad{Username: "ann", Pages: 3, Incidents: 2, OffHours: 1, OffHoursIncidents: 1, Acknowledged: 1, MedianTTA: 60, Failed: 1}) || got[1].Username != "ben" {
		t.Fatalf("loads %+v", got)
	}
}

func TestPageStages(t *testing.T) {
	at := time.Now()
	for want, p := range map[string]PageDelivery{
		"queued": {State: "scheduled"}, "retrying": {State: "failed"}, "failed": {State: "exhausted"}, "sent": {State: "sent"},
		"delivered": {State: "sent", DeliveredAt: &at}, "acknowledged": {State: "sent", DeliveredAt: &at, AcknowledgedAt: &at}, "cancelled": {State: "cancelled"},
	} {
		if got := p.stage(false); got != want {
			t.Errorf("%+v is %q, want %q", p, got, want)
		}
	}
	if got := (PageDelivery{State: "scheduled"}).stage(true); got != "held" {
		t.Errorf("held page is %q", got)
	}
}
