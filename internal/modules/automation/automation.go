// Package automation runs GitOps deployment without a person or webhook:
// it polls Git repositories and Resource Syncs for new commits, reconciles
// them on a schedule, limits automatic changes to change windows, and can
// make their resources Git-only so they cannot be changed by hand.
package automation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/gitops"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// Window is a weekly period when automatic changes may be applied. An end
// before the start crosses midnight into the next day.
type Window struct {
	Days  []string `json:"days"`
	Start string   `json:"start"`
	End   string   `json:"end"`
}

type Automation struct {
	ID               string     `json:"id"`
	TargetKind       string     `json:"targetKind"`
	TargetID         string     `json:"targetId"`
	TargetName       string     `json:"targetName"`
	Enabled          bool       `json:"enabled"`
	PollMinutes      int        `json:"pollMinutes"`
	ReconcileMinutes int        `json:"reconcileMinutes"`
	AutoApply        bool       `json:"autoApply"`
	GitOnly          bool       `json:"gitOnly"`
	Windows          []Window   `json:"windows"`
	Timezone         string     `json:"timezone"`
	Owner            string     `json:"owner"`
	Version          int        `json:"version"`
	Status           string     `json:"status"`
	Message          string     `json:"message"`
	Pending          bool       `json:"pending"`
	InWindow         bool       `json:"inWindow"`
	HeadCommit       string     `json:"headCommit"`
	LastCheckedAt    *time.Time `json:"lastCheckedAt"`
	LastRunAt        *time.Time `json:"lastRunAt"`
	LastJobID        string     `json:"lastJobId"`
	LastJobState     string     `json:"lastJobState"`
}

type Input struct {
	Enabled          bool     `json:"enabled"`
	PollMinutes      int      `json:"pollMinutes"`
	ReconcileMinutes int      `json:"reconcileMinutes"`
	AutoApply        bool     `json:"autoApply"`
	GitOnly          bool     `json:"gitOnly"`
	Windows          []Window `json:"windows"`
	Timezone         string   `json:"timezone"`
	Version          int      `json:"version"`
}

type Module struct {
	DB    *pgxpool.Pool
	Jobs  *jobs.Module
	Git   *gitmodule.Module
	Syncs *gitops.Module
	// Now is replaced in tests.
	Now func() time.Time
	// Manual leaves every tick to the caller's Tick, which then waits for
	// the lock instead of skipping: tests that move Now tick by hand, and
	// a tick that skipped would evaluate nothing.
	Manual bool
}

const schema = `CREATE TABLE IF NOT EXISTS gitops_automations(id uuid PRIMARY KEY,
 target_kind text NOT NULL CHECK(target_kind IN ('repository','sync','stack')), target_id uuid NOT NULL,
 enabled boolean NOT NULL DEFAULT true, poll_minutes integer NOT NULL DEFAULT 0, reconcile_minutes integer NOT NULL DEFAULT 0,
 auto_apply boolean NOT NULL DEFAULT false, git_only boolean NOT NULL DEFAULT false,
 windows jsonb NOT NULL DEFAULT '[]', timezone text NOT NULL DEFAULT 'UTC',
 owner_id uuid NOT NULL REFERENCES users(id), version integer NOT NULL DEFAULT 1,
 status text NOT NULL DEFAULT 'idle', message text NOT NULL DEFAULT '', pending boolean NOT NULL DEFAULT false,
 head_commit text NOT NULL DEFAULT '', attempted_commit text NOT NULL DEFAULT '',
 last_checked_at timestamptz, last_run_at timestamptz, last_job_id uuid,
 UNIQUE(target_kind,target_id));`

func New(ctx context.Context, db *pgxpool.Pool, q *jobs.Module, g *gitmodule.Module, s *gitops.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.automation.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	// Git Stacks poll their branch too.
	var stacksAllowed bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='gitops_automations_target_kind_check' AND conrelid='gitops_automations'::regclass AND pg_get_constraintdef(oid) LIKE '%stack%')`).Scan(&stacksAllowed); err != nil {
		return nil, err
	}
	if !stacksAllowed {
		if _, err = tx.Exec(ctx, `ALTER TABLE gitops_automations DROP CONSTRAINT IF EXISTS gitops_automations_target_kind_check;
