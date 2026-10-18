package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// fixScript is what the fake host commands print: each command line (without
// chroot) to its output and exit status.
type fixScript map[string]struct {
	Out  string
	Exit int
}

// TestOSFixHelper is the fake host command: it prints what fixScript says
// for the command in OSFIX_COMMAND.
func TestOSFixHelper(t *testing.T) {
	if os.Getenv("OSFIX_HELPER") != "1" {
		return
	}
	var script fixScript
	json.Unmarshal([]byte(os.Getenv("OSFIX_SCRIPT")), &script)
	r, ok := script[os.Getenv("OSFIX_COMMAND")]
	if !ok {
		r.Exit = 1
	}
	fmt.Print(r.Out)
	os.Exit(r.Exit)
}

// fixClient runs host commands through the helper and records them.
func fixClient(t *testing.T, root string, script fixScript, ran *[]string) *Client {
	t.Helper()
	raw, _ := json.Marshal(script)
	t.Setenv("OSFIX_HELPER", "1")
	t.Setenv("OSFIX_SCRIPT", string(raw))
	return &Client{config: Config{HostRoot: root}, procRoot: root, osCommand: func(ctx context.Context, name string, args ...string) *exec.Cmd {
		line := strings.TrimPrefix(name+" "+strings.Join(args, " "), "chroot "+root+" ")
		*ran = append(*ran, line)
		os.Setenv("OSFIX_COMMAND", line)
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOSFixHelper$")
	}}
}

