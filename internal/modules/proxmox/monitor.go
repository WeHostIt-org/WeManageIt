package proxmox

// Monitoring (Phase 6): alert types beyond the cluster's health, each its
// own type with silences and incident rules like proxmox_health
// (docs/PROXMOX.md#monitoring):
//
//   - proxmox_guest_stopped: a guest that starts on boot or is under HA
//     stopped without an operation from WeManageIt or a planned reboot;
//   - proxmox_backup_missing: no backup within the days set;
//   - proxmox_node_updates: packages pending on a node for longer than set;
//   - proxmox_disk_health: SMART not passed, or a ZFS pool not online;
//   - proxmox_certificate: a node certificate close to expiry;
//   - proxmox_template_age: a template older than the days set;
//   - proxmox_capacity: overcommit, a forecast to run out, right-sizing
//     (capacity.go);
//   - proxmox_snapshots and proxmox_drift: old snapshots and onboarding
//     drift (snapshots.go, bootstrap.go), which were health alerts.
//
// The node checks read each node through the Proxmox API (no Server agent)
// every MonitorMinutes; a part that cannot be read keeps its previous facts
// and alerts. Nothing here changes the cluster.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

const monitorSchema = `CREATE TABLE IF NOT EXISTS proxmox_monitor_settings(integration_id uuid PRIMARY KEY REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 settings jsonb NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS proxmox_node_facts(integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,node text NOT NULL,
 updates integer NOT NULL DEFAULT 0,updates_since timestamptz,facts jsonb NOT NULL DEFAULT '{}',checked_at timestamptz NOT NULL,PRIMARY KEY(integration_id,node));
CREATE TABLE IF NOT EXISTS proxmox_capacity_samples(id bigserial PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 at timestamptz NOT NULL,kind text NOT NULL,name text NOT NULL,used double precision NOT NULL DEFAULT 0,total double precision NOT NULL DEFAULT 0,
 cpu double precision NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS proxmox_capacity_samples_at ON proxmox_capacity_samples(integration_id,kind,name,at);`

// Alert key prefixes, one per alert type. AlertType maps a key to it.
const (
	keyStopped  = "proxmox-stopped:"
	keyBackup   = "proxmox-backup:"
	keyUpdates  = "proxmox-updates:"
	keyDisk     = "proxmox-disk:"
	keyCert     = "proxmox-cert:"
	keyTemplate = "proxmox-template:"
	keyCapacity = "proxmox-capacity:"
)

// AlertType is the alert type of a Proxmox alert key.
func AlertType(key string) string {
	for prefix, t := range map[string]string{keyStopped: "proxmox_guest_stopped", keyBackup: "proxmox_backup_missing", keyUpdates: "proxmox_node_updates",
		keyDisk: "proxmox_disk_health", keyCert: "proxmox_certificate", keyTemplate: "proxmox_template_age", keyCapacity: "proxmox_capacity",
		"proxmox-snapshots:": "proxmox_snapshots", "proxmox-drift:": "proxmox_drift"} {
		if strings.HasPrefix(key, prefix) {
			return t
		}
	}
	return "proxmox_health"
}

// MonitorSettings are a cluster's metrics, alert, capacity and cost
// settings. A 0 turns a day-based alert off.
type MonitorSettings struct {
	Metrics bool `json:"metrics"`
	// MonitorMinutes is how often the node checks read Proxmox.
	MonitorMinutes int  `json:"monitorMinutes"`
	StoppedAlert   bool `json:"stoppedAlert"`
	// BackupDays raises an alert for a guest with no backup for that long;
	// guests tagged BackupSkipTag are left out.
	BackupDays    int    `json:"backupDays"`
	BackupSkipTag string `json:"backupSkipTag"`
	UpdateDays    int    `json:"updateDays"`
	DiskAlert     bool   `json:"diskAlert"`
	CertDays      int    `json:"certDays"`
	TemplateDays  int    `json:"templateDays"`
	// Capacity: the most vCPUs per core, memory and thin disk allocated per
	// unit of capacity, and how many days ahead a forecast to run out
	// raises an alert. RightSizing suggests guests using under
	// RightSizePercent of their memory and CPU (review only).
	CPUOvercommit    float64 `json:"cpuOvercommit"`
	MemoryOvercommit float64 `json:"memoryOvercommit"`
	DiskOvercommit   float64 `json:"diskOvercommit"`
	ForecastDays     int     `json:"forecastDays"`
	RightSizing      bool    `json:"rightSizing"`
	RightSizePercent int     `json:"rightSizePercent"`
	// Costs: how node costs (entered under Costs) are split over guests,
	// and how guests are grouped.
	CostRule    string             `json:"costRule"`
	CostGroupBy string             `json:"costGroupBy"`
	FixedShares map[string]float64 `json:"fixedShares"`
	Version     int                `json:"version"`
}

