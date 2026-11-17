package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// installHost is a fake server for install.sh: its files live under a
// temporary root (WMI_INSTALL_ROOT), and systemctl, curl and the system
// commands are stand-ins that record what they were asked.
type installHost struct {
	t          *testing.T
	root, bin  string
	systemctl  string // log of systemctl calls
	scriptPath string
}

func newInstallHost(t *testing.T) *installHost {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh required")
	}
	dir := t.TempDir()
	h := &installHost{t: t, root: filepath.ToSlash(filepath.Join(dir, "root")), bin: filepath.Join(dir, "bin"), systemctl: filepath.ToSlash(filepath.Join(dir, "systemctl.log"))}
	for _, d := range []string{"run/systemd/system", "etc/systemd/system/wemanageit-agent.service.d", "var/lib/wemanageit-agent", "usr/local/bin", "etc/wemanageit"} {
		os.MkdirAll(filepath.Join(h.root, d), 0755)
	}
	os.MkdirAll(h.bin, 0755)
	h.write("etc/systemd/system/wemanageit-agent.service", "[Service]\nExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}\n")
	h.write("var/lib/wemanageit-agent/identity.json", "{}")
	h.write("etc/wemanageit/agent.env", "WMI_CORE=https://core.example.org\nWMI_NAME=\"web\"\nWMI_SYSTEM_ROOTS=true\n")
	h.write("usr/local/bin/wemanageit-agent", "#!/bin/sh\necho 1.21.4\n")
	os.Chmod(filepath.Join(h.root, "usr/local/bin/wemanageit-agent"), 0755)
	fake := map[string]string{
		"id":         "echo 0",
		"uname":      `case "$1" in -s) echo Linux ;; -m) echo x86_64 ;; *) echo web ;; esac`,
		"sleep":      ":",
		"journalctl": ":",
		"systemctl": `echo "$*" >>"` + h.systemctl + `"
case "$1" in is-active) [ -z "$WMI_TEST_DOWN" ] || exit 3; [ -n "$WMI_TEST_FAIL_WITH" ] && grep -q -- "$WMI_TEST_FAIL_WITH" "$WMI_INSTALL_ROOT/etc/systemd/system/wemanageit-agent.service.d/install.conf" 2>/dev/null && exit 3; grep -q 'echo 1.22.0' "$WMI_INSTALL_ROOT/usr/local/bin/wemanageit-agent" && [ -n "$WMI_TEST_NEW_FAILS" ] && exit 3; exit 0 ;; esac`,
		// curl -fsSL --retry 3 [--cacert CA] -o FILE URL
		"curl": `while [ $# -gt 1 ]; do [ "$1" = -o ] && out=$2; shift; done
case "$1" in
*/SHA256SUMS) printf '%s  wemanageit-agent-linux-amd64\n' "$WMI_TEST_SUM" >"$out" ;;
*/linux-amd64) printf '#!/bin/sh\necho 1.22.0\n' >"$out" ;;
*) exit 22 ;;
esac`,
	}
	for name, body := range fake {
		os.WriteFile(filepath.Join(h.bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0755)
	}
	h.scriptPath = filepath.Join(dir, "install.sh")
	os.WriteFile(h.scriptPath, installScript, 0644)
	return h
}

func (h *installHost) write(name, content string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.root, name), []byte(content), 0644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *installHost) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(h.root, name))
	return string(b)
}

