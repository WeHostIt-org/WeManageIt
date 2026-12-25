package agents

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

func TestParseOptions(t *testing.T) {
	for value, want := range map[string]string{
		"none":                         "[]",
		"backups,host-root":            `["backups","host-root"]`,
		"backups,backups,new-option1":  `["backups","new-option1"]`,
		"":                             "null",
		"Backups":                      "null",
		"backups,-x":                   "null",
		"backups;rm":                   "null",
		strings.Repeat("a,", 65) + "a": "null",
	} {
		got, ok := agentprotocol.ParseOptions(value)
		b, _ := json.Marshal(got)
		if string(b) != want || ok != (want != "null") {
			t.Fatalf("%q: %s %v", value, b, ok)
		}
	}
	if agentprotocol.FormatOptions(nil) != "none" || agentprotocol.FormatOptions([]string{"a", "b"}) != "a,b" {
		t.Fatal("FormatOptions")
	}
}

func TestOptionArgs(t *testing.T) {
	cases := []struct {
		want, current []string
		args          string
	}{
		// Named when wanted; machine images include backups.
		{[]string{"backups", "machine-backups", "host-root", "terminal"}, nil, "--update-options --host-management --machine-backups --terminal"},
		// Options kept when not given are turned off by name only when on.
		{[]string{"uptime"}, []string{"backup-commands", "projects", "docker-restricted", "uptime"}, "--update-options --no-backup-commands --no-projects --uptime --no-docker-restricted"},
		{[]string{"uptime"}, []string{"uptime"}, "--update-options --uptime"},
		// Host Scripts are named when wanted and off otherwise.
		{[]string{"host-scripts", "os-updates"}, []string{"host-scripts"}, "--update-options --os-updates --host-scripts"},
		{[]string{"uptime"}, []string{"host-scripts"}, "--update-options --uptime"},
		{[]string{"network-probes", "uptime"}, nil, "--update-options --uptime --network-probes"},
		// Unknown (an older agent): kept.
		{[]string{"docker-restricted", "file-connector", "tunnel"}, nil, "--update-options --ssh-certificates --file-connector nfs --docker-restricted"},
	}
	for _, c := range cases {
		if got := strings.Join(optionArgs(c.want, c.current), " "); got != c.args {
			t.Fatalf("%v from %v: %s", c.want, c.current, got)
		}
	}
	flags, unavailable := dockerFlags([]string{"host-root", "backups", "terminal", "host-scripts", "docker-restricted"})
	if strings.Join(flags, " ") != "-host-root=/host -backups -docker-restricted" || !slices.Equal(unavailable, []string{"terminal", "host-scripts"}) {
		t.Fatalf("docker: %v %v", flags, unavailable)
	}
	if got := strings.Join(manualFlags([]string{"host-scripts", "terminal"}), " "); got != "-terminal -host-scripts" {
		t.Fatalf("manual: %s", got)
	}
	for _, c := range [][3]string{{"kubernetes", "", ""}, {"docker", "systemd", ""}, {"docker", "", "abc"}, {"docker", "", "none"}, {"docker", "", ""}} {
		want := map[[3]string]string{{"kubernetes", "", ""}: "kubernetes", {"docker", "systemd", ""}: "systemd", {"docker", "", "abc"}: "docker"}[c]
		if want == "" {
			want = "unknown"
		}
		if got := installMethod(c[0], c[1], c[2]); got != want {
			t.Fatalf("%v: %s", c, got)
		}
	}
}

