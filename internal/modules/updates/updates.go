// Package updates watches the images containers run for newer digests in
// their registries. A scheduled check (on by default) records what changed,
// sends a notification and, where an administrator turned automatic updates
// on, redeploys containers and Compose stacks with the new images.
package updates

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// Containers and Images read an environment's engine.
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	Images     func(ctx context.Context, environmentID string) ([]Image, error)
	// RemoteDigest returns the digest a registry serves for a reference.
	RemoteDigest func(ctx context.Context, environmentID, image string) (string, error)
	// UpdateContainer and UpdateStack prepare redeploys with fresh images.
	UpdateContainer func(ctx context.Context, environmentID, name string) (jobs.Prepared, error)
	UpdateStack     func(ctx context.Context, id string, services []string) (jobs.Prepared, error)
	// Services lists the services a saved stack declares.
	Services func(ctx context.Context, stackID string) ([]string, error)
	// OnFound is told about newly found updates, once per new digest.
	OnFound func(context.Context, []Status)
	// BackupGate judges an update of a container or saved stack against
	// the backup gate: blocked updates wait, warned ones note why.
	BackupGate func(ctx context.Context, environmentID, kind, target string) (passed, blocked bool, message string, err error)
	// States inspects containers by name; TagImage and Redeploy (without
	// pulling) put previous images back when an update is not healthy.
	States   func(ctx context.Context, environmentID string, names []string) ([]ContainerState, error)
	TagImage func(ctx context.Context, environmentID, imageID, reference string) error
	Redeploy func(ctx context.Context, environmentID, kind, target string, services []string) (jobs.Prepared, error)
	// Now and Client are replaced in tests.
	Now    func() time.Time
	Client *http.Client
}

// Image is the part of a local image a check needs.
type Image struct {
	ID      string
	Digests []string
}

// Settings controls the scheduled check.
type Settings struct {
	Enabled         bool       `json:"enabled"`
	IntervalMinutes int        `json:"intervalMinutes"`
	Notify          bool       `json:"notify"`
	NextRun         time.Time  `json:"nextRun"`
	LastRun         *time.Time `json:"lastRun"`
	// HealthSeconds is how long updated containers must stay healthy
	// before an update is kept; otherwise it is rolled back. 0 turns the
	// health check off.
	HealthSeconds int `json:"healthSeconds"`
	Version       int `json:"version"`
}

// Status is the latest check of one image reference on one environment.
type Status struct {
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	Image         string `json:"image"`
	// State is current, available, local (built here, no registry digest) or error.
	State        string   `json:"state"`
	RemoteDigest string   `json:"remoteDigest"`
	Message      string   `json:"message"`
	Containers   []string `json:"containers"`
	Outdated     []string `json:"outdated"`
	// Targets are what can be redeployed: standalone containers and saved
	// stacks using the image. Containers of unsaved Compose projects have none.
	Targets        []Target   `json:"targets"`
	CheckedAt      time.Time  `json:"checkedAt"`
	AvailableSince *time.Time `json:"availableSince"`
	// Pinning says how firmly the reference names what runs, and why a
	// floating or untagged one is risky.
	Pinning Pinning `json:"pinning"`
}

// Target is a container (ID is its name) or a saved stack (ID is the stack's).
type Target struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Policy turns automatic updates on for a container or a saved stack.
type Policy struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	// Target is a container name or a saved stack ID.
	Target     string   `json:"target"`
	TargetName string   `json:"targetName"`
	Excluded   []string `json:"excluded"`
	// FullStack redeploys every service of a stack (but the excluded ones)
	// when any has a new image, instead of only those that do.
	FullStack bool   `json:"fullStack"`
	Owner     string `json:"owner"`
}

