// Package datetime holds the date and time preferences (time zone, date
// format, clock and first day of the week) and lays out times for text
// Core writes itself: emails, notifications, digests and reports. A
// person's own choice wins over the instance default; "auto" at both
// levels means the browser in the web app, and UTC with ISO dates and a
// 24-hour clock here, where there is no browser. API values stay RFC 3339
// in UTC; this is display only.
package datetime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	// Zones must load wherever Core runs, even without the system's zoneinfo.
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"
)

// Prefs are one level of preferences. Each field is "auto" or a choice.
type Prefs struct {
	// TimeZone is auto or an IANA zone such as Europe/Berlin.
	TimeZone string `json:"timeZone"`
	// DateFormat is auto, ymd (2026-12-08), dmy (08/12/2026), mdy
	// (12/08/2026) or dmony (8 Dec 2026).
	DateFormat string `json:"dateFormat"`
	// Clock is auto, 12 or 24.
	Clock string `json:"clock"`
	// WeekStart is auto, monday, sunday or saturday.
	WeekStart string `json:"weekStart"`
}

// Auto is every field left to the browser.
var Auto = Prefs{TimeZone: "auto", DateFormat: "auto", Clock: "auto", WeekStart: "auto"}

var (
	dateFormats = map[string]bool{"auto": true, "ymd": true, "dmy": true, "mdy": true, "dmony": true}
	clocks      = map[string]bool{"auto": true, "12": true, "24": true}
	weekStarts  = map[string]bool{"auto": true, "monday": true, "sunday": true, "saturday": true}
)

// ErrInvalid is returned for a value Normalize does not know.
var ErrInvalid = errors.New("Use auto or a known time zone, date format (ymd, dmy, mdy, dmony), clock (12, 24) and first day of the week (monday, sunday, saturday)")

// Normalize fills empty fields with auto and checks the rest.
func (p Prefs) Normalize() (Prefs, error) {
	fill := func(s string) string {
		if s = strings.TrimSpace(s); s == "" {
			return "auto"
		}
		return s
	}
	p = Prefs{TimeZone: fill(p.TimeZone), DateFormat: fill(p.DateFormat), Clock: fill(p.Clock), WeekStart: fill(p.WeekStart)}
	if p.TimeZone != "auto" {
		if _, err := time.LoadLocation(p.TimeZone); err != nil || p.TimeZone == "Local" {
			return Auto, ErrInvalid
		}
	}
	if !dateFormats[p.DateFormat] || !clocks[p.Clock] || !weekStarts[p.WeekStart] {
		return Auto, ErrInvalid
	}
	return p, nil
}

// lenient reads stored preferences, turning anything unknown into auto.
func lenient(b []byte) Prefs {
	var p Prefs
	if len(b) > 0 {
		_ = json.Unmarshal(b, &p)
	}
	out, err := p.Normalize()
	if err == nil {
		return out
	}
	// Keep the fields that are still valid one by one.
	out = Auto
	for _, try := range []Prefs{
		{TimeZone: p.TimeZone}, {DateFormat: p.DateFormat}, {Clock: p.Clock}, {WeekStart: p.WeekStart},
	} {
		if n, err := try.Normalize(); err == nil {
			out = Merge(n, out)
		}
	}
	return out
}

// Merge applies a person's own choice over the instance default, field by
// field.
func Merge(own, instance Prefs) Prefs {
	one := func(a, b string) string {
		if a != "" && a != "auto" {
			return a
		}
		if b == "" {
			return "auto"
		}
		return b
	}
	return Prefs{
		TimeZone:   one(own.TimeZone, instance.TimeZone),
		DateFormat: one(own.DateFormat, instance.DateFormat),
		Clock:      one(own.Clock, instance.Clock),
		WeekStart:  one(own.WeekStart, instance.WeekStart),
	}
}

// Location is the zone times are written in: the chosen one, or UTC.
func (p Prefs) Location() *time.Location {
	if p.TimeZone != "" && p.TimeZone != "auto" {
		if l, err := time.LoadLocation(p.TimeZone); err == nil {
			return l
		}
	}
	return time.UTC
}

// ZoneName names the zone for text, such as "UTC" or "Europe/Berlin".
func (p Prefs) ZoneName() string {
	if l := p.Location(); l != time.UTC {
		return l.String()
	}
	return "UTC"
}

// FormatDate writes the date part: 2026-12-08, 08/12/2026, 12/08/2026 or
// 8 Dec 2026 (ISO when auto).
func (p Prefs) FormatDate(t time.Time) string {
	t = t.In(p.Location())
	switch p.DateFormat {
	case "dmy":
		return t.Format("02/01/2006")
	case "mdy":
		return t.Format("01/02/2006")
	case "dmony":
		return t.Format("2 Jan 2006")
	}
	return t.Format("2006-01-02")
}

// FormatTime writes the time of day with the zone's abbreviation: 14:05
// UTC, or 2:05 PM CET on a 12-hour clock.
func (p Prefs) FormatTime(t time.Time) string {
	t = t.In(p.Location())
	layout := "15:04"
	if p.Clock == "12" {
		layout = "3:04 PM"
	}
	return t.Format(layout) + " " + zoneAbbrev(t)
}

// FormatClock writes the time of day without the zone, for lists that
// name the zone once: 14:05, or 2:05 PM.
func (p Prefs) FormatClock(t time.Time) string {
	if p.Clock == "12" {
		return t.In(p.Location()).Format("3:04 PM")
	}
	return t.In(p.Location()).Format("15:04")
}

// Format writes a date and time: 2026-12-08 14:05 UTC by default.
func (p Prefs) Format(t time.Time) string {
	return p.FormatDate(t) + " " + p.FormatTime(t)
}

// zoneAbbrev is the zone's short name, or its offset when the zone has no
// letters for it (Go prints "+03" for many zones).
func zoneAbbrev(t time.Time) string {
	name, offset := t.Zone()
	if name != "" && !strings.HasPrefix(name, "+") && !strings.HasPrefix(name, "-") {
		return name
	}
	if offset == 0 {
		return "UTC"
	}
	return "UTC" + t.Format("-07:00")
}

// Querier is a pool, a connection or a transaction.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// InstanceKey is the settings row holding the instance default.
const InstanceKey = "datetime"

// LoadInstance reads the instance default; auto when none is saved.
func LoadInstance(ctx context.Context, q Querier) Prefs {
	var b []byte
	if err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, InstanceKey).Scan(&b); err != nil {
		return Auto
	}
	return lenient(b)
}

// LoadOwn reads a person's own choice; auto when none is saved.
func LoadOwn(ctx context.Context, q Querier, userID string) Prefs {
	var b []byte
	if userID == "" {
		return Auto
	}
	if err := q.QueryRow(ctx, `SELECT datetime_prefs FROM users WHERE id::text=$1`, userID).Scan(&b); err != nil {
		return Auto
	}
	return lenient(b)
}

// ForUser is what a known recipient sees: their own choice over the
// instance default. An empty userID gives the instance default.
func ForUser(ctx context.Context, q Querier, userID string) Prefs {
	return Merge(LoadOwn(ctx, q, userID), LoadInstance(ctx, q))
}
