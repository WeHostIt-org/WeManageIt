package proxmox

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestRenderMasksAndQuotes fills placeholders from a step's own values
// first, quotes for the shell with |q, masks secrets and lists what has no
// value.
func TestRenderMasksAndQuotes(t *testing.T) {
	own := map[string]string{"port": "2222"}
	vars := map[string]string{"user": "o'brien", "token": "s3cret", "port": "22"}
	secrets := map[string]bool{"token": true}
	out, missing := render("u={{user|q}} p={{ port }} t={{token}} x={{nothing}}", own, vars, secrets, "ssh", true)
	if out != `u='o'"'"'brien' p=2222 t=******** x={{nothing}}` || strings.Join(missing, ",") != "nothing" {
		t.Fatalf("%q %v", out, missing)
	}
	if out, _ := render("t={{token}}", nil, vars, secrets, "ssh", false); out != "t=s3cret" {
		t.Fatalf("unmasked %q", out)
	}
}

// TestBootstrapScript renders an idempotent script: checks before applies,
// a skip for steps without values or running in Core, checks only, the
// resolve override for Core's address and secrets masked in a dry run.
func TestBootstrapScript(t *testing.T) {
	res := Resolved{
		Profile: Profile{Name: "baseline", Version: 3},
		Values:  map[string]string{"guest.name": "web-1", "ntp": "ntp.example.org", "token": "s3cret"},
		Secrets: map[string]bool{"token": true},
		Steps: []ResolvedStep{
			{Index: 1, Step: Step{Name: "time", Kind: "typed", RunsOn: "guest", Apply: "echo {{ntp|q}} > /etc/ntp", Check: "grep -q {{ntp|q}} /etc/ntp"}},
			{Index: 2, Step: Step{Name: "secret", Kind: "custom", RunsOn: "guest", Apply: "echo {{token}} > /root/t"}},
			{Index: 3, Step: Step{Name: "dns", Kind: "typed", RunsOn: "guest", Apply: "echo {{dns}}"}},
			{Index: 4, Step: Step{Name: "agent", Kind: "typed", RunsOn: "core", Hook: "wemanageit.agent"}},
			{Index: 5, Step: Step{Name: "ci", Kind: "cloudinit", RunsOn: "guest", Apply: "packages: [curl]"}},
		},
	}
	m := &Module{}
	o := bootstrapOptions{CoreURL: "https://wmi.example.org", CoreAddress: "10.0.0.5", Token: "tok"}
	script, steps, missing := m.script(res, o, true)
	for _, want := range []string{
		"WMI_REPORT='https://wmi.example.org/hooks/proxmox-bootstrap/tok/report'",
		"--resolve 'wmi.example.org:443:10.0.0.5'",
		"step_1_check() {\ngrep -q 'ntp.example.org' /etc/ntp\n}",
		"wmi_step 1 'time' yes",
		"echo ******** > /root/t",
		"wmi_step 2 'secret' no",
		"[3] dns: skipped, No value for dns",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script lacks %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "s3cret") || strings.Contains(script, "WMI_CHECKS_ONLY=1") {
		t.Fatalf("secret or checks-only in a dry run:\n%s", script)
	}
	if len(steps) != 5 || steps[2].Skip == "" || !strings.HasPrefix(steps[3].Skip, "Runs in Core") || !strings.HasPrefix(steps[4].Skip, "Cloud-init") || strings.Join(missing, ",") != "dns" {
		t.Fatalf("steps %+v missing %v", steps, missing)
	}
	real, _, _ := m.script(res, bootstrapOptions{CoreURL: "https://wmi.example.org", Token: "tok", ChecksOnly: true, Only: []int{1}}, false)
	if !strings.Contains(real, "WMI_CHECKS_ONLY=1") || strings.Contains(real, "wmi_step 2") || strings.Contains(real, "--resolve") {
		t.Fatalf("checks only:\n%s", real)
	}
	ci, _ := m.cloudInit(res, "curl -fsS https://wmi.example.org/x | sh", "write_files: []")
	if !strings.HasPrefix(ci, "#cloud-config\n") || !strings.Contains(ci, "packages: [curl]") || !strings.Contains(ci, "write_files: []") ||
		!strings.Contains(ci, `runcmd:`+"\n"+`  - [ sh, -c, "curl -fsS https://wmi.example.org/x | sh" ]`) {
		t.Fatalf("cloud-init %q", ci)
	}
}

