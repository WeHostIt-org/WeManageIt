package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/fwdevice"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Firewall Devices are firewalls that are not on a Server: OPNsense,
// pfSense, MikroTik and OpenWrt, and the cloud firewalls of Hetzner,
// DigitalOcean and OVHcloud. Core reads and writes them through their APIs
// (internal/fwdevice). They are for administrators only: a device guards
// more than the Servers a person was given.
//
// A connection only reads until an administrator turns Changes on for it.
// A rule set written for the device's kind is bound to it and applied the
// way a Server's is (devicechanges.go).

const schemaDevices = `
CREATE TABLE fw_devices(
 id uuid PRIMARY KEY, name text NOT NULL, kind text NOT NULL, url text NOT NULL DEFAULT '', target text NOT NULL DEFAULT '',
 username text NOT NULL DEFAULT '', secret text NOT NULL, extra text NOT NULL DEFAULT '', ca text NOT NULL DEFAULT '',
 writes boolean NOT NULL DEFAULT false, ruleset_id uuid REFERENCES fw_rulesets(id),
 owned jsonb NOT NULL DEFAULT '[]', applied jsonb, applied_digest text NOT NULL DEFAULT '', applied_version integer NOT NULL DEFAULT 0, applied_at timestamptz,
 drift text NOT NULL DEFAULT 'unknown', state text NOT NULL DEFAULT 'unknown', message text NOT NULL DEFAULT '', model text NOT NULL DEFAULT '', version text NOT NULL DEFAULT '',
 rules jsonb NOT NULL DEFAULT '[]', read_at timestamptz, next_read timestamptz,
 revision integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL);
CREATE UNIQUE INDEX fw_devices_name ON fw_devices(lower(name));
CREATE TABLE fw_device_changes(
 id uuid PRIMARY KEY, device_id uuid REFERENCES fw_devices(id) ON DELETE SET NULL, device_name text NOT NULL, device_kind text NOT NULL,
 ruleset_id uuid REFERENCES fw_rulesets(id), ruleset_name text NOT NULL DEFAULT '', ruleset_version integer NOT NULL DEFAULT 0,
 kind text NOT NULL CHECK(kind IN ('apply','remove')),
 state text NOT NULL CHECK(state IN ('approval','queued','applying','confirming','keeping','restoring','confirmed','unchanged','rolled_back','failed','rejected','cancelled')),
 previous jsonb NOT NULL, next jsonb NOT NULL, ruleset jsonb, diff jsonb NOT NULL DEFAULT '[]', checks jsonb NOT NULL DEFAULT '[]',
 window_seconds integer NOT NULL, confirm_mode text NOT NULL CHECK(confirm_mode IN ('auto','manual')), broad boolean NOT NULL DEFAULT false,
 token text NOT NULL DEFAULT '', outcome text NOT NULL DEFAULT '', retry_at timestamptz,
 approval_id text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '',
 requested_by text NOT NULL DEFAULT '', requested_by_name text NOT NULL DEFAULT '', answered_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, applied_at timestamptz, until timestamptz, finished_at timestamptz);
CREATE UNIQUE INDEX fw_device_changes_one ON fw_device_changes(device_id) WHERE state IN ('approval','queued','applying','confirming','keeping','restoring');
CREATE INDEX fw_device_changes_device ON fw_device_changes(device_id, created_at DESC);
INSERT INTO module_migrations VALUES('firewall',19);`

const (
	devicePurpose      = "firewall-device"
	deviceExtraPurpose = "firewall-device-extra"
	maxDevices         = 100
	// deviceEvery is how often a device's rules are read.
	deviceEvery = 10 * time.Minute
	// deviceTimeout ends one piece of work on a device.
	deviceTimeout = 3 * time.Minute
)

// deviceOpen are the states of a change still under way.
var deviceOpen = []string{"approval", "queued", "applying", "confirming", "keeping", "restoring"}