func defaultMonitorSettings() MonitorSettings {
	return MonitorSettings{Metrics: true, MonitorMinutes: 15, StoppedAlert: true, BackupDays: 3, BackupSkipTag: "no-backup", UpdateDays: 14, DiskAlert: true,
		CertDays: 21, TemplateDays: 180, CPUOvercommit: 4, MemoryOvercommit: 1.2, DiskOvercommit: 1.5, ForecastDays: 30, RightSizing: true, RightSizePercent: 20,
		CostRule: "allocated", CostGroupBy: "tag", FixedShares: map[string]float64{}}
}

func (m *Module) monitorSettings(ctx context.Context, cluster string) MonitorSettings {
	s := defaultMonitorSettings()
	var raw []byte
	var v int
	if m.DB.QueryRow(ctx, `SELECT settings,version FROM proxmox_monitor_settings WHERE integration_id::text=$1`, cluster).Scan(&raw, &v) == nil {
		_ = json.Unmarshal(raw, &s)
		s.Version = v
	}
	if s.FixedShares == nil {
		s.FixedShares = map[string]float64{}
	}
	return s
}

func checkMonitorSettings(s *MonitorSettings) error {
	day := func(n int) bool { return n >= 0 && n <= 3650 }
	switch {
	case s.MonitorMinutes < 5 || s.MonitorMinutes > 1440:
		return errors.New("Check the nodes every 5 to 1440 minutes")
	case !day(s.BackupDays) || !day(s.UpdateDays) || !day(s.CertDays) || !day(s.TemplateDays) || !day(s.ForecastDays):
		return errors.New("Give days from 0 to 3650")
	case s.BackupSkipTag != "" && !tagPattern.MatchString(s.BackupSkipTag):
		return errors.New("Give a Proxmox tag to leave out of the backup alert")
	case s.CPUOvercommit < 0 || s.CPUOvercommit > 64 || s.MemoryOvercommit < 0 || s.MemoryOvercommit > 8 || s.DiskOvercommit < 0 || s.DiskOvercommit > 20:
		return errors.New("Overcommit limits are 0 (off) to 64 for CPU, 8 for memory and 20 for disk")
	case s.RightSizePercent < 1 || s.RightSizePercent > 90:
		return errors.New("Right-sizing looks at use under 1 to 90 percent")
	case s.CostRule != "allocated" && s.CostRule != "used" && s.CostRule != "equal" && s.CostRule != "fixed":
		return errors.New("Split costs by allocated resources, used resources, equally or by fixed shares")
	case s.CostGroupBy != "tag" && s.CostGroupBy != "pool" && s.CostGroupBy != "node":
		return errors.New("Group costs by tag, pool or node")
	case len(s.FixedShares) > 5000:
		return errors.New("Too many fixed shares")
	}
	for k, v := range s.FixedShares {
		if _, err := strconv.Atoi(k); err != nil || v < 0 || v > 100 {
			return errors.New("Fixed shares are a guest ID and a percentage from 0 to 100")
		}
	}
	return nil
}

func (m *Module) registerMonitor(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/monitor-settings", m.getMonitorSettings)
	mux.HandleFunc("PUT /api/proxmox/{id}/monitor-settings", m.putMonitorSettings)
	mux.HandleFunc("GET /api/proxmox/{id}/node-facts", m.getNodeFacts)
	mux.HandleFunc("POST /api/proxmox/{id}/node-facts", m.checkNodesNow)
	m.registerCapacity(mux)
}

