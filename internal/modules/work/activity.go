package work

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Comment is a comment on an issue. Internal comments are for staff;
// public ones will also show to customers once the service desk exists.
type Comment struct {
	ID         string     `json:"id"`
	IssueID    string     `json:"issueId"`
	Body       string     `json:"body"`
	Visibility string     `json:"visibility"`
	AuthorID   string     `json:"authorId"`
	AuthorName string     `json:"authorName"`
	CreatedAt  time.Time  `json:"createdAt"`
	EditedAt   *time.Time `json:"editedAt"`
	Reactions  []Reaction `json:"reactions"`
	CanEdit    bool       `json:"canEdit"`
	CanDelete  bool       `json:"canDelete"`
	// Customer marks a comment a customer wrote (portal or email).
	Customer bool `json:"customer"`
	// Limit is who alone reads an internal comment, beside its author, the
	// project's lead and administrators.
	Limit CommentLimit `json:"limit"`
}

// Reaction counts one emoji on a comment.
type Reaction struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
	Mine  bool   `json:"mine"`
}

// CommentInput adds or edits a comment.
type CommentInput struct {
	Body       string `json:"body"`
	Visibility string `json:"visibility"`
	// Limit narrows an internal comment to a group or a right. An edit
	// without it keeps the comment's limit; an empty kind removes it.
	Limit *CommentLimit `json:"limit,omitempty"`
}

// ReactionInput toggles the caller's reaction.
type ReactionInput struct {
	Emoji string `json:"emoji"`
}

// Emojis are the reactions offered.
var Emojis = []string{"thumbs-up", "thumbs-down", "heart", "party", "eyes", "check"}

// Worklog is time logged on an issue.
type Worklog struct {
	ID        string    `json:"id"`
	IssueID   string    `json:"issueId"`
	UserID    string    `json:"userId"`
	UserName  string    `json:"userName"`
	Minutes   int       `json:"minutes"`
	StartedAt time.Time `json:"startedAt"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"createdAt"`
	// CanEdit says the reader may change or remove it.
	CanEdit bool `json:"canEdit" db:"-"`
}

// WorklogInput logs time.
type WorklogInput struct {
	Minutes   int        `json:"minutes"`
	StartedAt *time.Time `json:"startedAt"`
	Note      string     `json:"note"`
}

// Attachment is a file on an issue.
type Attachment struct {
	ID            string    `json:"id"`
	IssueID       string    `json:"issueId"`
	Name          string    `json:"name"`
	ContentType   string    `json:"contentType"`
	Size          int       `json:"size"`
	SHA256        string    `json:"sha256"`
	CreatedBy     string    `json:"createdBy"`
	CreatedByName string    `json:"createdByName"`
	CreatedAt     time.Time `json:"createdAt"`
	// Portal files are shown to the request's customers on the portal.
	Portal bool `json:"portal"`
	// CommentID is the comment the file was pasted into: who may read that
	// comment may read the file.
	CommentID string `json:"commentId"`
	// CanDelete says the reader may remove it.
	CanDelete bool `json:"canDelete" db:"-"`
}

// Link is a link between two issues, as the issue it is listed on reads it.
type Link struct {
	ID        string   `json:"id"`
	TypeID    string   `json:"typeId"`
	Direction string   `json:"direction"`
	Label     string   `json:"label"`
	Issue     IssueRow `json:"issue"`
}

// LinkInput links an issue to another: outward reads "this issue blocks
// the other", inward "this issue is blocked by the other".
type LinkInput struct {
	TypeID    string `json:"typeId"`
	IssueID   string `json:"issueId"`
	Direction string `json:"direction"`
}

// Watcher is a person who watches an issue.
type Watcher struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
}

// WatcherInput adds a watcher; empty userId is the caller.
type WatcherInput struct {
	UserID string `json:"userId"`
}

// Ref is a link from an issue to something outside Work: an Inventory
// asset, an alert, a Runbook or an Action (checked as the person who adds
// it), or a
// development item (branch, commit, merge request, pipeline, deployment).
type Ref struct {
	Kind      string    `json:"kind"`
	Ref       string    `json:"ref"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	// Available is false for an asset, alert or Runbook the reader may
	// not read (or that is gone): only its ID is shown.
	Available bool `json:"available"`
}

// RefInput adds a reference.
type RefInput struct {
	Kind  string `json:"kind"`
	Ref   string `json:"ref"`
	Title string `json:"title"`
	URL   string `json:"url"`
	// State is how a merge request (open, merged or closed), a pipeline
	// or a deployment (running, succeeded or failed) stands; empty keeps what is known.
	State string `json:"state"`
}

// Infrastructure is the live state of what an issue names, read as the
// caller: assets they may not read show as unavailable.
type Infrastructure struct {
	Assets      []AssetState `json:"assets"`
	Alerts      []AlertState `json:"alerts"`
	Runbooks    []Ref        `json:"runbooks"`
	Actions     []Ref        `json:"actions"`
	Deployments []Ref        `json:"deployments"`
	Development []Ref        `json:"development"`
}

// AssetState is a linked asset now.
type AssetState struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	Health    string `json:"health"`
	Location  string `json:"location"`
	Available bool   `json:"available"`
}

// AlertState is an alert about the issue or its assets.
type AlertState struct {
	ID           int64      `json:"id"`
	Title        string     `json:"title"`
	Level        string     `json:"level"`
	ResourceName string     `json:"resourceName"`
	StartedAt    time.Time  `json:"startedAt"`
	ResolvedAt   *time.Time `json:"resolvedAt"`
}

// mention is a notice for a person named with @ in text.
type mention struct {
	Notice
	mention string
}

func noticesOf(list []mention) []Notice {
	out := make([]Notice, 0, len(list))
	for _, x := range list {
		out = append(out, x.Notice)
	}
	return out
}

// staffReply says whether a public reply on a request comes from its staff:
// not from the reporter, and not from a customer (or other limited account).
func staffReply(reporterID string, v Viewer) bool {
	return !v.Limited && v.UserID != reporterID
}

// stampResponse is part of every public reply, whichever route adds it
// (the issue view, the portal, email): a staff reply on a request is its
// first response when it has none. The caller tells the customer after
// the change commits.
func stampResponse(ctx context.Context, tx pgx.Tx, issueID, reporterID string, v Viewer) error {
	if !staffReply(reporterID, v) {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE work_issues SET first_response_at=now() WHERE tenant_id=$1 AND id::text=$2 AND request_type_id IS NOT NULL AND first_response_at IS NULL`, tenantOf(ctx), issueID)
	return err
}

// mentions finds people named with @username in text, other than the
// author. Whether each may see the issue is decided when the notice is sent.
// Customers and other limited accounts never mention anyone.
func (m *Module) mentions(ctx context.Context, text string, v Viewer, key, summary string) []mention {
	if v.Limited {
		return nil
	}
	var out []mention
	seen := map[string]bool{}
	for _, x := range mentionPattern.FindAllStringSubmatch(text, 50) {
		name := strings.TrimRight(x[1], ".")
		if seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		var id string
		if m.DB.QueryRow(ctx, `SELECT u.id::text FROM users u WHERE lower(u.username)=lower($2) AND u.status='active' AND `+memberOf, tenantOf(ctx), name).Scan(&id) != nil || id == v.UserID {
			continue
		}
		out = append(out, mention{Notice{UserID: id, Kind: "mentioned", ActorID: v.UserID, Title: "Mentioned In " + key, Body: summary, Link: "#work/" + key}, name})
	}
	return out
}

