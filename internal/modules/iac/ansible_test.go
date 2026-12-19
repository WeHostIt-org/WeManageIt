package iac

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestInventoryJSON: hosts sorted and named safely, clashes suffixed,
// groups kept, the login and Core's SSH files set for all hosts, and the
// same hosts in another order give the same bytes (and digest).
func TestInventoryJSON(t *testing.T) {
	hosts := []inventoryHost{
		{ID: "b", Name: "web 1", SSHHost: SSHHost{Address: "10.0.0.2", Port: 22}, Groups: []string{"tag_web"}},
		{ID: "a", Name: "web 1", SSHHost: SSHHost{Address: "10.0.0.1", Port: 2222}, Groups: []string{"tag_web", "docker"}},
		{ID: "c", Name: "--", SSHHost: SSHHost{Address: "10.0.0.3", Port: 22}},
	}
	got := inventoryJSON(append([]inventoryHost{}, hosts...), "deploy")
	again := inventoryJSON([]inventoryHost{hosts[2], hosts[0], hosts[1]}, "deploy")
	if !bytes.Equal(got, again) {
		t.Fatalf("the order changed the inventory:\n%s\n%s", got, again)
	}
	var inv struct {
		All struct {
			Hosts map[string]struct {
				Host     string `json:"ansible_host"`
				Port     int    `json:"ansible_port"`
				ServerID string `json:"wmi_server_id"`
			}
			Children map[string]struct{ Hosts map[string]any }
			Vars     map[string]string
		}
	}
	if err := json.Unmarshal(got, &inv); err != nil {
		t.Fatal(err)
	}
	if inv.All.Hosts["web_1"].ServerID != "a" || inv.All.Hosts["web_2"].ServerID != "b" || inv.All.Hosts["server"].ServerID != "c" {
		t.Fatalf("host names %s", got)
	}
	if inv.All.Hosts["web_1"].Port != 2222 || len(inv.All.Children["tag_web"].Hosts) != 2 || len(inv.All.Children["docker"].Hosts) != 1 {
		t.Fatalf("groups %s", got)
	}
	// Connection settings are forced as extra variables (connectionVars).
	if inv.All.Vars["ansible_user"] != "deploy" || len(inv.All.Vars) != 1 {
		t.Fatalf("vars %v", inv.All.Vars)
	}
}

