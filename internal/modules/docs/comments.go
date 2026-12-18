package docs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Comments, mentions and page watching (DW6). Anyone who may read a page
// may read and add its comments; authors edit their own, and authors and
// the page's administrators delete them (the row stays, its text is no
// longer shown). Writing @username in a comment tells that person, and
// people who watch a page hear of its comments and edits. Every
// notification is decided as its recipient when it is sent: someone who
// may not read the page is never told of it, not even that it exists.

const (
	maxCommentBytes  = 4000
	maxPageComments  = 1000
	maxMentions      = 10
	commentRate      = 30
	watchQuiet       = 15 * time.Minute
	maxWatchesNotify = 200
)

// Comment is a comment on a page.
type Comment struct {
	ID         string     `json:"id"`
	PageID     string     `json:"pageId"`
	ParentID   string     `json:"parentId,omitempty"`
	AuthorID   string     `json:"authorId"`
	AuthorName string     `json:"authorName"`
	Body       string     `json:"body"`
	CreatedAt  time.Time  `json:"createdAt"`
	EditedAt   *time.Time `json:"editedAt,omitempty"`
	// Deleted comments keep their place in a thread without their text.
	Deleted bool `json:"deleted"`
	// Mine and CanDelete say what the caller may do with it.
	Mine      bool `json:"mine"`
	CanDelete bool `json:"canDelete"`
}

// Comments are a page's comments, oldest first, and whether the caller
// watches the page.
type Comments struct {
	Comments []Comment `json:"comments"`
	Watching bool      `json:"watching"`
}

// CommentInput writes a comment (parentId answers another one).
type CommentInput struct {
	Body     string `json:"body"`
	ParentID string `json:"parentId"`
}

var commentLimits = &limiter{window: time.Minute, max: 50000}

// mentionPattern finds @username in a comment.
var mentionPattern = regexp.MustCompile(`(?:^|[^\w@.])@([A-Za-z0-9][A-Za-z0-9._-]{0,63})`)

func mentions(body string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range mentionPattern.FindAllStringSubmatch(body, -1) {
		u := strings.ToLower(strings.TrimRight(m[1], "._-"))
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
		if len(out) >= maxMentions {
			break
		}
	}
	return out
}

func cleanComment(body string) (string, error) {
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	switch {
	case body == "":
		return "", refuse(400, "Write a comment first")
	case len(body) > maxCommentBytes:
		return "", refuse(400, fmt.Sprintf("A comment is at most %d characters", maxCommentBytes))
	case strings.ContainsRune(body, 0):
		return "", refuse(400, "A comment may not hold a null character")
	}
	return body, nil
}

func (m *Module) listComments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, p, err := m.pageWorld(ctx, v, r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,COALESCE(parent_id::text,''),author_id,author_name,body,created_at,edited_at,deleted_at IS NOT NULL
 FROM docs_comments WHERE tenant_id=$1 AND page_id=$2 ORDER BY created_at,id LIMIT $3`, t, p.ID, maxPageComments)
	if err != nil {
		fail(w, err, "Comments")
		return
	}
	admin := wd.level(p.ID) >= Admin
	out := Comments{Comments: []Comment{}}
	for rows.Next() {
		c := Comment{PageID: p.ID}
		if err := rows.Scan(&c.ID, &c.ParentID, &c.AuthorID, &c.AuthorName, &c.Body, &c.CreatedAt, &c.EditedAt, &c.Deleted); err != nil {
			rows.Close()
			fail(w, err, "Comments")
			return
		}
		if c.Deleted {
			c.Body = ""
		}
		c.Mine = c.AuthorID == v.UserID && v.UserID != ""
		c.CanDelete = !c.Deleted && (c.Mine || admin)
		out.Comments = append(out.Comments, c)
	}
	rows.Close()
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM docs_watches WHERE tenant_id=$1 AND page_id=$2 AND user_id=$3)`, t, p.ID, v.UserID).Scan(&out.Watching)
	platform.JSON(w, 200, out)
}

