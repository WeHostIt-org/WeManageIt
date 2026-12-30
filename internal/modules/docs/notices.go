package docs

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
)

// Notices (DW6) are sent by the background work, after the comment or
// edit that made them committed, never while a page is locked. For each
// page the space's rules and tree are loaded once; every recipient is then
// decided as the request gate would decide them now: active, of the
// tenant by the same rule Docs uses everywhere (memberOf), an instance
// administrator only in the platform tenant (inside a tenant nobody is),
// with their groups. Watchers are paged through whole and filtered by
// access; none is dropped by a cap. A watcher hears of the comments a run
// finds as one notification, and of edits at most every watchQuiet.

const (
	noticePages    = 20
	watcherPage    = 500
	mentionRate    = 20
	noticeShown    = 5
	systemViewerID = "\x00docs-notices"
)

// as is w seen by another viewer: the rules and tree are shared, what is
// worked out from them is not. w must hold the whole tree (loaded by an
// administrator).
func (w *world) as(v Viewer) *world {
	c := &world{v: v, space: w.space, rules: w.rules, nodes: w.nodes}
	c.prepare()
	return c
}

// recipients are the viewers of these people, as the request gate would
// see them in tenant t now; people who are not active or not of the tenant
// are left out.
func recipients(ctx context.Context, q querier, t int64, ids []string) (map[string]Viewer, error) {
	out := map[string]Viewer{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT u.id::text,CASE WHEN $1::bigint=1 THEN u.role ELSE (SELECT x.role FROM tenant_members x WHERE x.user_id=u.id AND x.removed_at IS NULL AND x.tenant_id=$1) END FROM users u WHERE u.id::text=ANY($2) AND u.status='active' AND `+memberOf, t, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, role string
		if err := rows.Scan(&id, &role); err != nil {
			rows.Close()
			return nil, err
		}
		// Inside a tenant its Owners and Admins administer Docs.
		out[id] = Viewer{UserID: id, Admin: role == "admin" || (t != 1 && role == "owner"), Groups: map[string]bool{}}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = q.Query(ctx, `SELECT user_id::text,group_id::text FROM `+groupMembers+` WHERE tenant_id=$1 AND user_id::text=ANY($2)`, t, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, g string
		if err := rows.Scan(&id, &g); err != nil {
			return nil, err
		}
		if v, ok := out[id]; ok {
			v.Groups[g] = true
		}
	}
	return out, rows.Err()
}

// readers keeps the people of ids who may read page in the space of base.
func readers(ctx context.Context, q querier, t int64, base *world, page string, ids []string) (map[string]*world, error) {
	vs, err := recipients(ctx, q, t, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]*world{}
	for id, v := range vs {
		wd := base.as(v)
		if n := wd.nodes[page]; n != nil && !n.Deleted && wd.level(page) >= View {
			out[id] = wd
		}
	}
	return out, nil
}

type notice struct {
	kind, recipient, actor, actorName, excerpt string
	at                                         time.Time
}

func (m *Module) noticeBatch(ctx context.Context) (int, error) {
	rows, err := m.DB.Query(ctx, `SELECT tenant_id,page_id::text FROM docs_notices WHERE sent_at IS NULL GROUP BY 1,2 ORDER BY min(created_at) LIMIT $1`, noticePages)
	if err != nil {
		return 0, err
	}
	type pg struct {
		t  int64
		id string
	}
	var list []pg
	for rows.Next() {
		var p pg
		if err := rows.Scan(&p.t, &p.id); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, p := range list {
		tctx := tenant.With(ctx, tenant.ID(p.t))
		if err := pgx.BeginFunc(tctx, m.DB, func(tx pgx.Tx) error { return m.sendNotices(tctx, tx, p.t, p.id) }); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// sendNotices sends a page's pending notices. Claiming them (sent_at) and
// sending happen in one transaction, so two Core nodes never send one
// twice.
func (m *Module) sendNotices(ctx context.Context, tx pgx.Tx, t int64, page string) error {
	rows, err := tx.Query(ctx, `UPDATE docs_notices SET sent_at=now() WHERE tenant_id=$1 AND page_id=$2 AND sent_at IS NULL
 RETURNING kind,recipient_id,actor_id,actor_name,excerpt,created_at`, t, page)
	if err != nil {
		return err
	}
	var list []notice
	for rows.Next() {
		var n notice
		if err := rows.Scan(&n.kind, &n.recipient, &n.actor, &n.actorName, &n.excerpt, &n.at); err != nil {
			rows.Close()
			return err
		}
		list = append(list, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 || m.Inbox == nil {
		return err
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].at.Before(list[j].at) })
	var space string
	if err := tx.QueryRow(ctx, `SELECT space_id::text FROM docs_pages WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL`, t, page).Scan(&space); err != nil {
		// The page went to the trash: nobody is told.
		return m.noticeOutcome(ctx, tx, t, page, "page not available")
	}
	base, err := m.loadWorldWith(ctx, tx, Viewer{UserID: systemViewerID, Admin: true, Groups: map[string]bool{}}, space, false)
	if err != nil || base.nodes[page] == nil {
		return m.noticeOutcome(ctx, tx, t, page, "page not available")
	}
	title := base.nodes[page].Title
	send := func(to string, wd *world, subject, body string) {
		link := "#docs/" + wd.space.Key + "/" + wd.shownPath(page)
		// A notification that cannot be stored never stops the others.
		if err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error { return m.Inbox(ctx, sp, to, cutBytes(subject, 200), body, link) }); err != nil {
			slog.Warn("docs notification", "error", err)
		}
	}
	told := map[string]bool{}
	// Mentions: each person at most mentionRate times an hour.
	var named []string
	for _, n := range list {
		if n.kind == "mention" {
			named = append(named, n.recipient)
		}
	}
	may, err := readers(ctx, tx, t, base, page, named)
	if err != nil {
		return err
	}
	for _, n := range list {
		if n.kind != "mention" || told[n.recipient] || n.recipient == n.actor {
			continue
		}
		wd, ok := may[n.recipient]
		if !ok {
			continue
		}
		if ok, err := m.hit(ctx, tx, "mention:"+n.recipient, mentionRate, time.Hour); err != nil {
			return err
		} else if !ok {
			continue
		}
		told[n.recipient] = true
		send(n.recipient, wd, n.actorName+" mentioned you on "+title, n.excerpt)
	}
	var comments, edits []notice
	for _, n := range list {
		switch n.kind {
		case "comment":
			comments = append(comments, n)
		case "edit":
			edits = append(edits, n)
		}
	}
	if len(comments) == 0 && len(edits) == 0 {
		return nil
	}
	// Watchers, a page of them at a time, every one of them.
	after := ""
	for {
		wrows, err := tx.Query(ctx, `SELECT user_id,(notified_at IS NULL OR notified_at<now()-make_interval(secs=>$5)) FROM docs_watches WHERE tenant_id=$1 AND page_id=$2 AND user_id>$3 ORDER BY user_id LIMIT $4`, t, page, after, watcherPage, watchQuiet.Seconds())
		if err != nil {
			return err
		}
		var ids []string
		stale := map[string]bool{}
		for wrows.Next() {
			var id string
			var old bool
			if err := wrows.Scan(&id, &old); err != nil {
				wrows.Close()
				return err
			}
			ids = append(ids, id)
			stale[id] = old
		}
		wrows.Close()
		if err := wrows.Err(); err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		after = ids[len(ids)-1]
		may, err := readers(ctx, tx, t, base, page, ids)
		if err != nil {
			return err
		}
		var notified []string
		for _, id := range ids {
			wd, ok := may[id]
			if !ok || told[id] {
				continue
			}
			subject, body := watcherNotice(id, title, comments, edits, stale[id])
			if subject == "" {
				continue
			}
			send(id, wd, subject, body)
			notified = append(notified, id)
		}
		if len(notified) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE docs_watches SET notified_at=now() WHERE tenant_id=$1 AND page_id=$2 AND user_id=ANY($3)`, t, page, notified); err != nil {
				return err
			}
		}
		if len(ids) < watcherPage {
			break
		}
	}
	return nil
}

