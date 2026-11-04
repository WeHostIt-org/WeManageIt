package maintenance

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/robfig/cron/v3"
)

// Schedule is when a window is on: Uptime Kuma's strategies, evaluated in
// Timezone. Planned maintenance (uptime) and change freezes share it.
type Schedule struct {
	// Strategy is manual (on while Active), single (from Starts to Ends),
	// recurring-interval (every IntervalDays from Starts),
	// recurring-weekday, recurring-day-of-month, or cron (Cron, lasting
	// DurationMinutes).
	Strategy string `json:"strategy"`
	Active   bool   `json:"active"`
	Timezone string `json:"timezone"`
	// Starts and Ends bound the window (single) or the dates a recurring
	// window applies (either may be null).
	Starts *time.Time `json:"starts"`
	Ends   *time.Time `json:"ends"`
	// StartTime and EndTime are HH:MM in the time zone for recurring
	// windows; an end before the start crosses midnight.
	StartTime       string `json:"startTime"`
	EndTime         string `json:"endTime"`
	Weekdays        []int  `json:"weekdays"`
	DaysOfMonth     []int  `json:"daysOfMonth"`
	IntervalDays    int    `json:"intervalDays"`
	Cron            string `json:"cron"`
	DurationMinutes int    `json:"durationMinutes"`
}

// Occurrence is one period a schedule is on.
type Occurrence struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// manualSpan is how far ahead a manual window that is on reaches.
const manualSpan = 100 * 365 * 24 * time.Hour

// Span is the occurrence of s that contains t, or the next one after t.
// ok is false when there is none within a year.
func (s Schedule) Span(t time.Time) (from, to time.Time, ok bool) {
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		loc = time.UTC
	}
	switch s.Strategy {
	case "manual":
		if s.Active {
			return t, t.Add(manualSpan), true
		}
		return
	case "single":
		if s.Starts == nil || s.Ends == nil || !s.Ends.After(t) {
			return
		}
		return *s.Starts, *s.Ends, true
	case "cron":
		sched, err := cronParser.Parse(s.Cron)
		if err != nil || s.DurationMinutes <= 0 {
			return
		}
		d := time.Duration(s.DurationMinutes) * time.Minute
		local := t.In(loc)
		if n := sched.Next(local.Add(-d)); !n.After(local) {
			if from, to, ok = s.bound(n, n.Add(d), t); ok {
				return
			}
		}
		n := sched.Next(local)
		if n.IsZero() {
			return
		}
		return s.bound(n, n.Add(d), t)
	}
	start, err1 := time.Parse("15:04", s.StartTime)
	end, err2 := time.Parse("15:04", s.EndTime)
	if err1 != nil || err2 != nil {
		return
	}
	length := end.Sub(start)
	if length <= 0 {
		length += 24 * time.Hour
	}
	local := t.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -1)
	for i := 0; i < 400; i++ {
		d := day.AddDate(0, 0, i)
		if s.matches(d, loc) {
			b := time.Date(d.Year(), d.Month(), d.Day(), start.Hour(), start.Minute(), 0, 0, loc)
			e := b.Add(length)
			if e.After(t) {
				if from, to, ok = s.bound(b, e, t); ok {
					return
				}
			}
		}
	}
	return
}

// bound keeps an occurrence inside the schedule's date range.
func (s Schedule) bound(from, to, t time.Time) (time.Time, time.Time, bool) {
	if s.Ends != nil && !from.Before(*s.Ends) {
		return from, to, false
	}
	if s.Starts != nil && to.Before(*s.Starts) {
		return from, to, false
	}
	return from, to, to.After(t)
}

