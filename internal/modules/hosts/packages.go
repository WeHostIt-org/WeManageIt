package hosts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// PackageSettings bounds reviewed package updates: the maintenance
// windows they run in (required unless a run gives a reason), and how long
// a server may take to come back after a restart.
type PackageSettings struct {
	Windows       []maintenance.Window `json:"windows"`
	RequireWindow bool                 `json:"requireWindow"`
	RebootMinutes int                  `json:"rebootMinutes"`
	Version       int                  `json:"version"`
	// Open says whether a window is open now; NextWindow is when the next
	// one starts (or the open one started).
	Open       bool       `json:"open"`
	NextWindow *time.Time `json:"nextWindow"`
}

// PackagePlan is a reviewed package update of one server: packages from
// its latest check, with the exact commands, what happens about a restart
// and a Procedure that verifies the server afterwards. Runs need its
// digest, and a newer check makes it stale.
type PackagePlan struct {
	ID            string                        `json:"id"`
	EnvironmentID string                        `json:"environmentId"`
	Packages      []agentprotocol.PendingUpdate `json:"packages"`
	Family        string                        `json:"family"`
	Manager       string                        `json:"manager"`
	CheckedAt     time.Time                     `json:"checkedAt"`
	// Reboot is never, if-required (when the server says it needs one
	// after the upgrade) or always.
	Reboot      string       `json:"reboot"`
	ProcedureID string       `json:"procedureId"`
	Commands    []string     `json:"commands"`
	Digest      string       `json:"digest"`
	CreatedBy   string       `json:"createdBy"`
	CreatedAt   time.Time    `json:"createdAt"`
	Stale       bool         `json:"stale"`
	Runs        []PackageRun `json:"runs"`
}

// PackageRun is an execution of a plan, with what it found.
type PackageRun struct {
	ID           string          `json:"id"`
	PlanID       string          `json:"planId"`
	Status       string          `json:"status"`
	JobID        string          `json:"jobId"`
	RequestedBy  string          `json:"requestedBy"`
	Override     string          `json:"override"`
	ScheduledFor *time.Time      `json:"scheduledFor"`
	StartedAt    *time.Time      `json:"startedAt"`
	FinishedAt   *time.Time      `json:"finishedAt"`
	Evidence     PackageEvidence `json:"evidence"`
	Message      string          `json:"message"`
	CreatedAt    time.Time       `json:"createdAt"`
}

// PackageEvidence is what a run checked: the backup gate, the packages
// upgraded and still pending afterwards, the restart (boot times before
// and after) and the verifying Procedure.
type PackageEvidence struct {
	Gate                string     `json:"gate"`
	Upgraded            []string   `json:"upgraded"`
	Remaining           []string   `json:"remaining"`
	RebootRequired      bool       `json:"rebootRequired"`
	Rebooted            bool       `json:"rebooted"`
	BootBefore          *time.Time `json:"bootBefore"`
	BootAfter           *time.Time `json:"bootAfter"`
	RebootRequiredAfter bool       `json:"rebootRequiredAfter"`
	ProcedureJob        string     `json:"procedureJob"`
	ProcedureState      string     `json:"procedureState"`
	Verified            bool       `json:"verified"`
}

// PlanInput reviews packages of the latest check (all pending when empty).
type PlanInput struct {
	Packages    []string `json:"packages"`
	Reboot      string   `json:"reboot"`
	ProcedureID string   `json:"procedureId"`
}

// PackageRunInput starts a reviewed plan now or in the next window.
type PackageRunInput struct {
	Digest   string `json:"digest"`
	When     string `json:"when"`
	Override string `json:"override"`
}