ALTER TABLE gitops_automations ADD CONSTRAINT gitops_automations_target_kind_check CHECK(target_kind IN ('repository','sync','stack'))`); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Jobs: q, Git: g, Syncs: s, Now: time.Now}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gitops/automations", m.list)
	mux.HandleFunc("PUT /api/gitops/automations/{kind}/{id}", m.save)
	mux.HandleFunc("DELETE /api/gitops/automations/{kind}/{id}", m.remove)
	mux.HandleFunc("POST /api/gitops/automations/{kind}/{id}/run", m.runNow)
}

var (
	clock    = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
)

func minutes(hhmm string) int {
	t, _ := time.Parse("15:04", hhmm)
	return t.Hour()*60 + t.Minute()
}

// open reports whether now falls inside one of the windows; no windows means always.
func open(windows []Window, timezone string, now time.Time) bool {
	if len(windows) == 0 {
		return true
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return false
	}
	t := now.In(loc)
	day, previous := weekdays[t.Weekday()], weekdays[(t.Weekday()+6)%7]
	at := t.Hour()*60 + t.Minute()
	for _, w := range windows {
		start, end := minutes(w.Start), minutes(w.End)
		if start < end {
			if slices.Contains(w.Days, day) && at >= start && at < end {
				return true
			}
		} else if (slices.Contains(w.Days, day) && at >= start) || (slices.Contains(w.Days, previous) && at < end) {
			return true
		}
	}
	return false
}

func validate(in *Input) error {
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	if in.Windows == nil {
		in.Windows = []Window{}
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		return errors.New("Choose a valid IANA time zone, such as Europe/London")
	}
	if in.PollMinutes != 0 && (in.PollMinutes < 1 || in.PollMinutes > 1440) {
		return errors.New("Poll every 1–1440 minutes, or 0 to turn polling off")
	}
	if in.ReconcileMinutes != 0 && (in.ReconcileMinutes < 5 || in.ReconcileMinutes > 10080) {
		return errors.New("Reconcile every 5–10080 minutes, or 0 to turn reconciliation off")
	}
	if len(in.Windows) > 14 {
		return errors.New("Use at most 14 change windows")
	}
	for i := range in.Windows {
		w := &in.Windows[i]
		if len(w.Days) == 0 || len(w.Days) > 7 || !clock.MatchString(w.Start) || !clock.MatchString(w.End) || w.Start == w.End {
			return errors.New("Each change window needs days and different start and end times (HH:MM)")
		}
		for j, d := range w.Days {
			w.Days[j] = strings.ToLower(d)
			if !slices.Contains(weekdays, w.Days[j]) {
				return errors.New("Use the days sun, mon, tue, wed, thu, fri and sat")
			}
		}
	}
	return nil
}

const columns = `a.id,a.target_kind,a.target_id::text,COALESCE(g.name,s.name,st.name,''),a.enabled,a.poll_minutes,a.reconcile_minutes,a.auto_apply,a.git_only,a.windows,a.timezone,u.username,a.version,a.status,a.message,a.pending,a.head_commit,a.last_checked_at,a.last_run_at,COALESCE(a.last_job_id::text,''),COALESCE(j.state,'')`
const from = ` FROM gitops_automations a JOIN users u ON u.id=a.owner_id
 LEFT JOIN git_repositories g ON a.target_kind='repository' AND g.id=a.target_id
 LEFT JOIN gitops_syncs s ON a.target_kind='sync' AND s.id=a.target_id
 LEFT JOIN stacks st ON a.target_kind='stack' AND st.id=a.target_id
 LEFT JOIN jobs j ON j.id=a.last_job_id`

func (m *Module) scan(row pgx.Row) (Automation, error) {
	var a Automation
	var windows []byte
	err := row.Scan(&a.ID, &a.TargetKind, &a.TargetID, &a.TargetName, &a.Enabled, &a.PollMinutes, &a.ReconcileMinutes, &a.AutoApply, &a.GitOnly, &windows, &a.Timezone, &a.Owner, &a.Version, &a.Status, &a.Message, &a.Pending, &a.HeadCommit, &a.LastCheckedAt, &a.LastRunAt, &a.LastJobID, &a.LastJobState)
	if err == nil {
		_ = json.Unmarshal(windows, &a.Windows)
		if a.Windows == nil {
			a.Windows = []Window{}
		}
		a.InWindow = open(a.Windows, a.Timezone, m.Now())
	}
	return a, err
}

func (m *Module) all(ctx context.Context, where string, args ...any) ([]Automation, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+from+` `+where+` ORDER BY COALESCE(g.name,s.name,st.name,'')`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Automation{}
	for rows.Next() {
		a, err := m.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.all(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load GitOps automation")
		return
	}
	platform.JSON(w, 200, out)
}

// target checks that the repository or sync exists and returns its name.
func (m *Module) target(ctx context.Context, kind, id string) (gitmodule.Repo, string, error) {
	switch kind {
	case "repository":
		r, err := m.Git.Repository(ctx, id)
		return r, r.Name, err
	case "sync":
		s, err := m.Syncs.Get(ctx, id)
		return gitmodule.Repo{}, s.Name, err
	case "stack":
		g, name, err := m.gitStack(ctx, id)
		if err != nil {
			return gitmodule.Repo{}, "", err
		}
		return gitmodule.Repo{Commit: g.Commit}, name, nil
	}
	return gitmodule.Repo{}, "", errors.New("unknown target")
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	kind, id := r.PathValue("kind"), r.PathValue("id")
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validate(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	repo, _, err := m.target(r.Context(), kind, id)
	if err != nil {
		platform.Error(w, 404, "Choose an existing Git repository, Resource Sync or Git Stack")
		return
	}
	if kind == "stack" && in.ReconcileMinutes > 0 && !in.AutoApply {
		platform.Error(w, 400, "Reconciliation deploys the Stack; turn on automatic deploys to use it")
		return
	}
	if kind == "repository" && in.AutoApply {
		platform.Error(w, 400, "Automatic apply is for Resource Syncs; repositories always run their configured sync or deploy")
		return
	}
	if kind == "repository" && repo.Commit != "" && (in.PollMinutes > 0) {
		platform.Error(w, 400, "This repository is pinned to a commit, so polling would never find changes; use reconciliation instead")
		return
	}
	windows, _ := json.Marshal(in.Windows)
	user := platform.CurrentUser(r)
	var tag interface{ RowsAffected() int64 }
	if in.Version == 0 {
		tag, err = m.DB.Exec(r.Context(), `INSERT INTO gitops_automations(id,target_kind,target_id,enabled,poll_minutes,reconcile_minutes,auto_apply,git_only,windows,timezone,owner_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(target_kind,target_id) DO NOTHING`,
			platform.ID(), kind, id, in.Enabled, in.PollMinutes, in.ReconcileMinutes, in.AutoApply, in.GitOnly, windows, in.Timezone, user.ID)
	} else {
		// Saving makes the current administrator the actor for automatic runs.
		tag, err = m.DB.Exec(r.Context(), `UPDATE gitops_automations SET enabled=$3,poll_minutes=$4,reconcile_minutes=$5,auto_apply=$6,git_only=$7,windows=$8,timezone=$9,owner_id=$10,version=version+1,attempted_commit='' WHERE target_kind=$1 AND target_id::text=$2 AND version=$11`,
			kind, id, in.Enabled, in.PollMinutes, in.ReconcileMinutes, in.AutoApply, in.GitOnly, windows, in.Timezone, user.ID, in.Version)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save GitOps automation")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "GitOps automation for this target already exists or changed since you opened it. Reload it before saving.")
		return
	}
	platform.Audit(m.DB, r, "gitops.automation.save", kind+":"+id, "success")
	out, err := m.all(r.Context(), `WHERE a.target_kind=$1 AND a.target_id::text=$2`, kind, id)
	if err != nil || len(out) == 0 {
		platform.Error(w, 500, "Could not load GitOps automation")
		return
	}
	platform.JSON(w, 200, out[0])
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM gitops_automations WHERE target_kind=$1 AND target_id::text=$2 AND version=$3`, r.PathValue("kind"), r.PathValue("id"), in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "GitOps automation is missing or changed since you opened it")
		return
	}
	platform.Audit(m.DB, r, "gitops.automation.delete", r.PathValue("kind")+":"+r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// runNow queues the automatic action immediately as the requesting
// administrator. Manual runs are not limited by change windows.
func (m *Module) runNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.all(r.Context(), `WHERE a.target_kind=$1 AND a.target_id::text=$2`, r.PathValue("kind"), r.PathValue("id"))
	if err != nil || len(out) == 0 {
		platform.Error(w, 404, "GitOps automation not found")
		return
	}
	a := out[0]
	j, err := m.enqueue(r.Context(), a, platform.CurrentUser(r), "Run requested by "+platform.CurrentUser(r).Username, "")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "gitops.automation.run", a.TargetKind+":"+a.TargetID, "success")
	jobs.Accepted(w, j, nil)
}

