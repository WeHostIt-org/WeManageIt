package work

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Ranks order a project's issues in the backlog and on boards. A rank is
// a base-36 fraction written as its digits ("h000000000012", "q", "q8"),
// compared byte by byte (COLLATE "C"). A rank between two others always
// exists, so moving an issue changes only that issue; ranks that grow
// long are spread out again (rebalance).
const rankDigits = "0123456789abcdefghijklmnopqrstuvwxyz"

// maxRank is the length past which a project's ranks are spread out.
const maxRank = 64

// Between is a rank after a and before b. An empty a is the start, an
// empty b the end; a must sort before b.
func Between(a, b string) string {
	var out []byte
	upper := b != ""
	for i := 0; ; i++ {
		lo := 0
		if i < len(a) {
			lo = strings.IndexByte(rankDigits, a[i])
		}
		hi := len(rankDigits)
		if upper && i < len(b) {
			hi = strings.IndexByte(rankDigits, b[i])
		}
		if hi < lo {
			// Only when b does not sort after a: end after a instead of
			// looping.
			hi, upper = len(rankDigits), false
		}
		switch {
		case hi-lo >= 2:
			return string(append(out, rankDigits[(lo+hi)/2]))
		case hi-lo == 1:
			// Nothing fits at this digit: keep a's and look further, where
			// b no longer limits.
			out = append(out, rankDigits[lo])
			upper = false
		default:
			out = append(out, rankDigits[lo])
		}
	}
}

// rankLastTx puts an issue at the end of its project's ranking.
func rankLastTx(ctx context.Context, tx pgx.Tx, projectID, issueID string) error {
	var last string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(rank COLLATE "C"),'') FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text<>$3`,
		tenantOf(ctx), projectID, issueID).Scan(&last); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE work_issues SET rank=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), issueID, Between(last, ""))
	return err
}

// rankTx moves an issue just before another (before) or just after one
// (after) in its project. The project row is locked first, so moves at
// the same time happen one after the other and each sees the other's
// result: the order stays what the last move asked for.
func rankTx(ctx context.Context, tx pgx.Tx, projectID, issueID, before, after string) error {
	t := tenantOf(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM work_projects WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, t, projectID); err != nil {
		return err
	}
	neighbour := func(id string) (string, error) {
		var r string
		err := tx.QueryRow(ctx, `SELECT rank FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text=$3 AND deleted_at IS NULL`, t, projectID, id).Scan(&r)
		if err != nil {
			return "", refuse(409, "The issue to rank next to is not in this project")
		}
		return r, nil
	}
	var lo, hi string
	var err error
	switch {
	case before != "" && before != issueID:
		if hi, err = neighbour(before); err != nil {
			return err
		}
		// The issue sorted just before it now, other than the one moving.
		if err = tx.QueryRow(ctx, `SELECT COALESCE(max(rank COLLATE "C"),'') FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text<>$3 AND rank COLLATE "C" < $4 COLLATE "C"`,
			t, projectID, issueID, hi).Scan(&lo); err != nil {
			return err
		}
	case after != "" && after != issueID:
		if lo, err = neighbour(after); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `SELECT COALESCE(min(rank COLLATE "C"),'') FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text<>$3 AND rank COLLATE "C" > $4 COLLATE "C"`,
			t, projectID, issueID, lo).Scan(&hi); err != nil {
			return err
		}
	default:
		return nil
	}
	if lo == hi {
		// Equal ranks (never written by Between) are spread out first.
		if err := rebalanceTx(ctx, tx, projectID); err != nil {
			return err
		}
		return rankTx(ctx, tx, projectID, issueID, before, after)
	}
	r := Between(lo, hi)
	if _, err := tx.Exec(ctx, `UPDATE work_issues SET rank=$3 WHERE tenant_id=$1 AND id::text=$2`, t, issueID, r); err != nil {
		return err
	}
	if len(r) > maxRank {
		return rebalanceTx(ctx, tx, projectID)
	}
	return nil
}

// rebalanceTx spreads a project's ranks out again, keeping their order.
func rebalanceTx(ctx context.Context, tx pgx.Tx, projectID string) error {
	_, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE work_issues i SET rank='h'||lpad((o.n*1000)::text,%d,'0')
 FROM (SELECT id,row_number() OVER (ORDER BY rank COLLATE "C",number) AS n FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2) o
 WHERE i.tenant_id=$1 AND i.id=o.id`, 15), tenantOf(ctx), projectID)
	return err
}
