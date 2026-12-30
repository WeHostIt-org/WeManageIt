package firewall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwdevice"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// A change of a firewall device follows the path of a Server's: previewed
// from a fresh read, requested with the preview's digest and the names
// typed back, a recent sign-in, the Change Calendar and Approvals, then
// written, read back, and kept or taken back.
//
// There is no agent on a device. MikroTik, OpenWrt and older OPNsense take
// an unconfirmed change back by themselves; for the others Core writes the
// previous rules again, and goes on trying until it has (state restoring).

// DeviceApprovalKind is the kind of approvals device changes wait for.
const DeviceApprovalKind = "firewall_device"

// opnsenseHold is the 60 seconds OPNsense waits, less some for the way.
const opnsenseHold = 50 * time.Second

// DeviceChange is a change to one device, as listed.
type DeviceChange struct {
	ID              string             `json:"id"`
	DeviceID        string             `json:"deviceId"`
	Device          string             `json:"device"`
	DeviceKind      string             `json:"deviceKind"`
	RuleSetID       string             `json:"ruleSetId"`
	RuleSetName     string             `json:"ruleSetName"`
	RuleSetVersion  int                `json:"ruleSetVersion"`
	Kind            string             `json:"kind"`
	State           string             `json:"state"`
	Diff            []fwrules.DiffLine `json:"diff"`
	Checks          []ProbeCheck       `json:"checks"`
	WindowSeconds   int                `json:"windowSeconds"`
	ConfirmMode     string             `json:"confirmMode"`
	Broad           bool               `json:"broad"`
	ApprovalID      string             `json:"approvalId"`
	Message         string             `json:"message"`
	RequestedBy     string             `json:"requestedBy"`
	RequestedByName string             `json:"requestedByName"`
	AnsweredBy      string             `json:"answeredBy"`
	CreatedAt       time.Time          `json:"createdAt"`
	AppliedAt       *time.Time         `json:"appliedAt,omitempty"`
	Until           *time.Time         `json:"until,omitempty"`
	FinishedAt      *time.Time         `json:"finishedAt,omitempty"`

	previous, next []string
	ruleset        *fwrules.Ruleset
	token, outcome string
}

const deviceChangeColumns = `id::text,COALESCE(device_id::text,''),device_name,device_kind,COALESCE(ruleset_id::text,''),ruleset_name,ruleset_version,kind,state,diff,checks,window_seconds,confirm_mode,broad,
 approval_id,message,requested_by,requested_by_name,answered_by,created_at,applied_at,until,finished_at,previous,next,ruleset,token,outcome`

func scanDeviceChange(row pgx.Row) (DeviceChange, error) {
	c := DeviceChange{Diff: []fwrules.DiffLine{}, Checks: []ProbeCheck{}}
	var diff, checks, prev, next, set []byte
	if err := row.Scan(&c.ID, &c.DeviceID, &c.Device, &c.DeviceKind, &c.RuleSetID, &c.RuleSetName, &c.RuleSetVersion, &c.Kind, &c.State, &diff, &checks, &c.WindowSeconds, &c.ConfirmMode, &c.Broad,
		&c.ApprovalID, &c.Message, &c.RequestedBy, &c.RequestedByName, &c.AnsweredBy, &c.CreatedAt, &c.AppliedAt, &c.Until, &c.FinishedAt, &prev, &next, &set, &c.token, &c.outcome); err != nil {
		return c, err
	}
	_, _ = json.Unmarshal(diff, &c.Diff), json.Unmarshal(checks, &c.Checks)
	// What a change writes back must be readable, or it would remove rules.
	if err := errors.Join(json.Unmarshal(prev, &c.previous), json.Unmarshal(next, &c.next)); err != nil {
		return c, err
	}
	if set != nil {
		if err := json.Unmarshal(set, &c.ruleset); err != nil {
			return c, err
		}
	}
	return c, nil
}

func (m *Module) deviceChange(ctx context.Context, id string) (DeviceChange, error) {
	if !uuidLike(id) {
		return DeviceChange{}, pgx.ErrNoRows
	}
	return scanDeviceChange(m.DB.QueryRow(ctx, `SELECT `+deviceChangeColumns+` FROM fw_device_changes WHERE id::text=$1`, id))
}

