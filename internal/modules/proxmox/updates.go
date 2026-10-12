package proxmox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// UpdateSettings are the rules for guest updates: whether another
// administrator must approve a plan, the maintenance windows runs need
// (unless given a reason), how long a guest must take to pass its health
// checks and to come back from a restart.
type UpdateSettings struct {
	SecondApprover bool                 `json:"secondApprover"`
	Windows        []maintenance.Window `json:"windows"`
	RequireWindow  bool                 `json:"requireWindow"`
	HealthSeconds  int                  `json:"healthSeconds"`
	RebootMinutes  int                  `json:"rebootMinutes"`
	Version        int                  `json:"version"`
	Open           bool                 `json:"open"`
	NextWindow     *time.Time           `json:"nextWindow"`
}

// UpdatePlan is a reviewed update of one guest. Method guest-agent runs
// the package manager through the QEMU guest agent (virtual machines);
// agent upgrades through the WeManageIt agent in the guest
// (EnvironmentID), for virtual machines and LXC containers. A Proxmox
// snapshot is taken first; Rollback returns to it when the update or its
// health checks fail.
type UpdatePlan struct {
	ID            string `json:"id"`
	IntegrationID string `json:"integrationId"`
	Node          string `json:"node"`
	VMID          int    `json:"vmid"`
	Type          string `json:"type"`
	Guest         string `json:"guest"`
	Method        string `json:"method"`
	EnvironmentID string `json:"environmentId"`
	Family        string `json:"family"`
	// Reboot is never, if-required or always.
	Reboot    string    `json:"reboot"`
	HealthURL string    `json:"healthUrl"`
	Rollback  bool      `json:"rollback"`
	Commands  []string  `json:"commands"`
	Digest    string    `json:"digest"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	// Approval is pending, approved or rejected.
	Approval   string      `json:"approval"`
	ApprovedBy string      `json:"approvedBy"`
	ApprovedAt *time.Time  `json:"approvedAt"`
	Note       string      `json:"note"`
	Runs       []UpdateRun `json:"runs"`
}

// UpdateRun is an execution of an approved plan and its recovery report.
type UpdateRun struct {
	ID          string       `json:"id"`
	PlanID      string       `json:"planId"`
	Status      string       `json:"status"`
	JobID       string       `json:"jobId"`
	RequestedBy string       `json:"requestedBy"`
	Override    string       `json:"override"`
	StartedAt   *time.Time   `json:"startedAt"`
	FinishedAt  *time.Time   `json:"finishedAt"`
	Report      UpdateReport `json:"report"`
	CreatedAt   time.Time    `json:"createdAt"`
}

// UpdateReport is what a run did and found: the approval and backup gate,
// the snapshot it can return to, the upgrade, a restart, each health
// check, and a rollback with whether the guest recovered.
type UpdateReport struct {
	Approval   string   `json:"approval"`
	Gate       string   `json:"gate"`
	Snapshot   string   `json:"snapshot"`
	Upgraded   bool     `json:"upgraded"`
	Output     string   `json:"output"`
	Rebooted   bool     `json:"rebooted"`
	Health     []string `json:"health"`
	Healthy    bool     `json:"healthy"`
	RolledBack bool     `json:"rolledBack"`
	Recovered  bool     `json:"recovered"`
	Message    string   `json:"message"`
	Seconds    int      `json:"seconds"`
}

// UpdatePlanInput plans an update of a discovered guest.
type UpdatePlanInput struct {
	VMID          int    `json:"vmid"`
	Method        string `json:"method"`
	EnvironmentID string `json:"environmentId"`
	Reboot        string `json:"reboot"`
	HealthURL     string `json:"healthUrl"`
	Rollback      *bool  `json:"rollback"`
}

// UpdateDecision approves or rejects a plan.
type UpdateDecision struct {
	Approve bool   `json:"approve"`
	Note    string `json:"note"`
}

// UpdateRunInput runs an approved plan; Override is the reason to run it
// outside required windows.
type UpdateRunInput struct {
	Digest   string `json:"digest"`
	Override string `json:"override"`
}

const updateSchema = `CREATE TABLE IF NOT EXISTS proxmox_update_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),second_approver boolean NOT NULL DEFAULT true,
 windows jsonb NOT NULL DEFAULT '[]',require_window boolean NOT NULL DEFAULT false,health_seconds integer NOT NULL DEFAULT 120,reboot_minutes integer NOT NULL DEFAULT 10,version integer NOT NULL DEFAULT 1);
