package devices

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Device is one row of the list: who and what it is, and how it stands.
type Device struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Profile   string `json:"profile"`
	Ownership string `json:"ownership"`
	// User is who works on it, when somebody is assigned.
	User     string   `json:"user"`
	UserID   string   `json:"userId"`
	Location string   `json:"location"`
	Tags     []string `json:"tags"`
	// State is waiting (for approval), online, away or revoked.
	State    string    `json:"state"`
	LastSeen time.Time `json:"lastSeen"`
	OSFamily string    `json:"osFamily"`
	System   string    `json:"system"`
	Form     string    `json:"form"`
	Vendor   string    `json:"vendor"`
	Model    string    `json:"model"`
	Serial   string    `json:"serial"`

	DiskEncryption string `json:"diskEncryption"`
	SecureBoot     string `json:"secureBoot"`
	RestartNeeded  bool   `json:"restartNeeded"`

	// Updates and Security are nil until its updates were checked.
	Updates   *int       `json:"updates"`
	Security  *int       `json:"security"`
	CheckedAt *time.Time `json:"checkedAt"`

	InventoryAt *time.Time `json:"inventoryAt"`
	// Problem is why the last inventory failed; Wanted that a new one is
	// waiting for the device to connect.
	Problem string `json:"problem"`
	Wanted  bool   `json:"wanted"`

	Violations int    `json:"violations"`
	Unknowns   int    `json:"unknowns"`
	Version    int    `json:"version"`
	CanManage  bool   `json:"canManage"`
	Groups     []Name `json:"groups"`
	// Support is until when Microsoft updates it; nil for what is not
	// Windows.
	Support *Support `json:"support"`
}

// Name is something by its name.
type Name struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Detail is one device with everything read from it.
type Detail struct {
	Device
	Inventory    *agentprotocol.DeviceInventoryReport `json:"inventory"`
	Capabilities *agentprotocol.DeviceCapabilities    `json:"capabilities"`
	Policies     []Result                             `json:"policies"`
	Assists      []Assist                             `json:"assists"`
	// AssistProblem is why remote assistance cannot be asked for now, or "".
	AssistProblem string `json:"assistProblem"`
}

const deviceColumns = `a.id::text,e.name,a.profile,COALESCE(d.ownership,'company'),COALESCE(u.username,''),COALESCE(d.user_id::text,''),COALESCE(d.location,''),e.tags,
 CASE WHEN a.revoked THEN 'revoked' WHEN NOT a.approved THEN 'waiting' WHEN a.last_seen>now()-CASE WHEN a.mode='async' THEN make_interval(secs => a.checkin_seconds*2+60) ELSE interval '60 seconds' END THEN 'online' ELSE 'away' END,
 a.last_seen,COALESCE(d.os_family,''),COALESCE(d.inventory->'system'->>'name',''),COALESCE(d.inventory->'hardware'->>'form',''),COALESCE(d.inventory->'hardware'->>'vendor',''),
 COALESCE(d.inventory->'hardware'->>'model',''),COALESCE(d.inventory->'hardware'->>'serial',''),COALESCE(d.inventory->'security'->>'diskEncryption','unknown'),COALESCE(d.inventory->'security'->>'secureBoot','unknown'),
 COALESCE((c.result->>'rebootRequired')::boolean,false) OR COALESCE((d.inventory->'system'->>'restartNeeded')::boolean,false),
 CASE WHEN c.result IS NOT NULL AND COALESCE(c.result->>'error','')='' THEN jsonb_array_length(COALESCE(NULLIF(c.result->'updates','null'::jsonb),'[]'::jsonb)) END,
 CASE WHEN COALESCE(c.result->>'error','')='' THEN (c.result->>'security')::integer END,c.checked_at,
 d.inventory_at,COALESCE(d.problem,''),COALESCE(d.wanted_at>COALESCE(d.inventory_at,'-infinity'),false),
 (SELECT count(*) FROM device_policy_results p WHERE p.environment_id=a.id AND p.state='violation'),(SELECT count(*) FROM device_policy_results p WHERE p.environment_id=a.id AND p.state='unknown'),
 COALESCE(d.version,0),d.inventory->'windows'`

