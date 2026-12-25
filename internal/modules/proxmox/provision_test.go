package proxmox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/platform"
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
		"WMI_REPORT='https://wmi.example.org/hooks/proxmox-bootstrap/report'",
		`printf 'X-WMI-Bootstrap: %s\n' 'tok'`,
		`-H "@$WMI_HEADER"`,
		"wmi_report 0 finished",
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
	if strings.Contains(real, "--data-urlencode \"name=") {
		t.Fatalf("the guest names its own steps:\n%s", real)
	}
}

// TestCloudInitMerge joins the steps' and the wizard's lists into one
// document, with one runcmd that ends with the bootstrap.
func TestCloudInitMerge(t *testing.T) {
	res := Resolved{Values: map[string]string{"pkg": "curl"}, Secrets: map[string]bool{}, Steps: []ResolvedStep{
		{Index: 1, Step: Step{Name: "a", Kind: "cloudinit", Apply: "#cloud-config\npackages: [{{pkg}}]\nruncmd:\n  - echo one\n"}},
		{Index: 2, Step: Step{Name: "b", Kind: "cloudinit", Apply: "runcmd:\n  - echo two\nwrite_files: []\n"}},
	}}
	ci, _, err := (&Module{}).cloudInit(res, "curl -fsS https://wmi.example.org/x | sh", "runcmd:\n  - echo three\npackages: [jq]", map[string]any{"hostname": "web-1"})
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if !strings.HasPrefix(ci, "#cloud-config\n") || yaml.Unmarshal([]byte(ci), &doc) != nil || strings.Count(ci, "runcmd:") != 1 {
		t.Fatalf("cloud-init %q", ci)
	}
	run, _ := doc["runcmd"].([]any)
	pk, _ := doc["packages"].([]any)
	if len(run) != 4 || run[0] != "echo one" || run[2] != "echo three" || fmt.Sprint(run[3]) != "[sh -c curl -fsS https://wmi.example.org/x | sh]" || len(pk) != 2 || doc["hostname"] != "web-1" {
		t.Fatalf("merged %v", doc)
	}
	if _, _, err := (&Module{}).cloudInit(res, "", "runcmd: [unclosed", nil); err == nil {
		t.Fatal("invalid extra cloud-init accepted")
	}
}

// TestCloudInitRefusesSecrets: a cloud-init step may not use a secret,
// when it is saved or when it renders.
func TestCloudInitRefusesSecrets(t *testing.T) {
	m := &Module{}
	step := Step{Name: "ci", Kind: "cloudinit", Apply: "password: {{pw}}", Params: []StepParam{{Name: "pw", Type: "secret"}}}
	if m.cloudInitSecrets(step) == nil {
		t.Fatal("saved a cloud-init step using a secret parameter")
	}
	res := Resolved{Values: map[string]string{"api": "s3cret"}, Secrets: map[string]bool{"api": true}, Steps: []ResolvedStep{
		{Index: 1, Step: Step{Name: "ci", Kind: "cloudinit", Apply: "write_files:\n  - content: {{api}}\n    path: /etc/x\n"}},
	}}
	if ci, _, err := m.cloudInit(res, "", "", nil); err == nil || strings.Contains(ci, "s3cret") {
		t.Fatalf("rendered a secret into cloud-init: %v %q", err, ci)
	}
}

// TestWriteFileScriptIsInert: content written to a node travels
// base64-encoded, so a line in it cannot end a here-document or run.
func TestWriteFileScriptIsInert(t *testing.T) {
	evil := "runcmd: []\nWMI_EOF\ntouch /tmp/pwned\n$(reboot)\n'; reboot; '"
	s := writeFileScript("/var/lib/vz/snippets", "wmi-120-user.yaml", evil)
	for _, bad := range []string{"WMI_EOF", "touch", "reboot", "<<"} {
		if strings.Contains(s, bad) {
			t.Fatalf("content reaches the shell (%s):\n%s", bad, s)
		}
	}
	if !strings.Contains(s, "| base64 -d > '/var/lib/vz/snippets/wmi-120-user.yaml'") {
		t.Fatalf("script %s", s)
	}
}

// TestStepTemplatesQuoteHeredocs: the shipped templates write files with
// quoted here-documents, so a value is never expanded by the shell.
func TestStepTemplatesQuoteHeredocs(t *testing.T) {
	for _, s := range stepCatalog {
		if strings.Contains(s.Apply, "<<EOF") || strings.Contains(s.Apply, "<< EOF") {
			t.Errorf("%s: unquoted here-document", s.Name)
		}
	}
}