func writeHost(t *testing.T, root, name, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0755)
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// TestOSCandidates asks each package manager for the version it would
// install and compares it with the fixed version by the distribution's
// rules: at or above the fix, below it, no newer package, and none at all.
func TestOSCandidates(t *testing.T) {
	cases := []struct {
		name, release string
		script        fixScript
		query         []agentprotocol.CandidateQuery
		want          []string
	}{
		{"apt", "ID=debian\nPRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\n", fixScript{
			"apt-cache policy openssl zlib1g ghost": {Out: `openssl:
  Installed: 3.0.11-1~deb12u1
  Candidate: 3.0.15-1~deb12u1
  Version table:
     3.0.15-1~deb12u1 500
        500 http://security.debian.org/debian-security bookworm-security/main amd64 Packages
 *** 3.0.11-1~deb12u1 500
        500 http://deb.debian.org/debian bookworm/main amd64 Packages
        100 /var/lib/dpkg/status
zlib1g:
  Installed: 1:1.2.13.dfsg-1
  Candidate: 1:1.2.13.dfsg-1
  Version table:
 *** 1:1.2.13.dfsg-1 500
        500 http://deb.debian.org/debian bookworm/main amd64 Packages
        100 /var/lib/dpkg/status
ghost:
  Installed: (none)
  Candidate: (none)
`},
			"dpkg --compare-versions 3.0.15-1~deb12u1 gt 3.0.11-1~deb12u1": {Exit: 0},
			"dpkg --compare-versions 3.0.15-1~deb12u1 eq 3.0.15-1~deb12u1": {Exit: 0},
		}, []agentprotocol.CandidateQuery{{Name: "openssl", Installed: "3.0.11-1~deb12u1", Fixed: "3.0.15-1~deb12u1"}, {Name: "zlib1g", Installed: "1:1.2.13.dfsg-1", Fixed: "1:1.3.dfsg-1"}, {Name: "ghost", Installed: "1.0", Fixed: "1.1"}},
			[]string{"openssl 3.0.15-1~deb12u1 bookworm-security/main security newer ge", "zlib1g 1:1.2.13.dfsg-1 bookworm/main lt", "ghost "}},
		{"dnf", "ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\nPRETTY_NAME=\"Rocky Linux 9.4\"\n", fixScript{
			"dnf -q --cacheonly repoquery --latest-limit=1 --qf %{name}|%{evr}|%{repoid} openssl-libs": {Out: "openssl-libs|1:3.0.7-28.el9_4|baseos\n"},
			`rpm --eval %{lua:print(rpm.vercmp("1:3.0.7-28.el9_4","1:3.0.7-27.el9"))}`:                 {Out: "1\n"},
			`rpm --eval %{lua:print(rpm.vercmp("1:3.0.7-28.el9_4","1:3.0.7-28.el9_4"))}`:               {Out: "0\n"},
		}, []agentprotocol.CandidateQuery{{Name: "openssl-libs", Installed: "1:3.0.7-27.el9", Fixed: "1:3.0.7-28.el9_4"}}, []string{"openssl-libs 1:3.0.7-28.el9_4 baseos newer ge"}},
		{"apk", "ID=alpine\nPRETTY_NAME=\"Alpine Linux v3.20\"\n", fixScript{
			"apk policy busybox":                   {Out: "busybox policy:\n  1.36.1-r15:\n    lib/apk/db/installed\n    https://dl-cdn.alpinelinux.org/alpine/v3.20/main\n  1.36.1-r16:\n    https://dl-cdn.alpinelinux.org/alpine/v3.20/main\n"},
			"apk version -t 1.36.1-r16 1.36.1-r15": {Out: ">\n"},
			"apk version -t 1.36.1-r16 1.36.1-r17": {Out: "<\n"},
		}, []agentprotocol.CandidateQuery{{Name: "busybox", Installed: "1.36.1-r15", Fixed: "1.36.1-r17"}}, []string{"busybox 1.36.1-r16 https://dl-cdn.alpinelinux.org/alpine/v3.20/main newer lt"}},
		{"zypper", "ID=\"opensuse-leap\"\nID_LIKE=\"suse opensuse\"\nPRETTY_NAME=\"openSUSE Leap 15.6\"\n", fixScript{
			"zypper --non-interactive --no-refresh info openssl-3":                             {Out: "Loading repository data...\n\nInformation for package openssl-3:\n----------------------------------\nRepository     : SLE-Security-Updates\nName           : openssl-3\nVersion        : 3.1.4-150600.5.15.1\nStatus         : out-of-date (version 3.1.4-150600.5.7.1 installed)\n"},
			`rpm --eval %{lua:print(rpm.vercmp("3.1.4-150600.5.15.1","3.1.4-150600.5.7.1"))}`:  {Out: "1\n"},
			`rpm --eval %{lua:print(rpm.vercmp("3.1.4-150600.5.15.1","3.1.4-150600.5.10.1"))}`: {Out: "1\n"},
		}, []agentprotocol.CandidateQuery{{Name: "openssl-3", Installed: "3.1.4-150600.5.7.1", Fixed: "3.1.4-150600.5.10.1"}}, []string{"openssl-3 3.1.4-150600.5.15.1 SLE-Security-Updates security newer ge"}},
		{"pacman", "ID=arch\nPRETTY_NAME=\"Arch Linux\"\n", fixScript{
			"pacman -Si openssl":     {Out: "Repository      : core\nName            : openssl\nVersion         : 3.3.2-1\nDescription     : TLS\n\n"},
			"vercmp 3.3.2-1 3.3.1-1": {Out: "1\n"},
			"vercmp 3.3.2-1 3.3.2-1": {Out: "0\n"},
		}, []agentprotocol.CandidateQuery{{Name: "openssl", Installed: "3.3.1-1", Fixed: "3.3.2-1"}}, []string{"openssl 3.3.2-1 core newer ge"}},
	}
	for _, c := range cases {
		root := t.TempDir()
		writeHost(t, root, "etc/os-release", c.release)
		var ran []string
		client := fixClient(t, root, c.script, &ran)
		body, _ := json.Marshal(agentprotocol.OSCandidatesRequest{Packages: c.query})
		res := client.osCandidates(context.Background(), agentprotocol.Task{Kind: "os-candidates", Body: body})
		got := []string{}
		for _, p := range res.Candidates {
			s := strings.TrimSpace(p.Name + " " + p.Candidate + " " + p.Repository)
			if p.Candidate == "" {
				s = p.Name + " "
			}
			if p.Security {
				s += " security"
			}
			if p.Newer {
				s += " newer"
			}
			if p.Compare != "" {
				s += " " + p.Compare
			}
			got = append(got, s)
		}
		if res.Error != "" || res.Manager != c.name || !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v\n%q\nran %q", c.name, res, got, ran)
		}
		for _, r := range ran {
			if strings.Contains(r, " update") || strings.Contains(strings.ReplaceAll(r, "--no-refresh", ""), "refresh") || strings.Contains(r, "makecache") {
				t.Errorf("%s changed metadata without being asked: %s", c.name, r)
			}
		}
	}
	// Refreshing needs -os-updates; names are checked.
	root := t.TempDir()
	writeHost(t, root, "etc/os-release", "ID=debian\n")
	var ran []string
	client := fixClient(t, root, fixScript{"apt-get update": {}}, &ran)
	body, _ := json.Marshal(agentprotocol.OSCandidatesRequest{Packages: []agentprotocol.CandidateQuery{{Name: "openssl"}}, Refresh: true})
	if res := client.osCandidates(context.Background(), agentprotocol.Task{Body: body}); !strings.Contains(res.Error, "-os-updates") {
		t.Errorf("refresh without -os-updates: %+v", res)
	}
	client.config.OSUpdates = true
	if res := client.osCandidates(context.Background(), agentprotocol.Task{Body: body}); !res.Refreshed || ran[0] != "apt-get update" {
		t.Errorf("refresh: %+v %q", res, ran)
	}
	body, _ = json.Marshal(agentprotocol.OSCandidatesRequest{Packages: []agentprotocol.CandidateQuery{{Name: "openssl", Fixed: `1"));os.exit(1)--`}}})
	if res := client.osCandidates(context.Background(), agentprotocol.Task{Body: body}); res.Error == "" {
		t.Error("a version that is code was accepted")
	}
	client.config.HostRoot = ""
	if res := client.osCandidates(context.Background(), agentprotocol.Task{Body: body}); !strings.Contains(res.Error, "-host-root") {
		t.Errorf("no host root: %+v", res)
	}
}

