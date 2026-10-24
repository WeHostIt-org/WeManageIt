package query

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Duration parses 30s, 15m, 24h, 7d or 2w, optionally signed.
func Duration(s string) (time.Duration, bool) {
	if len(s) < 2 {
		return 0, false
	}
	sign := time.Duration(1)
	switch s[0] {
	case '-':
		sign, s = -1, s[1:]
	case '+':
		s = s[1:]
	}
	unit := map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}[s[len(s)-1]]
	if unit == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n < 0 || n > 100000 {
		return 0, false
	}
	return sign * time.Duration(n) * unit, true
}

// Time parses a time bound: now, an RFC 3339 time, a date (YYYY-MM-DD; the
// end of the day when end is set), or a duration relative to now (-24h is
// a day ago; a bare 14d is 14 days ahead, as in expires:<14d).
func Time(s string, now time.Time, end bool) (time.Time, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "now":
		return now, nil
	case s == "*" || s == "":
		return time.Time{}, nil
	}
	if d, ok := Duration(s); ok {
		return now.Add(d), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, time.UTC); err == nil {
		if end {
			t = t.Add(24*time.Hour - time.Microsecond)
		}
		return t, nil
	}
	return time.Time{}, errors.New("Times are now, a date (2026-10-22), an RFC 3339 time or a duration such as -24h")
}

// Bounds turns a time term into a half-open interval. A zero time means
// unbounded.
func Bounds(t *Term, now time.Time) (from, to time.Time, err error) {
	parse := func(s string, end bool) (time.Time, error) {
		v, err := Time(s, now, end)
		if err != nil {
			return v, Errorf(t.At, "%s", err.Error())
		}
		return v, nil
	}
	switch t.Op {
	case Greater, GreaterEqual:
		from, err = parse(t.Value, false)
	case Less, LessEqual:
		to, err = parse(t.Value, true)
	case Range:
		if from, err = parse(t.Value, false); err == nil {
			to, err = parse(t.To, true)
		}
	case Match:
		// A bare date is that day; a duration is "since".
		if _, ok := Duration(t.Value); ok {
			from, err = parse(t.Value, false)
			if err == nil && from.After(now) {
				from, to = now, from
			}
			return
		}
		if from, err = parse(t.Value, false); err == nil {
			to, err = parse(t.Value, true)
		}
	default:
		err = Errorf(t.At, "%s takes a time, a range or a comparison", t.Field)
	}
	return
}
