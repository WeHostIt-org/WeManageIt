// Package workers runs Action executions on worker processes that connect
// to Core over HTTPS: worker groups with tags, tokens, init and periodic
// scripts, dedicated workers and autoscaling.
package workers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/servicelogs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const schema = `
CREATE TABLE worker_groups(name text PRIMARY KEY,description text NOT NULL DEFAULT '',tags text[] NOT NULL,concurrency integer NOT NULL DEFAULT 2,
 dedicated text NOT NULL DEFAULT '',init_script text NOT NULL DEFAULT '',periodic_script text NOT NULL DEFAULT '',periodic_minutes integer NOT NULL DEFAULT 0,
 autoscale jsonb NOT NULL DEFAULT '{}',token text NOT NULL DEFAULT '',owner_id uuid REFERENCES users(id),version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX worker_groups_token ON worker_groups(token) WHERE token<>'';
CREATE TABLE workers(id uuid PRIMARY KEY,group_name text NOT NULL REFERENCES worker_groups(name) ON DELETE CASCADE,name text NOT NULL,hostname text NOT NULL DEFAULT '',
 os text NOT NULL DEFAULT '',arch text NOT NULL DEFAULT '',version text NOT NULL DEFAULT '',runtimes text[] NOT NULL DEFAULT '{}',running integer NOT NULL DEFAULT 0,
 started_at timestamptz NOT NULL DEFAULT now(),last_seen timestamptz NOT NULL DEFAULT now(),UNIQUE(group_name,name));
CREATE TABLE worker_events(id bigserial PRIMARY KEY,group_name text NOT NULL,at timestamptz NOT NULL DEFAULT now(),kind text NOT NULL,message text NOT NULL);
CREATE INDEX worker_events_group ON worker_events(group_name,id DESC);
INSERT INTO module_migrations VALUES('workers',1);`

// sec14WorkerSecrets adds each worker's own secret (its SHA-256 digest) and
// whether the worker has confirmed it by sending it back. A pending secret
// is issued at heartbeats; once confirmed it is required on every request.
const sec14WorkerSecrets = `ALTER TABLE workers ADD COLUMN IF NOT EXISTS secret_hash text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS secret_confirmed boolean NOT NULL DEFAULT false`

// liveness is how long a worker may go without a heartbeat, by default.
const liveness = 60 * time.Second

func (m *Module) live() time.Duration {
	if m.Liveness > 0 {
		return m.Liveness
	}
	return liveness
}

// Autoscale scales a group with an Action: when the number of workers the
// queue needs differs from the live ones, the Action runs with group,
// desired, current, pending and running, and starts or stops workers
// (with a cloud API, Docker or Kubernetes).
type Autoscale struct {
	Enabled bool   `json:"enabled"`
	Min     int    `json:"min"`
	Max     int    `json:"max"`
	Action  string `json:"actionId"`
	// CooldownSeconds waits between scaling runs (default 120).
	CooldownSeconds int `json:"cooldownSeconds,omitempty"`
}

// Group is a pool of workers: the tags they run, how many executions each
// runs at once, and what they run at start and periodically.
type Group struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Concurrency int      `json:"concurrency"`
	// Dedicated limits the group to one Action's runs (action:<id>), for
	// throughput.
	Dedicated       string    `json:"dedicated"`
	InitScript      string    `json:"initScript"`
	PeriodicScript  string    `json:"periodicScript"`
	PeriodicMinutes int       `json:"periodicMinutes"`
	Autoscale       Autoscale `json:"autoscale"`
	HasToken        bool      `json:"hasToken"`
	Version         int       `json:"version"`
	CreatedAt       time.Time `json:"createdAt"`
	Workers         []Worker  `json:"workers"`
	Pending         int       `json:"pending"`
	Running         int       `json:"running"`
}

// Worker is one worker process.
type Worker struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Hostname  string    `json:"hostname"`
	OS        string    `json:"os"`
	Arch      string    `json:"arch"`
	Version   string    `json:"version"`
	Runtimes  []string  `json:"runtimes"`
	Running   int       `json:"running"`
	StartedAt time.Time `json:"startedAt"`
	LastSeen  time.Time `json:"lastSeen"`
	Alive     bool      `json:"alive"`
}

// Event is something that happened to a group: autoscaling, scripts.
type Event struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Message string    `json:"message"`
}

