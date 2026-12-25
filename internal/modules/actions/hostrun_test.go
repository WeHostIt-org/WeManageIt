package actions

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

const (
	srvA = "00000000-0000-0000-0000-00000000000a"
	srvB = "00000000-0000-0000-0000-00000000000b"
	srvC = "00000000-0000-0000-0000-00000000000c"
	srvD = "00000000-0000-0000-0000-00000000000d"
	srvE = "00000000-0000-0000-0000-00000000000e"
	grp1 = "00000000-0000-0000-0000-000000000101"
)

func TestHostCapableRuntimes(t *testing.T) {
	want := map[string]string{"sh": "sh", "bash": "bash", "python": "python3", "perl": "perl", "powershell": "pwsh"}
	for _, rt := range Runtimes {
		got, ok := want[rt.ID]
		if HostCapable(rt.ID) != ok || HostInterpreter(rt.ID) != got {
			t.Errorf("%s: capable %v interpreter %q", rt.ID, HostCapable(rt.ID), HostInterpreter(rt.ID))
		}
	}
	for _, interp := range hostInterpreters {
		found := false
		for _, a := range agentprotocol.HostScriptInterpreters {
			found = found || a == interp
		}
		if !found {
			t.Errorf("interpreter %s is not one the agent offers", interp)
		}
	}
}