// prepare builds the target's automatic action: a repository's configured
// deploy (or sync), or a sync's plan or reconcile.
func (m *Module) prepare(ctx context.Context, a Automation, actor platform.User, commit string) (jobs.Prepared, error) {
	if a.TargetKind == "sync" {
		return m.Syncs.PrepareAutomation(ctx, a.TargetID, a.AutoApply, actor)
	}
	if a.TargetKind == "stack" {
		// A new commit deploys at that commit; reconciliation at the head.
		if commit != "" {
			return m.Git.Stacks.PreparePush(ctx, a.TargetID, commit, true)
		}
		return m.Git.Stacks.PrepareProcedure(ctx, a.TargetID, "deploy")
	}
	r, err := m.Git.Repository(ctx, a.TargetID)
	if err != nil {
		return jobs.Prepared{}, errors.New("Repository not found")
	}
	action := "sync"
	if r.ComposePath != "" && r.EnvironmentID != "" {
		action = "deploy"
	}
	return m.Git.PrepareProcedure(ctx, a.TargetID, action)
}

func (m *Module) enqueue(ctx context.Context, a Automation, actor platform.User, reason, commit string) (jobs.Job, error) {
	p, err := m.prepare(ctx, a, actor, commit)
	if err != nil {
		return jobs.Job{}, err
	}
	j, err := m.Jobs.Enqueue(ctx, actor, p.Kind, p.Resource, p.Label+" · automatic", p.Payload)
	if err != nil {
		return j, err
	}
	_, err = m.DB.Exec(ctx, `UPDATE gitops_automations SET last_run_at=$2,last_job_id=$3,pending=false,status='queued',message=$4,attempted_commit=CASE WHEN $5<>'' THEN $5 ELSE attempted_commit END WHERE id=$1`, a.ID, m.Now(), j.ID, reason, commit)
	return j, err
}

