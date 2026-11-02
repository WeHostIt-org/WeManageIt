package maintenance

import (
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func ptr(t time.Time) *time.Time { return &t }

func TestScheduleOccurrences(t *testing.T) {
	cases := []struct {
		name     string
		s        Schedule
		from, to string
		want     []string // occurrence starts, RFC3339 in UTC
	}{
		{"weekday", Schedule{Strategy: "recurring-weekday", Active: true, Timezone: "UTC", Weekdays: []int{1, 3}, StartTime: "22:00", EndTime: "02:00"},
			"2026-11-02T00:00:00Z", "2026-11-09T00:00:00Z", []string{"2026-11-02T22:00:00Z", "2026-11-04T22:00:00Z"}},
		// Toronto leaves daylight saving time on 1 November 2026: the
		// 09:00 local start moves from 13:00 to 14:00 UTC.
		{"across DST", Schedule{Strategy: "recurring-weekday", Active: true, Timezone: "America/Toronto", Weekdays: []int{6, 0}, StartTime: "09:00", EndTime: "10:00"},
			"2026-10-31T00:00:00Z", "2026-11-02T00:00:00Z", []string{"2026-10-31T13:00:00Z", "2026-11-01T14:00:00Z"}},
		{"last day of month", Schedule{Strategy: "recurring-day-of-month", Active: true, Timezone: "UTC", DaysOfMonth: []int{-1}, StartTime: "02:00", EndTime: "03:00"},
			"2027-01-15T00:00:00Z", "2027-04-01T00:00:00Z", []string{"2027-01-31T02:00:00Z", "2027-02-28T02:00:00Z", "2027-03-31T02:00:00Z"}},
		{"cron", Schedule{Strategy: "cron", Active: true, Timezone: "UTC", Cron: "0 1 * * *", DurationMinutes: 60},
			"2026-11-02T00:30:00Z", "2026-11-05T00:00:00Z", []string{"2026-11-02T01:00:00Z", "2026-11-03T01:00:00Z", "2026-11-04T01:00:00Z"}},
		{"cron in progress", Schedule{Strategy: "cron", Active: true, Timezone: "UTC", Cron: "0 1 * * *", DurationMinutes: 120},
			"2026-11-02T02:00:00Z", "2026-11-03T00:00:00Z", []string{"2026-11-02T01:00:00Z"}},
		{"single", Schedule{Strategy: "single", Active: true, Starts: ptr(at("2026-11-26T00:00:00Z")), Ends: ptr(at("2026-11-30T08:00:00Z"))},
			"2026-11-01T00:00:00Z", "2026-12-01T00:00:00Z", []string{"2026-11-26T00:00:00Z"}},
		{"bounded", Schedule{Strategy: "recurring-weekday", Active: true, Timezone: "UTC", Weekdays: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "00:00", EndTime: "01:00",
			Starts: ptr(at("2026-11-03T00:00:00Z")), Ends: ptr(at("2026-11-05T00:00:00Z"))},
			"2026-11-01T00:00:00Z", "2026-11-10T00:00:00Z", []string{"2026-11-03T00:00:00Z", "2026-11-04T00:00:00Z"}},
		{"inactive", Schedule{Strategy: "single", Starts: ptr(at("2026-11-26T00:00:00Z")), Ends: ptr(at("2026-11-30T08:00:00Z"))},
			"2026-11-01T00:00:00Z", "2026-12-01T00:00:00Z", nil},
		{"manual on", Schedule{Strategy: "manual", Active: true},
			"2026-11-01T00:00:00Z", "2026-12-01T00:00:00Z", []string{"2026-11-01T00:00:00Z"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.s.Occurrences(at(c.from), at(c.to), 100)
			if len(got) != len(c.want) {
				t.Fatalf("got %v, want starts %v", got, c.want)
			}
			for i, o := range got {
				if !o.From.UTC().Equal(at(c.want[i])) || !o.To.After(o.From) {
					t.Errorf("occurrence %d: %v–%v, want start %s", i, o.From.UTC(), o.To.UTC(), c.want[i])
				}
			}
		})
	}
	daily := Schedule{Strategy: "recurring-weekday", Active: true, Timezone: "UTC", Weekdays: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "00:00", EndTime: "01:00"}
	if got := daily.Occurrences(at("2026-11-01T00:00:00Z"), at("2027-11-01T00:00:00Z"), 5); len(got) != 5 {
		t.Fatalf("limit: got %d", len(got))
	}
}

func TestScheduleValidate(t *testing.T) {
	bad := []Schedule{
		{Strategy: "single"},
		{Strategy: "recurring-weekday", Weekdays: []int{7}, StartTime: "01:00", EndTime: "02:00"},
		{Strategy: "recurring-weekday", Weekdays: []int{1}, StartTime: "1:00", EndTime: "02:00"},
		{Strategy: "cron", Cron: "not cron", DurationMinutes: 10},
		{Strategy: "manual", Timezone: "Mars/Olympus"},
		{Strategy: "sometimes"},
	}
	for _, s := range bad {
		if err := s.Validate(); err == nil {
			t.Errorf("%+v: accepted", s)
		}
	}
	ok := Schedule{Strategy: "recurring-weekday", Weekdays: []int{1}, StartTime: "23:00", EndTime: "01:00"}
	if err := ok.Validate(); err != nil || ok.Timezone != "UTC" || ok.DaysOfMonth == nil {
		t.Fatalf("%v %+v", err, ok)
	}
}
