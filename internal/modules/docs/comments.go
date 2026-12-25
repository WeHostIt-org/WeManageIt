package docs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Comments, mentions and page watching (DW6). Anyone who may read a page
// may read and add its comments; authors edit their own (the earlier text
// is kept, for the page's administrators), and authors and the page's
// administrators delete them (the row stays, its text is no longer shown,
// and who deleted it is). Writing @username in a comment tells that
// person, and people who watch a page hear of its comments and edits.
//
// A comment or an edit only records a notice (docs_notices) in its own
// transaction; the background work (notices.go) sends them after commit,
// deciding every recipient as the request gate would see them at that
// moment: someone who may not read the page is never told of it, not even
// that it exists.

const (
	maxCommentBytes = 4000
	maxPageComments = 1000
	maxMentions     = 10
	maxCommentEdits = 50
	commentRate     = 30
	healthRate      = 10
	watchQuiet      = 15 * time.Minute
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
	// Deleted comments keep their place in a thread without their text;
	// DeletedBy and DeletedAt say who deleted it and when.
	Deleted   bool       `json:"deleted"`
	DeletedBy string     `json:"deletedBy,omitempty"`
	DeletedAt *time.Time `json:"deletedAt,omitempty"`
	// Mine and CanDelete say what the caller may do with it.
	Mine      bool `json:"mine"`
	CanDelete bool `json:"canDelete"`
	// Earlier holds the comment's earlier texts, oldest first, for the
	// page's administrators only.
	Earlier []CommentEdit `json:"earlier,omitempty"`
}

// CommentEdit is a comment's text before an edit.
type CommentEdit struct {
	Body     string    `json:"body"`
	EditedBy string    `json:"editedBy"`
	EditedAt time.Time `json:"editedAt"`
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

// hit counts one use of key in the caller's tenant and says whether it is
// within max for the window. The count is kept in the database, so it
// holds across Core nodes.
func (m *Module) hit(ctx context.Context, q querier, key string, max int, window time.Duration) (bool, error) {
	// A demo limits its visitors itself, and its database is read-only.
	if platform.DatabaseReadOnly(ctx) {
		return true, nil
	}
	var hits int
	err := q.QueryRow(ctx, `INSERT INTO docs_limits(tenant_id,key,window_start,hits) VALUES($1,$2,now(),1)
 ON CONFLICT (tenant_id,key) DO UPDATE SET
 hits=CASE WHEN docs_limits.window_start<now()-make_interval(secs=>$3) THEN 1 ELSE docs_limits.hits+1 END,
 window_start=CASE WHEN docs_limits.window_start<now()-make_interval(secs=>$3) THEN now() ELSE docs_limits.window_start END
 RETURNING hits`, tenantOf(ctx), key, window.Seconds()).Scan(&hits)
	return hits <= max, err
}

// commentResource names a comment in the audit trail.
func commentResource(page, comment string) string {
	return "docs page " + page + " comment " + comment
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
	rows, err := m.DB.Query(ctx, `SELECT id::text,COALESCE(parent_id::text,''),author_id,author_name,body,created_at,edited_at,deleted_at,deleted_by
 FROM docs_comments WHERE tenant_id=$1 AND page_id=$2 ORDER BY created_at,id LIMIT $3`, t, p.ID, maxPageComments)
	if err != nil {
		fail(w, err, "Comments")
		return
	}
	admin := wd.level(p.ID) >= Admin
	out := Comments{Comments: []Comment{}}
	at := map[string]int{}
	for rows.Next() {
		c := Comment{PageID: p.ID}
		if err := rows.Scan(&c.ID, &c.ParentID, &c.AuthorID, &c.AuthorName, &c.Body, &c.CreatedAt, &c.EditedAt, &c.DeletedAt, &c.DeletedBy); err != nil {
			rows.Close()
			fail(w, err, "Comments")
			return
		}
		c.Deleted = c.DeletedAt != nil
		if c.Deleted {
			c.Body = ""
		}
		c.Mine = c.AuthorID == v.UserID && v.UserID != ""
		c.CanDelete = !c.Deleted && (c.Mine || admin)
		at[c.ID] = len(out.Comments)
		out.Comments = append(out.Comments, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		fail(w, err, "Comments")
		return
	}
	// Earlier texts, for the page's administrators, of comments not deleted.
	if admin && len(at) > 0 {
		erows, err := m.DB.Query(ctx, `SELECT e.comment_id::text,e.body,e.edited_by,e.edited_at FROM docs_comment_edits e JOIN docs_comments c ON c.tenant_id=e.tenant_id AND c.id=e.comment_id
 WHERE e.tenant_id=$1 AND c.page_id=$2 AND c.deleted_at IS NULL ORDER BY e.comment_id,e.n LIMIT $3`, t, p.ID, maxPageComments*4)
		if err != nil {
			fail(w, err, "Comments")
			return
		}
		for erows.Next() {
			var id string
			var e CommentEdit
			if erows.Scan(&id, &e.Body, &e.EditedBy, &e.EditedAt) == nil {
				if i, ok := at[id]; ok {
					out.Comments[i].Earlier = append(out.Comments[i].Earlier, e)
				}
			}
		}
		erows.Close()
	}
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
	_, p, err := m.pageWorld(ctx, v, r.PathValue("id"), View)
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
	if ok, err := m.hit(ctx, m.DB, "comment:"+v.UserID, commentRate, time.Minute); err != nil {
		fail(w, err, "Comment")
		return
	} else if !ok {
		platform.Error(w, 429, "Too many comments at once; wait a minute")
		return
	}
	t := tenantOf(ctx)
	c := Comment{ID: platform.ID(), PageID: p.ID, ParentID: in.ParentID, AuthorID: v.UserID, AuthorName: u.Username, Body: body, Mine: true, CanDelete: true}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// Lock the page first, then count: comments added meanwhile are
		// committed and counted.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM docs_pages WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, t, p.ID).Scan(&one); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return refuse(409, "The page was moved to the trash meanwhile")
			}
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM docs_comments WHERE tenant_id=$1 AND page_id=$2`, t, p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxPageComments {
			return refuse(409, fmt.Sprintf("A page holds at most %d comments", maxPageComments))
		}
		var parent any
		if in.ParentID != "" {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM docs_comments WHERE tenant_id=$1 AND page_id=$2 AND id=$3 AND parent_id IS NULL AND deleted_at IS NULL)`, t, p.ID, in.ParentID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return refuse(400, "Answer a comment of this page that is not itself an answer and was not deleted")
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
		// Notices: one per person mentioned (of the tenant, active), and one
		// for the page's watchers. They are sent after commit.
		excerpt := cutBytes(body, 300)
		if len(body) > 300 {
			excerpt = cutBytes(body, 297) + "…"
		}
		if names := mentions(body); len(names) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO docs_notices(id,tenant_id,page_id,kind,recipient_id,actor_id,actor_name,comment_id,excerpt)
 SELECT gen_random_uuid(),$1,$2,'mention',u.id::text,$3,$4,$5,$6 FROM users u WHERE lower(u.username)=ANY($7) AND u.status='active' AND u.id::text<>$3 AND `+memberOfAt(8),
				t, p.ID, v.UserID, u.Username, c.ID, excerpt, names, t); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO docs_notices(id,tenant_id,page_id,kind,actor_id,actor_name,comment_id,excerpt) VALUES($1,$2,$3,'comment',$4,$5,$6,$7)`,
			platform.ID(), t, p.ID, v.UserID, u.Username, c.ID, excerpt)
		return err
	})
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	m.wakeUp()
	platform.Audit(m.DB, r, "docs.comment.create", commentResource(p.ID, c.ID), "success")
	platform.JSON(w, 201, c)
}

