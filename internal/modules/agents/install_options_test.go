package agents

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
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
	// release holds the manifest.json and manifest.sig the fake Core
	// serves, signed with signer; keyPath is its public key, which run
	// passes with --release-key.
	release, keyPath string
	signer           *ecdsa.PrivateKey
}

// newAgent is the agent the fake Core serves.
const newAgent = "#!/bin/sh\necho 1.22.0\n"

// requireOpenSSL skips tests that check a release signature, which
// install.sh does with openssl.
func requireOpenSSL(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl required")
	}
}

// publish signs a release manifest naming binary as the linux-amd64 agent,
// in the form scripts/release-sign.sh writes, for the fake Core to serve.
func (h *installHost) publish(binary string) {
	h.t.Helper()
	sum := sha256.Sum256([]byte(binary))
	manifest := `{"version":"1.22.0","images":{"server":{"repository":"r/server","digest":"sha256:` + strings.Repeat("a", 64) +
		`"}},"binaries":{"linux-amd64":"sha256:` + hex.EncodeToString(sum[:]) + `","linux-arm64":"sha256:` + strings.Repeat("b", 64) + `"}}`
	digest := sha256.Sum256([]byte(manifest))
	sig, err := ecdsa.SignASN1(rand.Reader, h.signer, digest[:])
	if err != nil {
		h.t.Fatal(err)
	}
	h.serve(manifest, base64.StdEncoding.EncodeToString(sig))
}

