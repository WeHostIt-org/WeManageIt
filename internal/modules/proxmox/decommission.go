package proxmox

// Decommission and orphan cleanup (Phase 3). Deleting a guest through
// Decommission first lists what refers to it, from each connected source:
// WeManageIt's own records (address registry, provisioning, start order,
// break-glass) and what other modules and plugins register as sources
// (DecommissionSources). Each item is kept or removed; removal happens
// after Proxmox deleted the guest and every result is recorded. A source
// that is not connected is listed as skipped. The orphan scan lists
// records whose guest no longer exists, with a reviewed cleanup and an
// alert that is off by default.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

// DecomItem is one thing that refers to a guest.
type DecomItem struct {
	// Key is unique within the checklist: source and id.
	Key    string `json:"key"`
	Source string `json:"source"`
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	VMID   int    `json:"vmid,omitempty"`
	// Removable is false where the item is removed in its own module;
	// Detail then says where.
	Removable bool `json:"removable"`
}

// DecomSource finds what refers to a guest. Find nil means the source is
// not connected; Orphans nil means it has no orphan scan.
type DecomSource struct {
	Name    string
	Find    func(ctx context.Context, cluster string, g Guest) ([]DecomItem, error)
	Remove  func(ctx context.Context, cluster string, item DecomItem) error
	Orphans func(ctx context.Context, cluster string, inv Inventory) ([]DecomItem, error)
}

// Checklist is a guest's decommission checklist.
type Checklist struct {
	Items   []DecomItem `json:"items"`
	Skipped []string    `json:"skipped"`
}

func (m *Module) registerDecommission(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/guests/{vmid}/decommission", m.decommissionList)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/decommission", m.decommission)
	mux.HandleFunc("GET /api/proxmox/{id}/orphans", m.orphanList)
	mux.HandleFunc("POST /api/proxmox/{id}/orphans/cleanup", m.orphanCleanup)
}

// sources are the built-in sources, then those other modules register.
func (m *Module) sources() []DecomSource {
	own := []DecomSource{
		{Name: "Address registry", Find: m.findAddresses, Remove: m.removeOwn, Orphans: m.orphanAddresses},
		{Name: "Provisioning", Find: m.findProvisioning, Remove: m.removeOwn, Orphans: m.orphanProvisioning},
		{Name: "Start order", Find: m.findDependencies, Remove: m.removeOwn, Orphans: m.orphanDependencies},
		{Name: "WeManageIt Server", Find: m.findServer},
	}
	return append(own, m.DecommissionSources...)
}

func itemKey(source, id string) string { return source + ":" + id }

func (m *Module) findAddresses(ctx context.Context, cluster string, g Guest) ([]DecomItem, error) {
	return m.ownItems(ctx, "Address registry", "address", `SELECT a.id::text,a.address,n.name,a.vmid FROM proxmox_addresses a JOIN proxmox_networks n ON n.id=a.network_id
 WHERE a.integration_id::text=$1 AND a.vmid=$2`, cluster, g.VMID)
}

func (m *Module) orphanAddresses(ctx context.Context, cluster string, inv Inventory) ([]DecomItem, error) {
	items, err := m.ownItems(ctx, "Address registry", "address", `SELECT a.id::text,a.address,n.name,a.vmid FROM proxmox_addresses a JOIN proxmox_networks n ON n.id=a.network_id
 WHERE a.integration_id::text=$1 AND a.vmid>0 AND $2=0 AND a.created_at < now()-interval '24 hours'`, cluster, 0)
	return m.missing(inv, items, err)
}

func (m *Module) findProvisioning(ctx context.Context, cluster string, g Guest) ([]DecomItem, error) {
	a, err := m.ownItems(ctx, "Provisioning", "profile", `SELECT p.id::text,'Profile '||COALESCE(f.name,'(removed)'),'Always removed with the guest',p.vmid FROM proxmox_guest_profiles p
 LEFT JOIN proxmox_profiles f ON f.id=p.profile_id WHERE p.integration_id::text=$1 AND p.vmid=$2`, cluster, g.VMID)
	if err != nil {
		return nil, err
	}
	b, err := m.ownItems(ctx, "Provisioning", "breakglass", `SELECT id::text,'Break-glass password','Always removed with the guest',vmid FROM proxmox_breakglass WHERE integration_id::text=$1 AND vmid=$2`, cluster, g.VMID)
	return append(a, b...), err
}

