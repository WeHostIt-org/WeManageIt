package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/fwdevice"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// fakeDevice is a firewall behind an API: a list of WeManageIt's rules and
// one of someone else.
type fakeDevice struct {
	config   fwdevice.Config
	rules    []string
	other    string
	holds    bool // it takes an unkept change back by itself
	before   []string
	off      error // it does not answer
	writeErr error // the write fails half way
	writes   int
	kept     int
}

func (d *fakeDevice) Read(_ context.Context, owned []string) (fwdevice.State, error) {
	if d.off != nil {
		return fwdevice.State{}, d.off
	}
	st := fwdevice.State{Name: "edge", Version: "1.0"}
	for _, t := range d.rules {
		st.Items = append(st.Items, fwdevice.Item{Text: t, Managed: true, Rule: fwdevice.Rule{Action: "accept"}})
	}
	st.Items = append(st.Items, fwdevice.Item{Text: d.other, Rule: fwdevice.Rule{Action: "accept", Comment: "mine"}})
	return st, nil
}

func (d *fakeDevice) Write(_ context.Context, _ fwdevice.State, next []string, hold time.Duration) (string, error) {
	if d.off != nil {
		return "", d.off
	}
	d.writes++
	if d.writeErr != nil {
		err := d.writeErr
		d.rules, d.writeErr = next[:1], nil
		return "", err
	}
	d.before, d.rules = d.rules, slices.Clone(next)
	if d.holds && hold > 0 {
		return "token", nil
	}
	return "", nil
}

func (d *fakeDevice) Keep(_ context.Context, token string) error {
	if d.off != nil {
		return d.off
	}
	d.kept++
	if d.holds && token != "token" {
		return errors.New("wrong token")
	}
	return nil
}

func (d *fakeDevice) Undo(_ context.Context, token string) error {
	if d.off != nil {
		return d.off
	}
	d.rules = d.before
	return nil
}

func (d *fakeDevice) Targets(context.Context) ([]fwdevice.Target, error) {
	return []fwdevice.Target{{ID: "42", Name: "web"}}, nil
}

type deviceFixture struct {
	*rulesFixture
	dev   *fakeDevice
	admin platform.User
}

func newDeviceFixture(t *testing.T) *deviceFixture {
	f := &deviceFixture{rulesFixture: newRulesFixture(t), dev: &fakeDevice{other: `{"x":1}`}, admin: platform.User{ID: platform.ID(), Username: "ada", Role: "admin"}}
	f.m.Vault = testVault(t)
	f.m.OpenDevice = func(c fwdevice.Config) (fwdevice.Device, error) { f.dev.config = c; return f.dev, nil }
	f.enable()
	return f
}

func (f *deviceFixture) call(method, path string, body, out any, want int) string {
	f.t.Helper()
	code, raw := f.as(f.admin, method, path, body)
	if code != want {
		f.t.Fatalf("%s %s: %d %s", method, path, code, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			f.t.Fatal(err)
		}
	}
	return string(raw)
}

func (f *deviceFixture) set(name, engine string, rules ...fwrules.Rule) RuleSet {
	f.t.Helper()
	var s RuleSet
	f.call("POST", "/api/firewall/rulesets", RuleSetInput{Name: name, Ruleset: fwrules.Ruleset{Engine: engine, Rules: rules}}, &s, 201)
	return s
}

func (f *deviceFixture) read(id string) Device {
	f.t.Helper()
	var v DevicesView
	f.call("GET", "/api/firewall/devices", nil, &v, 200)
	i := slices.IndexFunc(v.Devices, func(d Device) bool { return d.ID == id })
	if i < 0 {
		f.t.Fatal("no device")
	}
	return v.Devices[i]
}

func (f *deviceFixture) start(id, kind, mode string) DeviceChange {
	f.t.Helper()
	var p DeviceChangePreview
	in := DeviceChangeInput{Kind: kind, ConfirmMode: mode, WindowSeconds: 60}
	f.call("POST", "/api/firewall/devices/"+id+"/changes/preview", in, &p, 200)
	in.Digest, in.ConfirmDevice, in.ConfirmRuleSet = p.Digest, p.ConfirmDevice, p.ConfirmRuleSet
	var c DeviceChange
	f.call("POST", "/api/firewall/devices/"+id+"/changes", in, &c, 202)
	return c
}