type Module struct {
	DB      *pgxpool.Pool
	Vault   *platform.Vault
	Jobs    *jobs.Module
	Actions *actions.Module
	Logs    *servicelogs.Module
	// Liveness is how long a worker may go without a heartbeat (default 60
	// seconds).
	Liveness time.Duration
	// StartAction runs an Action with arguments as a user, for autoscaling.
	StartAction func(ctx context.Context, u platform.User, actionID string, args map[string]any) (string, error)
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, a *actions.Module, logs *servicelogs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.workers.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workers' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workers' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaQueue); err != nil {
			return nil, err
		}
	}
	// How each worker's last heartbeat reached Core (platform.RequestTransport).
	if _, err = tx.Exec(ctx, `ALTER TABLE workers ADD COLUMN IF NOT EXISTS transport text NOT NULL DEFAULT ''`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, sec14WorkerSecrets); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Jobs: queue, Actions: a, Logs: logs}, tx.Commit(ctx)
}

func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/worker-groups", m.list)
	private.HandleFunc("POST /api/worker-groups", m.save)
	private.HandleFunc("PUT /api/worker-groups/{name}", m.save)
	private.HandleFunc("DELETE /api/worker-groups/{name}", m.remove)
	private.HandleFunc("POST /api/worker-groups/{name}/token", m.token)
	private.HandleFunc("GET /api/worker-groups/{name}/events", m.events)
	private.HandleFunc("GET /api/queue", m.queue)
	private.HandleFunc("GET /api/queue/history", m.queueHistory)
	public.HandleFunc("POST /worker-api/heartbeat", m.authed(m.heartbeat))
	public.HandleFunc("POST /worker-api/claim", m.authed(m.claim))
	public.HandleFunc("POST /worker-api/jobs/{id}/output", m.authed(m.output))
	public.HandleFunc("POST /worker-api/jobs/{id}/finish", m.authed(m.finish))
	public.HandleFunc("POST /worker-api/logs", m.authed(m.logs))
}

const groupColumns = `name,description,tags,concurrency,dedicated,init_script,periodic_script,periodic_minutes,autoscale,token<>'',version,created_at`

func scanGroup(row pgx.Row) (Group, error) {
	var g Group
	var auto []byte
	err := row.Scan(&g.Name, &g.Description, &g.Tags, &g.Concurrency, &g.Dedicated, &g.InitScript, &g.PeriodicScript, &g.PeriodicMinutes, &auto, &g.HasToken, &g.Version, &g.CreatedAt)
	_ = json.Unmarshal(auto, &g.Autoscale)
	return g, err
}

func (m *Module) workersOf(ctx context.Context, group string) []Worker {
	rows, err := m.DB.Query(ctx, `SELECT id,name,hostname,os,arch,version,runtimes,running,started_at,last_seen,last_seen>now()-make_interval(secs=>$2) FROM workers WHERE group_name=$1 ORDER BY name`,
		group, m.live().Seconds())
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []Worker{}
	for rows.Next() {
		var w Worker
		if rows.Scan(&w.ID, &w.Name, &w.Hostname, &w.OS, &w.Arch, &w.Version, &w.Runtimes, &w.Running, &w.StartedAt, &w.LastSeen, &w.Alive) == nil {
			out = append(out, w)
		}
	}
	return out
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+groupColumns+` FROM worker_groups ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load worker groups")
		return
	}
	out := []Group{}
	for rows.Next() {
		if g, err := scanGroup(rows); err == nil {
			out = append(out, g)
		}
	}
	rows.Close()
	for i := range out {
		out[i].Workers = m.workersOf(r.Context(), out[i].Name)
		out[i].Pending, out[i].Running = m.Jobs.Pending(r.Context(), out[i].Tags)
	}
	platform.JSON(w, 200, out)
}

var (
	groupName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,48}[a-z0-9]$`)
	tagName   = regexp.MustCompile(`^[A-Za-z0-9._:-]{0,50}$`)
)

