package proxmox

// Start order, dependencies and planned host reboots (Phase 3). Proxmox
// keeps each guest's start-on-boot flag and startup order and delays;
// WeManageIt keeps dependencies (guest B waits for guest A to be healthy)
// and runs a planned host reboot as an execution: check health and
// backups, shut guests down in reverse dependency order, optionally apply
// updates, reboot, wait for the node, start guests in order, check each,
// and report. While it runs the node is in maintenance: its node-down
// alert is held and its guests show as planned down.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

const startSchema = `
CREATE TABLE IF NOT EXISTS proxmox_dependencies(id bigserial PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 vmid integer NOT NULL,depends_on integer NOT NULL,wait_seconds integer NOT NULL DEFAULT 300,UNIQUE(integration_id,vmid,depends_on));
ALTER TABLE proxmox_dependencies ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();
CREATE TABLE IF NOT EXISTS proxmox_maintenance(id bigserial PRIMARY KEY,integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,
 node text NOT NULL,operation uuid,reason text NOT NULL DEFAULT '',started_at timestamptz NOT NULL,until timestamptz NOT NULL,UNIQUE(integration_id,node));`

// Dependency is guest VMID waiting for DependsOn to be healthy.
type Dependency struct {
	VMID        int `json:"vmid"`
	DependsOn   int `json:"dependsOn"`
	WaitSeconds int `json:"waitSeconds"`
}

// StartEntry is one guest's start settings.
type StartEntry struct {
	VMID        int          `json:"vmid"`
	Name        string       `json:"name"`
	Node        string       `json:"node"`
	Type        string       `json:"type"`
	Status      string       `json:"status"`
	OnBoot      bool         `json:"onBoot"`
	Order       int          `json:"order"`
	Up          int          `json:"up"`
	Down        int          `json:"down"`
	DependsOn   []Dependency `json:"dependsOn"`
	PlannedDown bool         `json:"plannedDown"`
}

// StartOrder is a cluster's start settings, in start order, and its nodes
// in maintenance.
type StartOrder struct {
	Guests      []StartEntry  `json:"guests"`
	Maintenance []Maintenance `json:"maintenance"`
}

// Maintenance is a node held for a planned reboot.
type Maintenance struct {
	Node      string    `json:"node"`
	Operation string    `json:"operation"`
	Reason    string    `json:"reason"`
	StartedAt time.Time `json:"startedAt"`
	Until     time.Time `json:"until"`
}

var startupPart = regexp.MustCompile(`^(order|up|down)=(\d{1,6})$`)

// parseStartup reads Proxmox's startup setting.
func parseStartup(s string) (order, up, down int) {
	for _, p := range strings.Split(s, ",") {
		if m := startupPart.FindStringSubmatch(strings.TrimSpace(p)); m != nil {
			n, _ := strconv.Atoi(m[2])
			switch m[1] {
			case "order":
				order = n
			case "up":
				up = n
			case "down":
				down = n
			}
		}
	}
	return
}

func startupValue(order, up, down int) string {
	parts := []string{}
	if order > 0 {
		parts = append(parts, "order="+strconv.Itoa(order))
	}
	if up > 0 {
		parts = append(parts, "up="+strconv.Itoa(up))
	}
	if down > 0 {
		parts = append(parts, "down="+strconv.Itoa(down))
	}
	return strings.Join(parts, ",")
}

func (m *Module) registerStart(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/start-order", m.startOrder)
	mux.HandleFunc("PUT /api/proxmox/{id}/guests/{vmid}/start-order", m.saveStartOrder)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/reboot", m.planReboot)
}