const packageSchema = `CREATE TABLE IF NOT EXISTS host_package_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 windows jsonb NOT NULL DEFAULT '[]',require_window boolean NOT NULL DEFAULT false,reboot_minutes integer NOT NULL DEFAULT 15,version integer NOT NULL DEFAULT 1);
INSERT INTO host_package_settings DEFAULT VALUES ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS host_package_plans(id uuid PRIMARY KEY,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 packages jsonb NOT NULL,family text NOT NULL,manager text NOT NULL,checked_at timestamptz NOT NULL,reboot text NOT NULL CHECK(reboot IN ('never','if-required','always')),
 procedure_id text NOT NULL DEFAULT '',digest text NOT NULL,created_by text NOT NULL,created_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS host_package_runs(id uuid PRIMARY KEY,plan_id uuid NOT NULL REFERENCES host_package_plans(id) ON DELETE CASCADE,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 status text NOT NULL CHECK(status IN ('scheduled','queued','running','succeeded','failed','cancelled')),job_id uuid,
 requested_by text NOT NULL,requested_by_id uuid,override text NOT NULL DEFAULT '',scheduled_for timestamptz,started_at timestamptz,finished_at timestamptz,
 evidence jsonb NOT NULL DEFAULT '{}',message text NOT NULL DEFAULT '',created_at timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS host_package_runs_due ON host_package_runs(scheduled_for) WHERE status='scheduled';`

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) packageSettings(ctx context.Context) (PackageSettings, error) {
	var s PackageSettings
	err := m.DB.QueryRow(ctx, `SELECT windows,require_window,reboot_minutes,version FROM host_package_settings`).Scan(&s.Windows, &s.RequireWindow, &s.RebootMinutes, &s.Version)
	s.Open, s.NextWindow = maintenance.Open(s.Windows, m.now())
	return s, err
}

func (m *Module) getPackageSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.packageSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load package update settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) savePackageSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Windows       []maintenance.Window `json:"windows"`
		RequireWindow bool                 `json:"requireWindow"`
		RebootMinutes int                  `json:"rebootMinutes"`
		Version       int                  `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Windows == nil {
		in.Windows = []maintenance.Window{}
	}
	if err := maintenance.Validate(in.Windows); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.RebootMinutes < 2 || in.RebootMinutes > 120 {
		platform.Error(w, 400, "Allow 2 to 120 minutes for a restart")
		return
	}
	if in.RequireWindow && len(in.Windows) == 0 {
		platform.Error(w, 400, "Add a maintenance window to require one")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE host_package_settings SET windows=$1,require_window=$2,reboot_minutes=$3,version=version+1 WHERE version=$4`, in.Windows, in.RequireWindow, in.RebootMinutes, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save package update settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Settings changed; reload them")
		return
	}
	platform.Audit(m.DB, r, "host.packages.settings", "host-packages", "success")
	m.getPackageSettings(w, r)
}