// deviceChanges lists the newest changes, of one device or all.
func (m *Module) deviceChanges(ctx context.Context, device string, open bool) ([]DeviceChange, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+deviceChangeColumns+` FROM fw_device_changes WHERE ($1='' OR device_id::text=$1) AND (NOT $2 OR state=ANY($3)) ORDER BY created_at DESC,id LIMIT 200`, device, open, deviceOpen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeviceChange{}
	for rows.Next() {
		c, err := scanDeviceChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeviceChangeInput previews a change, or requests a previewed one.
type DeviceChangeInput struct {
	Kind          string `json:"kind"`
	ConfirmMode   string `json:"confirmMode"`
	WindowSeconds int    `json:"windowSeconds"`
	// Digest, ConfirmDevice and ConfirmRuleSet request it: the preview's
	// digest and the device's and rule set's names typed back ("remove" for
	// a removal).
	Digest         string `json:"digest"`
	ConfirmDevice  string `json:"confirmDevice"`
	ConfirmRuleSet string `json:"confirmRuleSet"`
}

// DeviceChangePreview is what a change would do.
type DeviceChangePreview struct {
	DeviceID       string             `json:"deviceId"`
	Device         string             `json:"device"`
	DeviceKind     string             `json:"deviceKind"`
	Kind           string             `json:"kind"`
	RuleSetID      string             `json:"ruleSetId"`
	RuleSetName    string             `json:"ruleSetName"`
	RuleSetVersion int                `json:"ruleSetVersion"`
	Diff           []fwrules.DiffLine `json:"diff"`
	Added          int                `json:"added"`
	Removed        int                `json:"removed"`
	// Others is how many rules of others stay as they are.
	Others        int          `json:"others"`
	Checks        []ProbeCheck `json:"checks"`
	Blocked       bool         `json:"blocked"`
	Warnings      []string     `json:"warnings"`
	Broad         bool         `json:"broad"`
	NeedsApproval bool         `json:"needsApproval"`
	WindowSeconds int          `json:"windowSeconds"`
	ConfirmMode   string       `json:"confirmMode"`
	// TakesBack: the device goes back by itself; otherwise Core does it.
	TakesBack      bool   `json:"takesBack"`
	Unchanged      bool   `json:"unchanged"`
	Digest         string `json:"digest"`
	ConfirmDevice  string `json:"confirmDevice"`
	ConfirmRuleSet string `json:"confirmRuleSet"`

	previous, next []string
	ruleset        *fwrules.Ruleset
}

// nativeLine is a rule as a device keeps it, on one line.
func nativeLine(text string) string {
	var v map[string]any
	if json.Unmarshal([]byte(text), &v) != nil {
		return printable(text, 1000)
	}
	keys := []string{}
	for k := range v {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := []string{}
	for _, k := range keys {
		switch x := v[k].(type) {
		case nil:
		case string:
			if x != "" {
				if strings.ContainsRune(x, ' ') {
					x = `"` + x + `"`
				}
				out = append(out, k+"="+x)
			}
		case []any:
			list := []string{}
			for _, a := range x {
				list = append(list, fmt.Sprint(a))
			}
			out = append(out, k+"="+strings.Join(list, ","))
		default:
			out = append(out, k+"="+fmt.Sprint(x))
		}
	}
	return printable(strings.Join(out, " "), 1000)
}

func nativeLines(kind string, rules []string) string {
	out := []string{}
	for _, t := range fwdevice.Canonical(kind, rules) {
		out = append(out, nativeLine(t))
	}
	return strings.Join(out, "\n")
}

// deviceProbes are the management paths a device's rules must keep open:
// SSH to it and, where it tells them apart, to the machines behind it.
func (m *Module) deviceProbes(ctx context.Context, r *http.Request, kind string, s Settings) []fwrules.Probe {
	out := []fwrules.Probe{}
	for _, p := range m.managementProbes(ctx, r, "", s) {
		if p.Port == 0 {
			continue // loopback, replies and neighbour discovery are a host's
		}
		out = append(out, p)
		if kind == fwrules.MikroTik || kind == fwrules.OpenWrt {
			p.Direction, p.Name = fwrules.Container, p.Name+", passed on"
			out = append(out, p)
		}
	}
	return out
}

func (m *Module) prepareDevice(ctx context.Context, r *http.Request, id string, in DeviceChangeInput) (DeviceChangePreview, error) {
	p := DeviceChangePreview{Kind: firstNonEmpty(strings.TrimSpace(in.Kind), "apply"), Diff: []fwrules.DiffLine{}, Checks: []ProbeCheck{}, Warnings: []string{}}
	m.forgetSettings()
	s, err := m.Settings(ctx)
	if err != nil {
		return p, refuse(500, "Could not read the firewall settings")
	}
	if !s.RuleChanges {
		return p, refuse(409, "Firewall rule changes are off; an administrator turns them on in the firewall settings")
	}
	d, err := m.device(ctx, id)
	if err != nil {
		return p, refuse(404, "There is no such firewall")
	}
	p.DeviceID, p.Device, p.DeviceKind, p.TakesBack, p.ConfirmDevice = d.ID, d.Name, d.Kind, d.TakesBack, d.Name
	if !d.Writes {
		return p, refuse(409, "Changes are off for this firewall; turn them on in its connection")
	}
	if p.Kind != "apply" && p.Kind != "remove" {
		return p, refuse(400, "A change applies the rule set or removes WeManageIt's rules")
	}
	// Reaching a cloud's API says nothing about reaching the machines behind
	// its firewall, so there a person confirms unless they choose otherwise.
	mode := "auto"
	if d.Cloud {
		mode = "manual"
	}
	p.ConfirmMode = firstNonEmpty(strings.TrimSpace(in.ConfirmMode), mode)
	if p.ConfirmMode != "auto" && p.ConfirmMode != "manual" {
		return p, refuse(400, "Confirmation is automatic or by hand")
	}
	if p.WindowSeconds = in.WindowSeconds; p.WindowSeconds == 0 {
		p.WindowSeconds = s.RuleWindowSeconds
	}
	if p.WindowSeconds < agentprotocol.MinConfirmSeconds || p.WindowSeconds > agentprotocol.MaxConfirmSeconds {
		return p, refuse(400, "The confirmation window is 30 to 600 seconds")
	}
	var open bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fw_device_changes WHERE device_id::text=$1 AND state=ANY($2))`, id, deviceOpen).Scan(&open) != nil || open {
		return p, refuse(409, "Another change to this firewall is waiting or under way; one runs at a time")
	}
	conn, err := m.dial(d)
	if err != nil {
		return p, refuse(409, err.Error())
	}
	rctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	st, err := conn.Read(rctx, d.owned)
	if err != nil {
		return p, refuse(409, "The firewall could not be read: "+printable(err.Error(), 300))
	}
	p.previous, p.next = st.Managed(), []string{}
	p.Others = len(st.Items) - len(p.previous)
	p.RuleSetID, p.RuleSetName, p.RuleSetVersion = d.RuleSetID, d.RuleSetName, d.RuleSetVersion
	if p.Kind == "apply" {
		if d.set == nil {
			return p, refuse(409, "No rule set is chosen for this firewall")
		}
		rs, err := fwrules.Normalize(*d.set)
		if err == nil && rs.Engine != d.Kind {
			err = errors.New("it is written for " + fwrules.EngineName(rs.Engine))
		}
		if err == nil {
			err = fwrules.CheckDevice(rs, d.place())
		}
		if err != nil {
			return p, refuse(409, "The rule set cannot be used here: "+err.Error())
		}
		p.ruleset, p.next, p.ConfirmRuleSet = &rs, fwrules.DeviceRules(rs, d.place()), d.RuleSetName
	} else {
		if len(p.previous) == 0 {
			return p, refuse(409, "WeManageIt has no rules on this firewall")
		}
		p.ConfirmRuleSet = "remove"
	}
	if d.Kind == fwrules.DigitalOcean || d.Kind == fwrules.OVH {
		// Their rules carry no name: one of others that is the same would be
		// taken for WeManageIt's, and removed with them later.
		for _, it := range st.Items {
			if !it.Managed && slices.Contains(fwdevice.Canonical(d.Kind, p.next), fwdevice.Canonical(d.Kind, []string{it.Text})[0]) {
				return p, refuse(409, "The firewall already has a rule that is the same as one of the rule set, and "+d.KindName+" cannot tell them apart. Remove it there, or leave it out of the rule set: "+nativeLine(it.Text))
			}
		}
	}
	p.Diff = fwrules.Diff(nativeLines(d.Kind, p.previous), nativeLines(d.Kind, p.next))
	p.Added, p.Removed = fwrules.Changed(p.Diff)
	p.Unchanged = fwdevice.Same(d.Kind, p.previous, p.next)
	probes := m.deviceProbes(ctx, r, d.Kind, s)
	if len(probes) > fwrules.MaxProbes {
		return p, refuse(409, errTooManyPaths.Error())
	}
	allowOnly := d.Kind == fwrules.Hetzner || d.Kind == fwrules.DigitalOcean
	var unopened, closing []string
	for _, pr := range probes {
		if fwrules.Opened(d.applied, pr) != "" && fwrules.Opened(p.ruleset, pr) == "" {
			closing = append(closing, pr.Name)
		}
		if p.ruleset == nil {
			continue
		}
		if allowOnly {
			if by := fwrules.Opened(p.ruleset, pr); by != "" {
				p.Checks = append(p.Checks, ProbeCheck{Name: pr.Name, OK: true, Rule: "rule " + by})
			} else {
				unopened = append(unopened, pr.Name)
			}
			continue
		}
		v, why := fwrules.Evaluate(*p.ruleset, pr)
		c := ProbeCheck{Name: pr.Name, OK: v == fwrules.Accept}
		if !c.OK {
			c.Rule, p.Blocked = why, true
		}
		p.Checks = append(p.Checks, c)
	}
	warn := func(s string) { p.Warnings = append(p.Warnings, s) }
	if !fwdevice.Same(d.Kind, p.previous, d.owned) {
		warn("WeManageIt's rules on this firewall are not the ones it wrote last. The change replaces them whole.")
	}
	if len(unopened) > 0 {
		warn("The rule set does not allow " + strings.Join(unopened, ", ") + ". " + d.KindName + " refuses what no rule allows, so only the firewall's other rules can let it in.")
	}
	if len(closing) > 0 {
		p.ConfirmMode, p.Broad = "manual", true
		warn("The rule that allowed " + strings.Join(closing, ", ") + " goes away. The firewall's own rules then decide, so check that you can still sign in before you keep the change.")
	}
	if port := d.apiPort(); port > 0 && p.ruleset != nil {
		if v, why := fwrules.Evaluate(*p.ruleset, fwrules.Probe{Direction: fwrules.In, Proto: fwrules.TCP, Remote: "0.0.0.0/0", Port: port}); v != fwrules.Accept {
			p.Broad = true
			t := fmt.Sprintf("%s could also block WeManageIt itself, which reaches this firewall on port %d. ", strings.ToUpper(why[:1])+why[1:], port)
			if d.TakesBack {
				t += "The firewall then goes back by itself."
			} else {
				t += "WeManageIt could then not put the previous rules back: allow its address on that port first in the rule set."
			}
			warn(t)
		}
	}
	if !d.TakesBack {
		t := d.KindName + " does not take a change back by itself. If it is not kept, WeManageIt writes the previous rules again, and keeps trying until it can."
		if d.Kind == fwrules.OPNsense {
			t = "OPNsense takes a change back by itself only in versions that still have savepoints, and then after 60 seconds. In others, if it is not kept, WeManageIt writes the previous rules again, and keeps trying until it can."
		}
		warn(t)
	}
	if d.Kind == fwrules.OVH {
		warn("OVHcloud's Edge Network Firewall keeps no state: the first rule lets TCP replies through, but replies over UDP, such as DNS, need a rule when the rule set drops the rest. It takes effect only while the firewall is turned on for the address.")
	}
	if p.ruleset != nil {
		old := map[string]bool{}
		if d.applied != nil {
			for _, x := range d.applied.Rules {
				raw, _ := json.Marshal(x)
				old[string(raw)] = true
			}
		}
		for _, x := range p.ruleset.Rules {
			raw, _ := json.Marshal(x)
			p.Broad = p.Broad || fwrules.Broad(x) && !old[string(raw)]
		}
	}
	p.Broad = p.Broad || p.Kind == "remove" || p.Added+p.Removed > broadLines
	p.NeedsApproval = s.RuleApproval == "always" || s.RuleApproval != "never" && p.Broad
	b, _ := json.Marshal([]any{d.ID, d.Revision, p.Kind, p.previous, p.next, p.ConfirmMode, p.WindowSeconds, p.RuleSetID, p.RuleSetVersion, probes})
	sum := sha256.Sum256(b)
	p.Digest = hex.EncodeToString(sum[:16])
	return p, nil
}

func deviceChangeInput(w http.ResponseWriter, r *http.Request) (DeviceChangeInput, bool) {
	var in DeviceChangeInput
	if !platform.RequireRole(w, r, "admin") {
		return in, false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid change")
		return in, false
	}
	return in, true
}

func (m *Module) previewDeviceChange(w http.ResponseWriter, r *http.Request) {
	in, ok := deviceChangeInput(w, r)
	if !ok {
		return
	}
	p, err := m.prepareDevice(r.Context(), r, r.PathValue("id"), in)
	if err != nil {
		writeChangeError(w, err)
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) requestDeviceChange(w http.ResponseWriter, r *http.Request) {
	in, ok := deviceChangeInput(w, r)
	if !ok {
		return
	}
	ctx, u, device := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	deny := func(code int, msg string, details map[string]any) {
		details["reason"] = msg
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.devices.rules.request", device, "denied", details))
		platform.Error(w, code, msg)
	}
	p, err := m.prepareDevice(ctx, r, device, in)
	if err != nil {
		var ce changeError
		if errors.As(err, &ce) && ce.code == 409 {
			deny(409, ce.msg, map[string]any{"kind": in.Kind})
			return
		}
		writeChangeError(w, err)
		return
	}
	details := map[string]any{"device": p.Device, "kind": p.Kind, "ruleSet": p.RuleSetName, "version": p.RuleSetVersion, "diff": auditDiff(p.Diff), "window": p.WindowSeconds, "confirmMode": p.ConfirmMode}
	switch {
	case p.Blocked:
		deny(409, "The change would block a management path; see the checks in the preview", details)
		return
	case in.Digest == "" || in.Digest != p.Digest:
		platform.Error(w, 409, "The firewall, the rule set or the checks changed since the preview; preview it again")
		return
	case strings.TrimSpace(in.ConfirmDevice) != p.ConfirmDevice || strings.TrimSpace(in.ConfirmRuleSet) != p.ConfirmRuleSet:
		platform.Error(w, 400, "Type the firewall's name and the rule set's name (or remove) to confirm")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	what := "apply the rule set " + p.RuleSetName + fmt.Sprintf(" (version %d)", p.RuleSetVersion)
	if p.Kind == "remove" {
		what = "remove WeManageIt's firewall rules"
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "firewall.rules.apply", "Firewall rules on "+p.Device, nil); err != nil {
			deny(409, err.Error(), details)
			return
		}
	}
	s, _ := m.Settings(ctx)
	id, state := platform.ID(), "queued"
	if p.NeedsApproval {
		if state = "approval"; m.OpenApproval == nil {
			platform.Error(w, 409, "This change needs approval, and Approvals are not available in this edition")
			return
		}
	}
	fail := func() { platform.Error(w, 500, "Could not start the change") }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	prev, _ := json.Marshal(p.previous)
	next, _ := json.Marshal(p.next)
	diff, _ := json.Marshal(p.Diff)
	checks, _ := json.Marshal(p.Checks)
	set, _ := json.Marshal(p.ruleset)
	tag, err := tx.Exec(ctx, `INSERT INTO fw_device_changes(id,device_id,device_name,device_kind,ruleset_id,ruleset_name,ruleset_version,kind,state,previous,next,ruleset,diff,checks,window_seconds,confirm_mode,broad,requested_by,requested_by_name,created_at)
 VALUES($1,$2::uuid,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20) ON CONFLICT DO NOTHING`,
		id, p.DeviceID, p.Device, p.DeviceKind, p.RuleSetID, p.RuleSetName, p.RuleSetVersion, p.Kind, state, prev, next, nullJSON(set), diff, checks, p.WindowSeconds, p.ConfirmMode, p.Broad, u.ID, u.Username, m.now().UTC())
	if err != nil {
		fail()
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Another change to this firewall is waiting or under way; one runs at a time")
		return
	}
	details["change"], details["approval"] = id, p.NeedsApproval
	if p.NeedsApproval {
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: DeviceApprovalKind, RunID: id, Key: "change", SourceID: id, SourceName: "Firewall Rules",
			Title:       "Firewall change on " + p.Device,
			Description: fmt.Sprintf("%s asks to %s on %s: %d lines added, %d removed. The previous rules come back unless the change is confirmed within %d seconds.", u.Username, what, p.Device, p.Added, p.Removed, p.WindowSeconds),
			RequireAuth: true, DisallowSelf: !s.RuleSelfApproval, Groups: s.RuleApprovalGroups, Roles: []string{"admin"}, Timeout: 24 * time.Hour, StartedBy: u})
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE fw_device_changes SET approval_id=$2 WHERE id::text=$1`, id, a.ID); err != nil {
			fail()
			return
		}
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "firewall.devices.rules.request", id, "success", details)); err == nil {
		err = live.Publish(ctx, tx, "/firewall/devices")
	}
	if err != nil || tx.Commit(ctx) != nil {
		fail()
		return
	}
	if !p.NeedsApproval {
		m.launchDevice(id)
	}
	c, _ := m.deviceChange(ctx, id)
	platform.JSON(w, 202, c)
}