func (m *Module) getMonitorSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, m.monitorSettings(r.Context(), r.PathValue("id")))
}

func (m *Module) putMonitorSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in MonitorSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.FixedShares == nil {
		in.FixedShares = map[string]float64{}
	}
	if err := checkMonitorSettings(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	old := m.monitorSettings(ctx, cluster)
	if in.Version != old.Version {
		platform.Error(w, 409, "Someone else changed these settings; reload them")
		return
	}
	// Turning an alert off hides trouble: it needs a recent sign-in.
	if alertsTurnedOff(old, in) && m.Recent != nil && !m.Recent(w, r) {
		return
	}
	in.Version = 0
	raw, _ := json.Marshal(in)
	tag, err := m.DB.Exec(ctx, `INSERT INTO proxmox_monitor_settings(integration_id,settings,version,updated_at) VALUES($1,$2,1,now())
 ON CONFLICT (integration_id) DO UPDATE SET settings=EXCLUDED.settings,version=proxmox_monitor_settings.version+1,updated_at=now() WHERE proxmox_monitor_settings.version=$3`, cluster, raw, old.Version)
	if err != nil {
		platform.Error(w, 404, "Cluster not found")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed these settings; reload them")
		return
	}
	m.networkAudit(r, "proxmox.monitor.settings", cluster, nil, map[string]any{"before": old, "after": in})
	m.monitor.forget(cluster)
	platform.JSON(w, 200, m.monitorSettings(ctx, cluster))
}

// alertsTurnedOff reports a change that turns an alert off: a switch
// turned off, a day count or limit set to 0 (off) from a number, or a new
// tag that leaves guests out of the backup alert.
func alertsTurnedOff(old, in MonitorSettings) bool {
	off := func(was, now int) bool { return was > 0 && now == 0 }
	offF := func(was, now float64) bool { return was > 0 && now == 0 }
	return old.StoppedAlert && !in.StoppedAlert || old.DiskAlert && !in.DiskAlert || old.RightSizing && !in.RightSizing ||
		off(old.BackupDays, in.BackupDays) || off(old.UpdateDays, in.UpdateDays) || off(old.CertDays, in.CertDays) ||
		off(old.TemplateDays, in.TemplateDays) || off(old.ForecastDays, in.ForecastDays) ||
		offF(old.CPUOvercommit, in.CPUOvercommit) || offF(old.MemoryOvercommit, in.MemoryOvercommit) || offF(old.DiskOvercommit, in.DiskOvercommit) ||
		in.BackupSkipTag != old.BackupSkipTag && in.BackupSkipTag != ""
}

// recheckCoolDown is the pause between two Check Now requests for one
// cluster.
const recheckCoolDown = time.Minute

// monitorState remembers, per process, when each cluster's nodes were
// last checked.
type monitorState struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (s *monitorState) due(cluster string, now time.Time, every time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		s.last = map[string]time.Time{}
	}
	if now.Sub(s.last[cluster]) < every {
		return false
	}
	s.last[cluster] = now
	return true
}

func (s *monitorState) forget(cluster string) {
	s.mu.Lock()
	delete(s.last, cluster)
	s.mu.Unlock()
}