// memberOfAt is memberOf with the tenant as parameter $n.
func memberOfAt(n int) string {
	return strings.ReplaceAll(memberOf, "$1", fmt.Sprintf("$%d", n))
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
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var old string
		if err := tx.QueryRow(ctx, `SELECT body FROM docs_comments WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, t, c.ID).Scan(&old); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errNotFound
			}
			return err
		}
		if old == body {
			return tx.QueryRow(ctx, `SELECT edited_at FROM docs_comments WHERE tenant_id=$1 AND id=$2`, t, c.ID).Scan(&c.EditedAt)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM docs_comment_edits WHERE tenant_id=$1 AND comment_id=$2`, t, c.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxCommentEdits {
			return refuse(409, fmt.Sprintf("A comment can be edited at most %d times; write a new one", maxCommentEdits))
		}
		// The earlier text is kept, for the page's administrators.
		if _, err := tx.Exec(ctx, `INSERT INTO docs_comment_edits(comment_id,tenant_id,n,body,edited_by) VALUES($1,$2,$3,$4,$5)`, c.ID, t, n+1, old, platform.CurrentUser(r).Username); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `UPDATE docs_comments SET body=$3,edited_at=now() WHERE tenant_id=$1 AND id=$2 RETURNING edited_at`, t, c.ID, body).Scan(&c.EditedAt)
	})
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	c.Body, c.Mine, c.CanDelete = body, true, true
	platform.Audit(m.DB, r, "docs.comment.update", commentResource(p.ID, c.ID), "success")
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
	platform.Audit(m.DB, r, "docs.comment.delete", commentResource(p.ID, c.ID), "success")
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

// pageEdited records that a page changed, for its watchers (pages.go,
// after the save committed). It never fails the save.
func (m *Module) pageEdited(ctx context.Context, page, editorID, editor string) {
	if m.Inbox == nil {
		return
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO docs_notices(id,tenant_id,page_id,kind,actor_id,actor_name) VALUES($1,$2,$3,'edit',$4,$5)`,
		platform.ID(), tenantOf(ctx), page, editorID, editor); err == nil {
		m.wakeUp()
	}
}
