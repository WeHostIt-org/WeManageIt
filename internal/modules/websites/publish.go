package websites

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// Release is one published change: the commit it made and, once
// deployed, the image that runs it.
type Release struct {
	ID         string   `json:"id"`
	State      string   `json:"state"`
	Commit     string   `json:"commit"`
	Message    string   `json:"message"`
	Author     string   `json:"author"`
	ApprovedBy string   `json:"approvedBy"`
	Changes    []Change `json:"changes"`
	Error      string   `json:"error"`
	// Log is what publishing did, step by step.
	Log    string `json:"log"`
	Image  string `json:"image"`
	Digest string `json:"digest"`
	// DeployedAt is when the release went live.
	DeployedAt *time.Time `json:"deployedAt"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

// Release states: publishing until the commit is pushed, then committed;
// failed when nothing was committed.
const (
	ReleasePublishing = "publishing"
	ReleaseCommitted  = "committed"
	ReleaseFailed     = "failed"
)

const releaseSchema = `ALTER TABLE website_drafts DROP CONSTRAINT website_drafts_review_state_check;
ALTER TABLE website_drafts ADD CONSTRAINT website_drafts_review_state_check CHECK(review_state IN ('editing','review','approved','publishing'));
ALTER TABLE website_drafts ADD COLUMN review_note text NOT NULL DEFAULT '';
CREATE TABLE website_releases(id uuid PRIMARY KEY,site_id uuid NOT NULL REFERENCES website_sites(id) ON DELETE CASCADE,log text NOT NULL DEFAULT '',
 state text NOT NULL,commit text NOT NULL DEFAULT '',message text NOT NULL,author text NOT NULL,approved_by text NOT NULL DEFAULT '',
 changes jsonb NOT NULL DEFAULT '[]',error text NOT NULL DEFAULT '',image text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX website_releases_site ON website_releases(site_id,created_at DESC);`

// review moves the draft through review: editors request it, publishers
// approve or send it back, and requesters withdraw it.
func (m *Module) review(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	var in struct {
		Version int    `json:"version"`
		Action  string `json:"action"`
		Note    string `json:"note"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if utf8.RuneCountInString(in.Note) > 2000 {
		platform.Error(w, 400, "Keep the note under 2000 characters")
		return
	}
	u := platform.CurrentUser(r)
	d, err := m.loadDraft(r.Context(), s)
	if err != nil || d.Version == 0 || d.empty() {
		platform.Error(w, 404, "There are no changes to review")
		return
	}
	var sql string
	args := []any{s.ID, in.Version}
	switch in.Action {
	case "request":
		if d.ReviewState != "editing" {
			platform.Error(w, 409, "The changes are already "+map[string]string{"review": "waiting for review", "approved": "approved", "publishing": "being published"}[d.ReviewState])
			return
		}
		sql, args = `review_state='review',requested_by=$3,approved_by=NULL,review_note=$4`, append(args, u.ID, in.Note)
	case "approve", "reject":
		if !allows(s.Role, RolePublisher) {
			platform.Error(w, 403, "Publishers approve changes")
			return
		}
		if d.ReviewState != "review" {
			platform.Error(w, 409, "Nobody has asked for a review of these changes")
			return
		}
		if in.Action == "approve" {
			sql, args = `review_state='approved',approved_by=$3,review_note=$4`, append(args, u.ID, in.Note)
		} else {
			if strings.TrimSpace(in.Note) == "" {
				platform.Error(w, 400, "Say what needs to change")
				return
			}
			sql, args = `review_state='editing',approved_by=NULL,review_note=$3`, append(args, in.Note)
		}
	case "withdraw":
		if d.ReviewState != "review" && d.ReviewState != "approved" {
			platform.Error(w, 409, "There is no review to withdraw")
			return
		}
		sql = `review_state='editing',requested_by=NULL,approved_by=NULL,review_note=''`
	default:
		platform.Error(w, 400, "Choose request, approve, reject or withdraw")
		return
	}
	// The draft's version stays: reviewing changes nothing in it, but a
	// stale version means the reviewer did not see the latest changes.
	tag, err := m.DB.Exec(r.Context(), `UPDATE website_drafts SET `+sql+` WHERE site_id=$1 AND version=$2`, args...)
	if err != nil {
		platform.Error(w, 500, "Could not update the review")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The changes were edited since you opened them; reload and review again")
		return
	}
	platform.Audit(m.DB, r, "website.review."+in.Action, s.Name, "ok")
	m.respondDraft(w, r, s)
}

type publishJob struct {
	Site    string      `json:"site"`
	Release string      `json:"release"`
	Version int         `json:"version"`
	Ops     []Operation `json:"operations"`
	Message string      `json:"message"`
	Author  string      `json:"author"`
}

// publish queues one commit of the draft to the site's branch.
func (m *Module) publish(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RolePublisher)
	if !ok {
		return
	}
	var in struct {
		Version int    `json:"version"`
		Message string `json:"message"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Message = strings.TrimSpace(in.Message)
	if in.Message == "" || utf8.RuneCountInString(in.Message) > 500 || strings.ContainsRune(in.Message, 0) {
		platform.Error(w, 400, "Write a commit message of up to 500 characters")
		return
	}
	d, err := m.loadDraft(r.Context(), s)
	if err != nil || d.Version == 0 || d.empty() {
		platform.Error(w, 404, "There are no changes to publish")
		return
	}
	if d.Version != in.Version {
		platform.Error(w, 409, "The changes were edited since you reviewed them; reload and review again")
		return
	}
	u := platform.CurrentUser(r)
	approver := u.Username
	if d.ReviewState == "approved" {
		approver = d.ApprovedBy
	} else if d.ReviewState == "publishing" {
		platform.Error(w, 409, "These changes are already being published")
		return
	}
	if err = m.describeDraft(r.Context(), s, &d); err != nil {
		platform.Error(w, 502, "Could not read the site's content: "+err.Error())
		return
	}
	all := append([]Change{}, d.Changes...)
	for _, a := range d.Assets {
		after, _ := json.Marshal(map[string]any{"sha256": a.SHA256, "size": a.Size})
		all = append(all, Change{Path: a.Path, Op: "image", Before: newOrReplaced(a.New), After: after, Changed: true})
	}
	for _, a := range d.Code {
		after, _ := json.Marshal(map[string]any{"sha256": a.SHA256, "size": a.Size})
		all = append(all, Change{Path: a.Path, Op: "code", Before: newOrReplaced(a.New), After: after, Changed: true})
	}
	changes, _ := json.Marshal(all)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not publish")
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), `UPDATE website_drafts SET review_state='publishing' WHERE site_id=$1 AND version=$2 AND review_state<>'publishing'`, s.ID, d.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The changes were edited or published since you reviewed them")
		return
	}
	release := platform.ID()
	if _, err = tx.Exec(r.Context(), `INSERT INTO website_releases(id,site_id,state,message,author,approved_by,changes) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		release, s.ID, ReleasePublishing, in.Message, u.Username, approver, changes); err != nil {
		platform.Error(w, 500, "Could not publish")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not publish")
		return
	}
	// Publishing runs here rather than as an execution: executions belong
	// to administrators, while site publishers follow it on the release.
	job := publishJob{Site: s.ID, Release: release, Version: d.Version, Ops: d.Operations, Message: in.Message, Author: u.Username}
	m.running.Add(1)
	go func() {
		defer m.running.Done()
		ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
		defer cancel()
		log := &releaseLog{}
		err := m.runPublish(ctx, job, log)
		_, _ = m.DB.Exec(context.Background(), `UPDATE website_releases SET log=$2 WHERE id=$1`, release, log.String())
		// Once committed, the release goes on to deploy when the site
		// has a container and image.
		if err == nil && m.canDeploy(s) {
			m.startDeploy(release)
		}
	}()
	platform.Audit(m.DB, r, "website.publish", s.Name, "started")
	platform.JSON(w, 202, map[string]string{"release": release})
}