// latestCheck is a server's last package update check.
func (m *Module) latestCheck(ctx context.Context, env string) (agentprotocol.OSUpdateCheck, time.Time, error) {
	var c agentprotocol.OSUpdateCheck
	var at time.Time
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT result,checked_at FROM host_update_checks WHERE environment_id::text=$1`, env).Scan(&raw, &at)
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	return c, at, err
}

func planDigest(p PackagePlan) string {
	b, _ := json.Marshal([]any{p.EnvironmentID, p.Packages, p.Family, p.CheckedAt.UTC().Format(time.RFC3339Nano), p.Reboot, p.ProcedureID})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// createPlan reviews packages of the latest check into a plan.
func (m *Module) createPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	env, _, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	if _, ok := agentID(env); !ok {
		platform.Error(w, 400, unavailable)
		return
	}
	if on, err := m.enabled(r.Context(), env.ID); err != nil || !on {
		platform.Error(w, 403, "Host management is disabled for this environment")
		return
	}
	if in.Reboot == "" {
		in.Reboot = "if-required"
	}
	if !slices.Contains([]string{"never", "if-required", "always"}, in.Reboot) {
		platform.Error(w, 400, "reboot must be never, if-required or always")
		return
	}
	if in.ProcedureID != "" {
		var exists bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM procedures WHERE id::text=$1)`, in.ProcedureID).Scan(&exists)
		if !exists {
			platform.Error(w, 400, "Procedure not found")
			return
		}
	}
	check, at, err := m.latestCheck(r.Context(), env.ID)
	if err != nil {
		platform.Error(w, 409, "Check the server's updates first")
		return
	}
	if check.Error != "" {
		platform.Error(w, 409, "The last check failed: "+check.Error)
		return
	}
	p := PackagePlan{ID: platform.ID(), EnvironmentID: env.ID, Family: check.Family, Manager: check.Manager, CheckedAt: at, Reboot: in.Reboot, ProcedureID: in.ProcedureID,
		CreatedBy: platform.CurrentUser(r).Username, CreatedAt: m.now(), Packages: []agentprotocol.PendingUpdate{}, Runs: []PackageRun{}}
	for _, u := range check.Updates {
		if len(in.Packages) == 0 || slices.Contains(in.Packages, u.Name) {
			p.Packages = append(p.Packages, u)
		}
	}
	if len(p.Packages) == 0 {
		platform.Error(w, 400, "No pending updates to plan")
		return
	}
	if len(in.Packages) > 0 && len(p.Packages) != len(slices.Compact(slices.Sorted(slices.Values(in.Packages)))) {
		platform.Error(w, 400, "Plan only packages the last check lists as pending")
		return
	}
	if len(p.Packages) > 500 {
		platform.Error(w, 400, "Plan at most 500 packages at a time")
		return
	}
	p.Commands = commands(p)
	if p.Commands == nil {
		platform.Error(w, 400, "Upgrading packages on "+firstNonEmpty(check.Distribution, "this system")+" is not supported")
		return
	}
	p.Digest = planDigest(p)
	packages, _ := json.Marshal(p.Packages)
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO host_package_plans(id,environment_id,packages,family,manager,checked_at,reboot,procedure_id,digest,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		p.ID, p.EnvironmentID, packages, p.Family, p.Manager, p.CheckedAt, p.Reboot, p.ProcedureID, p.Digest, p.CreatedBy, p.CreatedAt); err != nil {
		platform.Error(w, 500, "Could not save the plan")
		return
	}
	platform.Audit(m.DB, r, "host.packages.plan", p.ID, "success")
	platform.JSON(w, 200, p)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// commands are the exact commands the agent runs for a plan.
func commands(p PackagePlan) []string {
	names := make([]string, len(p.Packages))
	for i, u := range p.Packages {
		names[i] = u.Name
	}
	list, err := agentprotocol.UpgradeCommands(p.Family, names)
	if err != nil {
		return nil
	}
	out := make([]string, len(list))
	for i, args := range list {
		out[i] = strings.Join(args, " ")
	}
	if p.Family == agentprotocol.WindowsFamily {
		switch p.Reboot {
		case "always":
			out = append(out, "Restart Windows")
		case "if-required":
			out = append(out, "Restart Windows (when it asks for a restart)")
		}
		return out
	}
	if p.Reboot == "always" {
		out = append(out, "systemctl --no-block reboot")
	} else if p.Reboot == "if-required" {
		out = append(out, "systemctl --no-block reboot (when the server asks for a restart)")
	}
	return out
}

const planColumns = `id::text,environment_id::text,packages,family,manager,checked_at,reboot,procedure_id,digest,created_by,created_at`

func scanPlan(row pgx.Row) (PackagePlan, error) {
	var p PackagePlan
	err := row.Scan(&p.ID, &p.EnvironmentID, &p.Packages, &p.Family, &p.Manager, &p.CheckedAt, &p.Reboot, &p.ProcedureID, &p.Digest, &p.CreatedBy, &p.CreatedAt)
	p.Commands, p.Runs = commands(p), []PackageRun{}
	return p, err
}

const runColumns = `id::text,plan_id::text,status,COALESCE(job_id::text,''),requested_by,override,scheduled_for,started_at,finished_at,evidence,message,created_at`