// Run evaluates automation every interval until ctx ends.
func (m *Module) Run(ctx context.Context, interval time.Duration) {
	if m.Manual {
		<-ctx.Done()
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.Tick(ctx)
		}
	}
}

// Tick evaluates every enabled automation once. A session advisory lock keeps
// several Core processes from evaluating the same automation twice.
func (m *Module) Tick(ctx context.Context) {
	// A tick never runs on forever, and its lock is on a connection of its
	// own: holding a pooled one while querying through the pool let a few
	// loops like this one take every connection and wait on each other.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	// A Manual caller waits for the lock: its tick must run.
	conn, err := platform.LockConn(ctx, m.DB, ":wmi.gitops.automation", m.Manual)
	if err != nil || conn == nil {
		return
	}
	defer func() {
		// Released before the connection closes: PostgreSQL releases a
		// closed session's locks only once its backend has exited, so
		// the next tick could find the lock still held and skip.
		done := context.WithoutCancel(ctx)
		_, _ = conn.Exec(done, `SELECT pg_advisory_unlock_all()`)
		conn.Close(done)
	}()
	// Automation outlives deleted targets only until the next tick.
	_, _ = m.DB.Exec(ctx, `DELETE FROM gitops_automations a WHERE (a.target_kind='repository' AND NOT EXISTS(SELECT 1 FROM git_repositories g WHERE g.id=a.target_id)) OR (a.target_kind='sync' AND NOT EXISTS(SELECT 1 FROM gitops_syncs s WHERE s.id=a.target_id)) OR (a.target_kind='stack' AND NOT EXISTS(SELECT 1 FROM stacks st WHERE st.id=a.target_id AND st.repository_id IS NOT NULL))`)
	list, err := m.all(ctx, `WHERE a.enabled`)
	if err != nil {
		return
	}
	for _, a := range list {
		if ctx.Err() != nil {
			return
		}
		m.evaluate(ctx, a)
	}
}

func (m *Module) status(ctx context.Context, id, status, message string) {
	_, _ = m.DB.Exec(ctx, `UPDATE gitops_automations SET status=$2,message=$3 WHERE id=$1`, id, status, message)
}

func due(last *time.Time, every int, now time.Time) bool {
	return every > 0 && (last == nil || now.Sub(*last) >= time.Duration(every)*time.Minute)
}

