package agents

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"wemanageit/internal/platform"
	"wemanageit/internal/version"
)

// installScript enrolls a Linux host: it installs the agent as a systemd
// service (with a binary downloaded from Core) or as a Docker container,
// writes the onboarding key and waits for the agent to enrol.
//
//go:embed install.sh
var installScript []byte

// DefaultAgentImage is the agent image the Docker install method runs,
// tagged with Core's release version (latest for development builds).
const DefaultAgentImage = "registry.wehostit.org/wehostit_staff/wemanageit/agent"

// installPlatforms are the agent binaries Core serves to the install script.
var installPlatforms = map[string]bool{"linux-amd64": true, "linux-arm64": true, "linux-arm": true}

var release = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// agentImage is the image the Docker method runs: WMI_AGENT_IMAGE when set,
// otherwise the default image at Core's version.
func agentImage() string {
	if image := os.Getenv("WMI_AGENT_IMAGE"); image != "" {
		return image
	}
	if release.MatchString(version.Version) {
		return DefaultAgentImage + ":" + version.Version
	}
	return DefaultAgentImage + ":latest"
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
	_, _ = w.Write(installScript)
}

// serveAgentBinary serves the agent binary for a Linux platform from
// AGENT_DIR, where the Core image keeps one per supported architecture.
func (m *Module) serveAgentBinary(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("platform")
	dir := m.AgentDir
	if dir == "" {
		dir = os.Getenv("AGENT_DIR")
	}
	// SHA256SUMS, built with the binaries, is what install.sh checks them by.
	file := "wemanageit-agent-" + name
	if name == "SHA256SUMS" {
		file = name
	}
	if (!installPlatforms[name] && name != "SHA256SUMS") || dir == "" {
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
	http.ServeFile(w, r, path)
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
	var in struct {
		Name, Core, Method                                        string
		Tags                                                      []string
		Hours                                                     int
		HostManagement, Backups, MachineBackups, Builds, Terminal bool
		// Uptime runs uptime checks for Status (-uptime).
		Uptime bool
		// Kernel and Initrd are a live system's for the recovery method's
		// iPXE script.
		Kernel, Initrd string
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Name) > 80 || !printable(in.Name) || !validTags(in.Tags) {
		platform.Error(w, 400, "Use a name of up to 80 characters and up to 20 tags of 40 characters")
		return
	}
	if in.Method != "systemd" && in.Method != "docker" && in.Method != "recovery" {
		platform.Error(w, 400, "Choose the systemd, docker or recovery install method")
		return
	}
	if in.Method == "docker" && in.Terminal {
		platform.Error(w, 400, "Host shells need the systemd service; in a container they open inside the agent container")
		return
	}
	if in.Method == "recovery" {
		for _, u := range []string{in.Kernel, in.Initrd} {
			if p, err := url.Parse(u); u != "" && (err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" || strings.ContainsAny(u, " \r\n")) {
				platform.Error(w, 400, "Give the live system's kernel and initrd as http or https addresses")
				return
			}
		}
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
		platform.Error(w, 400, "The install command can stay valid for 1–168 hours")
		return
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	// The public URL set in Settings wins over the address the browser used.
	var public string
	_ = m.DB.QueryRow(r.Context(), `SELECT public_url FROM auth_settings`).Scan(&public)
	core := strings.TrimRight(public, "/")
	if core == "" {
		core = strings.TrimRight(strings.TrimSpace(in.Core), "/")
	}
	if !httpsOrigin(core) {
		platform.Error(w, 400, "Agents connect to Core over HTTPS: set Core's public HTTPS address in Settings or open Core over HTTPS")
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
		label = "any host"
	}
	keyName := "Install command: " + label
	if in.Method == "recovery" {
		keyName = "Recovery: " + label
	}
	id, expires := platform.ID(), time.Now().Add(time.Duration(in.Hours)*time.Hour)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO agent_keys(id,name,digest,tags,expires_at,max_uses) VALUES($1,$2,$3,$4,$5,1)`, id, keyName, digest(token), in.Tags, expires); err != nil {
		platform.Error(w, 500, "Could not save key")
		return
	}
	args := []string{"--core", quote(core), "--key", quote(token), "--method", in.Method}
	if in.Name != "" {
		args = append(args, "--name", quote(in.Name))
	}
	if in.Method == "docker" {
		args = append(args, "--image", quote(agentImage()))
	}
	if in.Method != "recovery" {
		for _, f := range []struct {
			flag string
			on   bool
		}{{"--backups", in.Backups && !in.MachineBackups}, {"--machine-backups", in.MachineBackups}, {"--builds", in.Builds}, {"--host-management", in.HostManagement}, {"--terminal", in.Terminal}, {"--uptime", in.Uptime}} {
			if f.on {
				args = append(args, f.flag)
			}
		}
	}
	command := "curl -fsSL " + quote(core+"/agent/v1/install.sh") + " | sudo sh -s -- " + strings.Join(args, " ")
	pinned := false
	if ca := m.coreCA(r.Context()); ca != "" {
		// Core's certificate is not publicly trusted: the command fetches
		// Core's authority, accepts it only with this exact digest, and
		// verifies everything after that (the script, the agent download and
		// the agent's connection) against it. Nothing is skipped silently.
		sum := sha256.Sum256([]byte(ca))
		hash := hex.EncodeToString(sum[:])
		command = `ca=$(mktemp) && curl -fsSLk -o "$ca" ` + quote(core+"/agent/v1/ca.pem") + ` && echo "` + hash + `  $ca" | sha256sum -c --quiet && ` +
			`curl -fsSL --cacert "$ca" ` + quote(core+"/agent/v1/install.sh") + ` | sudo sh -s -- --ca-file "$ca" --ca-sha256 ` + hash + " " + strings.Join(args, " ")
		pinned = true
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
		answer["ipxe"] = "#!ipxe\n# Boots a Debian live system that starts the WeManageIt recovery agent.\n" +
			"kernel " + kernel + " initrd=initrd.img boot=live components fetch=" + strings.TrimSuffix(kernel, "vmlinuz") + "filesystem.squashfs" +
			" live-config.hooks=" + core + "/agent/v1/recovery-hook.sh wmi.core=" + core + " wmi.key=" + token + " wmi.name=" + url.QueryEscape(in.Name) + "\n" +
			"initrd " + initrd + "\nboot\n"
	}
	platform.Audit(m.DB, r, "agent.key.create", id, "success")
	platform.JSON(w, 201, answer)
}

// recoveryHook is a live-config hook for netbooted recovery systems: it
// reads Core's address, the onboarding key and the name from the kernel
// command line and starts the recovery agent. It holds no secrets.
const recoveryHook = `#!/bin/sh
# WeManageIt recovery hook, run by live-config at boot (live-config.hooks=).
set -eu
core= key= name=
for word in $(cat /proc/cmdline); do
	case "$word" in
	wmi.core=*) core=${word#wmi.core=} ;;
	wmi.key=*) key=${word#wmi.key=} ;;
	wmi.name=*) name=$(printf '%b' "$(printf '%s' "${word#wmi.name=}" | sed 's/+/ /g; s/%/\x/g')") ;;
	esac
done
[ -n "$core" ] && [ -n "$key" ] || exit 0
( curl -fsSL "$core/agent/v1/install.sh" | sh -s -- --method recovery --core "$core" --key "$key" ${name:+--name "$name"} >/var/log/wemanageit-recovery.log 2>&1 & )
`

// serveRecoveryHook serves the netboot hook that starts a recovery agent.
func (m *Module) serveRecoveryHook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(recoveryHook))
}