func scanRun(row pgx.Row) (PackageRun, error) {
	var r PackageRun
	err := row.Scan(&r.ID, &r.PlanID, &r.Status, &r.JobID, &r.RequestedBy, &r.Override, &r.ScheduledFor, &r.StartedAt, &r.FinishedAt, &r.Evidence, &r.Message, &r.CreatedAt)
	return r, err
}

// plans lists a server's 10 latest plans with their runs.
func (m *Module) plans(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	_, latest, _ := m.latestCheck(ctx, r.PathValue("id"))
	rows, err := m.DB.Query(ctx, `SELECT `+planColumns+` FROM host_package_plans WHERE environment_id::text=$1 ORDER BY created_at DESC LIMIT 10`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load plans")
		return
	}
	out := []PackagePlan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			break
		}
		p.Stale = !p.CheckedAt.Equal(latest)
		out = append(out, p)
	}
	rows.Close()
	for i := range out {
		runs, err := m.DB.Query(ctx, `SELECT `+runColumns+` FROM host_package_runs WHERE plan_id::text=$1 ORDER BY created_at DESC`, out[i].ID)
		if err != nil {
			continue
		}
		for runs.Next() {
			if run, err := scanRun(runs); err == nil {
				out[i].Runs = append(out[i].Runs, run)
			}
		}
		runs.Close()
	}
	platform.JSON(w, 200, out)
}