func (m *Module) orphanProvisioning(ctx context.Context, cluster string, inv Inventory) ([]DecomItem, error) {
	items, err := m.ownItems(ctx, "Provisioning", "profile", `SELECT p.id::text,'Profile binding of '||p.guest,'Bound to a guest that is gone',p.vmid FROM proxmox_guest_profiles p
 WHERE p.integration_id::text=$1 AND $2=0 AND p.created_at < now()-interval '24 hours'`, cluster, 0)
	a, err := m.missing(inv, items, err)
	if err != nil {
		return nil, err
	}
	more, err := m.ownItems(ctx, "Provisioning", "breakglass", `SELECT id::text,'Break-glass password of '||guest,'Sealed in WeManageIt',vmid FROM proxmox_breakglass WHERE integration_id::text=$1 AND $2=0 AND created_at < now()-interval '24 hours'`, cluster, 0)
	b, err := m.missing(inv, more, err)
	return append(a, b...), err
}

func (m *Module) findDependencies(ctx context.Context, cluster string, g Guest) ([]DecomItem, error) {
	return m.ownItems(ctx, "Start order", "dependency", `SELECT id::text,'Guest '||vmid||' waits for '||depends_on,'Start dependency',
 CASE WHEN vmid=$2 THEN vmid ELSE depends_on END FROM proxmox_dependencies WHERE integration_id::text=$1 AND (vmid=$2 OR depends_on=$2)`, cluster, g.VMID)
}

func (m *Module) orphanDependencies(ctx context.Context, cluster string, inv Inventory) ([]DecomItem, error) {
	all, err := m.ownItems(ctx, "Start order", "dependency", `SELECT id::text,'Guest '||vmid||' waits for '||depends_on,'Start dependency',vmid::bigint*1000000000+depends_on
 FROM proxmox_dependencies WHERE integration_id::text=$1 AND $2=0 AND created_at < now()-interval '24 hours'`, cluster, 0)
	if err != nil {
		return nil, err
	}
	have := map[int]bool{}
	for _, g := range inv.Guests {
		have[g.VMID] = true
	}
	out := []DecomItem{}
	for _, it := range all {
		a, b := it.VMID/1000000000, it.VMID%1000000000
		if !have[a] || !have[b] {
			it.VMID = a
			if have[a] {
				it.VMID = b
			}
			out = append(out, it)
		}
	}
	return out, nil
}

// findServer names the Server the inventory linked to the guest. It is
// removed under Servers, where its agent and history are handled.
func (m *Module) findServer(ctx context.Context, cluster string, g Guest) ([]DecomItem, error) {
	out := []DecomItem{}
	if l, ok := m.servers(ctx, cluster)[strconv.Itoa(g.VMID)]; ok {
		out = append(out, DecomItem{Key: itemKey("WeManageIt Server", l.ID), Kind: "server", ID: l.ID, Label: "Server " + l.Name, VMID: g.VMID,
			Detail: "Remove it under Servers once the guest is gone"})
	}
	return out, nil
}