func (m *Module) evaluate(ctx context.Context, a Automation) {
	// Freeze windows that hold automatic changes hold automations too.
	ctx = platform.WithChangeOrigin(ctx, platform.OriginAutomation)
	now := m.Now()
	if a.LastJobState == "pending" || a.LastJobState == "running" {
		return
	}
	reason, commit := "", ""
	if a.Pending {
		reason = "A deferred change"
	}
	if due(a.LastCheckedAt, a.PollMinutes, now) {
		repositoryID, baseline := a.TargetID, ""
		if a.TargetKind == "sync" {
			s, err := m.Syncs.Get(ctx, a.TargetID)
			if err != nil {
				return
			}
			repositoryID, baseline = s.RepositoryID, s.PlanCommit
			if a.AutoApply {
				baseline = s.AppliedCommit
			}
		}
		var head string
		var err error
		switch a.TargetKind {
		case "stack":
			var g stacks.GitSource
			if g, _, err = m.gitStack(ctx, a.TargetID); err == nil {
				head, err = m.Git.StackHead(ctx, g)
				baseline, _, _ = m.Git.Stacks.GitCommits(ctx, a.TargetID)
			}
		default:
			var repo gitmodule.Repo
			repo, head, err = m.Git.Head(ctx, repositoryID)
			if a.TargetKind == "repository" {
				baseline = repo.LastCommit
			}
		}
		var attempted string
		_ = m.DB.QueryRow(ctx, `SELECT attempted_commit FROM gitops_automations WHERE id=$1`, a.ID).Scan(&attempted)
		_, _ = m.DB.Exec(ctx, `UPDATE gitops_automations SET last_checked_at=$2,head_commit=CASE WHEN $3<>'' THEN $3 ELSE head_commit END WHERE id=$1`, a.ID, now, head)
		if err != nil {
			m.status(ctx, a.ID, "error", "Could not read the branch head: "+err.Error())
			return
		}
		// A failed run for a commit is retried by reconciliation, not by every poll.
		if head != baseline && head != attempted && a.TargetKind == "stack" && !a.AutoApply {
			// Without automatic deploys a Git Stack only shows the update.
			m.status(ctx, a.ID, "available", "New commit "+head[:12]+" is available; deploy the Stack to apply it")
			return
		} else if head != baseline && head != attempted {
			reason, commit = "New commit "+head[:12], head
		} else if reason == "" && !due(a.LastRunAt, a.ReconcileMinutes, now) {
			m.status(ctx, a.ID, "current", "Up to date with "+head[:12])
		}
	}
	if reason == "" && due(a.LastRunAt, a.ReconcileMinutes, now) {
		reason = "Scheduled reconciliation"
	}
	if reason == "" {
		return
	}
	if !open(a.Windows, a.Timezone, now) {
		_, _ = m.DB.Exec(ctx, `UPDATE gitops_automations SET pending=true,status='waiting',message=$2 WHERE id=$1`, a.ID, reason+" is waiting for the next change window")
		return
	}
	var actor platform.User
	if m.DB.QueryRow(ctx, `SELECT u.id,u.username,u.role FROM gitops_automations a JOIN users u ON u.id=a.owner_id WHERE a.id=$1 AND u.role='admin' AND u.status='active'`, a.ID).Scan(&actor.ID, &actor.Username, &actor.Role) != nil {
		m.status(ctx, a.ID, "error", "The administrator who saved this automation is no longer active; save it again")
		return
	}
	if _, err := m.enqueue(ctx, a, actor, reason, commit); err != nil {
		if deferral, _, frozen := platform.FrozenChange(err); frozen {
			// A change freeze holds it like a closed change window; a
			// freeze that skips leaves it for the next commit or reconcile.
			pending := deferral != "skip"
			_, _ = m.DB.Exec(ctx, `UPDATE gitops_automations SET pending=$2,status='waiting',message=$3 WHERE id=$1`, a.ID, pending, err.Error())
			return
		}
		m.status(ctx, a.ID, "error", err.Error())
	}
}

// Defer holds an automatic webhook deployment outside the target's change
// windows. The automation applies the change when a window opens.
func (m *Module) Defer(ctx context.Context, action, repositoryID, targetID string) (string, error) {
	kind, id := "repository", repositoryID
	switch action {
	case "git.deploy":
	case "gitops.apply":
		kind, id = "sync", targetID
	default:
		return "", nil
	}
	out, err := m.all(ctx, `WHERE a.enabled AND a.target_kind=$1 AND a.target_id::text=$2`, kind, id)
	if err != nil || len(out) == 0 || open(out[0].Windows, out[0].Timezone, m.Now()) {
		return "", err
	}
	if _, err = m.DB.Exec(ctx, `UPDATE gitops_automations SET pending=true,status='waiting',message='A pushed change is waiting for the next change window' WHERE id=$1`, out[0].ID); err != nil {
		return "", err
	}
	return "Outside the change window; GitOps automation applies the branch head when the next window opens", nil
}