func (m *Module) dependencies(ctx context.Context, cluster string) ([]Dependency, error) {
	rows, err := m.DB.Query(ctx, `SELECT vmid,depends_on,wait_seconds FROM proxmox_dependencies WHERE integration_id::text=$1 ORDER BY vmid,depends_on`, cluster)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Dependency{}
	for rows.Next() {
		var d Dependency
		if rows.Scan(&d.VMID, &d.DependsOn, &d.WaitSeconds) == nil {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func (m *Module) maintenance(ctx context.Context, cluster string) []Maintenance {
	out := []Maintenance{}
	rows, err := m.DB.Query(ctx, `SELECT node,COALESCE(operation::text,''),reason,started_at,until FROM proxmox_maintenance WHERE integration_id::text=$1 AND until > now() ORDER BY node`, cluster)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var x Maintenance
		if rows.Scan(&x.Node, &x.Operation, &x.Reason, &x.StartedAt, &x.Until) == nil {
			out = append(out, x)
		}
	}
	return out
}

// inMaintenance names the nodes of a cluster held for a planned reboot.
func (m *Module) inMaintenance(ctx context.Context, cluster string) map[string]bool {
	out := map[string]bool{}
	for _, x := range m.maintenance(ctx, cluster) {
		out[x.Node] = true
	}
	return out
}

// startEntries are a cluster's guests (not templates) with their start
// settings, sorted in start order: dependencies first, then Proxmox's
// order (guests without one last), then ID.
func startEntries(inv Inventory, deps []Dependency, held map[string]bool) ([]StartEntry, error) {
	list := []StartEntry{}
	for _, g := range inv.Guests {
		if g.Template {
			continue
		}
		o, up, down := parseStartup(g.Startup)
		e := StartEntry{VMID: g.VMID, Name: g.Name, Node: g.Node, Type: g.Type, Status: g.Status, OnBoot: g.OnBoot, Order: o, Up: up, Down: down, DependsOn: []Dependency{}, PlannedDown: held[g.Node]}
		for _, d := range deps {
			if d.VMID == g.VMID {
				e.DependsOn = append(e.DependsOn, d)
			}
		}
		list = append(list, e)
	}
	return orderForStart(list)
}

// orderForStart sorts guests so each starts after what it depends on. A
// cycle is an error.
func orderForStart(list []StartEntry) ([]StartEntry, error) {
	rank := func(e StartEntry) (int, int) {
		if e.Order == 0 {
			return 1 << 30, e.VMID
		}
		return e.Order, e.VMID
	}
	sort.SliceStable(list, func(i, j int) bool {
		a1, a2 := rank(list[i])
		b1, b2 := rank(list[j])
		return a1 < b1 || a1 == b1 && a2 < b2
	})
	index := map[int]int{}
	for i, e := range list {
		index[e.VMID] = i
	}
	state := map[int]int{} // 1 visiting, 2 done
	out := make([]StartEntry, 0, len(list))
	var visit func(i int) error
	visit = func(i int) error {
		e := list[i]
		switch state[e.VMID] {
		case 1:
			return fmt.Errorf("Guests %d and the guests it depends on wait for each other", e.VMID)
		case 2:
			return nil
		}
		state[e.VMID] = 1
		for _, d := range e.DependsOn {
			if j, ok := index[d.DependsOn]; ok {
				if err := visit(j); err != nil {
					return err
				}
			}
		}
		state[e.VMID] = 2
		out = append(out, e)
		return nil
	}
	for i := range list {
		if err := visit(i); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (m *Module) startOrder(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	deps, err := m.dependencies(ctx, cluster)
	if err != nil {
		platform.Error(w, 500, "Could not load the dependencies")
		return
	}
	held := m.inMaintenance(ctx, cluster)
	list, err := startEntries(inv, deps, held)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, StartOrder{Guests: list, Maintenance: m.maintenance(ctx, cluster)})
}

// StartInput sets a guest's start settings.
type StartInput struct {
	OnBoot    bool         `json:"onBoot"`
	Order     int          `json:"order"`
	Up        int          `json:"up"`
	Down      int          `json:"down"`
	DependsOn []Dependency `json:"dependsOn"`
}

func (m *Module) saveStartOrder(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in StartInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok || !operable(w, g) {
		return
	}
	switch {
	case in.Order < 0 || in.Order > 9999 || in.Up < 0 || in.Up > 86400 || in.Down < 0 || in.Down > 86400:
		platform.Error(w, 400, "Order is 0 to 9999; delays are 0 to 86400 seconds")
		return
	case len(in.DependsOn) > 20:
		platform.Error(w, 400, "Keep to 20 dependencies")
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	inv, _ := m.Inventory(ctx, cluster)
	deps, err := m.dependencies(ctx, cluster)
	if err != nil {
		platform.Error(w, 500, "Could not load the dependencies")
		return
	}
	next := []Dependency{}
	for _, d := range deps {
		if d.VMID != g.VMID {
			next = append(next, d)
		}
	}
	seen := map[int]bool{}
	for _, d := range in.DependsOn {
		if d.WaitSeconds == 0 {
			d.WaitSeconds = 300
		}
		if d.DependsOn == g.VMID || seen[d.DependsOn] || d.WaitSeconds < 10 || d.WaitSeconds > 3600 ||
			!slices.ContainsFunc(inv.Guests, func(x Guest) bool { return x.VMID == d.DependsOn && !x.Template }) {
			platform.Error(w, 400, fmt.Sprintf("Guest %d cannot be a dependency (another guest of the cluster, once, waiting 10 to 3600 seconds)", d.DependsOn))
			return
		}
		seen[d.DependsOn] = true
		d.VMID = g.VMID
		next = append(next, d)
	}
	// The new settings must still give an order.
	trial := inv
	trial.Guests = slices.Clone(inv.Guests)
	for i := range trial.Guests {
		if trial.Guests[i].VMID == g.VMID {
			trial.Guests[i].Startup = startupValue(in.Order, in.Up, in.Down)
		}
	}
	if _, err := startEntries(trial, next, nil); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	// The dependencies are saved with the queued change of Proxmox's start
	// settings, or not at all.
	saveDeps := func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM proxmox_dependencies WHERE integration_id::text=$1 AND vmid=$2`, cluster, g.VMID); err != nil {
			return err
		}
		for _, d := range next {
			if d.VMID != g.VMID {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO proxmox_dependencies(integration_id,vmid,depends_on,wait_seconds) VALUES($1,$2,$3,$4)`, cluster, d.VMID, d.DependsOn, d.WaitSeconds); err != nil {
				return err
			}
		}
		return nil
	}
	// Proxmox keeps start on boot and the order and delays.
	set := map[string]any{"onboot": map[bool]string{true: "1", false: "0"}[in.OnBoot]}
	options := map[string]any{"set": set}
	if v := startupValue(in.Order, in.Up, in.Down); v != "" {
		set["startup"] = v
	} else {
		options["delete"] = []any{"startup"}
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.guest.startorder", fmt.Sprintf("%s/%d", cluster, g.VMID), "success",
		map[string]any{"onBoot": in.OnBoot, "order": in.Order, "up": in.Up, "down": in.Down, "dependsOn": len(in.DependsOn)}))
	_ = live.Publish(ctx, m.DB, "/proxmox/"+cluster)
	m.queueOperation(w, r, g, "config", "", options, "Set start order of "+guestName(g), saveDeps)
}