// TestSecretsStaySecret: a value that was secret anywhere stays masked,
// and a wizard value replaces a step's own value of the same name.
func TestSecretsStaySecret(t *testing.T) {
	if !builtinVar("guest.name") || !builtinVar("node") || builtinVar("greeting") {
		t.Fatal("built-in names")
	}
	vault, err := platform.NewVault(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	m := &Module{Vault: vault}
	step := Step{ID: "s1", Name: "motd", Apply: "echo {{token}} {{greeting}}", Params: []StepParam{{Name: "token", Type: "secret"}, {Name: "greeting"}}}
	snap := ProfileSnapshot{Root: "p1", Steps: map[string]Step{"s1": step}, Profiles: map[string]Profile{"p1": {ID: "p1", Name: "base",
		Variables: []Variable{{Name: "api", Secret: true, Sealed: vault.Seal("api-s3cret")}},
		Steps: []ProfileStep{{Step: "s1", Values: []Variable{{Name: "token", Secret: true, Sealed: vault.Seal("tok-s3cret")}, {Name: "greeting", Value: "hello"}}},
			{Step: "s1", Values: []Variable{{Name: "token", Value: "public"}}}}}}}
	res, err := m.resolveSnapshot(context.Background(), snap, GuestVars{Name: "web-1"}, []Variable{
		{Name: "api", Value: "plain"}, {Name: "token", Value: "plain-token"}, {Name: "greeting", Value: "hi"}, {Name: "empty", Secret: true}})
	if err != nil {
		t.Fatal(err)
	}
	first, _ := render(step.Apply, res.Steps[0].Values, res.Values, res.Secrets, stepKey(1), true)
	second, _ := render(step.Apply, res.Steps[1].Values, res.Values, res.Secrets, stepKey(2), true)
	api, _ := render("{{api}}", nil, res.Values, res.Secrets, stepKey(1), true)
	// The first step's token was secret: an override cannot unmask it. The
	// second step's own token was not, and two steps named alike never
	// share masking. The wizard's greeting wins over the step's own.
	if first != "echo ******** hi" || second != "echo plain-token hi" || api != "********" {
		t.Fatalf("first %q second %q api %q", first, second, api)
	}
	if _, err := m.resolveSnapshot(context.Background(), snap, GuestVars{}, []Variable{{Name: "guest.ip", Value: "x"}}); err == nil {
		t.Fatal("a built-in name was overridden")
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

// TestDryRunHookSteps: a dry run cannot run a Core-side step, so it shows
// it, and the step using its variable, as running at create, and does not
// report that variable missing.
func TestDryRunHookSteps(t *testing.T) {
	m := &Module{Hooks: map[string]StepHook{"wemanageit.agent": {Provides: []string{"agent.install"},
		Run: func(context.Context, platform.User, GuestVars) (map[string]string, error) { return nil, nil }}}}
	res := Resolved{Values: map[string]string{}, Secrets: map[string]bool{}, Steps: []ResolvedStep{
		{Index: 1, Step: Step{Name: "WeManageIt agent", Kind: "typed", RunsOn: "core", Hook: "wemanageit.agent"}},
		{Index: 2, Step: Step{Name: "Enrol WeManageIt agent", Kind: "typed", RunsOn: "guest", Apply: "{{agent.install}}"}},
		{Index: 3, Step: Step{Name: "Gone hook", Kind: "typed", RunsOn: "core", Hook: "nothing"}},
	}}
	script, steps, missing := m.dryScript(res)
	if len(missing) != 0 || !steps[0].AtCreate || steps[0].Skip != "" || steps[1].Skip != "" || steps[1].AtCreate {
		t.Fatalf("steps %+v missing %v", steps, missing)
	}
	if steps[2].AtCreate || steps[2].Skip == "" {
		t.Fatalf("a hook Core does not have is not run at create: %+v", steps[2])
	}
	if !strings.Contains(script, "step_2_apply() {\n********\n}") {
		t.Fatalf("the enrolment step should render with its value masked:\n%s", script)
	}
}

// runShell runs a POSIX shell script in dir with bin first on its PATH.
func runShell(t *testing.T, dir, bin, script string) (string, error) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell here")
	}
	cmd := exec.Command(sh, "-c", "PATH=\"$PWD/"+bin+":$PATH\"; "+script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// tools writes fake commands for runShell.
func tools(t *testing.T, dir string, scripts map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, "bin", name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCrowdSecStep: the shipped step writes a machine login that was
// registered beforehand, turns the guest's own Local API off, keeps the
// file it replaces and settings that are not its own, and says why when the
// Local API or the service refuses.
func TestCrowdSecStep(t *testing.T) {
	var step Step
	for _, s := range stepCatalog {
		if s.Template == "crowdsec" {
			step = s
		}
	}
	const password = `it's "p:w #1`
	setup := func(t *testing.T, scripts map[string]string) (string, func() (string, error), func() error) {
		dir := t.TempDir()
		conf := filepath.Join(dir, "etc")
		if err := os.MkdirAll(conf, 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(conf, "local_api_credentials.yaml"), []byte("url: http://127.0.0.1:8080\n"), 0o600)
		all := map[string]string{"cscli": "echo \"$@\" >> cscli.log", "systemctl": "exit 0", "journalctl": "echo journal line", "sleep": "exit 0"}
		for k, v := range scripts {
			all[k] = v
		}
		tools(t, dir, all)
		m := &Module{Vault: testVault(t)}
		snap := ProfileSnapshot{Root: "p", Steps: map[string]Step{"s": step}, Profiles: map[string]Profile{"p": {ID: "p", Name: "base", Steps: []ProfileStep{{Step: "s",
			Values: []Variable{{Name: "lapiUrl", Value: "http://lapi.example.com:8080"}, {Name: "enrolKey", Secret: true, Sealed: m.Vault.Seal(password)}}}}}}}
		res, err := m.resolveSnapshot(context.Background(), snap, GuestVars{Name: "web-01"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		text := func(s string) string {
			out, missing := render(s, res.Steps[0].Values, res.Values, res.Secrets, stepKey(1), false)
			if len(missing) > 0 {
				t.Fatalf("missing %v", missing)
			}
			return strings.ReplaceAll(out, "/etc/crowdsec", "etc")
		}
		return conf, func() (string, error) { return runShell(t, dir, "bin", text(step.Apply)) }, func() error { _, err := runShell(t, dir, "bin", text(step.Check)); return err }
	}
	read := func(t *testing.T, conf, name string) map[string]any {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(conf, name))
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := yaml.Unmarshal(raw, &v); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, raw)
		}
		return v
	}

	conf, apply, check := setup(t, nil)
	if check() == nil {
		t.Fatal("in place before it ran")
	}
	for i := 0; i < 2; i++ {
		if out, err := apply(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	creds := read(t, conf, "local_api_credentials.yaml")
	if creds["url"] != "http://lapi.example.com:8080" || creds["login"] != "web-01" || creds["password"] != password {
		t.Fatalf("credentials %v", creds)
	}
	if v := read(t, conf, "local_api_credentials.yaml.before-wemanageit"); v["url"] != "http://127.0.0.1:8080" {
		t.Fatalf("kept %v", v)
	}
	if v := fmt.Sprint(read(t, conf, "config.yaml.local")); v != "map[api:map[server:map[enable:false]]]" {
		t.Fatalf("config %s", v)
	}
	if err := check(); err != nil {
		t.Fatalf("not in place afterwards: %v", err)
	}

	conf, apply, _ = setup(t, nil)
	own := "db_config:\n  flush:\n    max_items: 5000\n"
	os.WriteFile(filepath.Join(conf, "config.yaml.local"), []byte(own), 0o600)
	if out, err := apply(); err == nil || !strings.Contains(out, "settings of its own") {
		t.Fatalf("%v %s", err, out)
	}
	if raw, _ := os.ReadFile(filepath.Join(conf, "config.yaml.local")); string(raw) != own {
		t.Fatalf("overwrote %s", raw)
	}

	_, apply, check = setup(t, map[string]string{"cscli": "exit 1"})
	if out, err := apply(); err == nil || !strings.Contains(out, "did not accept machine web-01") || check() == nil {
		t.Fatalf("%v %s", err, out)
	}
	_, apply, _ = setup(t, map[string]string{"systemctl": `[ "$1" != restart ]`})
	if out, err := apply(); err == nil || !strings.Contains(out, "journal line") || strings.Contains(out, password) {
		t.Fatalf("%v %s", err, out)
	}
}

func testVault(t *testing.T) *platform.Vault {
	t.Helper()
	v, err := platform.NewVault(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return v
}
