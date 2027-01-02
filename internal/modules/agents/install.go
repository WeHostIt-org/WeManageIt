package agents

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/origin"
	"wemanageit/internal/platform"
	"wemanageit/internal/releasekey"
	"wemanageit/internal/version"
	"wemanageit/internal/winagent"
)

// installScript enrolls a Linux host: it installs the agent as a systemd
// service (with a binary downloaded from Core) or as a Docker container,
// writes the onboarding key and waits for the agent to enrol.
//
//go:embed install.sh
var installScript []byte

// installPlatforms are the agent binaries Core serves to the install
// scripts, and their files in AGENT_DIR.
var installPlatforms = map[string]string{"linux-amd64": "wemanageit-agent-linux-amd64", "linux-arm64": "wemanageit-agent-linux-arm64", "linux-arm": "wemanageit-agent-linux-arm",
	"windows-amd64": "wemanageit-agent-windows-amd64.exe", "windows-arm64": "wemanageit-agent-windows-arm64.exe",
	"windows-amd64-msi": "wemanageit-agent-windows-amd64.msi", "windows-arm64-msi": "wemanageit-agent-windows-arm64.msi"}

var release = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// agentImage is the image the Docker method runs: WMI_AGENT_IMAGE when set,
// otherwise this build's image at Core's version, or "" when the build names
// no registry (internal/origin).
func agentImage() string {
	if image := os.Getenv("WMI_AGENT_IMAGE"); image != "" {
		return image
	}
	if release.MatchString(version.Version) {
		return origin.Image("agent", version.Version)
	}
	return origin.Image("agent", "latest")
}

// quote makes s one single-quoted shell word.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// httpsOrigin reports whether raw is an HTTPS origin the agent accepts.
func httpsOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/")
}

func printable(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// serveInstallScript serves the installer. It holds no secrets: the command
// from createInstall passes the Core address and onboarding key to it.
func (m *Module) serveInstallScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(scriptWithKey(installScript, os.Getenv(releasekey.Env)))
}

// scriptWithKey puts the release key a fork sets with
// WMI_RELEASE_PUBLIC_KEY (PEM) in the installer, in place of the built-in
// key it carries, so the script checks that fork's releases. Without the
// variable, or with one that is not a key, the script is served unchanged:
// the same bytes as install.sh in the repository at Core's version.
func scriptWithKey(script []byte, override string) []byte {
	override = strings.TrimSpace(override)
	if override == "" {
		return script
	}
	if _, err := releasekey.Parse([]byte(override)); err != nil || strings.Contains(override, "'") {
		return script
	}
	const marker = "\nrelease_key='"
	start := bytes.Index(script, []byte(marker))
	if start < 0 {
		return script
	}
	start += len(marker)
	end := bytes.IndexByte(script[start:], '\'')
	if end < 0 {
		return script
	}
	out := append([]byte{}, script[:start]...)
	out = append(out, override...)
	return append(out, script[start+end:]...)
}

