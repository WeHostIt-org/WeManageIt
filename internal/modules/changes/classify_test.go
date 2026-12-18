package changes

import (
	"slices"
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	for kind, want := range map[string]string{
		"compose.deploy":          Deploys,
		"compose.pull":            Deploys, // Pull Images
		"compose.validate":        None,
		"host.packages":           Updates,
		"vulnerability.remediate": Remediation,
		"vulnerability.scan":      None,
		"compliance.remediate":    Remediation,
		"compliance.scan":         None,
		"backup.restore":          Restores,
		"backup.run":              None,
		"procedure.run":           Automation,
		"checkout.anything":       Automation,
		"iac.plan":                None,
		"iac.apply":               Deploys,
		"crowdsec.hub.change":     Other,
		"crowdsec.hub.upgrade":    Updates,
		"crowdsec.config.change":  Other,
		"crowdsec.restore":        Restores,
		"something.unknown":       Other,
	} {
		if got := Classify(kind); got != want {
			t.Errorf("Classify(%q) = %q, want %q", kind, got, want)
		}
	}
	// Proxmox Backup Server changes keep the retired plugin's class, so
	// freezes and overrides written for either kind hold both.
	if !Classified("proxmox.provisioning.create") || !Classified("proxmox.provisioning.adopt") || !Classified("proxmox.provisioning.template") ||
		!Classified("proxmox.provision") || !Classified("proxmox.template") || !Classified("proxmox.snapshot-cleanup") ||
		Classify("proxmox.node-upgrade") != Updates || !Classified("proxmox.access.token") || !Classified("proxmox.cluster.options") ||
		!Classified("proxmox.backupjob.save") || Classify("proxmox.backupjob.run") != None || Classify("proxmox.host-backup") != None {
		t.Fatal("provisioning kinds are not classified")
	}
	if Classify("proxmox.pbs.startGc") != Classify("plugin.wemanageit.pbs.startGc") || !Classified("proxmox.pbs.forgetSnapshot") || !Classified("plugin.wemanageit.pbs.forgetSnapshot") {
		t.Fatal("Proxmox Backup Server kinds")
	}
	if !Classified("compose.deploy") || !Classified("checkout.x") || !Classified("crowdsec.config.change") || Classified("something.unknown") {
		t.Fatal("Classified")
	}
}

func TestTargets(t *testing.T) {
	const (
		server = "11111111-1111-4111-8111-111111111111"
		stack  = "22222222-2222-4222-8222-222222222222"
		other  = "33333333-3333-4333-8333-333333333333"
	)
	servers, stacks := targets("stack:"+stack, []byte(`{"Environment":{"id":"`+server+`"},"targets":[{"kind":"stack","id":"`+other+`"}],
		"stages":[{"payload":"{\"environment_id\":\"`+other+`\"}"}],"name":"not-an-id"}`))
	if !slices.Equal(sortCopy(stacks), sortCopy([]string{stack, other})) || !slices.Equal(sortCopy(servers), sortCopy([]string{server, other})) {
		t.Fatalf("servers %v stacks %v", servers, stacks)
	}
	if s, st := targets("compose:x", []byte(`not json`)); len(s)+len(st) != 0 {
		t.Fatal("no targets in invalid payloads")
	}
}

func sortCopy(l []string) []string {
	c := slices.Clone(l)
	slices.Sort(c)
	return c
}

func TestScopeCovers(t *testing.T) {
	touched := scopeOf{servers: []string{"s1"}, stacks: []string{"k1"}, tags: []string{"env:prod", "web"}}
	for name, c := range map[string]struct {
		scope Scope
		want  bool
	}{
		"everything":        {Scope{Everything: true}, true},
		"server":            {Scope{Servers: []string{"S1"}}, true},
		"stack":             {Scope{Stacks: []string{"k1"}}, true},
		"tag":               {Scope{Tags: []string{"Web"}}, true},
		"environment":       {Scope{Environments: []string{"Prod"}}, true},
		"other environment": {Scope{Environments: []string{"staging"}}, false},
		"other server":      {Scope{Servers: []string{"s2"}}, false},
	} {
		if got := c.scope.covers(touched); got != c.want {
			t.Errorf("%s: covers = %v", name, got)
		}
	}
	// A change that names nothing is held only by freezes on everything.
	if (Scope{Servers: []string{"s1"}}).covers(scopeOf{unknown: true}) || !(Scope{Everything: true}).covers(scopeOf{unknown: true}) {
		t.Fatal("unknown scope")
	}
}

func TestFreezeTiming(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	f := defaults().Freeze
	f.Title = "Black Friday"
	f.Scope = Scope{Everything: true}
	f.Schedule.Strategy = "single"
	f.Schedule.Active = true
	from, to := now.Add(-time.Hour), now.Add(time.Hour)
	f.Schedule.Starts, f.Schedule.Ends = &from, &to
	if err := f.validate(); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(f.Classes, Restores) || f.Mode != "block" || f.Deferred != "wait" {
		t.Fatalf("defaults %+v", f)
	}
	f.timing(now)
	if !f.On || f.Current == nil || !f.Current.To.Equal(now.Add(time.Hour)) {
		t.Fatalf("timing %+v", f)
	}
	if u := f.until(now); u == nil || !u.Equal(now.Add(time.Hour)) {
		t.Fatalf("until %v", u)
	}
	f.Enabled = false
	f.timing(now)
	if f.On {
		t.Fatal("disabled freezes are off")
	}
	bad := f
	bad.Mode = "maybe"
	if bad.validate() == nil {
		t.Fatal("unknown mode accepted")
	}
}
