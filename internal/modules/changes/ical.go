package changes

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The iCal feed (docs/CHANGE-CALENDAR.md): the change calendar as an
// RFC 5545 calendar that calendar apps subscribe to. Titles and
// descriptions are built from fixed words, numbers and freeze titles only:
// never reasons, labels, descriptions or commit messages, which may hold
// secrets. Every event links back to WeManageIt.

// Feed kinds: what a feed may hold.
const (
	KindFreezes   = "freezes"
	KindPlanned   = "planned"
	KindWindows   = "windows"
	KindRequests  = "requests"
	KindOverrides = "overrides"
)

// FeedKinds lists the feed kinds, in the order the UI shows them.
var FeedKinds = []string{KindFreezes, KindPlanned, KindWindows, KindRequests, KindOverrides}

// Feed window: how far back and ahead a feed reaches.
const (
	feedBack  = 30 * 24 * time.Hour
	feedAhead = 180 * 24 * time.Hour
	// feedRefresh is the refresh hint calendar apps get.
	feedRefresh = "PT15M"
)

// feed is what one feed shows.
type feed struct {
	// Base is the public address of WeManageIt, without a trailing slash;
	// empty leaves links out.
	Base  string
	Kinds []string
	From  time.Time
	To    time.Time
	// Now fixes DTSTAMP of events whose last change is not known (start of
	// its UTC day, so the feed stays the same for a day).
	Now time.Time
}

func (f feed) has(kind string) bool { return len(f.Kinds) == 0 || slices.Contains(f.Kinds, kind) }

// vevent is one event before it is written.
type vevent struct {
	uid   string
	start time.Time
	end   time.Time
	// allDay is the time zone whose dates the event covers whole; nil for
	// an event with times.
	allDay   *time.Location
	modified time.Time // zero when unknown
	sequence int
	summary  string
	desc     []string
	category string
	status   string // CONFIRMED, TENTATIVE or CANCELLED
	link     string // hash route, such as #Change%20calendar?tab=overrides
}

var classWords = map[string]string{Deploys: "Deploys", Updates: "Updates", Remediation: "Remediation", Restores: "Restores", Automation: "Automation", Runbooks: "Runbooks", Other: "Other"}

func classWord(c string) string {
	if w, ok := classWords[c]; ok {
		return w
	}
	return "Other"
}

var modeWords = map[string]string{"block": "Block", "approval": "Require Approval", "warn": "Warn"}

var plannedWords = map[string]string{
	"schedule": "Schedule", "remediation": "Vulnerability remediation", "compliance": "Compliance remediation",
	"packages": "Package updates", "proxmox": "Proxmox updates", "automation": "GitOps automation", "runbook": "Runbook run",
}

var bandWords = map[string]string{
	"packages": "Package updates window", "proxmox": "Proxmox updates window", "remediation": "Remediation window",
	"automation": "GitOps automation window", "maintenance": "Planned maintenance",
}

var conflictWords = map[string]string{
	"block": "a freeze blocks it", "approval": "a freeze needs an approval for it", "warn": "a freeze warns about it",
	"wait": "it waits for a freeze to end", "skip": "a freeze skips it",
}

var requestWords = map[string]string{
	"waiting": "Waiting", "approved": "Approved", "rejected": "Rejected", "expired": "Expired", "used": "Used", "cancelled": "Cancelled",
}

func word(m map[string]string, k, def string) string {
	if w, ok := m[k]; ok {
		return w
	}
	return def
}

// uid is a stable event ID: the same thing keeps its UID, so calendar apps
// replace it when it changes. key never shows: it may name things.
func uid(kind, key string) string {
	sum := sha256.Sum256([]byte(key))
	return kind + "-" + hex.EncodeToString(sum[:12]) + "@wemanageit"
}