// runPlan starts a reviewed plan now (inside a maintenance window, or with
// a reason when windows are required) or in the next window.
func (m *Module) runPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PackageRunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM host_package_plans WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if in.Digest != p.Digest {
		platform.Error(w, 409, "The plan is not the one reviewed; review it again")
		return
	}
	if _, latest, err := m.latestCheck(ctx, p.EnvironmentID); err != nil || !latest.Equal(p.CheckedAt) {
		platform.Error(w, 409, "A newer check replaced the one this plan reviewed; review a new plan")
		return
	}
	var active bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM host_package_runs WHERE environment_id::text=$1 AND status IN ('scheduled','queued','running'))`, p.EnvironmentID).Scan(&active)
	if active {
		platform.Error(w, 409, "A package update of this server is already scheduled or running")
		return
	}
	s, err := m.packageSettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load package update settings")
		return
	}
	if in.Override = strings.TrimSpace(in.Override); len(in.Override) > 500 {
		platform.Error(w, 400, "Keep the reason under 500 characters")
		return
	}
	u := platform.CurrentUser(r)
	id := platform.ID()
	switch in.When {
	case "window":
		if s.Open || s.NextWindow == nil {
			platform.Error(w, 400, "No upcoming maintenance window; run it now instead")
			return
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO host_package_runs(id,plan_id,environment_id,status,requested_by,requested_by_id,scheduled_for,created_at) VALUES($1,$2,$3,'scheduled',$4,$5,$6,$7)`,
			id, p.ID, p.EnvironmentID, u.Username, u.ID, s.NextWindow, m.now()); err != nil {
			platform.Error(w, 500, "Could not schedule the run")
			return
		}
		platform.Audit(m.DB, r, "host.packages.schedule", id, "success")
		platform.JSON(w, 200, map[string]any{"id": id, "scheduledFor": s.NextWindow})
	case "now", "":
		if s.RequireWindow && !s.Open && in.Override == "" {
			msg := "Package updates run in maintenance windows"
			if s.NextWindow != nil {
				msg += "; the next opens " + s.NextWindow.UTC().Format(time.RFC3339)
			}
			platform.Error(w, 409, msg+". Schedule it for the window or give a reason to run now")
			return
		}
		if s.Open {
			in.Override = ""
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO host_package_runs(id,plan_id,environment_id,status,requested_by,requested_by_id,override,created_at) VALUES($1,$2,$3,'queued',$4,$5,$6,$7)`,
			id, p.ID, p.EnvironmentID, u.Username, u.ID, in.Override, m.now()); err != nil {
			platform.Error(w, 500, "Could not start the run")
			return
		}
		j, err := m.enqueue(ctx, u, id, p.EnvironmentID)
		platform.Audit(m.DB, r, "host.packages.run", id, map[bool]string{true: "success", false: "failed"}[err == nil])
		jobs.Accepted(w, j, err)
	default:
		platform.Error(w, 400, "when must be now or window")
	}
}

// cancelRun cancels a scheduled run; a running one is cancelled from its
// execution.
func (m *Module) cancelRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE host_package_runs SET status='cancelled',finished_at=$2 WHERE id::text=$1 AND status='scheduled'`, r.PathValue("id"), m.now())
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Only scheduled runs can be cancelled here; cancel a running one from its execution")
		return
	}
	platform.Audit(m.DB, r, "host.packages.cancel", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

type packageJob struct {
	RunID string `json:"runId"`
}

func (m *Module) enqueue(ctx context.Context, u platform.User, run, env string) (jobs.Job, error) {
	var name string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, env).Scan(&name)
	j, err := m.Jobs.Enqueue(ctx, u, "host.packages", "host:"+env, "Package updates · "+name, packageJob{RunID: run})
	if deferral, until, frozen := platform.FrozenChange(err); frozen && deferral != "" {
		// A scheduled run during a change freeze waits for the first
		// window after the freeze, or is cancelled when the freeze skips.
		if deferral == "skip" {
			_, _ = m.DB.Exec(ctx, `UPDATE host_package_runs SET status='cancelled',finished_at=$2,message=$3 WHERE id::text=$1`, run, m.now(), err.Error())
			return j, err
		}
		next := m.now().Add(15 * time.Minute)
		if until != nil {
			next = *until
		}
		if s, serr := m.packageSettings(ctx); serr == nil {
			next = maintenance.NextStart(s.Windows, next)
		}
		_, _ = m.DB.Exec(ctx, `UPDATE host_package_runs SET scheduled_for=$2,message=$3 WHERE id::text=$1`, run, next, err.Error())
		return j, err
	}
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE host_package_runs SET status='failed',finished_at=$2,message=$3 WHERE id::text=$1`, run, m.now(), err.Error())
		return j, err
	}
	_, err = m.DB.Exec(ctx, `UPDATE host_package_runs SET status='queued',job_id=$2 WHERE id::text=$1 AND status IN ('scheduled','queued')`, run, j.ID)
	return j, err
}

// Run starts scheduled runs once their window opens, as the administrator
// who scheduled them.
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
	if m.Jobs == nil {
		return
	}
	ctx = platform.WithChangeOrigin(ctx, platform.OriginAutomation)
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.environment_id::text,COALESCE(u.id::text,''),COALESCE(u.username,''),COALESCE(u.role,'') FROM host_package_runs r
 LEFT JOIN users u ON u.id=r.requested_by_id AND u.status='active' AND u.role='admin' WHERE r.status='scheduled' AND r.scheduled_for<=$1`, m.now())
	if err != nil {
		return
	}
	type due struct {
		run, env string
		user     platform.User
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.run, &d.env, &d.user.ID, &d.user.Username, &d.user.Role) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		if d.user.ID == "" {
			_, _ = m.DB.Exec(ctx, `UPDATE host_package_runs SET status='cancelled',finished_at=$2,message='The administrator who scheduled it is no longer an active administrator' WHERE id::text=$1`, d.run, m.now())
			continue
		}
		_, _ = m.enqueue(ctx, d.user, d.run, d.env)
	}
}

