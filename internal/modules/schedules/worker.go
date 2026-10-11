package schedules

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"log"
	"strings"
	"time"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Run uses persisted cursors; row locks make concurrent pollers harmless.
func (m *Module) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		tickCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := m.Tick(tickCtx, time.Now().UTC())
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("Schedule polling failed: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (m *Module) Tick(ctx context.Context, now time.Time) error {
	config, err := m.Jobs.Configuration(ctx)
	if err != nil {
		return err
	}
	if config.Paused {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM schedules s JOIN users u ON u.id=s.owner_id WHERE s.enabled AND s.next_run<=$1 ORDER BY s.next_run LIMIT 100`, now)
	if err != nil {
		return err
	}
	candidates := []Schedule{}
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, s := range candidates {
		if err = m.dispatch(ctx, s, now); err != nil {
			return err
		}
	}
	return nil
}
func (m *Module) dispatch(ctx context.Context, s Schedule, now time.Time) error {
	c, err := parse(s.Expression, s.Timezone)
	if err != nil {
		return err
	}
	next := c.Next(now)
	if next.IsZero() {
		return errors.New("Schedule has no future occurrence")
	}
	target, table, targetID, prepare := "procedure", "procedures", s.ProcedureID, m.Prepare
	if s.FlowID != "" {
		target, table, targetID, prepare = "flow", "flows", s.FlowID, m.PrepareFlow
	}
	outcome, detail := "queued", "Submitted the current "+target+" definition"
	var prepared jobs.Prepared
	var procedureVersion int
	var prepErr error
	if s.MissedPolicy == "skip" && now.Sub(s.NextRun) >= time.Minute {
		outcome, detail = "skipped", "Missed occurrences skipped; advanced to the next future run"
	} else if prepare == nil {
		prepErr = errors.New("Flows are unavailable")
	} else {
		prepared, procedureVersion, prepErr = prepare(ctx, targetID)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var ownerID string
	err = tx.QueryRow(ctx, `SELECT owner_id FROM schedules WHERE id=$1 AND enabled AND version=$2 AND next_run=$3 FOR UPDATE SKIP LOCKED`, s.ID, s.Version, s.NextRun).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Pause can race with candidate preparation; recheck before accepting work.
	var paused bool
	if err = tx.QueryRow(ctx, `SELECT COALESCE((value->>'paused')::boolean,false) FROM settings WHERE key='jobs' FOR SHARE`).Scan(&paused); err != nil {
		return err
	}
	if paused {
		return nil
	}
	var actor platform.User
	err = tx.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id=$1 AND role='admin' AND status='active' FOR SHARE`, ownerID).Scan(&actor.ID, &actor.Username, &actor.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		outcome, detail = "blocked", "Schedule owner is no longer an active administrator"
	} else if err != nil {
		return err
	}
	var jobID any
	if outcome == "queued" {
		if prepErr != nil {
			outcome, detail = "failed", strings.ToUpper(target[:1])+target[1:]+" preparation failed; review its targets and configuration"
		} else {
			var currentVersion int
			// table is procedures or flows, never user input.
			if err = tx.QueryRow(ctx, `SELECT version FROM `+table+` WHERE id=$1 FOR SHARE`, targetID).Scan(&currentVersion); err != nil {
				return err
			}
			if currentVersion != procedureVersion {
				return nil
			} // Retry a changed snapshot next poll without consuming the occurrence.
			nested, err := tx.Begin(ctx)
			if err != nil {
				return err
			}
			j, enqueueErr := m.Jobs.EnqueueTx(ctx, nested, actor, prepared.Kind, prepared.Resource, prepared.Label, prepared.Payload)
			if enqueueErr != nil {
				if err = nested.Rollback(ctx); err != nil {
					return err
				}
				if errors.Is(enqueueErr, jobs.ErrBusy) {
					outcome, detail = "skipped", strings.ToUpper(target[:1])+target[1:]+" already pending or running; overlapping occurrence skipped"
				} else {
					return enqueueErr
				}
			} else {
				if err = nested.Commit(ctx); err != nil {
					return err
				}
				jobID = j.ID
			}
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO schedule_occurrences(schedule_id,due,outcome,detail,job_id) VALUES($1,$2,$3,$4,$5)`, s.ID, s.NextRun, outcome, detail, jobID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE schedules SET next_run=$2 WHERE id=$1`, s.ID, next); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'schedule.occurrence',$2,$3)`, s.Owner, s.ID, outcome); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
