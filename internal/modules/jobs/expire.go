package jobs

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// ExpirePending fails executions of kind that have waited longer than
// after without starting, with a reason that says why they could not
// start, so a person waiting on one (such as a plugin install) sees it
// fail instead of pending forever. It returns how many it failed.
func (m *Module) ExpirePending(ctx context.Context, kind string, after time.Duration) (int, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,actor FROM jobs WHERE kind=$1 AND state='pending' AND created_at<now()-$2::interval AND (run_after IS NULL OR run_after<=now())`,
		kind, fmt.Sprintf("%d seconds", int(after.Seconds())))
	if err != nil {
		return 0, err
	}
	type waiting struct{ id, actor string }
	var list []waiting
	for rows.Next() {
		var w waiting
		if err = rows.Scan(&w.id, &w.actor); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, w)
	}
	rows.Close()
	if err = rows.Err(); err != nil || len(list) == 0 {
		return 0, err
	}
	reason := fmt.Sprintf("It did not start within %s: %s Nothing was changed; try again once executions run.", after, m.Waiting(ctx, kind))
	failed := 0
	for _, w := range list {
		tx, err := m.DB.Begin(ctx)
		if err != nil {
			return failed, err
		}
		tag, err := tx.Exec(ctx, `UPDATE jobs SET state='failed',finished_at=now(),output=$2 WHERE id=$1 AND state='pending'`, w.id, m.Vault.Seal(reason+"\n\nExecution failed.\n"))
		if err == nil && tag.RowsAffected() == 1 {
			err = audit(ctx, tx, w.actor, "job.expired", w.id, "failed")
			failed++
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
		tx.Rollback(ctx)
		if err != nil {
			return failed, err
		}
	}
	if m.Finished != nil {
		for range failed {
			go m.Finished(kind, "failed")
		}
	}
	return failed, nil
}

// Waiting says why an execution of kind is not starting: executions are
// paused, or the slots it needs are taken, by which executions.
func (m *Module) Waiting(ctx context.Context, kind string) string {
	s, err := m.Configuration(ctx)
	switch {
	case err != nil:
		return "the execution settings could not be read."
	case s.Paused:
		return "executions are paused in Settings › Executions."
	}
	own := strings.Contains(ownSlots, "'"+kind+"'")
	query := `SELECT label FROM jobs WHERE state='running' AND NOT remote AND kind NOT IN (` + ownSlots + `) ORDER BY started_at`
	args := []any{}
	limit := s.Concurrency
	if own {
		query, args, limit = `SELECT label FROM jobs WHERE state='running' AND kind=$1 ORDER BY started_at`, []any{kind}, 4
	}
	rows, err := m.DB.Query(ctx, query, args...)
	if err != nil {
		return "the running executions could not be read."
	}
	defer rows.Close()
	var labels []string
	for rows.Next() {
		var l string
		if rows.Scan(&l) == nil {
			labels = append(labels, "“"+l+"”")
		}
	}
	if len(labels) >= limit {
		return fmt.Sprintf("all %d execution slots are taken by %s; see Settings › Executions.", limit, strings.Join(labels, ", "))
	}
	return "no execution slot was given to it; check that Core's execution worker is running (Settings › Executions)."
}