const deviceTables = ` FROM agents a JOIN environments e ON e.id=a.id AND e.kind<>'kubernetes' LEFT JOIN devices d ON d.environment_id=a.id
 LEFT JOIN users u ON u.id=d.user_id LEFT JOIN host_update_checks c ON c.environment_id=a.id `

func (m *Module) scanDevice(row pgx.Row) (Device, error) {
	d := Device{Groups: []Name{}}
	var windows *agentprotocol.DeviceWindows
	err := row.Scan(&d.ID, &d.Name, &d.Profile, &d.Ownership, &d.User, &d.UserID, &d.Location, &d.Tags, &d.State, &d.LastSeen, &d.OSFamily, &d.System, &d.Form, &d.Vendor, &d.Model, &d.Serial,
		&d.DiskEncryption, &d.SecureBoot, &d.RestartNeeded, &d.Updates, &d.Security, &d.CheckedAt, &d.InventoryAt, &d.Problem, &d.Wanted, &d.Violations, &d.Unknowns, &d.Version, &windows)
	if windows != nil {
		s := supportOf(windows, m.now())
		d.Support = &s
	}
	return d, err
}

func (m *Module) serveList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+deviceColumns+deviceTables+` ORDER BY lower(e.name),a.id`)
	if err != nil {
		answer(w, err)
		return
	}
	see, change := reach(r, "read"), reach(r, "write")
	out := []Device{}
	at := map[string]int{}
	for rows.Next() {
		d, err := m.scanDevice(rows)
		if err != nil {
			rows.Close()
			answer(w, err)
			return
		}
		if see(d.ID) {
			d.CanManage = change(d.ID)
			at[d.ID] = len(out)
			out = append(out, d)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		answer(w, err)
		return
	}
	groups, err := m.groups(ctx, see)
	if err != nil {
		answer(w, err)
		return
	}
	for _, g := range groups {
		for _, id := range g.members {
			if i, ok := at[id]; ok {
				out[i].Groups = append(out[i].Groups, Name{ID: g.ID, Name: g.Name})
			}
		}
	}
	platform.JSON(w, 200, out)
}

