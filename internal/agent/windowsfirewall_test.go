package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
)

func TestWindowsFirewall(t *testing.T) {
	onWindows(t, "windowsfirewall.ps1")
	file := filepath.Join(t.TempDir(), "rules.json")
	t.Setenv("WMI_TEST_FIREWALL", file)
	theirs := `[{"Name":"File Sharing","Description":"","ApplicationName":"System","ServiceName":"","Protocol":6,"LocalPorts":"445","RemotePorts":"*","LocalAddresses":"*","RemoteAddresses":"LocalSubnet","Direction":1,"Action":1,"Profiles":3,"InterfaceTypes":"All","Grouping":"Files","On":true}]`
	if err := os.WriteFile(file, []byte(theirs), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Client{goos: "windows", config: Config{HostRoot: t.TempDir(), StateFile: filepath.Join(t.TempDir(), "agent.json"), Core: "https://203.0.113.9", FirewallManage: true}}
	m := c.firewallManager()
	m.reach = nil
	var timeout func()
	m.after = func(_ time.Duration, f func()) func() bool {
		timeout = f
		return func() bool { timeout = nil; return true }
	}
	ctx := context.Background()
	state := func() agentprotocol.FirewallState {
		return c.firewallState(ctx, agentprotocol.Task{Kind: agentprotocol.FirewallStateTask})
	}
	st := state()
	if st.State != agentprotocol.FirewallOK || len(st.Rules) != 1 || st.Rules[0].Ports != "445" || st.Rules[0].Chain != "Domain, Private" || st.Rules[0].Expressed || !st.Managed.Writable || !slices.Equal(st.Managed.Engines, []string{fwrules.Windows}) ||
		st.Managed.Digest != fwrules.DigestAbsent || !slices.Contains(st.Engines[0].Capabilities, agentprotocol.CapRollback) || len(st.Engines[0].Policies) != 6 || st.Engines[0].Policies[0].Policy != "drop" {
		raw, _ := json.MarshalIndent(st, "", " ")
		t.Fatalf("state %s", raw)
	}
	if !slices.ContainsFunc(st.Managed.Keep, func(p fwrules.Probe) bool { return p.Name == "DNS to 10.0.0.2" && p.Port == 53 }) || slices.ContainsFunc(st.Managed.Keep, func(p fwrules.Probe) bool { return strings.Contains(p.Name, "fec0") }) {
		t.Fatalf("keep %+v", st.Managed.Keep)
	}
	apply := func(id string, rules ...fwrules.Rule) agentprotocol.FirewallApplyResult {
		rs, err := fwrules.Normalize(fwrules.Ruleset{Engine: fwrules.Windows, Rules: rules})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(agentprotocol.FirewallApplyRequest{ChangeID: id, Ruleset: &rs, ScriptDigest: fwrules.ScriptDigest(fwrules.RenderTarget(&rs)), WindowSeconds: 60})
		return c.firewallApply(ctx, agentprotocol.Task{Kind: agentprotocol.FirewallApplyTask, Body: body})
	}
	smb := fwrules.Rule{ID: "smb", Direction: fwrules.In, Action: fwrules.Drop, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 445, To: 445}}, Remote: []string{"198.51.100.0/24"}}
	// Remote Desktop listens on 3390 here, and nobody said where from.
	if r := apply("c1", fwrules.Rule{ID: "all", Direction: fwrules.In, Action: fwrules.Drop, Remote: []string{"198.51.100.0/24"}}); r.State != agentprotocol.ApplyRefused || len(r.Blocked) == 0 || !strings.Contains(r.Blocked[0].Probe.Name, "3390") {
		t.Fatalf("a block of the way in: %+v", r)
	}
	if r := apply("c2", smb); r.State != agentprotocol.ApplyApplied {
		t.Fatalf("apply %+v", r)
	}
	if st = state(); len(st.Rules) != 2 || st.Managed.Pending == nil || st.Managed.Digest != fwrules.Digest(st.Managed.Ruleset) {
		t.Fatalf("applied %+v", st.Managed)
	}
	change := func(kind, id string) string {
		body, _ := json.Marshal(agentprotocol.FirewallChangeRequest{ChangeID: id})
		return c.firewallChange(ctx, agentprotocol.Task{Kind: kind, Body: body}).State
	}
	if got := change(agentprotocol.FirewallConfirmTask, "c2"); got != agentprotocol.ChangeConfirmed {
		t.Fatalf("confirm: %s", got)
	}
	// Not confirmed: the first rule set comes back.
	web := fwrules.Rule{ID: "web", Direction: fwrules.In, Action: fwrules.Accept, Proto: fwrules.TCP, Ports: []fwrules.PortRange{{From: 443, To: 443}}}
	before := st.Managed.Digest
	if r := apply("c3", web, smb); r.State != agentprotocol.ApplyApplied {
		t.Fatalf("second %+v", r)
	}
	timeout()
	if st = state(); st.Managed.Digest != before || st.Managed.LastRollback == nil || !st.Managed.LastRollback.OK || len(st.Rules) != 2 {
		t.Fatalf("rolled back %+v", st.Managed)
	}
	// One that Windows refuses leaves everything as it was.
	bad := web
	bad.Comment = "refuse me"
	if r := apply("c4", bad); r.State != agentprotocol.ApplyFailed || !strings.Contains(r.Message, "parameter is incorrect") {
		t.Fatalf("refused %+v", r)
	}
	if st = state(); st.Managed.Digest != before {
		t.Fatalf("after a refusal %+v", st.Managed)
	}
	// Changed by hand shows, and the other program's rule was never touched.
	raw, _ := os.ReadFile(file)
	if err := os.WriteFile(file, []byte(strings.Replace(string(raw), `"On": true,`, `"On": false,`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	raw = []byte(strings.Replace(string(raw), "198.51.100.0-", "198.51.100.9-", 1))
	_ = os.WriteFile(file, raw, 0o600)
	if st = state(); st.Managed.Digest != fwrules.DigestForeign || !strings.Contains(string(raw), "File Sharing") {
		t.Fatalf("by hand %+v", st.Managed)
	}
	// Listening ports.
	l := c.exposureListen(ctx, agentprotocol.Task{})
	if l.State != agentprotocol.ExposureOK || len(l.Sockets) != 3 || l.Sockets[0].Process != "sshd" || l.Sockets[0].Address != "fe80::1" {
		t.Fatalf("listening %+v", l)
	}
}

func TestWindowsFirewallOff(t *testing.T) {
	onWindows(t, "windowsfirewall.ps1")
	file := filepath.Join(t.TempDir(), "rules.json")
	_ = os.WriteFile(file, []byte("[]"), 0o600)
	t.Setenv("WMI_TEST_FIREWALL", file)
	t.Setenv("WMI_TEST_FIREWALL_OFF", "1")
	c := &Client{goos: "windows", config: Config{HostRoot: t.TempDir(), StateFile: filepath.Join(t.TempDir(), "agent.json"), FirewallManage: true}}
	st := c.firewallState(context.Background(), agentprotocol.Task{})
	if st.Managed.Writable || !strings.Contains(st.Managed.Message, "is off") || st.Engines[0].State != agentprotocol.FirewallInactive {
		t.Fatalf("%+v %+v", st.Managed, st.Engines)
	}
}

func TestWindowsFirewallLines(t *testing.T) {
	e, ok := parseWindowsFirewallLine("2027-01-02 10:11:12 DROP TCP 203.0.113.5 10.0.0.4 51234 445 52 S 1 0 64240 - - - RECEIVE 4", time.UTC)
	if !ok || e.Source != "203.0.113.5" || e.Port != 445 || e.Proto != "tcp" || e.At.Hour() != 10 {
		t.Fatalf("%+v %v", e, ok)
	}
	for _, l := range []string{"#Fields: date time action protocol", "2027-01-02 10:11:12 ALLOW TCP 1.1.1.1 2.2.2.2 1 2", ""} {
		if _, ok := parseWindowsFirewallLine(l, time.UTC); ok {
			t.Errorf("%q was read", l)
		}
	}
	r, ok := policyRule("v2.31|Action=Block|Active=TRUE|Dir=In|Protocol=6|Profile=Public|LPort=445|LPort=139|RA4=10.0.0.0/255.0.0.0|Name=No SMB|")
	if s := r.shown(); !ok || s.Ports != "445,139" || s.Chain != "Public" || s.Action != "drop" || s.Source != "10.0.0.0/255.0.0.0" || s.Table != "Group Policy" {
		t.Fatalf("%+v %v", s, ok)
	}
}
