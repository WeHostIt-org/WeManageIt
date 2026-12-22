package uptime

import (
	"context"
	"time"
)

// A status page says when its services were last checked apart from when
// the page itself was made, and marks itself out of date once no check has
// run for a while: a page Core still serves while its scheduler stands
// still would otherwise look current.

// defaultStaleMinutes is the age after which a page marks itself, until an
// administrator sets another in Status settings.
const defaultStaleMinutes = 10

const schemaStale = `ALTER TABLE uptime_settings ADD COLUMN stale_minutes integer NOT NULL DEFAULT 10;`

// staleMinutes is the age set in Status settings.
func (m *Module) staleMinutes(ctx context.Context) int {
	n := defaultStaleMinutes
	_ = m.DB.QueryRow(ctx, `SELECT stale_minutes FROM uptime_settings WHERE id=1`).Scan(&n)
	return n
}

// pageFreshness is when a page's monitors were last checked (nil when none was
// yet), whether any of them is active, and whether the last check is older
// than minutes allow. A page whose monitors all run less often than that
// is out of date only after its most frequent one missed two checks.
func pageFreshness(monitors map[string]Monitor, minutes int, now time.Time) (last *time.Time, watched, stale bool) {
	every := 0
	for _, mon := range monitors {
		if !mon.Active {
			continue
		}
		watched = true
		if at := mon.State.LastCheck; at != nil && (last == nil || at.After(*last)) {
			last = at
		}
		if every == 0 || mon.IntervalSeconds < every {
			every = mon.IntervalSeconds
		}
	}
	if minutes <= 0 {
		minutes = defaultStaleMinutes
	}
	limit := max(time.Duration(minutes)*time.Minute, 2*time.Duration(every)*time.Second)
	return last, watched, last != nil && now.Sub(*last) > limit
}