// DeviceApprovalPermit: administrators answer for devices.
func (m *Module) DeviceApprovalPermit(_ context.Context, _ approvals.Approval, u platform.User) (bool, string) {
	return u.Role == "admin", "Only administrators change firewall devices"
}

// DeviceApprovalResolved runs an approved change, or closes a rejected one.
func (m *Module) DeviceApprovalResolved(ctx context.Context, a approvals.Approval) {
	state, msg, action := "queued", "", "firewall.devices.rules.approved"
	var end *time.Time
	if a.State != "approved" {
		now := m.now().UTC()
		state, msg, action, end = "rejected", a.Failure(), "firewall.devices.rules.rejected", &now
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_device_changes SET state=$2,message=$3,answered_by=$4,finished_at=$5 WHERE id::text=$1 AND state='approval'`, a.RunID, state, msg, a.Responder, end)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, Action: action, Resource: a.RunID, Outcome: "success", Details: map[string]any{"approval": a.ID, "state": a.State}})
	_ = live.Publish(ctx, m.DB, "/firewall/devices")
	if state == "queued" {
		m.launchDevice(a.RunID)
	}
}

func (m *Module) launchDevice(id string) {
	if changeHook != nil {
		changeHook(m, id)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), agentprotocol.MaxConfirmSeconds*time.Second+3*deviceTimeout)
		defer cancel()
		if err := m.runDeviceChange(ctx, id); err != nil {
			slog.WarnContext(ctx, "Firewall: change of a device failed", "change", id, "error", err)
		}
	}()
}

func (m *Module) deviceChangeAudit(ctx context.Context, c DeviceChange, action, outcome string, details map[string]any) {
	details["device"], details["ruleSet"], details["version"], details["diff"] = c.Device, c.RuleSetName, c.RuleSetVersion, auditDiff(c.Diff)
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: c.RequestedByName, ActorID: c.RequestedBy, Action: "firewall.devices.rules." + action, Resource: c.ID, Outcome: outcome, Details: details})
}

// moveDevice takes a change from one state to another. Whoever does so has
// it to themselves.
func (m *Module) moveDevice(ctx context.Context, id, from, to, msg string) bool {
	ctx = context.WithoutCancel(ctx)
	var end *time.Time
	if !slices.Contains(deviceOpen, to) {
		now := m.now().UTC()
		end = &now
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_device_changes SET state=$3,message=$4,finished_at=$5 WHERE id::text=$1 AND state=$2`, id, from, to, clip(msg, 500), end)
	_ = live.Publish(ctx, m.DB, "/firewall/devices")
	return err == nil && tag.RowsAffected() > 0
}

