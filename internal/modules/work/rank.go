package work

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Ranks order a project's issues in the backlog and on boards. A rank is
// a base-36 fraction written as its digits ("h000000000012", "q", "q8"),
// compared byte by byte (COLLATE "C"). Moving an issue between two others
// changes only that issue while a rank fits between them; when ranks there
// grow long, the issues around the spot are spread out again (a window,
// never the whole project). New issues take the next rank after the last
// one, which keeps its length.
const rankDigits = "0123456789abcdefghijklmnopqrstuvwxyz"

const (
	// maxRank is the length past which the window is spread out.
	maxRank = 64
	// hardRank is the longest rank written (the column allows 128).
	hardRank = 120
	// rankWindow is how many live issues each side of the spot are spread.
	rankWindow = 100
	// firstRank is the rank of a project's first issue.
	firstRank = "h000000000000"
	// rebalanceEvery throttles spreading out, per project.
	rebalanceEvery = time.Second
)

var lastRebalance sync.Map // project ID -> time.Time

// Between is a rank after a and before b (an empty a is the start, an
// empty b the end), and false when none exists: b does not sort after a,
// or nothing sorts between them (such as a and a+"0").
func Between(a, b string) (string, bool) {
	if b != "" && a >= b {
		return "", false
	}
	var out []byte
	upper := b != ""
	for i := 0; i < 1024; i++ {
		lo := 0
		if i < len(a) {
			lo = strings.IndexByte(rankDigits, a[i])
		}
		hi := len(rankDigits)
		if upper {
			if i >= len(b) {
				return "", false
			}
			hi = strings.IndexByte(rankDigits, b[i])
		}
		if lo < 0 || hi < 0 {
			return "", false
		}
		switch {
		case hi-lo >= 2:
			r := string(append(out, rankDigits[(lo+hi)/2]))
			if r <= a || (b != "" && r >= b) {
				return "", false
			}
			return r, true
		case hi-lo == 1:
			out = append(out, rankDigits[lo])
			upper = false
		case hi == lo:
			out = append(out, rankDigits[lo])
		default:
			return "", false
		}
	}
	return "", false
}

// nextRank is the rank after last of the same length, counting up in
// base 36 with a carry; only an all-z rank grows, by one digit.
func nextRank(last string) string {
	if last == "" {
		return firstRank
	}
	b := []byte(last)
	for i := len(b) - 1; i >= 0; i-- {
		d := strings.IndexByte(rankDigits, b[i])
		if d >= 0 && d < len(rankDigits)-1 {
			b[i] = rankDigits[d+1]
			return string(b)
		}
		b[i] = '0'
	}
	return last + "h"
}

// spread is n ranks evenly between lo and hi (exclusive), all of the
// shortest length that fits them; false past hardRank. With w digits, lo
// and hi cut to w digits as numbers a and b, the ranks are a+k·step for k
// in 1..n with step = (b-a)/(n+1): each is above a (so after lo, which a
// is a prefix of or equal to) and below b (so before hi).
func spread(lo, hi string, n int) ([]string, bool) {
	value := func(s string, width int) *big.Int {
		v := new(big.Int)
		for i := 0; i < width; i++ {
			d := 0
			if i < len(s) {
				d = strings.IndexByte(rankDigits, s[i])
			}
			v.Mul(v, big.NewInt(36))
			v.Add(v, big.NewInt(int64(d)))
		}
		return v
	}
	for width := 1; width <= hardRank; width++ {
		a := value(lo, width)
		b := new(big.Int).Exp(big.NewInt(36), big.NewInt(int64(width)), nil)
		if hi != "" {
			b = value(hi, width)
		}
		step := new(big.Int).Sub(b, a)
		step.Div(step, big.NewInt(int64(n+1)))
		if step.Sign() <= 0 {
			continue
		}
		out := make([]string, n)
		cur := new(big.Int).Set(a)
		for k := 0; k < n; k++ {
			cur.Add(cur, step)
			digits := cur.Text(36)
			out[k] = strings.Repeat("0", width-len(digits)) + digits
		}
		if out[0] <= lo || (hi != "" && out[n-1] >= hi) {
			continue
		}
		return out, true
	}
	return nil, false
}

// lockRanks orders ranking in a project. The moving issue's row is locked
// before it, as transitions lock issues, so the two never wait on each
// other in opposite orders.
func lockRanks(ctx context.Context, tx pgx.Tx, projectID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.work.rank:' || $1))`, projectID)
	return err
}

// rankLastTx puts an issue at the end of its project's ranking.
func rankLastTx(ctx context.Context, tx pgx.Tx, projectID, issueID string) error {
	if err := lockRanks(ctx, tx, projectID); err != nil {
		return err
	}
	var last string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(rank COLLATE "C"),'') FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text<>$3`,
		tenantOf(ctx), projectID, issueID).Scan(&last); err != nil {
		return err
	}
	r := nextRank(last)
	if len(r) > hardRank {
		return refuse(409, "The project's ranking is full; rank an issue to spread it out")
	}
	_, err := tx.Exec(ctx, `UPDATE work_issues SET rank=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), issueID, r)
	return err
}

