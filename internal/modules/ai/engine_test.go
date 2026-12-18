package ai

import (
	"context"
	"net/netip"
	"strings"
	"testing"
)

func allowFacts(groups ...string) facts {
	return facts{hasUse: true, hasAct: true, actEnabled: true, errorHelp: true, logs: true, groups: groups}
}

func TestDecideDeniesByDefault(t *testing.T) {
	d := decide(Question{UserID: "u1", Node: "infrastructure", Capability: "read.state"}, nil, allowFacts())
	if d.Allowed || d.Layer != "default" {
		t.Fatalf("nothing is on until someone turns it on: %+v", d)
	}
}

func TestDecideUnknownNodeAndCapability(t *testing.T) {
	rules := []Rule{{Layer: "instance", Node: "infrastructure", Capability: "read.state", Effect: "allow"}}
	for _, q := range []Question{
		{UserID: "u1", Node: "no-such-area", Capability: "read.state"},
		{UserID: "u1", Node: "infrastructure/no-such-page", Capability: "read.state"},
		{UserID: "u1", Node: "infrastructure", Capability: "read.everything"},
		{UserID: "u1", Node: "", Capability: "read.state"},
	} {
		if d := decide(q, rules, allowFacts()); d.Allowed {
			t.Fatalf("%+v is unknown and must be denied: %+v", q, d)
		}
	}
}

func TestDecideSecretsNeverReadable(t *testing.T) {
	rules := []Rule{{Layer: "instance", Node: "infrastructure", Capability: capSecrets, Effect: "allow"}}
	if d := decide(Question{UserID: "u1", Node: "infrastructure", Capability: capSecrets}, rules, allowFacts()); d.Allowed {
		t.Fatal("secrets are never readable, whatever the rules say")
	}
	if err := checkChanges("instance", []RuleChange{{Node: "infrastructure", Capability: capSecrets, Effect: "allow"}}); err == nil {
		t.Fatal("no rule may name read.secrets")
	}
}

func TestDecideInheritsDownTheTree(t *testing.T) {
	page := pages[0].Key
	cat := strings.Split(page, "/")[0]
	rules := []Rule{{Layer: "instance", Node: cat, Capability: "explain", Effect: "allow"}}
	if d := decide(Question{UserID: "u1", Node: page, Capability: "explain"}, rules, allowFacts()); !d.Allowed {
		t.Fatalf("a category's allow reaches its pages: %+v", d)
	}
	if d := decide(Question{UserID: "u1", Node: page, Capability: "read.state"}, rules, allowFacts()); d.Allowed {
		t.Fatal("capabilities are switched on one by one")
	}
}

func TestDecideItemDenyBeatsCategoryAllow(t *testing.T) {
	rules := []Rule{
		{Layer: "instance", Node: "infrastructure", Capability: "read.state", Effect: "allow"},
		{Layer: "instance", Node: "infrastructure", Capability: "read.state", ItemKind: "server", ItemID: "db-1", Effect: "deny"},
	}
	if d := decide(Question{UserID: "u1", Node: "infrastructure", Capability: "read.state", ItemKind: "server", ItemID: "db-1"}, rules, allowFacts()); d.Allowed || d.Layer != "item" {
		t.Fatalf("an item deny beats a category allow: %+v", d)
	}
	if d := decide(Question{UserID: "u1", Node: "infrastructure", Capability: "read.state", ItemKind: "server", ItemID: "web-1"}, rules, allowFacts()); !d.Allowed {
		t.Fatalf("other items keep the category's allow: %+v", d)
	}
}

func TestDecideUserCannotWidenGroupDeny(t *testing.T) {
	rules := []Rule{
		{Layer: "instance", Node: "infrastructure", Capability: "logs", Effect: "allow"},
		{Layer: "group", Subject: "g-ops", Node: "infrastructure", Capability: "logs", Effect: "deny"},
		{Layer: "user", Subject: "u1", Node: "infrastructure", Capability: "logs", Effect: "allow"},
	}
	if d := decide(Question{UserID: "u1", Node: "infrastructure", Capability: "logs"}, rules, allowFacts("g-ops")); d.Allowed {
		t.Fatalf("a person cannot widen what a group denied: %+v", d)
	}
	// A person's own allow never counts, even with nothing denying.
	only := []Rule{{Layer: "user", Subject: "u1", Node: "infrastructure", Capability: "logs", Effect: "allow"}}
	if d := decide(Question{UserID: "u1", Node: "infrastructure", Capability: "logs"}, only, allowFacts()); d.Allowed {
		t.Fatalf("a person's own allow widens nothing: %+v", d)
	}
	if err := checkChanges("user", []RuleChange{{Node: "infrastructure", Capability: "logs", Effect: "allow"}}); err == nil {
		t.Fatal("the user layer takes no allow")
	}
	// A person may narrow.
	narrow := []Rule{
		{Layer: "instance", Node: "infrastructure", Capability: "logs", Effect: "allow"},
		{Layer: "user", Subject: "u1", Node: "infrastructure", Capability: "logs", Effect: "deny"},
	}
	if d := decide(Question{UserID: "u1", Node: "infrastructure", Capability: "logs"}, narrow, allowFacts()); d.Allowed || d.Layer != "user" {
		t.Fatalf("a person narrows for themselves: %+v", d)
	}
	if d := decide(Question{UserID: "u2", Node: "infrastructure", Capability: "logs"}, narrow, allowFacts()); !d.Allowed {
		t.Fatalf("one person's deny is theirs only: %+v", d)
	}
}