// both are the rules a device may have of WeManageIt's between two sets.
func both(a, b []string) []string {
	out := slices.Clone(a)
	left := slices.Clone(a)
	for _, t := range b {
		if i := slices.Index(left, t); i >= 0 {
			left = slices.Delete(left, i, i+1)
		} else {
			out = append(out, t)
		}
	}
	return out
}

func (m *Module) setOwned(ctx context.Context, device string, owned []string) error {
	raw, _ := json.Marshal(owned)
	_, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_devices SET owned=$2 WHERE id::text=$1`, device, raw)
	return err
}

// runDeviceChange writes a queued change and reads it back.
func (m *Module) runDeviceChange(ctx context.Context, id string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE fw_device_changes SET state='applying',applied_at=$2 WHERE id::text=$1 AND state='queued'`, id, m.now().UTC())
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("The change is not waiting to run")
	}
	_ = live.Publish(ctx, m.DB, "/firewall/devices")
	c, err := m.deviceChange(ctx, id)
	if err != nil {
		return err
	}
	// Until something was written, a failure ends the change.
	fail := func(msg string) error {
		m.moveDevice(ctx, id, "applying", "failed", msg)
		m.deviceChangeAudit(ctx, c, "apply", "failure", map[string]any{"reason": msg})
		return errors.New(msg)
	}
	m.forgetSettings()
	if s, err := m.Settings(ctx); err != nil || !s.RuleChanges {
		return fail("Firewall rule changes were turned off")
	}
	d, err := m.device(ctx, c.DeviceID)
	if err != nil || !d.Writes {
		return fail("Changes were turned off for this firewall")
	}
	conn, err := m.dial(d)
	if err != nil {
		return fail(err.Error())
	}
	wctx, cancel := context.WithTimeout(ctx, deviceTimeout)
	defer cancel()
	now, err := conn.Read(wctx, d.owned)
	if err != nil {
		return fail("The firewall could not be read: " + printable(err.Error(), 300))
	}
	if !fwdevice.Same(d.Kind, now.Managed(), c.previous) {
		return fail("WeManageIt's rules on this firewall changed since the preview; preview the change again")
	}
	if fwdevice.Same(d.Kind, c.previous, c.next) {
		m.moveDevice(ctx, id, "applying", "unchanged", "The firewall already had these rules")
		m.noteDeviceApplied(ctx, c)
		return nil
	}
	// From here a device without descriptions may have rules of both sets.
	if err := m.setOwned(ctx, d.ID, both(c.previous, c.next)); err != nil {
		return fail("The change could not be written down")
	}
	window := time.Duration(c.WindowSeconds) * time.Second
	token, err := conn.Write(wctx, now, c.next, window)
	if token != "" {
		if d.Kind == fwrules.OPNsense {
			window = min(window, opnsenseHold)
		}
		if _, e := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_device_changes SET token=$2 WHERE id::text=$1`, id, m.Vault.SealFor(devicePurpose, id, token)); e != nil && err == nil {
			err = errors.New("the change could not be written down")
		}
	}
	if err == nil {
		var after fwdevice.State
		if after, err = conn.Read(wctx, c.next); err == nil && !fwdevice.Same(d.Kind, after.Managed(), c.next) {
			err = errors.New("what was read back is not what was written")
		}
	}
	if err != nil {
		msg := "The change failed: " + printable(err.Error(), 300)
		m.deviceChangeAudit(ctx, c, "apply", "failure", map[string]any{"reason": msg})
		if m.startRestore(ctx, id, "applying", "failed", msg) {
			_ = m.restoreDevice(ctx, id)
		}
		return errors.New(msg)
	}
	_ = m.setOwned(ctx, d.ID, c.next)
	until := m.now().UTC().Add(window)
	if tag, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_device_changes SET state='confirming',until=$2 WHERE id::text=$1 AND state='applying'`, id, until); err != nil || tag.RowsAffected() == 0 {
		return errors.New("The change could not be written down")
	}
	m.deviceChangeAudit(ctx, c, "apply", "success", map[string]any{"until": until})
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall/devices")
	if c.ConfirmMode != "auto" {
		return nil
	}
	// The next request is a new one: it shows that the rules still let Core
	// reach the device.
	wait := confirmDelay
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		if m.now().After(until.Add(-2 * time.Second)) {
			return errors.New("The firewall was not reached after the change")
		}
		if done, _ := m.keepDevice(ctx, id, ""); done {
			return nil
		}
		wait = 5 * time.Second
	}
}

