package procedures

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Schedules and Git webhooks start Procedures as their owner, typically an
// administrator, without a request. Like Flows and Actions (see
// actions.CheckReviewed), such a start needs everyone who last saved what
// it runs (the Procedure and the Actions its action.run steps run, with
// their shared modules) to be the owner or an active administrator, and the
// owner's own access to every step (mayRun).

// editors are who last saved the Procedure and the Actions its plan runs.
func (m *Module) editors(ctx context.Context, procedureID string, pl plan) []string {
	out := []string{}
	var author string
	if err := m.DB.QueryRow(ctx, `SELECT u.username FROM procedures p JOIN users u ON u.id=p.owner_id WHERE p.id::text=$1`, procedureID).Scan(&author); err != nil {
		author = "(unknown)"
	}
	out = append(out, author)
	for _, s := range pl.Stages {
		for _, a := range s.Actions {
			if a.Kind != "action.run" {
				continue
			}
			var run struct {
				ActionID string            `json:"actionId"`
				Runtime  string            `json:"runtime"`
				Shared   map[string]string `json:"shared"`
			}
			if json.Unmarshal(a.Payload, &run) != nil || run.ActionID == "" {
				out = append(out, "(unknown)")
				continue
			}
			var workspace string
			_ = m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM actions WHERE id::text=$1`, run.ActionID).Scan(&workspace)
			out = append(out, actions.ActionEditors(ctx, m.DB, workspace, run.ActionID, actions.SharedNames(run.Runtime, run.Shared))...)
		}
	}
	return out
}

// reviewed checks a start as owner (see above). A refusal alerts the
// owner (alerts.RunBlocked); the caller records the blocked start.
func (m *Module) reviewed(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, owner platform.User, p Procedure, pl plan, by string) error {
	own := owner
	if d, ok := platform.DelegationFrom(ctx); ok {
		own.Role = d.Role
	}
	err := actions.CheckReviewed(ctx, q, owner, m.editors(ctx, p.ID, pl))
	if err == nil {
		err = m.mayRun(ctx, pl.Operations, own.ID, m.author(ctx, p.ID))
	}
	if err == nil {
		return nil
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: own.Username, ActorID: own.ID, Action: "procedure.run.blocked", Resource: p.ID, Outcome: "denied",
		Details: map[string]any{"by": by, "reason": err.Error()}})
	if m.Alert != nil {
		_ = m.Alert(context.WithoutCancel(ctx), alerts.Event{Key: "run_blocked:" + p.ID, Type: alerts.RunBlocked, Level: "warning",
			ResourceKind: "procedure", ResourceID: p.ID, ResourceName: p.Name,
			Title:   "Procedure " + p.Name + " did not start (" + by + ")",
			Message: err.Error(),
			Details: map[string]string{"owner": owner.Username, "item": p.Name, "by": by, "reason": err.Error()}})
	}
	return err
}

func (m *Module) prepareCurrent(ctx context.Context, id string) (Procedure, plan, jobs.Prepared, error) {
	p, err := scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM procedures WHERE id=$1`, id))
	if err != nil {
		return p, plan{}, jobs.Prepared{}, errors.New("Procedure not found")
	}
	pl, err := m.buildPlan(ctx, p)
	if err != nil {
		return p, pl, jobs.Prepared{}, err
	}
	prepared, err := jobs.Prepare("procedure.run", "procedure:"+p.ID, p.Name, pl)
	return p, pl, prepared, err
}

// PrepareWebhook prepares a Git webhook's run of a Procedure as the
// trigger's owner, refusing unreviewed changes. It returns the version the
// caller rechecks before enqueueing.
func (m *Module) PrepareWebhook(ctx context.Context, id string, owner platform.User) (jobs.Prepared, int, error) {
	p, pl, prepared, err := m.prepareCurrent(ctx, id)
	if err != nil {
		return prepared, 0, err
	}
	if err = m.reviewed(ctx, m.DB, owner, p, pl, "Git webhook"); err != nil {
		return jobs.Prepared{}, 0, err
	}
	return prepared, p.Version, nil
}

// PrepareScheduled prepares a Schedule's run of a Procedure; the start
// checks its owner (see reviewed). Arguments are not used.
func (m *Module) PrepareScheduled(ctx context.Context, id string, _ map[string]any, _ bool) (actions.Starter, int, error) {
	p, pl, prepared, err := m.prepareCurrent(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	return func(ctx context.Context, tx pgx.Tx, u platform.User, unique bool) (string, string, error) {
		if err := m.reviewed(ctx, tx, u, p, pl, "Schedule"); err != nil {
			return "", "", err
		}
		resource := prepared.Resource
		if unique {
			resource = "schedule-run:" + platform.ID()
		}
		j, err := m.Jobs.EnqueueTx(ctx, tx, u, prepared.Kind, resource, prepared.Label, prepared.Payload)
		return j.ID, "job:" + j.ID, err
	}, p.Version, nil
}
