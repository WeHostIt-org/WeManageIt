package observability

// Error budget arithmetic: windows, what is left of a budget, how fast it
// burns and when it runs out. Everything here works on counts of good and
// valid events, whatever the source of the SLO is, and reads no clock and
// no database.

import (
	"math"
	"sort"
	"time"
)

// sloStep is the width of a stored bucket of events.
const sloStep = 5 * time.Minute

// sloBurnWindows are the windows burn rates are measured over; an alert
// uses two of them.
var sloBurnWindows = []string{"5m", "15m", "30m", "1h", "2h", "6h", "1d", "3d"}

var sloWindowLength = map[string]time.Duration{"5m": 5 * time.Minute, "15m": 15 * time.Minute, "30m": 30 * time.Minute, "1h": time.Hour,
	"2h": 2 * time.Hour, "6h": 6 * time.Hour, "1d": 24 * time.Hour, "3d": 72 * time.Hour}

// SLOBucket counts events from At on: Good of Total valid ones, and those
// that planned maintenance took out of the count.
type SLOBucket struct {
	At            time.Time
	Good, Total   float64
	XGood, XTotal float64
}

// sloWindow is a period an objective is held to: From to now, and the end
// of the period (now for a rolling window).
type sloWindow struct{ From, Now, End time.Time }

func (w sloWindow) length() time.Duration  { return w.End.Sub(w.From) }
func (w sloWindow) elapsed() time.Duration { return w.Now.Sub(w.From) }

// sloZone is the zone a calendar month is counted in.
func sloZone(name string) *time.Location {
	if name != "" {
		if l, err := time.LoadLocation(name); err == nil {
			return l
		}
	}
	return time.UTC
}

// monthOf is the calendar month t falls in, in a zone. A month with a
// clock change is an hour shorter or longer, as it is on the wall.
func monthOf(t time.Time, loc *time.Location) (from, end time.Time) {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc), time.Date(l.Year(), l.Month()+1, 1, 0, 0, 0, 0, loc)
}

// windowAt is the objective's window at now.
func (in SLOInput) windowAt(now time.Time) sloWindow {
	if in.Window == windowMonth {
		from, end := monthOf(now, sloZone(in.TimeZone))
		return sloWindow{From: from, Now: now, End: end}
	}
	return sloWindow{From: now.Add(-time.Duration(in.WindowDays) * 24 * time.Hour), Now: now, End: now}
}

// SLOPoint is the error budget left at a moment of the window.
type SLOPoint struct {
	At        time.Time `json:"at"`
	Remaining float64   `json:"remaining"`
}

// Standing is where an objective stands in its window.
type Standing struct {
	At    time.Time  `json:"at"`
	From  time.Time  `json:"from"`
	End   *time.Time `json:"end"` // a calendar month's end
	State string     `json:"state"`
	// Good of Total valid events; Unit is events or minutes.
	Good     float64  `json:"good"`
	Total    float64  `json:"total"`
	Unit     string   `json:"unit"`
	Achieved *float64 `json:"achieved"`
	// BudgetRemaining is the share of the budget left; below 0 it is
	// overspent.
	BudgetRemaining  *float64 `json:"budgetRemaining"`
	BudgetMinutes    float64  `json:"budgetMinutes"`
	RemainingMinutes *float64 `json:"remainingMinutes"`
	RemainingEvents  *float64 `json:"remainingEvents"`
	// BurnRates by window: 1 spends exactly the budget over the window.
	BurnRates map[string]*float64 `json:"burnRates"`
	// ExhaustsAt is when the budget runs out at the present rate, when it
	// does so within the window.
	ExhaustsAt *time.Time `json:"exhaustsAt"`
	// Excluded events were left out: planned maintenance and exclusions.
	Excluded float64    `json:"excluded"`
	History  []SLOPoint `json:"history"`
}

const sloHistoryPoints = 40

// standingOf computes an objective's standing from its events in the
// window (excluded ones already moved to XTotal) and the error ratios of
// the burn windows.
func standingOf(in SLOInput, w sloWindow, buckets []SLOBucket, ratios map[string]float64) Standing {
	budget := 1 - in.Target
	st := Standing{At: w.Now, From: w.From, State: "unknown", Unit: in.SLI.unit(), BurnRates: map[string]*float64{}, History: []SLOPoint{},
		BudgetMinutes: budget * w.length().Minutes()}
	if in.Window == windowMonth {
		end := w.End
		st.End = &end
	}
	for _, k := range sloBurnWindows {
		st.BurnRates[k] = nil
		if e, ok := ratios[k]; ok {
			st.BurnRates[k] = finite(e / budget)
		}
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].At.Before(buckets[j].At) })
	for _, b := range buckets {
		st.Good += b.Good
		st.Total += b.Total
		st.Excluded += b.XTotal
	}
	if st.Total <= 0 {
		return st
	}
	st.Achieved = finite(st.Good / st.Total)
	// A month in progress is held to the events it will have by its end,
	// so a failure on the first day does not spend the whole budget.
	expected := st.Total
	if e := w.elapsed(); e > 0 && w.length() > e {
		expected *= float64(w.length()) / float64(e)
	}
	allowed := budget * expected
	bad := st.Total - st.Good
	remaining := 1 - bad/allowed
	st.BudgetRemaining = finite(remaining)
	st.RemainingMinutes = finite(remaining * st.BudgetMinutes)
	st.RemainingEvents = finite(allowed - bad)
	switch {
	case remaining <= 0:
		st.State = "exhausted"
	case remaining < 0.25:
		st.State = "low"
	default:
		st.State = "healthy"
	}
	st.ExhaustsAt = exhaustion(in, w, remaining, st.BurnRates)

	// The history is the burn-down over this window: the share left after
	// everything up to each point.
	step := w.elapsed() / sloHistoryPoints
	spent, i := 0.0, 0
	for n := 1; n <= sloHistoryPoints; n++ {
		at := w.From.Add(time.Duration(n) * step)
		if n == sloHistoryPoints {
			at = w.Now
		}
		for i < len(buckets) && (n == sloHistoryPoints || buckets[i].At.Before(at)) {
			spent += buckets[i].Total - buckets[i].Good
			i++
		}
		st.History = append(st.History, SLOPoint{At: at, Remaining: math.Round((1-spent/allowed)*1e4) / 1e4})
	}
	return st
}

// exhaustion projects when the budget runs out at the rate of the last
// day (or of the last hours, before there is a day of data). A rolling
// window that burns at 1 or less never runs out: old errors leave it as
// fast as new ones come.
func exhaustion(in SLOInput, w sloWindow, remaining float64, burn map[string]*float64) *time.Time {
	if remaining <= 0 {
		return nil
	}
	var rate float64
	for _, k := range []string{"1d", "6h", "1h"} {
		if v := burn[k]; v != nil {
			rate = *v
			break
		}
	}
	if rate <= 0 || in.Window != windowMonth && rate <= 1 {
		return nil
	}
	left := remaining * float64(w.length()) / rate
	if left > float64(w.length()) {
		return nil
	}
	at := w.Now.Add(time.Duration(left)).Truncate(time.Minute)
	if in.Window == windowMonth && !at.Before(w.End) {
		return nil
	}
	return &at
}
