package proxmox

// Shared pieces of the Phase 5 administration routes: backup jobs, node
// and cluster administration, access, host configuration backups, the
// notification webhook and token hygiene. Every route needs an
// administrator; changes are checked against the Change Calendar, and
// destructive ones need a typed name and a recent sign-in.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

func (m *Module) registerAdmin(mux *http.ServeMux) {
	m.registerBackupJobs(mux)
	m.registerNodeAdmin(mux)
	m.registerClusterAdmin(mux)
	m.registerAccess(mux)
	m.registerHostBackup(mux)
	mux.HandleFunc("GET /api/proxmox/{id}/admin-settings", m.getAdminSettings)
	mux.HandleFunc("PUT /api/proxmox/{id}/admin-settings", m.putAdminSettings)
}

// adminClient checks the administrator and connects to the cluster.
func (m *Module) adminClient(w http.ResponseWriter, r *http.Request) (*Client, string, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return nil, "", false
	}
	c, name, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return nil, "", false
	}
	return c, name, true
}

// guarded runs a change's checks in order: the typed confirmation (when
// want is set), a recent sign-in (when recent), and the Change Calendar.
func (m *Module) guarded(w http.ResponseWriter, r *http.Request, kind, label, want, typed string, recent bool) bool {
	if want != "" && strings.TrimSpace(typed) != want {
		platform.Error(w, 400, "Type "+want+" to confirm")
		return false
	}
	if recent && m.Recent != nil && !m.Recent(w, r) {
		return false
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(r.Context(), platform.CurrentUser(r), kind, label); err != nil {
			platform.Error(w, 409, err.Error())
			return false
		}
	}
	return true
}

// answer audits a change and answers it: 502 with Proxmox's refusal, or
// 200 with out.
func (m *Module) answer(w http.ResponseWriter, r *http.Request, action, resource string, err error, details map[string]any, out any) {
	m.networkAudit(r, action, resource, err, details)
	if err != nil {
		platform.Error(w, 502, "Proxmox refused: "+clean(err.Error(), 300))
		return
	}
	if out == nil {
		out = map[string]bool{"ok": true}
	}
	platform.JSON(w, 200, out)
}

// AdminSettings are a cluster's settings for host configuration backups,
// restore drills, token rotation reminders and sign-in events.
type AdminSettings struct {
	// HostBackupHours is how often each node's configuration is captured
	// (0 turns the schedule off; a capture still runs before changes).
	HostBackupHours int `json:"hostBackupHours"`
	// GitRepository, when set, gets a secret-free copy of each capture
	// under GitPath. Empty keeps the Git copy off.
	GitRepository string `json:"gitRepository"`
	GitPath       string `json:"gitPath"`
	// Units are extra systemd units and cron files to capture.
	Units []string `json:"units"`
	// DrillDays is how often a restore drill runs (0 off); DrillAlertDays
	// raises an alert when no drill passed for that long.
	DrillDays      int    `json:"drillDays"`
	DrillAlertDays int    `json:"drillAlertDays"`
	DrillStorage   string `json:"drillStorage"`
	// DrillVMIDStart and DrillVMIDEnd are the guest IDs drills and
	// verifications restore to; nothing else should use them.
	DrillVMIDStart int `json:"drillVmidStart"`
	DrillVMIDEnd   int `json:"drillVmidEnd"`
	// RotateDays reminds to rotate WeManageIt's own token (0 off).
	RotateDays int `json:"rotateDays"`
	// SignIns reads Proxmox sign-in events through the node agents;
	// ExpectedHours ("08-18") raises an alert for sign-ins outside them.
	SignIns       bool   `json:"signIns"`
	ExpectedHours string `json:"expectedHours"`
	Version       int    `json:"version"`
}

const adminSchema = `CREATE TABLE IF NOT EXISTS proxmox_admin_settings(integration_id uuid PRIMARY KEY REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 settings jsonb NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,host_backup_at timestamptz,drill_at timestamptz,login_at timestamptz,updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS token_rotated_at timestamptz;
ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS webhook_secret text NOT NULL DEFAULT '';
ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS webhook_at timestamptz;
ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS webhook_events bigint NOT NULL DEFAULT 0;
ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS webhook_rejected bigint NOT NULL DEFAULT 0;`

