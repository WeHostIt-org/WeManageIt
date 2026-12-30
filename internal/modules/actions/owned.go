package actions

import (
	"context"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// EnqueueScript queues a script another module wrote, in its workspace: a
// dbt run, say. runner is who queues it (raised to administrator with a
// delegation when they run through their workspace role), and u is whose
// access the run has. resource keeps two of the same from running at once.
func (m *Module) EnqueueScript(ctx context.Context, tx pgx.Tx, runner, u platform.User, s Snapshot, arguments map[string]any, resource, label string, timeoutSeconds int) (jobs.Job, error) {
	p, err := runPayload(platform.ID(), s.Name, s.Runtime, s.Settings, s.Script, s.Defaults, s.Schema, arguments)
	if err != nil {
		return jobs.Job{}, err
	}
	p.UserID, p.InWorkspace, p.Shared, p.Manifest = u.ID, s.InWorkspace, s.Shared, s.Manifest
	p.Files, p.TimeoutSeconds, p.Caps = s.Files, timeoutSeconds, platform.RunCapsFrom(ctx)
	return m.Jobs.EnqueueTx(ctx, tx, runner, "action.run", resource, label, p)
}

// HasDefaultSandbox reports whether every script gets the instance's
// default sandbox.
func (m *Module) HasDefaultSandbox(ctx context.Context) bool {
	cfg, err := m.isolationSettings(ctx)
	return err == nil && cfg.Default.Active()
}