// TestOSProcesses finds processes still using replaced files, by unit,
// container and otherwise, limited to the upgraded packages' files, and
// says when PID 1 needs a restart.
func TestOSProcesses(t *testing.T) {
	root := t.TempDir()
	writeHost(t, root, "etc/os-release", "ID=debian\n")
	container := strings.Repeat("ab", 32)
	libssl := "7f00-7f10 r-xp 00000000 08:01 1234 /usr/lib/x86_64-linux-gnu/libssl.so.3 (deleted)\n"
	process := func(pid, comm, cgroup, maps string) {
		writeHost(t, root, "proc/"+pid+"/comm", comm+"\n")
		writeHost(t, root, "proc/"+pid+"/cgroup", cgroup+"\n")
		writeHost(t, root, "proc/"+pid+"/maps", maps)
	}
	process("1", "systemd", "0::/init.scope", "7f00-7f10 r-xp 00000000 08:01 99 /usr/lib/systemd/libsystemd-shared-252.so (deleted)\n")
	process("100", "nginx", "0::/system.slice/nginx.service", libssl+"7f20-7f30 rw-p 00000000 00:00 0 [heap]\n")
	process("101", "nginx", "0::/system.slice/nginx.service", libssl)
	process("200", "php", "0::/system.slice/docker-"+container+".scope", libssl)
	process("300", "vim", "0::/user.slice/user-1000.slice/session-2.scope", libssl+"7f00-7f10 rw-s 00000000 00:05 4 /dev/shm/x (deleted)\n")
	process("400", "cron", "0::/system.slice/cron.service", "7f00-7f10 r-xp 00000000 08:01 77 /usr/lib/x86_64-linux-gnu/libz.so.1 (deleted)\n")
	writeHost(t, root, "proc/sys/kernel/osrelease", "6.1.0-25-amd64\n")
	var ran []string
	client := fixClient(t, root, fixScript{"dpkg -L libssl3": {Out: "/.\n/lib/x86_64-linux-gnu/libssl.so.3\n/usr/share/doc/libssl3\n"}}, &ran)
	body, _ := json.Marshal(agentprotocol.OSProcessesRequest{Packages: []string{"libssl3"}})
	res := client.osProcesses(context.Background(), agentprotocol.Task{Body: body})
	if res.Error != "" || !res.Visible || res.Kernel != "6.1.0-25-amd64" || len(res.Units) != 1 || res.Units[0].Unit != "nginx.service" || !slices.Equal(res.Units[0].PIDs, []int{100, 101}) ||
		len(res.Containers) != 1 || res.Containers[0].ID != container || len(res.Other) != 1 || res.Other[0].Command != "vim" || res.RebootRequired {
		t.Fatalf("libssl3: %+v", res)
	}
	// Without packages every replaced file counts: cron's zlib, and PID 1.
	res = client.osProcesses(context.Background(), agentprotocol.Task{})
	units := []string{}
	for _, u := range res.Units {
		units = append(units, u.Unit)
	}
	if !slices.Equal(units, []string{"cron.service", "nginx.service"}) || !res.RebootRequired || !slices.Contains(res.RebootReasons, "systemd (PID 1) runs replaced files") {
		t.Fatalf("everything: %+v", res)
	}
	body, _ = json.Marshal(agentprotocol.OSProcessesRequest{Packages: []string{"libssl3; reboot"}})
	if res := client.osProcesses(context.Background(), agentprotocol.Task{Body: body}); res.Error == "" {
		t.Error("a package name that is a command was accepted")
	}
}