// DeviceRule is a rule on a device, WeManageIt's own or another.
type DeviceRule struct {
	fwdevice.Rule
	Managed bool `json:"managed"`
}

// Device is a connected firewall as listed. Its credentials are never
// answered.
type Device struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	KindName string `json:"kindName"`
	Cloud    bool   `json:"cloud"`
	// TakesBack: the device undoes a change by itself unless it is kept.
	TakesBack      bool         `json:"takesBack"`
	URL            string       `json:"url"`
	Target         string       `json:"target"`
	User           string       `json:"user"`
	CA             string       `json:"ca"`
	Writes         bool         `json:"writes"`
	RuleSetID      string       `json:"ruleSetId"`
	RuleSetName    string       `json:"ruleSetName"`
	RuleSetVersion int          `json:"ruleSetVersion"`
	AppliedVersion int          `json:"appliedVersion"`
	AppliedAt      *time.Time   `json:"appliedAt,omitempty"`
	Drift          string       `json:"drift"`
	State          string       `json:"state"`
	Message        string       `json:"message"`
	Model          string       `json:"model"`
	Version        string       `json:"version"`
	Rules          []DeviceRule `json:"rules"`
	ReadAt         *time.Time   `json:"readAt,omitempty"`
	Revision       int          `json:"revision"`
	// Change is the one under way.
	Change *DeviceChange `json:"change,omitempty"`

	secret, extra string // sealed
	owned         []string
	applied       *fwrules.Ruleset
	appliedDigest string
	set           *fwrules.Ruleset
	setDigest     string
}

// DeviceKind is a kind of firewall that can be connected, and what its
// connection asks for.
type DeviceKind struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Cloud     bool   `json:"cloud"`
	TakesBack bool   `json:"takesBack"`
	// NeedsUser and NeedsExtra: a user name or key ID, and a third
	// credential. Lists: what it protects is chosen from a list.
	NeedsUser  bool `json:"needsUser"`
	NeedsExtra bool `json:"needsExtra"`
	Lists      bool `json:"lists"`
	// Actions, Directions, Interfaces, Local and Log are what its rules can
	// say, so the editor offers nothing else.
	Actions    []string `json:"actions"`
	Directions []string `json:"directions"`
	Interfaces bool     `json:"interfaces"`
	Local      bool     `json:"local"`
	Log        bool     `json:"log"`
}

func deviceKind(id string) DeviceKind {
	k := DeviceKind{ID: id, Name: fwrules.DeviceName(id), Cloud: fwdevice.Cloud(id), TakesBack: id == fwrules.MikroTik || id == fwrules.OpenWrt,
		NeedsUser: id != fwrules.PfSense && id != fwrules.Hetzner && id != fwrules.DigitalOcean, NeedsExtra: id == fwrules.OVH, Lists: id == fwrules.Hetzner || id == fwrules.DigitalOcean,
		Actions: []string{fwrules.Accept, fwrules.Drop, fwrules.Reject}, Directions: []string{fwrules.In, fwrules.Out}}
	k.Interfaces, k.Local, k.Log = !k.Cloud, !k.Cloud, !k.Cloud && id != fwrules.OpenWrt
	switch id {
	case fwrules.MikroTik, fwrules.OpenWrt:
		k.Directions = append(k.Directions, fwrules.Container)
	case fwrules.OVH:
		k.Actions, k.Directions = []string{fwrules.Accept, fwrules.Drop}, []string{fwrules.In}
	case fwrules.Hetzner, fwrules.DigitalOcean:
		k.Actions = []string{fwrules.Accept}
	}
	return k
}

// DevicesView lists the devices and the kinds there are.
type DevicesView struct {
	Devices []Device     `json:"devices"`
	Kinds   []DeviceKind `json:"kinds"`
	// Changes is false while firewall rule changes are off in the settings.
	Changes bool `json:"changes"`
}