INSERT INTO proxmox_update_settings DEFAULT VALUES ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS proxmox_update_plans(id uuid PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 node text NOT NULL,vmid integer NOT NULL,type text NOT NULL,guest text NOT NULL,method text NOT NULL,environment_id text NOT NULL DEFAULT '',family text NOT NULL DEFAULT '',
 reboot text NOT NULL,health_url text NOT NULL DEFAULT '',rollback boolean NOT NULL,digest text NOT NULL,created_by text NOT NULL,created_at timestamptz NOT NULL,
 approval text NOT NULL DEFAULT 'pending' CHECK(approval IN ('pending','approved','rejected')),approved_by text NOT NULL DEFAULT '',approved_at timestamptz,note text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS proxmox_update_runs(id uuid PRIMARY KEY,plan_id uuid NOT NULL REFERENCES proxmox_update_plans(id) ON DELETE CASCADE,
 status text NOT NULL CHECK(status IN ('queued','running','succeeded','failed','rolled-back','cancelled')),job_id uuid,requested_by text NOT NULL,requested_by_id uuid,
 override text NOT NULL DEFAULT '',started_at timestamptz,finished_at timestamptz,report jsonb NOT NULL DEFAULT '{}',created_at timestamptz NOT NULL);`

// packageFamily maps an os-release ID to the agent's package families.
func packageFamily(id string) string {
	switch id {
	case "debian", "ubuntu":
		return "debian"
	case "alpine":
		return "alpine"
	case "rhel", "redhat", "rocky", "almalinux", "alma", "centos", "fedora", "ol", "oracle", "amzn", "amazon":
		return "redhat"
	case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "sles", "suse":
		return "opensuse"
	}
	return ""
}

// fullUpgrade is what the guest agent runs to upgrade every package.
func fullUpgrade(family string) [][]string {
	switch family {
	case "debian":
		return [][]string{{"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "update"}, {"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "-y", "upgrade"}}
	case "alpine":
		return [][]string{{"apk", "update"}, {"apk", "upgrade"}}
	case "redhat":
		return [][]string{{"dnf", "-y", "upgrade"}}
	case "opensuse":
		return [][]string{{"zypper", "--non-interactive", "update"}}
	}
	return nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) updateSettings(ctx context.Context) (UpdateSettings, error) {
	var s UpdateSettings
	err := m.DB.QueryRow(ctx, `SELECT second_approver,windows,require_window,health_seconds,reboot_minutes,version FROM proxmox_update_settings`).
		Scan(&s.SecondApprover, &s.Windows, &s.RequireWindow, &s.HealthSeconds, &s.RebootMinutes, &s.Version)
	s.Open, s.NextWindow = maintenance.Open(s.Windows, m.now())
	return s, err
}

func (m *Module) getUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.updateSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load guest update settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in UpdateSettings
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
	if in.RequireWindow && len(in.Windows) == 0 {
		platform.Error(w, 400, "Add a maintenance window to require one")
		return
	}
	if in.HealthSeconds < 10 || in.HealthSeconds > 3600 || in.RebootMinutes < 2 || in.RebootMinutes > 60 {
		platform.Error(w, 400, "Allow 10–3600 seconds for health checks and 2–60 minutes for a restart")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE proxmox_update_settings SET second_approver=$1,windows=$2,require_window=$3,health_seconds=$4,reboot_minutes=$5,version=version+1 WHERE version=$6`,
		in.SecondApprover, in.Windows, in.RequireWindow, in.HealthSeconds, in.RebootMinutes, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save guest update settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Settings changed; reload them")
		return
	}
	platform.Audit(m.DB, r, "proxmox.updates.settings", "proxmox-updates", "success")
	m.getUpdateSettings(w, r)
}