// RebootInput plans or starts a planned host reboot.
type RebootInput struct {
	DryRun  bool   `json:"dryRun"`
	Updates bool   `json:"updates"`
	Reason  string `json:"reason"`
	Confirm string `json:"confirm"`
	// BackupHours is how recent each running guest's backup must be;
	// 0 skips the check.
	BackupHours int `json:"backupHours"`
}

// RebootPlan is what a planned reboot will do. Problems can be accepted
// with a reason; Blockers cannot. HA lists the guests High Availability
// manages: the node goes into HA maintenance, so HA moves them, instead of
// WeManageIt shutting them down.
type RebootPlan struct {
	Node     string       `json:"node"`
	Shutdown []StartEntry `json:"shutdown"`
	Start    []StartEntry `json:"start"`
	HA       []StartEntry `json:"ha"`
	Checks   []string     `json:"checks"`
	Problems []string     `json:"problems"`
	Blockers []string     `json:"blockers"`
	Updates  bool         `json:"updates"`
}

func (m *Module) rebootPlan(ctx context.Context, cluster, node string, in RebootInput) (RebootPlan, error) {
	p := RebootPlan{Node: node, Shutdown: []StartEntry{}, Start: []StartEntry{}, HA: []StartEntry{}, Checks: []string{}, Problems: []string{}, Blockers: []string{}, Updates: in.Updates}
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return p, &provisionError{409, "Discover the cluster first"}
	}
	if !slices.ContainsFunc(inv.Nodes, func(n Node) bool { return n.Name == node }) {
		return p, &provisionError{404, "Node not found"}
	}
	deps, err := m.dependencies(ctx, cluster)
	if err != nil {
		return p, err
	}
	all, err := startEntries(inv, deps, nil)
	if err != nil {
		return p, &provisionError{409, err.Error()}
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return p, &provisionError{502, err.Error()}
	}
	ha := map[int]bool{}
	var resources []struct {
		SID string `json:"sid"`
	}
	if err := c.Get(ctx, "/cluster/ha/resources", &resources); err != nil {
		p.Blockers = append(p.Blockers, "Could not read which guests High Availability manages: "+err.Error())
	}
	for _, res := range resources {
		if kind, id, ok := strings.Cut(res.SID, ":"); ok && (kind == "vm" || kind == "ct") {
			if n, err := strconv.Atoi(id); err == nil {
				ha[n] = true
			}
		}
	}
	for _, e := range all {
		if e.Node == node && e.Status == "running" {
			if ha[e.VMID] {
				p.HA = append(p.HA, e)
			} else {
				p.Start = append(p.Start, e)
			}
		}
	}
	for i := len(p.Start) - 1; i >= 0; i-- {
		p.Shutdown = append(p.Shutdown, p.Start[i])
	}
	for _, n := range inv.Nodes {
		if n.Name == node && n.Status != "online" {
			p.Problems = append(p.Problems, node+" is "+firstNonEmpty(n.Status, "not online"))
		}
	}
	p.Checks = append(p.Checks, fmt.Sprintf("%s is online, with %d running guests", node, len(p.Start)+len(p.HA)))
	if len(p.HA) > 0 {
		p.Checks = append(p.Checks, fmt.Sprintf("High Availability manages %d of them: the node goes into HA maintenance so HA moves them, and leaves it afterwards", len(p.HA)))
	}
	// The host agent runs updates and HA maintenance: it must answer now.
	if in.Updates || len(p.HA) > 0 {
		s, _ := m.provisionSettings(ctx)
		server := m.nodeServer(s, cluster, node)
		switch {
		case server == "" || m.HostRun == nil:
			p.Blockers = append(p.Blockers, "Set a Server agent for "+node+" in the provisioning settings: updates and HA maintenance run through it")
		default:
			exit, _, err := m.nodeRun(ctx, server, "command -v apt-get >/dev/null && command -v ha-manager >/dev/null", 20)
			if err != nil || exit != 0 {
				p.Blockers = append(p.Blockers, "The Server agent on "+node+" did not answer, or lacks apt-get or ha-manager")
			} else {
				p.Checks = append(p.Checks, "The Server agent on "+node+" answers")
			}
		}
	}
	// Guests on this node that others elsewhere depend on stop them too.
	for _, e := range all {
		if e.Node == node {
			continue
		}
		for _, d := range e.DependsOn {
			if slices.ContainsFunc(p.Start, func(s StartEntry) bool { return s.VMID == d.DependsOn }) && e.Status == "running" {
				p.Checks = append(p.Checks, fmt.Sprintf("%s (%d) on %s depends on guest %d, which goes down", e.Name, e.VMID, e.Node, d.DependsOn))
			}
		}
	}
	if in.BackupHours > 0 && len(p.Start)+len(p.HA) > 0 {
		latest, errs := m.latestBackups(ctx, c, inv)
		p.Problems = append(p.Problems, errs...)
		limit := m.now().Add(-time.Duration(in.BackupHours) * time.Hour)
		for _, e := range append(slices.Clone(p.Start), p.HA...) {
			if t, ok := latest[e.VMID]; !ok || t.Before(limit) {
				p.Problems = append(p.Problems, fmt.Sprintf("%s (%d) has no backup from the last %d hours", e.Name, e.VMID, in.BackupHours))
			}
		}
		if len(errs) == 0 {
			p.Checks = append(p.Checks, fmt.Sprintf("Backups from the last %d hours checked", in.BackupHours))
		}
	}
	if err := m.clusterGuards(ctx, c, cluster, node, inv); err != nil {
		p.Blockers = append(p.Blockers, err.Error())
	}
	return p, nil
}