// events turns a calendar into feed events.
func (f feed) events(cal Calendar, freezes []Freeze) []vevent {
	out := []vevent{}
	if f.has(KindFreezes) {
		for _, fr := range freezes {
			if !fr.Enabled || fr.ArchivedAt != nil {
				continue
			}
			mode := word(modeWords, fr.Mode, "Block")
			desc := []string{"Mode: " + mode, "Holds: " + classList(fr.Classes)}
			if fr.AppliesTo == "automatic" {
				desc = append(desc, "Applies to automatic changes only")
			}
			ev := vevent{modified: fr.UpdatedAt, sequence: fr.Version, summary: "Change freeze: " + fr.Title + " (" + mode + ")", desc: desc,
				category: "Change freeze", status: "CONFIRMED", link: "#Change%20calendar?tab=freezes"}
			if fr.Schedule.Strategy == "manual" {
				// On until turned off: from when it was last saved to the
				// end of the feed, so it does not move with every read.
				if !fr.Schedule.Active {
					continue
				}
				ev.uid, ev.start, ev.end = uid("freeze", fr.ID+":manual"), fr.UpdatedAt, f.To.UTC().Truncate(24*time.Hour)
				if !ev.end.After(ev.start) {
					ev.end = ev.start.Add(24 * time.Hour)
				}
				out = append(out, ev)
				continue
			}
			for _, o := range fr.Schedule.Occurrences(f.From, f.To, 400) {
				e := ev
				e.uid, e.start, e.end = uid("freeze", fr.ID+":"+o.From.UTC().Format(time.RFC3339)), o.From, o.To
				e.allDay = wholeDays(o.From, o.To, fr.Schedule.Timezone)
				out = append(out, e)
			}
		}
	}
	if f.has(KindPlanned) {
		for _, p := range cal.Planned {
			end := p.At.Add(30 * time.Minute)
			if p.Until != nil && p.Until.After(p.At) {
				end = *p.Until
			}
			source := word(plannedWords, p.Source, "Planned change")
			desc := []string{"Class: " + classWord(p.Class), "From: " + source}
			if p.Automatic {
				desc = append(desc, "Started automatically")
			}
			if c := conflictWords[p.Conflict]; c != "" {
				desc = append(desc, "Freeze: "+c)
			}
			summary := "Planned change: " + source
			if p.Conflict != "" {
				summary += " (held by a freeze)"
			}
			out = append(out, vevent{uid: uid("planned", p.ID), start: p.At, end: end, summary: summary, desc: desc,
				category: "Planned change", status: "TENTATIVE", link: p.Link})
		}
	}
	if f.has(KindWindows) {
		for _, b := range cal.Bands {
			name := word(bandWords, b.Source, "Maintenance window")
			out = append(out, vevent{uid: uid("window", b.ID), start: b.From, end: b.To, summary: name,
				desc: []string{"Changes of this kind run in this window"}, category: "Maintenance window", status: "CONFIRMED", link: b.Link})
		}
	}
	if f.has(KindRequests) {
		for _, r := range cal.Requests {
			state := word(requestWords, r.State, "Waiting")
			modified := r.CreatedAt
			if r.ResolvedAt != nil {
				modified = *r.ResolvedAt
			}
			end := r.CreatedAt.Add(30 * time.Minute)
			if r.PassUntil != nil && r.PassUntil.After(r.CreatedAt) && r.State == "approved" {
				end = *r.PassUntil
			}
			status := "CONFIRMED"
			if r.State == "cancelled" || r.State == "rejected" || r.State == "expired" {
				status = "CANCELLED"
			}
			out = append(out, vevent{uid: uid("request", r.ID), start: r.CreatedAt, end: end, modified: modified, sequence: requestSequence[r.State],
				summary: fmt.Sprintf("Change request CHG-%d: %s", r.Number, state), desc: []string{"Class: " + classWord(r.Class), "State: " + state},
				category: "Change request", status: status, link: "#Change%20calendar?tab=requests"})
		}
	}
	if f.has(KindOverrides) {
		for _, o := range cal.Overrides {
			end, modified, seq, state := o.EndsAt, o.StartsAt, 0, "Active"
			if !o.Active {
				state = "Ended"
			}
			if o.RevokedAt != nil {
				end, modified, seq, state = *o.RevokedAt, *o.RevokedAt, 1, "Revoked"
			}
			if !end.After(o.StartsAt) {
				end = o.StartsAt.Add(time.Minute)
			}
			desc := []string{"State: " + state, fmt.Sprintf("Lifts %d freeze windows", len(o.FreezeIDs))}
			if len(o.FreezeIDs) == 0 {
				desc[1] = "Lifts every blocking freeze on in its scope"
			}
			out = append(out, vevent{uid: uid("override", o.ID), start: o.StartsAt, end: end, modified: modified, sequence: seq,
				summary: fmt.Sprintf("Emergency override OVR-%d (%s)", o.Number, state), desc: desc,
				category: "Emergency override", status: "CONFIRMED", link: "#Change%20calendar?tab=overrides"})
		}
	}
	slices.SortStableFunc(out, func(a, b vevent) int {
		if c := a.start.Compare(b.start); c != 0 {
			return c
		}
		return strings.Compare(a.uid, b.uid)
	})
	return out
}