// stoppedAlerts raises proxmox_guest_stopped for a guest that ran at the
// last poll and stopped since, when it starts on boot or is under HA, no
// WeManageIt operation touched it in the last 15 minutes and its node is
// not in a planned reboot. It stays open while the guest is stopped.
func (m *Module) stoppedAlerts(ctx context.Context, id, name string, s MonitorSettings, before, now Inventory) {
	conds := map[string]condition{}
	if s.StoppedAlert {
		was := map[int]Guest{}
		for _, g := range before.Guests {
			was[g.VMID] = g
		}
		ha := map[int]bool{}
		var st Status
		var raw []byte
		if m.DB.QueryRow(ctx, `SELECT status FROM proxmox_integrations WHERE id::text=$1`, id).Scan(&raw) == nil && json.Unmarshal(raw, &st) == nil {
			for _, h := range st.HA.Resources {
				ha[h.VMID] = true
			}
		}
		held := m.inMaintenance(ctx, id)
		touched := map[int]bool{}
		if rows, err := m.DB.Query(ctx, `SELECT DISTINCT vmid FROM proxmox_operations WHERE integration_id::text=$1 AND created_at>$2`, id, m.now().Add(-15*time.Minute)); err == nil {
			for rows.Next() {
				var v int
				if rows.Scan(&v) == nil {
					touched[v] = true
				}
			}
			rows.Close()
		}
		m.alerts.mu.Lock()
		known := map[string]string{}
		for k, v := range m.alerts.known {
			known[k] = v
		}
		m.alerts.mu.Unlock()
		prefix := keyStopped + id + ":"
		for _, g := range now.Guests {
			if g.Template || g.Status != "stopped" || !(g.OnBoot || ha[g.VMID]) {
				continue
			}
			key := strconv.Itoa(g.VMID)
			p, ok := was[g.VMID]
			fresh := ok && p.Status == "running" && !touched[g.VMID] && !held[g.Node]
			if fresh || known[prefix+key] != "" {
				conds[key] = condition{"warning", fmt.Sprintf("Proxmox guest %s stopped unexpectedly", guestName(g)),
					fmt.Sprintf("%s: guest %d on %s was running and stopped without an operation from WeManageIt. It starts on boot or is under HA.", name, g.VMID, g.Node)}
			}
		}
	}
	m.applyAt(ctx, keyStopped+id+":", id, name, conds, false)
}

// ZFSPool is a ZFS pool's health and space.
type ZFSPool struct {
	Name   string `json:"name"`
	Health string `json:"health"`
	Size   int64  `json:"size"`
	Alloc  int64  `json:"alloc"`
	Free   int64  `json:"free"`
	Frag   int64  `json:"frag"`
}

// NodeFacts are what the node checks read.
type NodeFacts struct {
	Node         string            `json:"node"`
	Updates      int               `json:"updates"`
	UpdatesSince *time.Time        `json:"updatesSince"`
	Disks        []DiskHealth      `json:"disks"`
	ZFS          []ZFSPool         `json:"zfs"`
	Certificates []CertificateDate `json:"certificates"`
	Errors       []string          `json:"errors"`
	CheckedAt    time.Time         `json:"checkedAt"`
	// failed are the parts (updates, disks, zfs, certificates) that could
	// not be read: their previous facts and alerts stay.
	failed map[string]bool
}

type DiskHealth struct {
	Path   string `json:"path"`
	Model  string `json:"model"`
	Health string `json:"health"`
	Wear   string `json:"wear"`
}

type CertificateDate struct {
	File     string `json:"file"`
	Subject  string `json:"subject"`
	NotAfter int64  `json:"notAfter"`
}

// readNodeFacts reads one node's updates, disks, ZFS pools and
// certificates; a part Proxmox refuses is noted, not fatal.
func readNodeFacts(ctx context.Context, c *Client, node string) NodeFacts {
	f := NodeFacts{Node: node, Disks: []DiskHealth{}, ZFS: []ZFSPool{}, Certificates: []CertificateDate{}, Errors: []string{}, failed: map[string]bool{}}
	base := "/nodes/" + url.PathEscape(node)
	fail := func(part string, err error) {
		f.failed[part] = true
		f.Errors = append(f.Errors, part+": "+clean(err.Error(), 200))
	}
	var apt []map[string]any
	if err := c.Get(ctx, base+"/apt/update", &apt); err != nil {
		fail("updates", err)
	}
	f.Updates = len(apt)
	var disks []struct {
		Path   string `json:"devpath"`
		Model  string `json:"model"`
		Health string `json:"health"`
		Wear   any    `json:"wearout"`
	}
	if err := c.Get(ctx, base+"/disks/list", &disks); err != nil {
		fail("disks", err)
	}
	for i, d := range disks {
		if i >= 200 {
			break
		}
		wear := ""
		if d.Wear != nil {
			wear = clean(fmt.Sprint(d.Wear), 10)
		}
		f.Disks = append(f.Disks, DiskHealth{Path: clean(d.Path, 100), Model: clean(d.Model, 100), Health: clean(strings.ToUpper(d.Health), 20), Wear: wear})
	}
	var pools []struct {
		Name   string `json:"name"`
		Health string `json:"health"`
		Size   number `json:"size"`
		Alloc  number `json:"alloc"`
		Free   number `json:"free"`
		Frag   number `json:"frag"`
	}
	if err := c.Get(ctx, base+"/disks/zfs", &pools); err != nil {
		fail("zfs", err)
	} else {
		for i, p := range pools {
			if i >= 50 {
				break
			}
			f.ZFS = append(f.ZFS, ZFSPool{Name: clean(p.Name, 100), Health: clean(strings.ToUpper(p.Health), 20), Size: int64(p.Size), Alloc: int64(p.Alloc), Free: int64(p.Free), Frag: int64(p.Frag)})
		}
	}
	var certs []struct {
		File     string `json:"filename"`
		Subject  string `json:"subject"`
		NotAfter number `json:"notafter"`
	}
	if err := c.Get(ctx, base+"/certificates/info", &certs); err != nil {
		fail("certificates", err)
	}
	for i, x := range certs {
		if i >= 20 {
			break
		}
		f.Certificates = append(f.Certificates, CertificateDate{File: clean(x.File, 100), Subject: clean(x.Subject, 200), NotAfter: int64(x.NotAfter)})
	}
	return f
}