// TestCheckNetwork refuses gateways, pools and DNS servers that do not fit
// the network, and normalises the CIDR.
func TestCheckNetwork(t *testing.T) {
	good := GuestNetwork{Name: "lab", CIDR: "10.0.0.7/24", Gateway: "10.0.0.1", DNS: []string{"10.0.0.2"}, Reserved: []string{"10.0.0.1-10.0.0.9"}, Pools: []string{"10.0.0.100-10.0.0.199"}, Bridge: "vmbr1", VLAN: 20}
	if _, err := checkNetwork(&good); err != nil || good.CIDR != "10.0.0.0/24" {
		t.Fatalf("%v %s", err, good.CIDR)
	}
	for _, bad := range []GuestNetwork{
		{Name: "", CIDR: "10.0.0.0/24"},
		{Name: "x", CIDR: "10.0.0.0"},
		{Name: "x", CIDR: "10.0.0.0/24", Gateway: "10.0.1.1"},
		{Name: "x", CIDR: "10.0.0.0/24", Pools: []string{"10.0.0.200-10.0.0.100"}},
		{Name: "x", CIDR: "10.0.0.0/24", Pools: []string{"10.0.1.1-10.0.1.9"}},
		{Name: "x", CIDR: "10.0.0.0/24", DNS: []string{"dns.example.org"}},
		{Name: "x", CIDR: "10.0.0.0/24", Bridge: "vmbr0; reboot"},
		{Name: "x", CIDR: "10.0.0.0/24", VLAN: 5000},
	} {
		b := bad
		if _, err := checkNetwork(&b); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// TestStepCatalogIsBlank: the shipped step templates hold placeholders,
// never values, and each passes the step rules.
func TestStepCatalogIsBlank(t *testing.T) {
	if len(stepCatalog) == 0 {
		t.Fatal("no step templates")
	}
	ip := regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)
	for _, s := range stepCatalog {
		c := s
		// A blank custom step leaves its script to the administrator.
		if err := checkStep(&c); err != nil && s.Apply != "" {
			t.Errorf("%s: %v", s.Name, err)
		}
		for _, p := range s.Params {
			if p.Type == "secret" && p.Default != "" {
				t.Errorf("%s: secret %s has a default", s.Name, p.Name)
			}
		}
		if m := ip.FindString(s.Apply + s.Check); m != "" && !strings.HasPrefix(m, "127.") && !strings.HasPrefix(m, "0.") {
			t.Errorf("%s: fixed address %s", s.Name, m)
		}
	}
}

// TestDocExampleImports: the Debian baseline example in the documentation
// is a valid export whose steps pass the step rules.
func TestDocExampleImports(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/PROXMOX-PROVISIONING.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(raw), "```yaml\n")
	body, _, ok2 := strings.Cut(after, "```")
	if !ok || !ok2 {
		t.Fatal("no YAML example")
	}
	var x ProfileExport
	if err := yaml.Unmarshal([]byte(body), &x); err != nil || x.Profile.Name == "" || len(x.Profile.Steps) != 3 || len(x.Steps) != 3 {
		t.Fatalf("%v %+v", err, x)
	}
	names := map[string]bool{}
	for _, s := range x.Steps {
		c := s
		if err := checkStep(&c); err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
		names[s.Name] = true
	}
	for _, ps := range x.Profile.Steps {
		if !names[ps.Step] {
			t.Fatalf("profile uses %s without including it", ps.Step)
		}
	}
}
