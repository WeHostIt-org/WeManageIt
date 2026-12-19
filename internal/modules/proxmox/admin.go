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
	"net/netip"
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
	mux.HandleFunc("GET /api/proxmox/{id}/admin-settings/history", m.adminSettingsHistory)
	mux.HandleFunc("DELETE /api/proxmox/{id}/nodes/{node}/identity", m.resetNodeIdentity)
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
	// CaptureSecrets keeps the cluster's auth key, token secrets and root
	// CA key in captures; off, they are left out.
	CaptureSecrets bool `json:"captureSecrets"`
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
	// FrontProxies are single addresses of proxies in front of the
	// cluster's web interface: sign-ins they relay make no event. Ranges
	// are refused, so a whole network is never hidden.
	FrontProxies []string `json:"frontProxies"`
	Version      int      `json:"version"`
}

const adminSchema = `CREATE TABLE IF NOT EXISTS proxmox_admin_settings(integration_id uuid PRIMARY KEY REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 settings jsonb NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,host_backup_at timestamptz,drill_at timestamptz,login_at timestamptz,updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS proxmox_admin_settings_history(id bigserial PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 version integer NOT NULL,settings jsonb NOT NULL,changed_by text NOT NULL,changed_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS proxmox_admin_settings_history_at ON proxmox_admin_settings_history(integration_id,changed_at DESC);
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
	if s.FrontProxies == nil {
		s.FrontProxies = []string{}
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
	case len(s.FrontProxies) > 20:
		return errors.New("List at most 20 front proxies")
	}
	for i, a := range s.FrontProxies {
		ip, err := netip.ParseAddr(strings.TrimSpace(a))
		if err != nil || ip.IsUnspecified() {
			return errors.New(a + " is not a single address; ranges are not taken")
		}
		s.FrontProxies[i] = ip.Unmap().String()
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
	if in.FrontProxies == nil {
		in.FrontProxies = []string{}
	}
	if in.DrillVMIDStart == 0 && in.DrillVMIDEnd == 0 {
		d := defaultAdminSettings()
		in.DrillVMIDStart, in.DrillVMIDEnd = d.DrillVMIDStart, d.DrillVMIDEnd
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
	if (in.GitRepository != old.GitRepository && in.GitRepository != "" || !in.SignIns && old.SignIns || in.CaptureSecrets && !old.CaptureSecrets) && m.Recent != nil && !m.Recent(w, r) {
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
	// Every change is audited with what it was and what it is now, and
	// kept in the settings history.
	saved := m.adminSettings(ctx, cluster)
	snapshot, _ := json.Marshal(saved)
	_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_admin_settings_history(integration_id,version,settings,changed_by) VALUES($1,$2,$3,$4)`, cluster, saved.Version, snapshot, platform.CurrentUser(r).Username)
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.admin.settings", cluster, "success", map[string]any{"before": old, "after": saved}))
	platform.JSON(w, 200, saved)
}

// AdminSettingsChange is a past version of a cluster's settings.
type AdminSettingsChange struct {
	Version   int           `json:"version"`
	Settings  AdminSettings `json:"settings"`
	ChangedBy string        `json:"changedBy"`
	ChangedAt time.Time     `json:"changedAt"`
}

func (m *Module) adminSettingsHistory(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT version,settings,changed_by,changed_at FROM proxmox_admin_settings_history WHERE integration_id::text=$1 ORDER BY changed_at DESC LIMIT 100`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read the history")
		return
	}
	defer rows.Close()
	out := []AdminSettingsChange{}
	for rows.Next() {
		var c AdminSettingsChange
		var raw []byte
		if rows.Scan(&c.Version, &raw, &c.ChangedBy, &c.ChangedAt) == nil {
			_ = json.Unmarshal(raw, &c.Settings)
			c.Settings.Version = c.Version
			out = append(out, c)
		}
	}
	platform.JSON(w, 200, out)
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
		// Captures limit each node on their own; the rest have their own
		// time limits.
		m.hostBackupDue(ctx, c.id, c.name, s)
		for _, task := range []func(context.Context){
			func(x context.Context) { m.drillDue(x, c.id, c.name, s) },
			func(x context.Context) { m.signInsDue(x, c.id, c.name, s) },
			func(x context.Context) { m.rotationReminder(x, c.id, c.name, s) },
		} {
			tctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			task(tctx)
			cancel()
		}
	}
}