// Event records what a check found and did.
type Event struct {
	At            time.Time `json:"at"`
	EnvironmentID string    `json:"environmentId"`
	Environment   string    `json:"environment"`
	Kind          string    `json:"kind"`
	Target        string    `json:"target"`
	Image         string    `json:"image"`
	// Outcome is found, queued, blocked, skipped, updated, failed,
	// rolled-back, rollback-failed, decided, notified or notify-failed.
	Outcome string `json:"outcome"`
	Message string `json:"message"`
	JobID   string `json:"jobId"`
}

// Overview is everything the Image updates page shows.
type Overview struct {
	Settings Settings `json:"settings"`
	Images   []Status `json:"images"`
	// Risky counts images referenced by a floating tag or no tag.
	Risky    int      `json:"risky"`
	Policies []Policy `json:"policies"`
	Events   []Event  `json:"events"`
	// Decisions are pending data decisions, then the latest made.
	Decisions []Decision `json:"decisions"`
}

const schema = `CREATE TABLE image_update_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),enabled boolean NOT NULL DEFAULT true,
 interval_minutes integer NOT NULL DEFAULT 360,notify_url text NOT NULL DEFAULT '',next_run timestamptz NOT NULL DEFAULT now()+interval '5 minutes',
 last_run timestamptz,version integer NOT NULL DEFAULT 1,owner_id uuid REFERENCES users(id) ON DELETE SET NULL);
INSERT INTO image_update_settings DEFAULT VALUES;
CREATE TABLE image_update_status(environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,image text NOT NULL,state text NOT NULL,
 remote_digest text NOT NULL DEFAULT '',message text NOT NULL DEFAULT '',containers text[] NOT NULL DEFAULT '{}',outdated text[] NOT NULL DEFAULT '{}',targets jsonb NOT NULL DEFAULT '[]',
 checked_at timestamptz NOT NULL,available_since timestamptz,notified_digest text NOT NULL DEFAULT '',PRIMARY KEY(environment_id,image));
CREATE TABLE image_update_policies(id uuid PRIMARY KEY,kind text NOT NULL CHECK(kind IN ('container','stack')),
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,target text NOT NULL,excluded text[] NOT NULL DEFAULT '{}',
 owner_id uuid NOT NULL REFERENCES users(id),UNIQUE(kind,environment_id,target));
CREATE TABLE image_update_events(id bigserial PRIMARY KEY,at timestamptz NOT NULL DEFAULT now(),environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 kind text NOT NULL DEFAULT '',target text NOT NULL DEFAULT '',image text NOT NULL DEFAULT '',remote_digest text NOT NULL DEFAULT '',
 outcome text NOT NULL,message text NOT NULL DEFAULT '',job_id uuid);
CREATE INDEX image_update_events_at ON image_update_events(at DESC);`

// schema2 adds the health window and data decisions after rollbacks.
const schema2 = `ALTER TABLE image_update_settings ADD COLUMN health_seconds integer NOT NULL DEFAULT 60;
CREATE TABLE image_update_decisions(id uuid PRIMARY KEY,at timestamptz NOT NULL,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 kind text NOT NULL,target text NOT NULL,name text NOT NULL,job_id uuid,reason text NOT NULL,containers jsonb NOT NULL DEFAULT '[]',
 decision text NOT NULL DEFAULT '' CHECK(decision IN ('','keep','restore')),note text NOT NULL DEFAULT '',decided_at timestamptz,decided_by text NOT NULL DEFAULT '');
CREATE INDEX image_update_decisions_pending ON image_update_decisions(environment_id,kind,target) WHERE decision='';`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.updates.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='updates' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('updates',1);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='updates' AND version=2)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema2+`;INSERT INTO module_migrations VALUES('updates',2);`); err != nil {
			return nil, err
		}
	}
	// Version 3: a stack's policy may redeploy the whole stack, not only the
	// services with new images.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='updates' AND version=3)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, `ALTER TABLE image_update_policies ADD COLUMN full_stack boolean NOT NULL DEFAULT false;INSERT INTO module_migrations VALUES('updates',3);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Vault: vault, Jobs: queue}, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("updates.check", m.execute)
	m.Jobs.Handle("updates.apply", m.runGuarded)
	mux.HandleFunc("POST /api/image-updates/decisions/{id}", m.decide)
	mux.HandleFunc("GET /api/image-updates", m.overview)
	mux.HandleFunc("PUT /api/image-updates/settings", m.saveSettings)
	mux.HandleFunc("POST /api/image-updates/check", m.check)
	mux.HandleFunc("PUT /api/image-updates/policies", m.savePolicy)
	mux.HandleFunc("DELETE /api/image-updates/policies/{id}", m.deletePolicy)
	mux.HandleFunc("POST /api/image-updates/apply", m.apply)
}