// ownItems reads WeManageIt's own records: id, label, detail, vmid.
func (m *Module) ownItems(ctx context.Context, source, kind, query string, cluster string, vmid int) ([]DecomItem, error) {
	rows, err := m.DB.Query(ctx, query, cluster, vmid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DecomItem{}
	for rows.Next() {
		it := DecomItem{Source: source, Kind: kind, Removable: true}
		if rows.Scan(&it.ID, &it.Label, &it.Detail, &it.VMID) == nil {
			it.Key = itemKey(source, kind+"/"+it.ID)
			out = append(out, it)
		}
	}
	return out, rows.Err()
}

// missing keeps the items whose guest is not in the inventory.
func (m *Module) missing(inv Inventory, items []DecomItem, err error) ([]DecomItem, error) {
	if err != nil {
		return nil, err
	}
	out := []DecomItem{}
	for _, it := range items {
		if !slices.ContainsFunc(inv.Guests, func(g Guest) bool { return g.VMID == it.VMID }) {
			out = append(out, it)
		}
	}
	return out, nil
}

var ownTables = map[string]string{"address": "proxmox_addresses", "profile": "proxmox_guest_profiles", "breakglass": "proxmox_breakglass", "dependency": "proxmox_dependencies"}

// removeOwn removes one of WeManageIt's own records.
func (m *Module) removeOwn(ctx context.Context, cluster string, it DecomItem) error {
	table, ok := ownTables[it.Kind]
	if !ok {
		return errors.New("unknown record")
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM `+table+` WHERE id::text=$1 AND integration_id::text=$2`, it.ID, cluster)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("already gone")
	}
	return nil
}

func (m *Module) checklist(ctx context.Context, cluster string, g Guest) Checklist {
	out := Checklist{Items: []DecomItem{}, Skipped: []string{}}
	for _, s := range m.sources() {
		if s.Find == nil {
			out.Skipped = append(out.Skipped, s.Name+": not connected")
			continue
		}
		items, err := s.Find(ctx, cluster, g)
		if err != nil {
			out.Skipped = append(out.Skipped, s.Name+": "+clean(err.Error(), 200))
			continue
		}
		for _, it := range items {
			it.Source = s.Name
			if it.Key == "" {
				it.Key = itemKey(s.Name, it.ID)
			}
			if s.Remove == nil {
				it.Removable = false
			}
			out.Items = append(out.Items, it)
		}
	}
	return out
}

func (m *Module) decommissionList(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	platform.JSON(w, 200, m.checklist(r.Context(), r.PathValue("id"), g))
}

// DecommissionInput deletes a guest and removes the listed items.
type DecommissionInput struct {
	DeleteInput
	Remove []string `json:"remove"`
}

func (m *Module) decommission(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DecommissionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	list := m.checklist(r.Context(), r.PathValue("id"), g)
	chosen := []DecomItem{}
	for _, key := range in.Remove {
		i := slices.IndexFunc(list.Items, func(it DecomItem) bool { return it.Key == key })
		if i < 0 || !list.Items[i].Removable {
			platform.Error(w, 400, "Choose items from the checklist that can be removed here")
			return
		}
		chosen = append(chosen, list.Items[i])
	}
	// The deletion itself goes through every check of a delete; the items
	// are removed after Proxmox deleted the guest.
	m.deleteWith(w, r, g, in.DeleteInput, map[string]any{"decommission": chosen})
}

// removeItems removes a decommission's chosen items, after the guest is
// gone, and says how each went.
func (m *Module) removeItems(ctx context.Context, cluster string, raw any, note func(string, ...any)) {
	list, _ := raw.([]any)
	sources := m.sources()
	for _, x := range list {
		// The full stored item goes to its source, as the checklist had it.
		var it DecomItem
		if b, err := json.Marshal(x); err != nil || json.Unmarshal(b, &it) != nil {
			note("Kept an item that could not be read.")
			continue
		}
		i := slices.IndexFunc(sources, func(s DecomSource) bool { return s.Name == it.Source })
		if i < 0 || sources[i].Remove == nil {
			note("Kept %s (%s): its source is not connected now.", it.Label, it.Source)
			continue
		}
		if err := sources[i].Remove(ctx, cluster, it); err != nil {
			note("Could not remove %s (%s): %s.", it.Label, it.Source, clean(err.Error(), 200))
			continue
		}
		note("Removed %s (%s).", it.Label, it.Source)
	}
}

// Orphans are records whose guest is gone.
type Orphans struct {
	Items   []DecomItem `json:"items"`
	Skipped []string    `json:"skipped"`
}

// orphans lists records whose guest is gone. Records younger than a day
// and those of a provision still running are left out: their guest may
// not be in the inventory yet. fresh discovers the cluster first and
// refuses a scan the token cannot make: one that sees only some guests,
// or none while records exist, would call live guests' records orphans.
func (m *Module) orphans(ctx context.Context, cluster string, fresh bool) (Orphans, error) {
	out := Orphans{Items: []DecomItem{}, Skipped: []string{}}
	var inv Inventory
	var err error
	if fresh {
		inv, err = m.PollCluster(ctx, cluster, true)
	} else {
		inv, err = m.Inventory(ctx, cluster)
	}
	if err != nil {
		return out, &provisionError{409, "Discover the cluster first"}
	}
	if fresh {
		c, _, err := m.Connect(ctx, cluster)
		if err != nil {
			return out, &provisionError{502, err.Error()}
		}
		if err := seesAll(ctx, c); err != nil {
			return out, &provisionError{409, err.Error()}
		}
	}
	busy := map[int]bool{}
	if rows, err := m.DB.Query(ctx, `SELECT vmid FROM proxmox_provisions WHERE integration_id::text=$1 AND status IN ('queued','running')`, cluster); err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				busy[id] = true
			}
		}
		rows.Close()
	}
	defer func() {
		out.Items = slices.DeleteFunc(out.Items, func(it DecomItem) bool { return busy[it.VMID] })
	}()
	for _, s := range m.sources() {
		if s.Orphans == nil {
			out.Skipped = append(out.Skipped, s.Name+": no orphan scan")
			continue
		}
		items, err := s.Orphans(ctx, cluster, inv)
		if err != nil {
			out.Skipped = append(out.Skipped, s.Name+": "+clean(err.Error(), 200))
			continue
		}
		if fresh && len(inv.Guests) == 0 && len(items) > 0 {
			return out, &provisionError{409, "Proxmox shows no guests while records exist: the token may not see them, so nothing is removed"}
		}
		for _, it := range items {
			it.Source = s.Name
			if it.Key == "" {
				it.Key = itemKey(s.Name, it.ID)
			}
			if s.Remove == nil {
				it.Removable = false
			}
			out.Items = append(out.Items, it)
		}
	}
	return out, nil
}

// seesAll checks the token may audit every guest.
func seesAll(ctx context.Context, c *Client) error {
	var perms map[string]map[string]number
	if err := c.Get(ctx, "/access/permissions", &perms); err != nil {
		return errors.New("Could not read the token's permissions: " + err.Error())
	}
	for _, p := range []string{"/", "/vms"} {
		if perms[p]["VM.Audit"] == 1 {
			return nil
		}
	}
	return errors.New("The Proxmox token sees only some guests (it lacks VM.Audit on /vms), so records of guests it cannot see would look orphaned; nothing is removed")
}

func (m *Module) orphanList(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	o, err := m.orphans(r.Context(), r.PathValue("id"), false)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, o)
}

// OrphanCleanup removes reviewed orphans. BreakGlass confirms, on its
// own, removing break-glass passwords: they may be the only way in.
type OrphanCleanup struct {
	Remove     []string `json:"remove"`
	Confirm    string   `json:"confirm"`
	BreakGlass bool     `json:"breakGlass"`
}

func (m *Module) orphanCleanup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in OrphanCleanup
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&name) != nil {
		platform.Error(w, 404, "Integration not found")
		return
	}
	if strings.TrimSpace(in.Confirm) != name {
		platform.Error(w, 400, "Type "+name+" to confirm")
		return
	}
	if len(in.Remove) == 0 || len(in.Remove) > 500 {
		platform.Error(w, 400, "Choose 1 to 500 orphans")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, platform.CurrentUser(r), "proxmox.orphans.cleanup", "Clean up orphans on "+name); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	// Only what the scan finds now is removed: a record whose guest came
	// back is no orphan.
	found, err := m.orphans(ctx, cluster, true)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	for _, key := range in.Remove {
		if i := slices.IndexFunc(found.Items, func(it DecomItem) bool { return it.Key == key }); i >= 0 && found.Items[i].Kind == "breakglass" && !in.BreakGlass {
			platform.Error(w, 400, "Confirm removing break-glass passwords on their own: they may be the only way into a guest")
			return
		}
	}
	sources := m.sources()
	results := []string{}
	removed := 0
	for _, key := range in.Remove {
		i := slices.IndexFunc(found.Items, func(it DecomItem) bool { return it.Key == key })
		if i < 0 || !found.Items[i].Removable {
			results = append(results, key+": not an orphan now")
			continue
		}
		it := found.Items[i]
		s := sources[slices.IndexFunc(sources, func(s DecomSource) bool { return s.Name == it.Source })]
		if err := s.Remove(ctx, cluster, it); err != nil {
			results = append(results, it.Label+": "+clean(err.Error(), 200))
			continue
		}
		removed++
		results = append(results, it.Label+": removed")
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.orphans.cleanup", cluster, "success", map[string]any{"removed": removed, "results": results}))
	if removed > 0 {
		m.orphanAlert(ctx, cluster, name)
	}
	platform.JSON(w, 200, CleanupResult{Removed: removed, Results: results})
}

// CleanupResult says what an orphan cleanup removed.
type CleanupResult struct {
	Removed int      `json:"removed"`
	Results []string `json:"results"`
}

// orphanAlert raises or resolves the orphan alert (info), when on.
func (m *Module) orphanAlert(ctx context.Context, cluster, name string) {
	if m.Alert == nil {
		return
	}
	s, err := m.guestSettings(ctx)
	if err != nil {
		return
	}
	n := 0
	if s.OrphanAlert {
		if o, err := m.orphans(ctx, cluster, false); err == nil {
			n = len(o.Items)
		}
	}
	_ = m.Alert(ctx, "proxmox-orphans:"+cluster, cluster, name, "info", strconv.Itoa(n)+" records on "+name+" refer to guests that are gone",
		"Review them under Proxmox, Orphans.", n > 0)
}