// DeviceInput adds or changes a connection. An empty Secret or Extra keeps
// the one there is.
type DeviceInput struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	URL       string `json:"url"`
	Target    string `json:"target"`
	User      string `json:"user"`
	Secret    string `json:"secret"`
	Extra     string `json:"extra"`
	CA        string `json:"ca"`
	Writes    bool   `json:"writes"`
	RuleSetID string `json:"ruleSetId"`
	Revision  int    `json:"revision"`
}

func (in *DeviceInput) check(adding bool) error {
	in.Name, in.Target, in.User, in.CA = strings.TrimSpace(in.Name), strings.Join(strings.Fields(in.Target), " "), strings.TrimSpace(in.User), strings.TrimSpace(in.CA)
	k := deviceKind(in.Kind)
	switch {
	case k.Name == "":
		return errors.New("Choose what kind of firewall it is")
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || printable(in.Name, 400) != in.Name:
		return errors.New("Name the firewall in 1 to 80 characters")
	case adding && in.Secret == "" || adding && k.NeedsExtra && in.Extra == "":
		return errors.New("Give the credentials")
	case k.NeedsUser && in.User == "":
		return errors.New("Give the user name or the key")
	case len(in.Secret) > 4000 || len(in.Extra) > 4000 || len(in.User) > 300 || strings.ContainsAny(in.Secret+in.Extra+in.User, "\r\n\x00"):
		return errors.New("The credentials are not valid")
	case len(in.CA) > 32<<10:
		return errors.New("The certificate is too large")
	case in.RuleSetID != "" && !uuidLike(in.RuleSetID):
		return errors.New("Choose a rule set")
	}
	if !k.NeedsUser {
		in.User = ""
	}
	if !k.NeedsExtra {
		in.Extra = ""
	}
	if k.Cloud {
		in.CA = ""
	}
	u, err := fwdevice.CheckURL(in.Kind, in.URL)
	if err != nil {
		return err
	}
	in.URL = u
	switch {
	case k.Lists && in.Target == "":
		return errors.New("Choose which of the account's firewalls it is")
	case in.Kind == fwrules.OVH:
		block, ip, ok := strings.Cut(in.Target, " ")
		p, err := netip.ParsePrefix(block)
		a, err2 := netip.ParseAddr(ip)
		if !ok || err != nil || err2 != nil || !a.Is4() || !p.Contains(a) {
			return errors.New("Give the address block and the IPv4 address in it, for example 192.0.2.0/28 192.0.2.4")
		}
	case !k.Cloud && in.Kind != fwrules.MikroTik && !devicePlace(in.Target):
		return errors.New("Name the interface or zone that rules without one are for, for example wan")
	case in.Kind == fwrules.MikroTik:
		in.Target = ""
	}
	return nil
}

func devicePlace(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.')
	}) < 0
}

const deviceColumns = `d.id::text,d.name,d.kind,d.url,d.target,d.username,d.secret,d.extra,d.ca,d.writes,COALESCE(d.ruleset_id::text,''),COALESCE(s.name,''),COALESCE(s.version,0),COALESCE(s.digest,''),s.rules,
 d.owned,d.applied,d.applied_digest,d.applied_version,d.applied_at,d.drift,d.state,d.message,d.model,d.version,d.rules,d.read_at,d.revision`

func scanDevice(row pgx.Row) (Device, error) {
	var d Device
	var set, owned, applied, rules []byte
	err := row.Scan(&d.ID, &d.Name, &d.Kind, &d.URL, &d.Target, &d.User, &d.secret, &d.extra, &d.CA, &d.Writes, &d.RuleSetID, &d.RuleSetName, &d.RuleSetVersion, &d.setDigest, &set,
		&owned, &applied, &d.appliedDigest, &d.AppliedVersion, &d.AppliedAt, &d.Drift, &d.State, &d.Message, &d.Model, &d.Version, &rules, &d.ReadAt, &d.Revision)
	if err != nil {
		return d, err
	}
	k := deviceKind(d.Kind)
	d.KindName, d.Cloud, d.TakesBack = k.Name, k.Cloud, k.TakesBack
	_ = json.Unmarshal(owned, &d.owned)
	_ = json.Unmarshal(rules, &d.Rules)
	if set != nil {
		_ = json.Unmarshal(set, &d.set)
	}
	if applied != nil {
		_ = json.Unmarshal(applied, &d.applied)
	}
	if d.Rules == nil {
		d.Rules = []DeviceRule{}
	}
	return d, nil
}

