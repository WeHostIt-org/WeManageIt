package recovery

import (
	"strings"
	"testing"
)

const (
	actionID = "11111111-1111-1111-1111-111111111111"
	credID   = "22222222-2222-2222-2222-222222222222"
	policyID = "33333333-3333-3333-3333-333333333333"
	serverID = "44444444-4444-4444-4444-444444444444"
)

func samplePlan() Definition {
	return Definition{
		Variables:    []Variable{{Name: "domain", Value: "shop.example.test"}},
		Environments: []Environment{{Name: "Drill", Values: map[string]string{"domain": "drill.example.test"}}},
		Stages: []Stage{
			{ID: "data", Name: "Data", Steps: []Step{
				{ID: "db", Type: StepRestore, Title: "Restore the database", Service: "database:a/db", Target: serverID, Backup: policyID},
			}},
			{ID: "apps", Name: "Apps", Steps: []Step{
				{ID: "app", Type: StepAction, Title: "Start the shop", Service: "stack:a/shop", Item: actionID, Credential: credID,
					Arguments: map[string]string{"host": "{{vars.domain}}"}, DependsOn: []string{"db"}},
				{ID: "look", Type: StepManual, Title: "Look at the shop", Instructions: "Open https://{{ vars.domain }} and sign in."},
			}},
		},
	}
}

func TestNormalizeAcceptsAPlan(t *testing.T) {
	d := samplePlan()
	if err := normalize(&d); err != nil {
		t.Fatal(err)
	}
	if got := len(d.refs()); got != 6 {
		t.Fatalf("refs: %d, want 6 (2 services, server, action, credential, policy)", got)
	}
	if got := variablesUsed(d.Stages[1].Steps[1]); len(got) != 1 || got[0] != "domain" {
		t.Fatalf("variables used: %v", got)
	}
}