// find reads a device the caller reaches at a level; others are missing.
func (m *Module) find(r *http.Request, level string) (Device, error) {
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) || !reach(r, "read")(id) {
		return Device{}, errMissing
	}
	d, err := m.scanDevice(m.DB.QueryRow(r.Context(), `SELECT `+deviceColumns+deviceTables+` WHERE a.id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, errMissing
	}
	if err != nil {
		return d, err
	}
	d.CanManage = reach(r, "write")(id)
	if level == "write" && !d.CanManage {
		return d, &problem{status: 403, text: "You may see this device but not manage it"}
	}
	return d, nil
}

func (m *Module) serveOne(w http.ResponseWriter, r *http.Request) {
	out, err := m.detail(r)
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) detail(r *http.Request) (Detail, error) {
	ctx := r.Context()
	d, err := m.find(r, "read")
	if err != nil {
		return Detail{}, err
	}
	out := Detail{Device: d}
	if err := m.DB.QueryRow(ctx, `SELECT inventory,capabilities FROM devices WHERE environment_id=$1::uuid`, d.ID).Scan(&out.Inventory, &out.Capabilities); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	// Who is signed in, and when, is for the people who manage the device.
	if out.Inventory != nil && !d.CanManage {
		out.Inventory.Sessions = []agentprotocol.DeviceSession{}
		if out.Inventory.Windows != nil {
			out.Inventory.Windows.Administrators = nil
		}
	}
	groups, err := m.groups(ctx, reach(r, "read"))
	if err != nil {
		return out, err
	}
	for _, g := range groups {
		if slices.Contains(g.members, d.ID) {
			out.Groups = append(out.Groups, Name{ID: g.ID, Name: g.Name})
		}
	}
	if out.Policies, err = m.results(ctx, d.ID); err != nil {
		return out, err
	}
	out.Assists = []Assist{}
	if d.CanManage {
		if out.Assists, err = m.assists(ctx, d.ID, platform.CurrentUser(r)); err != nil {
			return out, err
		}
		s, err := m.settings(ctx)
		if err != nil {
			return out, err
		}
		out.AssistProblem = m.assistProblem(ctx, s, d, out.Capabilities)
	}
	return out, nil
}

// DeviceInput is what people write down about a device.
type DeviceInput struct {
	Ownership string `json:"ownership"`
	UserID    string `json:"userId"`
	Location  string `json:"location"`
	Version   int    `json:"version"`
}

func (m *Module) serveUpdate(w http.ResponseWriter, r *http.Request) {
	d, err := m.find(r, "write")
	if err != nil {
		answer(w, err)
		return
	}
	var in DeviceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Location = clean(in.Location, 120)
	switch {
	case in.Ownership != "company" && in.Ownership != "personal":
		err = bad("A device belongs to the company or is personal")
	case in.UserID != "" && !uuidPattern.MatchString(in.UserID):
		err = bad("Choose a person")
	}
	if err != nil {
		answer(w, err)
		return
	}
	// Only an administrator takes a personal device's protections away.
	if d.Ownership == "personal" && in.Ownership != "personal" && platform.CurrentUser(r).Role != "admin" {
		answer(w, &problem{status: 403, text: "Only an administrator makes a personal device the company's"})
		return
	}
	ctx := r.Context()
	if in.UserID != "" {
		var ok bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1::uuid)`, in.UserID).Scan(&ok); err != nil || !ok {
			answer(w, bad("That person no longer has an account"))
			return
		}
	}
	tag, err := m.DB.Exec(ctx, `INSERT INTO devices(environment_id,ownership,user_id,location) SELECT $1::uuid,$2,NULLIF($3,'')::uuid,$4 WHERE $5=0 ON CONFLICT(environment_id) DO NOTHING`, d.ID, in.Ownership, in.UserID, in.Location, in.Version)
	if err == nil && tag.RowsAffected() == 0 {
		if tag, err = m.DB.Exec(ctx, `UPDATE devices SET ownership=$2,user_id=NULLIF($3,'')::uuid,location=$4,version=version+1 WHERE environment_id=$1::uuid AND version=$5`, d.ID, in.Ownership, in.UserID, in.Location, in.Version); err == nil && tag.RowsAffected() == 0 {
			err = errStale
		}
	}
	if err == nil && in.Ownership == "personal" {
		// What a company device reported beyond a personal one's share goes
		// now, not at its next report.
		err = m.forgetPrivate(ctx, d.ID)
	}
	if err != nil {
		answer(w, err)
		return
	}
	if in.Ownership != d.Ownership {
		if err := m.ownershipChanged(context.WithoutCancel(ctx), d.ID, in.Ownership == "personal"); err != nil {
			slog.ErrorContext(ctx, "Devices: work waiting for a personal device could not be cancelled; it is refused when it starts", "device", d.ID, "error", err)
		}
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "device.update", d.ID, "success", map[string]any{"ownership": in.Ownership, "user": in.UserID, "location": in.Location, "before": map[string]any{"ownership": d.Ownership, "user": d.UserID, "location": d.Location}}))
	if err := m.evaluate(ctx, []string{d.ID}); err != nil {
		slog.ErrorContext(ctx, "Devices: policies could not be checked", "device", d.ID, "error", err)
	}
	m.serveOne(w, r)
}

// ownershipChanged cancels what waits for a device that became personal, and
// tells its agent, which otherwise learns it when it is read next.
func (m *Module) ownershipChanged(ctx context.Context, id string, personal bool) error {
	var err error
	if personal {
		_, err = m.DB.Exec(ctx, `UPDATE device_patch_targets t SET status='skipped',message=$2,changed_at=$3 FROM device_patch_runs r
 WHERE r.id=t.run_id AND r.status IN ('approval','active') AND t.environment_id=$1::uuid AND t.status='pending'`, id, notPatched, m.now())
		if m.Personal != nil {
			err = errors.Join(err, m.Personal(ctx, id))
		}
	}
	if m.Ask != nil && m.reachable(ctx, id) {
		go func() {
			ctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			if err := m.Ask(ctx, id, agentprotocol.DeviceOwnershipWrite, agentprotocol.DeviceOwnership{Personal: personal}, nil); err != nil {
				slog.InfoContext(ctx, "Devices: the agent was not told who owns the device", "device", id, "error", err)
			}
		}()
	}
	return err
}

