package pipelines

import (
	"context"
	"errors"
	"slices"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Pipelines refresh on their own in two ways, both as whoever saved the
// pipeline last (their access checked when the run starts):
//
//   - auto refresh runs the models whose freshness has lapsed (and their
//     downstream models), checked every minute;
//   - run on source change runs the models that read a table written
//     through data tables (the query API or Database Studio), with their
//     downstream models.
//
// A pipeline that is already running or queued is not queued again.

// Start checks freshness every minute.
func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				m.RefreshStale(ctx)
			}
		}
	}()
}

// owner is the user automatic runs act as.
func (m *Module) owner(ctx context.Context, pipeline string) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM pipelines p JOIN users u ON u.id=p.owner_id WHERE p.id::text=$1 AND u.status='active'`, pipeline).
		Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return u, errors.New("the pipeline's owner is not active")
	}
	return u, nil
}

// RefreshStale queues runs of stale models.
func (m *Module) RefreshStale(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT `+pipelineColumns+from+`WHERE p.auto_refresh`)
	if err != nil {
		return
	}
	var list []Pipeline
	for rows.Next() {
		if p, err := scan(rows); err == nil {
			list = append(list, p)
		}
	}
	rows.Close()
	for _, p := range list {
		d := m.detail(ctx, p)
		stale := []string{}
		var models []Model
		for _, s := range d.Models {
			models = append(models, s.Model)
			if s.Fresh == "stale" || s.Fresh == "never" {
				stale = append(stale, s.Name)
			}
		}
		if len(stale) == 0 {
			continue
		}
		m.queueAutomatic(ctx, p, "Refresh of stale models: "+join(stale), Downstream(models, stale), models)
	}
}

func join(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}

func (m *Module) queueAutomatic(ctx context.Context, p Pipeline, reason string, selected []string, models []Model) {
	u, err := m.owner(ctx, p.ID)
	if err != nil {
		return
	}
	ordered := []string{}
	for _, md := range models {
		if slices.Contains(selected, md.Name) {
			ordered = append(ordered, md.Name)
		}
	}
	if _, _, err = m.queue(ctx, p, u, reason, ordered, nil); err != nil && !errors.Is(err, jobs.ErrBusy) {
		_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'pipeline.refresh',$2,$3)`, u.Username, p.ID, "failed")
	}
}

// SourcesWritten runs the models of pipelines that read the tables just
// written, when the pipeline runs on source changes.
func (m *Module) SourcesWritten(ctx context.Context, workspace string, tables []string) {
	ctx = context.WithoutCancel(ctx)
	rows, err := m.DB.Query(ctx, `SELECT `+pipelineColumns+from+`WHERE p.run_on_source_change AND p.workspace_id::text=$1`, workspace)
	if err != nil {
		return
	}
	var list []Pipeline
	for rows.Next() {
		if p, err := scan(rows); err == nil {
			list = append(list, p)
		}
	}
	rows.Close()
	for _, p := range list {
		models, _, err := m.models(ctx, p, m.schemaOf(ctx, p.WorkspaceID))
		if err != nil {
			continue
		}
		built := map[string]bool{}
		for _, md := range models {
			built[md.Name] = true
		}
		var readers []string
		for _, md := range models {
			for _, r := range md.Reads {
				// A table the pipeline builds is its own output, not a source.
				if slices.Contains(tables, r) && !built[r] && !slices.Contains(readers, md.Name) {
					readers = append(readers, md.Name)
				}
			}
		}
		if len(readers) > 0 {
			m.queueAutomatic(ctx, p, "Sources changed: "+join(tables), Downstream(models, readers), models)
		}
	}
}