func (m *Module) addComment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	u := platform.CurrentUser(r)
	if v.UserID == "" {
		platform.Error(w, 401, "Sign in to comment")
		return
	}
	wd, p, err := m.pageWorld(ctx, v, r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt != nil {
		platform.Error(w, 409, "The page is in the trash; restore it first")
		return
	}
	var in CommentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	body, err := cleanComment(in.Body)
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	if in.ParentID != "" && !uuidPattern.MatchString(in.ParentID) {
		platform.Error(w, 400, "parentId is a comment's ID")
		return
	}
	if !commentLimits.allow(v.UserID, commentRate) {
		platform.Error(w, 429, "Too many comments at once; wait a minute")
		return
	}
	t := tenantOf(ctx)
	c := Comment{ID: platform.ID(), PageID: p.ID, ParentID: in.ParentID, AuthorID: v.UserID, AuthorName: u.Username, Body: body, Mine: true, CanDelete: true}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The page's row is locked, so the count holds.
		var n int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM docs_comments WHERE tenant_id=$1 AND page_id=$2) FROM docs_pages WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, t, p.ID).Scan(&n); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return refuse(409, "The page was moved to the trash meanwhile")
			}
			return err
		}
		if n >= maxPageComments {
			return refuse(409, fmt.Sprintf("A page holds at most %d comments", maxPageComments))
		}
		var parent any
		if in.ParentID != "" {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM docs_comments WHERE tenant_id=$1 AND page_id=$2 AND id=$3 AND parent_id IS NULL)`, t, p.ID, in.ParentID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return refuse(400, "Answer a comment of this page that is not itself an answer")
			}
			parent = in.ParentID
		}
		if err := tx.QueryRow(ctx, `INSERT INTO docs_comments(id,tenant_id,page_id,parent_id,author_id,author_name,body) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING created_at`,
			c.ID, t, p.ID, parent, c.AuthorID, c.AuthorName, body).Scan(&c.CreatedAt); err != nil {
			return err
		}
		// Commenting watches the page.
		if _, err := tx.Exec(ctx, `INSERT INTO docs_watches(page_id,tenant_id,user_id,notified_at) VALUES($1,$2,$3,now()) ON CONFLICT DO NOTHING`, p.ID, t, v.UserID); err != nil {
			return err
		}
		title := u.Username + " commented on " + p.Title
		told := map[string]bool{v.UserID: true}
		// People mentioned, then the page's watchers.
		ids, err := m.usersNamed(ctx, tx, mentions(body))
		if err != nil {
			return err
		}
		for _, id := range ids {
			if told[id] {
				continue
			}
			told[id] = true
			if err := m.tell(ctx, tx, wd, p.ID, id, u.Username+" mentioned you on "+p.Title, body); err != nil {
				return err
			}
		}
		return m.tellWatchers(ctx, tx, wd, p.ID, told, title, body, false)
	})
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	platform.Audit(m.DB, r, "docs.comment.create", p.ID, "success")
	platform.JSON(w, 201, c)
}

// commentOf loads a comment with its page's world, for its page's readers.
func (m *Module) commentOf(ctx context.Context, v Viewer, id string) (*world, Page, Comment, error) {
	var c Comment
	if !uuidPattern.MatchString(id) {
		return nil, Page{}, c, errNotFound
	}
	err := m.DB.QueryRow(ctx, `SELECT id::text,page_id::text,author_id,author_name,body,created_at,deleted_at IS NOT NULL FROM docs_comments WHERE tenant_id=$1 AND id=$2`,
		tenantOf(ctx), id).Scan(&c.ID, &c.PageID, &c.AuthorID, &c.AuthorName, &c.Body, &c.CreatedAt, &c.Deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, Page{}, c, errNotFound
	}
	if err != nil {
		return nil, Page{}, c, err
	}
	wd, p, err := m.pageWorld(ctx, v, c.PageID, View)
	if err != nil {
		return nil, p, c, err
	}
	if c.Deleted {
		return nil, p, c, errNotFound
	}
	return wd, p, c, nil
}

func (m *Module) editComment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	_, p, c, err := m.commentOf(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	if c.AuthorID != v.UserID || v.UserID == "" {
		platform.Error(w, 403, "Only its author edits a comment")
		return
	}
	var in CommentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	body, err := cleanComment(in.Body)
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	if err := m.DB.QueryRow(ctx, `UPDATE docs_comments SET body=$3,edited_at=now() WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL RETURNING edited_at`, tenantOf(ctx), c.ID, body).Scan(&c.EditedAt); err != nil {
		fail(w, err, "Comment")
		return
	}
	c.Body, c.Mine, c.CanDelete = body, true, true
	platform.Audit(m.DB, r, "docs.comment.update", p.ID, "success")
	platform.JSON(w, 200, c)
}

func (m *Module) deleteComment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, p, c, err := m.commentOf(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	if (c.AuthorID != v.UserID || v.UserID == "") && wd.level(p.ID) < Admin {
		platform.Error(w, 403, "Only its author or the page's administrators delete a comment")
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE docs_comments SET deleted_at=now(),deleted_by=$3 WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL`, tenantOf(ctx), c.ID, platform.CurrentUser(r).Username); err != nil {
		fail(w, err, "Comment")
		return
	}
	platform.Audit(m.DB, r, "docs.comment.delete", p.ID, "success")
	w.WriteHeader(204)
}

func (m *Module) watchPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if v.UserID == "" {
		platform.Error(w, 401, "Sign in to watch pages")
		return
	}
	_, p, err := m.pageWorld(ctx, v, r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO docs_watches(page_id,tenant_id,user_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.ID, tenantOf(ctx), v.UserID); err != nil {
		fail(w, err, "Page")
		return
	}
	platform.Audit(m.DB, r, "docs.page.watch", p.ID, "success")
	w.WriteHeader(204)
}