func (g *Group) validate() error {
	g.Description = strings.TrimSpace(g.Description)
	if g.Concurrency == 0 {
		g.Concurrency = 2
	}
	if g.Autoscale.CooldownSeconds == 0 {
		g.Autoscale.CooldownSeconds = 120
	}
	switch {
	case !groupName.MatchString(g.Name):
		return errors.New("Use a group name of lowercase letters, digits and dashes")
	case utf8.RuneCountInString(g.Description) > 500:
		return errors.New("Use a description of up to 500 characters")
	case len(g.Tags) == 0 || len(g.Tags) > 20:
		return errors.New("Give the group 1–20 tags; an empty tag runs untagged Actions")
	case g.Concurrency < 1 || g.Concurrency > 64:
		return errors.New("Each worker runs 1–64 executions at once")
	case g.Dedicated != "" && !strings.HasPrefix(g.Dedicated, "action:"):
		return errors.New("A dedicated group runs one Action: action:<id>")
	case g.Name == RunnerGroup && (g.InitScript != "" || g.PeriodicScript != ""):
		// Init and periodic scripts run outside the sandbox, as the worker's
		// own user; the bundled runner runs nothing unsandboxed.
		return errors.New("The bundled runner's group runs no init or periodic scripts: they would run outside its sandbox")
	case len(g.InitScript) > 64<<10 || len(g.PeriodicScript) > 64<<10:
		return errors.New("Scripts are up to 64 KiB")
	case g.PeriodicMinutes < 0 || g.PeriodicMinutes > 10080 || (g.PeriodicScript != "" && g.PeriodicMinutes == 0):
		return errors.New("Run the periodic script every 1–10080 minutes")
	case g.Autoscale.Enabled && (g.Autoscale.Min < 0 || g.Autoscale.Max < g.Autoscale.Min || g.Autoscale.Max > 1000 || g.Autoscale.Action == ""):
		return errors.New("Autoscaling needs 0 ≤ min ≤ max ≤ 1000 and the Action that scales")
	case g.Autoscale.CooldownSeconds < 30 || g.Autoscale.CooldownSeconds > 86400:
		return errors.New("Wait 30 seconds to a day between scaling runs")
	}
	slices.Sort(g.Tags)
	g.Tags = slices.Compact(g.Tags)
	for _, t := range g.Tags {
		if !tagName.MatchString(t) {
			return errors.New("Tags are letters, digits and . _ : -")
		}
	}
	return nil
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var g Group
	if !platform.Decode(w, r, &g) {
		return
	}
	existing := r.PathValue("name")
	if existing != "" {
		g.Name = existing
	}
	if err := g.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	auto, _ := json.Marshal(g.Autoscale)
	var err error
	if existing == "" {
		_, err = m.DB.Exec(r.Context(), `INSERT INTO worker_groups(name,description,tags,concurrency,dedicated,init_script,periodic_script,periodic_minutes,autoscale,owner_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, g.Name, g.Description, g.Tags, g.Concurrency, g.Dedicated, g.InitScript, g.PeriodicScript, g.PeriodicMinutes, auto, u.ID)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE worker_groups SET description=$2,tags=$3,concurrency=$4,dedicated=$5,init_script=$6,periodic_script=$7,periodic_minutes=$8,
 autoscale=$9,owner_id=$10,version=version+1 WHERE name=$1 AND version=$11`, g.Name, g.Description, g.Tags, g.Concurrency, g.Dedicated, g.InitScript, g.PeriodicScript, g.PeriodicMinutes, auto, u.ID, g.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The group changed since you opened it")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "A group with this name already exists")
		return
	}
	platform.Audit(m.DB, r, "worker_group.save", g.Name, "success")
	out, _ := scanGroup(m.DB.QueryRow(r.Context(), `SELECT `+groupColumns+` FROM worker_groups WHERE name=$1`, g.Name))
	out.Workers = m.workersOf(r.Context(), g.Name)
	platform.JSON(w, 200, out)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM worker_groups WHERE name=$1`, r.PathValue("name"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Group not found")
		return
	}
	platform.Audit(m.DB, r, "worker_group.delete", r.PathValue("name"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// token issues the group's worker token, replacing the previous one; it is
// shown once.
func (m *Module) token(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		platform.Error(w, 500, "Could not create a token")
		return
	}
	value := "wmw_" + hex.EncodeToString(b)
	tag, err := m.DB.Exec(r.Context(), `UPDATE worker_groups SET token=$2 WHERE name=$1`, r.PathValue("name"), digest(value))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Group not found")
		return
	}
	// A new group token also resets the workers' own secrets, so a worker
	// that lost its secret can register again with the new token.
	_, _ = m.DB.Exec(r.Context(), `UPDATE workers SET secret_hash='',secret_confirmed=false WHERE group_name=$1`, r.PathValue("name"))
	platform.Audit(m.DB, r, "worker_group.token", r.PathValue("name"), "success")
	platform.JSON(w, 200, map[string]string{"token": value})
}

func (m *Module) events(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,at,kind,message FROM worker_events WHERE group_name=$1 ORDER BY id DESC LIMIT 100`, r.PathValue("name"))
	if err != nil {
		platform.Error(w, 500, "Could not load events")
		return
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if rows.Scan(&e.ID, &e.At, &e.Kind, &e.Message) == nil {
			out = append(out, e)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) event(ctx context.Context, group, kind, message string) {
	_, _ = m.DB.Exec(ctx, `INSERT INTO worker_events(group_name,kind,message) VALUES($1,$2,$3)`, group, kind, message)
	_, _ = m.DB.Exec(ctx, `DELETE FROM worker_events WHERE group_name=$1 AND id NOT IN (SELECT id FROM worker_events WHERE group_name=$1 ORDER BY id DESC LIMIT 500)`, group)
}

// Run supervises workers until ctx ends: it fails executions of workers
// that stopped responding, asks overlong ones to stop, and autoscales.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	scaled := map[string]time.Time{}
	for {
		m.Supervise(ctx, scaled)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Supervise fails executions of workers that stopped responding, asks
// overlong ones to stop, and autoscales; scaled tracks the last scaling.
func (m *Module) Supervise(ctx context.Context, scaled map[string]time.Time) {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT j.worker_id::text FROM jobs j LEFT JOIN workers w ON w.id=j.worker_id
 WHERE j.state='running' AND j.remote AND (w.id IS NULL OR w.last_seen<now()-make_interval(secs=>$1))`, m.live().Seconds())
	if err == nil {
		var lost []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				lost = append(lost, id)
			}
		}
		rows.Close()
		if n := m.Jobs.FailLost(ctx, lost); n > 0 {
			slog.WarnContext(ctx, "Workers stopped responding; their remote executions failed", "executions", n)
		}
	}
	m.Jobs.Timeouts(ctx)
	// Workers gone for a day are forgotten.
	_, _ = m.DB.Exec(ctx, `DELETE FROM workers WHERE last_seen<now()-interval '1 day'`)
	rows, err = m.DB.Query(ctx, `SELECT `+groupColumns+`,COALESCE(owner_id::text,'') FROM worker_groups WHERE (autoscale->>'enabled')::boolean`)
	if err != nil {
		return
	}
	type auto struct {
		g     Group
		owner string
	}
	var list []auto
	for rows.Next() {
		var a auto
		var raw []byte
		if rows.Scan(&a.g.Name, &a.g.Description, &a.g.Tags, &a.g.Concurrency, &a.g.Dedicated, &a.g.InitScript, &a.g.PeriodicScript, &a.g.PeriodicMinutes, &raw, &a.g.HasToken, &a.g.Version, &a.g.CreatedAt, &a.owner) == nil {
			_ = json.Unmarshal(raw, &a.g.Autoscale)
			list = append(list, a)
		}
	}
	rows.Close()
	for _, a := range list {
		m.autoscale(ctx, a.g, a.owner, scaled)
	}
}

// autoscale runs the group's scaling Action when the workers the queue
// needs differ from the live ones.
func (m *Module) autoscale(ctx context.Context, g Group, owner string, scaled map[string]time.Time) {
	s := g.Autoscale
	if m.StartAction == nil || time.Since(scaled[g.Name]) < time.Duration(s.CooldownSeconds)*time.Second {
		return
	}
	pending, running := m.Jobs.Pending(ctx, g.Tags)
	live := 0
	for _, w := range m.workersOf(ctx, g.Name) {
		if w.Alive {
			live++
		}
	}
	desired := int(math.Ceil(float64(pending+running) / float64(g.Concurrency)))
	desired = max(s.Min, min(s.Max, desired))
	if desired == live {
		return
	}
	var u platform.User
	if m.DB.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id::text=$1 AND role='admin' AND status='active'`, owner).Scan(&u.ID, &u.Username, &u.Role) != nil {
		m.event(ctx, g.Name, "autoscale", "Whoever saved the group last can no longer run Actions; save it again")
		scaled[g.Name] = time.Now()
		return
	}
	scaled[g.Name] = time.Now()
	job, err := m.StartAction(ctx, u, s.Action, map[string]any{"group": g.Name, "desired": desired, "current": live, "pending": pending, "running": running})
	if err != nil {
		m.event(ctx, g.Name, "autoscale", "Could not start the scaling Action: "+err.Error())
		return
	}
	m.event(ctx, g.Name, "autoscale", fmt.Sprintf("Scaling from %d to %d workers (%d pending, %d running): execution %s", live, desired, pending, running, job))
}

// authed checks a worker's token.
func (m *Module) authed(h func(http.ResponseWriter, *http.Request, Group)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !strings.HasPrefix(token, "wmw_") {
			platform.Error(w, 401, "Send the worker group's token")
			return
		}
		g, err := scanGroup(m.DB.QueryRow(r.Context(), `SELECT `+groupColumns+` FROM worker_groups WHERE token=$1`, digest(token)))
		if err != nil {
			platform.Error(w, 401, "Unknown worker token")
			return
		}
		h(w, r, g)
	}
}

// Hello is a worker's heartbeat.
type Hello struct {
	Name     string   `json:"name"`
	Hostname string   `json:"hostname"`
	OS       string   `json:"os"`
	Arch     string   `json:"arch"`
	Version  string   `json:"version"`
	Runtimes []string `json:"runtimes"`
	Running  int      `json:"running"`
}

// Config is what a worker learns from its heartbeat.
type Config struct {
	WorkerID        string   `json:"workerId"`
	Group           string   `json:"group"`
	Tags            []string `json:"tags"`
	Concurrency     int      `json:"concurrency"`
	Dedicated       string   `json:"dedicated,omitempty"`
	InitScript      string   `json:"initScript,omitempty"`
	PeriodicScript  string   `json:"periodicScript,omitempty"`
	PeriodicMinutes int      `json:"periodicMinutes,omitempty"`
	Paused          bool     `json:"paused"`
	// WorkerSecret is this worker's own secret, sent once when Core issues
	// it; the worker keeps it and sends it in SecretHeader on every request.
	WorkerSecret string `json:"workerSecret,omitempty"`
}

// SecretHeader carries a worker's own secret, next to the group token.
const SecretHeader = "X-Worker-Secret"

// newWorkerSecret returns a new per-worker secret and the digest Core keeps.
func newWorkerSecret() (secret, hash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	secret = "wms_" + hex.EncodeToString(b)
	return secret, digest(secret), nil
}

// secretMatches reports whether a presented secret matches the kept digest;
// an empty digest (no secret issued yet) matches nothing.
func secretMatches(hash, presented string) bool {
	if hash == "" || presented == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hash), []byte(digest(presented))) == 1
}