// serve sets what the fake Core answers for manifest.json and
// manifest.sig; an empty value answers 404.
func (h *installHost) serve(manifest, signature string) {
	h.t.Helper()
	for name, content := range map[string]string{"manifest.json": manifest, "manifest.sig": signature} {
		path := filepath.Join(h.release, name)
		os.Remove(path)
		if content != "" {
			if err := os.WriteFile(path, []byte(content), 0644); err != nil {
				h.t.Fatal(err)
			}
		}
	}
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
*/manifest.json | */manifest.sig) [ -f "$WMI_TEST_RELEASE/${1##*/}" ] || exit 22; cat "$WMI_TEST_RELEASE/${1##*/}" >"$out" ;;
*/SHA256SUMS) printf '%s  wemanageit-agent-linux-amd64\n' "$WMI_TEST_SUM" >"$out" ;;
*/linux-amd64 | */linux-arm) printf '#!/bin/sh\necho 1.22.0\n' >"$out" ;;
*) exit 22 ;;
esac`,
	}
	for name, body := range fake {
		os.WriteFile(filepath.Join(h.bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0755)
	}
	h.scriptPath = filepath.Join(dir, "install.sh")
	os.WriteFile(h.scriptPath, installScript, 0644)
	h.release = filepath.Join(dir, "release")
	os.MkdirAll(h.release, 0755)
	h.signer, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&h.signer.PublicKey)
	h.keyPath = filepath.ToSlash(filepath.Join(dir, "release.pem"))
	os.WriteFile(h.keyPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0644)
	h.publish(newAgent)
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
	return h.runScript(env, append(args, "--release-key", h.keyPath)...)
}

// runScript runs install.sh with exactly args.
func (h *installHost) runScript(env []string, args ...string) (string, error) {
	cmd := exec.Command("sh", append([]string{filepath.ToSlash(h.scriptPath)}, args...)...)
	sum := sha256.Sum256([]byte(newAgent))
	cmd.Env = append(os.Environ(), "PATH="+h.bin+string(os.PathListSeparator)+os.Getenv("PATH"), "WMI_INSTALL_ROOT="+h.root, "WMI_TEST_SUM="+hex.EncodeToString(sum[:]),
		"WMI_TEST_RELEASE="+filepath.ToSlash(h.release))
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

// TestInstallUpdateOptionsOnOff: --backup-commands, --compliance-tools and
// --plugin-relay are kept when not given and turned off with their --no-
// forms, and --no-projects turns projects off, as Change Agent Options in
// Core writes them.
func TestInstallUpdateOptionsOnOff(t *testing.T) {
	h := newInstallHost(t)
	const prefix = "ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}"
	h.write("etc/systemd/system/wemanageit-agent.service.d/install.conf", "[Service]\nExecStart=\n"+prefix+" -backups -backup-commands -projects /var/lib/wemanageit-agent/projects -compliance-tools -checkouts /srv/checkouts\n")
	if out, err := h.run(nil, "--update-options", "--backups", "--uptime"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	if !strings.Contains(install, prefix+" -backups -backup-commands -projects /var/lib/wemanageit-agent/projects -uptime -compliance-tools -checkouts /srv/checkouts\n") {
		t.Fatalf("kept:\n%s", install)
	}
	if out, err := h.run(nil, "--update-options", "--backups", "--no-backup-commands", "--no-projects", "--no-compliance-tools", "--plugin-relay"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	install = h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	if !strings.Contains(install, prefix+" -backups -plugin-relay -checkouts /srv/checkouts\n") {
		t.Fatalf("turned off:\n%s", install)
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
// against the signed release, keeps the previous binary, and puts it back
// when the new one does not stay running.
func TestInstallUpgrade(t *testing.T) {
	requireOpenSSL(t)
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

	// A binary that does not match Core's checksum is never installed
	// (with --insecure-skip-signature, Core's checksum is the only check).
	h = newInstallHost(t)
	h.serve("", "")
	if out, err = h.run([]string{"WMI_TEST_SUM=" + strings.Repeat("0", 64)}, "--upgrade", "--insecure-skip-signature"); err == nil || !strings.Contains(out, "does not match its checksum") {
		t.Fatalf("checksum: %v\n%s", err, out)
	}
	if !strings.Contains(h.read("usr/local/bin/wemanageit-agent"), "1.21.4") {
		t.Fatal("a mismatched agent was installed")
	}
}

// TestInstallUninstall: removing the agent takes the secrets it wrote into
// memory with it, wherever its options put them, and nothing else.
func TestInstallUninstall(t *testing.T) {
	h := newInstallHost(t)
	put := func(dir string, record bool) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(h.root, dir), 0755); err != nil {
			t.Fatal(err)
		}
		h.write(dir+"/app.conf", "password=x")
		if record {
			h.write(dir+"/.wmi-files.json", "{}")
		}
		return filepath.Join(h.root, dir)
	}
	gone := []string{put("run/wemanageit-files/shop", true), put("dev/shm/files/web", true), put("dev/shm/more/mail", true)}
	kept := []string{put("run/wemanageit-files/mine", false), put("dev/shm/other/web", true)}
	h.write("etc/systemd/system/wemanageit-agent.service.d/install.conf", "[Service]\nExecStart=\nExecStart=/usr/local/bin/wemanageit-agent -core x -secret-files /dev/shm/files -jump\n")
	h.write("etc/wemanageit/agent.env", "WMI_CORE=https://core.example.org\nWMI_SECRET_FILES=/dev/shm/more\n")
	out, err := h.run(nil, "--uninstall")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, p := range gone {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there\n%s", p, out)
		}
	}
	for _, p := range kept {
		if _, err := os.Stat(filepath.Join(p, "app.conf")); err != nil {
			t.Errorf("%s was removed", p)
		}
	}
	calls, _ := os.ReadFile(h.systemctl)
	if !strings.HasPrefix(string(calls), "disable --now wemanageit-agent") || h.read("usr/local/bin/wemanageit-agent") != "" || h.read("etc/systemd/system/wemanageit-agent.service") != "" || h.read("var/lib/wemanageit-agent/identity.json") == "" {
		t.Fatalf("not removed, or too much: %s\n%s", calls, out)
	}
}

// TestInstallReleaseSignature: install.sh installs only the agent the
// signed manifest of Core's release names, checked with the release key it
// carries (or --release-key), and refuses, rather than falling back to
// Core's checksum, when the signature cannot be checked, unless told to
// with --insecure-skip-signature (I-8, docs/security/18-agent-trust.md).
func TestInstallReleaseSignature(t *testing.T) {
	requireOpenSSL(t)
	untouched := func(h *installHost) {
		t.Helper()
		if !strings.Contains(h.read("usr/local/bin/wemanageit-agent"), "1.21.4") {
			t.Fatal("the agent was replaced")
		}
	}
	upgraded := func(h *installHost) {
		t.Helper()
		if !strings.Contains(h.read("usr/local/bin/wemanageit-agent"), "1.22.0") {
			t.Fatal("the agent was not upgraded")
		}
	}

	// A genuine release: the agent is checked against it, and Core's
	// checksum, which may be anything, does not matter.
	h := newInstallHost(t)
	out, err := h.run([]string{"WMI_TEST_SUM=" + strings.Repeat("0", 64)}, "--upgrade")
	if err != nil || !strings.Contains(out, "matches the signed release 1.22.0") {
		t.Fatalf("signed: %v\n%s", err, out)
	}
	upgraded(h)

	// An Ed25519 release key, which releasekey also accepts (a fork's);
	// openssl checks it from 3.0, whose pkeyutl has -rawin.
	h = newInstallHost(t)
	manifest, _ := os.ReadFile(filepath.Join(h.release, "manifest.json"))
	edPub, edKey, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(edPub)
	os.WriteFile(h.keyPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0644)
	h.serve(string(manifest), base64.StdEncoding.EncodeToString(ed25519.Sign(edKey, manifest)))
	if help, _ := exec.Command("openssl", "pkeyutl", "-help").CombinedOutput(); strings.Contains(string(help), "-rawin") {
		if out, err = h.run(nil, "--upgrade"); err != nil || !strings.Contains(out, "matches the signed release 1.22.0") {
			t.Fatalf("ed25519: %v\n%s", err, out)
		}
		upgraded(h)
	} else {
		// An older openssl cannot check it: refused as unverifiable.
		t.Log("openssl before 3.0: checking that an Ed25519 key is refused as unverifiable")
		if out, err = h.run(nil, "--upgrade"); err == nil || !strings.Contains(out, "OpenSSL 3.0 or later can") {
			t.Fatalf("ed25519, old openssl: %v\n%s", err, out)
		}
		untouched(h)
	}

	// A Core that serves another agent with a checksum to match it, and a
	// manifest signed with another key naming it: refused.
	h = newInstallHost(t)
	h.signer, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	h.publish(newAgent)
	if out, err = h.run(nil, "--upgrade"); err == nil || !strings.Contains(out, "not signed with the WeManageIt release key") {
		t.Fatalf("other key: %v\n%s", err, out)
	}
	untouched(h)
	// --insecure-skip-signature does not accept a bad signature.
	if out, err = h.run(nil, "--upgrade", "--insecure-skip-signature"); err == nil || !strings.Contains(out, "not signed with the WeManageIt release key") {
		t.Fatalf("other key, skip signature: %v\n%s", err, out)
	}
	untouched(h)

	// A manifest changed after signing.
	h = newInstallHost(t)
	manifest, _ = os.ReadFile(filepath.Join(h.release, "manifest.json"))
	os.WriteFile(filepath.Join(h.release, "manifest.json"), []byte(strings.Replace(string(manifest), `"version":"1.22.0"`, `"version":"1.22.1"`, 1)), 0644)
	if out, err = h.run(nil, "--upgrade"); err == nil || !strings.Contains(out, "not signed with the WeManageIt release key") {
		t.Fatalf("changed manifest: %v\n%s", err, out)
	}
	untouched(h)

	// The key built into the script is not the test key, so a release
	// signed with the test key is refused without --release-key.
	h = newInstallHost(t)
	if out, err = h.runScript(nil, "--upgrade"); err == nil || !strings.Contains(out, "not signed with the WeManageIt release key") {
		t.Fatalf("built-in key: %v\n%s", err, out)
	}
	untouched(h)

	// A signed release that names no agent for this platform.
	h = newInstallHost(t)
	h.write("../bin/uname", "#!/bin/sh\ncase \"$1\" in -s) echo Linux ;; -m) echo armv7l ;; *) echo web ;; esac\n")
	if out, err = h.run(nil, "--upgrade"); err == nil || !strings.Contains(out, "names no linux-arm agent") {
		t.Fatalf("no platform: %v\n%s", err, out)
	}
	untouched(h)

	// Nothing signed on Core (a development build): refused, unless
	// --insecure-skip-signature, which falls back to Core's checksum.
	h = newInstallHost(t)
	h.serve("", "")
	if out, err = h.run(nil, "--upgrade"); err == nil || !strings.Contains(out, "Core serves no signed release manifest") || !strings.Contains(out, "--insecure-skip-signature") {
		t.Fatalf("unsigned: %v\n%s", err, out)
	}
	untouched(h)
	if out, err = h.run(nil, "--upgrade", "--insecure-skip-signature"); err != nil || !strings.Contains(out, "checking the agent only against Core's checksum") {
		t.Fatalf("unsigned, skip signature: %v\n%s", err, out)
	}
	upgraded(h)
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
	// -plugin-relay is now an option the installer manages, so it moves
	// before -docker-restricted.
	step(" -host-root / -plugin-relay -docker-restricted", "--host-management")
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

// --host-scripts adds -host-scripts; --host-script-users' users are kept
// by --update-options unless given, also while Host Scripts are off. No
// sandbox line is added: scripts run in transient units.
func TestInstallHostScripts(t *testing.T) {
	h := newInstallHost(t)
	const prefix = "ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}"
	conf := "etc/systemd/system/wemanageit-agent.service.d/install.conf"
	step := func(want string, args ...string) {
		t.Helper()
		out, err := h.run(nil, append([]string{"--update-options"}, args...)...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		got := h.read(conf)
		if !strings.Contains(got, prefix+want+"\n") || strings.Contains(got, "ProtectSystem") {
			t.Fatalf("%v: install.conf:\n%s", args, got)
		}
	}
	step(" -host-scripts -host-script-users root,deploy -uptime", "--uptime", "--host-scripts", "--host-script-users", "root,deploy")
	step(" -host-scripts -host-script-users root,deploy", "--host-scripts")
	step(" -host-scripts -host-script-users deploy", "--host-scripts", "--host-script-users", "deploy")
	// Off, then on again: the users are kept.
	step(" -host-script-users deploy -uptime", "--uptime")
	step(" -host-scripts -host-script-users deploy", "--host-scripts")
	for _, bad := range []string{"root;id", "Root", "root,,x", "-x"} {
		if out, err := h.run(nil, "--update-options", "--host-scripts", "--host-script-users", bad); err == nil {
			t.Fatalf("--host-script-users %q accepted:\n%s", bad, out)
		}
	}
}

// --file-connector nfs adds -file-connector nfs; SMB and other protocols
// are refused; --update-options without it takes it away again.
func TestInstallFileConnector(t *testing.T) {
	h := newInstallHost(t)
	for _, bad := range []string{"smb", "nfs,smb", "ftp"} {
		if out, err := h.run(nil, "--update-options", "--file-connector", bad); err == nil {
			t.Fatalf("--file-connector %s accepted: %s", bad, out)
		}
	}
	if out, err := h.run(nil, "--update-options", "--terminal", "--file-connector", "nfs"); err != nil {
		t.Fatal(out, err)
	}
	if install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf"); !strings.Contains(install, " -terminal -file-connector nfs") {
		t.Fatalf("install.conf:\n%s", install)
	}
	if out, err := h.run(nil, "--update-options", "--terminal"); err != nil {
		t.Fatal(out, err)
	}
	if install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf"); strings.Contains(install, "file-connector") || strings.Contains(install, " nfs") {
		t.Fatalf("install.conf keeps the connector:\n%s", install)
	}
}

// --network-probes with its echo port is set and taken away like the other
// options; the port must be one, and needs the probes.
func TestInstallNetworkProbes(t *testing.T) {
	h := newInstallHost(t)
	for _, bad := range [][]string{{"--network-probes", "--network-echo-port", "70000"}, {"--network-probes", "--network-echo-port", "8 -terminal"}, {"--network-echo-port", "8472"}} {
		if out, err := h.run(nil, append([]string{"--update-options"}, bad...)...); err == nil {
			t.Fatalf("%v accepted: %s", bad, out)
		}
	}
	if out, err := h.run(nil, "--update-options", "--network-probes", "--network-echo-port", "8472"); err != nil {
		t.Fatal(out, err)
	}
	if install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf"); !strings.Contains(install, " -network-probes -network-echo-port 8472") {
		t.Fatalf("install.conf:\n%s", install)
	}
	if out, err := h.run(nil, "--update-options", "--terminal"); err != nil {
		t.Fatal(out, err)
	}
	if install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf"); strings.Contains(install, "network-") {
		t.Fatalf("install.conf keeps the probes:\n%s", install)
	}
}

// TestInstallUpdateOptionsJump: --jump with its ports and networks is set
// exactly like the other options, is removed when not given again, and
// values that are not ports or networks are refused before anything
// changes.
func TestInstallUpdateOptionsJump(t *testing.T) {
	h := newInstallHost(t)
	const prefix = "ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}"
	h.write("etc/systemd/system/wemanageit-agent.service.d/install.conf", "[Service]\nExecStart=\n"+prefix+" -uptime\n")
	if out, err := h.run(nil, "--update-options", "--uptime", "--jump", "--jump-ports", "22,2222", "--jump-networks", "10.20.0.0/16"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	install := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	if !strings.Contains(install, prefix+" -uptime -jump -jump-ports 22,2222 -jump-networks 10.20.0.0/16\n") {
		t.Fatalf("on:\n%s", install)
	}
	if out, err := h.run(nil, "--update-options", "--uptime"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	install = h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf")
	if !strings.Contains(install, prefix+" -uptime\n") || strings.Contains(install, "jump") {
		t.Fatalf("off:\n%s", install)
	}
	for _, bad := range [][]string{
		{"--jump", "--jump-ports", "22;reboot"},
		{"--jump", "--jump-networks", "10.0.0.0/8 -terminal"},
		{"--jump-ports", "22"},
	} {
		if out, err := h.run(nil, append([]string{"--update-options"}, bad...)...); err == nil {
			t.Fatalf("%v accepted:\n%s", bad, out)
		}
		if got := h.read("etc/systemd/system/wemanageit-agent.service.d/install.conf"); got != install {
			t.Fatalf("%v changed install.conf:\n%s", bad, got)
		}
	}
}

// A workstation's profile and what it shares are kept by an upgrade; the
// remote assistance option is on only when it is named, as every option
// that lets Core do something is.
func TestInstallWorkstation(t *testing.T) {
	h := newInstallHost(t)
	conf := "etc/systemd/system/wemanageit-agent.service.d/install.conf"
	step := func(want string, assist bool, args ...string) {
		t.Helper()
		out, err := h.run(nil, append([]string{"--update-options"}, args...)...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		if got := h.read(conf); !strings.Contains(got, want) || strings.Contains(got, " -remote-assistance") != assist {
			t.Fatalf("%v: install.conf:\n%s", args, got)
		}
	}
	step(" -profile workstation -share packages,services", true, "--profile", "workstation", "--share", "packages,services", "--remote-assistance")
	step(" -profile workstation -share packages,services", false, "--uptime")
	step(" -profile workstation -share none", false, "--share", "none")
	for _, bad := range [][]string{{"--profile", "phone"}, {"--share", "packages;id"}, {"--share", "screen"}, {"--share", "$(id)"}} {
		if out, err := h.run(nil, append([]string{"--update-options"}, bad...)...); err == nil {
			t.Fatalf("%v accepted:\n%s", bad, out)
		}
	}
}