func TestNormalizeRefuses(t *testing.T) {
	cases := map[string]func(d *Definition){
		"unknown step type": func(d *Definition) { d.Stages[0].Steps[0].Type = "shell" },
		"field of another type": func(d *Definition) {
			d.Stages[1].Steps[1].Credential = credID
		},
		"secret in an argument": func(d *Definition) {
			d.Stages[1].Steps[0].Arguments["token"] = "ghp_" + strings.Repeat("aB3dE5", 6)
		},
		"secret in a variable": func(d *Definition) {
			d.Variables[0].Value = "AKIA" + "IOSFODNN7EXAMPLE"
		},
		"secret in instructions": func(d *Definition) {
			d.Stages[1].Steps[1].Instructions = "password: " + "xoxb-123456789012-123456789012-" + strings.Repeat("a1B2", 6)
		},
		"duplicate ID":       func(d *Definition) { d.Stages[1].Steps[1].ID = "db" },
		"self dependency":    func(d *Definition) { d.Stages[0].Steps[0].DependsOn = []string{"db"} },
		"later stage":        func(d *Definition) { d.Stages[0].Steps[0].DependsOn = []string{"app"} },
		"unknown dependency": func(d *Definition) { d.Stages[1].Steps[0].DependsOn = []string{"gone"} },
		"circle": func(d *Definition) {
			d.Stages[1].Steps[0].DependsOn = []string{"look"}
			d.Stages[1].Steps[1].DependsOn = []string{"app"}
		},
		"malformed reference":    func(d *Definition) { d.Stages[1].Steps[0].Item = "../../etc" },
		"restore without target": func(d *Definition) { d.Stages[0].Steps[0].Target = "" },
		"override of no variable": func(d *Definition) {
			d.Environments[0].Values["other"] = "x"
		},
		"bad variable name": func(d *Definition) { d.Variables[0].Name = "1x" },
	}
	for name, mutate := range cases {
		d := samplePlan()
		mutate(&d)
		if err := normalize(&d); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	big := Definition{}
	for i := 0; i <= maxStages; i++ {
		big.Stages = append(big.Stages, Stage{ID: "s" + strings.Repeat("x", i%30) + string(rune('a'+i%26)), Name: "S"})
	}
	if err := normalize(&big); err == nil {
		t.Error("too many stages accepted")
	}
}

func TestYAMLRoundTrip(t *testing.T) {
	d := samplePlan()
	if err := normalize(&d); err != nil {
		t.Fatal(err)
	}
	raw, err := ExportYAML("Shop", "Bring the shop back", d)
	if err != nil {
		t.Fatal(err)
	}
	f, err := ImportYAML(raw)
	if err != nil {
		t.Fatalf("import of an export: %v\n%s", err, raw)
	}
	if f.Name != "Shop" || len(Diff(d, Definition{Variables: f.Variables, Environments: f.Environments, Stages: f.Stages})) != 0 {
		t.Fatalf("round trip changed the plan:\n%s", raw)
	}
}

func TestYAMLImportIsBounded(t *testing.T) {
	head := "kind: " + planKind + "\nname: x\n"
	cases := map[string]string{
		"too large":      head + "description: " + strings.Repeat("a", maxYAMLBytes) + "\n",
		"too deep":       head + "stages:\n" + strings.Repeat("  - ", 20) + "x\n",
		"alias":          head + "variables: &v\n  - {name: a, value: b}\nenvironments: *v\nstages: []\n",
		"anchor":         head + "variables:\n  - &v {name: a, value: b}\nstages: []\n",
		"unknown field":  head + "stages: []\nshell: rm -rf /\n",
		"unknown step":   head + "stages:\n  - id: s\n    name: S\n    steps:\n      - {id: a, type: shell, title: A}\n",
		"two documents":  head + "stages: []\n---\n" + head,
		"wrong kind":     "kind: something/v1\nname: x\nstages: []\n",
		"not yaml":       "kind: [",
		"billion laughs": head + "a: &a [\"x\",\"x\"]\nb: &b [*a,*a]\nc: &c [*b,*b]\nstages: []\n",
	}
	for name, raw := range cases {
		if _, err := ImportYAML([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDiffNamesFieldsNotValues(t *testing.T) {
	a := samplePlan()
	b := samplePlan()
	_ = normalize(&a)
	b.Variables[0].Value = "new.example.test"
	b.Stages[1].Steps[0].Arguments = map[string]string{"host": "other"}
	b.Stages[1].Steps = append(b.Stages[1].Steps, Step{ID: "more", Type: StepWait, Title: "Wait", Minutes: 5})
	b.Stages[0].Name = "Databases"
	b.Stages[1].Steps[0], b.Stages[1].Steps[1] = b.Stages[1].Steps[1], b.Stages[1].Steps[0]
	_ = normalize(&b)
	changes := Diff(a, b)
	want := map[string]string{"variable:domain": "changed", "step:app": "changed", "step:more": "added", "stage:data": "changed", "step:look": "moved"}
	got := map[string]string{}
	for _, c := range changes {
		got[c.Of+":"+c.ID] = c.Kind
		for _, f := range c.Fields {
			if strings.Contains(f, "example") || strings.Contains(f, "other") {
				t.Fatalf("a diff shows a value: %+v", c)
			}
		}
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	if len(Diff(a, a)) != 0 {
		t.Error("a plan differs from itself")
	}
}

func TestSuggestFollowsTheServiceMap(t *testing.T) {
	d := samplePlan()
	d.Stages[1].Steps[0].DependsOn = nil
	_ = normalize(&d)
	services := map[string]ServiceFacts{
		"stack:a/shop":  {Key: "stack:a/shop", Name: "Shop", DependsOn: []string{"database:a/db"}},
		"database:a/db": {Key: "database:a/db", Name: "Orders"},
	}
	// The database's step is in an earlier stage: nothing to suggest.
	if s := Suggest(d, services); len(s) != 0 {
		t.Fatalf("stages already order them: %+v", s)
	}
	// Same stage and no wait: suggest it.
	d.Stages[1].Steps = append(d.Stages[1].Steps, d.Stages[0].Steps[0])
	d.Stages[0].Steps = []Step{{ID: "w", Type: StepWait, Title: "Wait", Minutes: 1}}
	s := Suggest(d, services)
	if len(s) != 1 || s[0].Step != "app" || s[0].After != "db" || !strings.Contains(s[0].Reason, "Shop depends on Orders") {
		t.Fatalf("suggestions: %+v", s)
	}
	d.Stages[1].Steps[0].DependsOn = []string{"db"}
	if s := Suggest(d, services); len(s) != 0 {
		t.Fatalf("a kept dependency is suggested again: %+v", s)
	}
}

func TestFromServicesOrdersByTheServiceMap(t *testing.T) {
	stream := StreamFacts{PermKind: "backup-policy", PermID: policyID}
	list := []ServiceFacts{
		{Key: "stack:a/shop", Name: "Shop", ServerID: serverID, DependsOn: []string{"database:a/db", "server:" + serverID}},
		{Key: "database:a/db", Name: "Orders", ServerID: serverID, DependsOn: []string{"server:" + serverID},
			Parts: []PartFacts{{Name: "data", Streams: []StreamFacts{stream}}}},
		{Key: "server:" + serverID, Name: "alpha", ServerID: serverID},
	}
	d := FromServices(list, func(id string) bool { return id == policyID })
	if err := normalize(&d); err != nil {
		t.Fatal(err)
	}
	if len(d.Stages) != 3 {
		t.Fatalf("stages: %d, want 3", len(d.Stages))
	}
	order := []string{d.Stages[0].Steps[0].Service, d.Stages[1].Steps[0].Service, d.Stages[2].Steps[0].Service}
	if order[0] != "server:"+serverID || order[1] != "database:a/db" || order[2] != "stack:a/shop" {
		t.Fatalf("order: %v", order)
	}
	if s := d.Stages[1].Steps[0]; s.Type != StepRestore || s.Backup != policyID {
		t.Fatalf("the database restores from its policy: %+v", s)
	}
	// A policy the person may not use is not put in.
	d = FromServices(list, func(string) bool { return false })
	if s := d.Stages[1].Steps[0]; s.Type != StepManual || s.Backup != "" {
		t.Fatalf("a policy the person may not use was used: %+v", s)
	}
}

func TestFromRunbookMasksSecretsAndKeepsOnlyUsableItems(t *testing.T) {
	src := RunbookSource{Name: "Restore", Steps: []RunbookStep{
		{Kind: "instruction", Title: "Get ready", Section: "Prepare", Body: "Use token ghp_" + strings.Repeat("aB3dE5", 6) + " to sign in"},
		{Kind: "action", Title: "Run it", Item: actionID, Arguments: map[string]any{"n": 3}},
		{Kind: "action", Title: "Run another", Item: credID},
		{Kind: "check", Title: "Check", Section: "Verify"},
	}}
	d, masked := fromRunbook(src, func(kind, id string) bool { return kind == StepAction && id == actionID })
	if err := normalize(&d); err != nil {
		t.Fatalf("an imported runbook is a valid plan: %v", err)
	}
	if masked != 1 || strings.Contains(d.Stages[0].Steps[0].Instructions, "ghp_") {
		t.Fatalf("secrets are masked: %d %q", masked, d.Stages[0].Steps[0].Instructions)
	}
	if s := d.Stages[0].Steps[1]; s.Type != StepAction || s.Arguments["n"] != "3" {
		t.Fatalf("a usable Action stays runnable: %+v", s)
	}
	if s := d.Stages[0].Steps[2]; s.Type != StepManual || s.Item != "" {
		t.Fatalf("an Action the person may not run becomes manual: %+v", s)
	}
	if len(d.Stages) != 2 || d.Stages[1].Name != "Verify" {
		t.Fatalf("stages: %+v", d.Stages)
	}
}

func TestMayUseGainsNoRightByMoving(t *testing.T) {
	d := samplePlan()
	_ = normalize(&d)
	// The person may see the Credential but not use it.
	rs := &resolver{see: Seer{Service: func(ServiceFacts) bool { return true }}, cache: map[string]refState{
		"service:database:a/db": {Found: true, Level: 2}, "service:stack:a/shop": {Found: true, Level: 2},
		"server:" + serverID: {Found: true, Level: 2}, "backup-policy:" + policyID: {Found: true, Level: 2},
		"action:" + actionID: {Found: true, Level: 2}, "credential:" + credID: {Found: true, Level: 1},
	}}
	if !rs.visible(d) {
		t.Fatal("the plan is visible")
	}
	if err := rs.mayUse(d, d); err != nil {
		t.Fatalf("unchanged steps keep their references: %v", err)
	}
	if err := rs.mayUse(Definition{}, d); err == nil {
		t.Fatal("a new plan with a Credential the person may not use was accepted")
	}
	moved := samplePlan()
	moved.Stages[1].Steps[0].Credential = ""
	moved.Stages[0].Steps[0].Credential = credID
	_ = normalize(&moved)
	if err := rs.mayUse(d, moved); err == nil {
		t.Fatal("moving a Credential into another step was accepted")
	}
	changed := samplePlan()
	changed.Stages[1].Steps[0].Arguments = map[string]string{"host": "elsewhere"}
	_ = normalize(&changed)
	if err := rs.mayUse(d, changed); err == nil {
		t.Fatal("changing a step that uses a Credential the person may not use was accepted")
	}
	rs.cache["credential:"+credID] = refState{Found: true, Level: 0}
	if rs.visible(d) {
		t.Fatal("a plan with a hidden Credential is visible")
	}
	rs.cache["credential:"+credID] = refState{Found: false}
	if !rs.visible(d) {
		t.Fatal("a missing Credential hides nothing")
	}
}