// Locked implements platform.Guard for Git-only automation.
func (m *Module) Locked(ctx context.Context, kind, key string) (string, error) {
	var name string
	err := m.DB.QueryRow(ctx, `SELECT s.name FROM gitops_resources r JOIN gitops_syncs s ON s.id=r.sync_id
 JOIN gitops_automations a ON a.target_kind='sync' AND a.target_id=r.sync_id AND a.enabled AND a.git_only
 WHERE r.kind=$1 AND r.key=$2`, kind, key).Scan(&name)
	if err == nil {
		return fmt.Sprintf("This %s is managed in Git by Resource Sync %s and is Git-only; change its definition in Git instead", kind, name), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if kind != "stack" && kind != "deployment" {
		return "", nil
	}
	if kind == "stack" {
		err = m.DB.QueryRow(ctx, `SELECT st.name FROM stacks st
 JOIN gitops_automations a ON a.target_kind='stack' AND a.target_id=st.id AND a.enabled AND a.git_only
 WHERE st.environment_id::text||'/'||st.name=$1`, key).Scan(&name)
		if err == nil {
			return fmt.Sprintf("Git Stack %s is Git-only; change it in Git instead", name), nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	// Repository deployments own their Compose project (and its containers).
	err = m.DB.QueryRow(ctx, `SELECT g.name FROM git_repositories g
 JOIN gitops_automations a ON a.target_kind='repository' AND a.target_id=g.id AND a.enabled AND a.git_only
 WHERE g.environment_id IS NOT NULL AND g.project<>'' AND g.environment_id::text||'/'||g.project=$1 AND $2='stack'`, key, kind).Scan(&name)
	if err == nil {
		return fmt.Sprintf("This Compose project is deployed from Git repository %s and is Git-only; change it in Git instead", name), nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return "", err
}

// StackOwner reports the Resource Sync or Git repository deployment that
// manages a Compose project, whether a Git-only automation locks it, and
// whether the saved definition differs from what the sync last applied.
func (m *Module) StackOwner(ctx context.Context, environmentID, project, definition string) (*stacks.Ownership, error) {
	o := stacks.Ownership{Kind: "sync"}
	var digest string
	var applied *time.Time
	err := m.DB.QueryRow(ctx, `SELECT s.id::text,s.name,g.name,g.url,g.branch,s.path,s.applied_commit,r.applied_at,r.digest,
 EXISTS(SELECT 1 FROM gitops_automations a WHERE a.target_kind='sync' AND a.target_id=s.id AND a.enabled AND a.git_only)
 FROM gitops_resources r JOIN gitops_syncs s ON s.id=r.sync_id JOIN git_repositories g ON g.id=s.repository_id
 WHERE r.kind='stack' AND r.key=$1`, environmentID+"/"+project).
		Scan(&o.ID, &o.Name, &o.Repository, &o.URL, &o.Branch, &o.Path, &o.AppliedCommit, &applied, &digest, &o.GitOnly)
	if err == nil {
		sum := sha256.Sum256([]byte(definition))
		o.AppliedAt, o.Drift = applied, digest != hex.EncodeToString(sum[:])
		return &o, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	o = stacks.Ownership{Kind: "repository"}
	err = m.DB.QueryRow(ctx, `SELECT g.id::text,g.name,g.name,g.url,g.branch,g.compose_path,
 EXISTS(SELECT 1 FROM gitops_automations a WHERE a.target_kind='repository' AND a.target_id=g.id AND a.enabled AND a.git_only)
 FROM git_repositories g WHERE g.environment_id::text=$1 AND g.project=$2`, environmentID, project).
		Scan(&o.ID, &o.Name, &o.Repository, &o.URL, &o.Branch, &o.Path, &o.GitOnly)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// gitStack returns a Git Stack's source and name.
func (m *Module) gitStack(ctx context.Context, id string) (stacks.GitSource, string, error) {
	s, err := m.Git.Stacks.WebhookTarget(ctx, id)
	if err != nil || s.Configuration.Source != "git" || s.Configuration.Git == nil {
		return stacks.GitSource{}, "", errors.New("Git Stack not found")
	}
	return *s.Configuration.Git, s.Name, nil
}