// TestAgentOptionsReportAndCommand: agents report the options they run
// with, Core lists them (null for agents that do not report), and only an
// administrator gets the command that changes them, which carries no key
// and is recorded in Activity. Core cannot change the options itself.
func TestAgentOptionsReportAndCommand(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 2)
	reporting, reportingKey := enroll(t, mux, token, "reporting")
	old, oldKey := enroll(t, mux, token, "old")
	saved := agentprotocol.Options
	defer func() { agentprotocol.Options = saved }()
	agentprotocol.Options = "backups,backup-commands,docker-restricted"
	signed(t, mux, reporting, reportingKey, "lease", map[string]string{"ID": "missing"}, 410)
	agentprotocol.Options = ""
	signed(t, mux, old, oldKey, "lease", map[string]string{"ID": "missing"}, 410)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE agents SET install='systemd' WHERE id::text=$1`, reporting.ID); err != nil {
		t.Fatal(err)
	}

	var listed []map[string]any
	json.Unmarshal(request(t, mux, "GET", "/api/agents", nil, "admin", 200), &listed)
	for _, s := range listed {
		got, _ := json.Marshal(s["options"])
		want := map[string]string{"reporting": `["backups","backup-commands","docker-restricted"]`, "old": "null"}[s["name"].(string)]
		if string(got) != want {
			t.Fatalf("%s: options %s", s["name"], got)
		}
	}

	path := "/api/agents/" + reporting.ID + "/options-command"
	body := map[string]any{"options": []string{"backups", "machine-backups", "docker-restricted"}, "core": "https://manage.example.org"}
	request(t, mux, "POST", path, body, "operator", 403)
	request(t, mux, "POST", path, body, "user", 403)
	request(t, mux, "POST", path, map[string]any{"options": []string{"root"}, "core": "https://manage.example.org"}, "admin", 400)
	request(t, mux, "POST", path, map[string]any{"options": []string{}, "core": "http://manage.example.org"}, "admin", 400)
	request(t, mux, "POST", "/api/agents/00000000-0000-0000-0000-000000000000/options-command", body, "admin", 404)
	var out OptionsCommand
	if err := json.Unmarshal(request(t, mux, "POST", path, body, "admin", 200), &out); err != nil {
		t.Fatal(err)
	}
	want := `curl -fsSL 'https://manage.example.org/agent/v1/install.sh' | sudo sh -s -- --update-options --no-backup-commands --machine-backups --docker-restricted`
	if out.Method != "systemd" || !strings.HasSuffix(out.Command, want) || strings.Contains(out.Command, keyVariable) {
		t.Fatalf("command: %+v", out)
	}
	var audited int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='agent.options.command'`).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("audit: %d %v", audited, err)
	}
	// Nothing about the server changed.
	var options []string
	m.DB.QueryRow(ctx, `SELECT options FROM agents WHERE id::text=$1`, reporting.ID).Scan(&options)
	if strings.Join(options, ",") != "backups,backup-commands,docker-restricted" {
		t.Fatalf("options changed: %v", options)
	}

	// A container: flags for compose.yaml, no command.
	if _, err := m.DB.Exec(ctx, `UPDATE agents SET install='',container='abc123' WHERE id::text=$1`, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(request(t, mux, "POST", "/api/agents/"+old.ID+"/options-command", map[string]any{"options": []string{"backups", "terminal"}}, "admin", 200), &out); err != nil {
		t.Fatal(err)
	}
	if out.Method != "docker" || out.Command != "" || strings.Join(out.Flags, " ") != "-backups" || !slices.Equal(out.Unavailable, []string{"terminal"}) {
		t.Fatalf("docker: %+v", out)
	}
}

// TestJumpArgs: ports and networks reach the command only as digits,
// addresses and commas, in one form.
func TestJumpArgs(t *testing.T) {
	ports, networks, err := jumpArgs(" 22, 2222,22 ", "10.20.0.7/16, 192.168.10.5,fd00::/8")
	if err != nil || ports != "22,2222" || networks != "10.20.0.0/16,192.168.10.5/32,fd00::/8" {
		t.Fatalf("%q %q %v", ports, networks, err)
	}
	if p, n, err := jumpArgs("", ""); err != nil || p != "" || n != "" {
		t.Fatalf("empty: %q %q %v", p, n, err)
	}
	for _, c := range [][2]string{{"0", ""}, {"65536", ""}, {"22;reboot", ""}, {"022", ""}, {"", "10.0.0.0/8 -terminal"}, {"", "$(id)"}, {"", "fe80::1%eth0"}} {
		if _, _, err := jumpArgs(c[0], c[1]); err == nil {
			t.Fatalf("%q accepted", c)
		}
	}
	flags, _ := dockerFlags([]string{"jump"})
	if strings.Join(flags, " ") != "-jump" {
		t.Fatalf("docker: %v", flags)
	}
	if got := strings.Join(optionArgs([]string{"jump"}, nil), " "); got != "--update-options --jump" {
		t.Fatalf("args: %s", got)
	}
}