// secretStep is what a heartbeat does with the worker's secret.
type secretStep int

const (
	// secretKeep: the worker sent its confirmed secret.
	secretKeep secretStep = iota
	// secretConfirm: the worker sent its pending secret, which is now required.
	secretConfirm
	// secretIssue: the worker has no confirmed secret and did not send its
	// pending one, so it gets a fresh pending secret.
	secretIssue
	// secretRefuse: the worker's secret is confirmed and was not sent.
	secretRefuse
)

// heartbeatSecret decides a heartbeat's step from the kept digest, whether
// it is confirmed, and the secret the request presented.
func heartbeatSecret(hash string, confirmed bool, presented string) secretStep {
	match := secretMatches(hash, presented)
	switch {
	case confirmed && hash != "" && match:
		return secretKeep
	case confirmed && hash != "":
		return secretRefuse
	case match:
		return secretConfirm
	}
	return secretIssue
}

// requestSecret decides whether a non-heartbeat request may act for a
// worker: a confirmed secret is required; a pending one is not yet, but a
// request that sends it confirms it.
func requestSecret(hash string, confirmed bool, presented string) (allowed, confirm bool) {
	match := secretMatches(hash, presented)
	if confirmed && hash != "" {
		return match, false
	}
	return true, match
}

var workerName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

