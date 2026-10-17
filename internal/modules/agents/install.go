package agents

import (
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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
	if !installPlatforms[name] || dir == "" {
		platform.Error(w, 404, "This Core has no agent binary for that platform; install the agent as a Docker container or follow docs/AGENT-SETUP.md")
		return
	}
	path := filepath.Join(dir, "wemanageit-agent-"+name)
	if _, err := os.Stat(path); err != nil {
		platform.Error(w, 404, "This Core has no agent binary for that platform; install the agent as a Docker container or follow docs/AGENT-SETUP.md")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, path)
}

// createInstall creates a single-use onboarding key and the command that
// installs and enrols an agent with it on a Linux host.
func (m *Module) createInstall(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Name, Core, Method                        string
		Tags                                      []string
		Hours                                     int
		HostManagement, Backups, Builds, Terminal bool
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Name) > 80 || !printable(in.Name) || !validTags(in.Tags) {
		platform.Error(w, 400, "Use a name of up to 80 characters and up to 20 tags of 40 characters")
		return
	}
	if in.Method != "systemd" && in.Method != "docker" {
		platform.Error(w, 400, "Choose the systemd or docker install method")
		return
	}
	if in.Method == "docker" && in.Terminal {
		platform.Error(w, 400, "Host shells need the systemd service; in a container they open inside the agent container")
		return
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
	id, expires := platform.ID(), time.Now().Add(time.Duration(in.Hours)*time.Hour)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO agent_keys(id,name,digest,tags,expires_at,max_uses) VALUES($1,$2,$3,$4,$5,1)`, id, "Install command: "+label, digest(token), in.Tags, expires); err != nil {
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
	for _, f := range []struct {
		flag string
		on   bool
	}{{"--backups", in.Backups}, {"--builds", in.Builds}, {"--host-management", in.HostManagement}, {"--terminal", in.Terminal}} {
		if f.on {
			args = append(args, f.flag)
		}
	}
	command := "curl -fsSL " + quote(core+"/agent/v1/install.sh") + " | sudo sh -s -- " + strings.Join(args, " ")
	platform.Audit(m.DB, r, "agent.key.create", id, "success")
	platform.JSON(w, 201, map[string]any{"keyId": id, "command": command, "expiresAt": expires, "core": core})
}