// healthyDisk says whether a SMART answer is fine or unknown.
func healthyDisk(h string) bool {
	return h == "" || h == "PASSED" || h == "OK" || h == "UNKNOWN"
}

// MonitorDue runs the node checks of each cluster that are due. Start
// calls it.
func (m *Module) MonitorDue(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM proxmox_integrations WHERE inventory IS NOT NULL`)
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
		s := m.monitorSettings(ctx, c.id)
		if !m.monitor.due(c.id, m.now(), time.Duration(s.MonitorMinutes)*time.Minute) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		_ = m.checkNodes(cctx, c.id, c.name, s)
		cancel()
	}
}

func (m *Module) checkNodesNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM proxmox_integrations WHERE id::text=$1`, id).Scan(&name) != nil {
		platform.Error(w, 404, "Cluster not found")
		return
	}
	if !m.recheck.due(id, m.now(), recheckCoolDown) {
		platform.Error(w, 429, "The nodes were checked less than a minute ago; try again shortly")
		return
	}
	if err := m.checkNodes(ctx, id, name, m.monitorSettings(ctx, id)); err != nil {
		platform.Error(w, 502, "Could not read the cluster; see its connection on the Proxmox page")
		return
	}
	m.getNodeFacts(w, r)
}

// RecheckNodes runs a cluster's node checks now, without Check Now's
// cool-down (for tests and scheduled work).
func (m *Module) RecheckNodes(ctx context.Context, id string) error {
	var name string
	if err := m.DB.QueryRow(ctx, `SELECT name FROM proxmox_integrations WHERE id::text=$1`, id).Scan(&name); err != nil {
		return err
	}
	return m.checkNodes(ctx, id, name, m.monitorSettings(ctx, id))
}