func TestDecideGroupsApplyToMembersOnly(t *testing.T) {
	rules := []Rule{{Layer: "group", Subject: "g-ops", Node: "infrastructure", Capability: "explain", Effect: "allow"}}
	if d := decide(Question{UserID: "u1", Node: "infrastructure", Capability: "explain"}, rules, allowFacts("g-ops")); !d.Allowed {
		t.Fatalf("members get their group's allow: %+v", d)
	}
	if d := decide(Question{UserID: "u2", Node: "infrastructure", Capability: "explain"}, rules, allowFacts("g-dev")); d.Allowed {
		t.Fatalf("others do not: %+v", d)
	}
}

func TestDecidePolicyAndRights(t *testing.T) {
	rules := []Rule{{Layer: "instance", Node: "infrastructure", Capability: "act", Effect: "allow"}, {Layer: "instance", Node: "infrastructure", Capability: "explain", Effect: "allow"}}
	q := Question{UserID: "u1", Node: "infrastructure", Capability: "explain"}
	f := allowFacts()
	f.killSwitch = true
	if decide(q, rules, f).Allowed {
		t.Fatal("the kill switch stops all AI")
	}
	f = allowFacts()
	f.hasUse = false
	if decide(q, rules, f).Allowed {
		t.Fatal("AI needs the Use AI right")
	}
	act := Question{UserID: "u1", Node: "infrastructure", Capability: "act"}
	f = allowFacts()
	f.actEnabled = false
	if decide(act, rules, f).Allowed {
		t.Fatal("acting needs the policy's act tier")
	}
	f = allowFacts()
	f.hasAct = false
	if decide(act, rules, f).Allowed {
		t.Fatal("acting needs the Act With AI right")
	}
	if !decide(act, rules, allowFacts()).Allowed {
		t.Fatal("acting is allowed with the rule, the right and the tier")
	}
	act.Tier = "read"
	if d := decide(act, rules, allowFacts()); d.Allowed || d.Layer != "tier" {
		t.Fatalf("a read tier key never acts: %+v", d)
	}
}

func TestCatalogKeysAreUniqueAndNested(t *testing.T) {
	seen := map[string]bool{}
	for _, list := range [][]Node{categories, pages, tabs} {
		for _, n := range list {
			if seen[n.Key] {
				t.Fatalf("%s is listed twice", n.Key)
			}
			seen[n.Key] = true
		}
	}
	for _, p := range pages {
		cat, _, ok := strings.Cut(p.Key, "/")
		if !ok || !seen[cat] {
			t.Fatalf("page %s has no category", p.Key)
		}
	}
	for _, k := range []string{"ai", "ai/ai-overview", "ai/ai-permissions", "infrastructure"} {
		if !knownNode(k) {
			t.Fatalf("%s should be in the tree", k)
		}
	}
}

func TestPresetsOnlyNameKnownCapabilities(t *testing.T) {
	for _, p := range Presets {
		changes := presetChanges(p, []string{"infrastructure"})
		if err := checkChanges("instance", changes); err != nil {
			t.Fatalf("preset %s: %v", p.ID, err)
		}
	}
}

func TestDiffShowsOverriddenChildren(t *testing.T) {
	current := []Rule{{Layer: "instance", Node: "infrastructure/servers", Capability: "logs", Effect: "deny"}}
	d := diff(current, []RuleChange{{Node: "infrastructure", Capability: "logs", Effect: "allow"}})
	if len(d) != 1 || d[0].Before != "inherit" || len(d[0].Overridden) != 1 {
		t.Fatalf("diff: %+v", d)
	}
	if got := diff(current, []RuleChange{{Node: "infrastructure/servers", Capability: "logs", Effect: "deny"}}); len(got) != 0 {
		t.Fatalf("an unchanged rule is not a change: %+v", got)
	}
}

func TestCheckAddrLocality(t *testing.T) {
	cases := []struct {
		ip    string
		local bool
		ok    bool
	}{
		{"10.0.0.5", true, true},
		{"127.0.0.1", true, true},
		{"8.8.8.8", true, false},
		{"8.8.8.8", false, true},
		{"10.0.0.5", false, false},
		{"169.254.169.254", true, false},
		{"169.254.169.254", false, false},
	}
	for _, c := range cases {
		err := checkAddr(netip.MustParseAddr(c.ip), c.local)
		if (err == nil) != c.ok {
			t.Fatalf("%s local=%v: %v", c.ip, c.local, err)
		}
	}
}