func (s Schedule) matches(d time.Time, loc *time.Location) bool {
	switch s.Strategy {
	case "recurring-weekday":
		return slices.Contains(s.Weekdays, int(d.Weekday()))
	case "recurring-day-of-month":
		last := time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, loc).Day()
		return slices.Contains(s.DaysOfMonth, d.Day()) || (slices.Contains(s.DaysOfMonth, -1) && d.Day() == last)
	case "recurring-interval":
		if s.Starts == nil || s.IntervalDays <= 0 {
			return false
		}
		st := s.Starts.In(loc)
		first := time.Date(st.Year(), st.Month(), st.Day(), 0, 0, 0, 0, loc)
		days := int(d.Sub(first).Hours()/24 + 0.5)
		return days >= 0 && days%s.IntervalDays == 0
	}
	return false
}

// On reports whether the schedule covers t.
func (s Schedule) On(t time.Time) bool {
	if s.Strategy != "manual" && !s.Active {
		return false
	}
	from, to, ok := s.Span(t)
	return ok && !from.After(t) && to.After(t)
}

// Occurrences lists the periods the schedule is on that overlap [from,
// to), at most limit of them. A manual window that is on is one period
// from `from` to `to`.
func (s Schedule) Occurrences(from, to time.Time, limit int) []Occurrence {
	out := []Occurrence{}
	if s.Strategy != "manual" && !s.Active {
		return out
	}
	if s.Strategy == "manual" {
		if s.Active {
			out = append(out, Occurrence{From: from, To: to})
		}
		return out
	}
	t := from
	for len(out) < limit && t.Before(to) {
		a, b, ok := s.Span(t)
		if !ok || !a.Before(to) {
			break
		}
		if n := len(out); n == 0 || !out[n-1].From.Equal(a) {
			out = append(out, Occurrence{From: a, To: b})
		}
		if !b.After(t) {
			break
		}
		t = b
	}
	return out
}

// Validate checks the schedule and fills defaults (UTC, empty lists).
func (s *Schedule) Validate() error {
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "Local" {
		return errors.New("Unknown time zone")
	}
	if s.Weekdays == nil {
		s.Weekdays = []int{}
	}
	if s.DaysOfMonth == nil {
		s.DaysOfMonth = []int{}
	}
	recurring := func() error {
		if !clock.MatchString(s.StartTime) || !clock.MatchString(s.EndTime) {
			return errors.New("Give start and end times as HH:MM")
		}
		if s.StartTime == s.EndTime {
			return errors.New("The window must last longer than zero minutes")
		}
		if s.Starts != nil && s.Ends != nil && !s.Ends.After(*s.Starts) {
			return errors.New("The date range must end after it starts")
		}
		return nil
	}
	switch s.Strategy {
	case "manual":
	case "single":
		if s.Starts == nil || s.Ends == nil || !s.Ends.After(*s.Starts) {
			return errors.New("A single window needs a start and a later end")
		}
	case "recurring-interval":
		if s.IntervalDays < 1 || s.IntervalDays > 3650 || s.Starts == nil {
			return errors.New("Repeat every 1 to 3650 days from a start date")
		}
		return recurring()
	case "recurring-weekday":
		if len(s.Weekdays) == 0 {
			return errors.New("Choose at least one weekday")
		}
		for _, d := range s.Weekdays {
			if d < 0 || d > 6 {
				return errors.New("Weekdays are 0 (Sunday) to 6")
			}
		}
		return recurring()
	case "recurring-day-of-month":
		if len(s.DaysOfMonth) == 0 {
			return errors.New("Choose at least one day of the month")
		}
		for _, d := range s.DaysOfMonth {
			if d != -1 && (d < 1 || d > 31) {
				return errors.New("Days of the month are 1 to 31, or -1 for the last day")
			}
		}
		return recurring()
	case "cron":
		if _, err := cronParser.Parse(s.Cron); err != nil {
			return fmt.Errorf("Invalid cron expression: %v", err)
		}
		if s.DurationMinutes < 1 || s.DurationMinutes > 30*24*60 {
			return errors.New("A cron window lasts 1 minute to 30 days")
		}
	default:
		return errors.New("Choose a strategy: manual, single, recurring-interval, recurring-weekday, recurring-day-of-month or cron")
	}
	return nil
}
