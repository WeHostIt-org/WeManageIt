package iac

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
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
	if inv.All.Vars["ansible_user"] != "deploy" || !strings.Contains(inv.All.Vars["ansible_ssh_common_args"], "StrictHostKeyChecking=yes") {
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
	ansibleEnv(got, loaded{Project: Project{Playbook: "site.yml"}, Run: Run{Limit: "web-1", Tags: "nginx"}})
	if got["ANSIBLE_CONFIG"] != "/wmi/ansible.cfg" || got["WMI_LIMIT"] != "web-1" || got["ANSIBLE_HOST_KEY_CHECKING"] != "True" {
		t.Fatalf("env %v", got)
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