func (m *Module) heartbeat(w http.ResponseWriter, r *http.Request, g Group) {
	var in Hello
	if !platform.Decode(w, r, &in) {
		return
	}
	if !workerName.MatchString(in.Name) {
		platform.Error(w, 400, "Name the worker with letters, digits and . _ -")
		return
	}
	if in.Runtimes == nil {
		in.Runtimes = []string{}
	}
	// Each worker gets its own secret, in two stages: a heartbeat without
	// the pending secret gets a fresh pending one, and the first request
	// that sends it back confirms it. From then on the group token alone
	// cannot take over the worker's name or executions; workers that never
	// send a secret (older ones) keep working unprotected.
	var kept string
	var confirmed bool
	err := m.DB.QueryRow(r.Context(), `SELECT secret_hash,secret_confirmed FROM workers WHERE group_name=$1 AND name=$2`, g.Name, in.Name).Scan(&kept, &confirmed)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 500, "Could not record the worker")
		return
	}
	hash, nowConfirmed, issued := kept, confirmed, ""
	switch heartbeatSecret(kept, confirmed, r.Header.Get(SecretHeader)) {
	case secretRefuse:
		platform.Error(w, 401, "A worker with this name is already registered with its own secret; give this worker another name, or issue a new group token to reset the workers' secrets")
		return
	case secretConfirm:
		nowConfirmed = true
	case secretIssue:
		if issued, hash, err = newWorkerSecret(); err != nil {
			platform.Error(w, 500, "Could not create the worker's secret")
			return
		}
		nowConfirmed = false
	}
	var id string
	// The update applies only while the secret is still the one checked
	// above, so concurrent heartbeats for one name cannot both change it.
	err = m.DB.QueryRow(r.Context(), `INSERT INTO workers(id,group_name,name,hostname,os,arch,version,runtimes,running,transport,secret_hash,secret_confirmed) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$11,$13,$14)
 ON CONFLICT (group_name,name) DO UPDATE SET hostname=EXCLUDED.hostname,os=EXCLUDED.os,arch=EXCLUDED.arch,version=EXCLUDED.version,runtimes=EXCLUDED.runtimes,
 running=EXCLUDED.running,transport=EXCLUDED.transport,secret_hash=EXCLUDED.secret_hash,secret_confirmed=EXCLUDED.secret_confirmed,last_seen=now(),
 started_at=CASE WHEN workers.last_seen<now()-make_interval(secs=>$10) THEN now() ELSE workers.started_at END
 WHERE workers.secret_hash=$12 AND (workers.secret_confirmed=$15 OR $14) RETURNING id`,
		platform.ID(), g.Name, in.Name, short(in.Hostname, 200), short(in.OS, 50), short(in.Arch, 50), short(in.Version, 50), in.Runtimes, in.Running, m.live().Seconds(), platform.RequestTransport(r),
		kept, hash, nowConfirmed, confirmed).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The worker registered concurrently; retry")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not record the worker")
		return
	}
	config, _ := m.Jobs.Configuration(r.Context())
	if g.Name == RunnerGroup {
		// Never sent to the bundled runner, whatever the row holds.
		g.InitScript, g.PeriodicScript, g.PeriodicMinutes = "", "", 0
	}
	platform.JSON(w, 200, Config{WorkerID: id, Group: g.Name, Tags: g.Tags, Concurrency: g.Concurrency, Dedicated: g.Dedicated, InitScript: g.InitScript,
		PeriodicScript: g.PeriodicScript, PeriodicMinutes: g.PeriodicMinutes, Paused: config.Paused, WorkerSecret: issued})
}