// commitRetries bounds retries when the branch moves while committing.
const commitRetries = 3

// publishTimeout bounds one publish.
const publishTimeout = 5 * time.Minute

// releaseLog collects a publish's log, bounded.
type releaseLog struct{ b strings.Builder }

func (l *releaseLog) Write(p []byte) (int, error) {
	if l.b.Len() < 64<<10 {
		l.b.Write(p)
	}
	return len(p), nil
}
func (l *releaseLog) String() string { return l.b.String() }

// interrupted marks publishes that were running when WeManageIt stopped.
// Whether their commit reached the branch is unknown, so the release says
// so instead of claiming either outcome.
func interrupted(ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}) error {
	if _, err := db.Exec(ctx, `UPDATE website_releases SET state='failed',updated_at=now(),
 error='WeManageIt stopped while publishing. Check the branch history to see whether the commit was made before publishing again.' WHERE state='publishing'`); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `UPDATE website_extractions SET state='failed',error='WeManageIt stopped while the proposal was being written. Propose again.' WHERE state='running'`); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `UPDATE website_drafts SET review_state='editing',approved_by=NULL,review_note='Publishing was interrupted; check the branch history before publishing again.' WHERE review_state='publishing'`)
	return err
}

// runPublish applies the draft to the branch head and commits it.
func (m *Module) runPublish(ctx context.Context, in publishJob, out io.Writer) (err error) {
	defer func() {
		state, msg := ReleaseCommitted, ""
		if err != nil {
			state, msg = ReleaseFailed, err.Error()
		}
		if err != nil {
			// The draft is editable again; its approval no longer holds.
			// It is reset before the release is marked failed, so whoever
			// sees the failed release never finds the draft still locked.
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE website_drafts SET review_state='editing',approved_by=NULL,review_note=$3 WHERE site_id=$1 AND version=$2 AND review_state='publishing'`, in.Site, in.Version, "Publishing failed: "+msg)
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE website_releases SET state=$2,error=$3,updated_at=now() WHERE id=$1 AND state=$4`, in.Release, state, msg, ReleasePublishing)
	}()
	s, err := m.Get(ctx, in.Site)
	if err != nil {
		return errors.New("The site was disconnected")
	}
	r, c, err := m.source(ctx, s)
	if err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		head, files, err := m.files(ctx, s, "")
		if err != nil {
			return fmt.Errorf("Could not read %s: %v", r.Branch, err)
		}
		fmt.Fprintf(out, "Applying %d changes to %s at %s.\n", len(in.Ops), r.Branch, head[:min(12, len(head))])
		changed, _, err := apply(files, in.Ops)
		if err != nil {
			if errors.Is(err, ErrConflict) {
				return fmt.Errorf("%v. Someone changed this value on %s since the draft was made; update the draft and review it again", err, r.Branch)
			}
			return err
		}
		images, _, err := m.assetWrites(ctx, s, head)
		if err != nil {
			return err
		}
		write := map[string][]byte{}
		for name, body := range changed {
			write[path.Join(s.ContentDir, name)] = body
			fmt.Fprintf(out, "  %s\n", path.Join(s.ContentDir, name))
		}
		for name, body := range images {
			write[name] = body
			fmt.Fprintf(out, "  %s (%d bytes)\n", name, len(body))
		}
		commit, made, err := git.Commit(ctx, r, c, nil, write, in.Message, in.Author, "")
		if errors.Is(err, git.ErrMoved) && attempt < commitRetries {
			fmt.Fprintln(out, "The branch moved while committing; trying again on the new head.")
			continue
		}
		if err != nil {
			return fmt.Errorf("Could not commit: %v", err)
		}
		if !made {
			fmt.Fprintln(out, "The branch already has these changes; nothing new was committed.")
		}
		fmt.Fprintf(out, "Committed %s to %s.\n", commit, r.Branch)
		if _, err = m.DB.Exec(ctx, `UPDATE website_releases SET commit=$2,updated_at=now() WHERE id=$1`, in.Release, commit); err != nil {
			return err
		}
		_, err = m.DB.Exec(ctx, `DELETE FROM website_drafts WHERE site_id=$1 AND version=$2`, in.Site, in.Version)
		return err
	}
}

func (m *Module) releases(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,state,commit,message,author,approved_by,changes,error,log,image,digest,deployed_at,created_at,updated_at FROM website_releases WHERE site_id=$1 ORDER BY created_at DESC LIMIT 100`, s.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load releases")
		return
	}
	defer rows.Close()
	out := []Release{}
	for rows.Next() {
		var rel Release
		var changes []byte
		if err := rows.Scan(&rel.ID, &rel.State, &rel.Commit, &rel.Message, &rel.Author, &rel.ApprovedBy, &changes, &rel.Error, &rel.Log, &rel.Image, &rel.Digest, &rel.DeployedAt, &rel.CreatedAt, &rel.UpdatedAt); err != nil {
			platform.Error(w, 500, "Could not load releases")
			return
		}
		_ = json.Unmarshal(changes, &rel.Changes)
		out = append(out, rel)
	}
	platform.JSON(w, 200, out)
}

// newOrReplaced is a file change's before value: null for a new file.
func newOrReplaced(isNew bool) json.RawMessage {
	if isNew {
		return json.RawMessage("null")
	}
	return json.RawMessage(`{"replaced":true}`)
}