// clusterGuards refuse a reboot while the rest of the cluster is not
// healthy: another node offline or in maintenance, a reboot of another
// node queued or running, or the cluster below quorum.
func (m *Module) clusterGuards(ctx context.Context, c *Client, cluster, node string, inv Inventory) error {
	for _, n := range inv.Nodes {
		if n.Name != node && n.Status != "online" {
			return fmt.Errorf("%s is %s: reboot one node at a time, with the others online", n.Name, firstNonEmpty(n.Status, "not online"))
		}
	}
	for other := range m.inMaintenance(ctx, cluster) {
		if other != node {
			return fmt.Errorf("%s is in maintenance: reboot one node at a time", other)
		}
	}
	var busy string
	_ = m.DB.QueryRow(ctx, `SELECT target FROM proxmox_operations WHERE integration_id::text=$1 AND action IN ('node-reboot','node-power') AND target<>$2 AND status IN ('queued','running') LIMIT 1`,
		cluster, node).Scan(&busy)
	if busy != "" {
		return fmt.Errorf("A reboot of %s is queued or running: reboot one node at a time", busy)
	}
	var status []struct {
		Type    string `json:"type"`
		Quorate number `json:"quorate"`
	}
	if err := c.Get(ctx, "/cluster/status", &status); err != nil {
		return errors.New("Could not read the cluster's quorum: " + err.Error())
	}
	for _, s := range status {
		if s.Type == "cluster" && s.Quorate != 1 {
			return errors.New("The cluster is below quorum")
		}
	}
	return nil
}