// serveAgentBinary serves the agent binary for a platform from
// AGENT_DIR, where the Core image keeps one per supported architecture.
func (m *Module) serveAgentBinary(w http.ResponseWriter, r *http.Request) {
	name, dir := r.PathValue("platform"), m.agentDir()
	if name == "manifest.json" || name == "manifest.sig" {
		m.serveReleaseManifest(w, r, name)
		return
	}
	// SHA256SUMS, built with the binaries, is what install.sh checks them by
	// when it is told not to check the release signature.
	file := installPlatforms[name]
	if name == "SHA256SUMS" {
		file = name
	}
	if file == "" || dir == "" {
		platform.Error(w, 404, "This Core has no agent binary for that platform; install the agent as a Docker container or follow docs/AGENT-SETUP.md")
		return
	}
	path := filepath.Join(dir, file)
	if _, err := os.Stat(path); err != nil {
		platform.Error(w, 404, "This Core has no agent binary for that platform; install the agent as a Docker container or follow docs/AGENT-SETUP.md")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasSuffix(file, ".msi") {
		w.Header().Set("Content-Disposition", `attachment; filename="`+file+`"`)
	}
	http.ServeFile(w, r, path)
}

// serveReleaseManifest serves the signed manifest of the release Core runs
// (manifest.json) or its signature (manifest.sig, base64), next to the
// agent binaries. install.sh verifies the signature with the release key it
// carries and checks the agent's SHA-256 against the manifest, so a Core or
// connection that serves another binary cannot make it install one. A
// development build, or a Core that has not found its release, answers 404
// and says why.
func (m *Module) serveReleaseManifest(w http.ResponseWriter, r *http.Request, name string) {
	if m.ReleaseManifest == nil {
		platform.Error(w, 404, "This Core serves no signed release manifest")
		return
	}
	manifest, signature, err := m.ReleaseManifest(r.Context())
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if name == "manifest.sig" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(signature + "\n"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(manifest)
}

// installInput is what an install command is made for: the Server's name and
// tags, the method, how long the command works and the agent's options.
type installInput struct {
	Name, Core, Method                                        string
	Tags                                                      []string
	Hours                                                     int
	HostManagement, Backups, MachineBackups, Builds, Terminal bool
	// OSUpdates allows package upgrades and restarts from remediation
	// runs (-os-updates, with host management; systemd only).
	OSUpdates bool
	// HostScripts allows Host Scripts, run as root (-host-scripts;
	// systemd only). Other users are set on the server with
	// --host-script-users.
	HostScripts bool
	// Uptime runs uptime checks for Status (-uptime).
	Uptime bool
	// NetworkProbes measures the network for Network Quality
	// (-network-probes); NetworkEchoPort also answers UDP echoes.
	NetworkProbes   bool
	NetworkEchoPort int
	// SSHCertificates lets sshd trust the SSH Login certificates Core
	// issues through step-ca (--ssh-certificates; systemd only).
	SSHCertificates bool
	// FirewallRules lets WeManageIt write its own Windows Firewall rules
	// (-firewall-manage; Windows only).
	FirewallRules bool
	// BackupCommands (hooks and command sources), PluginRelay, and,
	// with the systemd service only, Projects (Git Stack files),
	// ComplianceTools (Lynis, OpenSCAP and kube-bench as root) and
	// FileConnector (an NFS LAN connector), as Change Agent Options
	// names them.
	BackupCommands, PluginRelay, Projects, ComplianceTools, FileConnector bool
	// Kernel, Initrd and Squashfs are a live system's for the recovery
	// method's iPXE script, all HTTPS (the squashfs defaults to
	// filesystem.squashfs next to the kernel).
	Kernel, Initrd, Squashfs string
	// RestoreJob binds a recovery key to the restore it is for.
	RestoreJob string
	// AutoApprove lets the server receive work without an
	// administrator's approval (never for recovery servers).
	AutoApprove bool
	// DockerRestricted keeps the agent from giving Core the host
	// through Docker (-docker-restricted, Security 18). New installs
	// get it unless it is false, which adds --no-docker-restricted.
	DockerRestricted *bool
	// ForTenant dedicates the server to one tenant, for good.
	ForTenant int64
	// Profile is server (when empty) or workstation, Shares what a
	// workstation shows Core beyond the basics, and RemoteAssistance
	// lets Core ask the person at it to share their screen
	// (docs/DEVICES.md; systemd only).
	Profile          string
	Shares           []string
	RemoteAssistance bool
}

// checkInstall checks an install request, fills in its defaults and returns
// the address agents use for Core.
func (m *Module) checkInstall(ctx context.Context, in *installInput) (string, error) {
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Name) > 80 || !printable(in.Name) || !validTags(in.Tags) {
		return "", errors.New("Use a name of up to 80 characters and up to 20 tags of 40 characters")
	}
	if in.Method != "systemd" && in.Method != "docker" && in.Method != "recovery" && in.Method != methodWindows {
		return "", errors.New("Choose the systemd, docker, recovery or windows install method")
	}
	if in.Method == methodWindows {
		if err := in.checkWindows(); err != nil {
			return "", err
		}
	}
	if in.NetworkEchoPort < 0 || in.NetworkEchoPort > 65535 || (in.NetworkEchoPort > 0 && !in.NetworkProbes) {
		return "", errors.New("The network echo port is a port from 1 to 65535, with network probes on")
	}
	if in.FirewallRules && in.Method != methodWindows {
		return "", errors.New("The option Firewall Rules is for Windows; on Linux, start the agent with -firewall-manage")
	}
	if in.Method == "docker" && in.OSUpdates {
		return "", errors.New("OS updates need the systemd service")
	}
	if in.Method == "docker" && in.HostScripts {
		return "", errors.New("Host Scripts need the systemd service; in a container they would run inside the agent container")
	}
	if in.Method == "docker" && in.Terminal {
		return "", errors.New("Host shells need the systemd service; in a container they open inside the agent container")
	}
	if in.Profile == "" {
		in.Profile = agentprotocol.ProfileServer
	}
	if _, bad := agentprotocol.ParseShares(strings.Join(in.Shares, ",")); in.Profile != agentprotocol.ProfileServer && in.Profile != agentprotocol.ProfileWorkstation || bad != "" {
		return "", errors.New("The profile is server or workstation, and a workstation shares only what docs/DEVICES.md lists")
	}
	if (in.Profile == agentprotocol.ProfileWorkstation || in.RemoteAssistance) && in.Method != "systemd" && in.Method != methodWindows {
		return "", errors.New("Workstations and remote assistance need the systemd service")
	}
	if in.Method == "recovery" {
		// iPXE checks HTTPS certificates but has no way to check a digest of
		// a plain HTTP download, and whatever kernel boots runs the agent
		// that receives restore secrets: only HTTPS is accepted.
		for _, u := range []string{in.Kernel, in.Initrd, in.Squashfs} {
			if p, err := url.Parse(u); u != "" && (err != nil || p.Scheme != "https" || p.Host == "" || p.User != nil || strings.ContainsAny(u, " \r\n\"'`$\\;")) {
				return "", errors.New("Give the live system's kernel, initrd and squashfs as https addresses")
			}
		}
		if len(in.RestoreJob) > 64 || strings.ContainsFunc(in.RestoreJob, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' }) {
			return "", errors.New("Invalid restore job")
		}
		in.AutoApprove = false
		if in.Name == "" {
			in.Name = "recovery-" + time.Now().UTC().Format("20060102-1504")
		}
		if !slices.Contains(in.Tags, "recovery") && len(in.Tags) < 20 {
			in.Tags = append(in.Tags, "recovery")
		}
		in.Hours = min(max(in.Hours, 0), 24)
		if in.Hours == 0 {
			in.Hours = 4
		}
	}
	if in.Hours == 0 {
		in.Hours = 24
	}
	if in.Hours < 1 || in.Hours > 168 {
		return "", errors.New("The install command can stay valid for 1–168 hours")
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	// The public URL set in Settings wins over the address the browser used.
	var public string
	_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
	core := strings.TrimRight(public, "/")
	if core == "" {
		core = strings.TrimRight(strings.TrimSpace(in.Core), "/")
	}
	if !httpsOrigin(core) {
		return "", errors.New("Agents connect to Core over HTTPS: set Core's public HTTPS address in Settings or open Core over HTTPS")
	}
	return core, nil
}

// createInstall creates a single-use onboarding key and the command that
// installs and enrols an agent with it on a Linux host. The recovery
// method runs the agent in a live system booted on a machine to restore,
// tagged recovery; it also answers an iPXE script for netbooting a live
// system that starts it (see docs/design/backup-sources-and-restore.md).
func (m *Module) createInstall(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in installInput
	if !platform.Decode(w, r, &in) {
		return
	}
	core, err := m.checkInstall(r.Context(), &in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.keyTenant(r.Context(), in.ForTenant); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Method == methodWindows && len(m.windowsChecksums()) == 0 {
		platform.Error(w, 409, "This Core has no Windows agent. Core's own image has it; a Core that was built another way needs the agents in AGENT_DIR (docs/AGENT-SETUP.md)")
		return
	}
	image := agentImage()
	if in.Method == "docker" && image == "" {
		platform.Error(w, 409, "Core does not know which agent image to install. Set WMI_AGENT_IMAGE on Core to your registry's agent image, or choose the system service.")
		return
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		platform.Error(w, 500, "Could not generate key")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(key)
	label := in.Name
	if label == "" {
		label = "Any Host"
	}
	keyName := "Install Command: " + label
	if in.Method == "recovery" {
		keyName = "Recovery: " + label
	}
	id, expires := platform.ID(), time.Now().Add(time.Duration(in.Hours)*time.Hour)
	// The key enrols one server: the named one when a name is given, of the
	// kind the method installs, for the restore job a recovery key is for.
	purpose := ""
	if in.Method == "recovery" {
		purpose = "recovery"
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO agent_keys(id,name,digest,tags,expires_at,max_uses,auto_approve,server_name,server_kind,purpose,restore_job,uptime,profile,for_tenant) VALUES($1,$2,$3,$4,$5,1,$6,$7,'docker',$8,$9,$10,$11,NULLIF($12::bigint,0))`,
		id, keyName, digest(token), in.Tags, expires, in.AutoApprove, in.Name, purpose, in.RestoreJob, in.Uptime && in.Method != "recovery", in.Profile, in.ForTenant); err != nil {
		platform.Error(w, 500, "Could not save key")
		return
	}
	// The key goes to the script in the environment, never on a command
	// line, where ps shows it to every user: a variable assignment is a
	// shell builtin, and sudo passes the variable on. The leading space
	// keeps the line out of shell history where HISTCONTROL ignores it.
	env := " export " + keyVariable + "=" + quote(token) + "; "
	sudo := "sudo --preserve-env=" + keyVariable + " sh -s --"
	args := []string{"--core", quote(core), "--method", in.Method}
	if in.Name != "" {
		args = append(args, "--name", quote(in.Name))
	}
	if in.Method == "docker" {
		args = append(args, "--image", quote(image))
	}
	if in.Method != "recovery" {
		for _, f := range []struct {
			flag string
			on   bool
		}{{"--backups", in.Backups && !in.MachineBackups}, {"--machine-backups", in.MachineBackups}, {"--builds", in.Builds}, {"--host-management", in.HostManagement}, {"--terminal", in.Terminal}, {"--os-updates", in.OSUpdates}, {"--host-scripts", in.HostScripts}, {"--uptime", in.Uptime}, {"--network-probes", in.NetworkProbes}, {"--network-echo-port " + strconv.Itoa(in.NetworkEchoPort), in.NetworkProbes && in.NetworkEchoPort > 0}, {"--ssh-certificates", in.SSHCertificates && in.Method == "systemd"},
			{"--backup-commands", in.BackupCommands}, {"--plugin-relay", in.PluginRelay}, {"--projects", in.Projects && in.Method == "systemd"}, {"--compliance-tools", in.ComplianceTools && in.Method == "systemd"}, {"--file-connector nfs", in.FileConnector && in.Method == "systemd"}} {
			if f.on {
				args = append(args, f.flag)
			}
		}
		if in.Profile == agentprotocol.ProfileWorkstation {
			args = append(args, "--profile", in.Profile)
			// Nothing chosen leaves the agent's own default.
			if in.Shares != nil {
				shares, _ := agentprotocol.ParseShares(strings.Join(in.Shares, ","))
				list := strings.Join(shares, ",")
				if list == "" {
					list = "none"
				}
				args = append(args, "--share", list)
			}
		}
		if in.RemoteAssistance {
			args = append(args, "--remote-assistance")
		}
		if in.DockerRestricted != nil && !*in.DockerRestricted {
			args = append(args, "--no-docker-restricted")
		}
	}
	// When the address answers with a publicly trusted certificate (a proxy
	// in front of Core, say), the plain command verifies it, and the agent
	// also trusts the system's authorities: otherwise it pins the authority
	// Core sends at enrolment and refuses that certificate.
	systemRoots, publicCert := false, false
	if in.Method != "recovery" {
		systemRoots, publicCert = m.installTrust(r.Context(), core)
	}
	if systemRoots {
		args = append(args, "--system-roots")
	}
	command := env + "curl -fsSL " + quote(core+"/agent/v1/install.sh") + " | " + sudo + " " + strings.Join(args, " ")
	pinned, caHash := false, ""
	if ca := m.coreCA(r.Context()); ca != "" && !publicCert {
		// Core's certificate is not publicly trusted: the command fetches
		// Core's authority, accepts it only with this exact digest, and
		// verifies everything after that (the script, the agent download and
		// the agent's connection) against it. Nothing is skipped silently.
		sum := sha256.Sum256([]byte(ca))
		hash := hex.EncodeToString(sum[:])
		command = env + `ca=$(mktemp) && curl -fsSLk -o "$ca" ` + quote(core+"/agent/v1/ca.pem") + ` && echo "` + hash + `  $ca" | sha256sum -c --quiet && ` +
			`curl -fsSL --cacert "$ca" ` + quote(core+"/agent/v1/install.sh") + ` | ` + sudo + ` --ca-file "$ca" --ca-sha256 ` + hash + " " + strings.Join(args, " ")
		pinned, caHash = true, hash
	}
	if in.Method == methodWindows {
		command, pinned = m.windowsCommand(core, caHash, token, in.windowsArgs(systemRoots))
	}
	answer := map[string]any{"keyId": id, "command": command, "expiresAt": expires, "core": core, "name": in.Name, "pinnedAuthority": pinned}
	if in.Method == "recovery" {
		kernel, initrd := in.Kernel, in.Initrd
		if kernel == "" {
			kernel = "https://live.example.org/live/vmlinuz"
		}
		if initrd == "" {
			initrd = "https://live.example.org/live/initrd.img"
		}
		squashfs := in.Squashfs
		if squashfs == "" {
			squashfs = strings.TrimSuffix(kernel, "vmlinuz") + "filesystem.squashfs"
		}
		// The key is on the kernel command line, readable on the booted
		// system; it is single-use, expires within hours, is bound to this
		// server name and restore job, and the server it enrols waits for an
		// administrator to compare its fingerprint before any restore
		// secret is sent. wmi.ca pins Core's authority for the hook's
		// downloads when Core's certificate is not publicly trusted.
		pin := ""
		if caHash != "" {
			pin = " wmi.ca=" + caHash
		}
		answer["ipxe"] = "#!ipxe\n# Boots a Debian live system that starts the WeManageIt recovery agent.\n" +
			"kernel " + kernel + " initrd=initrd.img boot=live components fetch=" + squashfs +
			" live-config.hooks=" + core + "/agent/v1/recovery-hook.sh wmi.core=" + core + pin + " wmi.key=" + token + " wmi.name=" + url.QueryEscape(in.Name) + "\n" +
			"initrd " + initrd + "\nboot\n"
	}
	if in.Method == methodWindows {
		// The same key for the MSI, for people who would rather open a file
		// and for software distribution.
		if installers := m.windowsInstallers(core); len(installers) > 0 {
			answer["installers"] = installers
			answer["code"] = winagent.Code{Core: core, Key: token, Anchor: m.pinnedAnchor(r.Context(), caHash), Options: in.windowsArgs(systemRoots)}.String()
		}
	}
	platform.Audit(m.DB, r, "agent.key.create", id, "success")
	platform.JSON(w, 201, answer)
}

// keyVariable carries the onboarding key to install.sh in its environment.
const keyVariable = "WMI_ONBOARDING_KEY"

// recoveryHook is a live-config hook for netbooted recovery systems: it
// reads Core's address, the onboarding key, the name and the digest of
// Core's authority (wmi.ca, when Core's certificate is not publicly
// trusted) from the kernel command line and starts the recovery agent. With
// wmi.ca, Core's authority is downloaded once and checked against it, and
// everything after is verified against that authority. The agent's output,
// with the identity fingerprint the administrator compares before approving
// the server, also goes to the console. It holds no secrets.
const recoveryHook = `#!/bin/sh
# WeManageIt recovery hook, run by live-config at boot (live-config.hooks=).
set -eu
core= key= name= ca=
for word in $(cat /proc/cmdline); do
	case "$word" in
	wmi.core=*) core=${word#wmi.core=} ;;
	wmi.key=*) key=${word#wmi.key=} ;;
	wmi.ca=*) ca=${word#wmi.ca=} ;;
	wmi.name=*) name=$(printf '%b' "$(printf '%s' "${word#wmi.name=}" | sed 's/+/ /g; s/%/\x/g')") ;;
	esac
done
[ -n "$core" ] && [ -n "$key" ] || exit 0
case "$core" in https://*) ;; *) echo "WeManageIt: wmi.core must be an https address" >/dev/console; exit 1 ;; esac
pem=/run/wemanageit-core-ca.pem
set --
if [ -n "$ca" ]; then
	case "$ca" in *[!0-9a-f]*) echo "WeManageIt: wmi.ca must be a SHA-256 digest" >/dev/console; exit 1 ;; esac
	curl -fsSLk -o "$pem" "$core/agent/v1/ca.pem"
	if ! echo "$ca  $pem" | sha256sum -c --quiet; then
		echo "WeManageIt: Core's certificate authority does not match wmi.ca; not starting the recovery agent" >/dev/console
		exit 1
	fi
	set -- --ca-file "$pem" --ca-sha256 "$ca"
fi
script=/run/wemanageit-install.sh
if [ -n "$ca" ]; then
	curl -fsSL --cacert "$pem" -o "$script" "$core/agent/v1/install.sh"
else
	curl -fsSL -o "$script" "$core/agent/v1/install.sh"
fi
( WMI_ONBOARDING_KEY="$key" sh "$script" --method recovery --core "$core" "$@" ${name:+--name "$name"} 2>&1 | tee /dev/console >/var/log/wemanageit-recovery.log & )
`

// serveRecoveryHook serves the netboot hook that starts a recovery agent.
func (m *Module) serveRecoveryHook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(recoveryHook))
}