// TestOSRestart restarts running units, remote access and the container
// engine last, and never units that need a reboot.
func TestOSRestart(t *testing.T) {
	root := t.TempDir()
	var ran []string
	client := fixClient(t, root, fixScript{
		"systemctl is-active nginx.service": {Out: "active\n"}, "systemctl is-active ssh.service": {Out: "active\n"},
		"systemctl is-active php8.2-fpm.service": {Out: "failed\n", Exit: 3}, "systemctl try-restart nginx.service": {}, "systemctl try-restart ssh.service": {},
		"systemctl try-restart php8.2-fpm.service": {Out: "Job failed\n", Exit: 1},
	}, &ran)
	task := func(units ...string) agentprotocol.Task {
		body, _ := json.Marshal(agentprotocol.OSRestartRequest{Units: units})
		return agentprotocol.Task{Body: body}
	}
	if _, err := client.osRestart(context.Background(), task("nginx.service"), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "-os-updates") {
		t.Fatalf("without -os-updates: %v", err)
	}
	client.config.OSUpdates = true
	res, err := client.osRestart(context.Background(), task("ssh.service", "nginx.service", "php8.2-fpm.service"), &bytes.Buffer{})
	restarts := []string{}
	for _, r := range ran {
		if strings.Contains(r, "try-restart") {
			restarts = append(restarts, strings.Fields(r)[2])
		}
	}
	if err != nil || !slices.Equal(restarts, []string{"nginx.service", "php8.2-fpm.service", "ssh.service"}) || res.Units[1].Active != "failed" || res.Units[1].Error != "Job failed" || res.Units[0].Active != "active" {
		t.Fatalf("restart %+v %v %q", res, err, ran)
	}
	for _, bad := range []string{"systemd-journald.service", "dbus.service", "user@1000.service", "nginx.service; reboot", "wemanageit-agent.service", "nginx"} {
		if _, err := client.osRestart(context.Background(), task(bad), &bytes.Buffer{}); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// TestOSInstallVersions installs exactly the checked versions, and
// simulates without -os-updates.
func TestOSInstallVersions(t *testing.T) {
	var ran []string
	client := fixClient(t, "/host", fixScript{"apt-get update": {}, "apt-get install -y --only-upgrade openssl=3.0.15-1~deb12u1 libssl3=3.0.15-1~deb12u1": {},
		"apt-get install -y --only-upgrade -s openssl=3.0.15-1~deb12u1 libssl3=3.0.15-1~deb12u1": {Out: "Inst openssl [3.0.11-1~deb12u1] (3.0.15-1~deb12u1 Debian-Security:12/stable-security [amd64])\n"},
		"dnf --assumeno upgrade openssl-libs-1:3.0.7-28.el9_4":                                   {Out: "Upgrading: openssl-libs\nOperation aborted.\n", Exit: 1}}, &ran)
	update := func(family string, simulate bool, versions map[string]string, packages ...string) agentprotocol.Task {
		body, _ := json.Marshal(agentprotocol.OSUpdate{Family: family, Packages: packages, Versions: versions, Simulate: simulate})
		return agentprotocol.Task{Body: body}
	}
	versions := map[string]string{"openssl": "3.0.15-1~deb12u1", "libssl3": "3.0.15-1~deb12u1"}
	var out bytes.Buffer
	if err := client.osUpdate(context.Background(), update("debian", true, versions, "openssl", "libssl3"), &out); err != nil || len(ran) != 1 || !strings.Contains(out.String(), "Inst openssl") {
		t.Fatalf("simulate: %v %q %s", err, ran, out.String())
	}
	if err := client.osUpdate(context.Background(), update("debian", false, versions, "openssl", "libssl3"), &out); err == nil {
		t.Fatal("installed without -os-updates")
	}
	client.config.OSUpdates = true
	ran = nil
	if err := client.osUpdate(context.Background(), update("debian", false, versions, "openssl", "libssl3"), &out); err != nil || len(ran) != 2 || ran[1] != "apt-get install -y --only-upgrade openssl=3.0.15-1~deb12u1 libssl3=3.0.15-1~deb12u1" {
		t.Fatalf("install: %v %q", err, ran)
	}
	if err := client.osUpdate(context.Background(), update("rocky", true, map[string]string{"openssl-libs": "1:3.0.7-28.el9_4"}, "openssl-libs"), &out); err != nil {
		t.Fatalf("dnf simulation ends with status 1: %v", err)
	}
	if err := client.osUpdate(context.Background(), update("debian", false, map[string]string{"openssl": "1; reboot"}, "openssl"), &out); err == nil {
		t.Fatal("a version that is a command was accepted")
	}
}
