package procedures

import (
	"context"
	"wemanageit/internal/modules/jobs"
)

// PrepareSchedule captures the current workflow and targets. The caller must
// recheck the returned version transactionally before enqueueing the snapshot.
func (m *Module) PrepareSchedule(ctx context.Context, id string) (jobs.Prepared, int, error) {
	p, err := scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM procedures WHERE id=$1`, id))
	if err != nil {
		return jobs.Prepared{}, 0, err
	}
	snapshot, err := m.buildPlan(ctx, p)
	if err != nil {
		return jobs.Prepared{}, 0, err
	}
	prepared, err := jobs.Prepare("procedure.run", "procedure:"+p.ID, p.Name, snapshot)
	return prepared, p.Version, err
}