// send delivers notices after the change has committed, each only to a
// person who may browse the project at the time it is sent.
func (m *Module) send(ctx context.Context, p projectRow, notices []Notice) {
	if (m.Inbox == nil && m.Deliver == nil) || len(notices) == 0 {
		return
	}
	rules, err := m.rules(ctx, m.DB, p.ID)
	if err != nil {
		return
	}
	var lead string
	_ = m.DB.QueryRow(ctx, `SELECT lead_id FROM work_projects WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), p.ID).Scan(&lead)
	done := map[string]bool{}
	for _, n := range notices {
		if done[n.UserID+n.Title] || (n.ActorID != "" && n.UserID == n.ActorID) {
			continue
		}
		done[n.UserID+n.Title] = true
		// A muted project still sends what names the person directly.
		if n.Kind != "assigned" && n.Kind != "mentioned" && n.Kind != "notified" && m.muted(ctx, n.UserID, p.ID) {
			continue
		}
		// The recipient as this tenant knows them: an active member with
		// their tenant role.
		pu, ok := m.principal(ctx, n.UserID)
		if !ok {
			continue
		}
		pv := m.viewerOf(ctx, pu)
		if !Evaluate(pv, lead, rules[p.ID])["browse"] {
			continue
		}
		// An issue with a security level tells only those it lets in.
		if key, ok := strings.CutPrefix(n.Link, "#work/"); ok {
			var seen bool
			if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_issues i WHERE i.tenant_id=$1 AND i.key=$2 AND `+pv.sees("i")+`)`, tenantOf(ctx), key).Scan(&seen) != nil || !seen {
				continue
			}
		}
		if err := m.notify(ctx, n); err != nil {
			slog.Warn("work: notice not sent", "error", err)
		}
	}
}

// notify hands one notice, already decided, to Notifications.
func (m *Module) notify(ctx context.Context, n Notice) error {
	if m.Deliver != nil {
		return m.Deliver(ctx, n, noticeLevel(n.Kind))
	}
	if m.Inbox != nil {
		return m.Inbox(ctx, n)
	}
	return nil
}

// Comments.

func (m *Module) comments(ctx context.Context, v Viewer, can Can, issueID, only string) ([]Comment, error) {
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.issue_id::text,c.body,c.visibility,c.author_id,c.author_name,c.created_at,c.edited_at,
 EXISTS(SELECT 1 FROM users u WHERE u.id::text=c.author_id AND to_jsonb(u)->>'kind'='customer'),c.limit_kind,c.limit_id,c.limit_name FROM work_comments c
 WHERE c.tenant_id=$1 AND c.issue_id::text=$2 AND c.deleted_at IS NULL AND ($3='' OR c.id::text=$3) AND `+hears+` ORDER BY c.created_at,c.id LIMIT 2000`,
		append([]any{t, issueID, only}, hearsArgs(v, can)...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Comment, error) {
		var c Comment
		err := row.Scan(&c.ID, &c.IssueID, &c.Body, &c.Visibility, &c.AuthorID, &c.AuthorName, &c.CreatedAt, &c.EditedAt, &c.Customer, &c.Limit.Kind, &c.Limit.ID, &c.Limit.Name)
		c.Reactions = []Reaction{}
		own := c.AuthorID == v.UserID
		c.CanEdit = own && can["edit_own_comments"] || can["edit_all_comments"]
		c.CanDelete = own && can["delete_own_comments"] || can["delete_all_comments"]
		return c, err
	})
	if err != nil {
		return nil, err
	}
	rrows, err := m.DB.Query(ctx, `SELECT r.comment_id::text,r.emoji,count(*),bool_or(r.user_id=$3) FROM work_reactions r JOIN work_comments c ON c.id=r.comment_id AND c.tenant_id=r.tenant_id
 WHERE r.tenant_id=$1 AND c.issue_id::text=$2 GROUP BY 1,2 ORDER BY 2`, t, issueID, v.UserID)
	if err != nil {
		return nil, err
	}
	defer rrows.Close()
	for rrows.Next() {
		var id string
		var x Reaction
		if err := rrows.Scan(&id, &x.Emoji, &x.Count, &x.Mine); err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(list, func(c Comment) bool { return c.ID == id }); i >= 0 {
			list[i].Reactions = append(list[i].Reactions, x)
		}
	}
	if list == nil {
		list = []Comment{}
	}
	return list, rrows.Err()
}

func (m *Module) listComments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, _, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	list, err := m.comments(ctx, v, can, x.id, "")
	if err != nil {
		fail(w, err, "Comments")
		return
	}
	platform.JSON(w, 200, list)
}

func commentInput(in CommentInput) (CommentInput, error) {
	var err error
	if in.Body, err = clean(in.Body, 65536, "Comment"); err != nil {
		return in, err
	}
	if in.Body == "" {
		return in, refuse(400, "The comment is empty")
	}
	if in.Visibility == "" {
		in.Visibility = "internal"
	}
	if in.Visibility != "internal" && in.Visibility != "public" {
		return in, refuse(400, "visibility must be internal or public")
	}
	return in, nil
}

func (m *Module) addComment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["add_comments"] {
		platform.Error(w, 403, "You may not comment in this project")
		return
	}
	var in CommentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in, err = commentInput(in); err != nil {
		fail(w, err, "Comment")
		return
	}
	limit, err := m.checkLimit(ctx, v, can, in.Visibility, in.Limit)
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	id := platform.ID()
	var summary string
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_comments(tenant_id,id,issue_id,body,visibility,author_id,author_name,limit_kind,limit_id,limit_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			tenantOf(ctx), id, x.id, in.Body, in.Visibility, v.UserID, v.Name, limit.Kind, limit.ID, limit.Name); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `UPDATE work_issues SET updated_at=now() WHERE tenant_id=$1 AND id::text=$2 RETURNING summary`, tenantOf(ctx), x.id).Scan(&summary); err != nil {
			return err
		}
		if in.Visibility == "public" {
			if err := stampResponse(ctx, tx, x.id, x.reporterID, v); err != nil {
				return err
			}
		}
		if err := claimFilesTx(ctx, tx, v, x.id, id, in.Body, limit); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.comment.create", x.key, "success", nil, map[string]any{"comment": id, "visibility": in.Visibility, "limit": limit})
	})
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	told := noticesOf(m.mentions(ctx, in.Body, v, x.key, summary))
	if limit.Kind != "" {
		// Only the people named who may read it hear of a limited comment:
		// no watchers, rules, chat rooms or webhooks.
		m.send(ctx, p, m.hearing(ctx, x.id, id, told))
	} else {
		m.send(ctx, p, told)
		m.activity(ctx, p, x.id, "commented", v.UserID, v.Name)
	}
	if in.Visibility == "public" && staffReply(x.reporterID, v) {
		m.tellCustomer(ctx, x.id, "reply", "New Reply", v.UserID)
	}
	list, err := m.comments(ctx, v, can, x.id, id)
	if err != nil || len(list) == 0 {
		fail(w, err, "Comment")
		return
	}
	platform.JSON(w, 201, list[0])
}

// comment finds a comment and its issue for the caller.
func (m *Module) comment(r *http.Request) (Comment, issueRef, projectRow, Can, error) {
	ctx := r.Context()
	id := r.PathValue("id")
	var c Comment
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT id::text,issue_id::text,author_id,body FROM work_comments WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL`,
		tenantOf(ctx), id).Scan(&c.ID, &c.IssueID, &c.AuthorID, &c.Body) != nil {
		return c, issueRef{}, projectRow{}, nil, errNotFound
	}
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, c.IssueID)
	if err != nil {
		return c, x, p, can, err
	}
	// A comment limited to others is not found.
	list, err := m.comments(ctx, v, can, x.id, c.ID)
	if err == nil && len(list) == 0 {
		err = errNotFound
	}
	if err == nil {
		c = list[0]
	}
	return c, x, p, can, err
}