func (f *deviceFixture) change(id string) DeviceChange {
	f.t.Helper()
	c, err := f.m.deviceChange(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func acceptPort(id string, port int) fwrules.Rule {
	return fwrules.Rule{ID: id, Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: port, To: port}}}
}

func TestDeviceConnections(t *testing.T) {
	f := newDeviceFixture(t)
	in := DeviceInput{Name: "Edge", Kind: fwrules.PfSense, URL: "https://192.0.2.1", Target: "wan", Secret: "top-secret-key"}
	for _, u := range []platform.User{f.operator, f.viewer} {
		if code, _ := f.as(u, "GET", "/api/firewall/devices", nil); code != 403 {
			t.Fatalf("%s reads devices: %d", u.Username, code)
		}
		if code, _ := f.as(u, "POST", "/api/firewall/devices", in); code != 403 {
			t.Fatalf("%s adds devices: %d", u.Username, code)
		}
	}
	for _, bad := range []func(*DeviceInput){func(d *DeviceInput) { d.URL = "http://192.0.2.1" }, func(d *DeviceInput) { d.Target = "" }, func(d *DeviceInput) { d.Secret = "" }, func(d *DeviceInput) { d.Kind = "asa" }, func(d *DeviceInput) { d.Name = " " },
		func(d *DeviceInput) { d.Kind, d.Target = fwrules.OVH, "192.0.2.0/28" }} {
		x := in
		bad(&x)
		f.call("POST", "/api/firewall/devices", x, nil, 400)
	}
	var d Device
	raw := f.call("POST", "/api/firewall/devices", in, &d, 201)
	if strings.Contains(raw, "top-secret") || d.State != "ok" || len(d.Rules) != 1 || d.Drift != DriftNone || d.Model != "edge" || d.Writes {
		t.Fatalf("%s", raw)
	}
	if f.dev.config.Secret != "top-secret-key" {
		t.Fatal("the credentials were not used")
	}
	f.call("POST", "/api/firewall/devices", in, nil, 409)
	// A new address needs the credentials again.
	x := in
	x.Secret, x.URL, x.Revision = "", "https://192.0.2.9", d.Revision
	f.call("PUT", "/api/firewall/devices/"+d.ID, x, nil, 400)
	x.URL = in.URL
	x.Writes = true
	before := f.stepUps
	f.call("PUT", "/api/firewall/devices/"+d.ID, x, &d, 200)
	if !d.Writes || f.stepUps != before+1 || f.dev.config.Secret != "top-secret-key" {
		t.Fatalf("%+v", d)
	}
	f.call("PUT", "/api/firewall/devices/"+d.ID, x, nil, 409) // an old revision
	// It does not answer.
	f.dev.off = errors.New("pfSense could not be reached")
	f.call("POST", "/api/firewall/devices/"+d.ID+"/read", nil, &d, 200)
	if d.State != "error" || !strings.Contains(d.Message, "could not be reached") {
		t.Fatalf("%+v", d)
	}
	f.dev.off = nil
	// A rule set of another kind is refused, and one for a device is not
	// bound to Servers.
	other := f.set("Hetzner", fwrules.Hetzner, acceptPort("ssh", 22))
	x.RuleSetID, x.Revision = other.ID, d.Revision
	f.call("PUT", "/api/firewall/devices/"+d.ID, x, nil, 400)
	f.call("POST", "/api/firewall/rulesets", RuleSetInput{Name: "x", Ruleset: fwrules.Ruleset{Engine: fwrules.PfSense, Rules: []fwrules.Rule{acceptPort("ssh", 22)}}, Servers: []string{f.env}}, nil, 400)
	set := f.set("Edge Rules", fwrules.PfSense, acceptPort("ssh", 22))
	x.RuleSetID = set.ID
	f.call("PUT", "/api/firewall/devices/"+d.ID, x, &d, 200)
	if d.Drift != DriftNotApplied {
		t.Fatalf("drift %s", d.Drift)
	}
	var sets []RuleSet
	f.call("GET", "/api/firewall/rulesets", nil, &sets, 200)
	if i := slices.IndexFunc(sets, func(s RuleSet) bool { return s.ID == set.ID }); len(sets[i].Devices) != 1 || sets[i].Devices[0].Name != "Edge" {
		t.Fatalf("%+v", sets[i])
	}
	f.call("POST", "/api/firewall/rulesets/"+set.ID+"/archive", nil, nil, 409)
	f.call("PUT", "/api/firewall/rulesets/"+set.ID, RuleSetInput{Name: "Edge Rules", Version: 1, Ruleset: fwrules.Ruleset{Rules: []fwrules.Rule{acceptPort("ssh", 22)}}}, nil, 409)
	var targets []fwdevice.Target
	f.call("POST", "/api/firewall/devices/targets", map[string]string{"kind": fwrules.Hetzner, "secret": "x"}, &targets, 200)
	if len(targets) != 1 {
		t.Fatal(targets)
	}
	f.call("DELETE", "/api/firewall/devices/"+d.ID+"?revision=1", nil, nil, 409)
	d = f.read(d.ID)
	f.call("DELETE", "/api/firewall/devices/"+d.ID+"?revision="+strconv.Itoa(d.Revision), nil, nil, 204)
}