// rebootGate asks the Change Calendar. A freeze always refuses; a reboot
// outside a maintenance window goes ahead only with a recorded reason.
func (m *Module) rebootGate(ctx context.Context, u platform.User, node, reason string) error {
	if m.ChangeGate == nil {
		return nil
	}
	err := m.ChangeGate(ctx, u, "proxmox.node.reboot", "Reboot "+node)
	if err == nil {
		return nil
	}
	var frozen interface{ Frozen() bool }
	if errors.As(err, &frozen) && frozen.Frozen() {
		return errors.New(err.Error() + ". A change freeze cannot be overridden")
	}
	if len(reason) >= 10 {
		return nil
	}
	return errors.New(err.Error() + ". Give a reason of 10 characters or more to go ahead outside a window")
}

// rebootGuards are checked again when a second administrator approves:
// the plan's blockers, any problem the request did not accept, and the
// Change Calendar.
func (m *Module) rebootGuards(ctx context.Context, u platform.User, cluster, node string, options map[string]any) error {
	updates, _ := options["updates"].(bool)
	reason, _ := options["reason"].(string)
	hours, _ := options["backupHours"].(float64)
	p, err := m.rebootPlan(ctx, cluster, node, RebootInput{Updates: updates, BackupHours: int(hours)})
	if err != nil {
		return err
	}
	if err := newProblems(p, options); err != nil {
		return err
	}
	return m.rebootGate(ctx, u, node, reason)
}

// newProblems refuses blockers, and problems the request did not record.
func newProblems(p RebootPlan, options map[string]any) error {
	if len(p.Blockers) > 0 {
		return errors.New(strings.Join(p.Blockers, "; "))
	}
	accepted := map[string]bool{}
	if list, ok := options["problems"].([]any); ok {
		for _, x := range list {
			if s, ok := x.(string); ok {
				accepted[s] = true
			}
		}
	}
	fresh := []string{}
	for _, pr := range p.Problems {
		if !accepted[pr] {
			fresh = append(fresh, pr)
		}
	}
	if len(fresh) > 0 {
		return errors.New("New problems since the request: " + strings.Join(fresh, "; "))
	}
	return nil
}

// latestBackups reads each guest's newest backup on the cluster's backup
// storage.
func (m *Module) latestBackups(ctx context.Context, c *Client, inv Inventory) (map[int]time.Time, []string) {
	out, errs := map[int]time.Time{}, []string{}
	seen := map[string]bool{}
	for _, s := range inv.Storage {
		if !slices.Contains(strings.Split(s.Content, ","), "backup") || s.Status != "available" || (s.Shared && seen[s.Name]) {
			continue
		}
		seen[s.Name] = true
		var content []struct {
			VolID string `json:"volid"`
			CTime number `json:"ctime"`
			VMID  number `json:"vmid"`
		}
		if err := c.Get(ctx, "/nodes/"+url.PathEscape(s.Node)+"/storage/"+url.PathEscape(s.Name)+"/content?content=backup", &content); err != nil {
			errs = append(errs, "Could not read backups on "+s.Name+": "+err.Error())
			continue
		}
		for _, a := range content {
			t := time.Unix(int64(a.CTime), 0).UTC()
			if t.After(out[int(a.VMID)]) {
				out[int(a.VMID)] = t
			}
		}
	}
	return out, errs
}