func (m *Module) editComment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	c, x, p, can, err := m.comment(r)
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !(c.AuthorID == v.UserID && can["edit_own_comments"] || can["edit_all_comments"]) {
		platform.Error(w, 403, "You may not change this comment")
		return
	}
	var in CommentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in, err = commentInput(in); err != nil {
		fail(w, err, "Comment")
		return
	}
	limit := c.Limit
	if in.Limit != nil && (in.Limit.Kind != c.Limit.Kind || in.Limit.ID != c.Limit.ID) {
		if limit, err = m.checkLimit(ctx, v, can, in.Visibility, in.Limit); err != nil {
			fail(w, err, "Comment")
			return
		}
	}
	if limit.Kind != "" && in.Visibility != "internal" {
		platform.Error(w, 400, "Only an internal comment can be limited to a group or role")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// What customers have not seen never becomes visible to them by an
		// edit: a public answer on a request is a new reply, which stamps
		// the first response and tells the customer.
		var was string
		var old CommentLimit
		var request bool
		if err := tx.QueryRow(ctx, `SELECT c.visibility,c.limit_kind,c.limit_id,c.limit_name,i.request_type_id IS NOT NULL FROM work_comments c JOIN work_issues i ON i.id=c.issue_id AND i.tenant_id=c.tenant_id WHERE c.tenant_id=$1 AND c.id::text=$2 FOR UPDATE OF c`,
			tenantOf(ctx), c.ID).Scan(&was, &old.Kind, &old.ID, &old.Name, &request); err != nil {
			return err
		}
		if request && was != "public" && in.Visibility == "public" {
			return refuse(409, "An internal note stays internal; post a new public reply to the customer instead")
		}
		if _, err := tx.Exec(ctx, `UPDATE work_comments SET body=$3,visibility=$4,limit_kind=$5,limit_id=$6,limit_name=$7,edited_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), c.ID, in.Body, in.Visibility, limit.Kind, limit.ID, limit.Name); err != nil {
			return err
		}
		if err := claimFilesTx(ctx, tx, v, x.id, c.ID, in.Body, limit); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.comment.update", x.key, "success", map[string]any{"visibility": was, "limit": old}, map[string]any{"comment": c.ID, "visibility": in.Visibility, "limit": limit})
	})
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	list, err := m.comments(ctx, v, can, x.id, c.ID)
	if err != nil || len(list) == 0 {
		fail(w, err, "Comment")
		return
	}
	platform.JSON(w, 200, list[0])
}

func (m *Module) deleteComment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	c, x, p, can, err := m.comment(r)
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !(c.AuthorID == v.UserID && can["delete_own_comments"] || can["delete_all_comments"]) {
		platform.Error(w, 403, "You may not remove this comment")
		return
	}
	// The comment is kept, hidden, so it can be brought back by an
	// administrator from the database if needed.
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_comments SET deleted_at=now(),deleted_by=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), c.ID, v.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.comment.delete", x.key, "success", nil, map[string]string{"comment": c.ID})
	})
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	w.WriteHeader(204)
}

func (m *Module) react(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	c, x, p, can, err := m.comment(r)
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["add_comments"] {
		platform.Error(w, 403, "You may not comment in this project")
		return
	}
	var in ReactionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains(Emojis, in.Emoji) {
		platform.Error(w, 400, "emoji must be one of "+strings.Join(Emojis, ", "))
		return
	}
	t := tenantOf(ctx)
	tag, err := m.DB.Exec(ctx, `DELETE FROM work_reactions WHERE tenant_id=$1 AND comment_id::text=$2 AND user_id=$3 AND emoji=$4`, t, c.ID, v.UserID, in.Emoji)
	if err == nil && tag.RowsAffected() == 0 {
		_, err = m.DB.Exec(ctx, `INSERT INTO work_reactions(tenant_id,comment_id,user_id,emoji) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, t, c.ID, v.UserID, in.Emoji)
	}
	if err != nil {
		fail(w, err, "Reaction")
		return
	}
	list, err := m.comments(ctx, v, can, x.id, c.ID)
	if err != nil || len(list) == 0 {
		fail(w, err, "Comment")
		return
	}
	platform.JSON(w, 200, list[0])
}

// Work logs.

func (m *Module) listWorklogs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, _, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,issue_id::text,user_id,user_name,minutes,started_at,note,created_at FROM work_worklogs WHERE tenant_id=$1 AND issue_id::text=$2 AND deleted_at IS NULL ORDER BY started_at,id LIMIT 2000`,
		tenantOf(ctx), x.id)
	if err != nil {
		fail(w, err, "Work log")
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Worklog])
	if err != nil {
		fail(w, err, "Work log")
		return
	}
	if list == nil {
		list = []Worklog{}
	}
	for i := range list {
		list[i].CanEdit = list[i].UserID == v.UserID && can["log_work"] || can["edit_all_work"]
	}
	platform.JSON(w, 200, list)
}

func (m *Module) addWorklog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["log_work"] {
		platform.Error(w, 403, "You may not log work in this project")
		return
	}
	var in WorklogInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Minutes < 1 || in.Minutes > 100000 {
		platform.Error(w, 400, "minutes must be between 1 and 100000")
		return
	}
	if in.Note, err = clean(in.Note, 2000, "Note"); err != nil {
		fail(w, err, "Work log")
		return
	}
	started := m.now()
	if in.StartedAt != nil {
		started = *in.StartedAt
	}
	if started.After(m.now().Add(24 * time.Hour)) {
		platform.Error(w, 400, "Work cannot start in the future")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_worklogs(tenant_id,id,issue_id,user_id,user_name,minutes,started_at,note) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			tenantOf(ctx), id, x.id, v.UserID, v.Name, in.Minutes, started, in.Note); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET time_spent=time_spent+$3,remaining_estimate=CASE WHEN remaining_estimate IS NULL THEN NULL ELSE greatest(remaining_estimate-$3,0) END,
 updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, in.Minutes); err != nil {
			return err
		}
		if err := historyTx(ctx, tx, x.id, v, "worklog", "", strconv.Itoa(in.Minutes)); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.worklog.create", x.key, "success", nil, map[string]any{"minutes": in.Minutes})
	})
	if err != nil {
		fail(w, err, "Work log")
		return
	}
	m.emitFlows(ctx, x.id, "work.issue.work_logged", v.Name, map[string]any{"minutes": in.Minutes})
	platform.JSON(w, 201, Worklog{ID: id, IssueID: x.id, UserID: v.UserID, UserName: v.Name, Minutes: in.Minutes, StartedAt: started, Note: in.Note, CreatedAt: m.now(), CanEdit: true})
}

func (m *Module) deleteWorklog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	id := r.PathValue("id")
	var issueID, owner string
	var minutes int
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT issue_id::text,user_id,minutes FROM work_worklogs WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL`, tenantOf(ctx), id).Scan(&issueID, &owner, &minutes) != nil {
		fail(w, errNotFound, "Work log")
		return
	}
	x, p, can, err := m.issue(ctx, v, issueID)
	if err != nil {
		fail(w, err, "Work log")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !(owner == v.UserID && can["log_work"] || can["edit_all_work"]) {
		platform.Error(w, 403, "You may not remove this work log")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_worklogs SET deleted_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET time_spent=greatest(time_spent-$3,0),updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, minutes); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.worklog.delete", x.key, "success", nil, map[string]any{"worklog": id})
	})
	if err != nil {
		fail(w, err, "Work log")
		return
	}
	w.WriteHeader(204)
}

