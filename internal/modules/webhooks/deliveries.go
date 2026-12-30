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
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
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
	"actions":      `SELECT version FROM actions WHERE id=$1 FOR SHARE`,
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

// target is an enabled trigger with its sealed secret, owner and source.
type target struct {
	Trigger       Trigger
	Sealed, Owner string
	Repo          gitmodule.Repo
}

// lookupTarget loads a trigger for a delivery; tests replace it.
var lookupTarget = func(m *Module, ctx context.Context, id string) (target, error) {
	t, err := scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM webhook_triggers WHERE id=$1`, id))
	if err != nil {
		return target{}, err
	}
	if !t.Enabled {
		return target{}, errors.New("trigger disabled")
	}
	out := target{Trigger: t}
	if err = m.DB.QueryRow(ctx, `SELECT secret,owner_id FROM webhook_triggers WHERE id=$1`, t.ID).Scan(&out.Sealed, &out.Owner); err != nil {
		return target{}, err
	}
	if out.Repo, err = m.Git.Repository(ctx, t.RepositoryID); err != nil {
		return target{}, err
	}
	return out, nil
}

// verifyCommit checks a delivery's commit is on the configured branch; tests
// replace it.
var verifyCommit = func(m *Module, ctx context.Context, repositoryID, commit string) error {
	return m.Git.VerifyPushedCommit(ctx, repositoryID, commit)
}

// authenticate finds the trigger and checks the delivery's signature. An
// unknown or disabled trigger and a bad signature fail alike, so a caller
// cannot tell which trigger IDs exist.
func (m *Module) authenticate(ctx context.Context, id string, body []byte, h http.Header) (target, bool) {
	tg, err := lookupTarget(m, ctx, id)
	if err != nil || tg.Sealed == "" {
		return target{}, false
	}
	secret, err := m.Vault.Open(tg.Sealed)
	if err != nil || !gitmodule.VerifyPushSignature(tg.Repo.Provider, secret, body, h) {
		return target{}, false
	}
	return tg, true
}

func (m *Module) receive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		platform.Error(w, 413, "Webhook payload exceeds 1 MiB")
		return
	}
	// Authenticate before taking an intake slot: unauthenticated senders
	// must not be able to fill the slots and turn real deliveries away.
	tg, ok := m.authenticate(ctx, r.PathValue("id"), body, r.Header)
	if !ok {
		platform.Error(w, 404, "Trigger unavailable")
		return
	}
	owner := tenant.Of(ctx)
	if m.Limits.Over(ctx, owner, perfcache.LimitWebhook, "trigger:"+tg.Trigger.ID, 1) {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many deliveries for this trigger; retry in a minute")
		return
	}
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	default:
		platform.Error(w, 429, "Webhook intake busy; retry later")
		return
	}
	t, sealed, ownerID, repo := tg.Trigger, tg.Sealed, tg.Owner, tg.Repo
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
	if m.DB.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id=$1 AND role='admin' AND status='active'`, ownerID).Scan(&actor.ID, &actor.Username, &actor.Role) != nil {
		platform.Error(w, 403, "Trigger owner is no longer an active administrator")
		return
	}
	// A delivery accepted moments ago (a provider retrying, or a storm of
	// redeliveries) is answered as before without checking the commit or
	// the database again.
	if job, dup := m.Limits.Duplicate(ctx, owner, "webhook", t.ID+":"+delivery, digest); dup {
		platform.JSON(w, 200, map[string]string{"status": "duplicate", "jobId": job})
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
	// The webhook secret proves who sent the delivery, not that the commit
	// was pushed: only the branch head or one of its ancestors runs.
	if err := verifyCommit(m, ctx, repo.ID, event.After); err != nil {
		if errors.Is(err, gitmodule.ErrCommitNotOnBranch) {
			_ = m.record(ctx, t.ID, digest, delivery, event, "ignored", "Commit is not on the configured branch", "")
			platform.Error(w, 422, "Commit is not on the configured branch")
			return
		}
		slog.Warn("Webhook commit verification failed", "trigger", t.ID, "error", err)
		_ = m.record(ctx, t.ID, digest, delivery, event, "blocked", "Could not verify the commit against the configured branch", "")
		platform.Error(w, 503, "Could not verify the commit; retry delivery later")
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
	// A pushed commit is an automatic change for freeze windows.
	ctx = platform.WithChangeOrigin(ctx, platform.OriginAutomation)
	var prepared jobs.Prepared
	var guards []Guard
	var start Start
	if t.Action == "action.run" {
		if m.PrepareAction == nil {
			platform.Error(w, 503, "Actions are not available")
			return
		}
		start, guards, err = m.PrepareAction(ctx, t.TargetID, Push{Repository: repo.Name, Branch: repo.Branch, Commit: event.After})
	} else {
		prepared, guards, err = m.Prepare(ctx, t, event.After, actor)
	}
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
	if tx.QueryRow(ctx, `SELECT secret,owner_id FROM webhook_triggers WHERE id=$1`, t.ID).Scan(&currentSecret, &currentOwner) != nil || currentSecret != sealed || currentOwner != ownerID {
		platform.Error(w, 409, "Trigger credentials changed; retry delivery")
		return
	}
	var sourceVersion int
	if tx.QueryRow(ctx, `SELECT version FROM git_repositories WHERE id=$1 FOR SHARE`, repo.ID).Scan(&sourceVersion) != nil || sourceVersion != repo.Version {
		platform.Error(w, 409, "Source repository changed; retry delivery")
		return
	}
	if tx.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id=$1 AND role='admin' AND status='active' FOR SHARE`, ownerID).Scan(&actor.ID, &actor.Username, &actor.Role) != nil {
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
	var j jobs.Job
	if start != nil {
		j.ID, err = start(ctx, tx, actor)
	} else {
		j, err = m.Jobs.EnqueueTx(ctx, tx, actor, prepared.Kind, prepared.Resource, prepared.Label, prepared.Payload)
	}
	if err != nil {
		tx.Rollback(ctx)
		if errors.Is(err, jobs.ErrBusy) {
			_ = m.record(ctx, t.ID, digest, delivery, event, "blocked", "Target is busy; redeliver after its current execution finishes", "")
			platform.Error(w, 409, "Target busy; retry delivery later")
		} else {
			if start != nil {
				_ = m.record(ctx, t.ID, digest, delivery, event, "blocked", "The Action could not start: "+err.Error(), "")
				platform.Error(w, 409, "Target is not ready; review delivery history before retrying")
				return
			}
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
	// The key names the delivery ID, so only repeats of one delivery meet;
	// the time orders them.
	m.Limits.Delivered(ctx, owner, "webhook", t.ID+":"+delivery, time.Now().UnixNano(), digest, j.ID)
	if start != nil {
		if full, err := m.Jobs.Get(ctx, j.ID); err == nil {
			j = full
		}
	}
	jobs.Accepted(w, j, nil)
}
