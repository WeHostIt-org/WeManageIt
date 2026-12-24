package incidents

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Schedule is who is on call when: layers of rotations, and overrides.
type Schedule struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Timezone    string     `json:"timezone"`
	TeamID      string     `json:"teamId,omitempty"`
	Team        string     `json:"team,omitempty"`
	Layers      []Layer    `json:"layers"`
	ICS         bool       `json:"ics"`
	Version     int        `json:"version"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	OnCall      *Person    `json:"onCall,omitempty"`
	Next        *Shift     `json:"next,omitempty"`
	Warnings    []string   `json:"warnings,omitempty"`
	Overrides   []Override `json:"overrides,omitempty"`
	// Unavailable are the spans participants said they cannot be on call.
	Unavailable []Unavailable `json:"unavailable,omitempty"`
}

// Unavailable is a span someone cannot be on call: rotations pass over
// them. Reason is shown to the person and administrators only.
type Unavailable struct {
	ID       string    `json:"id"`
	UserID   string    `json:"userId"`
	Username string    `json:"username"`
	Starts   time.Time `json:"starts"`
	Ends     time.Time `json:"ends"`
	Reason   string    `json:"reason,omitempty"`
}

// Layer is one rotation. Higher positions win where they have someone on
// call.
type Layer struct {
	ID       string `json:"id"`
	Position int    `json:"position"`
	Name     string `json:"name"`
	// Rotation is daily, weekly or custom (ShiftMinutes long).
	Rotation     string        `json:"rotation"`
	ShiftMinutes int           `json:"shiftMinutes"`
	Handoff      time.Time     `json:"handoff"`
	Participants []string      `json:"participants"`
	Restrictions []Restriction `json:"restrictions"`
	Starts       *time.Time    `json:"starts"`
	Ends         *time.Time    `json:"ends"`
}

// Restriction limits a layer to time spans: on call only inside them.
// Days are 1 (Monday) to 7 (Sunday); a span whose end is before its start
// runs past midnight and belongs to the day it starts.
type Restriction struct {
	Days []int  `json:"days"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Override puts someone on call for a span, over every layer.