// Attachments.

var (
	extPattern = regexp.MustCompile(`^[a-z0-9]{1,10}$`)
	// blockedTypes are never accepted, whatever the settings say: files a
	// browser or desktop would run or render as a page.
	blockedTypes = []string{"html", "htm", "xhtml", "xht", "shtml", "shtm", "mht", "mhtml", "svg", "svgz", "xml", "xsl", "xslt",
		"js", "mjs", "cjs", "jse", "vbs", "vbe", "wsf", "wsh", "ws", "hta", "php", "phtml", "php3", "php4", "php5", "phar", "asp", "aspx", "jsp", "cgi", "pl", "py", "rb",
		"exe", "dll", "sys", "drv", "ocx", "cpl", "pif", "scr", "com", "bat", "cmd", "msi", "msp", "mst", "msc", "appx", "msix", "application", "gadget",
		"ps1", "psm1", "psd1", "ps1xml", "sh", "bash", "zsh", "csh", "ksh", "command", "jar", "class", "apk", "app", "deb", "rpm", "dmg", "pkg",
		"lnk", "url", "website", "inf", "reg", "scf", "settingcontent-ms", "library-ms", "search-ms", "iso", "img", "vhd", "vhdx",
		"docm", "dotm", "xlsm", "xltm", "xlam", "xla", "pptm", "potm", "ppam", "ppsm", "sldm", "accdb", "mdb", "accde", "ade", "adp", "mda", "mde", "one"}
	nameClean = regexp.MustCompile(`[^\p{L}\p{N} ._()+-]+`)
)

// cleanName keeps the last part of a file name, without characters that
// could mean something to a shell, a path or a header.
func cleanName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.TrimSpace(nameClean.ReplaceAllString(name, ""))
	name = strings.Trim(name, ".")
	name = strings.ToValidUTF8(name, "")
	if n := utf8.RuneCountInString(name); n > 200 {
		name = string([]rune(name)[n-200:])
	}
	if name == "" {
		return "file"
	}
	return name
}

const (
	// maxFiles is how many files an issue holds. Drafts do not count until
	// their comment is posted; a person has at most maxDrafts waiting.
	maxFiles  = 100
	maxDrafts = 50
	// freshDraft is the SQL condition for a draft, under the alias a, that
	// can still be posted: one lasts a day.
	freshDraft = `(a.draft AND a.created_at>now()-interval '1 day')`
)

// roomTx refuses more files than an issue holds. The issue's row is locked
// before it is called.
func roomTx(ctx context.Context, tx pgx.Tx, issueID string, adding int) error {
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_attachments WHERE tenant_id=$1 AND issue_id::text=$2 AND deleted_at IS NULL AND NOT draft`, tenantOf(ctx), issueID).Scan(&n); err != nil {
		return err
	}
	if n+adding > maxFiles {
		return refuse(409, "An issue holds at most 100 files")
	}
	return nil
}

// SweepDrafts removes the files of comments nobody posted within a day, in
// every tenant. Like other removed files they are hidden, not erased.
func (m *Module) SweepDrafts(ctx context.Context) {
	if _, err := m.DB.Exec(ctx, `UPDATE work_attachments a SET deleted_at=now(),deleted_by='WeManageIt' WHERE a.draft AND a.deleted_at IS NULL AND NOT `+freshDraft); err != nil {
		slog.Warn("work: removing unposted files failed", "error", err)
	}
}

// files lists an issue's files the person may read, or the one named: a file
// pasted into a comment follows the comment, and a draft is its author's.
func (m *Module) files(ctx context.Context, v Viewer, can Can, issueID, only string) ([]Attachment, error) {
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.issue_id::text,a.name,a.content_type,a.size,a.sha256,a.created_by,a.created_by_name,a.created_at,a.portal,COALESCE(a.comment_id::text,'') FROM work_attachments a
 WHERE a.tenant_id=$1 AND a.issue_id::text=$2 AND a.deleted_at IS NULL AND ($3='' OR a.id::text=$3) AND CASE WHEN a.draft THEN a.created_by=$5 AND `+freshDraft+` WHEN a.comment_id IS NULL THEN true
  ELSE EXISTS(SELECT 1 FROM work_comments c WHERE c.tenant_id=a.tenant_id AND c.id=a.comment_id AND `+hears+`) END ORDER BY a.created_at,a.id`,
		append([]any{tenantOf(ctx), issueID, only}, hearsArgs(v, can)...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Attachment])
	for i := range list {
		list[i].CanDelete = list[i].CreatedBy == v.UserID && can["attach"] || can["delete_all_files"]
	}
	return list, err
}

var filePattern = regexp.MustCompile(`/api/work/attachments/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})`)