func planDigest(p UpdatePlan) string {
	b, _ := json.Marshal([]any{p.IntegrationID, p.Node, p.VMID, p.Type, p.Method, p.EnvironmentID, p.Family, p.Reboot, p.HealthURL, p.Rollback})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// commands describe what a plan runs, in order.
func commands(p UpdatePlan) []string {
	kind := p.Type
	out := []string{fmt.Sprintf("Snapshot %s/%d (%s) as wmi-update-<time>", p.Node, p.VMID, kind)}
	if p.Method == "guest-agent" {
		for _, c := range fullUpgrade(p.Family) {
			out = append(out, "Guest agent: "+strings.Join(c, " "))
		}
	} else {
		out = append(out, "WeManageIt agent: upgrade every pending package with the guest's package manager")
	}
	switch p.Reboot {
	case "always":
		out = append(out, "Restart the guest through Proxmox")
	case "if-required":
		out = append(out, "Restart the guest through Proxmox when it asks for a restart")
	}
	health := "Health: running in Proxmox"
	if p.Method == "guest-agent" {
		health += ", guest agent answers"
	} else {
		health += ", WeManageIt agent connected"
	}
	if p.HealthURL != "" {
		health += ", " + p.HealthURL + " answers 2xx or 3xx"
	}
	out = append(out, health)
	if p.Rollback {
		out = append(out, "On failure: roll back to the snapshot and start the guest")
	}
	return out
}

// createPlan plans an update of a discovered guest, checking what the
// method needs.
func (m *Module) createPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in UpdatePlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	inv, err := m.Inventory(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	var guest *Guest
	for i := range inv.Guests {
		if inv.Guests[i].VMID == in.VMID {
			guest = &inv.Guests[i]
		}
	}
	if guest == nil {
		platform.Error(w, 400, "No discovered guest has that ID")
		return
	}
	if guest.Template {
		platform.Error(w, 400, "Templates are not updated; update guests cloned from them")
		return
	}
	p := UpdatePlan{ID: platform.ID(), IntegrationID: r.PathValue("id"), Node: guest.Node, VMID: guest.VMID, Type: guest.Type, Guest: guest.Name,
		Method: in.Method, EnvironmentID: in.EnvironmentID, Reboot: in.Reboot, HealthURL: strings.TrimSpace(in.HealthURL), Rollback: in.Rollback == nil || *in.Rollback,
		CreatedBy: platform.CurrentUser(r).Username, CreatedAt: m.now(), Approval: "pending", Runs: []UpdateRun{}}
	if p.Reboot == "" {
		p.Reboot = "if-required"
	}
	if !slices.Contains([]string{"never", "if-required", "always"}, p.Reboot) {
		platform.Error(w, 400, "reboot must be never, if-required or always")
		return
	}
	if p.HealthURL != "" {
		u, err := url.Parse(p.HealthURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(p.HealthURL) > 2048 {
			platform.Error(w, 400, "The health address must be an http or https URL")
			return
		}
	}
	switch p.Method {
	case "guest-agent":
		if p.Type != "qemu" {
			platform.Error(w, 400, "Proxmox runs commands only in virtual machines, through the QEMU guest agent; update an LXC container through a WeManageIt agent inside it")
			return
		}
		if guest.Status != "running" {
			platform.Error(w, 400, "Start the virtual machine to read its system through the guest agent")
			return
		}
		c, _, err := m.Connect(ctx, p.IntegrationID)
		if err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		var info struct {
			Result struct {
				ID string `json:"id"`
			} `json:"result"`
		}
		if err := c.Get(ctx, fmt.Sprintf("/nodes/%s/qemu/%d/agent/get-osinfo", url.PathEscape(p.Node), p.VMID), &info); err != nil {
			platform.Error(w, 502, "The guest agent did not answer (install and enable qemu-guest-agent): "+err.Error())
			return
		}
		if p.Family = packageFamily(info.Result.ID); p.Family == "" {
			platform.Error(w, 400, "Updating "+firstNonEmpty(info.Result.ID, "this system")+" through the guest agent is not supported")
			return
		}
	case "agent":
		if p.EnvironmentID == "" || m.Reachable == nil || m.PackageCheck == nil {
			platform.Error(w, 400, "Choose the server whose WeManageIt agent runs in this guest")
			return
		}
		family, _, _, err := m.PackageCheck(ctx, p.EnvironmentID)
		if err != nil {
			platform.Error(w, 400, "The guest's agent cannot check packages: "+err.Error())
			return
		}
		p.Family = family
	default:
		platform.Error(w, 400, "method must be guest-agent or agent")
		return
	}
	p.Commands, p.Digest = commands(p), planDigest(p)
	if _, err = m.DB.Exec(ctx, `INSERT INTO proxmox_update_plans(id,integration_id,node,vmid,type,guest,method,environment_id,family,reboot,health_url,rollback,digest,created_by,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, p.ID, p.IntegrationID, p.Node, p.VMID, p.Type, p.Guest, p.Method, p.EnvironmentID, p.Family, p.Reboot, p.HealthURL, p.Rollback, p.Digest, p.CreatedBy, p.CreatedAt); err != nil {
		platform.Error(w, 500, "Could not save the plan")
		return
	}
	platform.Audit(m.DB, r, "proxmox.updates.plan", p.ID, "success")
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

const planColumns = `id::text,integration_id::text,node,vmid,type,guest,method,environment_id,family,reboot,health_url,rollback,digest,created_by,created_at,approval,approved_by,approved_at,note`

func scanPlan(row pgx.Row) (UpdatePlan, error) {
	var p UpdatePlan
	err := row.Scan(&p.ID, &p.IntegrationID, &p.Node, &p.VMID, &p.Type, &p.Guest, &p.Method, &p.EnvironmentID, &p.Family, &p.Reboot, &p.HealthURL, &p.Rollback,
		&p.Digest, &p.CreatedBy, &p.CreatedAt, &p.Approval, &p.ApprovedBy, &p.ApprovedAt, &p.Note)
	p.Commands, p.Runs = commands(p), []UpdateRun{}
	return p, err
}

// plans lists a cluster's 50 latest plans with their runs.
func (m *Module) plans(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+planColumns+` FROM proxmox_update_plans WHERE integration_id::text=$1 ORDER BY created_at DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load plans")
		return
	}
	out := []UpdatePlan{}
	for rows.Next() {
		if p, err := scanPlan(rows); err == nil {
			out = append(out, p)
		}
	}
	rows.Close()
	for i := range out {
		runs, err := m.DB.Query(ctx, `SELECT id::text,plan_id::text,status,COALESCE(job_id::text,''),requested_by,override,started_at,finished_at,report,created_at
 FROM proxmox_update_runs WHERE plan_id::text=$1 ORDER BY created_at DESC`, out[i].ID)
		if err != nil {
			continue
		}
		for runs.Next() {
			var u UpdateRun
			if runs.Scan(&u.ID, &u.PlanID, &u.Status, &u.JobID, &u.RequestedBy, &u.Override, &u.StartedAt, &u.FinishedAt, &u.Report, &u.CreatedAt) == nil {
				out[i].Runs = append(out[i].Runs, u)
			}
		}
		runs.Close()
	}
	platform.JSON(w, 200, out)
}

// decide approves or rejects a pending plan. With a second approver
// required, whoever planned it cannot approve it.
func (m *Module) decide(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in UpdateDecision
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Note = strings.TrimSpace(in.Note); len(in.Note) > 1000 {
		platform.Error(w, 400, "Keep the note under 1000 characters")
		return
	}
	ctx := r.Context()
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM proxmox_update_plans WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if p.Approval != "pending" {
		platform.Error(w, 409, "This plan was already "+p.Approval)
		return
	}
	s, err := m.updateSettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load guest update settings")
		return
	}
	u := platform.CurrentUser(r)
	if in.Approve && s.SecondApprover && p.CreatedBy == u.Username {
		platform.Error(w, 403, "Another administrator must approve a plan you made")
		return
	}
	state := map[bool]string{true: "approved", false: "rejected"}[in.Approve]
	if _, err = m.DB.Exec(ctx, `UPDATE proxmox_update_plans SET approval=$2,approved_by=$3,approved_at=$4,note=$5 WHERE id::text=$1 AND approval='pending'`, p.ID, state, u.Username, m.now(), in.Note); err != nil {
		platform.Error(w, 500, "Could not save the decision")
		return
	}
	platform.Audit(m.DB, r, "proxmox.updates."+state, p.ID, "success")
	platform.JSON(w, 200, map[string]string{"approval": state})
}

// runPlan runs an approved plan now, inside a maintenance window or with
// a reason when windows are required.
func (m *Module) runPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in UpdateRunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM proxmox_update_plans WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if in.Digest != p.Digest {
		platform.Error(w, 409, "The plan is not the one reviewed; review it again")
		return
	}
	if p.Approval != "approved" {
		platform.Error(w, 409, "The plan needs an administrator's approval first")
		return
	}
	var active bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_update_runs r JOIN proxmox_update_plans p ON p.id=r.plan_id WHERE p.integration_id::text=$1 AND p.vmid=$2 AND r.status IN ('queued','running'))`, p.IntegrationID, p.VMID).Scan(&active)
	if active {
		platform.Error(w, 409, "An update of this guest is already running")
		return
	}
	s, err := m.updateSettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load guest update settings")
		return
	}
	if in.Override = strings.TrimSpace(in.Override); len(in.Override) > 500 {
		platform.Error(w, 400, "Keep the reason under 500 characters")
		return
	}
	if s.RequireWindow && !s.Open && in.Override == "" {
		msg := "Guest updates run in maintenance windows"
		if s.NextWindow != nil {
			msg += "; the next opens " + s.NextWindow.UTC().Format(time.RFC3339)
		}
		platform.Error(w, 409, msg+". Give a reason to run now")
		return
	}
	if s.Open {
		in.Override = ""
	}
	u := platform.CurrentUser(r)
	id := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO proxmox_update_runs(id,plan_id,status,requested_by,requested_by_id,override,created_at) VALUES($1,$2,'queued',$3,$4,$5,$6)`,
		id, p.ID, u.Username, u.ID, in.Override, m.now()); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	j, err := m.Jobs.Enqueue(ctx, u, "proxmox.update", fmt.Sprintf("proxmox:%s:%d", p.IntegrationID, p.VMID), fmt.Sprintf("Update %s (%d)", p.Guest, p.VMID), map[string]string{"runId": id})
	if err == nil {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_update_runs SET job_id=$2 WHERE id::text=$1`, id, j.ID)
	} else {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_update_runs SET status='failed',finished_at=$2,report=jsonb_build_object('message',$3::text) WHERE id::text=$1`, id, m.now(), err.Error())
	}
	platform.Audit(m.DB, r, "proxmox.updates.run", id, map[bool]string{true: "success", false: "failed"}[err == nil])
	jobs.Accepted(w, j, err)
}