type Override struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Username  string    `json:"username"`
	Starts    time.Time `json:"starts"`
	Ends      time.Time `json:"ends"`
	Replaces  string    `json:"replaces,omitempty"`
	Reason    string    `json:"reason"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// Person is someone on call.
type Person struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Schedule string     `json:"schedule,omitempty"`
	Until    *time.Time `json:"until,omitempty"`
}

// Shift is one span with one person (or nobody) on call.
type Shift struct {
	Layer  string    `json:"layer"` // layer ID, "override" or "final"
	UserID string    `json:"userId"`
	Name   string    `json:"name"`
	Starts time.Time `json:"starts"`
	Ends   time.Time `json:"ends"`
}

// roster is a schedule ready to answer who is on call: its layers, its
// overrides and which participants are still active.
type roster struct {
	loc       *time.Location
	layers    []Layer
	overrides []Override
	active    map[string]bool
	away      []Unavailable
}

// available reports whether nothing keeps a person from being on call.
func (r roster) available(user string, t time.Time) bool {
	for _, a := range r.away {
		if a.UserID == user && !t.Before(a.Starts) && t.Before(a.Ends) {
			return false
		}
	}
	return true
}

// after is the next person on call after user, looking 60 days ahead, or
// "" when nobody else comes.
func (r roster) after(t time.Time, user string) string {
	for _, sh := range r.final(t, t.Add(60*24*time.Hour)) {
		if sh.UserID != "" && sh.UserID != user {
			return sh.UserID
		}
	}
	return ""
}

func (l Layer) shift() (days int, minutes int) {
	switch l.Rotation {
	case "daily":
		return 1, 0
	case "weekly":
		return 7, 0
	}
	return 0, l.ShiftMinutes
}

// start is the start of shift k. Daily and weekly shifts follow the wall
// clock in the schedule's zone, so a 09:00 handoff stays at 09:00 across
// daylight saving changes; custom shifts are exact durations.
func (l Layer) start(loc *time.Location, k int) time.Time {
	days, minutes := l.shift()
	h := l.Handoff.In(loc)
	if days > 0 {
		return time.Date(h.Year(), h.Month(), h.Day()+k*days, h.Hour(), h.Minute(), h.Second(), 0, loc)
	}
	return l.Handoff.Add(time.Duration(k*minutes) * time.Minute)
}

// index is the shift that contains t.
func (l Layer) index(loc *time.Location, t time.Time) int {
	days, minutes := l.shift()
	length := time.Duration(minutes) * time.Minute
	if days > 0 {
		length = time.Duration(days) * 24 * time.Hour
	}
	k := int(t.Sub(l.Handoff) / length)
	if t.Before(l.Handoff) {
		k--
	}
	for l.start(loc, k).After(t) {
		k--
	}
	for !l.start(loc, k+1).After(t) {
		k++
	}
	return k
}

func clock(s string) (int, error) {
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil || h < 0 || h > 24 || m < 0 || m > 59 || (h == 24 && m != 0) || len(s) != 5 {
		return 0, fmt.Errorf("times are HH:MM, not %q", s)
	}
	return h*60 + m, nil
}

func isoDay(t time.Time) int {
	d := int(t.Weekday())
	if d == 0 {
		return 7
	}
	return d
}

// allowed reports whether a layer's restrictions allow t.
func (l Layer) allowed(loc *time.Location, t time.Time) bool {
	if len(l.Restrictions) == 0 {
		return true
	}
	local := t.In(loc)
	now := local.Hour()*60 + local.Minute()
	for _, r := range l.Restrictions {
		from, _ := clock(r.From)
		to, _ := clock(r.To)
		today, yesterday := isoDay(local), isoDay(local.AddDate(0, 0, -1))
		inDay := func(d int) bool {
			if len(r.Days) == 0 {
				return true
			}
			for _, x := range r.Days {
				if x == d {
					return true
				}
			}
			return false
		}
		switch {
		case from == to:
			if inDay(today) {
				return true
			}
		case from < to:
			if inDay(today) && now >= from && now < to {
				return true
			}
		default: // past midnight
			if (inDay(today) && now >= from) || (inDay(yesterday) && now < to) {
				return true
			}
		}
	}
	return false
}

// layerAt is who a layer puts on call at t, or "".
func (r roster) layerAt(l Layer, t time.Time) string {
	if len(l.Participants) == 0 || (l.Starts != nil && t.Before(*l.Starts)) || (l.Ends != nil && !t.Before(*l.Ends)) {
		return ""
	}
	if !l.allowed(r.loc, t) {
		return ""
	}
	k := l.index(r.loc, t)
	n := len(l.Participants)
	user := l.Participants[((k%n)+n)%n]
	if r.active != nil && !r.active[user] {
		return ""
	}
	// Someone unavailable is covered by the next person of the rotation;
	// the rotation itself does not move.
	for i := 0; i < n; i++ {
		u := l.Participants[(((k+i)%n)+n)%n]
		if (r.active == nil || r.active[u]) && r.available(u, t) {
			return u
		}
	}
	return ""
}

// at is who is on call at t, and which layer (or override) put them there.
func (r roster) at(t time.Time) (string, string) {
	for i := len(r.overrides) - 1; i >= 0; i-- {
		o := r.overrides[i]
		if !t.Before(o.Starts) && t.Before(o.Ends) && (r.active == nil || r.active[o.UserID]) && r.available(o.UserID, t) {
			return o.UserID, "override"
		}
	}
	layers := append([]Layer(nil), r.layers...)
	sort.SliceStable(layers, func(a, b int) bool { return layers[a].Position > layers[b].Position })
	for _, l := range layers {
		if u := r.layerAt(l, t); u != "" {
			return u, l.ID
		}
	}
	return "", ""
}

// boundaries are every instant within [from, to) where who is on call may
// change: shift starts, restriction edges, layer and override limits.
func (r roster) boundaries(from, to time.Time) []time.Time {
	set := map[int64]time.Time{from.UnixNano(): from}
	add := func(t time.Time) {
		if t.After(from) && t.Before(to) {
			set[t.UnixNano()] = t
		}
	}
	for _, l := range r.layers {
		k := l.index(r.loc, from)
		for s := l.start(r.loc, k); s.Before(to); k++ {
			add(s)
			s = l.start(r.loc, k+1)
		}
		if l.Starts != nil {
			add(*l.Starts)
		}
		if l.Ends != nil {
			add(*l.Ends)
		}
		for _, res := range l.Restrictions {
			fm, _ := clock(res.From)
			tm, _ := clock(res.To)
			day := time.Date(from.In(r.loc).Year(), from.In(r.loc).Month(), from.In(r.loc).Day()-1, 0, 0, 0, 0, r.loc)
			for ; day.Before(to); day = time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, r.loc) {
				add(time.Date(day.Year(), day.Month(), day.Day(), fm/60, fm%60, 0, 0, r.loc))
				add(time.Date(day.Year(), day.Month(), day.Day(), tm/60, tm%60, 0, 0, r.loc))
			}
		}
	}
	for _, o := range r.overrides {
		add(o.Starts)
		add(o.Ends)
	}
	for _, a := range r.away {
		add(a.Starts)
		add(a.Ends)
	}
	out := make([]time.Time, 0, len(set))
	for _, t := range set {
		out = append(out, t)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Before(out[b]) })
	return out
}

// final is the final schedule over [from, to): consecutive spans merged.
func (r roster) final(from, to time.Time) []Shift {
	out := []Shift{}
	points := r.boundaries(from, to)
	for i, p := range points {
		end := to
		if i+1 < len(points) {
			end = points[i+1]
		}
		user, _ := r.at(p)
		if n := len(out); n > 0 && out[n-1].UserID == user {
			out[n-1].Ends = end
			continue
		}
		out = append(out, Shift{Layer: "final", UserID: user, Starts: p, Ends: end})
	}
	return out
}

// layerShifts are one layer's own shifts over [from, to).
func (r roster) layerShifts(l Layer, from, to time.Time) []Shift {
	one := roster{loc: r.loc, layers: []Layer{l}, active: r.active, away: r.away}
	out := one.final(from, to)
	for i := range out {
		out[i].Layer = l.ID
	}
	return out
}

// validate checks a schedule's settings.
func (s *Schedule) validate() error {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" || len(s.Name) > 120 {
		return errors.New("a schedule needs a name of up to 120 characters")
	}
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil {
		return errors.New("timezone must be an IANA time zone such as Europe/London")
	}
	if len(s.Layers) == 0 || len(s.Layers) > 10 {
		return errors.New("a schedule has 1–10 layers")
	}
	for i := range s.Layers {
		l := &s.Layers[i]
		l.Position = i + 1
		switch l.Rotation {
		case "daily":
			l.ShiftMinutes = 1440
		case "weekly":
			l.ShiftMinutes = 10080
		case "custom":
			if l.ShiftMinutes < 60 || l.ShiftMinutes > 525600 {
				return errors.New("custom shifts are 60 minutes to a year")
			}
		default:
			return errors.New("rotation must be daily, weekly or custom")
		}
		if l.Handoff.IsZero() {
			return errors.New("each layer needs a first handoff time")
		}
		if len(l.Participants) == 0 || len(l.Participants) > 50 {
			return errors.New("each layer has 1–50 participants")
		}
		if l.Starts != nil && l.Ends != nil && !l.Ends.After(*l.Starts) {
			return errors.New("a layer's end must be after its start")
		}
		if len(l.Restrictions) > 14 {
			return errors.New("at most 14 restrictions per layer")
		}
		for _, r := range l.Restrictions {
			if _, err := clock(r.From); err != nil {
				return err
			}
			if _, err := clock(r.To); err != nil {
				return err
			}
			for _, d := range r.Days {
				if d < 1 || d > 7 {
					return errors.New("restriction days are 1 (Monday) to 7 (Sunday)")
				}
			}
		}
		if l.Restrictions == nil {
			l.Restrictions = []Restriction{}
		}
	}
	return nil
}