// claimFilesTx ties the person's drafts that a comment shows to it. The
// history names a file only when everyone may read the comment, and a file
// of a limited comment is never on the portal.
func claimFilesTx(ctx context.Context, tx pgx.Tx, v Viewer, issueID, commentID, body string, limit CommentLimit) error {
	ids := []string{}
	for _, f := range filePattern.FindAllStringSubmatch(body, -1) {
		ids = append(ids, f[1])
	}
	if len(ids) > 0 {
		// Counted under the issue's lock, as uploads are. This lock lets the
		// comments being added at the same time finish.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM work_issues WHERE tenant_id=$1 AND id::text=$2 FOR NO KEY UPDATE`, tenantOf(ctx), issueID).Scan(&one); err != nil {
			return err
		}
		var fresh, old int
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE a.deleted_at IS NULL AND `+freshDraft+`),count(*) FILTER (WHERE NOT `+freshDraft+`) FROM work_attachments a
 WHERE a.tenant_id=$1 AND a.issue_id::text=$2 AND a.draft AND a.created_by=$3 AND a.id::text=ANY($4)`, tenantOf(ctx), issueID, v.UserID, ids).Scan(&fresh, &old); err != nil {
			return err
		}
		if old > 0 {
			return refuse(409, "An image in this comment was added more than a day ago and is gone; add it again")
		}
		if fresh > 0 {
			if err := roomTx(ctx, tx, issueID, fresh); err != nil {
				return err
			}
		}
	}
	rows, err := tx.Query(ctx, `UPDATE work_attachments a SET comment_id=$3::uuid,draft=false WHERE a.tenant_id=$1 AND a.issue_id::text=$2 AND `+freshDraft+` AND a.created_by=$4 AND a.deleted_at IS NULL AND a.id::text=ANY($5) RETURNING a.name`,
		tenantOf(ctx), issueID, commentID, v.UserID, ids)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if limit.Kind != "" {
		_, err := tx.Exec(ctx, `UPDATE work_attachments SET portal=false WHERE tenant_id=$1 AND comment_id::text=$2 AND portal`, tenantOf(ctx), commentID)
		return err
	}
	for _, n := range names {
		if err := historyTx(ctx, tx, issueID, v, "attachment", "", n); err != nil {
			return err
		}
	}
	return nil
}

// guarded says whether a file is not for everyone who sees its issue: a
// draft, or one of a limited comment.
func (m *Module) guarded(ctx context.Context, id string) bool {
	yes := true
	_ = m.DB.QueryRow(ctx, `SELECT a.draft OR EXISTS(SELECT 1 FROM work_comments c WHERE c.tenant_id=a.tenant_id AND c.id=a.comment_id AND c.limit_kind<>'') FROM work_attachments a WHERE a.tenant_id=$1 AND a.id::text=$2`, tenantOf(ctx), id).Scan(&yes)
	return yes
}

func (m *Module) listAttachments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, _, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	list, err := m.files(ctx, v, can, x.id, "")
	if err != nil {
		fail(w, err, "Attachments")
		return
	}
	if list == nil {
		list = []Attachment{}
	}
	platform.JSON(w, 200, list)
}

// upload stores the request body as a file on the issue: ?name= names it.
// The settings decide the largest size and the file types allowed; files
// that run or render as pages never are.
func (m *Module) upload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["attach"] {
		platform.Error(w, 403, "You may not attach files in this project")
		return
	}
	m.storeUpload(w, r, v, x, false)
}

// storeUpload stores the request body as a file on an issue the caller may
// attach to; portal files are shown to the request's customers.
func (m *Module) storeUpload(w http.ResponseWriter, r *http.Request, v Viewer, x issueRef, portal bool) {
	ctx := r.Context()
	s, err := m.settings(ctx)
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	name := cleanName(r.URL.Query().Get("name"))
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	if ext == "" || !slices.Contains(s.AttachmentTypes, ext) || slices.Contains(blockedTypes, ext) {
		platform.Error(w, 415, "Files of this type are not allowed here")
		return
	}
	release, ok := m.transfers.take(v.UserID)
	if !ok {
		platform.Error(w, 429, "Too many file transfers at once; try again shortly")
		return
	}
	defer release()
	// A file for a comment waits for it, unseen by others.
	draft := !portal && r.URL.Query().Get("draft") == "true"
	max := int64(s.MaxAttachmentMb) << 20
	body := http.MaxBytesReader(w, r.Body, max)
	id := platform.ID()
	h := sha256.New()
	var size int64
	ctype := ""
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The body is read and stored a chunk at a time, never held whole.
		buf := make([]byte, chunkSize)
		for n := 0; ; n++ {
			k, rerr := io.ReadFull(body, buf)
			if k > 0 {
				if ctype == "" {
					ctype = sniff(buf[:k])
				}
				h.Write(buf[:k])
				size += int64(k)
				if _, err := tx.Exec(ctx, `INSERT INTO work_attachment_chunks(tenant_id,attachment_id,n,data) VALUES($1,$2,$3,$4)`, t, id, n, buf[:k]); err != nil {
					return err
				}
			}
			if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
				break
			}
			var tooBig *http.MaxBytesError
			if errors.As(rerr, &tooBig) {
				return refuse(413, "The file is larger than the limit in the settings")
			}
			if rerr != nil {
				return refuse(400, "The file could not be read")
			}
		}
		if size == 0 {
			return refuse(400, "The file is empty")
		}
		// The issue's row is locked before counting, so two uploads at once
		// cannot both pass the limit.
		if err := lockIssue(ctx, tx, x.id); err != nil {
			return err
		}
		if err := roomTx(ctx, tx, x.id, 1); err != nil {
			return err
		}
		if draft {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_attachments a WHERE a.tenant_id=$1 AND a.created_by=$2 AND a.deleted_at IS NULL AND `+freshDraft, t, v.UserID).Scan(&n); err != nil {
				return err
			}
			if n >= maxDrafts {
				return refuse(409, "You have 50 files in comments you have not posted; post them or remove the files first")
			}
		}
		if portal {
			if err := m.portalQuota(ctx, tx, x.projectID, v.UserID, size); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_attachments(tenant_id,id,issue_id,name,content_type,size,sha256,created_by,created_by_name,portal,draft) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			t, id, x.id, name, ctype, size, hex.EncodeToString(h.Sum(nil)), v.UserID, v.Name, portal, draft); err != nil {
			return err
		}
		if !draft {
			if err := historyTx(ctx, tx, x.id, v, "attachment", "", name); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.attachment.create", x.key, "success", nil, map[string]any{"attachment": id, "name": name, "size": size})
	})
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	platform.JSON(w, 201, Attachment{ID: id, IssueID: x.id, Name: name, ContentType: ctype, Size: int(size), SHA256: hex.EncodeToString(h.Sum(nil)), CreatedBy: v.UserID, CreatedByName: v.Name, CreatedAt: m.now(), Portal: portal, CanDelete: true})
}

// chunkSize is how much of a file is read, stored and sent at a time.
const chunkSize = 256 << 10

// sniff reads a file's type from its first bytes, never from the request:
// images (not SVG), PDF, zip and plain text keep theirs, the rest are bytes.
func sniff(head []byte) string {
	ctype := http.DetectContentType(head)
	if t, _, err := mime.ParseMediaType(ctype); err == nil {
		ctype = t
	}
	if !strings.HasPrefix(ctype, "image/") || ctype == "image/svg+xml" {
		if ctype != "application/pdf" && ctype != "application/zip" && !strings.HasPrefix(ctype, "text/plain") {
			ctype = "application/octet-stream"
		}
	}
	return ctype
}

// lockIssue locks an issue's row for the rest of the transaction, so
// counted limits (files, links, references) hold under concurrent requests.
func lockIssue(ctx context.Context, tx pgx.Tx, id string) error {
	var one int
	return tx.QueryRow(ctx, `SELECT 1 FROM work_issues WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, tenantOf(ctx), id).Scan(&one)
}

// Transfer limits: file uploads and downloads at once, per person and in
// all, so large files cannot tie up the server.
const (
	transfersPerPerson = 3
	transfersInAll     = 12
)

type transfers struct {
	mu    sync.Mutex
	all   int
	byWho map[string]int
}

// take reserves a transfer for a person; release gives it back.
func (t *transfers) take(who string) (func(), bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byWho == nil {
		t.byWho = map[string]int{}
	}
	if t.all >= transfersInAll || t.byWho[who] >= transfersPerPerson {
		return nil, false
	}
	t.all++
	t.byWho[who]++
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.all--
		if t.byWho[who]--; t.byWho[who] <= 0 {
			delete(t.byWho, who)
		}
	}, true
}
func (m *Module) attachmentRow(r *http.Request) (Attachment, issueRef, projectRow, Can, error) {
	ctx := r.Context()
	id := r.PathValue("id")
	var issueID string
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT issue_id::text FROM work_attachments WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL`, tenantOf(ctx), id).Scan(&issueID) != nil {
		return Attachment{}, issueRef{}, projectRow{}, nil, errNotFound
	}
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, issueID)
	if err != nil {
		return Attachment{}, x, p, can, err
	}
	list, err := m.files(ctx, v, can, x.id, strings.ToLower(id))
	if err != nil || len(list) == 0 {
		return Attachment{}, x, p, can, errNotFound
	}
	return list[0], x, p, can, nil
}

// download sends a file as a download, never as a page: the type is the
// stored (sniffed) one, the browser may not guess another, and nothing in
// it may run.
func (m *Module) download(w http.ResponseWriter, r *http.Request) {
	a, _, _, _, err := m.attachmentRow(r)
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	m.sendFile(w, r, a)
}