// TestParseAnsibleResults: counts per host, failures grouped by task and
// message before changes, secrets masked, a result's data never kept, and
// bounds on groups.
func TestParseAnsibleResults(t *testing.T) {
	lines := []string{
		`{"host":"web-1","task":"Install nginx","status":"ok","changed":true}`,
		`{"host":"web-2","task":"Install nginx","status":"ok","changed":true}`,
		`{"host":"db-1","task":"Install nginx","status":"failed","msg":"password s3cret-example rejected"}`,
		`{"host":"db-2","task":"Install nginx","status":"failed","msg":"password s3cret-example rejected"}`,
		`{"host":"web-3","task":"Gathering Facts","status":"unreachable","msg":"timed out"}`,
		`{"host":"web-1","task":"Check","status":"skipped"}`,
		`{"host":"web-1","task":"Ignore","status":"ignored","msg":"x"}`,
		`not json`,
		`{"host":"web-1","task":"Weird","status":"exploded"}`,
	}
	d, err := parseAnsibleResults(strings.NewReader(strings.Join(lines, "\n")), []string{"s3cret-example"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Summary.Change != 2 || len(d.Hosts) != 5 || d.Hosts[0].Host != "db-1" {
		t.Fatalf("hosts %+v", d.Hosts)
	}
	if failed, unreachable := d.failedHosts(); failed != 2 || unreachable != 1 {
		t.Fatalf("failed %d unreachable %d", failed, unreachable)
	}
	if len(d.Tasks) != 3 || d.Tasks[0].Status != "failed" || len(d.Tasks[0].Hosts) != 2 || d.Tasks[1].Status != "unreachable" || d.Tasks[2].Status != "changed" || d.Tasks[2].Message != "" {
		t.Fatalf("tasks %+v", d.Tasks)
	}
	b, _ := json.Marshal(d)
	if bytes.Contains(b, []byte("s3cret-example")) {
		t.Fatalf("a secret was kept: %s", b)
	}
	// Many distinct failures: the groups are bounded and the cut said.
	var many strings.Builder
	for i := 0; i < maxTaskGroups+10; i++ {
		many.WriteString(`{"host":"h","task":"t` + strings.Repeat("x", i%7) + `","status":"failed","msg":"m` + strings.Repeat("y", i) + `"}` + "\n")
	}
	d, _ = parseAnsibleResults(strings.NewReader(many.String()), nil)
	if len(d.Tasks) != maxTaskGroups || !d.Truncated {
		t.Fatalf("bounded groups: %d, truncated %v", len(d.Tasks), d.Truncated)
	}
}

// TestCheckRunLimits: names and patterns separated by commas; nothing that
// looks like an option or shell syntax; bounded counts.
func TestCheckRunLimits(t *testing.T) {
	l, tg, err := checkRunLimits(" web-1, tag_db ,,web*", "nginx")
	if err != nil || l != "web-1,tag_db,web*" || tg != "nginx" {
		t.Fatalf("%q %q %v", l, tg, err)
	}
	for _, bad := range []string{"web-1;rm", "--become", "-e x", "web 1", "a:b", "!db", "$(id)"} {
		if _, _, err := checkRunLimits(bad, ""); err == nil {
			t.Errorf("limit %q was accepted", bad)
		}
		if _, _, err := checkRunLimits("", bad); err == nil {
			t.Errorf("tags %q were accepted", bad)
		}
	}
	if _, _, err := checkRunLimits(strings.Repeat("h,", 51), ""); err == nil {
		t.Error("51 hosts were accepted")
	}
	in := VariableInput{Name: "-x", Kind: "vault", Source: "value", Value: "p"}
	if in.check() == nil {
		t.Error("a vault ID starting with - was accepted")
	}
}

// TestAnsibleFiles: extra variables and vault passwords leave the
// environment for their own files, read-only; nothing else moves.
func TestAnsibleFiles(t *testing.T) {
	env := map[string]string{"ansible:region": "eu", "vault:default": "pw", "vault:prod": "pw2", "AWS_REGION": "eu-west-1"}
	files, err := ansibleFiles(env)
	if err != nil {
		t.Fatal(err)
	}
	if len(env) != 1 || env["AWS_REGION"] == "" {
		t.Fatalf("environment left %v", env)
	}
	if len(files) != 3 || files[0].Name != "work/.wmi-in/extra.json" || files[1].Name != "work/.wmi-in/vault/default" || string(files[2].Body) != "pw2" {
		t.Fatalf("files %+v", files)
	}
	for _, f := range files {
		if f.Mode != 0o400 {
			t.Errorf("%s mode %o", f.Name, f.Mode)
		}
	}
	got := map[string]string{}
	cb := newCallbacks()
	ansibleEnv(got, loaded{Project: Project{Playbook: "site.yml"}, Run: Run{Limit: "web-1", Tags: "nginx"}}, cb)
	if got["ANSIBLE_CONFIG"] != "/wmi/ansible.cfg" || got["WMI_LIMIT"] != "web-1" || got["ANSIBLE_HOST_KEY_CHECKING"] != "True" ||
		got["WMI_DIFF"] != "" || got["ANSIBLE_STDOUT_CALLBACK"] != cb.Output || got["ANSIBLE_CALLBACKS_ENABLED"] != cb.Results {
		t.Fatalf("env %v", got)
	}
	// Callback names are new for each run.
	if other := newCallbacks(); other.Results == cb.Results || !strings.HasPrefix(cb.Results, "wmi_r") || !strings.HasPrefix(cb.Output, "wmi_o") {
		t.Fatalf("callbacks %v %v", cb, other)
	}
	if cfg := ansibleConfig(cb, false); !strings.Contains(cfg, "stdout_callback = "+cb.Output) || !strings.Contains(cfg, "callbacks_enabled = "+cb.Results) {
		t.Fatalf("config %s", cfg)
	}
	if !strings.Contains(ansibleConfig(cb, true), "stdout_callback = default") || !strings.Contains(outputCallback(cb.Output), "CALLBACK_NAME = '"+cb.Output+"'") {
		t.Fatal("diff config or output callback")
	}
	diffEnv := map[string]string{}
	ansibleEnv(diffEnv, loaded{Environment: Environment{ShowDiff: true}}, cb)
	if diffEnv["WMI_DIFF"] != "1" || diffEnv["ANSIBLE_STDOUT_CALLBACK"] != "default" {
		t.Fatalf("diff env %v", diffEnv)
	}
}

// TestHostAccess (IC3 review): a check connects only with the Check Login,
// started by a person or with Automatic Checks On Hosts, or with the login
// once a Check On Hosts is approved; otherwise it connects to nothing.
func TestHostAccess(t *testing.T) {
	e := Environment{SSHLogin: "deploy", CheckLogin: "check"}
	cases := []struct {
		name   string
		l      loaded
		apply  bool
		access string
		login  string
	}{
		{"apply", loaded{Environment: e}, true, "login", "deploy"},
		{"manual with check login", loaded{Environment: e, Run: Run{Trigger: "manual", HostAccess: "check_login"}}, false, "check_login", "check"},
		{"schedule without automatic", loaded{Environment: e, Run: Run{Trigger: "schedule", HostAccess: "check_login"}}, false, "none", ""},
		{"flow without automatic", loaded{Environment: e, Run: Run{Trigger: "flow", HostAccess: "check_login"}}, false, "none", ""},
		{"push with automatic", loaded{Environment: Environment{SSHLogin: "deploy", CheckLogin: "check", AutoHostChecks: true}, Run: Run{Trigger: "push", HostAccess: "check_login"}}, false, "check_login", "check"},
		{"no check login", loaded{Environment: Environment{SSHLogin: "deploy"}, Run: Run{Trigger: "manual", HostAccess: "check_login"}}, false, "none", ""},
		{"check on hosts approved", loaded{Environment: e, Run: Run{Trigger: "manual", HostAccess: "login", Approvers: []string{"a"}}}, false, "login", "deploy"},
		{"check on hosts not approved", loaded{Environment: e, Run: Run{Trigger: "manual", HostAccess: "login"}}, false, "none", ""},
		{"untrusted", loaded{Environment: e, Run: Run{Trigger: "manual", HostAccess: "login", Approvers: []string{"a"}, Untrusted: true}}, false, "none", ""},
	}
	for _, c := range cases {
		if access, login := hostAccess(c.l, c.apply); access != c.access || login != c.login {
			t.Errorf("%s: %s %s", c.name, access, login)
		}
	}
}

// TestRunCertificate (IC3 review): a run's SSH certificate lasts its time
// limit and a margin, and a time limit longer than a certificate may last
// is refused; each line of the private key is masked.
func TestRunCertificate(t *testing.T) {
	m := &Module{}
	if d, err := m.certLifetime(Environment{TimeoutMinutes: 30}); err != nil || d != 35*time.Minute {
		t.Fatalf("lifetime %v %v", d, err)
	}
	if _, err := m.certLifetime(Environment{TimeoutMinutes: 120}); err == nil || !strings.Contains(err.Error(), "55 minutes") {
		t.Fatalf("long run %v", err)
	}
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQ\nAAAAMwAAAAtzc2gtZWQyNTUxOQAAACB\n-----END OPENSSH PRIVATE KEY-----\n"
	got := keySecrets(key)
	if len(got) != 3 || got[1] != "b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQ" || keySecrets("") != nil {
		t.Fatalf("key secrets %q", got)
	}
	if masked := maskText("line: AAAAMwAAAAtzc2gtZWQyNTUxOQAAACB", got); strings.Contains(masked, "AAAAMwAAAAtzc2g") {
		t.Fatalf("a key line was not masked: %s", masked)
	}
	// The connection settings win over the repository's: SSH only, strict
	// host keys against the run's own known hosts.
	var forced map[string]any
	if err := json.Unmarshal(connectionVars("deploy"), &forced); err != nil {
		t.Fatal(err)
	}
	if forced["ansible_connection"] != "ssh" || forced["ansible_user"] != "deploy" || forced["ansible_ssh_extra_args"] != "" ||
		!strings.Contains(forced["ansible_ssh_common_args"].(string), "StrictHostKeyChecking=yes") || forced["ansible_host_key_checking"] != true {
		t.Fatalf("forced %v", forced)
	}
	for _, s := range []string{"web-1.example.com", "192.0.2.4", "2001:db8::1"} {
		if !validAddress(s) {
			t.Errorf("%s refused", s)
		}
	}
	for _, s := range []string{"-oProxyCommand=x", "a b", "", "web;rm"} {
		if validAddress(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

// TestPlaybookSource: a playbook project needs no dependency lock file; an
// OpenTofu one still does.
func TestPlaybookSource(t *testing.T) {
	src := func() *bytes.Buffer { return archive(t, file("site.yml", "- hosts: all\n")) }
	if _, err := prepareSource(src(), &bytes.Buffer{}, ".", lim); err == nil {
		t.Error("a configuration without a lock file was accepted")
	}
	l := lim
	l.Playbook = true
	if _, err := prepareSource(src(), &bytes.Buffer{}, ".", l); err != nil {
		t.Errorf("a playbook was refused: %v", err)
	}
}

// TestPlaybookExitCodes (IC3 review): ansible-core's exit statuses map so a
// playbook that started tasks and failed is "failed partway" (14), and only
// one that never started a task (16) ended before it ran; a check accepts
// failed (2), unreachable (4, with results) and broken plays (8).
func TestPlaybookExitCodes(t *testing.T) {
	for _, want := range []string{
		"0) echo \"WMI_APPLY_DONE\"; exit 0 ;;",
		"4|5) [ -s /work/.wmi-out/plan.json ] && exit 14; exit 16 ;;",
		"*) exit 14 ;;",
		"0|2|8) ;;",
		"4) [ -s /work/.wmi-out/plan.json ] || exit 12 ;;",
		"-e @/work/.wmi-in/connection.json",
		"--list-hosts --list-tasks",
	} {
		if !strings.Contains(runScript, want) {
			t.Errorf("the script lacks %q", want)
		}
	}
	if strings.Contains(runScript, "--check --diff") || strings.Contains(runScript, "0|2|3)") {
		t.Error("the script still diffs by default or accepts exit 3")
	}
	if i, j := strings.Index(runScript, "extra.json"), strings.Index(runScript, "connection.json"); i < 0 || j < i {
		t.Error("the connection settings do not come after the extra variables")
	}
	partway := containerResult{Started: true, Exited: true, ExitCode: 14}
	never := containerResult{Started: true, Exited: true, ExitCode: 16}
	if endedBeforeApply(partway) || !endedBeforeApply(never) || applyInterrupted(partway, errors.New("x")) || applyInterrupted(never, errors.New("x")) {
		t.Error("exit 14 or 16 classified wrongly")
	}
	if !strings.Contains(exitError(16).Error(), "nothing ran") {
		t.Error(exitError(16))
	}
}

// TestSafeCoversHosts (IC3 review): changing an Ansible environment's
// Servers, tags or logins is a change a Safe environment's administrator
// did not see.
func TestSafeCoversHosts(t *testing.T) {
	before := Environment{Servers: []string{"a"}, ServerTags: []string{"web"}, SSHLogin: "deploy", CheckLogin: "check"}
	same := EnvironmentInput{Servers: []string{"a"}, ServerTags: []string{"web"}, SSHLogin: "deploy", CheckLogin: "check"}
	if safeTargetChanged(before, same) {
		t.Fatal("no change reported as one")
	}
	for name, change := range map[string]func(*EnvironmentInput){
		"servers": func(in *EnvironmentInput) { in.Servers = []string{"a", "b"} },
		"tags":    func(in *EnvironmentInput) { in.ServerTags = []string{"db"} },
		"login":   func(in *EnvironmentInput) { in.SSHLogin = "root" },
		"check":   func(in *EnvironmentInput) { in.CheckLogin = "root" },
		"auto":    func(in *EnvironmentInput) { in.AutoHostChecks = true },
		"diff":    func(in *EnvironmentInput) { in.ShowDiff = true },
	} {
		in := same
		in.Servers, in.ServerTags = slices.Clone(same.Servers), slices.Clone(same.ServerTags)
		change(&in)
		if !safeTargetChanged(before, in) || !scheduleTargetChanged(before, in) {
			t.Errorf("%s: not a change", name)
		}
	}
}