// hostStatus reads a server's uptime and restart needs through its agent.
func (m *Module) hostStatus(ctx context.Context, agent string) (*hostinfo.Status, error) {
	if m.Environments.AgentHost == nil {
		return nil, errors.New("Agent transport unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := m.Environments.AgentHost(ctx, agent, "status", "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var s hostinfo.Status
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&s) != nil {
		return nil, errors.New("The server did not report its status")
	}
	return &s, nil
}

// runPackages runs a plan: the backup gate, the upgrade through the
// agent, a restart when the plan asks for one and the server comes back
// with a new boot time, then a new check and the verifying Procedure. It
// succeeds only when the upgraded packages are no longer pending, a
// restart that was needed happened and the Procedure succeeded.
func (m *Module) runPackages(ctx context.Context, raw json.RawMessage, out io.Writer) (err error) {
	var j packageJob
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid package update")
	}
	var planID, requesterID string
	if err = m.DB.QueryRow(ctx, `SELECT plan_id::text,COALESCE(requested_by_id::text,'') FROM host_package_runs WHERE id::text=$1`, j.RunID).Scan(&planID, &requesterID); err != nil {
		return errors.New("Run not found")
	}
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM host_package_plans WHERE id::text=$1`, planID))
	if err != nil {
		return errors.New("Plan not found")
	}
	ev := PackageEvidence{Upgraded: []string{}, Remaining: []string{}}
	tag, err := m.DB.Exec(ctx, `UPDATE host_package_runs SET status='running',started_at=$2,job_id=COALESCE(job_id,NULLIF($3,'')::uuid) WHERE id::text=$1 AND status IN ('scheduled','queued')`, j.RunID, m.now(), jobs.ExecutionID(ctx))
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("This package update is not waiting to start")
	}
	defer func() {
		status, message := "succeeded", "Upgraded and verified"
		if err != nil {
			status, message = "failed", err.Error()
		}
		if ctx.Err() != nil {
			status = "cancelled"
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE host_package_runs SET status=$2,finished_at=$3,evidence=$4,message=$5 WHERE id::text=$1`, j.RunID, status, m.now(), ev, message)
	}()
	env, _, err := m.Environments.Get(ctx, p.EnvironmentID)
	if err != nil {
		return errors.New("Environment unavailable")
	}
	agent, ok := agentID(env)
	if !ok {
		return errors.New(unavailable)
	}
	if on, _ := m.enabled(ctx, env.ID); !on {
		return errors.New("Host management is disabled for this environment")
	}
	if m.OSUpdate == nil || m.OSCheck == nil {
		return errors.New("Package updates are unavailable")
	}
	// The backup gate decides whether the server's data is backed up and
	// verified enough to change it.
	if m.BackupGate != nil {
		passed, blocked, message, gateErr := m.BackupGate(ctx, env.ID, "host", "")
		switch {
		case gateErr != nil:
			return errors.New("Backup gate: " + gateErr.Error())
		case blocked:
			ev.Gate = "blocked"
			return errors.New(message)
		case !passed:
			ev.Gate = "warned: " + message
			fmt.Fprintln(out, "Backup gate: "+message)
		default:
			ev.Gate = "passed"
		}
	}
	before, statusErr := m.hostStatus(ctx, agent)
	if statusErr == nil {
		ev.BootBefore = &before.BootTime
		fmt.Fprintf(out, "Running since %s.\n", before.BootTime.UTC().Format(time.RFC3339))
	} else if p.Reboot != "never" {
		return errors.New("Could not read the server's boot time to verify a restart: " + statusErr.Error())
	}
	names := make([]string, len(p.Packages))
	for i, u := range p.Packages {
		names[i] = u.Name
	}
	fmt.Fprintf(out, "Upgrading %d package(s): %s.\n", len(names), strings.Join(names, ", "))
	ask := names
	if p.Family == agentprotocol.WindowsFamily {
		// With the identity that was reviewed, so that no other one that
		// Microsoft published since is installed under the same number.
		ask = make([]string, len(p.Packages))
		for i, u := range p.Packages {
			ask[i] = u.Name + "~" + u.Available
			fmt.Fprintf(out, "%s: %s\n", u.Name, u.Title)
		}
	}
	if err = m.OSUpdate(ctx, agent, p.Family, ask, out); err != nil {
		return errors.New("The upgrade failed: " + err.Error())
	}
	ev.Upgraded = names
	after, err := m.check(ctx, env.ID, agent)
	if err != nil {
		return errors.New("The check after the upgrade failed: " + err.Error())
	}
	ev.RebootRequired = after.RebootRequired
	if p.Reboot == "always" || (p.Reboot == "if-required" && after.RebootRequired) {
		boot, err := m.restart(ctx, agent, before.BootTime, out)
		if err != nil {
			return err
		}
		ev.Rebooted, ev.BootAfter = true, &boot
		if after, err = m.checkAfterRestart(ctx, env.ID, agent, p.Family); err != nil {
			return errors.New("The check after the restart failed: " + err.Error())
		}
	} else if after.RebootRequired {
		fmt.Fprintln(out, "The server asks for a restart; this plan does not restart it.")
	}
	ev.RebootRequiredAfter = after.RebootRequired
	for _, u := range after.Updates {
		if p.Family == agentprotocol.WindowsFamily && !slices.Contains(ask, u.Name+"~"+u.Available) {
			continue
		}
		if slices.Contains(names, u.Name) {
			ev.Remaining = append(ev.Remaining, u.Name+" "+u.Available)
		}
	}
	if p.ProcedureID != "" {
		ev.ProcedureJob, ev.ProcedureState, err = m.runProcedure(ctx, p.ProcedureID, requesterID, out)
		if err != nil {
			return errors.New("The verifying Procedure " + firstNonEmpty(ev.ProcedureState, "failed") + ": " + err.Error())
		}
	}
	switch {
	case len(ev.Remaining) > 0:
		return errors.New("Still pending after the upgrade: " + strings.Join(ev.Remaining, ", "))
	case ev.Rebooted && after.RebootRequired:
		return errors.New("The server still asks for a restart after restarting")
	}
	ev.Verified = true
	fmt.Fprintln(out, "Verified: the packages are upgraded"+map[bool]string{true: ", the server restarted", false: ""}[ev.Rebooted]+map[bool]string{true: " and the Procedure succeeded", false: ""}[p.ProcedureID != ""]+".")
	return nil
}

