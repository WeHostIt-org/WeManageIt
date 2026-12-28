package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"io"
	"slices"
	"wemanageit/internal/platform"
)

// Prepared is an immutable, module-validated operation. Payloads are encrypted by EnqueueTx.
type Prepared struct {
	Kind     string          `json:"kind"`
	Resource string          `json:"resource"`
	Label    string          `json:"label"`
	Payload  json.RawMessage `json:"payload"`
}

func Prepare(kind, resource, label string, payload any) (Prepared, error) {
	b, err := json.Marshal(payload)
	return Prepared{kind, resource, label, b}, err
}

type executionKey struct{}

func ExecutionID(ctx context.Context) string { id, _ := ctx.Value(executionKey{}).(string); return id }

// Coordinators are executions that queue and wait for child executions:
// Procedures and Flows. Up to four of each kind run outside the worker
// limit, so a coordinator never waits for its own slot.
var Coordinators = []string{"procedure.run", "flow.run"}

// EnqueueChild accepts one child execution of a running coordinator.
func (m *Module) EnqueueChild(ctx context.Context, parent string, stage int, action Prepared) (Job, error) {
	jobs, err := m.EnqueueStage(ctx, parent, stage, []Prepared{action})
	if err != nil {
		return Job{}, err
	}
	return jobs[0], nil
}

// EnqueueStage atomically accepts the entire stage, holding the parent row against cancellation.
func (m *Module) EnqueueStage(ctx context.Context, parent string, stage int, actions []Prepared) ([]Job, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var actorID, grant string
	err = tx.QueryRow(ctx, `SELECT actor_id,delegation FROM jobs WHERE id=$1 AND kind=ANY($2) AND state='running' AND NOT cancel_requested FOR UPDATE`, parent, Coordinators).Scan(&actorID, &grant)
	if err != nil {
		return nil, errors.New("The coordinating execution is no longer running")
	}
	var u platform.User
	err = tx.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id=$1 AND status='active'`, actorID).Scan(&u.ID, &u.Username, &u.Role)
	if err == nil && u.Role != "admin" {
		// A Flow or Procedure queued through a permission passes it on to
		// its steps, while it still holds.
		if grant == "" || m.Delegated == nil || !m.Delegated(ctx, u.ID, grant) {
			err = errors.New("no delegation")
		} else {
			ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: grant, Role: u.Role})
			u.Role = "admin"
		}
	}
	if err != nil {
		return nil, errors.New("Procedure owner is no longer an active administrator")
	}
	// The coordinator was checked against freeze windows when it was
	// queued; its children are part of the same change.
	ctx = platform.WithChangeChecked(ctx)
	out := []Job{}
	for _, a := range actions {
		if slices.Contains(Coordinators, a.Kind) {
			return nil, errors.New("Nested procedures and flows are not supported")
		}
		j, err := m.EnqueueTx(ctx, tx, u, a.Kind, a.Resource, a.Label, a.Payload)
		if err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `UPDATE jobs SET parent_id=$2,stage_index=$3 WHERE id=$1`, j.ID, parent, stage); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	wake(ctx)
	return out, nil
}

func (m *Module) Children(ctx context.Context, parent string) ([]Job, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM jobs WHERE parent_id=$1 ORDER BY sequence`, parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// CancelChildren is also used for coordinator failure and timeout, without relying on a live caller account.
func (m *Module) CancelChildren(ctx context.Context, parent string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = cancelChildren(ctx, tx, parent); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func cancelChildren(ctx context.Context, tx pgx.Tx, parent string) error {
	// A coordinator a kill switch stopped leaves a restore or package update
	// it started to finish, as the kill switch does (stops.go).
	rows, err := tx.Query(ctx, `UPDATE jobs SET cancel_requested=true,state=CASE WHEN state='pending' THEN 'cancelled' ELSE state END,finished_at=CASE WHEN state='pending' THEN now() ELSE finished_at END WHERE parent_id=$1 AND state IN ('pending','running') AND NOT cancel_requested
 AND NOT (state='running' AND kind=ANY($2) AND EXISTS(SELECT 1 FROM job_stops WHERE stopped)) RETURNING id,actor,state`, parent, finishKinds)
	if err != nil {
		return err
	}
	type entry struct{ id, actor, state string }
	entries := []entry{}
	for rows.Next() {
		var e entry
		if err = rows.Scan(&e.id, &e.actor, &e.state); err != nil {
			rows.Close()
			return err
		}
		entries = append(entries, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err = audit(ctx, tx, e.actor, "job.cancel_requested", e.id, e.state); err != nil {
			return err
		}
		if e.state == "cancelled" {
			if err = audit(ctx, tx, e.actor, "job.finished", e.id, e.state); err != nil {
				return err
			}
		}
	}
	return nil
}

// RunNow runs a prepared operation inside the current execution, with its
// registered handler, for work that coordinates several operations (such
// as moving a stack). The caller holds the locks the operation needs.
func (m *Module) RunNow(ctx context.Context, p Prepared, out io.Writer) error {
	h, ok := m.handler(p.Kind)
	if !ok {
		return errors.New("Unknown operation " + p.Kind)
	}
	return h(ctx, p.Payload, out)
}