// task waits for a Proxmox task (by its UPID) to finish successfully.
func (c *Client) task(ctx context.Context, node, upid string, limit time.Duration, poll time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		var st struct {
			Status     string `json:"status"`
			ExitStatus string `json:"exitstatus"`
		}
		if err := c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/tasks/"+url.PathEscape(upid)+"/status", &st); err != nil {
			return err
		}
		if st.Status == "stopped" {
			if st.ExitStatus != "OK" && !strings.HasPrefix(st.ExitStatus, "WARNINGS") {
				return errors.New("the task ended with " + firstNonEmpty(st.ExitStatus, "an error"))
			}
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the task did not finish in time")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// guestExec runs a command in a virtual machine through its guest agent
// and waits for it.
func (c *Client) guestExec(ctx context.Context, node string, vmid int, command []string, limit, poll time.Duration) (int, string, error) {
	form := url.Values{}
	for _, a := range command {
		form.Add("command", a)
	}
	base := fmt.Sprintf("/nodes/%s/qemu/%d/agent/", url.PathEscape(node), vmid)
	var started struct {
		PID int `json:"pid"`
	}
	if err := c.Post(ctx, base+"exec", form, &started); err != nil {
		return 0, "", err
	}
	deadline := time.Now().Add(limit)
	for {
		var st struct {
			Exited   int    `json:"exited"`
			ExitCode int    `json:"exitcode"`
			Out      string `json:"out-data"`
			Err      string `json:"err-data"`
		}
		if err := c.Get(ctx, base+"exec-status?pid="+strconv.Itoa(started.PID), &st); err != nil {
			return 0, "", err
		}
		if st.Exited == 1 {
			return st.ExitCode, st.Out + st.Err, nil
		}
		if time.Now().After(deadline) {
			return 0, "", errors.New("the command did not finish in time")
		}
		select {
		case <-ctx.Done():
			return 0, "", ctx.Err()
		case <-time.After(poll):
		}
	}
}

func (c *Client) guestStatus(ctx context.Context, p UpdatePlan) (string, error) {
	var st struct {
		Status string `json:"status"`
	}
	err := c.Get(ctx, fmt.Sprintf("/nodes/%s/%s/%d/status/current", url.PathEscape(p.Node), p.Type, p.VMID), &st)
	return st.Status, err
}

// runUpdate runs a plan: the backup gate, a snapshot, the upgrade, a
// restart when the plan says, the health checks, and on failure a
// rollback to the snapshot, recording a recovery report.
func (m *Module) runUpdate(ctx context.Context, raw json.RawMessage, out io.Writer) (err error) {
	var j struct {
		RunID string `json:"runId"`
	}
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid guest update")
	}
	var planID string
	if err = m.DB.QueryRow(ctx, `SELECT plan_id::text FROM proxmox_update_runs WHERE id::text=$1`, j.RunID).Scan(&planID); err != nil {
		return errors.New("Run not found")
	}
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM proxmox_update_plans WHERE id::text=$1`, planID))
	if err != nil {
		return errors.New("Plan not found")
	}
	started := time.Now()
	rep := UpdateReport{Health: []string{}, Approval: "approved by " + p.ApprovedBy}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_update_runs SET status='running',started_at=$2 WHERE id::text=$1`, j.RunID, m.now())
	defer func() {
		status := "succeeded"
		switch {
		case ctx.Err() != nil:
			status = "cancelled"
		case err != nil && rep.RolledBack && rep.Recovered:
			status = "rolled-back"
		case err != nil:
			status = "failed"
		}
		if err != nil {
			rep.Message = err.Error()
		} else {
			rep.Message = "Updated and healthy"
		}
		rep.Seconds = int(time.Since(started).Seconds())
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_update_runs SET status=$2,finished_at=$3,report=$4 WHERE id::text=$1`, j.RunID, status, m.now(), rep)
	}()
	if p.Approval != "approved" {
		return errors.New("The plan is not approved")
	}
	s, err := m.updateSettings(ctx)
	if err != nil {
		return err
	}
	c, _, err := m.Connect(ctx, p.IntegrationID)
	if err != nil {
		return err
	}
	poll := m.Poll
	if poll == 0 {
		poll = 3 * time.Second
	}
	if p.EnvironmentID != "" && m.BackupGate != nil {
		passed, blocked, message, gateErr := m.BackupGate(ctx, p.EnvironmentID, "host", "")
		switch {
		case gateErr != nil:
			return errors.New("Backup gate: " + gateErr.Error())
		case blocked:
			rep.Gate = "blocked: " + message
			return errors.New(message)
		case !passed:
			rep.Gate = "warned: " + message
			fmt.Fprintln(out, "Backup gate: "+message)
		default:
			rep.Gate = "passed"
		}
	}
	guestPath := fmt.Sprintf("/nodes/%s/%s/%d", url.PathEscape(p.Node), p.Type, p.VMID)
	before, err := c.guestStatus(ctx, p)
	if err != nil {
		return errors.New("Could not read the guest: " + err.Error())
	}
	// The snapshot is the recovery point.
	rep.Snapshot = "wmi-update-" + m.now().UTC().Format("20060102150405")
	fmt.Fprintf(out, "Taking snapshot %s of %s (%d).\n", rep.Snapshot, p.Guest, p.VMID)
	var upid string
	if err = c.Post(ctx, guestPath+"/snapshot", url.Values{"snapname": {rep.Snapshot}, "description": {"Before a WeManageIt update, run " + j.RunID}}, &upid); err == nil {
		err = c.task(ctx, p.Node, upid, 30*time.Minute, poll)
	}
	if err != nil {
		rep.Snapshot = ""
		return errors.New("The snapshot failed, so nothing was changed: " + err.Error())
	}
	fail := func(cause error) error {
		if !p.Rollback {
			return fmt.Errorf("%v. Snapshot %s is kept for recovery", cause, rep.Snapshot)
		}
		fmt.Fprintf(out, "%v. Rolling back to %s.\n", cause, rep.Snapshot)
		rctx := context.WithoutCancel(ctx)
		rep.RolledBack = true
		var upid string
		rerr := c.Post(rctx, guestPath+"/snapshot/"+url.PathEscape(rep.Snapshot)+"/rollback", url.Values{}, &upid)
		if rerr == nil {
			rerr = c.task(rctx, p.Node, upid, 30*time.Minute, poll)
		}
		if rerr == nil && before == "running" {
			if st, _ := c.guestStatus(rctx, p); st != "running" {
				if rerr = c.Post(rctx, guestPath+"/status/start", url.Values{}, &upid); rerr == nil {
					rerr = c.task(rctx, p.Node, upid, 10*time.Minute, poll)
				}
			}
		}
		if rerr == nil {
			if st, _ := c.guestStatus(rctx, p); before == "running" && st != "running" {
				rerr = errors.New("the guest is " + st + " after the rollback")
			}
		}
		if rerr != nil {
			return fmt.Errorf("%v. Rolling back to %s failed: %v", cause, rep.Snapshot, rerr)
		}
		rep.Recovered = true
		fmt.Fprintln(out, "Rolled back: the guest runs from the snapshot again.")
		return fmt.Errorf("%v. Rolled back to %s", cause, rep.Snapshot)
	}
	// The upgrade.
	needsRestart := false
	switch p.Method {
	case "guest-agent":
		for _, command := range fullUpgrade(p.Family) {
			fmt.Fprintf(out, "$ %s\n", strings.Join(command, " "))
			code, output, err := c.guestExec(ctx, p.Node, p.VMID, command, time.Hour, poll)
			rep.Output = tail(rep.Output + output)
			fmt.Fprint(out, output)
			if err == nil && code != 0 {
				err = fmt.Errorf("%s exited with status %d", strings.Join(command, " "), code)
			}
			if err != nil {
				return fail(errors.New("The upgrade failed: " + err.Error()))
			}
		}
		if code, _, err := c.guestExec(ctx, p.Node, p.VMID, []string{"test", "-e", "/run/reboot-required"}, time.Minute, poll); err == nil && code == 0 {
			needsRestart = true
		}
	case "agent":
		if m.PackageCheck == nil || m.PackageUpgrade == nil {
			return fail(errors.New("Package updates through the agent are unavailable"))
		}
		family, pending, _, err := m.PackageCheck(ctx, p.EnvironmentID)
		if err == nil && len(pending) > 0 {
			fmt.Fprintf(out, "Upgrading %d package(s) through the guest's agent.\n", len(pending))
			err = m.PackageUpgrade(ctx, p.EnvironmentID, family, pending, out)
		}
		if err != nil {
			return fail(errors.New("The upgrade failed: " + err.Error()))
		}
		if _, _, needsRestart, err = m.PackageCheck(ctx, p.EnvironmentID); err != nil {
			return fail(errors.New("The check after the upgrade failed: " + err.Error()))
		}
	}
	rep.Upgraded = true
	if p.Reboot == "always" || (p.Reboot == "if-required" && needsRestart) {
		fmt.Fprintln(out, "Restarting the guest through Proxmox.")
		var upid string
		err = c.Post(ctx, guestPath+"/status/reboot", url.Values{}, &upid)
		if err == nil {
			err = c.task(ctx, p.Node, upid, time.Duration(s.RebootMinutes)*time.Minute, poll)
		}
		if err != nil {
			return fail(errors.New("The restart failed: " + err.Error()))
		}
		rep.Rebooted = true
	} else if needsRestart {
		fmt.Fprintln(out, "The guest asks for a restart; this plan does not restart it.")
	}
	// Health: every check passes within the health window.
	deadline := time.Now().Add(time.Duration(s.HealthSeconds) * time.Second)
	for {
		failures := m.health(ctx, c, p)
		if len(failures) == 0 {
			rep.Healthy = true
			rep.Health = append(rep.Health, "running", map[bool]string{true: "guest agent answers", false: "WeManageIt agent connected"}[p.Method == "guest-agent"])
			if p.HealthURL != "" {
				rep.Health = append(rep.Health, p.HealthURL+" answers")
			}
			break
		}
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			rep.Health = failures
			return fail(errors.New("Not healthy after the update: " + strings.Join(failures, "; ")))
		}
		select {
		case <-ctx.Done():
		case <-time.After(poll):
		}
	}
	fmt.Fprintf(out, "Healthy: %s. Snapshot %s is kept until you remove it in Proxmox.\n", strings.Join(rep.Health, ", "), rep.Snapshot)
	return nil
}

// health lists the checks a guest fails now.
func (m *Module) health(ctx context.Context, c *Client, p UpdatePlan) []string {
	failures := []string{}
	if st, err := c.guestStatus(ctx, p); err != nil || st != "running" {
		failures = append(failures, "the guest is not running")
		return failures
	}
	switch p.Method {
	case "guest-agent":
		if err := c.Post(ctx, fmt.Sprintf("/nodes/%s/qemu/%d/agent/ping", url.PathEscape(p.Node), p.VMID), url.Values{}, nil); err != nil {
			failures = append(failures, "the guest agent does not answer")
		}
	case "agent":
		if m.Reachable == nil || !m.Reachable(ctx, p.EnvironmentID) {
			failures = append(failures, "the WeManageIt agent is not connected")
		}
	}
	if p.HealthURL != "" {
		hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(hctx, "GET", p.HealthURL, nil)
		client := m.HealthClient
		if client == nil {
			client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		}
		res, err := client.Do(req)
		if err != nil {
			failures = append(failures, p.HealthURL+" does not answer")
		} else {
			res.Body.Close()
			if res.StatusCode >= 400 {
				failures = append(failures, fmt.Sprintf("%s answers %d", p.HealthURL, res.StatusCode))
			}
		}
	}
	return failures
}

// tail keeps the end of command output for the report.
func tail(s string) string {
	if len(s) > 8000 {
		return s[len(s)-8000:]
	}
	return s
}