func (m *Module) planReboot(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RebootInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster, node := r.Context(), r.PathValue("id"), r.PathValue("node")
	if !nodeName.MatchString(node) {
		platform.Error(w, 404, "Node not found")
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.BackupHours < 0 || in.BackupHours > 24*30 || len(in.Reason) > 1000 {
		platform.Error(w, 400, "Backups are checked over 0 to 720 hours; keep the reason under 1,000 characters")
		return
	}
	p, err := m.rebootPlan(ctx, cluster, node, in)
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 500, "Could not plan the reboot")
		}
		return
	}
	if in.DryRun {
		platform.JSON(w, 200, p)
		return
	}
	if strings.TrimSpace(in.Confirm) != node {
		platform.Error(w, 400, "Type "+node+" to confirm")
		return
	}
	if len(p.Blockers) > 0 {
		platform.Error(w, 409, "The reboot cannot start: "+strings.Join(p.Blockers, "; "))
		return
	}
	if len(p.Problems) > 0 && len(in.Reason) < 10 {
		platform.Error(w, 409, "The checks found problems: "+strings.Join(p.Problems, "; ")+". Give a reason of 10 characters or more to go ahead")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	if err := m.rebootGate(ctx, u, node, in.Reason); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	// A second administrator approves, as for deleting a guest. The
	// problems accepted now are recorded: any other stops the reboot.
	id := platform.ID()
	options := map[string]any{"updates": in.Updates, "reason": in.Reason, "backupHours": in.BackupHours, "problems": p.Problems}
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,target,options,status,requested_by,requested_by_id,created_at)
 SELECT $1,$2::uuid,$3::text,0,'node',$3::text,'node-reboot',$3::text,$4,'approval',$5,$7,$6
 WHERE NOT EXISTS (SELECT 1 FROM proxmox_operations WHERE integration_id=$2::uuid AND action='node-reboot' AND target=$3::text AND status IN ('approval','queued','running'))`,
		id, cluster, node, options, u.Username, m.now(), u.ID); err != nil {
		platform.Error(w, 500, "Could not record the reboot")
		return
	}
	var mine bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_operations WHERE id::text=$1)`, id).Scan(&mine)
	if !mine {
		platform.Error(w, 409, "A reboot of "+node+" is already waiting or running")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.node.reboot", cluster+"/"+node, "success",
		map[string]any{"operation": id, "waiting": "second administrator", "reason": in.Reason, "updates": in.Updates, "problems": p.Problems}))
	_ = live.Publish(ctx, m.DB, "/proxmox/"+cluster+"/operations")
	platform.JSON(w, 202, Waiting{Operation: id, Status: "approval"})
}

// operationLabel and operationKey name an approved operation's execution.
func operationLabel(o Operation, g Guest) string {
	if o.Action == "node-reboot" {
		return "Planned reboot of " + o.Node
	}
	return fmt.Sprintf("Delete %s (%d)", guestName(g), g.VMID)
}

func operationKey(cluster string, o Operation) string {
	if o.Action == "node-reboot" {
		return "proxmox:" + cluster + ":node:" + o.Node
	}
	return fmt.Sprintf("proxmox:%s:%d", cluster, o.VMID)
}

// nodeUptime is a node's uptime in seconds, 0 when it does not answer.
func nodeUptime(ctx context.Context, c *Client, node string) float64 {
	var st struct {
		Uptime number `json:"uptime"`
	}
	if c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/status", &st) != nil {
		return 0
	}
	return float64(st.Uptime)
}