func (m *Module) device(ctx context.Context, id string) (Device, error) {
	if !uuidLike(id) {
		return Device{}, pgx.ErrNoRows
	}
	return scanDevice(m.DB.QueryRow(ctx, `SELECT `+deviceColumns+` FROM fw_devices d LEFT JOIN fw_rulesets s ON s.id=d.ruleset_id WHERE d.id::text=$1`, id))
}

func (m *Module) devices(ctx context.Context) ([]Device, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+deviceColumns+` FROM fw_devices d LEFT JOIN fw_rulesets s ON s.id=d.ruleset_id ORDER BY lower(d.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// dial signs in to a device with its stored credentials.
func (m *Module) dial(d Device) (fwdevice.Device, error) {
	if m.Vault == nil {
		return nil, errors.New("Secrets cannot be opened")
	}
	secret, _, err := m.Vault.OpenFor(devicePurpose, d.ID, d.secret)
	if err != nil {
		return nil, errors.New("The credentials could not be opened; enter them again")
	}
	c := fwdevice.Config{Kind: d.Kind, URL: d.URL, Target: d.Target, User: d.User, Secret: secret, CA: d.CA}
	if d.extra != "" {
		if c.Extra, _, err = m.Vault.OpenFor(deviceExtraPurpose, d.ID, d.extra); err != nil {
			return nil, errors.New("The credentials could not be opened; enter them again")
		}
	}
	return m.openDevice(c)
}

func (m *Module) openDevice(c fwdevice.Config) (fwdevice.Device, error) {
	if m.OpenDevice != nil {
		return m.OpenDevice(c)
	}
	return fwdevice.New(c)
}

// place is what rules that name no interface are for.
func (d Device) place() string {
	if d.Cloud {
		return ""
	}
	return d.Target
}

// driftFrom compares declared, applied and read.
func (d Device) driftFrom(managed []string) string {
	switch {
	case len(managed) == 0 && len(d.owned) > 0:
		return DriftMissing
	case !fwdevice.Same(d.Kind, managed, d.owned):
		return DriftDrifted
	case d.set != nil && d.setDigest != d.appliedDigest:
		return DriftNotApplied
	case d.set == nil && len(managed) > 0:
		return DriftUnmanaged
	case d.set == nil:
		return DriftNone
	}
	return DriftInSync
}

// readDevice reads a device's rules now and keeps them. It changes nothing
// on the device.
func (m *Module) readDevice(ctx context.Context, id string) (Device, error) {
	d, err := m.device(ctx, id)
	if err != nil {
		return d, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	conn, err := m.dial(d)
	var st fwdevice.State
	if err == nil {
		st, err = conn.Read(ctx, d.owned)
	}
	next := m.now().UTC().Add(deviceEvery)
	keep := context.WithoutCancel(ctx)
	if err != nil {
		msg := printable(err.Error(), 400)
		if _, e := m.DB.Exec(keep, `UPDATE fw_devices SET state='error',message=$2,next_read=$3 WHERE id::text=$1 AND revision=$4`, id, msg, next, d.Revision); e != nil {
			return d, e
		}
		d.State, d.Message = "error", msg
		_ = live.Publish(keep, m.DB, "/firewall/devices")
		return d, nil
	}
	return m.noteDevice(keep, d, st)
}

// noteDevice keeps what was read, and raises or resolves the drift alert.
func (m *Module) noteDevice(ctx context.Context, d Device, st fwdevice.State) (Device, error) {
	rows := []DeviceRule{}
	for _, it := range st.Items {
		if len(rows) >= 2000 {
			break
		}
		r := it.Rule
		for _, s := range []*string{&r.Direction, &r.Action, &r.Protocol, &r.Source, &r.Destination, &r.Ports, &r.Interface, &r.Comment} {
			*s = printable(*s, 1000)
		}
		rows = append(rows, DeviceRule{Rule: r, Managed: it.Managed})
	}
	before := d.Drift
	drift := d.driftFrom(st.Managed())
	var open bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fw_device_changes WHERE device_id::text=$1 AND state=ANY($2) AND state NOT IN ('approval','queued'))`, d.ID, deviceOpen).Scan(&open)
	if open {
		drift = DriftChanging
	}
	raw, _ := json.Marshal(rows)
	now := m.now().UTC()
	tag, err := m.DB.Exec(ctx, `UPDATE fw_devices SET state='ok',message='',model=$2,version=$3,rules=$4,read_at=$5,next_read=$6,drift=$7 WHERE id::text=$1 AND revision=$8`,
		d.ID, printable(st.Name, 200), printable(st.Version, 200), raw, now, now.Add(deviceEvery), drift, d.Revision)
	if err != nil {
		return d, err
	}
	if tag.RowsAffected() == 0 {
		return m.device(ctx, d.ID) // it was changed meanwhile
	}
	d.State, d.Message, d.Model, d.Version, d.Rules, d.ReadAt, d.Drift = "ok", "", printable(st.Name, 200), printable(st.Version, 200), rows, &now, drift
	key := "firewall-drift:device:" + d.ID
	switch drift {
	case DriftDrifted, DriftMissing:
		if m.Raise != nil && before != drift {
			msg := "WeManageIt's rules on " + d.Name + " differ from what was last applied. Apply the rule set again to put them back."
			if drift == DriftMissing {
				msg = "WeManageIt's rules are gone from " + d.Name + ". Apply the rule set again to put them back."
			}
			_ = m.Raise(ctx, alerts.Event{Key: key, Type: alerts.FirewallDrift, Level: "warning", ResourceKind: "firewall_device", ResourceID: d.ID, ResourceName: d.Name,
				Title: "Firewall rules drifted on " + d.Name, Message: msg, Details: map[string]string{"drift": drift}})
		}
	case DriftChanging:
	default:
		if m.Resolve != nil && (before == DriftDrifted || before == DriftMissing) {
			_ = m.Resolve(ctx, key, "WeManageIt's firewall rules match what was applied")
		}
	}
	_ = live.Publish(ctx, m.DB, "/firewall/devices")
	return d, nil
}