// checkAfterRestart is check once a server is back. Windows can restart a
// second time to finish its updates, so it is asked again for a while.
func (m *Module) checkAfterRestart(ctx context.Context, env, agent, family string) (agentprotocol.OSUpdateCheck, error) {
	tries := 1
	if family == agentprotocol.WindowsFamily {
		tries = 10
	}
	poll := m.RebootPoll
	if poll == 0 {
		poll = time.Minute
	}
	for {
		c, err := m.check(ctx, env, agent)
		if tries--; err == nil || tries <= 0 {
			return c, err
		}
		select {
		case <-ctx.Done():
			return c, ctx.Err()
		case <-time.After(poll):
		}
	}
}

// check runs a package update check and keeps it as the server's latest.
func (m *Module) check(ctx context.Context, env, agent string) (agentprotocol.OSUpdateCheck, error) {
	c, err := m.OSCheck(ctx, agent)
	if err == nil && c.Error != "" {
		err = errors.New(c.Error)
	}
	if err != nil {
		return c, err
	}
	b, _ := json.Marshal(c)
	_, _ = m.DB.Exec(ctx, `INSERT INTO host_update_checks(environment_id,result,checked_at) VALUES($1,$2,$3)
 ON CONFLICT(environment_id) DO UPDATE SET result=EXCLUDED.result,checked_at=EXCLUDED.checked_at`, env, b, m.now())
	return c, nil
}