// forgetPrivate removes what Core does not keep about a personal device.
func (m *Module) forgetPrivate(ctx context.Context, id string) error {
	var inv *agentprotocol.DeviceInventoryReport
	if err := m.DB.QueryRow(ctx, `SELECT inventory FROM devices WHERE environment_id=$1::uuid`, id).Scan(&inv); err != nil || inv == nil {
		return err
	}
	keepPrivate(inv)
	raw, _ := json.Marshal(inv)
	_, err := m.DB.Exec(ctx, `UPDATE devices SET inventory=$2::jsonb WHERE environment_id=$1::uuid`, id, string(raw))
	return err
}

// keepPrivate drops what Core never stores about a personal device, even if
// its agent sends it: who is signed in or administers it, its addresses and
// its services.
func keepPrivate(inv *agentprotocol.DeviceInventoryReport) {
	inv.Sessions, inv.Interfaces, inv.Services = []agentprotocol.DeviceSession{}, []agentprotocol.DeviceInterface{}, []agentprotocol.DeviceService{}
	if inv.Windows != nil {
		inv.Windows.Administrators = nil
	}
	for _, s := range []string{agentprotocol.ShareSessions, agentprotocol.ShareNetwork, agentprotocol.ShareServices} {
		if !slices.Contains(inv.Withheld, s) {
			inv.Withheld = append(inv.Withheld, s)
		}
	}
	slices.Sort(inv.Withheld)
}

// serveRefresh reads the device now, or as soon as it connects.
func (m *Module) serveRefresh(w http.ResponseWriter, r *http.Request) {
	d, err := m.find(r, "write")
	if err == nil && (d.State == "revoked" || d.State == "waiting") {
		err = clash("The device is not approved, so Core asks it nothing")
	}
	ctx := r.Context()
	if err == nil {
		_, err = m.DB.Exec(ctx, `INSERT INTO devices(environment_id,wanted_at) VALUES($1::uuid,$2) ON CONFLICT(environment_id) DO UPDATE SET wanted_at=EXCLUDED.wanted_at,tried_at=NULL`, d.ID, m.now())
	}
	if err != nil {
		answer(w, err)
		return
	}
	if m.reachable(ctx, d.ID) {
		if err := m.collect(ctx, d.ID); err != nil {
			answer(w, &problem{status: 502, text: err.Error()})
			return
		}
	} else if m.Wake != nil {
		_ = m.Wake(ctx, d.ID)
	}
	m.serveOne(w, r)
}

// reachable is a device that answers now, not at its next check-in.
func (m *Module) reachable(ctx context.Context, id string) bool {
	return m.Online != nil && m.Online(ctx, id) && (m.Asleep == nil || !m.Asleep(ctx, id))
}