// noteDeviceApplied records what a device now has, and reads it again.
func (m *Module) noteDeviceApplied(ctx context.Context, c DeviceChange) {
	ctx = context.WithoutCancel(ctx)
	owned, _ := json.Marshal(c.next)
	set, _ := json.Marshal(c.ruleset)
	digest := ""
	if c.ruleset != nil {
		digest = fwrules.Digest(c.ruleset)
	}
	version := c.RuleSetVersion
	if c.Kind == "remove" {
		version = 0
	}
	_, _ = m.DB.Exec(ctx, `UPDATE fw_devices SET owned=$2,applied=$3,applied_digest=$4,applied_version=$5,applied_at=$6 WHERE id::text=$1`, c.DeviceID, owned, nullJSON(set), digest, version, m.now().UTC())
	_, _ = m.readDevice(ctx, c.DeviceID)
}

// keepDevice confirms a change. done is set once it is no longer waiting
// for that.
func (m *Module) keepDevice(ctx context.Context, id, by string) (bool, error) {
	c, err := m.deviceChange(ctx, id)
	if err != nil {
		return true, err
	}
	m.forgetSettings()
	if s, err := m.Settings(ctx); err != nil || !s.RuleChanges {
		_ = m.undoDevice(ctx, id, "Stopped: firewall rule changes were turned off", firstNonEmpty(by, "Core"))
		return true, errors.New("Firewall rule changes were turned off, so the change is not kept; the previous rules come back")
	}
	d, err := m.device(ctx, c.DeviceID)
	if err != nil {
		return true, err
	}
	conn, err := m.dial(d)
	if err != nil {
		return false, err
	}
	if c.State != "confirming" || !m.moveDevice(ctx, id, "confirming", "keeping", "") {
		return true, errors.New("This change is not waiting for confirmation")
	}
	token := ""
	if c.token != "" {
		if token, _, err = m.Vault.OpenFor(devicePurpose, id, c.token); err != nil {
			m.moveDevice(ctx, id, "keeping", "confirming", "")
			return false, errors.New("The change could not be read")
		}
	}
	kctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	// Reading shows that the device is reached and still has the rules.
	st, err := conn.Read(kctx, c.next)
	if err == nil && !fwdevice.Same(d.Kind, st.Managed(), c.next) {
		err = fwdevice.ErrTakenBack
	}
	if err == nil {
		err = conn.Keep(kctx, token)
	}
	if err == nil && token != "" && d.Kind == fwrules.OPNsense {
		// It says nothing when the time was already up.
		if st, err = conn.Read(kctx, c.next); err == nil && !fwdevice.Same(d.Kind, st.Managed(), c.next) {
			err = fwdevice.ErrTakenBack
		}
	}
	if errors.Is(err, fwdevice.ErrTakenBack) {
		// Or someone else changed the rules; restoring settles both.
		if m.startRestore(ctx, id, "keeping", "rolled_back", "The firewall no longer had the new rules when they were to be kept") {
			_ = m.restoreDevice(ctx, id)
		}
		return true, errors.New("The firewall no longer had the new rules; the previous ones come back")
	}
	if err != nil {
		m.moveDevice(ctx, id, "keeping", "confirming", "")
		return false, err
	}
	if m.moveDevice(ctx, id, "keeping", "confirmed", "") {
		m.deviceChangeAudit(ctx, c, "confirm", "success", map[string]any{"by": firstNonEmpty(by, "Core, once it reached the firewall after the change")})
		m.noteDeviceApplied(ctx, c)
	}
	return true, nil
}

