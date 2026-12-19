package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Clusters are polled in the background: the inventory's use and status
// every PollEvery, each guest's configuration every configEvery or when a
// guest appears, and the cluster's quorum, HA and node health with it.
const operateSchema = `ALTER TABLE proxmox_integrations ADD COLUMN IF NOT EXISTS status jsonb,ADD COLUMN IF NOT EXISTS polled_at timestamptz,
 ADD COLUMN IF NOT EXISTS configs_at timestamptz,ADD COLUMN IF NOT EXISTS failures integer NOT NULL DEFAULT 0;
CREATE TABLE IF NOT EXISTS proxmox_operations(id uuid PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 node text NOT NULL,vmid integer NOT NULL,type text NOT NULL,guest text NOT NULL DEFAULT '',action text NOT NULL,target text NOT NULL DEFAULT '',
 options jsonb NOT NULL DEFAULT '{}',status text NOT NULL,evidence text NOT NULL DEFAULT '',job_id uuid,requested_by text NOT NULL,
 created_at timestamptz NOT NULL,finished_at timestamptz);
CREATE INDEX IF NOT EXISTS proxmox_operations_recent ON proxmox_operations(integration_id,created_at DESC);`

const (
	defaultPollEvery = 30 * time.Second
	configEvery      = 10 * time.Minute
	// unreachableAfter failed polls in a row raise an alert.
	unreachableAfter = 3
	// nodeDownAfter polls with a node offline raise an alert.
	nodeDownAfter = 2
	storageWarn   = 85
	storageCrit   = 95
)

// Status is a cluster's health: quorum, version, each node's health, HA,
// and what the API token may do.
type Status struct {
	Name         string                `json:"name"`
	Version      string                `json:"version"`
	Standalone   bool                  `json:"standalone"`
	Quorate      bool                  `json:"quorate"`
	Nodes        []NodeStatus          `json:"nodes"`
	HA           HAStatus              `json:"ha"`
	Capabilities map[string]Capability `json:"capabilities"`
	CheckedAt    time.Time             `json:"checkedAt"`
}

// NodeStatus is a node's health from /nodes/{node}/status.
type NodeStatus struct {
	Name      string  `json:"name"`
	Online    bool    `json:"online"`
	IP        string  `json:"ip"`
	CPU       float64 `json:"cpu"`
	MaxCPU    int     `json:"maxCpu"`
	Mem       int64   `json:"mem"`
	MaxMem    int64   `json:"maxMem"`
	RootUsed  int64   `json:"rootUsed"`
	RootTotal int64   `json:"rootTotal"`
	Load      float64 `json:"load"`
	Uptime    int64   `json:"uptime"`
	Version   string  `json:"version"`
	Kernel    string  `json:"kernel"`
}

// HAStatus is Proxmox HA's manager and the resources it manages.
type HAStatus struct {
	Manager   string       `json:"manager"`
	Quorum    string       `json:"quorum"`
	Resources []HAResource `json:"resources"`
}

// HAResource is a guest HA manages (sid vm:100 or ct:101).
type HAResource struct {
	SID   string `json:"sid"`
	VMID  int    `json:"vmid"`
	State string `json:"state"`
	Node  string `json:"node"`
}

// Capability says whether the token holds a feature's privilege on every
// guest (Allowed) or only on some (Partial).
type Capability struct {
	Privilege string `json:"privilege"`
	Allowed   bool   `json:"allowed"`
	Partial   bool   `json:"partial"`
}

// features are the operations whose privileges the status reports.
var features = map[string]string{
	"power": "VM.PowerMgmt", "migrate": "VM.Migrate", "snapshot": "VM.Snapshot", "rollback": "VM.Snapshot.Rollback",
	"backup": "VM.Backup", "console": "VM.Console",
}

// Overview is a cluster's last poll: its health, why polling fails, the
// WeManageIt Servers its guests are, and the guests being operated on.
type Overview struct {
	Status   *Status               `json:"status"`
	Error    string                `json:"error"`
	Failures int                   `json:"failures"`
	PolledAt *time.Time            `json:"polledAt"`
	Servers  map[string]ServerLink `json:"servers"`
	Busy     map[string]string     `json:"busy"`
}

// ServerLink is the WeManageIt Server whose agent runs in a guest, as the
// inventory matched them.
type ServerLink struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Operation is a power change, migration or snapshot change of a guest,
// run as an execution that follows the Proxmox task.
type Operation struct {
	ID          string     `json:"id"`
	VMID        int        `json:"vmid"`
	Node        string     `json:"node"`
	Type        string     `json:"type"`
	Guest       string     `json:"guest"`
	Action      string     `json:"action"`
	Target      string     `json:"target"`
	Status      string     `json:"status"`
	Evidence    string     `json:"evidence"`
	JobID       string     `json:"jobId"`
	RequestedBy string     `json:"requestedBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
}

// PowerInput changes a guest's power state. Stop and reset need Confirm,
// the guest's name.
type PowerInput struct {
	Action  string `json:"action"`
	Confirm string `json:"confirm"`
}

// MigrateInput moves a guest to another node: running virtual machines
// live, with their local disks; running containers by restarting them.
type MigrateInput struct {
	Target string `json:"target"`
}

// SnapshotInput takes a snapshot; RAM keeps a running virtual machine's
// memory, so a rollback resumes it.
type SnapshotInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	RAM         bool   `json:"ram"`
}

// SnapshotChange rolls back to, or deletes, a snapshot. Confirm is the
// guest's name; Start starts the guest after a rollback.
type SnapshotChange struct {
	Confirm string `json:"confirm"`
	Start   bool   `json:"start"`
}

// Snapshot is a guest snapshot.
type Snapshot struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	TakenAt     *time.Time `json:"takenAt"`
	RAM         bool       `json:"ram"`
	Parent      string     `json:"parent"`
}

// MigrateCheck is where a guest may move, and what Proxmox will do.
type MigrateCheck struct {
	Running        bool          `json:"running"`
	Nodes          []MigrateNode `json:"nodes"`
	LocalDisks     []string      `json:"localDisks"`
	LocalResources []string      `json:"localResources"`
	HA             bool          `json:"ha"`
}

// MigrateNode is a node a guest could move to.
type MigrateNode struct {
	Name    string `json:"name"`
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

// GuestDetail is a guest's inventory entry and what Proxmox says of it now.
type GuestDetail struct {
	Guest      Guest       `json:"guest"`
	Status     string      `json:"status"`
	QMPStatus  string      `json:"qmpStatus"`
	Lock       string      `json:"lock"`
	HAState    string      `json:"haState"`
	Uptime     int64       `json:"uptime"`
	IPs        []string    `json:"ips"`
	Snapshots  []Snapshot  `json:"snapshots"`
	Current    string      `json:"current"`
	Server     *ServerLink `json:"server"`
	Operations []Operation `json:"operations"`
	Errors     []string    `json:"errors"`
}

type operationJob struct {
	Operation string `json:"operation"`
}

// destructive operations need the guest's name typed to confirm.
var destructive = map[string]bool{"stop": true, "reset": true, "rollback": true, "delsnapshot": true}

var (
	powerActions    = []string{"start", "shutdown", "reboot", "stop", "reset", "suspend", "resume"}
	snapshotPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{1,39}$`)
)