// readDevicesDue reads the devices whose turn it is.
func (m *Module) readDevicesDue(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_devices WHERE next_read IS NULL OR next_read<=$1 ORDER BY next_read NULLS FIRST LIMIT 20`, m.now().UTC())
	if err != nil {
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		_, _ = m.readDevice(ctx, id)
	}
}

// ---- Routes. All are for administrators.

func (m *Module) registerDevices(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/firewall/devices", m.listDevices)
	mux.HandleFunc("POST /api/firewall/devices", m.addDevice)
	mux.HandleFunc("POST /api/firewall/devices/targets", m.deviceTargets)
	mux.HandleFunc("PUT /api/firewall/devices/{id}", m.saveDevice)
	mux.HandleFunc("DELETE /api/firewall/devices/{id}", m.removeDevice)
	mux.HandleFunc("POST /api/firewall/devices/{id}/read", m.readDeviceNow)
	mux.HandleFunc("POST /api/firewall/devices/{id}/changes/preview", m.previewDeviceChange)
	mux.HandleFunc("POST /api/firewall/devices/{id}/changes", m.requestDeviceChange)
	mux.HandleFunc("GET /api/firewall/device-changes", m.listDeviceChanges)
	mux.HandleFunc("POST /api/firewall/device-changes/{id}/keep", m.keepDeviceChange)
	mux.HandleFunc("POST /api/firewall/device-changes/{id}/rollback", m.rollbackDeviceChange)
}

func (m *Module) listDevices(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	list, err := m.devices(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewalls")
		return
	}
	open, err := m.deviceChanges(ctx, "", true)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewalls")
		return
	}
	for i := range list {
		for _, c := range open {
			if c.DeviceID == list[i].ID {
				list[i].Change = &c
			}
		}
	}
	v := DevicesView{Devices: list, Kinds: []DeviceKind{}}
	for _, id := range fwrules.DeviceEngines {
		v.Kinds = append(v.Kinds, deviceKind(id))
	}
	s, _ := m.Settings(ctx)
	v.Changes = s.RuleChanges
	platform.JSON(w, 200, v)
}

func deviceInput(w http.ResponseWriter, r *http.Request) (DeviceInput, bool) {
	var in DeviceInput
	if !platform.RequireRole(w, r, "admin") {
		return in, false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid firewall")
		return in, false
	}
	return in, true
}

// deviceSet checks the rule set a device is to have.
func (m *Module) deviceSet(ctx context.Context, tx pgx.Tx, in DeviceInput) error {
	if in.RuleSetID == "" {
		return nil
	}
	var raw []byte
	if tx.QueryRow(ctx, `SELECT rules FROM fw_rulesets WHERE id::text=$1 AND archived_at IS NULL FOR SHARE`, in.RuleSetID).Scan(&raw) != nil {
		return errors.New("The rule set is not found")
	}
	var rs fwrules.Ruleset
	_ = json.Unmarshal(raw, &rs)
	if rs.Engine != in.Kind {
		return errors.New("The rule set is written for " + fwrules.EngineName(rs.Engine) + ", not for " + fwrules.DeviceName(in.Kind))
	}
	return fwrules.CheckDevice(rs, in.Target)
}

func deviceAudit(in DeviceInput) map[string]any {
	return map[string]any{"name": in.Name, "kind": in.Kind, "url": in.URL, "target": in.Target, "user": in.User, "changes": in.Writes, "ruleSet": in.RuleSetID,
		"credentialsChanged": in.Secret != "" || in.Extra != ""}
}

func (m *Module) addDevice(w http.ResponseWriter, r *http.Request) {
	in, ok := deviceInput(w, r)
	if !ok {
		return
	}
	if err := in.check(true); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Vault == nil {
		platform.Error(w, 500, "Secrets cannot be sealed")
		return
	}
	if _, err := m.openDevice(fwdevice.Config{Kind: in.Kind, URL: in.URL, CA: in.CA}); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Writes && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	ctx, u, id := r.Context(), platform.CurrentUser(r), platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the firewall")
		return
	}
	defer tx.Rollback(ctx)
	if err := m.deviceSet(ctx, tx, in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var n int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM fw_devices`).Scan(&n); err == nil && n >= maxDevices {
		platform.Error(w, 409, "There are "+strconv.Itoa(maxDevices)+" firewalls already")
		return
	}
	extra := ""
	if in.Extra != "" {
		extra = m.Vault.SealFor(deviceExtraPurpose, id, in.Extra)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO fw_devices(id,name,kind,url,target,username,secret,extra,ca,writes,ruleset_id,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULLIF($11,'')::uuid,$12,$13) ON CONFLICT DO NOTHING`,
		id, in.Name, in.Kind, in.URL, in.Target, in.User, m.Vault.SealFor(devicePurpose, id, in.Secret), extra, in.CA, in.Writes, in.RuleSetID, u.Username, m.now().UTC())
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Another firewall has this name")
		return
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "firewall.devices.add", id, "success", nil, deviceAudit(in))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the firewall")
		return
	}
	m.answerDevice(w, r, id, 201)
}

// answerDevice reads the device and answers it, with what went wrong when
// it could not be read.
func (m *Module) answerDevice(w http.ResponseWriter, r *http.Request, id string, code int) {
	d, err := m.readDevice(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "There is no such firewall")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall")
		return
	}
	platform.JSON(w, code, d)
}

func (m *Module) saveDevice(w http.ResponseWriter, r *http.Request) {
	in, ok := deviceInput(w, r)
	if !ok {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	before, err := m.device(ctx, id)
	if err != nil {
		platform.Error(w, 404, "There is no such firewall")
		return
	}
	in.Kind = before.Kind
	if err := in.check(false); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	switch {
	case in.URL != before.URL && !before.Cloud && in.Secret == "":
		// Or a stored secret could be sent to an address of one's choosing.
		platform.Error(w, 400, "Enter the credentials again to change the address")
		return
	case in.Target != before.Target && len(before.owned) > 0:
		platform.Error(w, 409, "WeManageIt has rules there; remove them first")
		return
	}
	if _, err := m.openDevice(fwdevice.Config{Kind: in.Kind, URL: in.URL, CA: in.CA}); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Writes && !before.Writes && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the firewall")
		return
	}
	defer tx.Rollback(ctx)
	if code, err := deviceFree(ctx, tx, id, in.Revision); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	if err := m.deviceSet(ctx, tx, in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	secret, extra := before.secret, before.extra
	if in.Secret != "" {
		secret = m.Vault.SealFor(devicePurpose, id, in.Secret)
	}
	if in.Extra != "" {
		extra = m.Vault.SealFor(deviceExtraPurpose, id, in.Extra)
	}
	var taken bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fw_devices WHERE lower(name)=lower($1) AND id::text<>$2)`, in.Name, id).Scan(&taken)
	if taken {
		platform.Error(w, 409, "Another firewall has this name")
		return
	}
	_, err = tx.Exec(ctx, `UPDATE fw_devices SET name=$2,url=$3,target=$4,username=$5,secret=$6,extra=$7,ca=$8,writes=$9,ruleset_id=NULLIF($10,'')::uuid,revision=revision+1 WHERE id::text=$1`,
		id, in.Name, in.URL, in.Target, in.User, secret, extra, in.CA, in.Writes, in.RuleSetID)
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "firewall.devices.change", id, "success",
			deviceAudit(DeviceInput{Name: before.Name, Kind: before.Kind, URL: before.URL, Target: before.Target, User: before.User, Writes: before.Writes, RuleSetID: before.RuleSetID}), deviceAudit(in))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the firewall")
		return
	}
	m.answerDevice(w, r, id, 200)
}