// rankTx moves an issue just before another (before) or just after one
// (after) in its project. The issue's row and then the project's rank
// lock are taken first, so moves at the same time happen one after the
// other and each sees the other's result.
func rankTx(ctx context.Context, tx pgx.Tx, projectID, issueID, before, after string) error {
	t := tenantOf(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM work_issues WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, t, issueID); err != nil {
		return err
	}
	if err := lockRanks(ctx, tx, projectID); err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		lo, hi, pivot, err := rankBounds(ctx, tx, projectID, issueID, before, after)
		if err != nil || pivot == "" {
			return err
		}
		r, ok := Between(lo, hi)
		// Spread out when the rank grows long, unless this project was just
		// spread out: then a longer rank is written, up to hardRank.
		if ok && (len(r) <= maxRank || (len(r) <= hardRank && throttled(projectID))) {
			_, err := tx.Exec(ctx, `UPDATE work_issues SET rank=$3 WHERE tenant_id=$1 AND id::text=$2`, t, issueID, r)
			return err
		}
		if attempt > 0 || throttled(projectID) {
			return refuse(409, "Ranking here is busy; try again in a moment")
		}
		if err := rebalanceTx(ctx, tx, projectID, issueID, pivot); err != nil {
			return err
		}
	}
}

// rankBounds are the ranks the issue goes between and the neighbour's
// rank ("" when there is nothing to do).
func rankBounds(ctx context.Context, tx pgx.Tx, projectID, issueID, before, after string) (lo, hi, pivot string, err error) {
	t := tenantOf(ctx)
	neighbour := func(id string) (string, error) {
		var r string
		if err := tx.QueryRow(ctx, `SELECT rank FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text=$3 AND deleted_at IS NULL`, t, projectID, id).Scan(&r); err != nil {
			return "", refuse(409, "The issue to rank next to is not in this project")
		}
		return r, nil
	}
	switch {
	case before != "" && before != issueID:
		if hi, err = neighbour(before); err != nil {
			return
		}
		err = tx.QueryRow(ctx, `SELECT COALESCE(max(rank COLLATE "C"),'') FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text<>$3 AND id::text<>$5 AND rank COLLATE "C" <= $4 COLLATE "C"`,
			t, projectID, issueID, hi, before).Scan(&lo)
		return lo, hi, hi, err
	case after != "" && after != issueID:
		if lo, err = neighbour(after); err != nil {
			return
		}
		err = tx.QueryRow(ctx, `SELECT COALESCE(min(rank COLLATE "C"),'') FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text<>$3 AND id::text<>$5 AND rank COLLATE "C" >= $4 COLLATE "C"`,
			t, projectID, issueID, lo, after).Scan(&hi)
		return lo, hi, lo, err
	}
	return "", "", "", nil
}

func throttled(projectID string) bool {
	at, ok := lastRebalance.Load(projectID)
	return ok && time.Since(at.(time.Time)) < rebalanceEvery
}

// rebalanceTx spreads out the live issues around pivot (rankWindow each
// side, the moving issue left out) between the ranks just outside them,
// keeping their order. Issues in the trash keep their ranks. A row another
// change holds is not waited for: the move is refused instead.
func rebalanceTx(ctx context.Context, tx pgx.Tx, projectID, issueID, pivot string) error {
	t := tenantOf(ctx)
	lastRebalance.Store(projectID, time.Now())
	rows, err := tx.Query(ctx, `SELECT id::text,rank FROM (
 (SELECT id,rank,number FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND deleted_at IS NULL AND id::text<>$3 AND rank COLLATE "C" < $4 COLLATE "C" ORDER BY rank COLLATE "C" DESC,number DESC LIMIT $5)
 UNION ALL
 (SELECT id,rank,number FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND deleted_at IS NULL AND id::text<>$3 AND rank COLLATE "C" >= $4 COLLATE "C" ORDER BY rank COLLATE "C",number LIMIT $5)) w
 ORDER BY rank COLLATE "C",number`, t, projectID, issueID, pivot, rankWindow)
	if err != nil {
		return err
	}
	var ids, ranks []string
	for rows.Next() {
		var id, r string
		if err := rows.Scan(&id, &r); err != nil {
			rows.Close()
			return err
		}
		ids, ranks = append(ids, id), append(ranks, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM work_issues WHERE tenant_id=$1 AND id::text=ANY($2) ORDER BY id FOR UPDATE NOWAIT`, t, ids); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "55P03" {
			return refuse(409, "Ranking here is busy; try again in a moment")
		}
		return err
	}
	var lo, hi string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(rank COLLATE "C"),'') FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text<>$3 AND NOT id::text=ANY($4) AND rank COLLATE "C" < $5 COLLATE "C"`,
		t, projectID, issueID, ids, ranks[0]).Scan(&lo); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(min(rank COLLATE "C"),'') FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND id::text<>$3 AND NOT id::text=ANY($4) AND rank COLLATE "C" > $5 COLLATE "C"`,
		t, projectID, issueID, ids, ranks[len(ranks)-1]).Scan(&hi); err != nil {
		return err
	}
	next, ok := spread(lo, hi, len(ids))
	if !ok {
		return refuse(409, "Ranking here is full; rank the issues around it elsewhere")
	}
	_, err = tx.Exec(ctx, `UPDATE work_issues i SET rank=n.rank FROM unnest($2::text[],$3::text[]) AS n(id,rank) WHERE i.tenant_id=$1 AND i.id::text=n.id`, t, ids, next)
	return err
}
