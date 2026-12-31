package business

import (
	"slices"
	"time"
)

// calendars are the calendars of public holidays that come with
// WeManageIt. Days off that differ by employer are added in the settings.
var calendars = []Ref{{"CA-ON", "Canada, Ontario"}, {"CA-BC", "Canada, British Columbia"}, {"CA-AB", "Canada, Alberta"}, {"CA-QC", "Canada, Quebec"}, {"US", "United States, Federal"}, {"GB", "United Kingdom, England and Wales"}}

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// nth is the nth weekday of a month; -1 is the last.
func nth(y int, m time.Month, w time.Weekday, n int) time.Time {
	if n < 0 {
		last := day(y, m+1, 0)
		return last.AddDate(0, 0, -((int(last.Weekday()) - int(w) + 7) % 7))
	}
	first := day(y, m, 1)
	return first.AddDate(0, 0, (int(w)-int(first.Weekday())+7)%7+7*(n-1))
}

// easter is Easter Sunday in the Gregorian calendar.
func easter(y int) time.Time {
	a, b, c := y%19, y/100, y%100
	d, e := b/4, b%4
	g := (8*b + 13) / 25
	h := (19*a + b - d - g + 15) % 30
	i, k := c/4, c%4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 19*l) / 433
	month := (h + l - 7*m + 90) / 25
	return day(y, time.Month(month), (h+l-7*m+33*month+19)%32)
}

// holidays are the days off of a calendar in a year. A holiday at a weekend
// is taken on the next free working day; in the United States one on a
// Saturday is taken on the Friday before.
func holidays(calendar string, year int) []string {
	var list []time.Time
	fixed := func(m time.Month, d int) { list = append(list, day(year, m, d)) }
	add := func(t time.Time) { list = append(list, t) }
	friday, monday := easter(year).AddDate(0, 0, -2), easter(year).AddDate(0, 0, 1)
	victoria := day(year, 5, 24)
	for victoria.Weekday() != time.Monday {
		victoria = victoria.AddDate(0, 0, -1)
	}
	switch calendar {
	case "CA-ON", "CA-BC", "CA-AB", "CA-QC":
		fixed(1, 1)
		if calendar != "CA-QC" {
			add(nth(year, 2, time.Monday, 3))
		}
		add(friday)
		add(victoria)
		if calendar == "CA-QC" {
			fixed(6, 24)
		}
		fixed(7, 1)
		if calendar == "CA-BC" {
			add(nth(year, 8, time.Monday, 1))
		}
		add(nth(year, 9, time.Monday, 1))
		if calendar == "CA-BC" && year >= 2023 {
			fixed(9, 30)
		}
		add(nth(year, 10, time.Monday, 2))
		if calendar == "CA-BC" || calendar == "CA-AB" {
			fixed(11, 11)
		}
		fixed(12, 25)
		if calendar == "CA-ON" {
			fixed(12, 26)
		}
	case "US":
		fixed(1, 1)
		add(nth(year, 1, time.Monday, 3))
		add(nth(year, 2, time.Monday, 3))
		add(nth(year, 5, time.Monday, -1))
		fixed(6, 19)
		fixed(7, 4)
		add(nth(year, 9, time.Monday, 1))
		add(nth(year, 10, time.Monday, 2))
		fixed(11, 11)
		add(nth(year, 11, time.Thursday, 4))
		fixed(12, 25)
		// New Year's Day of the next year, when it is a Saturday.
		if next := day(year+1, 1, 1); next.Weekday() == time.Saturday {
			add(next)
		}
	case "GB":
		fixed(1, 1)
		add(friday)
		add(monday)
		add(nth(year, 5, time.Monday, 1))
		add(nth(year, 5, time.Monday, -1))
		add(nth(year, 8, time.Monday, -1))
		fixed(12, 25)
		fixed(12, 26)
	}
	out := []string{}
	weekend := func(t time.Time) bool { return t.Weekday() == time.Saturday || t.Weekday() == time.Sunday }
	for _, t := range list {
		if calendar == "US" && t.Weekday() == time.Saturday {
			t = t.AddDate(0, 0, -1)
		}
		for weekend(t) || slices.Contains(out, t.Format(time.DateOnly)) {
			t = t.AddDate(0, 0, 1)
		}
		if t.Year() == year {
			out = append(out, t.Format(time.DateOnly))
		}
	}
	slices.Sort(out)
	return out
}
