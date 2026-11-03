// Package maintenance holds weekly maintenance windows: when changes such
// as remediation runs and package updates may start.
package maintenance

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Window is a weekly maintenance window: Days (0 is Sunday) from Start to
// End (HH:MM, End may be past midnight) in Timezone.
type Window struct {
	Name     string `json:"name"`
	Days     []int  `json:"days"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
}

var clock = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// Validate checks a list of windows.
func Validate(windows []Window) error {
	if len(windows) > 32 {
		return errors.New("Use at most 32 maintenance windows")
	}
	for _, w := range windows {
		if strings.TrimSpace(w.Name) == "" || len(w.Name) > 80 || !clock.MatchString(w.Start) || !clock.MatchString(w.End) || w.Start == w.End || len(w.Days) == 0 {
			return errors.New("Each maintenance window needs a name, days and start and end times (HH:MM)")
		}
		for _, d := range w.Days {
			if d < 0 || d > 6 {
				return errors.New("Window days are 0 (Sunday) to 6 (Saturday)")
			}
		}
		if _, err := time.LoadLocation(w.Timezone); err != nil || w.Timezone == "" || w.Timezone == "Local" {
			return errors.New("Choose an IANA timezone for each window, such as UTC")
		}
	}
	return nil
}

// Open reports whether now is in a window and when the next one starts
// (or the current one started).
func Open(windows []Window, now time.Time) (bool, *time.Time) {
	var next *time.Time
	for _, w := range windows {
		loc, err := time.LoadLocation(w.Timezone)
		if err != nil || len(w.Start) != 5 || len(w.End) != 5 {
			continue
		}
		local := now.In(loc)
		sh, _ := strconv.Atoi(w.Start[:2])
		sm, _ := strconv.Atoi(w.Start[3:])
		eh, _ := strconv.Atoi(w.End[:2])
		em, _ := strconv.Atoi(w.End[3:])
		for offset := -1; offset <= 7; offset++ {
			d := time.Date(local.Year(), local.Month(), local.Day()+offset, 0, 0, 0, 0, loc)
			if !slices.Contains(w.Days, int(d.Weekday())) {
				continue
			}
			start := time.Date(d.Year(), d.Month(), d.Day(), sh, sm, 0, 0, loc)
			end := time.Date(d.Year(), d.Month(), d.Day(), eh, em, 0, 0, loc)
			if !end.After(start) {
				end = end.AddDate(0, 0, 1)
			}
			if !now.Before(start) && now.Before(end) {
				return true, &start
			}
			if start.After(now) && (next == nil || start.Before(*next)) {
				s := start
				next = &s
			}
		}
	}
	return false, next
}

// NextStart is when a change deferred until t may start: t itself when
// no windows are defined or t is inside one, otherwise the next window's
// start (t when none comes up within a week).
func NextStart(windows []Window, t time.Time) time.Time {
	if len(windows) == 0 {
		return t
	}
	open, next := Open(windows, t)
	if open || next == nil {
		return t
	}
	return *next
}