// runReboot is a planned host reboot's execution.
func (m *Module) runReboot(ctx context.Context, c *Client, cluster, operation, node string, options map[string]any, poll time.Duration, note func(string, ...any), out io.Writer) (err error) {
	updates, _ := options["updates"].(bool)
	reason, _ := options["reason"].(string)
	hours, _ := options["backupHours"].(float64)
	p, err := m.rebootPlan(ctx, cluster, node, RebootInput{Updates: updates, BackupHours: int(hours)})
	if err != nil {
		return err
	}
	// Checked again now: the cluster, the calendar and the plan may have
	// changed since the request.
	if err := newProblems(p, options); err != nil {
		return errors.New("Stopped before shutting anything down: " + err.Error())
	}
	if err := m.rebootGate(ctx, platform.User{Username: "Planned reboot", Role: "admin"}, node, reason); err != nil {
		return errors.New("Stopped before shutting anything down: " + err.Error())
	}
	if len(p.Problems) > 0 {
		note("Going ahead despite: %s (reason: %s).", strings.Join(p.Problems, "; "), reason)
	}
	for _, ch := range p.Checks {
		note("Check: %s.", ch)
	}
	// The node is held while the run lives: its alert waits and its guests
	// show planned down. The hold is always released at the end.
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_maintenance(integration_id,node,operation,reason,started_at,until) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT (integration_id,node) DO UPDATE SET operation=EXCLUDED.operation,reason=EXCLUDED.reason,started_at=EXCLUDED.started_at,until=EXCLUDED.until`,
		cluster, node, operation, reason, m.now(), m.now().Add(time.Hour)); err != nil {
		return errors.New("Could not hold the node's alerts")
	}
	holdCtx, stopHold := context.WithCancel(ctx)
	go func() {
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-holdCtx.Done():
				return
			case <-t.C:
				_, _ = m.DB.Exec(holdCtx, `UPDATE proxmox_maintenance SET until=$3 WHERE integration_id::text=$1 AND node=$2`, cluster, node, m.now().Add(time.Hour))
			}
		}
	}()
	defer func() {
		stopHold()
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM proxmox_maintenance WHERE integration_id::text=$1 AND node=$2`, cluster, node)
	}()
	server := ""
	if s, _ := m.provisionSettings(ctx); s.NodeServers != nil {
		server = m.nodeServer(s, cluster, node)
	}
	haScript := func(on bool) error {
		if m.HostRun == nil || server == "" {
			return errors.New("no Server agent is set for " + node)
		}
		exit, output, err := m.nodeRun(ctx, server, "ha-manager crm-command node-maintenance "+map[bool]string{true: "enable", false: "disable"}[on]+" '"+node+"'\n", 120)
		if err == nil && exit != 0 {
			err = fmt.Errorf("exit %d: %s", exit, tail(output))
		}
		return err
	}
	// After a failure past the first shutdown, the guests already stopped
	// are started again where possible, and HA maintenance is left.
	stopped := []StartEntry{}
	haOn, started := false, map[int]bool{}
	defer func() {
		if err == nil {
			return
		}
		done := context.WithoutCancel(ctx)
		for _, e := range stopped {
			if started[e.VMID] {
				continue
			}
			g := Guest{VMID: e.VMID, Node: e.Node, Type: e.Type, Name: e.Name}
			if s, serr := c.liveStatus(done, g); serr == nil && s.Status == "running" {
				continue
			}
			if serr := c.Post(done, guestPath(g)+"/status/start", url.Values{}, nil); serr != nil {
				note("Could not start %s (%d) again: %s", e.Name, e.VMID, serr.Error())
			} else {
				note("Started %s (%d) again after the failure.", e.Name, e.VMID)
			}
		}
		if haOn {
			if herr := haScript(false); herr != nil {
				note("Could not take %s out of HA maintenance: %s. Run ha-manager crm-command node-maintenance disable %s on it.", node, herr.Error(), node)
			}
		}
	}()
	step := func(what string, err error) error {
		if err != nil {
			return fmt.Errorf("Stopped at %s: %w", what, err)
		}
		return nil
	}
	if len(p.HA) > 0 {
		if err := haScript(true); err != nil {
			return step("HA maintenance", err)
		}
		haOn = true
		note("%s is in HA maintenance; High Availability moves its %d guests.", node, len(p.HA))
		if err := m.waitMoved(ctx, cluster, node, p.HA, poll); err != nil {
			return step("waiting for HA to move the guests", err)
		}
	}
	for _, e := range p.Shutdown {
		g := Guest{VMID: e.VMID, Node: e.Node, Type: e.Type, Name: e.Name}
		var upid string
		form := url.Values{"timeout": {strconv.Itoa(max(e.Down, 180))}}
		stopped = append(stopped, e)
		if err := c.Post(ctx, guestPath(g)+"/status/shutdown", form, &upid); err != nil {
			return step("shutting down "+guestName(g), err)
		}
		if err := m.follow(ctx, c, node, upid, time.Duration(max(e.Down, 180)+60)*time.Second, poll, note, out); err != nil {
			return step("shutting down "+guestName(g), err)
		}
		note("%s (%d) shut down.", e.Name, e.VMID)
	}
	if updates {
		if server == "" || m.HostRun == nil {
			return step("updates", errors.New("no Server agent is set for "+node+" in the provisioning settings"))
		}
		exit, output, err := m.nodeRun(ctx, server, "set -e\nexport DEBIAN_FRONTEND=noninteractive\napt-get update -q\napt-get -y -q dist-upgrade\n", 3600)
		if err != nil {
			return step("updates", err)
		}
		if exit != 0 {
			return step("updates", fmt.Errorf("exit %d: %s", exit, tail(output)))
		}
		note("Updates applied on %s.", node)
	}
	before := nodeUptime(ctx, c, node)
	rebootAt := m.now()
	if err := c.Post(ctx, "/nodes/"+url.PathEscape(node)+"/status", url.Values{"command": {"reboot"}}, nil); err != nil {
		return step("the reboot", err)
	}
	note("%s is rebooting.", node)
	if err := m.waitNode(ctx, c, node, before, poll); err != nil {
		return step("waiting for "+node, err)
	}
	note("%s is back online.", node)
	// Proxmox starts guests set to start on boot itself; wait for that.
	if m.waitStartAll(ctx, c, node, rebootAt, poll) {
		note("Proxmox's own start on boot finished.")
	}
	for _, e := range p.Start {
		g := Guest{VMID: e.VMID, Node: e.Node, Type: e.Type, Name: e.Name}
		for _, d := range e.DependsOn {
			if err := m.waitHealthy(ctx, c, cluster, d.DependsOn, time.Duration(d.WaitSeconds)*time.Second, poll); err != nil {
				return step(fmt.Sprintf("waiting for guest %d before %s", d.DependsOn, guestName(g)), err)
			}
		}
		if s, err := c.liveStatus(ctx, g); err == nil && s.Status == "running" {
			// Started by Proxmox on boot: that counts as done.
			started[e.VMID] = true
			note("%s (%d) is already running.", e.Name, e.VMID)
			continue
		}
		var upid string
		if err := c.Post(ctx, guestPath(g)+"/status/start", url.Values{}, &upid); err != nil {
			return step("starting "+guestName(g), err)
		}
		if err := m.follow(ctx, c, node, upid, 10*time.Minute, poll, note, out); err != nil {
			return step("starting "+guestName(g), err)
		}
		started[e.VMID] = true
		if err := m.waitHealthy(ctx, c, cluster, e.VMID, time.Duration(max(e.Up, 60))*time.Second+5*time.Minute, poll); err != nil {
			return step("checking "+guestName(g), err)
		}
		note("%s (%d) started and healthy.", e.Name, e.VMID)
	}
	if haOn {
		if err := haScript(false); err != nil {
			return step("leaving HA maintenance", err)
		}
		haOn = false
		note("%s left HA maintenance; HA may move its guests back.", node)
	}
	note("Planned reboot of %s finished: %d guests back.", node, len(p.Start))
	return nil
}