// collect reads a device's capabilities and inventory and stores them.
func (m *Module) collect(ctx context.Context, id string) error {
	if m.Ask == nil {
		return errors.New("Agents are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	now := m.now()
	var caps agentprotocol.DeviceCapabilities
	var inv agentprotocol.DeviceInventoryReport
	err := m.Ask(ctx, id, agentprotocol.DeviceCapabilitiesRead, nil, &caps)
	if err == nil {
		m.tellOwnership(ctx, id, caps)
		err = m.Ask(ctx, id, agentprotocol.DeviceInventoryRead, nil, &inv)
	}
	if err != nil {
		text := clean(err.Error(), 300)
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO devices(environment_id,tried_at,problem) VALUES($1::uuid,$2,$3) ON CONFLICT(environment_id) DO UPDATE SET tried_at=EXCLUDED.tried_at,problem=EXCLUDED.problem`, id, now, text)
		return errors.New(text)
	}
	var ownership string
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE((SELECT ownership FROM devices WHERE environment_id=$1::uuid),'company')`, id).Scan(&ownership); err != nil {
		return err
	}
	tidyCapabilities(&caps)
	tidy(&inv, now)
	if ownership == "personal" {
		keepPrivate(&inv)
	}
	rawInv, _ := json.Marshal(inv)
	rawCaps, _ := json.Marshal(caps)
	if _, err := m.DB.Exec(ctx, `INSERT INTO devices(environment_id,os_family,inventory,inventory_at,capabilities,tried_at) VALUES($1::uuid,$2,$3::jsonb,$4,$5::jsonb,$4)
 ON CONFLICT(environment_id) DO UPDATE SET os_family=EXCLUDED.os_family,inventory=EXCLUDED.inventory,inventory_at=EXCLUDED.inventory_at,capabilities=EXCLUDED.capabilities,tried_at=EXCLUDED.tried_at,problem=''`,
		id, inv.OSFamily, string(rawInv), now, string(rawCaps)); err != nil {
		return err
	}
	// It may have become somebody's own while it was being read.
	var personal bool
	if err := m.DB.QueryRow(ctx, `SELECT ownership='personal' FROM devices WHERE environment_id=$1::uuid`, id).Scan(&personal); err != nil {
		return err
	}
	if personal && ownership != "personal" {
		if err := m.forgetPrivate(ctx, id); err != nil {
			return err
		}
	}
	return m.evaluate(ctx, []string{id})
}

// tellOwnership tells an agent whether its device is personal when it holds
// something else. An agent that predates this is not asked.
func (m *Module) tellOwnership(ctx context.Context, id string, caps agentprotocol.DeviceCapabilities) {
	var personal bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM devices WHERE environment_id=$1::uuid AND ownership='personal')`, id).Scan(&personal); err != nil || personal == caps.Personal ||
		!slices.ContainsFunc(caps.Commands, func(c agentprotocol.DeviceCapability) bool { return c.Command == agentprotocol.DeviceOwnershipWrite }) {
		return
	}
	if err := m.Ask(ctx, id, agentprotocol.DeviceOwnershipWrite, agentprotocol.DeviceOwnership{Personal: personal}, nil); err != nil {
		slog.WarnContext(ctx, "Devices: the agent was not told who owns the device", "device", id, "error", err)
	}
}

func cut[T any](list []T, max int) ([]T, bool) {
	if list == nil {
		return []T{}, false
	}
	if len(list) > max {
		return list[:max], true
	}
	return list, false
}

func oneOf(s, otherwise string, allowed ...string) string {
	if slices.Contains(allowed, s) {
		return s
	}
	return otherwise
}

func tidyCapabilities(c *agentprotocol.DeviceCapabilities) {
	c.OSFamily, c.Architecture, c.Packaging = clean(c.OSFamily, 40), clean(c.Architecture, 40), clean(c.Packaging, 40)
	c.Profile = oneOf(c.Profile, agentprotocol.ProfileServer, agentprotocol.ProfileServer, agentprotocol.ProfileWorkstation)
	c.Shares, _ = cut(c.Shares, 50)
	c.Commands, _ = cut(c.Commands, 100)
	for i := range c.Shares {
		c.Shares[i] = clean(c.Shares[i], 40)
	}
	for i := range c.Commands {
		x := &c.Commands[i]
		x.Command, x.Reason = clean(x.Command, 60), clean(x.Reason, 300)
	}
}

// tidy bounds and cleans what a device says about itself: it is shown to
// people, and a device is not trusted to be well behaved.
func tidy(inv *agentprotocol.DeviceInventoryReport, now time.Time) {
	const max = agentprotocol.MaxDeviceText
	inv.CollectedAt = now
	inv.OSFamily = clean(inv.OSFamily, 40)
	inv.Profile = oneOf(inv.Profile, agentprotocol.ProfileServer, agentprotocol.ProfileServer, agentprotocol.ProfileWorkstation)
	s, h := &inv.System, &inv.Hardware
	for _, p := range []*string{&s.Name, &s.Distribution, &s.Version, &s.Kernel, &s.Architecture, &h.Vendor, &h.Model, &h.Serial, &h.CPU} {
		*p = clean(*p, max)
	}
	h.Form = oneOf(h.Form, "", "laptop", "desktop", "server", "virtual")
	inv.Security.DiskEncryption = oneOf(inv.Security.DiskEncryption, "unknown", "on", "off", "partial")
	inv.Security.SecureBoot = oneOf(inv.Security.SecureBoot, "unknown", "on", "off")
	var more [6]bool
	s.RestartWhy, _ = cut(s.RestartWhy, 20)
	for i := range s.RestartWhy {
		s.RestartWhy[i] = clean(s.RestartWhy[i], max)
	}
	h.Disks, more[0] = cut(h.Disks, agentprotocol.MaxDeviceDisks)
	for i := range h.Disks {
		h.Disks[i].Name, h.Disks[i].Model = clean(h.Disks[i].Name, max), clean(h.Disks[i].Model, max)
	}
	if h.Battery != nil {
		h.Battery.State = clean(h.Battery.State, 40)
	}
	inv.Interfaces, more[1] = cut(inv.Interfaces, agentprotocol.MaxDeviceNICs)
	for i := range inv.Interfaces {
		n := &inv.Interfaces[i]
		n.Name, n.MAC = clean(n.Name, 60), clean(n.MAC, 60)
		n.Addresses, _ = cut(n.Addresses, 100)
		for j := range n.Addresses {
			n.Addresses[j] = clean(n.Addresses[j], 60)
		}
	}
	inv.Packages, more[2] = cut(inv.Packages, agentprotocol.MaxDevicePackages)
	for i := range inv.Packages {
		inv.Packages[i].Name, inv.Packages[i].Version = clean(inv.Packages[i].Name, max), clean(inv.Packages[i].Version, max)
		inv.Packages[i].Publisher = clean(inv.Packages[i].Publisher, max)
	}
	inv.Services, more[3] = cut(inv.Services, agentprotocol.MaxDeviceServices)
	for i := range inv.Services {
		x := &inv.Services[i]
		x.Name, x.Title, x.Account = clean(x.Name, max), clean(x.Title, max), clean(x.Account, max)
	}
	inv.Sessions, more[4] = cut(inv.Sessions, agentprotocol.MaxDeviceSessions)
	for i := range inv.Sessions {
		inv.Sessions[i].User = clean(inv.Sessions[i].User, 120)
		inv.Sessions[i].Kind = oneOf(inv.Sessions[i].Kind, "terminal", "graphical", "terminal", "remote")
	}
	inv.Withheld, _ = cut(inv.Withheld, 50)
	for i := range inv.Withheld {
		inv.Withheld[i] = clean(inv.Withheld[i], 40)
	}
	if inv.Windows != nil {
		tidyWindows(inv.Windows)
	}
	inv.Attributes, more[5] = tidyMap(inv.Attributes)
	inv.Errors, _ = tidyMap(inv.Errors)
	inv.Truncated = inv.Truncated || slices.Contains(more[:], true)
}

func tidyMap(in map[string]string) (map[string]string, bool) {
	out := map[string]string{}
	for k, v := range in {
		if len(out) >= 100 {
			return out, true
		}
		if k = clean(k, 60); k != "" {
			out[k] = clean(v, agentprotocol.MaxDeviceText)
		}
	}
	return out, false
}

// retry is how long a device that did not answer is left alone.
const retry = 15 * time.Minute

// dueInventories lists the devices to read again: those whose inventory is
// old, and those somebody asked for.
func (m *Module) dueInventories(ctx context.Context, hours int) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT a.id::text FROM agents a JOIN environments e ON e.id=a.id AND e.kind<>'kubernetes' LEFT JOIN devices d ON d.environment_id=a.id
 WHERE a.approved AND NOT a.revoked AND (d.inventory_at IS NULL OR d.inventory_at<$1::timestamptz-make_interval(hours=>$2) OR d.wanted_at>d.inventory_at)
 AND (d.tried_at IS NULL OR d.tried_at<$1::timestamptz-$3::interval) ORDER BY d.wanted_at DESC NULLS LAST,d.inventory_at NULLS FIRST LIMIT 200`, m.now(), hours, retry.String())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// catchUp reads due devices. One that is asleep is asked to stay connected
// at its next check-in, and is read on a later round.
func (m *Module) catchUp(ctx context.Context) error {
	s, err := m.settings(ctx)
	if err != nil {
		return err
	}
	due, err := m.dueInventories(ctx, s.InventoryHours)
	if err != nil {
		return err
	}
	for _, id := range due {
		if m.Online == nil || !m.Online(ctx, id) {
			continue
		}
		if m.Asleep != nil && m.Asleep(ctx, id) {
			if m.Wake != nil {
				_ = m.Wake(ctx, id)
			}
			continue
		}
		// Claimed in the database first, so a slow device is asked once.
		tag, err := m.DB.Exec(ctx, `INSERT INTO devices(environment_id,tried_at) VALUES($1::uuid,$2) ON CONFLICT(environment_id) DO UPDATE SET tried_at=EXCLUDED.tried_at WHERE devices.tried_at IS NULL OR devices.tried_at<$2::timestamptz-$3::interval`, id, m.now(), retry.String())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		select {
		case m.busy <- struct{}{}:
		default:
			_, _ = m.DB.Exec(ctx, `UPDATE devices SET tried_at=NULL WHERE environment_id=$1::uuid`, id)
			return nil
		}
		go func() {
			defer func() { <-m.busy }()
			if err := m.collect(ctx, id); err != nil && ctx.Err() == nil {
				slog.InfoContext(ctx, "Devices: inventory not read", "device", id, "error", err)
			}
		}()
	}
	return nil
}

// Run keeps devices' inventories fresh, checks policies and moves patch
// runs and assistance sessions on.
func (m *Module) Run(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	var checked time.Time
	step := func(name string, fn func(context.Context) error) {
		if err := fn(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Devices: "+name+" failed", "error", err)
		}
	}
	for {
		step("reading inventories", m.catchUp)
		step("following patch runs", m.advance)
		step("following assistance", m.expireAssists)
		step("setting who decides when Windows updates", m.decideUpdates)
		if time.Since(checked) >= 5*time.Minute {
			checked = time.Now()
			step("checking policies", func(ctx context.Context) error { return m.evaluate(ctx, nil) })
			step("catching up scripts", m.catchUpScripts)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Code is an install code that waits to be used.
type Code struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Profile   string    `json:"profile"`
	Ownership string    `json:"ownership"`
	User      string    `json:"user"`
	CreatedBy string    `json:"createdBy"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// serveCodes lists codes nobody used yet: all of them to an administrator,
// their own to everybody else.
func (m *Module) serveCodes(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	rows, err := m.DB.Query(r.Context(), `SELECT k.id::text,k.server_name,k.profile,c.ownership,COALESCE(u.username,''),c.created_by,k.expires_at FROM device_codes c JOIN agent_keys k ON k.id=c.key_id LEFT JOIN users u ON u.id=c.user_id
 WHERE NOT k.revoked AND k.uses=0 AND k.expires_at>now() AND ($1 OR c.user_id::text=$2) ORDER BY k.expires_at`, u.Role == "admin", u.ID)
	if err != nil {
		answer(w, err)
		return
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Code])
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// CodeInput asks for an install code.
type CodeInput struct {
	Name string `json:"name"`
	// System is linux (when empty) or windows.
	System    string `json:"system,omitempty"`
	Profile   string `json:"profile"`
	Ownership string `json:"ownership"`
	// UserID is who works on it: always the caller for a self-service code.
	UserID   string   `json:"userId"`
	Location string   `json:"location"`
	Tags     []string `json:"tags"`
	Shares   []string `json:"shares"`
	Updates  bool     `json:"updates"`
	Scripts  bool     `json:"scripts"`
	Terminal bool     `json:"terminal"`
	Assist   bool     `json:"assist"`
	Core     string   `json:"core"`
}

// most is how many unused codes one person may hold.
const mostCodes = 5

func (m *Module) createCode(w http.ResponseWriter, r *http.Request) {
	var in CodeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, err := m.settings(ctx)
	if err != nil {
		answer(w, err)
		return
	}
	admin := u.Role == "admin"
	if !admin && !s.SelfService {
		answer(w, &problem{status: 403, text: "Only administrators add devices here. An administrator can turn on self-service in Devices › Settings"})
		return
	}
	in.Name, in.Location = clean(in.Name, 80), clean(in.Location, 120)
	if in.Profile == "" {
		in.Profile = agentprotocol.ProfileWorkstation
	}
	if in.Ownership == "" {
		in.Ownership = "company"
	}
	if in.Shares == nil {
		in.Shares = agentprotocol.DefaultShares
	}
	if !admin {
		// Somebody's own code adds only a workstation of theirs, and turns
		// on nothing that acts on it: an administrator does that later.
		in.Profile, in.UserID, in.Tags, in.Scripts, in.Terminal = agentprotocol.ProfileWorkstation, u.ID, nil, false, false
	}
	if in.Ownership == "personal" {
		in.Scripts, in.Terminal = false, false
	}
	switch _, wrong := agentprotocol.ParseShares(strings.Join(in.Shares, ",")); {
	case in.Name == "":
		err = bad("Name the device")
	case in.Profile != agentprotocol.ProfileServer && in.Profile != agentprotocol.ProfileWorkstation:
		err = bad("The profile is server or workstation")
	case in.System != "" && in.System != "linux" && in.System != "windows":
		err = bad("The system is linux or windows")
	case in.Ownership != "company" && in.Ownership != "personal":
		err = bad("A device belongs to the company or is personal")
	case in.UserID != "" && !uuidPattern.MatchString(in.UserID):
		err = bad("Choose a person")
	case wrong != "":
		err = bad("%q is not something a device can share", clean(wrong, 40))
	case m.Install == nil:
		err = clash("Agents are unavailable")
	}
	if err != nil {
		answer(w, err)
		return
	}
	if !admin {
		var held int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM device_codes c JOIN agent_keys k ON k.id=c.key_id WHERE c.user_id=$1::uuid AND NOT k.revoked AND k.uses=0 AND k.expires_at>now()`, u.ID).Scan(&held); err != nil {
			answer(w, err)
			return
		}
		if held >= mostCodes {
			answer(w, clash("You already have %d unused codes. Use or remove one first", held))
			return
		}
	}
	cmd, err := m.Install(ctx, u, InstallAsk{Name: in.Name, Windows: in.System == "windows", Profile: in.Profile, Hours: s.CodeHours, Tags: in.Tags, Core: in.Core, Updates: in.Updates, Scripts: in.Scripts, Terminal: in.Terminal, Assist: in.Assist, Shares: in.Shares})
	if err != nil {
		answer(w, bad("%s", err))
		return
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO device_codes(key_id,user_id,created_by,ownership,location) VALUES($1::uuid,NULLIF($2,'')::uuid,$3,$4,$5)`, cmd.KeyID, in.UserID, u.Username, in.Ownership, in.Location); err != nil {
		// A code Core cannot tie to its owner must not enrol anything.
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE agent_keys SET revoked=true WHERE id=$1::uuid`, cmd.KeyID)
		answer(w, bad("That person no longer has an account"))
		return
	}
	if !admin {
		// Several requests at once all found room above: the last ones give
		// their code back.
		tag, err := m.DB.Exec(ctx, `UPDATE agent_keys SET revoked=true WHERE id=$1::uuid AND $3<(SELECT count(*) FROM device_codes c JOIN agent_keys k ON k.id=c.key_id WHERE c.user_id=$2::uuid AND NOT k.revoked AND k.uses=0 AND k.expires_at>now())`, cmd.KeyID, u.ID, mostCodes)
		if err == nil && tag.RowsAffected() > 0 {
			err = clash("You already have %d unused codes. Use or remove one first", mostCodes)
		}
		if err != nil {
			answer(w, err)
			return
		}
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "device.code.create", cmd.KeyID, "success", map[string]any{"name": in.Name, "profile": in.Profile, "ownership": in.Ownership, "user": in.UserID, "expiresAt": cmd.ExpiresAt}))
	platform.JSON(w, 201, cmd)
}

func (m *Module) revokeCode(w http.ResponseWriter, r *http.Request) {
	id, u := r.PathValue("id"), platform.CurrentUser(r)
	if !uuidPattern.MatchString(id) {
		answer(w, errGone)
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE agent_keys k SET revoked=true FROM device_codes c WHERE c.key_id=k.id AND k.id=$1::uuid AND NOT k.revoked AND k.uses=0 AND ($2 OR c.user_id::text=$3)`, id, u.Role == "admin", u.ID)
	if err == nil && tag.RowsAffected() == 0 {
		err = errGone
	}
	if err != nil {
		answer(w, err)
		return
	}
	platform.Audit(m.DB, r, "device.code.revoke", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Enrolled ties a new device to whoever its install code was made for,
// inside the enrolment's transaction.
func (m *Module) Enrolled(ctx context.Context, tx pgx.Tx, device, key string) error {
	_, err := tx.Exec(ctx, `INSERT INTO devices(environment_id,ownership,user_id,location) SELECT $1::uuid,ownership,user_id,location FROM device_codes WHERE key_id=$2::uuid ON CONFLICT(environment_id) DO NOTHING`, device, key)
	return err
}