func short(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ClaimInput identifies the worker asking for work.
type ClaimInput struct {
	WorkerID string `json:"workerId"`
}

// Assignment is an execution a worker runs.
type Assignment struct {
	JobID   string          `json:"jobId"`
	Package actions.Package `json:"package"`
}

// workerOf checks that the request comes from the group's worker id with
// that worker's own secret, and records that it was seen.
func (m *Module) workerOf(r *http.Request, g Group, id string) bool {
	_, ok := m.workerName(r, g, id)
	if ok {
		_, _ = m.DB.Exec(r.Context(), `UPDATE workers SET last_seen=now() WHERE id::text=$1 AND group_name=$2`, id, g.Name)
	}
	return ok
}

// workerName returns the name of the group's worker id when the request may
// act for it: with the worker's confirmed secret, or with any while its
// secret is still pending. Sending the pending secret confirms it.
func (m *Module) workerName(r *http.Request, g Group, id string) (string, bool) {
	var name, hash string
	var confirmed bool
	if m.DB.QueryRow(r.Context(), `SELECT name,secret_hash,secret_confirmed FROM workers WHERE id::text=$1 AND group_name=$2`, id, g.Name).Scan(&name, &hash, &confirmed) != nil {
		return "", false
	}
	allowed, confirm := requestSecret(hash, confirmed, r.Header.Get(SecretHeader))
	if confirm {
		_, _ = m.DB.Exec(r.Context(), `UPDATE workers SET secret_confirmed=true WHERE id::text=$1 AND group_name=$2 AND secret_hash=$3`, id, g.Name, hash)
	}
	return name, allowed
}

func (m *Module) claim(w http.ResponseWriter, r *http.Request, g Group) {
	var in ClaimInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.workerOf(r, g, in.WorkerID) {
		platform.Error(w, 409, "Send a heartbeat first")
		return
	}
	c, ok, err := m.Jobs.ClaimRemote(r.Context(), in.WorkerID, g.Tags, g.Dedicated, g.Concurrency)
	if err != nil {
		platform.Error(w, 503, "Could not claim work")
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// The package (and the run token in it) is made as the execution's
	// tenant, not the worker's request's.
	pkg, err := m.Actions.RemotePackage(tenant.With(r.Context(), c.Tenant), c.Payload, c.ID)
	if err != nil {
		_ = m.Jobs.FinishRemote(r.Context(), c.ID, in.WorkerID, "failed", "Execution started.\n"+err.Error(), nil)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	platform.JSON(w, 200, Assignment{JobID: c.ID, Package: pkg})
}

// OutputInput is a running execution's output so far.
type OutputInput struct {
	WorkerID string `json:"workerId"`
	Output   string `json:"output"`
}

func (m *Module) output(w http.ResponseWriter, r *http.Request, g Group) {
	var in OutputInput
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request body")
		return
	}
	if !m.workerOf(r, g, in.WorkerID) {
		platform.Error(w, 409, "Unknown worker")
		return
	}
	cancel, err := m.Jobs.OutputRemote(r.Context(), r.PathValue("id"), in.WorkerID, in.Output)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"cancel": cancel})
}

