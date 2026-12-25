package proxmox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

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
// registered beforehand, or registers the machine with a token, turns the
// guest's own Local API off, keeps the file it replaces and settings that
// are not its own, and says why when the Local API or the service refuses.
func TestCrowdSecStep(t *testing.T) {
	var step Step
	for _, s := range stepCatalog {
		if s.Template == "crowdsec" {
			step = s
		}
	}
	const password = `it's "p:w #1`
	setupWith := func(t *testing.T, scripts map[string]string, given ...string) (string, func() (string, error), func() error) {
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
		values := []Variable{{Name: "lapiUrl", Value: "http://lapi.example.com:8080"}}
		for i := 0; i+1 < len(given); i += 2 {
			values = append(values, Variable{Name: given[i], Secret: true, Sealed: m.Vault.Seal(given[i+1])})
		}
		snap := ProfileSnapshot{Root: "p", Steps: map[string]Step{"s": step}, Profiles: map[string]Profile{"p": {ID: "p", Name: "base", Steps: []ProfileStep{{Step: "s", Values: values}}}}}
		res, err := m.resolveSnapshot(context.Background(), snap, GuestVars{Name: "web-01"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		text := func(s string) string {
			out, missing := res.Steps[0].render(s, res, false)
			if len(missing) > 0 {
				t.Fatalf("missing %v", missing)
			}
			return strings.ReplaceAll(out, "/etc/crowdsec", "etc")
		}
		return conf, func() (string, error) { return runShell(t, dir, "bin", text(step.Apply)) }, func() error { _, err := runShell(t, dir, "bin", text(step.Check)); return err }
	}
	setup := func(t *testing.T, scripts map[string]string) (string, func() (string, error), func() error) {
		return setupWith(t, scripts, "enrolKey", password)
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

	// With a token the machine registers itself, once.
	const token = `tok'en "1`
	register := `echo "$@" >> ../cscli.log
if [ "$2" = register ]; then printf 'url: %s\nlogin: %s\npassword: made\n' "$4" "$6" > local_api_credentials.yaml; fi`
	conf, apply, check = setupWith(t, map[string]string{"cscli": register}, "registrationToken", token)
	for i := 0; i < 2; i++ {
		if out, err := apply(); err != nil || strings.Contains(out, token) {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if creds := read(t, conf, "local_api_credentials.yaml"); creds["url"] != "http://lapi.example.com:8080" || creds["login"] != "web-01" || creds["password"] != "made" {
		t.Fatalf("credentials %v", creds)
	}
	log, _ := os.ReadFile(filepath.Join(conf, "..", "cscli.log"))
	if want := "lapi register --url http://lapi.example.com:8080 --machine web-01 --token " + token + "\n"; strings.Count(string(log), "register") != 1 || !strings.Contains(string(log), want) {
		t.Fatalf("cscli ran %s", log)
	}
	if err := check(); err != nil {
		t.Fatalf("not in place afterwards: %v", err)
	}
	_, apply, _ = setupWith(t, map[string]string{"cscli": `[ "$2" != register ]`}, "registrationToken", token)
	if out, err := apply(); err == nil || !strings.Contains(out, "did not register machine web-01") || strings.Contains(out, token) {
		t.Fatalf("%v %s", err, out)
	}
	// A password wins over a token, and one of the two is needed.
	conf, apply, _ = setupWith(t, nil, "registrationToken", token, "enrolKey", password)
	if out, err := apply(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if creds := read(t, conf, "local_api_credentials.yaml"); creds["password"] != password {
		t.Fatalf("credentials %v", creds)
	}
	_, apply, _ = setupWith(t, nil)
	if out, err := apply(); err == nil || !strings.Contains(out, "Machine Password or an Auto-Registration Token") {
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

// TestBootstrapStepsRunAlone: a step that exits, or fails under set -e,
// ends only itself and is reported as failed; the next steps still run.
func TestBootstrapStepsRunAlone(t *testing.T) {
	step := func(i int, name, apply, check string) ResolvedStep {
		return ResolvedStep{Index: i, Step: Step{Name: name, Kind: "custom", RunsOn: "guest", Apply: apply, Check: check}}
	}
	res := Resolved{Profile: Profile{Name: "base", Version: 1}, Values: map[string]string{"guest.name": "web-01"}, Secrets: map[string]bool{}, Steps: []ResolvedStep{
		step(1, "exits", "echo no tun; exit 1", ""),
		step(2, "stops at once", "set -e\nfalse\ntouch went-on", ""),
		step(3, "check exits", "touch never", "exit 0"),
		step(4, "last", "touch done", "[ -f done ]"),
	}}
	script, _, _ := (&Module{}).script(res, bootstrapOptions{CoreURL: "https://wmi.example.org", Token: "tok"}, false)
	dir := t.TempDir()
	tools(t, dir, map[string]string{"curl": `for a in "$@"; do case $a in step=*|status=*) printf '%s ' "$a" >> reports;; esac; done; echo >> reports`})
	if err := os.WriteFile(filepath.Join(dir, "script"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runShell(t, dir, "bin", "sh ./script")
	if err == nil {
		t.Fatalf("a failed step passed:\n%s", out)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "reports"))
	if got := strings.Join(strings.Fields(string(raw)), " "); got != "step=1 status=failed step=2 status=failed step=3 status=pass step=4 status=applied step=0 status=failed" {
		t.Fatalf("reports %q\n%s", got, out)
	}
	for name, want := range map[string]bool{"done": true, "went-on": false, "never": false} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestFetchCommand: the command keeps trying until WeManageIt answers, runs
// only a whole script, and says why when it gives up.
func TestFetchCommand(t *testing.T) {
	whole := "#!/bin/sh\n# WeManageIt bootstrap: profile base, version 1, for web-01.\ntouch ran\necho 'All steps done.'\n"
	for name, c := range map[string]struct {
		code, body string
		after      int
		ran        bool
		say        string
	}{
		"first time":      {code: "200", body: whole, ran: true},
		"after a while":   {code: "200", body: whole, after: 3, ran: true},
		"cut short":       {code: "200", body: strings.TrimSuffix(whole, "echo 'All steps done.'\n"), say: "not its script"},
		"a sign-in page":  {code: "200", body: "touch ran\n", say: "not its script"},
		"already fetched": {code: "410", body: "touch ran\n", say: "already fetched"},
		"could not make":  {code: "409", body: "touch ran\n", say: "Onboarding tab"},
		"expired":         {code: "404", body: "echo 'This bootstrap address is unknown or expired'\n", say: "unknown or expired"},
		"never up":        {code: "502", body: "touch ran\n", say: "did not answer"},
	} {
		t.Run(name, func(t *testing.T) {
			if c.code == "502" && runtime.GOOS == "windows" {
				t.Skip("sixty tries take minutes where starting a process is slow")
			}
			dir := t.TempDir()
			tools(t, dir, map[string]string{"sleep": "exit 0", "logger": "exit 0", "curl": fmt.Sprintf(`echo x >> tries
[ "$(wc -l < tries)" -gt %d ] || { echo "curl: (6) Could not resolve host" >&2; exit 6; }
while [ $# -gt 0 ]; do [ "$1" = -o ] && cp body "$2"; shift; done
printf %s`, c.after, c.code)})
			if err := os.WriteFile(filepath.Join(dir, "body"), []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := runShell(t, dir, "bin", fetchCommand("https://wmi.example.org/hooks/proxmox-bootstrap/tok", " --resolve 'wmi.example.org:443:10.0.0.5'"))
			_, stat := os.Stat(filepath.Join(dir, "ran"))
			if (stat == nil) != c.ran || (err == nil) != c.ran || !strings.Contains(out, c.say) {
				t.Fatalf("ran %v, %v: %s", stat == nil, err, out)
			}
		})
	}
	if strings.Contains(fetchCommand("https://wmi.example.org/x", ""), "\n") {
		t.Fatal("the command is more than one line")
	}
}

// TestBootstrapProgress: a script nobody fetched is flagged only once the
// guest had time to ask for it.
func TestBootstrapProgress(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	for _, c := range []struct {
		want              string
		since             time.Time
		err               string
		fetched, finished *time.Time
	}{
		{want: "waiting"},
		{want: "waiting", since: *ago(5 * time.Minute)},
		{want: "notFetched", since: *ago(20 * time.Minute)},
		{want: "failed", since: *ago(time.Minute), err: "no value for x"},
		{want: "running", since: *ago(time.Hour), fetched: ago(30 * time.Minute)},
		{want: "unfinished", since: *ago(4 * time.Hour), fetched: ago(3 * time.Hour)},
		{want: "finished", since: *ago(4 * time.Hour), fetched: ago(3 * time.Hour), finished: ago(time.Hour)},
	} {
		if got := bootstrapProgress(now, c.since, c.err, c.fetched, c.finished); got.State != c.want {
			t.Errorf("%+v: %s", c, got.State)
		}
	}
}

// TestOptionalParameters: a shipped step whose optional parameter is left
// blank still runs, without it; a required one still skips the step. A
// profile variable of the same name fills it.
func TestOptionalParameters(t *testing.T) {
	m := &Module{Vault: testVault(t)}
	run := func(template string, values, vars []Variable) (string, []DryRunStep, []string) {
		t.Helper()
		var step Step
		for _, s := range stepCatalog {
			if s.Template == template {
				step = s
			}
		}
		step.RunsOn = "guest"
		snap := ProfileSnapshot{Root: "p", Steps: map[string]Step{"s": step}, Profiles: map[string]Profile{"p": {ID: "p", Name: "base", Variables: vars, Steps: []ProfileStep{{Step: "s", Values: values}}}}}
		res, err := m.resolveSnapshot(context.Background(), snap, GuestVars{Name: "web-01"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return m.script(res, bootstrapOptions{CoreURL: "https://wmi.example.org", Token: "tok"}, false)
	}
	servers := Variable{Name: "servers", Value: "192.0.2.1 192.0.2.2"}
	key := Variable{Name: "authKey", Secret: true, Sealed: m.Vault.Seal("tskey-example")}
	for name, c := range map[string]struct {
		template     string
		values, vars []Variable
		skip, want   string
	}{
		"dns, not given":         {"dns", []Variable{servers}, nil, "", "[ -n '' ]"},
		"dns, blank":             {"dns", []Variable{servers, {Name: "search"}}, nil, "", "[ -n '' ]"},
		"dns, given":             {"dns", []Variable{servers, {Name: "search", Value: "example.org"}}, nil, "", "[ -n 'example.org' ]"},
		"dns, from the profile":  {"dns", []Variable{servers}, []Variable{{Name: "search", Value: "example.net"}}, "", "[ -n 'example.net' ]"},
		"dns, no servers":        {"dns", nil, nil, "No value for servers", ""},
		"tailscale, not given":   {"tailscale", []Variable{key}, nil, "", "if [ -n '' ]"},
		"tailscale, given":       {"tailscale", []Variable{key, {Name: "loginServer", Value: "https://mesh.example.org"}}, nil, "", "--login-server 'https://mesh.example.org'"},
		"tailscale, no auth key": {"tailscale", nil, nil, "No value for authKey", ""},
	} {
		script, steps, missing := run(c.template, c.values, c.vars)
		if len(steps) != 1 || !strings.HasPrefix(steps[0].Skip, c.skip) || (c.skip == "") != (steps[0].Skip == "" && len(missing) == 0) || !strings.Contains(script, c.want) {
			t.Errorf("%s: %+v missing %v\n%s", name, steps, missing, script)
		}
	}

	// The DNS step's file, with and without a search domain.
	for search, want := range map[string]string{"": "nameserver 192.0.2.1\nnameserver 192.0.2.2\n", "example.org": "nameserver 192.0.2.1\nnameserver 192.0.2.2\nsearch example.org\n"} {
		values := []Variable{servers}
		if search != "" {
			values = append(values, Variable{Name: "search", Value: search})
		}
		script, _, _ := run("dns", values, nil)
		_, body, _ := strings.Cut(script, "step_1_apply() {\n")
		body, _, _ = strings.Cut(body, "\n}\n")
		dir := t.TempDir()
		out, err := runShell(t, dir, "bin", strings.ReplaceAll(body, "/etc/", "./"))
		got, _ := os.ReadFile(filepath.Join(dir, "resolv.conf"))
		if err != nil || string(got) != want {
			t.Errorf("search %q: %v %q\n%s", search, err, got, out)
		}
	}
}
