package cloud

import (
	"context"
	"time"
)

// Scale-in (CP5) is not built yet: a pool only grows. These keep the
// autoscaler's decision steps in one place until it is.

func (m *Module) drainStep(context.Context, Pool, Connection, []member, time.Time) (decision, bool) {
	return decision{}, false
}

func (m *Module) inStep(_ context.Context, _ Pool, _ Connection, list []member, sig Signal, _ time.Time) decision {
	return none("Use stayed low; scaling in is not available yet", sig.Text, len(list))
}

func (m *Module) scaleIn(context.Context, Pool, time.Time, decision, *int) {}