func (h *installHost) run(env []string, args ...string) (string, error) {
	cmd := exec.Command("sh", append([]string{filepath.ToSlash(h.scriptPath)}, args...)...)
	sum := sha256.Sum256([]byte("#!/bin/sh\necho 1.22.0\n"))
	cmd.Env = append(os.Environ(), "PATH="+h.bin+string(os.PathListSeparator)+os.Getenv("PATH"), "WMI_INSTALL_ROOT="+h.root, "WMI_TEST_SUM="+hex.EncodeToString(sum[:]))
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestInstallUpdateOptions: --update-options sets exactly the options
// given on an enrolled server, without a key and without enrolling again,
// keeps flags the installer does not manage, and merges older layouts
// whose drop-ins replace ExecStart, so no option is lost.
func TestInstallUpdateOptions(t *testing.T) {
	h := newInstallHost(t)
	const prefix = "ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}"
	h.write("etc/systemd/system/wemanageit-agent.service.d/install.conf", "[Service]\nExecStart=\n"+prefix+" -host-root / -backups -ca /etc/wemanageit/core-ca.pem\nProtectHome=read-only\n")
	// An older layout: the os-updates drop-in, installed by hand, replaced
	// install.conf's ExecStart (the last one wins) and dropped -backups.
	h.write("etc/systemd/system/wemanageit-agent.service.d/os-updates.conf", "[Service]\nExecStart=\n"+prefix+" -host-root / -os-updates -plugin-relay\nProtectSystem=false\n")

	out, err := h.run(nil, "--update-options", "--host-management", "--backups", "--os-updates", "--terminal")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	want := prefix + " -host-root / -backups -terminal -os-updates -plugin-relay\n"
	if !strings.Contains(install, "ExecStart=\n"+want) {
		t.Fatalf("install.conf:\n%s\n%s", install, out)
	}
	for _, line := range []string{"ProtectHome=read-only", "ProtectSystem=false", "NoNewPrivileges=false"} {
		if !strings.Contains(install, line+"\n") {
			t.Fatalf("install.conf lacks %s:\n%s", line, install)
		}
	}
	legacy := h.read("etc/systemd/system/wemanageit-agent.service.d/os-updates.conf")
	if strings.Contains(legacy, "\nExecStart=") || !strings.Contains(legacy, "# Moved to install.conf by install.sh --update-options: ExecStart=") || !strings.Contains(legacy, "ProtectSystem=false") {
		t.Fatalf("os-updates.conf:\n%s", legacy)
	}
	if matches, _ := filepath.Glob(filepath.Join(h.root, "etc/systemd/system/wemanageit-agent.service.d/*.bak")); len(matches) != 2 {
		t.Fatalf("backups %v", matches)
	}
	if !strings.Contains(out, "WMI_SYSTEM_ROOTS=true in /etc/wemanageit/agent.env still applies") && !strings.Contains(out, "WMI_SYSTEM_ROOTS=true in") {
		t.Fatalf("no note about agent.env:\n%s", out)
	}
	calls, _ := os.ReadFile(h.systemctl)
	if !strings.Contains(string(calls), "daemon-reload\nrestart wemanageit-agent\nis-active --quiet wemanageit-agent\n") {
		t.Fatalf("systemctl %q", calls)
	}
	if h.read("var/lib/wemanageit-agent/identity.json") != "{}" {
		t.Fatal("the identity changed")
	}

	// Turning options off; -ca was the -ca of the first drop-in, which the
	// os-updates one had already dropped, so it stays dropped.
	if out, err = h.run(nil, "--update-options", "--uptime", "--system-roots"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	install = h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	if !strings.Contains(install, prefix+" -uptime -system-roots -plugin-relay\n") || strings.Contains(install, "ProtectSystem") {
		t.Fatalf("install.conf:\n%s", install)
	}

	// An ExecStart that is not the installer's is left to the administrator.
	h.write("etc/systemd/system/wemanageit-agent.service.d/zz-custom.conf", "[Service]\nExecStart=\nExecStart=/opt/agent -core x\n")
	if out, err = h.run(nil, "--update-options", "--uptime"); err == nil || !strings.Contains(out, "not the installer's") {
		t.Fatalf("custom ExecStart: %v\n%s", err, out)
	}
	os.Remove(filepath.Join(h.root, "etc/systemd/system/wemanageit-agent.service.d/zz-custom.conf"))

	// Not enrolled: refused.
	os.Remove(filepath.Join(h.root, "var/lib/wemanageit-agent/identity.json"))
	if out, err = h.run(nil, "--update-options", "--uptime"); err == nil || !strings.Contains(out, "not enrolled") {
		t.Fatalf("not enrolled: %v\n%s", err, out)
	}
}

// TestInstallUpdateOptionsKeepsDirectories: --update-options keeps the
// agent's -projects and -stack-dirs (with the stack directories' sandbox
// line) unless --projects or --stack-dirs is given, so changing another
// option does not stop Git Stacks deploying.
func TestInstallUpdateOptionsKeepsDirectories(t *testing.T) {
	h := newInstallHost(t)
	const prefix = "ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}"
	h.write("etc/systemd/system/wemanageit-agent.service.d/install.conf", "[Service]\nExecStart=\n"+prefix+" -projects /var/lib/wemanageit-agent/projects -stack-dirs /etc/komodo/stacks -checkouts /srv/checkouts\nReadWritePaths=/etc/komodo/stacks\n")

	if out, err := h.run(nil, "--update-options", "--uptime"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	if !strings.Contains(install, prefix+" -projects /var/lib/wemanageit-agent/projects -stack-dirs /etc/komodo/stacks -uptime -checkouts /srv/checkouts\n") || !strings.Contains(install, "ReadWritePaths=-/etc/komodo/stacks\n") {
		t.Fatalf("install.conf:\n%s", install)
	}

	os.MkdirAll(filepath.Join(h.root, "srv/stacks"), 0755)
	os.MkdirAll(filepath.Join(h.root, "opt/stacks"), 0755)
	if out, err := h.run(nil, "--update-options", "--stack-dirs", "/srv/stacks,/opt/stacks"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	install = h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	if !strings.Contains(install, prefix+" -projects /var/lib/wemanageit-agent/projects -stack-dirs /srv/stacks,/opt/stacks -checkouts /srv/checkouts\n") || !strings.Contains(install, "ReadWritePaths=-/srv/stacks -/opt/stacks\n") {
		t.Fatalf("install.conf:\n%s", install)
	}

	if out, err := h.run(nil, "--update-options", "--stack-dirs", "/"); err == nil || !strings.Contains(out, "absolute directories other than /") {
		t.Fatalf("--stack-dirs /: %v\n%s", err, out)
	}
}

// TestInstallStackDirsSafety: a --stack-dirs directory that does not exist
// is refused before anything changes (systemd would refuse to start the
// agent, 226/NAMESPACE), the sandbox line marks each directory optional,
// and when the agent does not stay running with new options the previous
// drop-ins are put back.
func TestInstallStackDirsSafety(t *testing.T) {
	h := newInstallHost(t)
	const prefix = "ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}"
	original := "[Service]\nExecStart=\n" + prefix + " -uptime\n"
	h.write("etc/systemd/system/wemanageit-agent.service.d/install.conf", original)

	out, err := h.run(nil, "--update-options", "--uptime", "--stack-dirs", "/etc/komodo/stacks")
	if err == nil {
		t.Fatalf("a missing directory was accepted:\n%s", out)
	}
	for _, want := range []string{"no directory /etc/komodo/stacks", "com.docker.compose.project.working_dir", "/etc/komodo/repos"} {
		if !strings.Contains(out, want) {
			t.Fatalf("message lacks %q:\n%s", want, out)
		}
	}
	if h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf") != original {
		t.Fatal("install.conf changed")
	}
	if calls, _ := os.ReadFile(h.systemctl); len(calls) != 0 {
		t.Fatalf("systemctl ran: %q", calls)
	}

	os.MkdirAll(filepath.Join(h.root, "etc/komodo/repos"), 0755)
	if out, err = h.run(nil, "--update-options", "--uptime", "--stack-dirs", "/etc/komodo/repos"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf"); !strings.Contains(install, "ReadWritePaths=-/etc/komodo/repos\n") {
		t.Fatalf("install.conf:\n%s", install)
	}

	// The agent fails with the new options (here, whenever -builds is
	// set): the previous install.conf and the legacy drop-in come back.
	before := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	legacy := "[Service]\nExecStart=\n" + prefix + " -uptime -terminal\nProtectSystem=false\n"
	h.write("etc/systemd/system/wemanageit-agent.service.d/terminal.conf", legacy)
	os.Remove(h.systemctl)
	out, err = h.run([]string{"WMI_TEST_FAIL_WITH=-builds"}, "--update-options", "--uptime", "--builds")
	if err == nil || !strings.Contains(out, "previous ones are back") {
		t.Fatalf("rollback: %v\n%s", err, out)
	}
	if got := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf"); got != before {
		t.Fatalf("install.conf not restored:\n%s", got)
	}
	if got := h.read("etc/systemd/system/wemanageit-agent.service.d/terminal.conf"); got != legacy {
		t.Fatalf("terminal.conf not restored:\n%s", got)
	}
	if calls, _ := os.ReadFile(h.systemctl); strings.Count(string(calls), "restart wemanageit-agent") != 2 {
		t.Fatalf("systemctl %q", calls)
	}

	// Without an earlier install.conf, the failed one is removed.
	os.Remove(filepath.Join(h.root, "etc/systemd/system/wemanageit-agent.service.d/install.conf"))
	os.Remove(filepath.Join(h.root, "etc/systemd/system/wemanageit-agent.service.d/terminal.conf"))
	h.write("etc/systemd/system/wemanageit-agent.service.d/override.conf", "[Service]\nExecStart=\n"+prefix+" -uptime\n")
	if out, err = h.run([]string{"WMI_TEST_FAIL_WITH=-builds"}, "--update-options", "--builds"); err == nil {
		t.Fatalf("rollback without install.conf:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(h.root, "etc/systemd/system/wemanageit-agent.service.d/install.conf")); err == nil {
		t.Fatal("the failed install.conf was left")
	}
	if got := h.read("etc/systemd/system/wemanageit-agent.service.d/override.conf"); !strings.Contains(got, "\nExecStart=/usr") {
		t.Fatalf("override.conf not restored:\n%s", got)
	}
}

// TestInstallUpgrade: --upgrade replaces the agent with Core's, checked
// against Core's checksums, keeps the previous binary, and puts it back
// when the new one does not stay running.
func TestInstallUpgrade(t *testing.T) {
	h := newInstallHost(t)
	out, err := h.run(nil, "--upgrade")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(h.read("usr/local/bin/wemanageit-agent"), "1.22.0") || !strings.Contains(h.read("usr/local/bin/wemanageit-agent.previous"), "1.21.4") {
		t.Fatalf("not upgraded:\n%s", out)
	}
	if out, err = h.run(nil, "--upgrade"); err != nil || !strings.Contains(out, "already runs 1.22.0") {
		t.Fatalf("again: %v\n%s", err, out)
	}

	h = newInstallHost(t)
	if out, err = h.run([]string{"WMI_TEST_NEW_FAILS=1"}, "--upgrade"); err == nil || !strings.Contains(out, "1.21.4 is back") {
		t.Fatalf("rollback: %v\n%s", err, out)
	}
	if !strings.Contains(h.read("usr/local/bin/wemanageit-agent"), "1.21.4") {
		t.Fatal("the previous agent was not put back")
	}

	// A binary that does not match Core's checksum is never installed.
	h = newInstallHost(t)
	if out, err = h.run([]string{"WMI_TEST_SUM=" + strings.Repeat("0", 64)}, "--upgrade"); err == nil || !strings.Contains(out, "does not match its checksum") {
		t.Fatalf("checksum: %v\n%s", err, out)
	}
	if !strings.Contains(h.read("usr/local/bin/wemanageit-agent"), "1.21.4") {
		t.Fatal("a mismatched agent was installed")
	}
}

// --ssh-certificates adds the sshd drop-in, -tunnel and the directory the
// agent writes; --update-options without it takes them away again.
func TestInstallSSHCertificates(t *testing.T) {
	h := newInstallHost(t)
	os.MkdirAll(filepath.Join(h.root, "etc/ssh"), 0755)
	h.write("etc/ssh/sshd_config", "Port 22\n")
	h.write("etc/ssh/ssh_host_ed25519_key.pub", "ssh-ed25519 AAAA host\n")
	if out, err := h.run(nil, "--update-options", "--ssh-certificates"); err == nil || !strings.Contains(out, "Include /etc/ssh/sshd_config.d/*.conf") {
		t.Fatalf("sshd_config without Include accepted: %s", out)
	}
	h.write("etc/ssh/sshd_config", "Include /etc/ssh/sshd_config.d/*.conf\nPort 22\n")
	out, err := h.run(nil, "--update-options", "--terminal", "--ssh-certificates")
	if err != nil {
		t.Fatal(out, err)
	}
	dropin := h.read("etc/ssh/sshd_config.d/50-wemanageit.conf")
	for _, want := range []string{"TrustedUserCAKeys /etc/ssh/wemanageit/user_cas.pub", "HostCertificate /etc/ssh/wemanageit/ssh_host_ed25519_key-cert.pub", "AuthorizedPrincipalsFile /etc/ssh/wemanageit/principals/%u"} {
		if !strings.Contains(dropin, want) {
			t.Fatalf("drop-in misses %q:\n%s", want, dropin)
		}
	}
	if b, err := os.ReadFile(filepath.Join(h.root, "etc/ssh/wemanageit/user_cas.pub")); err != nil || len(b) != 0 {
		t.Fatal("user authorities should start empty", err)
	}
	install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	if !strings.Contains(install, " -terminal -tunnel") || !strings.Contains(install, "ReadWritePaths=/etc/ssh/wemanageit") {
		t.Fatalf("install.conf:\n%s", install)
	}
	if log, _ := os.ReadFile(h.systemctl); !strings.Contains(string(log), "reload ssh") {
		t.Fatalf("sshd not reloaded: %s", log)
	}
	if out, err = h.run(nil, "--update-options", "--terminal"); err != nil {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(filepath.Join(h.root, "etc/ssh/sshd_config.d/50-wemanageit.conf")); !os.IsNotExist(err) {
		t.Fatal("drop-in kept without --ssh-certificates")
	}
	if install = h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf"); strings.Contains(install, "-tunnel") || strings.Contains(install, "/etc/ssh") {
		t.Fatalf("install.conf keeps SSH certificates:\n%s", install)
	}
}

// TestInstallDockerRestricted (Security 18, follow-up of 2026-11-17): new
// installs run the agent with -docker-restricted unless told otherwise;
// --update-options keeps what an installed agent runs with unless
// --docker-restricted or --no-docker-restricted is given.
func TestInstallDockerRestricted(t *testing.T) {
	h := newInstallHost(t)
	const prefix = "ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}"
	conf := "etc/systemd/system/wemanageit-agent.service.d/install.conf"
	h.write(conf, "[Service]\nExecStart=\n"+prefix+" -host-root /\n")
	step := func(want string, args ...string) {
		t.Helper()
		out, err := h.run(nil, append([]string{"--update-options"}, args...)...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		if got := h.read(conf); !strings.Contains(got, prefix+want+"\n") {
			t.Fatalf("%v: install.conf:\n%s", args, got)
		}
	}
	// An existing agent is not restricted by an update.
	step(" -host-root / -uptime", "--host-management", "--uptime")
	step(" -host-root / -docker-restricted", "--host-management", "--docker-restricted")
	// Kept when not named, also from a hand-written -docker-restricted=true.
	step(" -host-root / -uptime -docker-restricted", "--host-management", "--uptime")
	h.write(conf, "[Service]\nExecStart=\n"+prefix+" -host-root / -docker-restricted=true -plugin-relay\n")
	step(" -host-root / -docker-restricted -plugin-relay", "--host-management")
	step(" -host-root / -plugin-relay", "--host-management", "--no-docker-restricted")
	step(" -host-root / -plugin-relay", "--host-management")

	// A new install turns it on: it says so when builds are asked for,
	// which the restriction refuses. (--method bogus stops before
	// anything is installed.)
	install := func(args ...string) string {
		out, _ := h.run([]string{"WMI_ONBOARDING_KEY=k"}, append([]string{"--core", "https://core.example.org", "--method", "bogus", "--builds"}, args...)...)
		if !strings.Contains(out, "--method must be") {
			t.Fatalf("%v: %s", args, out)
		}
		return out
	}
	if out := install(); !strings.Contains(out, "image builds are refused with the Docker restriction") {
		t.Fatalf("new install without the restriction:\n%s", out)
	}
	if out := install("--no-docker-restricted"); strings.Contains(out, "Docker restriction") {
		t.Fatalf("--no-docker-restricted:\n%s", out)
	}
	// managed_flags names it.
	fn := regexp.MustCompile(`(?ms)^managed_flags\(\) \{.*?^\}$`).Find(installScript)
	if fn == nil {
		t.Fatal("managed_flags() not found in install.sh")
	}
	script := filepath.Join(t.TempDir(), "flags.sh")
	os.WriteFile(script, []byte("docker_restricted=$1\n"+string(fn)+"\nmanaged_flags\n"), 0644)
	for value, want := range map[string]string{"1": " -docker-restricted", "0": "", "": ""} {
		out, err := exec.Command("sh", filepath.ToSlash(script), value).Output()
		if err != nil || string(out) != want {
			t.Fatalf("managed_flags with %q: %q %v", value, out, err)
		}
	}
}