var requestSequence = map[string]int{"waiting": 0, "approved": 1, "rejected": 2, "expired": 2, "used": 2, "cancelled": 2}

func classList(classes []string) string {
	if len(classes) == 0 || len(classes) == len(Classes) {
		return "Every change"
	}
	words := []string{}
	for _, c := range Classes {
		if slices.Contains(classes, c) {
			words = append(words, classWord(c))
		}
	}
	return strings.Join(words, ", ")
}

// wholeDays returns zone when from and to are midnights there (an all-day
// event in calendar apps), or nil.
func wholeDays(from, to time.Time, zone string) *time.Location {
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" || zone == "Local" {
		loc = time.UTC
	}
	a, b := from.In(loc), to.In(loc)
	if b.After(a) && a.Hour() == 0 && a.Minute() == 0 && a.Second() == 0 && b.Hour() == 0 && b.Minute() == 0 && b.Second() == 0 {
		return loc
	}
	return nil
}

// render writes the feed as an iCalendar object.
func (f feed) render(cal Calendar, freezes []Freeze) []byte {
	var b strings.Builder
	line := func(s string) { b.WriteString(fold(s)) }
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//WeManageIt//Change Calendar//EN")
	line("CALSCALE:GREGORIAN")
	line("METHOD:PUBLISH")
	line("NAME:WeManageIt Change Calendar")
	line("X-WR-CALNAME:WeManageIt Change Calendar")
	line("X-WR-CALDESC:Freeze windows and planned changes")
	line("REFRESH-INTERVAL;VALUE=DURATION:" + feedRefresh)
	line("X-PUBLISHED-TTL:" + feedRefresh)
	day := f.Now.UTC().Truncate(24 * time.Hour)
	for _, e := range f.events(cal, freezes) {
		stamp := day
		if !e.modified.IsZero() {
			stamp = e.modified
		}
		line("BEGIN:VEVENT")
		line("UID:" + e.uid)
		line("DTSTAMP:" + utc(stamp))
		if e.allDay != nil {
			line("DTSTART;VALUE=DATE:" + e.start.In(e.allDay).Format("20060102"))
			line("DTEND;VALUE=DATE:" + e.end.In(e.allDay).Format("20060102"))
		} else {
			line("DTSTART:" + utc(e.start))
			line("DTEND:" + utc(e.end))
		}
		if !e.modified.IsZero() {
			line("LAST-MODIFIED:" + utc(e.modified))
		}
		line(fmt.Sprintf("SEQUENCE:%d", e.sequence))
		line("SUMMARY:" + text(e.summary))
		desc := e.desc
		if f.Base != "" && e.link != "" {
			desc = append(slices.Clone(desc), "Open in WeManageIt: "+f.Base+"/"+e.link)
		}
		line("DESCRIPTION:" + text(strings.Join(desc, "\n")))
		line("CATEGORIES:" + text(e.category))
		line("STATUS:" + e.status)
		line("TRANSP:TRANSPARENT")
		if f.Base != "" && e.link != "" {
			line("URL:" + f.Base + "/" + e.link)
		}
		line("END:VEVENT")
	}
	line("END:VCALENDAR")
	return []byte(b.String())
}

func utc(t time.Time) string { return t.UTC().Format("20060102T150405Z") }

// text escapes a TEXT value (RFC 5545 3.3.11).
func text(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`).Replace(s)
}

// fold ends a content line with CRLF, folding it at 75 octets without
// splitting a UTF-8 character (RFC 5545 3.1).
func fold(s string) string {
	var b strings.Builder
	limit := 75
	for len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		b.WriteString(s[:cut])
		b.WriteString("\r\n ")
		s = s[cut:]
		// A continuation line starts with the space, which counts.
		limit = 74
	}
	b.WriteString(s)
	b.WriteString("\r\n")
	return b.String()
}