// startRestore turns a change towards the previous rules; outcome is its
// state once they are back.
func (m *Module) startRestore(ctx context.Context, id, from, outcome, why string) bool {
	tag, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_device_changes SET state='restoring',outcome=$3,message=$4,retry_at=$5 WHERE id::text=$1 AND state=$2`, id, from, outcome, clip(why, 500), m.now().UTC())
	return err == nil && tag.RowsAffected() > 0
}

// restoreDevice puts the previous rules back: by the device's own way when
// it has one, or by writing them. It is tried again each minute until they
// are read back.
func (m *Module) restoreDevice(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deviceTimeout)
	defer cancel()
	now := m.now().UTC()
	tag, err := m.DB.Exec(ctx, `UPDATE fw_device_changes SET retry_at=$2 WHERE id::text=$1 AND state='restoring' AND retry_at<=$3`, id, now.Add(deviceTimeout+2*time.Minute), now.Add(time.Minute))
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("The previous rules are being put back already")
	}
	c, err := m.deviceChange(ctx, id)
	if err != nil {
		return err
	}
	if err = m.writePrevious(ctx, c); err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_device_changes SET retry_at=$2 WHERE id::text=$1 AND state='restoring'`, id, m.now().UTC().Add(time.Minute))
		return fmt.Errorf("The previous rules are not back yet (%s); trying again each minute", printable(err.Error(), 300))
	}
	keep := context.WithoutCancel(ctx)
	_ = m.setOwned(keep, c.DeviceID, c.previous)
	if m.moveDevice(keep, id, "restoring", firstNonEmpty(c.outcome, "rolled_back"), c.Message+". The previous rules are back.") {
		m.deviceChangeAudit(keep, c, "rollback", "success", map[string]any{"reason": c.Message})
	}
	_, _ = m.readDevice(keep, c.DeviceID)
	return nil
}