func (m *Module) registerOperate(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/status", m.overview)
	mux.HandleFunc("GET /api/proxmox/{id}/operations", m.operations)
	mux.HandleFunc("GET /api/proxmox/{id}/guests/{vmid}", m.guestDetail)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/power", m.power)
	mux.HandleFunc("GET /api/proxmox/{id}/guests/{vmid}/migrate", m.migrateCheck)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/migrate", m.migrate)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/snapshots", m.takeSnapshot)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}/rollback", m.rollback)
	mux.HandleFunc("DELETE /api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}", m.deleteSnapshot)
	if m.Jobs != nil {
		m.Jobs.Handle("proxmox.operation", m.runOperation)
	}
	m.registerGuests(mux)
	m.registerStart(mux)
	m.registerDecommission(mux)
	m.registerStorage(mux)
	m.registerNetwork(mux)
	m.registerFirewall(mux)
	m.registerAdmin(mux)
	m.registerMonitor(mux)
}

// guestChanges are the operations guests.go runs.
var guestChanges = map[string]bool{"config": true, "resize": true, "move-disk": true, "clone": true, "template": true, "destroy": true, "create": true}

// alertState remembers, per process, the level of each Proxmox alert it
// raised ("" resolved), so a poll raises and resolves only on change.
type alertState struct {
	mu      sync.Mutex
	known   map[string]string
	seen    map[string]bool
	offline map[string]int
}

