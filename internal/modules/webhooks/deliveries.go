package webhooks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type Delivery struct {
	Sequence   int64     `json:"sequence"`
	Delivery   string    `json:"delivery"`
	Ref        string    `json:"ref"`
	Commit     string    `json:"commit"`
	Outcome    string    `json:"outcome"`
	Detail     string    `json:"detail"`
	JobID      string    `json:"jobId"`
	JobState   string    `json:"jobState"`
	ReceivedAt time.Time `json:"receivedAt"`
}

// guardQueries lock a target row by table; table names are never interpolated.
var guardQueries = map[string]string{
	"stacks":       `SELECT version FROM stacks WHERE id=$1 FOR SHARE`,
	"procedures":   `SELECT version FROM procedures WHERE id=$1 FOR SHARE`,
	"gitops_syncs": `SELECT version FROM gitops_syncs WHERE id=$1 FOR SHARE`,
	"builds":       `SELECT version FROM builds WHERE id=$1 FOR SHARE`,
	"checkouts":    `SELECT version FROM checkouts WHERE id=$1 FOR SHARE`,
	"flows":        `SELECT version FROM flows WHERE id=$1 FOR SHARE`,
}

func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	before := int64(0)
	if raw := r.URL.Query().Get("before"); raw != "" {
		var err error
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before < 1 {
			platform.Error(w, 400, "Invalid history cursor")
			return
		}
	}
	rows, err := m.DB.Query(r.Context(), `SELECT d.sequence,d.delivery,d.ref,d.commit_sha,d.outcome,d.detail,COALESCE(d.job_id::text,''),COALESCE(j.state,''),d.received_at FROM webhook_deliveries d LEFT JOIN jobs j ON j.id=d.job_id WHERE d.trigger_id=$1 AND ($2::bigint=0 OR d.sequence<$2) ORDER BY d.sequence DESC LIMIT 50`, r.PathValue("id"), before)
	if err != nil {
		platform.Error(w, 400, "Could not load delivery history")
		return
	}
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		var d Delivery
		if rows.Scan(&d.Sequence, &d.Delivery, &d.Ref, &d.Commit, &d.Outcome, &d.Detail, &d.JobID, &d.JobState, &d.ReceivedAt) != nil {
			platform.Error(w, 500, "Could not read history")
			return
		}
		out = append(out, d)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not read history")
		return
	}
	next := int64(0)
	if len(out) == 50 {
		next = out[49].Sequence
	}
	platform.JSON(w, 200, map[string]any{"items": out, "nextCursor": next})
}

type push struct {
	Ref        string `json:"ref"`
	After      string `json:"after"`
	Deleted    bool   `json:"deleted"`
	Repository struct {
		CloneURL string `json:"clone_url"`
	} `json:"repository"`
	Project struct {
		GitHTTPURL string `json:"git_http_url"`
	} `json:"project"`
}

func repositoryURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return ""
	}
	return "https://" + strings.ToLower(u.Host) + strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), ".git")
}
func eventID(provider string, h http.Header, fallback string) string {
	name := map[string]string{"github": "X-Github-Delivery", "gitlab": "X-Gitlab-Event-UUID", "gitea": "X-Gitea-Delivery", "forgejo": "X-Forgejo-Delivery"}[provider]
	id := h.Get(name)
	if id == "" && provider == "forgejo" {
		id = h.Get("X-Gitea-Delivery")
	}
	if id == "" {
		return fallback
	}
	return id
}
func (m *Module) record(ctx context.Context, id, digest, delivery string, event push, outcome, detail, job string) error {
	_, err := m.DB.Exec(ctx, `INSERT INTO webhook_deliveries(trigger_id,digest,delivery,ref,commit_sha,outcome,detail,job_id) VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid) ON CONFLICT(trigger_id,digest) DO UPDATE SET outcome=EXCLUDED.outcome,detail=EXCLUDED.detail,job_id=EXCLUDED.job_id,received_at=now() WHERE webhook_deliveries.outcome<>'accepted'`, id, digest, delivery, event.Ref, event.After, outcome, detail, job)
	return err
}
func (m *Module) receive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	default:
		platform.Error(w, 429, "Webhook intake busy; retry later")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		platform.Error(w, 413, "Webhook payload exceeds 1 MiB")
		return
	}
	t, err := scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM webhook_triggers WHERE id=$1`, r.PathValue("id")))
	if err != nil || !t.Enabled {
		platform.Error(w, 404, "Trigger unavailable")
		return
	}
	var sealed, owner string
	if m.DB.QueryRow(ctx, `SELECT secret,owner_id FROM webhook_triggers WHERE id=$1`, t.ID).Scan(&sealed, &owner) != nil {
		platform.Error(w, 404, "Trigger unavailable")
		return
	}
	repo, err := m.Git.Repository(ctx, t.RepositoryID)
	if err != nil {
		platform.Error(w, 404, "Source repository unavailable")
		return
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil || !gitmodule.VerifyPushSignature(repo.Provider, secret, body, r.Header) {
		platform.Error(w, 401, "Invalid webhook authentication")
		return
	}
	var event push
	if json.Unmarshal(body, &event) != nil || len(event.Ref) > 256 || len(event.After) > 64 {
		platform.Error(w, 400, "Invalid push payload")
		return
	}
	event.After = strings.ToLower(event.After)
	hash := sha256.Sum256(body)
	digest := hex.EncodeToString(hash[:])
	delivery := eventID(repo.Provider, r.Header, digest)
	if !regexp.MustCompile(`^[a-zA-Z0-9_.:\-]{1,128}$`).MatchString(delivery) {
		platform.Error(w, 400, "Invalid delivery ID")
		return
	}
	var actor platform.User
	if m.DB.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id=$1 AND role='admin' AND status='active'`, owner).Scan(&actor.ID, &actor.Username, &actor.Role) != nil {
		platform.Error(w, 403, "Trigger owner is no longer an active administrator")
		return
	}
	// Authenticate first, then record only bounded metadata; never persist payloads or credentials.
	ignored := ""
	if !gitmodule.IsPushEvent(repo.Provider, r.Header) {
		ignored = "Only push events are supported"
	} else if event.Ref != "refs/heads/"+repo.Branch || event.Deleted || event.After == strings.Repeat("0", 40) || repo.Commit != "" {
		ignored = "Not a live push to the configured unpinned branch"
	} else {
		source := event.Repository.CloneURL
		if repo.Provider == "gitlab" {
			source = event.Project.GitHTTPURL
		}
		if repositoryURL(source) == "" || repositoryURL(source) != repositoryURL(repo.URL) {
			ignored = "Payload repository does not match the configured source"
		}
	}
	if ignored != "" {
		if m.record(ctx, t.ID, digest, delivery, event, "ignored", ignored, "") != nil {
			platform.Error(w, 409, "Delivery ID conflict or history unavailable")
			return
		}
		platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": ignored})
		return
	}
	if !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(event.After) {
		platform.Error(w, 400, "A full 40-character commit is required")
		return
	}
	// A committed accepted receipt wins even if the target has since changed.
	var prior, priorDigest, outcome string
	err = m.DB.QueryRow(ctx, `SELECT COALESCE(job_id::text,''),digest,outcome FROM webhook_deliveries WHERE trigger_id=$1 AND (digest=$2 OR delivery=$3) ORDER BY sequence LIMIT 1`, t.ID, digest, delivery).Scan(&prior, &priorDigest, &outcome)
	if err == nil && priorDigest != digest {
		platform.Error(w, 409, "Delivery ID was used with another payload")
		return
	}
	if err == nil && outcome == "accepted" {
		platform.JSON(w, 200, map[string]string{"status": "duplicate", "jobId": prior})
		return
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 503, "Delivery storage unavailable")
		return
	}
	if m.Defer != nil {
		reason, err := m.Defer(ctx, t.Action, t.RepositoryID, t.TargetID)
		if err != nil {
			platform.Error(w, 503, "Change windows unavailable")
			return
		}
		if reason != "" {
			if m.record(ctx, t.ID, digest, delivery, event, "deferred", reason, "") != nil {
				platform.Error(w, 409, "Delivery ID conflict or history unavailable")
				return
			}
			platform.JSON(w, 202, map[string]string{"status": "deferred", "reason": reason})
			return
		}
	}
	prepared, guards, err := m.Prepare(ctx, t, event.After, actor)
	if err != nil {
		_ = m.record(ctx, t.ID, digest, delivery, event, "blocked", err.Error(), "")
		platform.Error(w, 409, "Target is not ready; review delivery history before retrying")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Delivery storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	current, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM webhook_triggers WHERE id=$1 FOR UPDATE`, t.ID))
	if err != nil || current.Version != t.Version || !current.Enabled {
		platform.Error(w, 409, "Trigger changed; retry delivery")
		return
	}
	// Rotation, source edits and ownership changes cannot race accepted snapshots.
	var currentSecret, currentOwner string
	if tx.QueryRow(ctx, `SELECT secret,owner_id FROM webhook_triggers WHERE id=$1`, t.ID).Scan(&currentSecret, &currentOwner) != nil || currentSecret != sealed || currentOwner != owner {
		platform.Error(w, 409, "Trigger credentials changed; retry delivery")
		return
	}
	var sourceVersion int
	if tx.QueryRow(ctx, `SELECT version FROM git_repositories WHERE id=$1 FOR SHARE`, repo.ID).Scan(&sourceVersion) != nil || sourceVersion != repo.Version {
		platform.Error(w, 409, "Source repository changed; retry delivery")
		return
	}
	if tx.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id=$1 AND role='admin' AND status='active' FOR SHARE`, owner).Scan(&actor.ID, &actor.Username, &actor.Role) != nil {
		platform.Error(w, 403, "Trigger owner unavailable")
		return
	}
	err = tx.QueryRow(ctx, `SELECT COALESCE(job_id::text,''),digest,outcome FROM webhook_deliveries WHERE trigger_id=$1 AND (digest=$2 OR delivery=$3) ORDER BY sequence LIMIT 1`, t.ID, digest, delivery).Scan(&prior, &priorDigest, &outcome)
	if err == nil && priorDigest != digest {
		platform.Error(w, 409, "Delivery ID was used with another payload")
		return
	}
	if err == nil && outcome == "accepted" {
		platform.JSON(w, 200, map[string]string{"status": "duplicate", "jobId": prior})
		return
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 503, "Delivery storage unavailable")
		return
	}
	for _, g := range guards {
		query, ok := guardQueries[g.Table]
		if !ok {
			platform.Error(w, 500, "Invalid target guard")
			return
		}
		var version int
		if tx.QueryRow(ctx, query, g.ID).Scan(&version) != nil || version != g.Version {
			platform.Error(w, 409, "Target changed; retry delivery")
			return
		}
		if g.Digest != "" {
			var d string
			if tx.QueryRow(ctx, `SELECT plan_digest FROM gitops_syncs WHERE id=$1`, g.ID).Scan(&d) != nil || d != g.Digest {
				platform.Error(w, 409, "Reviewed plan changed; review again")
				return
			}
		}
	}
	j, err := m.Jobs.EnqueueTx(ctx, tx, actor, prepared.Kind, prepared.Resource, prepared.Label, prepared.Payload)
	if err != nil {
		tx.Rollback(ctx)
		if errors.Is(err, jobs.ErrBusy) {
			_ = m.record(ctx, t.ID, digest, delivery, event, "blocked", "Target is busy; redeliver after its current execution finishes", "")
			platform.Error(w, 409, "Target busy; retry delivery later")
		} else {
			slog.Error("Webhook queue submission failed", "trigger", t.ID, "error", err)
			platform.Error(w, 503, "Could not queue target")
		}
		return
	}
	_, err = tx.Exec(ctx, `INSERT INTO webhook_deliveries(trigger_id,digest,delivery,ref,commit_sha,outcome,detail,job_id) VALUES($1,$2,$3,$4,$5,'accepted','Queued',$6) ON CONFLICT(trigger_id,digest) DO UPDATE SET outcome='accepted',detail='Queued',job_id=EXCLUDED.job_id,received_at=now()`, t.ID, digest, delivery, event.Ref, event.After, j.ID)
	if err != nil {
		platform.Error(w, 409, "Could not record delivery; nothing was queued")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'webhook.accept',$2,'accepted')`, actor.Username, t.ID); err != nil {
		platform.Error(w, 500, "Could not audit delivery")
		return
	}
	if tx.Commit(ctx) != nil {
		platform.Error(w, 503, "Could not accept delivery")
		return
	}
	jobs.Accepted(w, j, nil)
}