var (
	expectedHours = regexp.MustCompile(`^([01][0-9]|2[0-3])-([01][0-9]|2[0-4])$`)
	gitPath       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,100}$`)
	unitName      = regexp.MustCompile(`^([A-Za-z0-9@_.:-]{1,100}\.(service|timer|socket|mount|path)|/etc/cron\.d/[A-Za-z0-9_.-]{1,100})$`)
)

func defaultAdminSettings() AdminSettings {
	return AdminSettings{HostBackupHours: 24, GitPath: "proxmox", Units: []string{}, DrillAlertDays: 30, DrillVMIDStart: 990000, DrillVMIDEnd: 990999, SignIns: true, Version: 0}
}

func (m *Module) adminSettings(ctx context.Context, cluster string) AdminSettings {
	s := defaultAdminSettings()
	var raw []byte
	var v int
	if m.DB.QueryRow(ctx, `SELECT settings,version FROM proxmox_admin_settings WHERE integration_id::text=$1`, cluster).Scan(&raw, &v) == nil {
		_ = json.Unmarshal(raw, &s)
		s.Version = v
	}
	if s.Units == nil {
		s.Units = []string{}
	}
	return s
}

func (m *Module) getAdminSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, m.adminSettings(r.Context(), r.PathValue("id")))
}

func checkAdminSettings(s *AdminSettings) error {
	switch {
	case s.HostBackupHours < 0 || s.HostBackupHours > 24*30:
		return errors.New("Capture every 1 to 720 hours, or 0 for before changes only")
	case s.DrillDays < 0 || s.DrillDays > 365 || s.DrillAlertDays < 0 || s.DrillAlertDays > 365:
		return errors.New("Drills run every 0 to 365 days")
	case s.DrillVMIDStart < 100 || s.DrillVMIDEnd < s.DrillVMIDStart || s.DrillVMIDEnd > 999999999 || s.DrillVMIDEnd-s.DrillVMIDStart > 100000:
		return errors.New("Drill guest IDs run from 100 to 999999999, at most 100000 of them")
	case s.RotateDays < 0 || s.RotateDays > 3650:
		return errors.New("Remind every 0 to 3650 days")
	case s.ExpectedHours != "" && !expectedHours.MatchString(s.ExpectedHours):
		return errors.New("Give expected hours as 08-18, in the server's time zone")
	case s.DrillStorage != "" && !storageName.MatchString(s.DrillStorage):
		return errors.New("Choose a storage for drills")
	case s.GitRepository != "" && !uuidPattern.MatchString(s.GitRepository):
		return errors.New("Choose a Git repository")
	case !gitPath.MatchString(s.GitPath):
		return errors.New("Give a folder in the repository, such as proxmox")
	case len(s.Units) > 50:
		return errors.New("List at most 50 units and cron files")
	}
	for _, u := range s.Units {
		if !unitName.MatchString(u) {
			return errors.New(u + " is not a systemd unit or a file under /etc/cron.d")
		}
	}
	return nil
}

func (m *Module) putAdminSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in AdminSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Units == nil {
		in.Units = []string{}
	}
	if err := checkAdminSettings(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	old := m.adminSettings(ctx, cluster)
	if in.Version != old.Version {
		platform.Error(w, 409, "Someone else changed these settings; reload them")
		return
	}
	// Sending configuration to a new place, or reading fewer sign-ins,
	// needs a recent sign-in.
	if (in.GitRepository != old.GitRepository && in.GitRepository != "" || !in.SignIns && old.SignIns) && m.Recent != nil && !m.Recent(w, r) {
		return
	}
	in.Version = 0
	raw, _ := json.Marshal(in)
	tag, err := m.DB.Exec(ctx, `INSERT INTO proxmox_admin_settings(integration_id,settings,version,updated_at) VALUES($1,$2,1,now())
 ON CONFLICT (integration_id) DO UPDATE SET settings=EXCLUDED.settings,version=proxmox_admin_settings.version+1,updated_at=now() WHERE proxmox_admin_settings.version=$3`, cluster, raw, old.Version)
	if err != nil {
		platform.Error(w, 404, "Cluster not found")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed these settings; reload them")
		return
	}
	m.networkAudit(r, "proxmox.admin.settings", cluster, nil, map[string]any{"gitRepository": in.GitRepository, "hostBackupHours": in.HostBackupHours,
		"drillDays": in.DrillDays, "drillVmidStart": in.DrillVMIDStart, "drillVmidEnd": in.DrillVMIDEnd, "rotateDays": in.RotateDays, "signIns": in.SignIns})
	platform.JSON(w, 200, m.adminSettings(ctx, cluster))
}

// AdminDue runs what is due for each cluster: host configuration
// captures, restore drills, sign-in reads and reminders. Start calls it.
func (m *Module) AdminDue(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.name FROM proxmox_integrations i`)
	if err != nil {
		return
	}
	type cl struct{ id, name string }
	list := []cl{}
	for rows.Next() {
		var c cl
		if rows.Scan(&c.id, &c.name) == nil {
			list = append(list, c)
		}
	}
	rows.Close()
	for _, c := range list {
		s := m.adminSettings(ctx, c.id)
		cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		m.hostBackupDue(cctx, c.id, c.name, s)
		m.drillDue(cctx, c.id, c.name, s)
		m.signInsDue(cctx, c.id, c.name, s)
		m.rotationReminder(cctx, c.id, c.name, s)
		cancel()
	}
}