// checkNodes reads every online node, keeps the facts and raises or
// resolves the update, disk, certificate, template, backup and capacity
// alerts.
func (m *Module) checkNodes(ctx context.Context, id, name string, s MonitorSettings) error {
	c, _, err := m.Connect(ctx, id)
	if err != nil {
		return err
	}
	inv, err := m.Inventory(ctx, id)
	if err != nil {
		return err
	}
	now := m.now()
	updates, disks, certs := map[string]condition{}, map[string]condition{}, map[string]condition{}
	// Keys a failed or skipped part could not judge: they stay as they are.
	keepUpdates, keepDisks, keepCerts := []string{}, []string{}, []string{}
	pools := map[string][]ZFSPool{}
	for _, n := range inv.Nodes {
		if n.Status != "online" {
			keepUpdates, keepDisks, keepCerts = append(keepUpdates, n.Name), append(keepDisks, n.Name), append(keepCerts, n.Name)
			continue
		}
		f := readNodeFacts(ctx, c, n.Name)
		f.CheckedAt = now
		// A part that failed keeps the facts it had.
		var prev NodeFacts
		var prevRaw []byte
		if m.DB.QueryRow(ctx, `SELECT facts FROM proxmox_node_facts WHERE integration_id::text=$1 AND node=$2`, id, n.Name).Scan(&prevRaw) == nil {
			_ = json.Unmarshal(prevRaw, &prev)
		}
		if f.failed["updates"] {
			f.Updates = prev.Updates
			keepUpdates = append(keepUpdates, n.Name)
		}
		if f.failed["disks"] {
			f.Disks = append([]DiskHealth{}, prev.Disks...)
			keepDisks = append(keepDisks, n.Name+":disk")
		}
		if f.failed["zfs"] {
			f.ZFS = append([]ZFSPool{}, prev.ZFS...)
			keepDisks = append(keepDisks, n.Name+":zfs")
		}
		if f.failed["certificates"] {
			f.Certificates = append([]CertificateDate{}, prev.Certificates...)
			keepCerts = append(keepCerts, n.Name)
		}
		raw, _ := json.Marshal(f)
		var since *time.Time
		// The update clock moves only on a successful read of the updates.
		_ = m.DB.QueryRow(ctx, `INSERT INTO proxmox_node_facts(integration_id,node,updates,updates_since,facts,checked_at) VALUES($1,$2,$3,CASE WHEN $3>0 AND $6 THEN $5::timestamptz END,$4,$5)
 ON CONFLICT (integration_id,node) DO UPDATE SET updates=CASE WHEN $6 THEN EXCLUDED.updates ELSE proxmox_node_facts.updates END,facts=EXCLUDED.facts,checked_at=EXCLUDED.checked_at,
 updates_since=CASE WHEN NOT $6 THEN proxmox_node_facts.updates_since WHEN EXCLUDED.updates=0 THEN NULL ELSE COALESCE(proxmox_node_facts.updates_since,EXCLUDED.checked_at) END
 RETURNING updates_since`, id, n.Name, f.Updates, raw, now, !f.failed["updates"]).Scan(&since)
		if !f.failed["updates"] && s.UpdateDays > 0 && f.Updates > 0 && since != nil && now.Sub(*since) >= time.Duration(s.UpdateDays)*24*time.Hour {
			updates[n.Name] = condition{"warning", fmt.Sprintf("%d updates pending on Proxmox node %s", f.Updates, n.Name),
				fmt.Sprintf("%s: updates have been pending on %s since %s.", name, n.Name, since.Format("2006-01-02"))}
		}
		if s.DiskAlert {
			if !f.failed["disks"] {
				for _, d := range f.Disks {
					if !healthyDisk(d.Health) {
						disks[n.Name+":disk:"+d.Path] = condition{"warning", fmt.Sprintf("Disk %s on Proxmox node %s reports %s", d.Path, n.Name, d.Health),
							fmt.Sprintf("%s: SMART on %s (%s) did not pass.", name, d.Path, d.Model)}
					}
				}
			}
			if !f.failed["zfs"] {
				for _, p := range f.ZFS {
					if p.Health != "ONLINE" {
						level := "warning"
						if p.Health == "FAULTED" || p.Health == "UNAVAIL" || p.Health == "SUSPENDED" {
							level = "critical"
						}
						disks[n.Name+":zfs:"+p.Name] = condition{level, fmt.Sprintf("ZFS pool %s on Proxmox node %s is %s", p.Name, n.Name, firstNonEmpty(p.Health, "unknown")),
							name + ": replace or bring back the pool's failed devices."}
					}
				}
				pools[n.Name] = f.ZFS
			}
		}
		if s.CertDays > 0 && !f.failed["certificates"] {
			for _, x := range f.Certificates {
				if x.NotAfter == 0 || !strings.HasPrefix(x.File, "pveproxy") && !strings.HasPrefix(x.File, "pve-ssl") {
					continue
				}
				left := time.Unix(x.NotAfter, 0).Sub(now)
				if left < time.Duration(s.CertDays)*24*time.Hour {
					level := "warning"
					if left <= 0 {
						level = "critical"
					}
					certs[n.Name+":"+x.File] = condition{level, fmt.Sprintf("Certificate %s on Proxmox node %s expires %s", x.File, n.Name, time.Unix(x.NotAfter, 0).UTC().Format("2006-01-02")),
						name + ": renew it under Administration, Nodes, Certificates."}
				}
			}
		}
	}
	m.applyAt(ctx, keyUpdates+id+":", id, name, updates, false, keepUpdates...)
	m.applyAt(ctx, keyDisk+id+":", id, name, disks, false, keepDisks...)
	m.applyAt(ctx, keyCert+id+":", id, name, certs, false, keepCerts...)
	if s.Metrics && m.History != nil && len(pools) > 0 {
		_ = m.History(ctx, zfsBatch(id, name, now, pools))
	}
	templates := map[string]condition{}
	if s.TemplateDays > 0 {
		for _, g := range inv.Guests {
			if g.Template && g.Created > 0 && now.Sub(time.Unix(g.Created, 0)) >= time.Duration(s.TemplateDays)*24*time.Hour {
				templates[strconv.Itoa(g.VMID)] = condition{"warning", fmt.Sprintf("Proxmox template %s is %d days old", guestName(g), int(now.Sub(time.Unix(g.Created, 0)).Hours()/24)),
					name + ": rebuild it from a current image so new guests start up to date."}
			}
		}
	}
	m.applyAt(ctx, keyTemplate+id+":", id, name, templates, false)
	m.backupAlerts(ctx, c, id, name, s, inv)
	m.capacityAlerts(ctx, id, name, s, inv)
	return nil
}

