package jobs

import (
	"context"
	"fmt"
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
