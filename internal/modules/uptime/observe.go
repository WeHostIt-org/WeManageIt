package uptime

import (
	"context"
	"time"
)

// MaintenanceActive reports whether any of the named maintenance windows
// is on at now (observability rules mute their instances during them).
func (m *Module) MaintenanceActive(ctx context.Context, ids []string, now time.Time) (bool, error) {
	if len(ids) == 0 {
		return false, nil
	}
	ws, err := m.windows(ctx)
	if err != nil {
		return false, err
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for _, w := range ws {
		if want[w.ID] && w.On(now) {
			return true, nil
		}
	}
	return false, nil
}