// waitMoved waits for High Availability to move guests off a node.
func (m *Module) waitMoved(ctx context.Context, cluster, node string, guests []StartEntry, poll time.Duration) error {
	deadline := m.now().Add(30 * time.Minute)
	for {
		inv, err := m.PollCluster(ctx, cluster, false)
		if err == nil && !slices.ContainsFunc(inv.Guests, func(g Guest) bool {
			return g.Node == node && slices.ContainsFunc(guests, func(e StartEntry) bool { return e.VMID == g.VMID })
		}) {
			return nil
		}
		if !m.now().Before(deadline) {
			return errors.New("High Availability did not move the guests within 30 minutes")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// waitNode waits for a rebooting node to come back: it answers with an
// uptime lower than before the reboot.
func (m *Module) waitNode(ctx context.Context, c *Client, node string, before float64, poll time.Duration) error {
	deadline := m.now().Add(30 * time.Minute)
	went := false
	for m.now().Before(deadline) {
		up := nodeUptime(ctx, c, node)
		switch {
		case up == 0:
			went = true
		case before > 0 && up < before, before == 0 && went && up < 600:
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
	return errors.New("the node did not come back within 30 minutes")
}

// waitStartAll waits for Proxmox's own start on boot (its startall task)
// to finish. It reports whether one ran; with none after three minutes,
// there is nothing to wait for.
func (m *Module) waitStartAll(ctx context.Context, c *Client, node string, since time.Time, poll time.Duration) bool {
	deadline, none := m.now().Add(15*time.Minute), m.now().Add(min(3*time.Minute, 90*poll))
	for m.now().Before(deadline) {
		var tasks []struct {
			Type      string `json:"type"`
			StartTime number `json:"starttime"`
			EndTime   number `json:"endtime"`
		}
		if c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/tasks?typefilter=startall&limit=5", &tasks) == nil {
			found := false
			for _, t := range tasks {
				if t.Type == "startall" && time.Unix(int64(t.StartTime), 0).After(since.Add(-time.Minute)) {
					found = true
					if t.EndTime > 0 {
						return true
					}
				}
			}
			if !found && !m.now().Before(none) {
				return false
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(poll):
		}
	}
	return false
}

// waitHealthy waits for a guest to run and, when its QEMU guest agent is
// on, to answer it.
func (m *Module) waitHealthy(ctx context.Context, c *Client, cluster string, vmid int, limit time.Duration, poll time.Duration) error {
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(inv.Guests, func(g Guest) bool { return g.VMID == vmid })
	if i < 0 {
		return fmt.Errorf("guest %d is not in the cluster", vmid)
	}
	g := inv.Guests[i]
	deadline := m.now().Add(limit)
	for {
		s, err := c.liveStatus(ctx, g)
		if err == nil && s.Status == "running" {
			if g.Type != "qemu" || s.Agent == 0 || c.Post(ctx, guestPath(g)+"/agent/ping", url.Values{}, nil) == nil {
				return nil
			}
		}
		if !m.now().Before(deadline) {
			return fmt.Errorf("%s is not healthy after %s", guestName(g), limit)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}