func (f *deviceFixture) connect(kind string, rules ...fwrules.Rule) (Device, RuleSet) {
	f.t.Helper()
	set := f.set("Edge Rules", kind, rules...)
	var d Device
	f.call("POST", "/api/firewall/devices", DeviceInput{Name: "Edge", Kind: kind, URL: "https://192.0.2.1", Target: "wan", User: "u", Secret: "secret", Writes: true, RuleSetID: set.ID}, &d, 201)
	return d, set
}

func TestDeviceChange(t *testing.T) {
	f := newDeviceFixture(t)
	d, set := f.connect(fwrules.PfSense, acceptPort("ssh", 22), acceptPort("web", 443))
	next := fwrules.DeviceRules(set.Ruleset, "wan")

	// Kept by Core once it reaches the firewall again.
	c := f.start(d.ID, "apply", "auto")
	if c.State != "queued" || !slices.Contains(f.launched, c.ID) {
		t.Fatalf("%+v", c)
	}
	f.call("DELETE", "/api/firewall/devices/"+d.ID+"?leaveRules=true&revision="+strconv.Itoa(d.Revision), nil, nil, 409)
	if err := f.m.runDeviceChange(f.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if c = f.change(c.ID); c.State != "confirmed" || !slices.Equal(f.dev.rules, next) || f.dev.kept != 1 {
		t.Fatalf("%+v %v", c, f.dev.rules)
	}
	if d = f.read(d.ID); d.Drift != DriftInSync || d.AppliedVersion != 1 || d.Change != nil {
		t.Fatalf("%+v", d)
	}
	// The same again changes nothing.
	c = f.start(d.ID, "apply", "auto")
	writes := f.dev.writes
	if err := f.m.runDeviceChange(f.ctx, c.ID); err != nil || f.change(c.ID).State != "unchanged" || f.dev.writes != writes {
		t.Fatal(err, f.change(c.ID).State)
	}
	// Someone changes them on the firewall.
	f.dev.rules = next[:1]
	f.call("POST", "/api/firewall/devices/"+d.ID+"/read", nil, &d, 200)
	if d.Drift != DriftDrifted || f.raised["firewall-drift:device:"+d.ID].Title == "" {
		t.Fatalf("%+v", d)
	}
	f.dev.rules = next
	f.call("POST", "/api/firewall/devices/"+d.ID+"/read", nil, &d, 200)
	if d.Drift != DriftInSync || !f.resolved["firewall-drift:device:"+d.ID] {
		t.Fatalf("%+v", d)
	}

	// Taking the SSH rule away asks for a person, and is taken back when
	// nobody keeps it.
	f.call("PUT", "/api/firewall/rulesets/"+set.ID, RuleSetInput{Name: "Edge Rules", Version: 1, Ruleset: fwrules.Ruleset{Engine: fwrules.PfSense, Rules: []fwrules.Rule{acceptPort("web", 443)}}}, nil, 200)
	f.setSettings(func(s *Settings) { s.RuleApproval = "never" })
	c = f.start(d.ID, "apply", "auto")
	if c.ConfirmMode != "manual" || !c.Broad {
		t.Fatalf("%+v", c)
	}
	if err := f.m.runDeviceChange(f.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if c = f.change(c.ID); c.State != "confirming" || c.Until == nil || len(f.dev.rules) != 2 {
		t.Fatalf("%+v", c)
	}
	f.advance(30 * time.Second)
	f.m.settleDevices(f.ctx)
	if f.change(c.ID).State != "confirming" {
		t.Fatal("taken back too early")
	}
	f.advance(31 * time.Second)
	// It cannot be reached at first: Core goes on trying.
	f.dev.off = errors.New("no route")
	f.m.settleDevices(f.ctx)
	if c = f.change(c.ID); c.State != "restoring" {
		t.Fatalf("%+v", c)
	}
	f.dev.off = nil
	f.m.settleDevices(f.ctx)
	if f.change(c.ID).State != "restoring" {
		t.Fatal("tried again at once")
	}
	f.advance(61 * time.Second)
	f.m.settleDevices(f.ctx)
	if c = f.change(c.ID); c.State != "rolled_back" || !slices.Equal(f.dev.rules, next) || !strings.Contains(c.Message, "previous rules are back") {
		t.Fatalf("%+v %v", c, f.dev.rules)
	}

	// Kept by hand.
	c = f.start(d.ID, "apply", "manual")
	_ = f.m.runDeviceChange(f.ctx, c.ID)
	f.call("POST", "/api/firewall/device-changes/"+c.ID+"/keep", nil, &c, 200)
	if c.State != "confirmed" {
		t.Fatalf("%+v", c)
	}
	f.call("POST", "/api/firewall/device-changes/"+c.ID+"/keep", nil, nil, 409)
	f.call("POST", "/api/firewall/device-changes/"+c.ID+"/rollback", nil, nil, 409)

	// Turning rule changes off takes a waiting one back.
	c = f.start(d.ID, "remove", "manual")
	_ = f.m.runDeviceChange(f.ctx, c.ID)
	if len(f.dev.rules) != 0 {
		t.Fatal(f.dev.rules)
	}
	f.m.stopAllChanges(f.ctx, "ada")
	if c = f.change(c.ID); c.State != "rolled_back" || len(f.dev.rules) != 2 {
		t.Fatalf("%+v", c)
	}
	var list []DeviceChange
	f.call("GET", "/api/firewall/device-changes?device="+d.ID, nil, &list, 200)
	if len(list) != 5 {
		t.Fatalf("%d changes", len(list))
	}
	// Removed for good, it can be disconnected.
	c = f.start(d.ID, "remove", "manual")
	_ = f.m.runDeviceChange(f.ctx, c.ID)
	f.call("POST", "/api/firewall/device-changes/"+c.ID+"/keep", nil, nil, 200)
	if d = f.read(d.ID); d.Drift != DriftNotApplied || len(d.owned) != 0 {
		t.Fatalf("%+v", d)
	}
}

// TestDeviceHalfWritten: a write that failed half way is put right.
func TestDeviceHalfWritten(t *testing.T) {
	f := newDeviceFixture(t)
	d, _ := f.connect(fwrules.OPNsense, acceptPort("ssh", 22), acceptPort("web", 443))
	c := f.start(d.ID, "apply", "auto")
	f.dev.writeErr = errors.New("OPNsense refused a rule")
	if err := f.m.runDeviceChange(f.ctx, c.ID); err == nil {
		t.Fatal("no error")
	}
	if c = f.change(c.ID); c.State != "failed" || len(f.dev.rules) != 0 || !strings.Contains(c.Message, "refused a rule") {
		t.Fatalf("%+v %v", c, f.dev.rules)
	}
	// Someone changed the rules between the preview and the write.
	c = f.start(d.ID, "apply", "auto")
	f.dev.rules = []string{`{"y":1}`}
	if err := f.m.runDeviceChange(f.ctx, c.ID); err == nil || f.change(c.ID).State != "failed" || f.dev.rules[0] != `{"y":1}` {
		t.Fatal(err)
	}
}

// TestDeviceTakesBack: a firewall that goes back by itself is not kept
// after it did.
func TestDeviceTakesBack(t *testing.T) {
	f := newDeviceFixture(t)
	f.dev.holds = true
	d, _ := f.connect(fwrules.MikroTik, acceptPort("ssh", 22))
	c := f.start(d.ID, "apply", "manual")
	_ = f.m.runDeviceChange(f.ctx, c.ID)
	if c = f.change(c.ID); c.State != "confirming" || c.token == "" || c.token == "token" {
		t.Fatalf("%+v", c)
	}
	f.dev.rules = f.dev.before
	if msg := f.call("POST", "/api/firewall/device-changes/"+c.ID+"/keep", nil, nil, 409); !strings.Contains(msg, "no longer had") {
		t.Fatal(msg)
	}
	if c = f.change(c.ID); c.State != "rolled_back" || len(f.dev.rules) != 0 {
		t.Fatalf("%+v", c)
	}
}

func TestDevicePreview(t *testing.T) {
	f := newDeviceFixture(t)
	drop := fwrules.Rule{ID: "all", Direction: fwrules.In, Action: fwrules.Drop, Proto: fwrules.TCP}
	d, set := f.connect(fwrules.PfSense, drop)
	var p DeviceChangePreview
	path := "/api/firewall/devices/" + d.ID + "/changes"
	f.call("POST", path+"/preview", DeviceChangeInput{}, &p, 200)
	if !p.Blocked || !strings.Contains(strings.Join(p.Warnings, " "), "could also block WeManageIt itself") || p.Others != 1 || p.Added != 2 { // one for IPv4, one for IPv6
		t.Fatalf("%+v", p)
	}
	f.call("POST", path, DeviceChangeInput{Digest: p.Digest, ConfirmDevice: "Edge", ConfirmRuleSet: set.Name}, nil, 409)
	// Broad changes wait for approval; only administrators answer.
	mgmt := fwrules.Rule{ID: "mgmt", Direction: fwrules.In, Action: fwrules.Accept, Remote: []string{"198.51.100.0/24", "192.0.2.50"}}
	f.call("PUT", "/api/firewall/rulesets/"+set.ID, RuleSetInput{Name: set.Name, Version: 1, Ruleset: fwrules.Ruleset{Engine: fwrules.PfSense, Rules: []fwrules.Rule{mgmt, drop}}}, nil, 200)
	c := f.start(d.ID, "apply", "auto")
	if c.State != "approval" || f.approval.Kind != DeviceApprovalKind || f.approval.RunID != c.ID {
		t.Fatalf("%+v", c)
	}
	if ok, _ := f.m.DeviceApprovalPermit(f.ctx, approvals.Approval{RunID: c.ID}, f.operator); ok {
		t.Fatal("an operator may approve")
	}
	f.call("POST", path+"/preview", DeviceChangeInput{}, nil, 409) // one at a time
	f.m.DeviceApprovalResolved(f.ctx, approvals.Approval{RunID: c.ID, State: "approved", Responder: "ben"})
	if c = f.change(c.ID); c.State != "queued" || c.AnsweredBy != "ben" || !slices.Contains(f.launched, c.ID) {
		t.Fatalf("%+v", c)
	}
	f.call("POST", "/api/firewall/device-changes/"+c.ID+"/rollback", nil, &c, 200)
	if c.State != "cancelled" {
		t.Fatalf("%+v", c)
	}
	// A stale digest and wrong names.
	f.call("POST", path, DeviceChangeInput{Digest: "x", ConfirmDevice: "Edge", ConfirmRuleSet: set.Name}, nil, 409)
	f.call("POST", path+"/preview", DeviceChangeInput{ConfirmMode: "auto"}, &p, 200)
	f.call("POST", path, DeviceChangeInput{ConfirmMode: "auto", Digest: p.Digest, ConfirmDevice: "edge", ConfirmRuleSet: set.Name}, nil, 400)
	f.setSettings(func(s *Settings) { s.RuleChanges = false })
	f.call("POST", path+"/preview", DeviceChangeInput{}, nil, 409)
}

// TestDeviceCloud: a cloud firewall only allows, asks a person to confirm,
// and a rule of others that is the same as a new one is refused where the
// provider keeps no names.
func TestDeviceCloud(t *testing.T) {
	f := newDeviceFixture(t)
	set := f.set("Cloud", fwrules.DigitalOcean, acceptPort("web", 443))
	var d Device
	f.call("POST", "/api/firewall/devices", DeviceInput{Name: "DO", Kind: fwrules.DigitalOcean, Target: "bb4b2611-3d72-467b-8602-280330ecd65c", Secret: "t", Writes: true, RuleSetID: set.ID}, &d, 201)
	var p DeviceChangePreview
	path := "/api/firewall/devices/" + d.ID + "/changes/preview"
	f.call("POST", path, DeviceChangeInput{}, &p, 200)
	if p.ConfirmMode != "manual" || p.Blocked || !strings.Contains(strings.Join(p.Warnings, " "), "does not allow SSH on port 22") {
		t.Fatalf("%+v", p)
	}
	f.dev.other = fwrules.DeviceRules(set.Ruleset, "")[0]
	if msg := f.call("POST", path, DeviceChangeInput{}, nil, 409); !strings.Contains(msg, "cannot tell them apart") {
		t.Fatal(msg)
	}
}