func TestHostSettingsNormalized(t *testing.T) {
	h, err := HostSettings{Targets: HostTargets{Servers: []string{" " + strings.ToUpper(srvA), srvA}, Tags: []string{"Web", "web", ""}}}.normalized()
	if err != nil {
		t.Fatal(err)
	}
	if h.RunAs != "root" || h.TimeoutSeconds != 600 || !reflect.DeepEqual(h.Targets.Servers, []string{srvA}) || !reflect.DeepEqual(h.Targets.Tags, []string{"web"}) {
		t.Errorf("defaults and cleaning: %+v", h)
	}
	for name, in := range map[string]HostSettings{
		"no targets":     {},
		"bad user":       {RunAs: "Root;rm", Targets: HostTargets{Tags: []string{"web"}}},
		"long timeout":   {TimeoutSeconds: 86401, Targets: HostTargets{Tags: []string{"web"}}},
		"negative":       {TimeoutSeconds: -1, Targets: HostTargets{Tags: []string{"web"}}},
		"server by name": {Targets: HostTargets{Servers: []string{"web-01"}}},
		"fleet by name":  {Targets: HostTargets{Fleets: []string{"edge"}}},
	} {
		if _, err := in.normalized(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if h, err := (HostSettings{RunAs: "deploy", TimeoutSeconds: 86400, Targets: HostTargets{Fleets: []string{grp1}}}).normalized(); err != nil || h.RunAs != "deploy" {
		t.Errorf("valid settings refused: %v", err)
	}
}

func TestSplitTargetsSkipReasons(t *testing.T) {
	run, skipped := splitTargets([]hostServer{
		{ID: srvC, Name: "web-02", Kind: "docker", Agent: true, Enabled: true},
		{ID: srvA, Name: "media-02", Kind: "docker", Agent: true},
		{ID: srvB, Name: "edge-ber-1", Kind: "docker", Agent: true, Enabled: true, Container: true},
		{ID: srvD, Name: "k8s", Kind: "kubernetes", Agent: true, Enabled: true},
		{ID: srvE, Name: "legacy", Kind: "docker"},
		{ID: srvE + "a", Name: "laptop", Kind: "docker", Agent: true, Enabled: true, Personal: true},
		{ID: srvC, Name: "web-02", Kind: "docker", Agent: true, Enabled: true},
		{ID: srvE + "f", Name: "web-01", Kind: "docker", Agent: true, Enabled: true},
	})
	if got := targetNames(run); !reflect.DeepEqual(got, []string{"web-01", "web-02"}) {
		t.Errorf("run on %v", got)
	}
	want := map[string]string{"media-02": reasonNotEnabled, "edge-ber-1": reasonContainer, "k8s": reasonCluster, "legacy": reasonNoAgent, "laptop": reasonPersonal}
	if len(skipped) != len(want) {
		t.Fatalf("skipped %+v", skipped)
	}
	for _, s := range skipped {
		if want[s.Name] != s.Reason {
			t.Errorf("%s skipped for %q, want %q", s.Name, s.Reason, want[s.Name])
		}
	}
	if reasonNotEnabled != "Host Scripts Not Enabled" || reasonOffline != "Server Offline" {
		t.Error("the reasons the web shows changed")
	}
}

func targetNames(ts []HostTarget) []string {
	out := []string{}
	for _, t := range ts {
		out = append(out, t.Name)
	}
	return out
}

func TestHostOverlapKey(t *testing.T) {
	if got := hostKey("act", srvA); got != "action-host:act:"+srvA {
		t.Errorf("key %s", got)
	}
	if hostKey("a", srvA) == hostKey("a", srvB) || hostKey("a", srvA) == hostKey("b", srvA) {
		t.Error("keys of different Actions or Servers collide")
	}
}

func TestTargetsDigest(t *testing.T) {
	ab := []HostTarget{{ID: srvA}, {ID: srvB}}
	ba := []HostTarget{{ID: srvB}, {ID: srvA}}
	in := inputsHash("echo hi", map[string]string{"WMI_ARGS": `{"target":"web"}`})
	base := targetsDigest("sha", "bash", "root", ab, in)
	if base != targetsDigest("sha", "bash", "root", ba, in) {
		t.Error("the order of Servers changed the digest")
	}
	for name, d := range map[string]string{
		"another script": targetsDigest("sha2", "bash", "root", ab, in),
		"another user":   targetsDigest("sha", "bash", "deploy", ab, in),
		"another shell":  targetsDigest("sha", "sh", "root", ab, in),
		"fewer Servers":  targetsDigest("sha", "bash", "root", ab[:1], in),
		"more Servers":   targetsDigest("sha", "bash", "root", append(ab, HostTarget{ID: srvC}), in),
		"another input":  targetsDigest("sha", "bash", "root", ab, inputsHash("echo hi", map[string]string{"WMI_ARGS": `{"target":"db"}`})),
		"another set --": targetsDigest("sha", "bash", "root", ab, inputsHash("set -- \"$WMI_ARG_1\"\necho hi", map[string]string{"WMI_ARGS": `{"target":"web"}`})),
	} {
		if d == base {
			t.Errorf("%s did not change the digest", name)
		}
	}
}

func TestHostScriptArguments(t *testing.T) {
	main := &Schema{Main: true, Order: []string{"target", "count"}}
	script, env := hostScript("bash", "#!/bin/bash\necho $1\n", main, map[string]any{"target": "web", "count": float64(3)})
	if script != "#!/bin/bash\nset -- \"$WMI_ARG_1\" \"$WMI_ARG_2\"\necho $1\n" {
		t.Errorf("shell script %q", script)
	}
	if env["WMI_ARG_1"] != "web" || env["WMI_ARG_2"] != "3" || env["WMI_ARGS"] != `{"count":3,"target":"web"}` {
		t.Errorf("env %v", env)
	}
	// Values never reach the script text.
	script, _ = hostScript("sh", "echo hi", main, map[string]any{"target": "'; rm -rf /"})
	if strings.Contains(script, "rm -rf") {
		t.Errorf("a value is in the script: %q", script)
	}
	// Without inputs, or for other languages, the script is unchanged.
	for _, c := range []struct{ runtime, script string }{{"bash", "echo hi"}, {"python", "print(1)"}, {"powershell", "Write-Output 1"}} {
		got, env := hostScript(c.runtime, c.script, main, map[string]any{"target": "x"})
		if c.runtime != "bash" && got != c.script {
			t.Errorf("%s changed: %q", c.runtime, got)
		}
		if env["WMI_ARGS"] != `{"target":"x"}` {
			t.Errorf("%s WMI_ARGS %q", c.runtime, env["WMI_ARGS"])
		}
	}
	if got, _ := hostScript("bash", "echo hi", nil, map[string]any{"target": "x"}); got != "echo hi" {
		t.Errorf("no main function: %q", got)
	}
}

func TestSummarizeAndOutcome(t *testing.T) {
	targets := []HostRunTarget{{Status: "succeeded"}, {Status: "failed"}, {Status: "succeeded"}, {Status: "offline"}, {Status: "skipped"}}
	counts, text := summarize(targets)
	if text != "2 Succeeded, 1 Failed, 1 Offline, 1 Skipped" || counts["succeeded"] != 2 {
		t.Errorf("summary %q %v", text, counts)
	}
	if hostOutcome(targets) != "failed" {
		t.Error("a failed Server did not fail the run")
	}
	if hostOutcome([]HostRunTarget{{Status: "succeeded"}, {Status: "skipped"}}) != "succeeded" {
		t.Error("a skipped Server failed the run")
	}
	if hostOutcome([]HostRunTarget{{Status: "skipped"}}) != "failed" {
		t.Error("a run where nothing ran succeeded")
	}
	if _, text := summarize(nil); text != "No Servers" {
		t.Errorf("empty summary %q", text)
	}
}

func TestTailKeepsLastMiB(t *testing.T) {
	var k tail
	k.write([]byte(strings.Repeat("a", hostKeptOutput)))
	k.write([]byte("end"))
	if len(k.b) != hostKeptOutput || !strings.HasSuffix(string(k.b), "aend") {
		t.Errorf("kept %d bytes", len(k.b))
	}
}

// A script's output stays with its Server's result: the run's execution,
// which more people may read, gets status lines only.
func TestHostOutputNotInExecution(t *testing.T) {
	var b strings.Builder
	var kept tail
	var exit *agentprotocol.HostScriptEvent
	on := hostEvents(&b, "web-01", &kept, &exit)
	on(agentprotocol.HostScriptEvent{Event: "output", Output: []byte("password=hunter2\n")})
	on(agentprotocol.HostScriptEvent{Event: "truncated"})
	on(agentprotocol.HostScriptEvent{Event: "exit", ExitCode: 3})
	if strings.Contains(b.String(), "hunter2") || !strings.HasPrefix(b.String(), "[web-01] More than") {
		t.Errorf("execution output %q", b.String())
	}
	if string(kept.b) != "password=hunter2\n" || exit == nil || exit.ExitCode != 3 {
		t.Errorf("kept %q exit %+v", kept.b, exit)
	}
}

func TestHostDurationFits(t *testing.T) {
	if hostLimit() != hostRunLimit {
		t.Error("the execution limit is not the longest run that fits")
	}
	// One batch at the longest timeout fits, and so do two.
	if err := hostFits(64, hostMaxTimeout); err != nil {
		t.Errorf("64 Servers: %v", err)
	}
	if err := hostFits(128, hostMaxTimeout); err != nil {
		t.Errorf("128 Servers: %v", err)
	}
	if hostDuration(65, 600) != 2*hostDuration(1, 600)-10*time.Minute {
		t.Error("65 Servers are not two batches")
	}
	err := hostFits(129, hostMaxTimeout)
	if err == nil || !strings.Contains(err.Error(), "3 batches of 64") {
		t.Errorf("129 Servers at 24 hours: %v", err)
	}
	if err := hostFits(600, 600); err != nil {
		t.Errorf("600 Servers at 10 minutes: %v", err)
	}
	if hostDuration(0, 600) != hostDuration(1, 600) {
		t.Error("no Servers")
	}
}

func adminCtx() context.Context {
	return platform.WithUser(context.Background(), platform.User{ID: "u1", Username: "ada", Role: "admin"})
}

func TestHostNeedsInstanceAdministrator(t *testing.T) {
	m := &Module{}
	bash, python := mustRuntime(t, "bash"), mustRuntime(t, "go")
	hosts := Settings{Placement: PlacementHost, Host: &HostSettings{Targets: HostTargets{Tags: []string{"web"}}}}
	delegated := platform.WithDelegation(adminCtx(), platform.Delegation{Grant: "workspace:w:developer", Role: "operator"})
	if err := m.validateHost(delegated, &Input{}, bash, hosts); !errors.Is(err, errHostAdmin) {
		t.Errorf("a workspace developer raised to administrator: %v", err)
	}
	operator := platform.WithUser(context.Background(), platform.User{ID: "u2", Role: "operator"})
	if err := m.validateHost(operator, &Input{}, bash, hosts); !errors.Is(err, errHostAdmin) {
		t.Errorf("an operator: %v", err)
	}
	if err := m.validateHost(adminCtx(), &Input{}, python, hosts); err == nil || !strings.Contains(err.Error(), "POSIX Shell, Bash, Python, Perl and PowerShell") {
		t.Errorf("Go on hosts: %v", err)
	}
	if err := m.validateHost(adminCtx(), &Input{Codebase: "abc"}, bash, hosts); err == nil || !strings.Contains(err.Error(), "Codebases") {
		t.Errorf("a codebase: %v", err)
	}
	in := &Input{}
	if err := m.validateHost(adminCtx(), in, bash, hosts); err != nil || in.Settings.Host == nil || in.Settings.Host.RunAs != "root" {
		t.Errorf("valid host settings: %v %+v", err, in.Settings)
	}
	if !instanceAdmin(adminCtx()) || instanceAdmin(delegated) {
		t.Error("instanceAdmin")
	}
}

// fakeHost resolves targets without a database: Fleet group grp1 has
// media-02, web-01 and edge-ber-1, and the agents report as below.
func fakeHost(permitted map[string]bool) *Module {
	group := []HostMember{{ID: srvA, Name: "media-02", Kind: "docker"}, {ID: srvB, Name: "web-01", Kind: "docker"}, {ID: srvC, Name: "edge-ber-1", Kind: "docker"}}
	states := map[string]HostAgentState{srvA: {Agent: true, Online: true}, srvB: {Agent: true, Online: true, Enabled: true}, srvC: {Agent: true, Enabled: true, Container: true},
		srvD: {Agent: true, Enabled: true}}
	return &Module{
		Members: func(_ context.Context, groups, ids []string) ([]HostMember, error) {
			out := []HostMember{}
			if len(groups) > 0 {
				out = append(out, group...)
			}
			for _, id := range ids {
				out = append(out, HostMember{ID: id, Name: "db-" + id[len(id)-1:], Kind: "docker"})
			}
			return out, nil
		},
		HostAgents: HostAgents{
			State: func(_ context.Context, id string) HostAgentState { return states[id] },
			Run: func(context.Context, string, agentprotocol.HostScript, func(agentprotocol.HostScriptEvent)) error {
				return nil
			},
		},
		Permits: func(_ context.Context, _, grant string) bool { return permitted[grant] },
	}
}

func hostPayload(t HostTargets) payload {
	return payload{ActionID: "act", Name: "Rotate Logs", Runtime: "bash", Script: "logrotate -f /etc/logrotate.conf", Arguments: map[string]any{},
		Settings: Settings{Placement: PlacementHost, Host: &HostSettings{Targets: t}}}
}

func TestPrepareHostResolvesTargets(t *testing.T) {
	all := map[string]bool{"server:" + srvA + ":write": true, "server:" + srvB + ":write": true, "server:" + srvC + ":write": true, "server:" + srvD + ":write": true}
	m := fakeHost(all)
	admin := platform.User{ID: "u1", Username: "ada", Role: "admin"}
	s, err := m.prepareHost(context.Background(), admin, hostPayload(HostTargets{Fleets: []string{grp1}, Servers: []string{srvD}}), "ws", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if got := targetNames(s.Run); !reflect.DeepEqual(got, []string{"db-d", "web-01"}) {
		t.Errorf("runs on %v", got)
	}
	if got := targetNames(s.Skipped); !reflect.DeepEqual(got, []string{"edge-ber-1", "media-02"}) || s.Skipped[1].Reason != reasonNotEnabled {
		t.Errorf("skips %+v", s.Skipped)
	}
	if s.Host.RunAs != "root" || s.Host.TimeoutSeconds != 600 || s.Script != "logrotate -f /etc/logrotate.conf" {
		t.Errorf("prepared %+v", s)
	}
	// Every resolved Server needs the caller's write access, skipped or not.
	partial := map[string]bool{"server:" + srvB + ":write": true, "server:" + srvD + ":write": true, "server:" + srvC + ":write": true}
	if _, err := fakeHost(partial).prepareHost(context.Background(), admin, hostPayload(HostTargets{Fleets: []string{grp1}}), "ws", "manual"); err == nil || !strings.Contains(err.Error(), "You may not manage Server") {
		t.Errorf("a Server the caller may not manage: %v", err)
	}
	// Only instance administrators acting as themselves.
	delegated := platform.WithDelegation(context.Background(), platform.Delegation{Grant: "right:actions", Role: "operator"})
	if _, err := m.prepareHost(delegated, admin, hostPayload(HostTargets{Servers: []string{srvB}}), "ws", "manual"); !errors.Is(err, errHostAdmin) {
		t.Errorf("delegated: %v", err)
	}
	if _, err := m.prepareHost(context.Background(), platform.User{ID: "u2", Role: "operator"}, hostPayload(HostTargets{Servers: []string{srvB}}), "ws", "manual"); !errors.Is(err, errHostAdmin) {
		t.Errorf("operator: %v", err)
	}
	// Secret inputs are not sent to hosts.
	p := hostPayload(HostTargets{Servers: []string{srvB}})
	p.Schema = &Schema{Type: "object", Properties: map[string]*Schema{"token": {Type: "string", Resource: "secret"}}}
	if _, err := m.prepareHost(context.Background(), admin, p, "ws", "manual"); err == nil || !strings.Contains(err.Error(), "Secret inputs") {
		t.Errorf("secret input: %v", err)
	}
	// Without the agents' Host Scripts there are no host runs.
	if _, err := (&Module{}).prepareHost(context.Background(), admin, hostPayload(HostTargets{Servers: []string{srvB}}), "ws", "manual"); err == nil {
		t.Error("ran without agents")
	}
}