// Run enqueues the scheduled check when it is due.
func (m *Module) Run(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		m.due(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Module) due(ctx context.Context) {
	// Claim the run by moving next_run first, so several Core replicas
	// enqueue it once.
	tag, err := m.DB.Exec(ctx, `UPDATE image_update_settings SET next_run=$1::timestamptz+make_interval(mins=>interval_minutes) WHERE enabled AND next_run<=$1`, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	// Executions run as an active administrator: the one who last saved the
	// settings, or the longest-standing one while nobody has. Automatic
	// redeploys still run as whoever turned them on.
	var actor platform.User
	err = m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM users u LEFT JOIN image_update_settings s ON s.owner_id=u.id
 WHERE u.role='admin' AND u.status='active' ORDER BY (s.owner_id IS NOT NULL) DESC,u.created_at,u.id LIMIT 1`).Scan(&actor.ID, &actor.Username, &actor.Role)
	if err != nil {
		m.event(ctx, "", "", "", "", "", "skipped", "The scheduled check needs an active administrator", "")
		return
	}
	p, err := jobs.Prepare("updates.check", "image-updates", "Scheduled image update check", Check{Apply: true, Scheduled: true})
	if err == nil {
		_, err = m.Jobs.Enqueue(ctx, actor, p.Kind, p.Resource, p.Label, p.Payload)
	}
	if err != nil {
		m.event(ctx, "", "", "", "", "", "failed", "Could not start the scheduled check: "+err.Error(), "")
	}
}

func (m *Module) settings(ctx context.Context) (Settings, string, error) {
	var s Settings
	var notify string
	err := m.DB.QueryRow(ctx, `SELECT enabled,interval_minutes,notify_url,next_run,last_run,version,health_seconds FROM image_update_settings`).Scan(&s.Enabled, &s.IntervalMinutes, &notify, &s.NextRun, &s.LastRun, &s.Version, &s.HealthSeconds)
	if err != nil {
		return s, "", err
	}
	s.Notify = notify != ""
	if notify != "" {
		notify, err = m.Vault.Open(notify)
	}
	return s, notify, err
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var out Overview
	var err error
	if out.Settings, _, err = m.settings(ctx); err != nil {
		platform.Error(w, 500, "Could not load image update settings")
		return
	}
	out.Images, out.Policies, out.Events = []Status{}, []Policy{}, []Event{}
	rows, err := m.DB.Query(ctx, `SELECT s.environment_id::text,e.name,s.image,s.state,s.remote_digest,s.message,s.containers,s.outdated,s.targets,s.checked_at,s.available_since
 FROM image_update_status s JOIN environments e ON e.id=s.environment_id ORDER BY (s.state='available') DESC,(s.state='error') DESC,e.name,s.image`)
	if err == nil {
		for rows.Next() {
			var s Status
			if err = rows.Scan(&s.EnvironmentID, &s.Environment, &s.Image, &s.State, &s.RemoteDigest, &s.Message, &s.Containers, &s.Outdated, &s.Targets, &s.CheckedAt, &s.AvailableSince); err != nil {
				break
			}
			s.Pinning = Pin(s.Image, s.RemoteDigest)
			if s.Pinning.Risk != "" {
				out.Risky++
			}
			out.Images = append(out.Images, s)
		}
		rows.Close()
	}
	if err == nil {
		rows, err = m.DB.Query(ctx, `SELECT p.id::text,p.kind,p.environment_id::text,e.name,p.target,COALESCE(s.name,p.target),p.excluded,p.full_stack,u.username
 FROM image_update_policies p JOIN environments e ON e.id=p.environment_id JOIN users u ON u.id=p.owner_id
 LEFT JOIN stacks s ON p.kind='stack' AND s.id::text=p.target ORDER BY e.name,p.kind,2`)
	}
	if err == nil {
		for rows.Next() {
			var p Policy
			if err = rows.Scan(&p.ID, &p.Kind, &p.EnvironmentID, &p.Environment, &p.Target, &p.TargetName, &p.Excluded, &p.FullStack, &p.Owner); err != nil {
				break
			}
			out.Policies = append(out.Policies, p)
		}
		rows.Close()
	}
	if err == nil {
		rows, err = m.DB.Query(ctx, `SELECT v.at,COALESCE(v.environment_id::text,''),COALESCE(e.name,''),v.kind,v.target,v.image,v.outcome,v.message,COALESCE(v.job_id::text,'')
 FROM image_update_events v LEFT JOIN environments e ON e.id=v.environment_id ORDER BY v.id DESC LIMIT 50`)
	}
	if err == nil {
		for rows.Next() {
			var e Event
			if err = rows.Scan(&e.At, &e.EnvironmentID, &e.Environment, &e.Kind, &e.Target, &e.Image, &e.Outcome, &e.Message, &e.JobID); err != nil {
				break
			}
			out.Events = append(out.Events, e)
		}
		rows.Close()
	}
	if err == nil {
		out.Decisions, err = m.decisions(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load image updates")
		return
	}
	platform.JSON(w, 200, out.scoped(platform.Reaching(r, "read")))
}

// scoped keeps what concerns the servers reach allows; events that name
// no server are about the check as a whole and stay.
func (o Overview) scoped(reach platform.Reach) Overview {
	if platform.Everything(reach) {
		return o
	}
	images := []Status{}
	o.Risky = 0
	for _, s := range o.Images {
		if reach("server", s.EnvironmentID) {
			images = append(images, s)
			if s.Pinning.Risk != "" {
				o.Risky++
			}
		}
	}
	policies := []Policy{}
	for _, p := range o.Policies {
		if reach("server", p.EnvironmentID) {
			policies = append(policies, p)
		}
	}
	events := []Event{}
	for _, e := range o.Events {
		if e.EnvironmentID == "" || reach("server", e.EnvironmentID) {
			events = append(events, e)
		}
	}
	decisions := []Decision{}
	for _, d := range o.Decisions {
		if reach("server", d.EnvironmentID) {
			decisions = append(decisions, d)
		}
	}
	o.Images, o.Policies, o.Events, o.Decisions = images, policies, events, decisions
	return o
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Enabled         bool   `json:"enabled"`
		IntervalMinutes int    `json:"intervalMinutes"`
		NotifyURL       string `json:"notifyUrl"`
		ClearNotify     bool   `json:"clearNotify"`
		HealthSeconds   *int   `json:"healthSeconds"`
		Version         int    `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.IntervalMinutes < 15 || in.IntervalMinutes > 10080 {
		platform.Error(w, 400, "Check every 15 minutes to 7 days")
		return
	}
	if in.HealthSeconds != nil && (*in.HealthSeconds < 0 || *in.HealthSeconds > 1800) {
		platform.Error(w, 400, "Watch health for 0 seconds to 30 minutes")
		return
	}
	notify := ""
	if in.NotifyURL = strings.TrimSpace(in.NotifyURL); in.NotifyURL != "" {
		u, err := url.Parse(in.NotifyURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(in.NotifyURL) > 2048 {
			platform.Error(w, 400, "The notification address must be an http or https URL")
			return
		}
		notify = m.Vault.Seal(in.NotifyURL)
	}
	// The next run moves to one interval from now, or stays sooner.
	var s Settings
	err := m.DB.QueryRow(r.Context(), `UPDATE image_update_settings SET enabled=$1,interval_minutes=$2,
 notify_url=CASE WHEN $3<>'' THEN $3 WHEN $4 THEN '' ELSE notify_url END,
 next_run=LEAST(next_run,now()+make_interval(mins=>$2)),version=version+1,owner_id=$6::uuid,health_seconds=COALESCE($7,health_seconds) WHERE version=$5
 RETURNING enabled,interval_minutes,notify_url<>'',next_run,last_run,version,health_seconds`, in.Enabled, in.IntervalMinutes, notify, in.ClearNotify, in.Version, platform.CurrentUser(r).ID, in.HealthSeconds).
		Scan(&s.Enabled, &s.IntervalMinutes, &s.Notify, &s.NextRun, &s.LastRun, &s.Version, &s.HealthSeconds)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "Settings changed; reload them")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	platform.Audit(m.DB, r, "image-updates.settings", "image-updates", "success")
	platform.JSON(w, 200, s)
}

// Check is a queued check: of some environments or all, applying automatic
// updates or only recording what changed.
type Check struct {
	EnvironmentIDs []string `json:"environmentIds,omitempty"`
	Apply          bool     `json:"apply"`
	Scheduled      bool     `json:"scheduled,omitempty"`
}

func (m *Module) check(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		EnvironmentID string `json:"environmentId"`
		Apply         bool   `json:"apply"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	c, resource, label := Check{Apply: in.Apply}, "image-updates", "Image update check"
	if in.EnvironmentID != "" {
		var name string
		if m.DB.QueryRow(r.Context(), `SELECT name FROM environments WHERE id::text=$1 AND kind<>'kubernetes'`, in.EnvironmentID).Scan(&name) != nil {
			platform.Error(w, 400, "Choose a Docker environment")
			return
		}
		c.EnvironmentIDs = []string{in.EnvironmentID}
		resource, label = "image-updates:"+in.EnvironmentID, "Image update check · "+name
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "updates.check", resource, label, c)
	jobs.Accepted(w, j, err)
}

// PrepareProcedure checks one environment and applies its automatic updates.
func (m *Module) PrepareProcedure(ctx context.Context, environmentID string) (jobs.Prepared, error) {
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1 AND kind<>'kubernetes'`, environmentID).Scan(&name) != nil {
		return jobs.Prepared{}, errors.New("Image update checks need a Docker environment")
	}
	return jobs.Prepare("updates.check", "image-updates:"+environmentID, "Image update check · "+name, Check{EnvironmentIDs: []string{environmentID}, Apply: true})
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Policy
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Excluded == nil {
		in.Excluded = []string{}
	}
	switch in.Kind {
	case "container":
		var ok bool
		if !containerName.MatchString(in.Target) || m.DB.QueryRow(r.Context(), `SELECT kind<>'kubernetes' FROM environments WHERE id::text=$1`, in.EnvironmentID).Scan(&ok) != nil || !ok {
			platform.Error(w, 400, "Choose a container on a Docker environment")
			return
		}
		in.Excluded = []string{}
	case "stack":
		var env string
		if m.DB.QueryRow(r.Context(), `SELECT environment_id::text FROM stacks WHERE id::text=$1`, in.Target).Scan(&env) != nil {
			platform.Error(w, 400, "Choose a saved Compose stack")
			return
		}
		in.EnvironmentID = env
		if len(in.Excluded) > 64 {
			platform.Error(w, 400, "Exclude at most 64 services")
			return
		}
		for _, s := range in.Excluded {
			if !serviceName.MatchString(s) {
				platform.Error(w, 400, "Invalid service name "+s)
				return
			}
		}
	default:
		platform.Error(w, 400, "kind must be container or stack")
		return
	}
	slices.Sort(in.Excluded)
	in.Excluded = slices.Compact(in.Excluded)
	var id string
	err := m.DB.QueryRow(r.Context(), `INSERT INTO image_update_policies(id,kind,environment_id,target,excluded,owner_id,full_stack) VALUES($1,$2,$3::uuid,$4,$5,$6,$7)
 ON CONFLICT(kind,environment_id,target) DO UPDATE SET excluded=$5,owner_id=$6,full_stack=$7 RETURNING id::text`, platform.ID(), in.Kind, in.EnvironmentID, in.Target, in.Excluded, platform.CurrentUser(r).ID, in.Kind == "stack" && in.FullStack).Scan(&id)
	if err != nil {
		platform.Error(w, 500, "Could not save the policy")
		return
	}
	platform.Audit(m.DB, r, "image-updates.policy", in.Kind+"/"+in.Target, "success")
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) deletePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM image_update_policies WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Policy not found")
		return
	}
	platform.Audit(m.DB, r, "image-updates.policy.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// apply redeploys one container or stack with fresh images now.
func (m *Module) apply(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Kind          string `json:"kind"`
		EnvironmentID string `json:"environmentId"`
		Target        string `json:"target"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	var p jobs.Prepared
	var err error
	g := guarded{Kind: in.Kind, EnvironmentID: in.EnvironmentID, Target: in.Target, Name: in.Target}
	switch in.Kind {
	case "container":
		p, err = m.UpdateContainer(r.Context(), in.EnvironmentID, in.Target)
	case "stack":
		if m.DB.QueryRow(r.Context(), `SELECT environment_id::text,name FROM stacks WHERE id::text=$1`, in.Target).Scan(&g.EnvironmentID, &g.Name) != nil {
			err = errors.New("Stack not found")
			break
		}
		var excluded []string
		_ = m.DB.QueryRow(r.Context(), `SELECT excluded FROM image_update_policies WHERE kind='stack' AND target=$1`, in.Target).Scan(&excluded)
		g.Services, err = m.stackServices(r.Context(), in.Target, excluded)
		if err == nil {
			p, err = m.UpdateStack(r.Context(), in.Target, g.Services)
		}
	default:
		err = errors.New("kind must be container or stack")
	}
	if err == nil {
		g.Update = p
		p, err = guard(g)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.pending(r.Context(), g.EnvironmentID, in.Kind, in.Target) {
		platform.Error(w, 409, "A rolled-back update left a data decision for "+g.Name+"; decide whether to keep or restore its data first")
		return
	}
	note := ""
	if m.BackupGate != nil {
		passed, blocked, message, err := m.BackupGate(r.Context(), in.EnvironmentID, in.Kind, in.Target)
		if err != nil {
			platform.Error(w, 400, "Backup gate: "+err.Error())
			return
		}
		if blocked {
			m.event(r.Context(), in.EnvironmentID, in.Kind, in.Target, "", "", "blocked", message, "")
			platform.Error(w, 409, message)
			return
		}
		if !passed {
			note = ". " + message
		}
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	if err == nil {
		m.event(r.Context(), in.EnvironmentID, in.Kind, in.Target, "", "", "queued", "Updated on request by "+platform.CurrentUser(r).Username+note, j.ID)
	}
	jobs.Accepted(w, j, err)
}

func (m *Module) event(ctx context.Context, env, kind, target, image, digest, outcome, message, job string) {
	_, _ = m.DB.Exec(ctx, `INSERT INTO image_update_events(at,environment_id,kind,target,image,remote_digest,outcome,message,job_id) VALUES($1,NULLIF($2,'')::uuid,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::uuid)`,
		m.now(), env, kind, target, image, digest, outcome, message, job)
}