// lastBackups reads each guest's newest backup time from every storage
// that holds backups (shared storage once).
func lastBackups(ctx context.Context, c *Client, inv Inventory) (map[int]int64, error) {
	out := map[int]int64{}
	seen := map[string]bool{}
	read := 0
	var last error
	for _, s := range inv.Storage {
		if !strings.Contains(","+s.Content+",", ",backup,") || s.Status != "available" {
			continue
		}
		key := s.Node + "/" + s.Name
		if s.Shared {
			key = s.Name
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		var items []struct {
			VMID  number `json:"vmid"`
			CTime number `json:"ctime"`
		}
		if err := c.Get(ctx, "/nodes/"+url.PathEscape(s.Node)+"/storage/"+url.PathEscape(s.Name)+"/content?content=backup", &items); err != nil {
			last = err
			continue
		}
		read++
		for _, it := range items {
			if v := int(it.VMID); v > 0 && int64(it.CTime) > out[v] {
				out[v] = int64(it.CTime)
			}
		}
	}
	if read == 0 && last != nil {
		return nil, last
	}
	return out, nil
}

// backupAlerts raises proxmox_backup_missing for guests without a backup
// in BackupDays. When no backup storage could be read the alerts stay as
// they are.
func (m *Module) backupAlerts(ctx context.Context, c *Client, id, name string, s MonitorSettings, inv Inventory) {
	conds := map[string]condition{}
	if s.BackupDays > 0 {
		last, err := lastBackups(ctx, c, inv)
		if err != nil {
			return
		}
		limit := m.now().Add(-time.Duration(s.BackupDays) * 24 * time.Hour).Unix()
		for _, g := range inv.Guests {
			if g.Template || s.BackupSkipTag != "" && slices.Contains(g.Tags, s.BackupSkipTag) {
				continue
			}
			if t := last[g.VMID]; t < limit {
				msg := name + ": no backup found on the backup storages."
				if t > 0 {
					msg = fmt.Sprintf("%s: the newest backup is from %s.", name, time.Unix(t, 0).UTC().Format("2006-01-02 15:04"))
				}
				conds[strconv.Itoa(g.VMID)] = condition{"warning", fmt.Sprintf("Proxmox guest %s has no backup in %d days", guestName(g), s.BackupDays), msg}
			}
		}
	}
	m.applyAt(ctx, keyBackup+id+":", id, name, conds, false)
}

func (m *Module) getNodeFacts(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT facts,updates_since FROM proxmox_node_facts WHERE integration_id::text=$1 ORDER BY node`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read the node checks")
		return
	}
	defer rows.Close()
	out := []NodeFacts{}
	for rows.Next() {
		var raw []byte
		var since *time.Time
		if rows.Scan(&raw, &since) != nil {
			continue
		}
		var f NodeFacts
		if json.Unmarshal(raw, &f) == nil {
			f.UpdatesSince = since
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Node < out[j].Node })
	platform.JSON(w, 200, out)
}