func TestCheckEndpoint(t *testing.T) {
	m := &Module{Resolve: func(_ context.Context, host string) ([]string, error) {
		switch host {
		case "ollama.internal":
			return []string{"10.1.2.3"}, nil
		case "mixed.example":
			return []string{"10.1.2.3", "203.0.113.9"}, nil
		case "meta.example":
			return []string{"169.254.169.254"}, nil
		}
		return []string{"203.0.113.10"}, nil
	}}
	ctx := context.Background()
	if ep, local, err := m.checkEndpoint(ctx, "http://ollama.internal:11434/v1/"); err != nil || !local || ep != "http://ollama.internal:11434/v1" {
		t.Fatalf("private name: %q %v %v", ep, local, err)
	}
	if _, local, err := m.checkEndpoint(ctx, "https://llm.example/v1"); err != nil || local {
		t.Fatalf("public name is cloud: %v %v", local, err)
	}
	for _, bad := range []string{"http://llm.example/v1", "http://meta.example/", "http://169.254.169.254/", "http://mixed.example/v1", "ftp://ollama.internal/", "http://user:pw@ollama.internal/", "http://ollama.internal/?k=v", ""} {
		if _, _, err := m.checkEndpoint(ctx, bad); err == nil {
			t.Fatalf("%q should be refused", bad)
		}
	}
}

func TestScrubHidesKeys(t *testing.T) {
	err := scrub(errString("provider said: bad key sk-test-123456"), "sk-test-123456")
	if strings.Contains(err.Error(), "sk-test") {
		t.Fatal("a key leaked into an error")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// AI4: Error Help and logs have their own policy switches; while a switch
// is off no rule allows them, and on, the rules still decide per item.
func TestDecideHelpSwitches(t *testing.T) {
	rules := []Rule{
		{Layer: "instance", Node: "infrastructure", Capability: "error_help", Effect: "allow"},
		{Layer: "instance", Node: "infrastructure", Capability: "logs", Effect: "allow"},
		{Layer: "instance", Node: "infrastructure/containers", ItemKind: "container", ItemID: "db", Capability: "logs", Effect: "deny"},
	}
	help := Question{UserID: "u1", Node: "infrastructure/containers", Capability: "error_help"}
	logs := Question{UserID: "u1", Node: "infrastructure/containers", Capability: "logs", ItemKind: "container", ItemID: "web"}
	f := allowFacts()
	f.errorHelp, f.logs = false, false
	if d := decide(help, rules, f); d.Allowed || d.Layer != "policy" {
		t.Fatalf("Error Help is off until the policy turns it on: %+v", d)
	}
	if d := decide(logs, rules, f); d.Allowed || d.Layer != "policy" {
		t.Fatalf("logs are off until the policy turns them on: %+v", d)
	}
	if !decide(help, rules, allowFacts()).Allowed || !decide(logs, rules, allowFacts()).Allowed {
		t.Fatal("with the switches on, the rules allow")
	}
	logs.ItemID = "db"
	if d := decide(logs, rules, allowFacts()); d.Allowed || d.Layer != "item" {
		t.Fatalf("a container's own rule turns its logs off: %+v", d)
	}
	if decide(Question{UserID: "u1", Node: "infrastructure", Capability: "logs"}, nil, allowFacts()).Allowed {
		t.Fatal("with the switch on and no rule, logs stay off")
	}
}

// The assistant and AI clients never propose or take an act on recovery runs
// or drills, whatever the rules allow: people start, approve and decide them.
func TestDecideRecoveryRunsAndDrillsArePeopleOnly(t *testing.T) {
	for _, node := range []string{"backup-recovery/recovery-runs", "backup-recovery/recovery-drills"} {
		for _, capability := range []string{"act", "propose"} {
			rules := []Rule{{Layer: "instance", Node: "backup-recovery", Capability: capability, Effect: "allow"}, {Layer: "instance", Node: node, Capability: capability, Effect: "allow"}}
			if d := decide(Question{UserID: "u1", Node: node, Capability: capability}, rules, allowFacts()); d.Allowed || !strings.Contains(d.Reason, "people only") {
				t.Errorf("%s %s: %+v", node, capability, d)
			}
		}
		rules := []Rule{{Layer: "instance", Node: node, Capability: "read.state", Effect: "allow"}}
		if d := decide(Question{UserID: "u1", Node: node, Capability: "read.state"}, rules, allowFacts()); !d.Allowed {
			t.Errorf("%s may still be read: %+v", node, d)
		}
	}
	rules := []Rule{{Layer: "instance", Node: "backup-recovery/recovery-plans", Capability: "propose", Effect: "allow"}}
	if d := decide(Question{UserID: "u1", Node: "backup-recovery/recovery-plans", Capability: "propose"}, rules, allowFacts()); !d.Allowed {
		t.Errorf("plans may still be proposed: %+v", d)
	}
}