// FinishInput ends an execution: whether it succeeded, its output, the
// result and workflow files it left, and its peak memory.
type FinishInput struct {
	WorkerID   string          `json:"workerId"`
	Succeeded  bool            `json:"succeeded"`
	Output     string          `json:"output"`
	Result     json.RawMessage `json:"result,omitempty"`
	Workflow   json.RawMessage `json:"workflow,omitempty"`
	PeakMemory int64           `json:"peakMemory,omitempty"`
}

func (m *Module) finish(w http.ResponseWriter, r *http.Request, g Group) {
	var in FinishInput
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request body")
		return
	}
	if !m.workerOf(r, g, in.WorkerID) {
		platform.Error(w, 409, "Unknown worker")
		return
	}
	id := r.PathValue("id")
	var sealed string
	if m.DB.QueryRow(r.Context(), `SELECT payload FROM jobs WHERE id::text=$1 AND state='running' AND remote AND worker_id::text=$2`, id, in.WorkerID).Scan(&sealed) != nil {
		platform.Error(w, 409, "This execution is not running on this worker")
		return
	}
	raw, _ := m.Vault.Open(sealed)
	var notes strings.Builder
	m.Actions.RemoteFinish(r.Context(), []byte(raw), id, in.Result, in.Workflow, &notes)
	state := "failed"
	if in.Succeeded {
		state = "succeeded"
	}
	var peak *int64
	if in.PeakMemory > 0 {
		peak = &in.PeakMemory
	}
	if err := m.Jobs.FinishRemote(r.Context(), id, in.WorkerID, state, in.Output+notes.String(), peak); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// LogsInput are a worker's log lines.
type LogsInput struct {
	WorkerID string             `json:"workerId"`
	Lines    []servicelogs.Line `json:"lines"`
	// Kind marks script output (init, periodic) for the group's events.
	Kind string `json:"kind,omitempty"`
}

func (m *Module) logs(w http.ResponseWriter, r *http.Request, g Group) {
	var in LogsInput
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Lines) > 5000 {
		platform.Error(w, 400, "Send up to 5000 lines")
		return
	}
	name, ok := m.workerName(r, g, in.WorkerID)
	if !ok {
		platform.Error(w, 409, "Unknown worker")
		return
	}
	source := "worker:" + g.Name + "/" + name
	for i := range in.Lines {
		in.Lines[i].Source = source
		in.Lines[i].ID = 0
	}
	if m.Logs != nil {
		m.Logs.Add(in.Lines...)
	}
	if in.Kind != "" && len(in.Lines) > 0 {
		last := in.Lines[len(in.Lines)-1].Message
		m.event(r.Context(), g.Name, in.Kind, name+": "+short(last, 500))
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