// deviceFree locks a device for a change of its connection: none while a
// change of its rules is under way, or its undo could not reach it.
func deviceFree(ctx context.Context, tx pgx.Tx, id string, revision int) (int, error) {
	var rev int
	if tx.QueryRow(ctx, `SELECT revision FROM fw_devices WHERE id::text=$1 FOR UPDATE`, id).Scan(&rev) != nil {
		return 404, errors.New("There is no such firewall")
	}
	if rev != revision {
		return 409, errors.New("The firewall changed since you opened it; reload and try again")
	}
	var state string
	err := tx.QueryRow(ctx, `SELECT state FROM fw_device_changes WHERE device_id::text=$1 AND state=ANY($2)`, id, deviceOpen).Scan(&state)
	if err == nil && state != "restoring" {
		return 409, errors.New("A change to its rules is waiting or under way; finish it first")
	}
	return 0, nil
}

func (m *Module) removeDevice(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	before, err := m.device(ctx, id)
	if err != nil {
		platform.Error(w, 404, "There is no such firewall")
		return
	}
	leave := r.URL.Query().Get("leaveRules") == "true"
	if len(before.owned) > 0 && !leave {
		platform.Error(w, 409, "WeManageIt has rules there; remove them first, or choose to leave them")
		return
	}
	rev, _ := strconv.Atoi(r.URL.Query().Get("revision"))
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the firewall")
		return
	}
	defer tx.Rollback(ctx)
	if code, err := deviceFree(ctx, tx, id, rev); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	_, err = tx.Exec(ctx, `UPDATE fw_device_changes SET state='failed',message='The firewall was disconnected before the previous rules were back',finished_at=$2 WHERE device_id::text=$1 AND state='restoring'`, id, m.now().UTC())
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM fw_devices WHERE id::text=$1`, id)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "firewall.devices.remove", id, "success", map[string]any{"name": before.Name, "kind": before.Kind, "rulesLeft": len(before.owned)}, nil)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the firewall")
		return
	}
	if m.Resolve != nil {
		_ = m.Resolve(ctx, "firewall-drift:device:"+id, "The firewall was disconnected")
	}
	_ = live.Publish(ctx, m.DB, "/firewall/devices")
	w.WriteHeader(204)
}

func (m *Module) readDeviceNow(w http.ResponseWriter, r *http.Request) {
	if platform.RequireRole(w, r, "admin") {
		m.answerDevice(w, r, r.PathValue("id"), 200)
	}
}

// deviceTargets lists the firewalls of a cloud account, for a token that is
// typed in or, with an ID, the stored one.
func (m *Module) deviceTargets(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		ID     string `json:"id"`
		Kind   string `json:"kind"`
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request")
		return
	}
	var conn fwdevice.Device
	var err error
	switch {
	case in.Secret != "" && deviceKind(in.Kind).Lists:
		conn, err = m.openDevice(fwdevice.Config{Kind: in.Kind, Secret: in.Secret})
	case in.ID != "":
		var d Device
		if d, err = m.device(r.Context(), in.ID); err != nil {
			platform.Error(w, 404, "There is no such firewall")
			return
		}
		conn, err = m.dial(d)
	default:
		platform.Error(w, 400, "Give the token first")
		return
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	l, ok := conn.(fwdevice.Lister)
	if !ok {
		platform.Error(w, 400, "This kind has no list to choose from")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	list, err := l.Targets(ctx)
	if err != nil {
		platform.Error(w, 502, printable(err.Error(), 400))
		return
	}
	platform.JSON(w, 200, list)
}

// apiPort is the port Core reaches an appliance on, 0 for a cloud's API.
func (d Device) apiPort() int {
	u, err := url.Parse(d.URL)
	if d.Cloud || err != nil || u.Host == "" {
		return 0
	}
	if p, err := strconv.Atoi(u.Port()); err == nil {
		return p
	}
	return 443
}

// RuleSetDevice is a firewall device a rule set is for.
type RuleSetDevice struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Drift string `json:"drift"`
}

func (m *Module) addDevices(ctx context.Context, sets []RuleSet, byID map[string]int) error {
	rows, err := m.DB.Query(ctx, `SELECT ruleset_id::text,id::text,name,drift FROM fw_devices WHERE ruleset_id IS NOT NULL ORDER BY lower(name)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var set string
		var d RuleSetDevice
		if err := rows.Scan(&set, &d.ID, &d.Name, &d.Drift); err != nil {
			return err
		}
		if i, ok := byID[set]; ok {
			sets[i].Devices = append(sets[i].Devices, d)
		}
	}
	return rows.Err()
}

// devicesTake refuses an edit that the devices a rule set is for could not
// keep.
func devicesTake(ctx context.Context, tx pgx.Tx, id string, rs fwrules.Ruleset) error {
	rows, err := tx.Query(ctx, `SELECT name,kind,target FROM fw_devices WHERE ruleset_id::text=$1`, id)
	if err != nil {
		return errors.New("Could not save the rule set")
	}
	defer rows.Close()
	for rows.Next() {
		var name, kind, target string
		if rows.Scan(&name, &kind, &target) != nil {
			return errors.New("Could not save the rule set")
		}
		if rs.Engine != kind {
			return errors.New("The rule set is for the firewall " + name + ", so it stays written for " + fwrules.DeviceName(kind))
		}
		if err := fwrules.CheckDevice(rs, target); err != nil {
			return err
		}
	}
	return rows.Err()
}