// watcherNotice is what one watcher is told: the comments of others as one
// notification, or else the edits of others when they were not told of
// the page within watchQuiet.
func watcherNotice(id, title string, comments, edits []notice, stale bool) (string, string) {
	var theirs []notice
	for _, n := range comments {
		if n.actor != id {
			theirs = append(theirs, n)
		}
	}
	switch {
	case len(theirs) == 1:
		return theirs[0].actorName + " commented on " + title, theirs[0].excerpt
	case len(theirs) > 1:
		var lines []string
		for i, n := range theirs {
			if i == noticeShown {
				lines = append(lines, fmt.Sprintf("and %d more", len(theirs)-noticeShown))
				break
			}
			lines = append(lines, n.actorName+": "+cutBytes(n.excerpt, 120))
		}
		return fmt.Sprintf("%d new comments on %s", len(theirs), title), strings.Join(lines, "\n")
	}
	if !stale {
		return "", ""
	}
	for i := len(edits) - 1; i >= 0; i-- {
		if edits[i].actor != id {
			return edits[i].actorName + " changed " + title, ""
		}
	}
	return "", ""
}

func (m *Module) noticeOutcome(ctx context.Context, tx pgx.Tx, t int64, page, outcome string) error {
	_, err := tx.Exec(ctx, `UPDATE docs_notices SET outcome=$3 WHERE tenant_id=$1 AND page_id=$2 AND outcome=''`, t, page, outcome)
	return err
}