func (m *Module) writePrevious(ctx context.Context, c DeviceChange) error {
	d, err := m.device(ctx, c.DeviceID)
	if err != nil {
		return err
	}
	conn, err := m.dial(d)
	if err != nil {
		return err
	}
	owned := both(c.previous, c.next)
	back := func() (fwdevice.State, bool, error) {
		st, err := conn.Read(ctx, owned)
		return st, err == nil && fwdevice.Same(d.Kind, st.Managed(), c.previous), err
	}
	if c.token != "" {
		if token, _, err := m.Vault.OpenFor(devicePurpose, c.ID, c.token); err == nil {
			_ = conn.Undo(ctx, token) // or it already went back
		}
	}
	st, ok, err := back()
	if err != nil || ok {
		return err
	}
	if _, err = conn.Write(ctx, st, c.previous, 0); err != nil {
		return err
	}
	if _, ok, err = back(); err == nil && !ok {
		err = errors.New("what was read back is not what was written")
	}
	return err
}

// undoDevice cancels a waiting change, or puts the previous rules back.
func (m *Module) undoDevice(ctx context.Context, id, why, by string) error {
	c, err := m.deviceChange(ctx, id)
	if err != nil {
		return errors.New("Change not found")
	}
	switch c.State {
	case "approval", "queued":
		if !m.moveDevice(ctx, id, c.State, "cancelled", why) {
			return errors.New("The change already moved on; reload")
		}
		if m.CloseApproval != nil && c.State == "approval" {
			m.CloseApproval(ctx, DeviceApprovalKind, id)
		}
		m.deviceChangeAudit(ctx, c, "cancel", "success", map[string]any{"by": by})
		return nil
	case "confirming":
		if !m.startRestore(ctx, id, "confirming", "rolled_back", why) {
			return errors.New("The change already moved on; reload")
		}
		return m.restoreDevice(ctx, id)
	case "restoring":
		return m.restoreDevice(ctx, id)
	case "applying", "keeping":
		return errors.New("The firewall is being written right now; try again in a moment")
	}
	return errors.New("This change already finished")
}