// sendFile sends a stored file as a download.
func (m *Module) sendFile(w http.ResponseWriter, r *http.Request, a Attachment) {
	ctx := r.Context()
	release, ok := m.transfers.take(platform.CurrentUser(r).ID)
	if !ok {
		platform.Error(w, 429, "Too many file transfers at once; try again shortly")
		return
	}
	defer release()
	h := w.Header()
	h.Set("Content-Type", a.ContentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "private, no-store")
	disposition := "attachment"
	if strings.HasPrefix(a.ContentType, "image/") && r.URL.Query().Get("inline") == "true" {
		disposition = "inline"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": a.Name}))
	h.Set("Content-Length", strconv.Itoa(a.Size))
	w.WriteHeader(200)
	// A chunk at a time, each its own short query.
	for n := 0; ; n++ {
		var data []byte
		if err := m.DB.QueryRow(ctx, `SELECT data FROM work_attachment_chunks WHERE tenant_id=$1 AND attachment_id::text=$2 AND n=$3`, tenantOf(ctx), a.ID, n).Scan(&data); err != nil {
			return
		}
		if _, err := w.Write(data); err != nil {
			return
		}
	}
}

func (m *Module) deleteAttachment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	a, x, p, can, err := m.attachmentRow(r)
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !(a.CreatedBy == v.UserID && can["attach"] || can["delete_all_files"]) {
		platform.Error(w, 403, "You may not remove this file")
		return
	}
	guarded := m.guarded(ctx, a.ID)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_attachments SET deleted_at=now(),deleted_by=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), a.ID, v.Name); err != nil {
			return err
		}
		if !guarded {
			if err := historyTx(ctx, tx, x.id, v, "attachment", a.Name, ""); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.attachment.delete", x.key, "success", nil, map[string]string{"attachment": a.ID})
	})
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	w.WriteHeader(204)
}

// Links.

func (m *Module) listLinks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, _, _, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Links")
		return
	}
	ids := make([]string, 0, len(cans))
	for id := range cans {
		ids = append(ids, id)
	}
	t := tenantOf(ctx)
	// Only linked issues the caller may browse: a link never tells them an
	// issue of another project exists.
	rows, err := m.DB.Query(ctx, `SELECT l.id::text,l.type_id::text,CASE WHEN l.source_id::text=$2 THEN 'outward' ELSE 'inward' END,
 CASE WHEN l.source_id::text=$2 THEN lt.outward ELSE lt.inward END,`+rowColumns+` FROM work_links l JOIN work_link_types lt ON lt.id=l.type_id AND lt.tenant_id=l.tenant_id
 JOIN work_issues i ON i.tenant_id=l.tenant_id AND i.id=CASE WHEN l.source_id::text=$2 THEN l.target_id ELSE l.source_id END
 JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE l.tenant_id=$1 AND (l.source_id::text=$2 OR l.target_id::text=$2) AND i.project_id=ANY($3::uuid[]) AND i.deleted_at IS NULL AND `+v.sees("i")+` ORDER BY 4,i.key`, t, x.id, ids)
	if err != nil {
		fail(w, err, "Links")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Link, error) {
		var l Link
		var is IssueRow
		err := row.Scan(&l.ID, &l.TypeID, &l.Direction, &l.Label, &is.ID, &is.Key, &is.ProjectID, &is.Summary, &is.TypeID, &is.TypeName, &is.TypeIcon, &is.TypeLevel,
			&is.StatusID, &is.StatusName, &is.StatusCategory, &is.Resolution, &is.Priority, &is.AssigneeID, &is.AssigneeName, &is.Labels, &is.DueDate, &is.ParentID,
			&is.StoryPoints, &is.Size, &is.SprintID, &is.Rank, &is.Flagged, &is.Revision, &is.CreatedAt, &is.UpdatedAt, &is.DeletedAt)
		if is.Labels == nil {
			is.Labels = []string{}
		}
		l.Issue = is
		return l, err
	})
	if err != nil {
		fail(w, err, "Links")
		return
	}
	if list == nil {
		list = []Link{}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) addLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["link"] {
		platform.Error(w, 403, "You may not link issues in this project")
		return
	}
	var in LinkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	other, _, _, err := m.issue(ctx, v, in.IssueID)
	if err != nil || other.deleted {
		fail(w, errNotFound, "Linked issue")
		return
	}
	if other.id == x.id {
		platform.Error(w, 400, "An issue cannot link to itself")
		return
	}
	types, err := m.linkTypes(ctx)
	if err != nil {
		fail(w, err, "Link")
		return
	}
	if !slices.ContainsFunc(types, func(t LinkType) bool { return t.ID == in.TypeID && !t.Archived }) {
		platform.Error(w, 400, "Unknown link type")
		return
	}
	source, target := x.id, other.id
	switch in.Direction {
	case "", "outward":
	case "inward":
		source, target = target, source
	default:
		platform.Error(w, 400, "direction must be outward or inward")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockIssue(ctx, tx, x.id); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_links WHERE tenant_id=$1 AND (source_id::text=$2 OR target_id::text=$2)`, tenantOf(ctx), x.id).Scan(&n); err != nil {
			return err
		}
		if n >= 500 {
			return refuse(409, "An issue has at most 500 links")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_links(tenant_id,id,type_id,source_id,target_id,created_by) VALUES($1,$2,$3,$4,$5,$6)`, tenantOf(ctx), id, in.TypeID, source, target, v.UserID); err != nil {
			return err
		}
		// The other issue is kept by ID: history names it only to readers
		// who may browse it (history).
		if err := historyTx(ctx, tx, x.id, v, "link", "", other.id); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.link.create", x.key, "success", nil, map[string]string{"other": other.key, "type": in.TypeID})
	})
	if err != nil {
		fail(w, err, "Link")
		return
	}
	m.emitFlows(ctx, x.id, "work.issue.linked", v.Name, map[string]any{"linkedIssueId": other.id, "linkType": in.TypeID})
	platform.JSON(w, 201, map[string]string{"id": id})
}

func (m *Module) removeLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	id := r.PathValue("id")
	var source, target string
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT source_id::text,target_id::text FROM work_links WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id).Scan(&source, &target) != nil {
		fail(w, errNotFound, "Link")
		return
	}
	// Link Issues on either issue removes the link.
	var x issueRef
	allowed := false
	for _, ref := range []string{source, target} {
		ix, p, can, err := m.issue(ctx, v, ref)
		if err == nil && can["link"] && writable(ix, p) == nil {
			x, allowed = ix, true
			break
		}
	}
	if !allowed {
		fail(w, errNotFound, "Link")
		return
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM work_links WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id); err != nil {
			return err
		}
		otherID := target
		if x.id == target {
			otherID = source
		}
		if err := historyTx(ctx, tx, x.id, v, "link", otherID, ""); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.link.delete", x.key, "success", nil, map[string]string{"link": id})
	})
	if err != nil {
		fail(w, err, "Link")
		return
	}
	w.WriteHeader(204)
}

// Watchers and votes.

func (m *Module) listWatchers(w http.ResponseWriter, r *http.Request) {
	m.listPeople(w, r, "work_watchers", "Watchers")
}