// restart restarts a server through its agent and waits, within the
// settings' restart wait, until it is back with a new boot time.
func (m *Module) restart(ctx context.Context, agent string, before time.Time, out io.Writer) (time.Time, error) {
	s, _ := m.packageSettings(ctx)
	fmt.Fprintln(out, "Restarting the server.")
	if m.Reboot == nil {
		return time.Time{}, errors.New("Restarts are unavailable")
	}
	// A server can go down before the agent's answer arrives; the new boot
	// time decides then.
	rebootCtx, cancel := context.WithTimeout(ctx, time.Minute)
	err := m.Reboot(rebootCtx, agent, out)
	cancel()
	switch {
	case err != nil && rebootCtx.Err() != nil && ctx.Err() == nil:
		fmt.Fprintln(out, "The agent did not confirm the restart; checking whether the server restarted.")
	case err != nil:
		return time.Time{}, errors.New("The restart failed: " + err.Error())
	}
	wait := time.Duration(s.RebootMinutes) * time.Minute
	var family string
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(result->>'family','') FROM host_update_checks WHERE environment_id::text=$1`, agent).Scan(&family)
	if family == agentprotocol.WindowsFamily {
		// It installs part of its updates on the way down and up.
		wait = max(wait, 60*time.Minute)
	}
	return m.waitForBoot(ctx, agent, before, agentprotocol.WorkstationRestartNotice+wait, out)
}

// Restart restarts a server through its agent and returns its boot times
// before and after, once it is back.
func (m *Module) Restart(ctx context.Context, agent string, out io.Writer) (time.Time, time.Time, error) {
	before, err := m.hostStatus(ctx, agent)
	if err != nil {
		return time.Time{}, time.Time{}, errors.New("Could not read the server's boot time to verify a restart: " + err.Error())
	}
	after, err := m.restart(ctx, agent, before.BootTime, out)
	return before.BootTime, after, err
}

// BootTime reads when a server started, through its agent.
func (m *Module) BootTime(ctx context.Context, agent string) (time.Time, error) {
	s, err := m.hostStatus(ctx, agent)
	if err != nil {
		return time.Time{}, err
	}
	return s.BootTime, nil
}

// waitForBoot waits until the server answers with a boot time after the
// one before the restart.
func (m *Module) waitForBoot(ctx context.Context, agent string, before time.Time, limit time.Duration, out io.Writer) (time.Time, error) {
	deadline := time.Now().Add(limit)
	poll := m.RebootPoll
	if poll == 0 {
		poll = 5 * time.Second
	}
	away := false
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		case <-time.After(poll):
		}
		s, err := m.hostStatus(ctx, agent)
		if err != nil {
			if !away {
				fmt.Fprintln(out, "The server is restarting.")
				away = true
			}
			continue
		}
		if s.BootTime.After(before.Add(30 * time.Second)) {
			fmt.Fprintf(out, "Back: running since %s.\n", s.BootTime.UTC().Format(time.RFC3339))
			return s.BootTime, nil
		}
	}
	return time.Time{}, fmt.Errorf("The server did not come back with a new boot time within %s", limit)
}

// runProcedure runs the verifying Procedure as the run's requester and
// waits for it.
func (m *Module) runProcedure(ctx context.Context, id, requester string, out io.Writer) (string, string, error) {
	if m.Procedure == nil {
		return "", "", errors.New("Procedures are unavailable")
	}
	p, err := m.Procedure(ctx, id)
	if err != nil {
		return "", "", err
	}
	var u platform.User
	if err = m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, requester).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		return "", "", errors.New("The run's requester is no longer active")
	}
	j, err := m.Jobs.Enqueue(ctx, u, p.Kind, p.Resource, p.Label, p.Payload)
	if err != nil {
		return "", "", err
	}
	fmt.Fprintf(out, "Verifying with %s [%s].\n", p.Label, j.ID)
	for {
		select {
		case <-ctx.Done():
			return j.ID, "cancelled", ctx.Err()
		case <-time.After(time.Second):
		}
		if j, err = m.Jobs.Get(ctx, j.ID); err != nil {
			return j.ID, "", err
		}
		switch j.State {
		case "succeeded":
			return j.ID, j.State, nil
		case "failed", "cancelled":
			return j.ID, j.State, errors.New("see its execution")
		}
	}
}