// unwatchPage stops watching; it answers the same whether or not the page
// is still readable, so a person can always stop.
func (m *Module) unwatchPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) || v.UserID == "" {
		platform.Error(w, 404, "Page not found")
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM docs_watches WHERE tenant_id=$1 AND page_id=$2 AND user_id=$3`, tenantOf(ctx), id, v.UserID); err != nil {
		fail(w, err, "Page")
		return
	}
	platform.Audit(m.DB, r, "docs.page.unwatch", id, "success")
	w.WriteHeader(204)
}

// usersNamed are the active people with these user names, of the tenant.
func (m *Module) usersNamed(ctx context.Context, q querier, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, `SELECT id::text FROM users WHERE lower(username)=ANY($1) AND status='active' ORDER BY username`, names)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// viewerOf is a person as Docs decides their rights, when they are active
// and (inside a tenant) a member of it; ok false otherwise.
func (m *Module) viewerOf(ctx context.Context, q querier, userID string) (Viewer, bool) {
	v := Viewer{UserID: userID, Groups: map[string]bool{}}
	var role string
	var member bool
	err := q.QueryRow(ctx, `SELECT u.role,
 ($2::bigint=1 OR to_regclass('tenant_members') IS NULL OR EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.tenant_id=$2 AND x.removed_at IS NULL))
 FROM users u WHERE u.id::text=$1 AND u.status='active'`, userID, tenantOf(ctx)).Scan(&role, &member)
	if err != nil || !member {
		return v, false
	}
	v.Admin = role == "admin"
	rows, err := q.Query(ctx, `SELECT group_id::text FROM iam_group_members WHERE tenant_id=$1 AND user_id::text=$2`, tenantOf(ctx), userID)
	if err != nil {
		return v, false
	}
	defer rows.Close()
	for rows.Next() {
		var g string
		if rows.Scan(&g) == nil {
			v.Groups[g] = true
		}
	}
	return v, rows.Err() == nil
}

// mayRead says a person may read a page now.
func (m *Module) mayRead(ctx context.Context, q querier, space, page, userID string) (*world, bool) {
	v, ok := m.viewerOf(ctx, q, userID)
	if !ok {
		return nil, false
	}
	wd, err := m.loadWorldWith(ctx, q, v, space, false)
	if err != nil {
		return nil, false
	}
	if n := wd.nodes[page]; n == nil || n.Deleted || wd.level(page) < View {
		return nil, false
	}
	return wd, true
}

// tell notifies one person about a page, only when they may read it, with
// the page's address as they see it.
func (m *Module) tell(ctx context.Context, tx pgx.Tx, wd *world, page, userID, title, body string) error {
	if m.Inbox == nil {
		return nil
	}
	theirs, ok := m.mayRead(ctx, tx, wd.space.ID, page, userID)
	if !ok {
		return nil
	}
	link := "#docs/" + theirs.space.Key + "/" + theirs.shownPath(page)
	if len(body) > 300 {
		body = cutBytes(body, 297) + "…"
	}
	// A notification that cannot be stored never stops the change itself.
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error { return m.Inbox(ctx, sp, userID, cutBytes(title, 200), body, link) })
	if err != nil {
		slog.Warn("docs notification", "error", err)
	}
	return nil
}

// tellWatchers notifies a page's watchers other than those in told.
// quiet leaves out watchers told about this page in the last watchQuiet
// (edits, which come often).
func (m *Module) tellWatchers(ctx context.Context, tx pgx.Tx, wd *world, page string, told map[string]bool, title, body string, quiet bool) error {
	if m.Inbox == nil {
		return nil
	}
	cond := ``
	if quiet {
		cond = ` AND (notified_at IS NULL OR notified_at < now()-make_interval(secs=>` + fmt.Sprint(int(watchQuiet.Seconds())) + `))`
	}
	rows, err := tx.Query(ctx, `SELECT user_id FROM docs_watches WHERE tenant_id=$1 AND page_id=$2`+cond+` ORDER BY created_at LIMIT $3`, tenantOf(ctx), page, maxWatchesNotify)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if told[id] {
			continue
		}
		told[id] = true
		if err := m.tell(ctx, tx, wd, page, id, title, body); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_watches SET notified_at=now() WHERE tenant_id=$1 AND page_id=$2 AND user_id=$3`, tenantOf(ctx), page, id); err != nil {
			return err
		}
	}
	return nil
}

// pageEdited tells a page's watchers it changed (pages.go, after a save).
// It runs after the save committed and never fails it.
func (m *Module) pageEdited(ctx context.Context, wd *world, page, title, editorID, editor string) {
	if m.Inbox == nil {
		return
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		return m.tellWatchers(ctx, tx, wd, page, map[string]bool{editorID: true}, editor+" changed "+title, "", true)
	})
	if err != nil {
		slog.Warn("docs watchers", "error", err)
	}
}