// listPeople lists the people one of the issue's tables names.
func (m *Module) listPeople(w http.ResponseWriter, r *http.Request, table, what string) {
	ctx := r.Context()
	x, _, _, err := m.issue(ctx, m.viewer(r), r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT w.user_id,COALESCE(u.username,'') FROM `+table+` w LEFT JOIN users u ON u.id::text=w.user_id WHERE w.tenant_id=$1 AND w.issue_id::text=$2 ORDER BY lower(u.username)`,
		tenantOf(ctx), x.id)
	if err != nil {
		fail(w, err, what)
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Watcher])
	if err != nil {
		fail(w, err, what)
		return
	}
	if list == nil {
		list = []Watcher{}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) watch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	var in WatcherInput
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	user := v.UserID
	if in.UserID != "" && in.UserID != v.UserID {
		if !can["watchers"] {
			platform.Error(w, 403, "You may not manage watchers in this project")
			return
		}
		if _, err := m.assignable(ctx, p, in.UserID); err != nil {
			platform.Error(w, 400, "That person may not browse this project")
			return
		}
		user = in.UserID
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO work_watchers(tenant_id,issue_id,user_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, tenantOf(ctx), x.id, user); err != nil {
		fail(w, err, "Watcher")
		return
	}
	platform.Audit(m.DB, r, "work.watcher.add", x.key, "success")
	m.listWatchers(w, r)
}

func (m *Module) unwatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, _, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	user := r.URL.Query().Get("userId")
	if user == "" {
		user = v.UserID
	}
	if user != v.UserID && !can["watchers"] {
		platform.Error(w, 403, "You may not manage watchers in this project")
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM work_watchers WHERE tenant_id=$1 AND issue_id::text=$2 AND user_id=$3`, tenantOf(ctx), x.id, user); err != nil {
		fail(w, err, "Watcher")
		return
	}
	platform.Audit(m.DB, r, "work.watcher.remove", x.key, "success")
	m.listWatchers(w, r)
}

// listVoters lists who voted for an issue.
func (m *Module) listVoters(w http.ResponseWriter, r *http.Request) {
	m.listPeople(w, r, "work_votes", "Voters")
}

func (m *Module) vote(w http.ResponseWriter, r *http.Request)   { m.setVote(w, r, true) }
func (m *Module) unvote(w http.ResponseWriter, r *http.Request) { m.setVote(w, r, false) }

func (m *Module) setVote(w http.ResponseWriter, r *http.Request, on bool) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, _, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var tag interface{ RowsAffected() int64 }
		var err error
		if on {
			tag, err = tx.Exec(ctx, `INSERT INTO work_votes(tenant_id,issue_id,user_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, tenantOf(ctx), x.id, v.UserID)
		} else {
			tag, err = tx.Exec(ctx, `DELETE FROM work_votes WHERE tenant_id=$1 AND issue_id::text=$2 AND user_id=$3`, tenantOf(ctx), x.id, v.UserID)
		}
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE work_issues SET votes=(SELECT count(*) FROM work_votes WHERE tenant_id=$1 AND issue_id::text=$2) WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id)
		return err
	})
	if err != nil {
		fail(w, err, "Vote")
		return
	}
	m.respondIssue(w, ctx, v, x.id, 200)
}

// References.

var devKinds = []string{"branch", "commit", "merge_request", "pipeline", "deployment"}

func (m *Module) refs(ctx context.Context, issueID string) ([]Ref, error) {
	rows, err := m.DB.Query(ctx, `SELECT kind,ref,title,url,created_by,created_at FROM work_refs WHERE tenant_id=$1 AND issue_id::text=$2 ORDER BY created_at DESC,kind,ref`, tenantOf(ctx), issueID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Ref, error) {
		var x Ref
		err := row.Scan(&x.Kind, &x.Ref, &x.Title, &x.URL, &x.CreatedBy, &x.CreatedAt)
		x.Available = true
		return x, err
	})
	if list == nil {
		list = []Ref{}
	}
	return list, err
}

// infraKinds are references to the rest of Core, whose names are read as
// the reader each time and never stored.
var infraKinds = []string{"asset", "alert", "runbook", "action"}

// schemaV47 lets an issue name an Action.
const schemaV47 = `
ALTER TABLE work_refs DROP CONSTRAINT IF EXISTS work_refs_kind_check;
ALTER TABLE work_refs ADD CONSTRAINT work_refs_kind_check CHECK(kind IN ('asset','alert','runbook','action','branch','commit','merge_request','pipeline','deployment'));
INSERT INTO module_migrations VALUES('work',47) ON CONFLICT DO NOTHING;`

// resolve names the asset, alert, Runbook and Action references the reader
// may read; the others keep only their ID, with available false.
func (m *Module) resolve(ctx context.Context, r *http.Request, list []Ref) []Ref {
	var alerts map[string]string
	for i := range list {
		x := &list[i]
		if !slices.Contains(infraKinds, x.Kind) {
			continue
		}
		x.Title, x.URL, x.Available = "", "", false
		if m.API == nil {
			continue
		}
		if x.Kind == "alert" {
			if alerts == nil {
				alerts = map[string]string{}
				for _, a := range m.alerts(ctx, r, "") {
					alerts[strconv.FormatInt(a.ID, 10)] = a.Title
				}
			}
			if t, ok := alerts[x.Ref]; ok {
				x.Title, x.Available = t, true
			}
			continue
		}
		if name, ok := m.reference(ctx, r, x.Kind, x.Ref); ok {
			x.Title, x.Available = name, true
		}
	}
	return list
}

func (m *Module) listRefs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	x, _, _, err := m.issue(ctx, m.viewer(r), r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	list, err := m.refs(ctx, x.id)
	if err != nil {
		fail(w, err, "References")
		return
	}
	platform.JSON(w, 200, m.resolve(ctx, r, list))
}

func (m *Module) addRef(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["edit"] {
		platform.Error(w, 403, "You may not edit issues in this project")
		return
	}
	var in RefInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains(refStates, in.State) {
		platform.Error(w, 400, "state is open, merged, closed, running, succeeded or failed")
		return
	}
	in.Ref = strings.TrimSpace(in.Ref)
	if !refPattern.MatchString(in.Ref) {
		platform.Error(w, 400, "ref is an ID of at most 300 letters, digits and _ . : / @ # + = -")
		return
	}
	if in.Title, err = line(in.Title, 300, "Title"); err != nil {
		fail(w, err, "Reference")
		return
	}
	switch {
	case slices.Contains(infraKinds, in.Kind):
		// Checked as the person adding it: one answer for anything they
		// may not see.
		if _, ok := m.reference(ctx, r, in.Kind, in.Ref); !ok {
			platform.Error(w, 404, "Not found")
			return
		}
		// The name is read for each reader, never stored (resolve).
		in.Title, in.URL = "", ""
	case slices.Contains(devKinds, in.Kind):
		if in.URL != "" {
			u, err := url.Parse(in.URL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(in.URL) > 2000 {
				platform.Error(w, 400, "url must be an http or https address")
				return
			}
		}
	default:
		platform.Error(w, 400, "kind must be asset, alert, runbook, action, branch, commit, merge_request, pipeline or deployment")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockIssue(ctx, tx, x.id); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_refs WHERE tenant_id=$1 AND issue_id::text=$2`, tenantOf(ctx), x.id).Scan(&n); err != nil {
			return err
		}
		if n >= 200 {
			return refuse(409, "An issue has at most 200 references")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_refs(tenant_id,issue_id,kind,ref,title,url,created_by,state) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(issue_id,kind,ref) DO UPDATE SET title=EXCLUDED.title,url=EXCLUDED.url,updated_at=now(),
 state=CASE WHEN EXCLUDED.state='' THEN work_refs.state ELSE EXCLUDED.state END`,
			tenantOf(ctx), x.id, in.Kind, in.Ref, in.Title, in.URL, v.Name, in.State); err != nil {
			return err
		}
		if err := historyTx(ctx, tx, x.id, v, in.Kind, "", in.Ref); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.ref.create", x.key, "success", nil, map[string]string{"kind": in.Kind, "ref": in.Ref})
	})
	if err != nil {
		fail(w, err, "Reference")
		return
	}
	list, err := m.refs(ctx, x.id)
	if err != nil {
		fail(w, err, "References")
		return
	}
	platform.JSON(w, 201, m.resolve(ctx, r, list))
}

func (m *Module) removeRef(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["edit"] {
		platform.Error(w, 403, "You may not edit issues in this project")
		return
	}
	kind, ref := r.URL.Query().Get("kind"), r.URL.Query().Get("ref")
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM work_refs WHERE tenant_id=$1 AND issue_id::text=$2 AND kind=$3 AND ref=$4`, tenantOf(ctx), x.id, kind, ref)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		if err := historyTx(ctx, tx, x.id, v, kind, ref, ""); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.ref.delete", x.key, "success", nil, map[string]string{"kind": kind, "ref": ref})
	})
	if err != nil {
		fail(w, err, "Reference")
		return
	}
	w.WriteHeader(204)
}