// settleDevices ends windows that passed, takes over changes whose Core
// stopped, and goes on putting previous rules back.
func (m *Module) settleDevices(ctx context.Context) {
	now := m.now().UTC()
	for _, q := range []struct {
		state, outcome, why string
		sql                 string
		at                  time.Time
	}{
		{"confirming", "rolled_back", "Not confirmed within the window", `until<$2`, now},
		{"keeping", "rolled_back", "Core stopped while keeping the change", `until<$2`, now.Add(-2 * time.Minute)},
		{"applying", "failed", "Core stopped while writing the change", `applied_at<$2`, now.Add(-4 * deviceTimeout)},
	} {
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_device_changes WHERE state=$1 AND `+q.sql, q.state, q.at)
		if err != nil {
			return
		}
		ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, id := range ids {
			m.startRestore(ctx, id, q.state, q.outcome, q.why)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_device_changes WHERE state='restoring' AND retry_at<=$1`, now)
	if err != nil {
		return
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range ids {
		if err := m.restoreDevice(ctx, id); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Firewall: putting a device's previous rules back failed", "change", id, "error", err)
		}
	}
}

// stopDeviceChanges is the kill switch for devices.
func (m *Module) stopDeviceChanges(ctx context.Context, by string) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_device_changes WHERE state IN ('approval','queued','confirming')`)
	if err != nil {
		return
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range ids {
		if err := m.undoDevice(ctx, id, "Stopped: firewall rule changes were turned off", by); err != nil {
			slog.WarnContext(ctx, "Firewall: stopping a change of a device failed", "change", id, "error", err)
		}
	}
}

func (m *Module) listDeviceChanges(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	device := r.URL.Query().Get("device")
	if device != "" && !uuidLike(device) {
		platform.Error(w, 400, "Unknown firewall")
		return
	}
	list, err := m.deviceChanges(r.Context(), device, false)
	if err != nil {
		platform.Error(w, 500, "Could not read the changes")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) keepDeviceChange(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if _, err := m.deviceChange(r.Context(), id); err != nil {
		platform.Error(w, 404, "Change not found")
		return
	}
	if done, err := m.keepDevice(r.Context(), id, platform.CurrentUser(r).Username); err != nil {
		if done {
			platform.Error(w, 409, err.Error())
		} else {
			platform.Error(w, 502, "The change could not be kept: "+printable(err.Error(), 300)+". Unless it is kept before the window ends, the previous rules come back.")
		}
		return
	}
	c, _ := m.deviceChange(r.Context(), id)
	platform.JSON(w, 200, c)
}

func (m *Module) rollbackDeviceChange(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id, by := r.PathValue("id"), platform.CurrentUser(r).Username
	if _, err := m.deviceChange(r.Context(), id); err != nil {
		platform.Error(w, 404, "Change not found")
		return
	}
	if err := m.undoDevice(r.Context(), id, "Rolled back by "+by, by); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	c, _ := m.deviceChange(r.Context(), id)
	platform.JSON(w, 200, c)
}
