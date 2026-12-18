package proxmox

import (
	"strings"
	"testing"
)

// TestFirewallChecks covers scopes, rule and option checks, the lockout
// guard's matching and the dead-man switch's scripts.
func TestFirewallChecks(t *testing.T) {
	for in, ok := range map[string]bool{"datacenter": true, "node:pve1": true, "guest:100": true, "group:web": true,
		"guest:99": false, "node:a b": false, "group:x;rm": false, "cluster": false, "datacenter:x": false} {
		if _, err := parseScope(in); (err == nil) != ok {
			t.Errorf("parseScope(%q)", in)
		}
	}
	dc, _ := parseScope("datacenter")
	f, err := ruleForm(FirewallRuleInput{Type: "in", Action: "accept", Proto: "tcp", Dport: "22,8006", Source: "+trusted", Comment: "admins", Enable: true}, dc)
	if err != nil || f.Get("action") != "ACCEPT" || f.Get("dport") != "22,8006" || f.Get("enable") != "1" {
		t.Fatalf("%v %v", f, err)
	}
	for _, bad := range []FirewallRuleInput{
		{Type: "in", Action: "ALLOW"},
		{Type: "in", Action: "ACCEPT", Dport: "22"},
		{Type: "in", Action: "ACCEPT", Proto: "tcp", Dport: "22; rm -rf /"},
		{Type: "in", Action: "ACCEPT", Source: "$(id)"},
		{Type: "in", Action: "ACCEPT", Comment: "two\nlines"},
		{Type: "group", Action: "x"},
		{Type: "in", Action: "ACCEPT", Log: "loud"},
	} {
		if _, err := ruleForm(bad, dc); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	guest, _ := parseScope("guest:100")
	if _, err := ruleForm(FirewallRuleInput{Type: "forward", Action: "DROP"}, guest); err == nil {
		t.Error("forward rule on a guest")
	}
	if o, err := optionsForm(map[string]string{"enable": "1", "policy_in": "drop"}, dc); err != nil || o.Get("policy_in") != "DROP" {
		t.Fatalf("%v %v", o, err)
	}
	if _, err := optionsForm(map[string]string{"hookscript": "x"}, dc); err == nil {
		t.Error("unknown option")
	}
	if _, err := optionsForm(map[string]string{"enable": "1"}, FirewallScope{Kind: "group", Name: "web"}); err == nil {
		t.Error("group options")
	}

	rules := []FirewallRuleView{
		{Type: "in", Action: "ACCEPT", Macro: "SSH", Enable: true},
		{Type: "in", Action: "ACCEPT", Proto: "tcp", Dport: "8000:8100", Enable: true},
		{Type: "in", Action: "ACCEPT", Proto: "udp", Dport: "51820", Enable: false},
	}
	missing, err := missingAllows(rules, []AllowRule{{Name: "SSH", Proto: "tcp", Port: 22}, {Name: "Web", Proto: "tcp", Port: 8006}, {Name: "VPN", Proto: "udp", Port: 51820}})
	if err != nil || len(missing) != 1 || missing[0].Name != "VPN" {
		t.Fatalf("missing %+v %v", missing, err)
	}
	if _, err := missingAllows(nil, []AllowRule{{Proto: "icmp", Port: 1}}); err == nil {
		t.Error("bad required rule")
	}
	if !portIn("22,80:90", 85) || portIn("22,80:90", 91) {
		t.Error("portIn")
	}

	id := "0f6c2a1e-1111-4222-8333-944455556666"
	arm := armScript(id, "pve1", 120)
	for _, want := range []string{"/etc/pve/nodes/pve1/host.fw", "--on-active=120s", "wmi-pvefw-" + id, "echo armed"} {
		if !strings.Contains(arm, want) {
			t.Errorf("arm script lacks %q", want)
		}
	}
	if !strings.Contains(confirmScript(id), "systemctl stop wmi-pvefw-"+id+".timer") || !strings.Contains(rollbackScript(id), id+"/restore.sh") {
		t.Error("confirm or rollback script")
	}
	if fwChangeID.MatchString("x; reboot") {
		t.Error("change ID pattern")
	}
}
