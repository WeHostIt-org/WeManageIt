package docs

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
)

// The owners' weekly digest (DW6): once a week, each page owner whose
// pages are past or within seven days of their review-by date gets one
// notification listing them. Only pages the owner may still read are
// listed; an owner who may read none of them is told nothing. Each
// tenant's owners are handled in their tenant, and a digest is recorded
// before it is sent, so several Core nodes never send it twice.

const (
	digestDays   = 7
	digestOwners = 20
	digestPages  = 50
	digestShown  = 15
)

// digestWeek is the ISO week a digest belongs to.
func (m *Module) digestWeek() string {
	y, w := m.now().UTC().ISOWeek()
	return fmt.Sprintf("%d-W%02d", y, w)
}

func (m *Module) digestBatch(ctx context.Context) (int, error) {
	if m.Inbox == nil {
		return 0, nil
	}
	week := m.digestWeek()
	day := m.now().UTC().Format("2006-01-02")
	rows, err := m.DB.Query(ctx, `SELECT p.tenant_id,p.owner_id FROM docs_pages p
 WHERE p.owner_id<>'' AND p.deleted_at IS NULL AND p.review_by IS NOT NULL AND p.review_by<=$2::date+$3::int
 AND NOT EXISTS(SELECT 1 FROM docs_digests d WHERE d.tenant_id=p.tenant_id AND d.owner_id=p.owner_id AND d.week=$1)
 GROUP BY 1,2 ORDER BY 1,2 LIMIT $4`, week, day, digestDays, digestOwners)
	if err != nil {
		return 0, err
	}
	type owner struct {
		t  int64
		id string
	}
	var owners []owner
	for rows.Next() {
		var o owner
		if err := rows.Scan(&o.t, &o.id); err != nil {
			rows.Close()
			return 0, err
		}
		owners = append(owners, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, o := range owners {
		tctx := tenant.With(ctx, tenant.ID(o.t))
		if err := pgx.BeginFunc(tctx, m.DB, func(tx pgx.Tx) error { return m.sendDigest(tctx, tx, o.t, o.id, week, day) }); err != nil {
			return 0, err
		}
	}
	return len(owners), nil
}

func (m *Module) sendDigest(ctx context.Context, tx pgx.Tx, t int64, owner, week, day string) error {
	tag, err := tx.Exec(ctx, `INSERT INTO docs_digests(tenant_id,owner_id,week) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, t, owner, week)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id::text,space_id::text,title,review_by::text FROM docs_pages
 WHERE tenant_id=$1 AND owner_id=$2 AND deleted_at IS NULL AND review_by IS NOT NULL AND review_by<=$3::date+$4::int ORDER BY review_by,title LIMIT $5`,
		t, owner, day, digestDays, digestPages)
	if err != nil {
		return err
	}
	type due struct{ id, space, title, by string }
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.space, &d.title, &d.by); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	vs, err := recipients(ctx, tx, t, []string{owner})
	if err != nil {
		return err
	}
	v, ok := vs[owner]
	if !ok {
		return nil
	}
	worlds := map[string]*world{}
	var lines []string
	overdue, n := 0, 0
	for _, d := range list {
		wd, seen := worlds[d.space]
		if !seen {
			wd, _ = m.loadWorldWith(ctx, tx, v, d.space, false)
			worlds[d.space] = wd
		}
		if wd == nil || wd.nodes[d.id] == nil || wd.nodes[d.id].Deleted || wd.level(d.id) < View {
			continue
		}
		n++
		state := "due " + d.by
		if d.by < day {
			state, overdue = "overdue since "+d.by, overdue+1
		}
		if len(lines) < digestShown {
			lines = append(lines, "- "+d.title+" ("+wd.space.Name+"), "+state)
		}
	}
	if n == 0 {
		return nil
	}
	if n > len(lines) {
		lines = append(lines, fmt.Sprintf("- and %d more", n-len(lines)))
	}
	if _, err := tx.Exec(ctx, `UPDATE docs_digests SET pages=$4 WHERE tenant_id=$1 AND owner_id=$2 AND week=$3`, t, owner, week, n); err != nil {
		return err
	}
	title := plural(n, "page you own needs review", "pages you own need review")
	if overdue > 0 {
		title += fmt.Sprintf(" (%d overdue)", overdue)
	}
	return m.Inbox(ctx, tx, owner, title, strings.Join(lines, "\n"), "#docs/")
}