// Reading the rest of Core as the reader.

const (
	callTimeout = 10 * time.Second
	maxCallBody = 4 << 20
)

var errCall = errors.New("the answer was too large")

// call runs a request through Core's API as the person making r: their
// rights decide what it answers, as if they had asked themselves.
func (m *Module) call(ctx context.Context, r *http.Request, method, p string) (int, []byte, error) {
	return m.callJSON(ctx, r, method, p, nil)
}

// callJSON is call with a JSON body (nil for none).
func (m *Module) callJSON(ctx context.Context, r *http.Request, method, p string, payload any) (int, []byte, error) {
	if m.API == nil {
		return 0, nil, errors.New("not wired")
	}
	c := platform.WithoutFlowRun(ctx)
	u := platform.CurrentUser(r)
	if d, ok := platform.DelegationFrom(c); ok {
		u.Role = d.Role
		c = platform.WithUser(platform.WithoutDelegation(c), u)
	}
	c, cancel := context.WithTimeout(c, callTimeout)
	defer cancel()
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(c, method, "http://core"+p, body)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := &capped{header: http.Header{}, code: 200}
	m.API.ServeHTTP(rec, req)
	if rec.over {
		return 0, nil, errCall
	}
	return rec.code, rec.body.Bytes(), nil
}

type capped struct {
	header http.Header
	code   int
	body   bytes.Buffer
	over   bool
}

func (c *capped) Header() http.Header  { return c.header }
func (c *capped) WriteHeader(code int) { c.code = code }
func (c *capped) Write(p []byte) (int, error) {
	if c.body.Len()+len(p) > maxCallBody {
		c.over = true
		return 0, errCall
	}
	return c.body.Write(p)
}

func (m *Module) read(ctx context.Context, r *http.Request, p string, v any) error {
	code, body, err := m.call(ctx, r, "GET", p)
	if err != nil {
		return err
	}
	if code != 200 {
		return errNotFound
	}
	return json.Unmarshal(body, v)
}

// reference checks an asset, alert, Runbook or Action the caller may read and
// answers its name.
func (m *Module) reference(ctx context.Context, r *http.Request, kind, id string) (string, bool) {
	if !refPattern.MatchString(id) {
		return "", false
	}
	switch kind {
	case "asset":
		var a AssetState
		if m.read(ctx, r, "/api/inventory/assets/"+url.PathEscape(id), &a) != nil || a.ID == "" {
			return "", false
		}
		return a.Name, true
	case "runbook":
		var rb struct{ ID, Name, Title string }
		if m.read(ctx, r, "/api/runbooks/"+url.PathEscape(id), &rb) != nil || rb.ID == "" {
			return "", false
		}
		if rb.Name == "" {
			rb.Name = rb.Title
		}
		return rb.Name, true
	case "action":
		var a struct{ ID, Name string }
		if m.read(ctx, r, "/api/actions/"+url.PathEscape(id), &a) != nil || a.ID == "" {
			return "", false
		}
		return a.Name, true
	case "alert":
		for _, a := range m.alerts(ctx, r, "") {
			if strconv.FormatInt(a.ID, 10) == id {
				return a.Title, true
			}
		}
	}
	return "", false
}

type alertRow struct {
	ID           int64      `json:"id"`
	Title        string     `json:"title"`
	Level        string     `json:"level"`
	ResourceID   string     `json:"resourceId"`
	ResourceName string     `json:"resourceName"`
	StartedAt    time.Time  `json:"startedAt"`
	ResolvedAt   *time.Time `json:"resolvedAt"`
}

// alerts reads the alerts the caller may see.
func (m *Module) alerts(ctx context.Context, r *http.Request, state string) []alertRow {
	var list []alertRow
	q := "/api/alerts?limit=1000"
	if state != "" {
		q += "&state=" + url.QueryEscape(state)
	}
	if m.read(ctx, r, q, &list) != nil {
		return nil
	}
	return list
}

// infrastructure answers the live state of the assets, alerts and
// Runbooks an issue names, and its development items, read as the caller.
func (m *Module) infrastructure(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	x, _, _, err := m.issue(ctx, m.viewer(r), r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	refs, err := m.refs(ctx, x.id)
	if err != nil {
		fail(w, err, "Infrastructure")
		return
	}
	refs = m.resolve(ctx, r, refs)
	out := Infrastructure{Assets: []AssetState{}, Alerts: []AlertState{}, Runbooks: []Ref{}, Actions: []Ref{}, Deployments: []Ref{}, Development: []Ref{}}
	alertIDs := map[string]bool{}
	assetRefs := map[string]bool{}
	for _, ref := range refs {
		switch ref.Kind {
		case "asset":
			if len(out.Assets) >= 50 {
				continue
			}
			a := AssetState{ID: ref.Ref}
			if m.API != nil && m.read(ctx, r, "/api/inventory/assets/"+url.PathEscape(ref.Ref), &a) == nil && a.ID != "" {
				a.Available = true
				if _, id, ok := strings.Cut(a.Key, ":"); ok {
					assetRefs[id] = true
				}
				assetRefs[a.Name] = true
			} else {
				a = AssetState{ID: ref.Ref}
			}
			out.Assets = append(out.Assets, a)
		case "alert":
			alertIDs[ref.Ref] = true
		case "runbook":
			out.Runbooks = append(out.Runbooks, ref)
		case "action":
			out.Actions = append(out.Actions, ref)
		case "deployment":
			out.Deployments = append(out.Deployments, ref)
		default:
			out.Development = append(out.Development, ref)
		}
	}
	if m.API != nil && (len(alertIDs) > 0 || len(assetRefs) > 0) {
		for _, a := range m.alerts(ctx, r, "") {
			open := a.ResolvedAt == nil
			if alertIDs[strconv.FormatInt(a.ID, 10)] || (open && (assetRefs[a.ResourceID] || assetRefs[a.ResourceName])) {
				out.Alerts = append(out.Alerts, AlertState{ID: a.ID, Title: a.Title, Level: a.Level, ResourceName: a.ResourceName, StartedAt: a.StartedAt, ResolvedAt: a.ResolvedAt})
				if len(out.Alerts) >= 50 {
					break
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}