// Start polls every cluster in the background until ctx ends. Only the
// active Core runs it.
func (m *Module) Start(ctx context.Context) {
	tick := m.Tick
	if tick == 0 {
		tick = 5 * time.Second
	}
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			m.PollDue(ctx)
			m.SweepSnapshots(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	// Administration tasks (captures, drills, sign-ins, reminders) run on
	// their own loop, so a slow node never holds up the health poll.
	go func() {
		t := time.NewTicker(max(tick, 30*time.Second))
		defer t.Stop()
		for {
			m.AdminDue(ctx)
			m.MonitorDue(ctx)
			m.ExposeDue(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// PollDue polls each cluster whose last poll is older than PollEvery.
func (m *Module) PollDue(ctx context.Context) {
	every := m.PollEvery
	if every == 0 {
		every = defaultPollEvery
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM proxmox_integrations WHERE polled_at IS NULL OR polled_at<$1 ORDER BY polled_at NULLS FIRST`, m.now().Add(-every))
	if err != nil {
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		pctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, _ = m.PollCluster(pctx, id, false)
		cancel()
	}
}

// PollCluster reads a cluster's inventory and health and keeps them,
// raising and resolving its alerts. full reads every guest's
// configuration and the token's privileges again; otherwise they are read
// when due or when guests appear.
func (m *Module) PollCluster(ctx context.Context, id string, full bool) (Inventory, error) {
	var name string
	var configsAt *time.Time
	var failures int
	var lastError string
	var prevStatus []byte
	if err := m.DB.QueryRow(ctx, `SELECT name,configs_at,failures,last_error,status FROM proxmox_integrations WHERE id::text=$1`, id).
		Scan(&name, &configsAt, &failures, &lastError, &prevStatus); err != nil {
		return Inventory{}, errors.New("Integration not found")
	}
	now := m.now()
	fail := func(err error) (Inventory, error) {
		failures++
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_integrations SET last_error=$2,failures=$3,polled_at=$4 WHERE id::text=$1`, id, err.Error(), failures, now)
		if lastError != err.Error() || failures == unreachableAfter {
			_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/proxmox/"+id)
		}
		if failures >= unreachableAfter {
			m.apply(context.WithoutCancel(ctx), id, name, map[string]condition{"unreachable": {"critical", "Proxmox cluster " + name + " is unreachable",
				fmt.Sprintf("WeManageIt could not read it %d times in a row: %s", failures, err.Error())}}, true)
		}
		return Inventory{}, err
	}
	c, _, err := m.Connect(ctx, id)
	if err != nil {
		return fail(err)
	}
	full = full || configsAt == nil || now.Sub(*configsAt) >= configEvery
	var prev *Inventory
	before, beforeErr := m.Inventory(ctx, id)
	if !full {
		if beforeErr == nil {
			prev = &before
		} else {
			full = true
		}
	}
	inv, err := c.discover(ctx, prev)
	if err != nil {
		return fail(err)
	}
	if prev != nil && len(inv.Guests) != len(prev.Guests) {
		full = true
	}
	inv.DiscoveredAt = now
	st, err := c.status(ctx, inv)
	if err != nil {
		return fail(err)
	}
	st.CheckedAt = now
	var old Status
	if json.Unmarshal(prevStatus, &old) == nil {
		st.Capabilities = old.Capabilities
	}
	if full {
		st.Capabilities = c.capabilities(ctx)
	}
	invJSON, _ := json.Marshal(inv)
	stJSON, _ := json.Marshal(st)
	if _, err := m.DB.Exec(ctx, `UPDATE proxmox_integrations SET inventory=$2,status=$3,discovered_at=$4,polled_at=$4,failures=0,last_error='',
 configs_at=CASE WHEN $5 THEN $4 ELSE configs_at END WHERE id::text=$1`, id, invJSON, stJSON, now, full); err != nil {
		return inv, errors.New("Could not keep the inventory")
	}
	_ = live.Publish(ctx, m.DB, "/proxmox/"+id)
	m.evaluate(ctx, id, name, inv, st)
	ms := m.monitorSettings(ctx, id)
	if ms.Metrics {
		m.writeMetrics(id, name, inv, st, now)
	}
	if beforeErr == nil {
		m.stoppedAlerts(ctx, id, name, ms, before, inv)
	}
	m.sampleCapacity(ctx, id, inv, st, now)
	if full {
		m.firewallAlerts(ctx, c, id, name, inv)
	}
	return inv, nil
}

// discover reads the cluster's resources and, for guests prev does not
// have, their configurations; the rest keep prev's.
func (c *Client) discover(ctx context.Context, prev *Inventory) (Inventory, error) {
	if prev == nil {
		return c.Discover(ctx)
	}
	known := map[string]Guest{}
	for _, g := range prev.Guests {
		known[fmt.Sprintf("%s/%s/%d", g.Node, g.Type, g.VMID)] = g
	}
	return c.discoverWith(ctx, func(g *Guest) bool {
		p, ok := known[fmt.Sprintf("%s/%s/%d", g.Node, g.Type, g.VMID)]
		if !ok || !p.ConfigOK {
			return false
		}
		g.ConfigOK, g.Volumes, g.SMBIOSUUID, g.MACs, g.OnBoot, g.Startup, g.Created = true, p.Volumes, p.SMBIOSUUID, p.MACs, p.OnBoot, p.Startup, p.Created
		g.Bridges, g.NICFirewall = p.Bridges, p.NICFirewall
		return true
	})
}

// status reads quorum, version, HA and each online node's health.
func (c *Client) status(ctx context.Context, inv Inventory) (Status, error) {
	st := Status{Nodes: []NodeStatus{}, HA: HAStatus{Resources: []HAResource{}}, Standalone: true, Quorate: true}
	var entries []struct {
		Type    string `json:"type"`
		Name    string `json:"name"`
		IP      string `json:"ip"`
		Online  number `json:"online"`
		Quorate number `json:"quorate"`
	}
	if err := c.Get(ctx, "/cluster/status", &entries); err != nil {
		return st, err
	}
	ips := map[string]string{}
	for _, e := range entries {
		switch e.Type {
		case "cluster":
			st.Name, st.Standalone, st.Quorate = e.Name, false, e.Quorate == 1
		case "node":
			ips[e.Name] = e.IP
		}
	}
	var version struct {
		Version string `json:"version"`
	}
	if c.Get(ctx, "/version", &version) == nil {
		st.Version = version.Version
	}
	var ha []struct {
		Type   string `json:"type"`
		SID    string `json:"sid"`
		State  string `json:"state"`
		Node   string `json:"node"`
		Status string `json:"status"`
	}
	if c.Get(ctx, "/cluster/ha/status/current", &ha) == nil {
		for _, h := range ha {
			switch h.Type {
			case "quorum":
				st.HA.Quorum = h.Status
			case "master":
				st.HA.Manager = h.Status
			case "service":
				_, id, _ := strings.Cut(h.SID, ":")
				vmid, _ := strconv.Atoi(id)
				st.HA.Resources = append(st.HA.Resources, HAResource{SID: h.SID, VMID: vmid, State: h.State, Node: h.Node})
			}
		}
	}
	for _, n := range inv.Nodes {
		ns := NodeStatus{Name: n.Name, Online: n.Status == "online", IP: ips[n.Name], CPU: n.CPU, MaxCPU: n.MaxCPU, Mem: n.Mem, MaxMem: n.MaxMem, Uptime: n.Uptime}
		if ns.Online {
			var s struct {
				CPU     number `json:"cpu"`
				CPUInfo struct {
					CPUs number `json:"cpus"`
				} `json:"cpuinfo"`
				Memory struct {
					Used  number `json:"used"`
					Total number `json:"total"`
				} `json:"memory"`
				RootFS struct {
					Used  number `json:"used"`
					Total number `json:"total"`
				} `json:"rootfs"`
				LoadAvg []number `json:"loadavg"`
				Uptime  number   `json:"uptime"`
				Version string   `json:"pveversion"`
				Kernel  struct {
					Release string `json:"release"`
				} `json:"current-kernel"`
			}
			if c.Get(ctx, "/nodes/"+url.PathEscape(n.Name)+"/status", &s) == nil {
				ns.CPU, ns.MaxCPU, ns.Mem, ns.MaxMem = float64(s.CPU), int(s.CPUInfo.CPUs), int64(s.Memory.Used), int64(s.Memory.Total)
				ns.RootUsed, ns.RootTotal, ns.Uptime, ns.Kernel = int64(s.RootFS.Used), int64(s.RootFS.Total), int64(s.Uptime), s.Kernel.Release
				if len(s.LoadAvg) > 0 {
					ns.Load = float64(s.LoadAvg[0])
				}
				// pve-manager/9.0.6/49c767b70aeb6648
				if parts := strings.Split(s.Version, "/"); len(parts) > 1 {
					ns.Version = parts[1]
				}
			}
		}
		st.Nodes = append(st.Nodes, ns)
	}
	return st, nil
}

// capabilities reads what the token may do; nil when it cannot tell.
func (c *Client) capabilities(ctx context.Context) map[string]Capability {
	var perms map[string]map[string]number
	if c.Get(ctx, "/access/permissions", &perms) != nil {
		return nil
	}
	out := map[string]Capability{}
	for feature, priv := range features {
		c := Capability{Privilege: priv}
		for path, privs := range perms {
			if _, ok := privs[priv]; !ok {
				continue
			}
			if path == "/" || path == "/vms" {
				c.Allowed = true
			} else if strings.HasPrefix(path, "/vms/") || strings.HasPrefix(path, "/pool/") {
				c.Partial = true
			}
		}
		out[feature] = c
	}
	return out
}

type condition struct{ level, title, message string }

// evaluate raises the cluster's alerts for what the poll found and
// resolves the rest.
func (m *Module) evaluate(ctx context.Context, id, name string, inv Inventory, st Status) {
	conds := map[string]condition{}
	if !st.Standalone && !st.Quorate {
		online := 0
		for _, n := range st.Nodes {
			if n.Online {
				online++
			}
		}
		conds["quorum"] = condition{"critical", "Proxmox cluster " + name + " lost quorum",
			fmt.Sprintf("%d of %d nodes are online. Without quorum, guests cannot be started or changed.", online, len(st.Nodes))}
	}
	m.alerts.mu.Lock()
	if m.alerts.offline == nil {
		m.alerts.offline = map[string]int{}
	}
	held := m.inMaintenance(ctx, id)
	for _, n := range inv.Nodes {
		key := id + "/" + n.Name
		// A node in a planned reboot is expected to go down.
		if n.Status == "online" || held[n.Name] {
			delete(m.alerts.offline, key)
			continue
		}
		m.alerts.offline[key]++
		if m.alerts.offline[key] >= nodeDownAfter {
			conds["node:"+n.Name] = condition{"critical", "Proxmox node " + n.Name + " is down", name + ": Proxmox reports it " + firstNonEmpty(n.Status, "unknown") + "."}
		}
	}
	m.alerts.mu.Unlock()
	seen := map[string]bool{}
	for _, s := range inv.Storage {
		if s.Total <= 0 {
			continue
		}
		where := s.Node + "/" + s.Name
		label := s.Name + " on " + s.Node
		if s.Shared {
			where, label = s.Name, s.Name
		}
		if seen[where] {
			continue
		}
		seen[where] = true
		pct := int(s.Used * 100 / s.Total)
		level := ""
		switch {
		case pct >= storageCrit:
			level = "critical"
		case pct >= storageWarn:
			level = "warning"
		}
		if level != "" {
			conds["storage:"+where] = condition{level, fmt.Sprintf("Proxmox storage %s is %d%% full", label, pct),
				fmt.Sprintf("%s: %.0f of %.0f GiB used.", name, float64(s.Used)/(1<<30), float64(s.Total)/(1<<30))}
		}
	}
	for _, h := range st.HA.Resources {
		if h.State == "error" || h.State == "fence" || h.State == "recovery" {
			conds["ha:"+h.SID] = condition{"warning", fmt.Sprintf("Proxmox HA resource %s is in %s state", h.SID, h.State), name + ": HA reports " + h.SID + " " + h.State + " on " + firstNonEmpty(h.Node, "no node") + "."}
		}
	}
	m.apply(ctx, id, name, conds, false)
	m.unmanagedAlert(ctx, id, name)
}

// apply raises each condition whose level changed and, unless only is
// set, resolves the cluster's other open alerts.
func (m *Module) apply(ctx context.Context, id, name string, conds map[string]condition, only bool) {
	m.applyAt(ctx, "proxmox:"+id+":", id, name, conds, only)
}

// applyAt is apply for the alerts whose keys start with prefix; each
// prefix (an alert type, monitor.go) resolves only its own alerts.
// keep names keys (under prefix) a failed or skipped check could not
// judge: they stay as they are. A keep entry matches the key itself and
// keys below it ("pve1" keeps "pve1" and "pve1:...").
func (m *Module) applyAt(ctx context.Context, prefix, id, name string, conds map[string]condition, only bool, keep ...string) {
	if m.Alert == nil {
		return
	}
	m.alerts.mu.Lock()
	if m.alerts.known == nil {
		m.alerts.known, m.alerts.seen = map[string]string{}, map[string]bool{}
	}
	if !m.alerts.seen[prefix] && m.OpenAlerts != nil {
		// After a restart, alerts this process did not raise may be open.
		if keys, err := m.OpenAlerts(ctx, prefix); err == nil {
			m.alerts.seen[prefix] = true
			for _, k := range keys {
				m.alerts.known[k] = "?"
			}
		}
	}
	type change struct {
		key   string
		c     condition
		raise bool
	}
	changes := []change{}
	for k, c := range conds {
		if m.alerts.known[prefix+k] != c.level {
			changes = append(changes, change{prefix + k, c, true})
		}
	}
	if !only {
		for k, level := range m.alerts.known {
			if level != "" && strings.HasPrefix(k, prefix) {
				rest := strings.TrimPrefix(k, prefix)
				if _, ok := conds[rest]; !ok && !kept(rest, keep) {
					changes = append(changes, change{key: k})
				}
			}
		}
	}
	m.alerts.mu.Unlock()
	for _, ch := range changes {
		var err error
		if ch.raise {
			err = m.Alert(ctx, ch.key, id, name, ch.c.level, ch.c.title, ch.c.message, true)
		} else {
			err = m.Alert(ctx, ch.key, id, name, "", "", "", false)
		}
		if err == nil {
			m.alerts.mu.Lock()
			m.alerts.known[ch.key] = ch.c.level
			m.alerts.mu.Unlock()
		}
	}
}

func kept(key string, keep []string) bool {
	for _, k := range keep {
		if key == k || strings.HasPrefix(key, k+":") {
			return true
		}
	}
	return false
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	var o Overview
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT status,last_error,failures,polled_at FROM proxmox_integrations WHERE id::text=$1`, id).Scan(&raw, &o.Error, &o.Failures, &o.PolledAt); err != nil {
		platform.Error(w, 404, "Integration not found")
		return
	}
	if raw != nil {
		var st Status
		if json.Unmarshal(raw, &st) == nil {
			o.Status = &st
		}
	}
	o.Servers = m.servers(ctx, id)
	o.Busy = map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT o.vmid,o.action FROM proxmox_operations o LEFT JOIN jobs j ON j.id=o.job_id
 WHERE o.integration_id::text=$1 AND o.status IN ('queued','running') AND COALESCE(j.state,'pending') IN ('pending','running')`, id)
	if err == nil {
		for rows.Next() {
			var vmid int
			var action string
			if rows.Scan(&vmid, &action) == nil {
				o.Busy[strconv.Itoa(vmid)] = action
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, o)
}

// servers maps guest IDs to the Servers the inventory merged them with.
func (m *Module) servers(ctx context.Context, id string) map[string]ServerLink {
	out := map[string]ServerLink{}
	rows, err := m.DB.Query(ctx, `SELECT g.source_ref,s.source_ref,s.name FROM inventory_assets g JOIN inventory_assets s ON s.kind='server' AND s.state<>'removed' AND s.id<>g.id
 AND (s.id=g.merged_into OR s.merged_into=g.id OR (g.merged_into IS NOT NULL AND s.merged_into=g.merged_into))
 WHERE g.kind='proxmox-guest' AND g.state<>'removed' AND g.key LIKE $1`, "proxmox-guest:"+id+"/%")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var vmid string
		var l ServerLink
		if rows.Scan(&vmid, &l.ID, &l.Name) == nil {
			out[vmid] = l
		}
	}
	return out
}

const operationColumns = `o.id::text,o.vmid,o.node,o.type,o.guest,o.action,o.target,
 CASE WHEN o.status IN ('queued','running') AND j.state IN ('failed','cancelled') THEN 'failed' ELSE o.status END,
 o.evidence,COALESCE(o.job_id::text,''),o.requested_by,o.created_at,o.finished_at`

func (m *Module) listOperations(ctx context.Context, id string, vmid, limit int) ([]Operation, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+operationColumns+` FROM proxmox_operations o LEFT JOIN jobs j ON j.id=o.job_id
 WHERE o.integration_id::text=$1 AND ($2=0 OR o.vmid=$2) ORDER BY o.created_at DESC LIMIT $3`, id, vmid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Operation{}
	for rows.Next() {
		var o Operation
		if err := rows.Scan(&o.ID, &o.VMID, &o.Node, &o.Type, &o.Guest, &o.Action, &o.Target, &o.Status, &o.Evidence, &o.JobID, &o.RequestedBy, &o.CreatedAt, &o.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (m *Module) operations(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	vmid, _ := strconv.Atoi(r.URL.Query().Get("vmid"))
	out, err := m.listOperations(r.Context(), r.PathValue("id"), vmid, 50)
	if err != nil {
		platform.Error(w, 500, "Could not load the operations")
		return
	}
	platform.JSON(w, 200, out)
}

// guestFor finds the discovered guest a request names.
func (m *Module) guestFor(w http.ResponseWriter, r *http.Request) (Guest, bool) {
	vmid, err := strconv.Atoi(r.PathValue("vmid"))
	if err != nil || vmid <= 0 {
		platform.Error(w, 404, "No discovered guest has that ID")
		return Guest{}, false
	}
	g, err := m.guestOf(r.Context(), r.PathValue("id"), vmid)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return Guest{}, false
	}
	return g, true
}

func guestPath(g Guest) string {
	return fmt.Sprintf("/nodes/%s/%s/%d", url.PathEscape(g.Node), g.Type, g.VMID)
}

func guestName(g Guest) string {
	return firstNonEmpty(g.Name, strconv.Itoa(g.VMID))
}

func (c *Client) snapshots(ctx context.Context, g Guest) ([]Snapshot, string, error) {
	var list []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		SnapTime    number `json:"snaptime"`
		VMState     number `json:"vmstate"`
		Parent      string `json:"parent"`
	}
	if err := c.Get(ctx, guestPath(g)+"/snapshot", &list); err != nil {
		return nil, "", err
	}
	out := []Snapshot{}
	current := ""
	for _, s := range list {
		if s.Name == "current" {
			current = s.Parent
			continue
		}
		snap := Snapshot{Name: s.Name, Description: strings.TrimSpace(s.Description), RAM: s.VMState == 1, Parent: s.Parent}
		if s.SnapTime > 0 {
			t := time.Unix(int64(s.SnapTime), 0).UTC()
			snap.TakenAt = &t
		}
		out = append(out, snap)
	}
	slices.SortFunc(out, func(a, b Snapshot) int {
		switch {
		case a.TakenAt == nil || b.TakenAt == nil:
			return strings.Compare(a.Name, b.Name)
		default:
			return a.TakenAt.Compare(*b.TakenAt)
		}
	})
	return out, current, nil
}

type liveStatus struct {
	Status    string `json:"status"`
	QMPStatus string `json:"qmpstatus"`
	Lock      string `json:"lock"`
	HA        struct {
		Managed number `json:"managed"`
		State   string `json:"state"`
	} `json:"ha"`
	Agent  number `json:"agent"`
	Uptime number `json:"uptime"`
}

func (c *Client) liveStatus(ctx context.Context, g Guest) (liveStatus, error) {
	var s liveStatus
	err := c.Get(ctx, guestPath(g)+"/status/current", &s)
	return s, err
}

// addresses reads a running guest's IP addresses: a virtual machine's
// through its guest agent, a container's from Proxmox.
func (c *Client) addresses(ctx context.Context, g Guest) []string {
	out := []string{}
	keep := func(ip string) {
		ip, _, _ = strings.Cut(ip, "/")
		if ip == "" || strings.HasPrefix(ip, "127.") || ip == "::1" || strings.HasPrefix(strings.ToLower(ip), "fe80") || slices.Contains(out, ip) {
			return
		}
		out = append(out, ip)
	}
	if g.Type == "qemu" {
		var res struct {
			Result []struct {
				Name string `json:"name"`
				IPs  []struct {
					Address string `json:"ip-address"`
				} `json:"ip-addresses"`
			} `json:"result"`
		}
		if c.Get(ctx, guestPath(g)+"/agent/network-get-interfaces", &res) == nil {
			for _, i := range res.Result {
				for _, a := range i.IPs {
					keep(a.Address)
				}
			}
		}
		return out
	}
	var ifaces []struct {
		Inet  string `json:"inet"`
		Inet6 string `json:"inet6"`
	}
	if c.Get(ctx, guestPath(g)+"/interfaces", &ifaces) == nil {
		for _, i := range ifaces {
			keep(i.Inet)
			keep(i.Inet6)
		}
	}
	return out
}

func (m *Module) guestDetail(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	d := GuestDetail{Guest: g, Status: g.Status, IPs: []string{}, Snapshots: []Snapshot{}, Errors: []string{}}
	if link, ok := m.servers(ctx, id)[strconv.Itoa(g.VMID)]; ok {
		d.Server = &link
	}
	d.Operations, _ = m.listOperations(ctx, id, g.VMID, 10)
	c, _, err := m.Connect(ctx, id)
	if err != nil {
		d.Errors = append(d.Errors, err.Error())
		platform.JSON(w, 200, d)
		return
	}
	if s, err := c.liveStatus(ctx, g); err == nil {
		d.Status, d.QMPStatus, d.Lock, d.HAState, d.Uptime = s.Status, s.QMPStatus, s.Lock, s.HA.State, int64(s.Uptime)
	} else {
		d.Errors = append(d.Errors, err.Error())
	}
	if !g.Template {
		if snaps, current, err := c.snapshots(ctx, g); err == nil {
			d.Snapshots, d.Current = snaps, current
		} else {
			d.Errors = append(d.Errors, err.Error())
		}
	}
	if d.Status == "running" {
		d.IPs = c.addresses(ctx, g)
	}
	platform.JSON(w, 200, d)
}

// queueOperation records an operation and enqueues its execution in one
// transaction; another execution on the guest makes it 409.
// queueOperation records an operation and queues its execution in one
// transaction; before, if given, writes more in that transaction, so it is
// saved only with the queued operation.
func (m *Module) queueOperation(w http.ResponseWriter, r *http.Request, g Guest, action, target string, options map[string]any, label string, before ...func(pgx.Tx) error) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	o := Operation{ID: platform.ID(), VMID: g.VMID, Node: g.Node, Type: g.Type, Guest: g.Name, Action: action, Target: target, Status: "queued", RequestedBy: u.Username, CreatedAt: m.now()}
	if options == nil {
		options = map[string]any{}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not record the operation")
		return
	}
	defer tx.Rollback(ctx)
	for _, b := range before {
		if err := b(tx); err != nil {
			platform.Error(w, 500, "Could not record the operation")
			return
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,target,options,status,requested_by,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, o.ID, r.PathValue("id"), o.Node, o.VMID, o.Type, o.Guest, o.Action, o.Target, options, o.Status, o.RequestedBy, o.CreatedAt); err != nil {
		platform.Error(w, 500, "Could not record the operation")
		return
	}
	j, err := m.Jobs.EnqueueTx(ctx, tx, u, "proxmox.operation", fmt.Sprintf("proxmox:%s:%d", r.PathValue("id"), g.VMID), label, operationJob{Operation: o.ID})
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE proxmox_operations SET job_id=$2 WHERE id=$1`, o.ID, j.ID)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	platform.Audit(m.DB, r, "proxmox.guest."+action, fmt.Sprintf("%s/%d", r.PathValue("id"), g.VMID), map[bool]string{true: "success", false: "failed"}[err == nil])
	jobs.Accepted(w, j, err)
}

// confirmedLive checks a destructive operation names the guest as its
// live configuration does, not as the last inventory saw it.
func confirmedLive(w http.ResponseWriter, g Guest, cfg GuestConfig, confirm string) bool {
	name := firstNonEmpty(cfg.Name, guestName(g))
	if strings.TrimSpace(confirm) != name {
		platform.Error(w, 400, "Type the Guest's name, "+name+", to confirm")
		return false
	}
	return true
}

// confirmed checks a destructive operation names the guest.
func confirmed(w http.ResponseWriter, g Guest, confirm string) bool {
	if strings.TrimSpace(confirm) != guestName(g) {
		platform.Error(w, 400, "Type the Guest's name, "+guestName(g)+", to confirm")
		return false
	}
	return true
}

func operable(w http.ResponseWriter, g Guest) bool {
	if g.Template {
		platform.Error(w, 400, "Templates cannot be started, moved or snapshotted; clone them in Proxmox")
		return false
	}
	return true
}

func (m *Module) power(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PowerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok || !operable(w, g) {
		return
	}
	switch {
	case !slices.Contains(powerActions, in.Action):
		platform.Error(w, 400, "action must be start, shutdown, reboot, stop, reset, suspend or resume")
		return
	case in.Action == "reset" && g.Type == "lxc":
		platform.Error(w, 400, "Containers cannot be reset; stop and start them instead")
		return
	case destructive[in.Action] && !confirmed(w, g, in.Confirm):
		return
	}
	words := map[string]string{"start": "Start", "shutdown": "Shut down", "reboot": "Reboot", "stop": "Stop", "reset": "Reset", "suspend": "Suspend", "resume": "Resume"}
	m.queueOperation(w, r, g, in.Action, "", nil, fmt.Sprintf("%s %s (%d)", words[in.Action], guestName(g), g.VMID))
}

func (m *Module) migrateCheck(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	inv, _ := m.Inventory(ctx, r.PathValue("id"))
	out := MigrateCheck{Running: g.Status == "running", Nodes: []MigrateNode{}, LocalDisks: []string{}, LocalResources: []string{}}
	c, _, err := m.Connect(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if s, err := c.liveStatus(ctx, g); err == nil {
		out.Running, out.HA = s.Status == "running", s.HA.Managed == 1
	}
	reasons := map[string]string{}
	allowed := map[string]bool{}
	checked := false
	if g.Type == "qemu" {
		var pre struct {
			Allowed    []string                  `json:"allowed_nodes"`
			NotAllowed map[string]map[string]any `json:"not_allowed_nodes"`
			LocalDisks []struct {
				Volid string `json:"volid"`
			} `json:"local_disks"`
			LocalResources []string `json:"local_resources"`
		}
		if err := c.Get(ctx, guestPath(g)+"/migrate", &pre); err != nil {
			platform.Error(w, 502, "Could not check the migration: "+err.Error())
			return
		}
		checked = true
		for _, n := range pre.Allowed {
			allowed[n] = true
		}
		for n, why := range pre.NotAllowed {
			reason := "Proxmox does not allow it"
			if s, ok := why["unavailable_storages"].([]any); ok && len(s) > 0 {
				names := []string{}
				for _, v := range s {
					names = append(names, fmt.Sprint(v))
				}
				reason = "Storage " + strings.Join(names, ", ") + " is not available there"
			}
			reasons[n] = reason
		}
		for _, d := range pre.LocalDisks {
			out.LocalDisks = append(out.LocalDisks, d.Volid)
		}
		out.LocalResources = append(out.LocalResources, pre.LocalResources...)
	}
	for _, n := range inv.Nodes {
		if n.Name == g.Node {
			continue
		}
		mn := MigrateNode{Name: n.Name, Allowed: n.Status == "online" && (!checked || allowed[n.Name])}
		switch {
		case n.Status != "online":
			mn.Reason = "The node is " + firstNonEmpty(n.Status, "offline")
		case !mn.Allowed:
			mn.Reason = firstNonEmpty(reasons[n.Name], "Proxmox does not allow it")
		}
		out.Nodes = append(out.Nodes, mn)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) migrate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in MigrateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok || !operable(w, g) {
		return
	}
	inv, _ := m.Inventory(r.Context(), r.PathValue("id"))
	target := slices.IndexFunc(inv.Nodes, func(n Node) bool { return n.Name == in.Target })
	switch {
	case in.Target == g.Node:
		platform.Error(w, 400, guestName(g)+" is already on "+g.Node)
		return
	case target < 0:
		platform.Error(w, 400, "Choose a node of the cluster")
		return
	case inv.Nodes[target].Status != "online":
		platform.Error(w, 400, in.Target+" is not online")
		return
	}
	m.queueOperation(w, r, g, "migrate", in.Target, nil, fmt.Sprintf("Migrate %s (%d) to %s", guestName(g), g.VMID, in.Target))
}

func (m *Module) takeSnapshot(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SnapshotInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok || !operable(w, g) {
		return
	}
	in.Description = strings.TrimSpace(in.Description)
	switch {
	case !snapshotPattern.MatchString(in.Name) || in.Name == "current":
		platform.Error(w, 400, "Name the snapshot with 2 to 40 letters, digits, - or _, starting with a letter")
		return
	case len(in.Description) > 1000:
		platform.Error(w, 400, "Keep the description under 1,000 characters")
		return
	case in.RAM && g.Type != "qemu":
		platform.Error(w, 400, "Only virtual machines keep their memory in a snapshot")
		return
	}
	m.queueOperation(w, r, g, "snapshot", in.Name, map[string]any{"description": in.Description, "ram": in.RAM},
		fmt.Sprintf("Snapshot %s (%d) as %s", guestName(g), g.VMID, in.Name))
}

// snapshotChange checks a rollback or deletion names an existing snapshot
// and the guest.
func (m *Module) snapshotChange(w http.ResponseWriter, r *http.Request) (Guest, SnapshotChange, bool) {
	var in SnapshotChange
	if !platform.Decode(w, r, &in) {
		return Guest{}, in, false
	}
	g, ok := m.guestFor(w, r)
	if !ok || !operable(w, g) || !confirmed(w, g, in.Confirm) {
		return g, in, false
	}
	name := r.PathValue("snapshot")
	c, _, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return g, in, false
	}
	snaps, _, err := c.snapshots(r.Context(), g)
	if err != nil {
		platform.Error(w, 502, "Could not read the snapshots: "+err.Error())
		return g, in, false
	}
	if !slices.ContainsFunc(snaps, func(s Snapshot) bool { return s.Name == name }) {
		platform.Error(w, 404, guestName(g)+" has no snapshot "+name)
		return g, in, false
	}
	return g, in, true
}

func (m *Module) rollback(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, in, ok := m.snapshotChange(w, r)
	if !ok {
		return
	}
	name := r.PathValue("snapshot")
	m.queueOperation(w, r, g, "rollback", name, map[string]any{"start": in.Start}, fmt.Sprintf("Roll back %s (%d) to %s", guestName(g), g.VMID, name))
}

func (m *Module) deleteSnapshot(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, _, ok := m.snapshotChange(w, r)
	if !ok {
		return
	}
	name := r.PathValue("snapshot")
	m.queueOperation(w, r, g, "delsnapshot", name, nil, fmt.Sprintf("Delete snapshot %s of %s (%d)", name, guestName(g), g.VMID))
}

// runOperation runs a guest operation: it checks the guest's state now,
// starts the Proxmox task, follows it and keeps its log, then polls the
// cluster so pages show the result.
func (m *Module) runOperation(ctx context.Context, raw json.RawMessage, out io.Writer) (err error) {
	var j operationJob
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid Proxmox operation")
	}
	var integration string
	var o Operation
	var options map[string]any
	if err = m.DB.QueryRow(ctx, `SELECT integration_id::text,node,vmid,type,guest,action,target,options FROM proxmox_operations WHERE id::text=$1`, j.Operation).
		Scan(&integration, &o.Node, &o.VMID, &o.Type, &o.Guest, &o.Action, &o.Target, &options); err != nil {
		return errors.New("Operation not found")
	}
	evidence := []string{}
	note := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		evidence = append(evidence, line)
		fmt.Fprintln(out, line)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_operations SET status='running' WHERE id::text=$1`, j.Operation)
	defer func() {
		status := "succeeded"
		if err != nil {
			status = "failed"
			evidence = append(evidence, err.Error())
		}
		done := context.WithoutCancel(ctx)
		_, _ = m.DB.Exec(done, `UPDATE proxmox_operations SET status=$2,evidence=$3,finished_at=$4 WHERE id::text=$1`, j.Operation, status, tail(strings.Join(evidence, "\n")), m.now())
		pctx, cancel := context.WithTimeout(done, time.Minute)
		_, _ = m.PollCluster(pctx, integration, false)
		cancel()
	}()
	c, _, err := m.Connect(ctx, integration)
	if err != nil {
		return err
	}
	poll := m.Poll
	if poll == 0 {
		poll = 2 * time.Second
	}
	limit := 15 * time.Minute
	g := Guest{VMID: o.VMID, Node: o.Node, Type: o.Type, Name: o.Guest}
	name := guestName(g)
	if o.Action == "node-reboot" {
		return m.runReboot(ctx, c, integration, j.Operation, o.Node, options, poll, note, out)
	}
	if guestChanges[o.Action] {
		// Clones and creates take their guest ID under the cluster's lock,
		// and only when it is still free in the live list.
		if o.Action == "clone" || o.Action == "create" {
			release, err := m.vmidLock(ctx, integration)
			if err != nil {
				return err
			}
			defer release()
			want := g.VMID
			if o.Action == "clone" {
				want, _ = strconv.Atoi(o.Target)
			}
			if err := vmidFree(ctx, c, want); err != nil {
				return err
			}
		}
		if o.Action == "destroy" {
			// Its exposures go first, so no proxy keeps routing to its
			// address once Proxmox frees it for another guest; its Server
			// is read before its links are forgotten.
			note("Removing the exposures of %s before it is deleted.", name)
			m.OrphanGuestExposures(context.WithoutCancel(ctx), integration, o.VMID, m.servers(ctx, integration)[strconv.Itoa(o.VMID)].ID, "The guest was deleted through WeManageIt")
		}
		upid, done, err := m.runGuestChange(ctx, c, g, o.Action, o.Target, options, note)
		if err != nil || done {
			return err
		}
		if err = m.follow(ctx, c, o.Node, upid, 12*time.Hour, poll, note, out); err != nil {
			return err
		}
		if o.Action == "destroy" {
			// A decommission's chosen items go, then what WeManageIt kept
			// for the guest.
			if items, ok := options["decommission"]; ok {
				m.removeItems(ctx, integration, items, note)
			}
			m.forgetGuests(ctx, integration, o.VMID)
		}
		if start, _ := options["start"].(bool); start && o.Action == "create" {
			var up string
			if err = c.Post(ctx, guestPath(g)+"/status/start", url.Values{}, &up); err != nil {
				return errors.New("Created, but Proxmox refused to start it: " + err.Error())
			}
			return m.follow(ctx, c, o.Node, up, limit, poll, note, out)
		}
		return nil
	}
	s, err := c.liveStatus(ctx, g)
	if err != nil {
		return errors.New("Could not read " + name + " on " + o.Node + ": " + err.Error())
	}
	running, paused := s.Status == "running", s.QMPStatus == "paused" || s.Status == "paused"
	base := guestPath(g)
	form := url.Values{}
	var path string
	switch o.Action {
	case "start":
		if running {
			note("%s is already running.", name)
			return nil
		}
		path = base + "/status/start"
	case "shutdown", "reboot", "stop", "reset", "suspend":
		if !running {
			return fmt.Errorf("%s is %s; there is nothing to %s", name, firstNonEmpty(s.Status, "not running"), o.Action)
		}
		path = base + "/status/" + o.Action
		if o.Action == "shutdown" || o.Action == "reboot" {
			form.Set("timeout", "180")
		}
	case "resume":
		if !paused {
			return fmt.Errorf("%s is not suspended", name)
		}
		path = base + "/status/resume"
	case "migrate":
		path, limit = base+"/migrate", 12*time.Hour
		form.Set("target", o.Target)
		if g.Type == "qemu" {
			// Storage is local to each node, so disks move with the guest.
			form.Set("with-local-disks", "1")
			if running {
				form.Set("online", "1")
			}
		} else if running {
			form.Set("restart", "1")
		}
		note("Migrating %s from %s to %s%s.", name, o.Node, o.Target, map[bool]string{true: " while it runs", false: ""}[running && g.Type == "qemu"])
	case "snapshot":
		path = base + "/snapshot"
		form.Set("snapname", o.Target)
		if d, _ := options["description"].(string); d != "" {
			form.Set("description", d)
		}
		if ram, _ := options["ram"].(bool); ram && g.Type == "qemu" && running {
			form.Set("vmstate", "1")
		}
	case "rollback":
		path = base + "/snapshot/" + url.PathEscape(o.Target) + "/rollback"
		if start, _ := options["start"].(bool); start {
			form.Set("start", "1")
		}
	case "delsnapshot":
		// A clean-up never removes a protected guest's snapshots: checked
		// again now, as the removal may have waited.
		if cleanup, _ := options["cleanup"].(bool); cleanup {
			cfg, cerr := c.readConfig(ctx, Guest{VMID: o.VMID, Node: o.Node, Type: o.Type, Name: o.Guest})
			if cerr != nil || cfg.Protected {
				return errors.New("Kept: the guest is protected, or its protection could not be read")
			}
		}
		var upid string
		if err = c.Delete(ctx, base+"/snapshot/"+url.PathEscape(o.Target), &upid); err != nil {
			return errors.New("Proxmox refused: " + err.Error())
		}
		return m.follow(ctx, c, o.Node, upid, limit, poll, note, out)
	default:
		return errors.New("Unknown operation " + o.Action)
	}
	var upid string
	if err = c.Post(ctx, path, form, &upid); err != nil {
		return errors.New("Proxmox refused: " + err.Error())
	}
	return m.follow(ctx, c, o.Node, upid, limit, poll, note, out)
}

// follow waits for a task and writes its log.
func (m *Module) follow(ctx context.Context, c *Client, node, upid string, limit, poll time.Duration, note func(string, ...any), out io.Writer) error {
	if upid == "" {
		note("Proxmox finished at once.")
		return nil
	}
	note("Proxmox task %s.", upid)
	terr := c.task(ctx, node, upid, limit, poll)
	if log := c.taskLog(ctx, node, upid); log != "" {
		fmt.Fprintln(out, log)
	}
	if terr != nil {
		return errors.New("The task failed: " + terr.Error())
	}
	note("Done.")
	return nil
}
