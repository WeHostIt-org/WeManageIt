package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/releasekey"
)

// Windows computers run the agent as a service too. The command downloads
// install.ps1 from Core and runs it from memory, so no script file is left
// and the computer's script policy does not stop it; the script checks the
// agent's signed release and starts the agent's own installer
// (internal/winagent).

const methodWindows = agentprotocol.InstallWindows

//go:embed install.ps1
var windowsScript []byte

// agentDir holds the agent binaries.
func (m *Module) agentDir() string {
	if m.AgentDir != "" {
		return m.AgentDir
	}
	return os.Getenv("AGENT_DIR")
}

var sumLine = regexp.MustCompile(`^([0-9a-f]{64}) [ *](\S+)$`)

// windowsChecksums are the digests of the Windows agents in AGENT_DIR, from
// the list built with them, by platform.
func (m *Module) windowsChecksums() map[string]string {
	out := map[string]string{}
	dir := m.agentDir()
	if dir == "" {
		return out
	}
	raw, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := sumLine.FindStringSubmatch(strings.TrimSpace(line))
		if f == nil {
			continue
		}
		for name, file := range installPlatforms {
			if file == f[2] && strings.HasPrefix(name, "windows-") {
				out[name] = f[1]
			}
		}
	}
	return out
}

// windowsInstallers are the addresses of the MSIs this Core has, by
// architecture.
func (m *Module) windowsInstallers(core string) map[string]string {
	out, sums := map[string]string{}, m.windowsChecksums()
	for _, arch := range []string{"amd64", "arm64"} {
		if sums["windows-"+arch+"-msi"] != "" {
			out[arch] = core + "/agent/v1/download/windows-" + arch + "-msi"
		}
	}
	return out
}

// pinnedAnchor is the fingerprint of Core's own authority for an agent to
// pin (-ca-fingerprint), or "" when the command pins none either.
func (m *Module) pinnedAnchor(ctx context.Context, caHash string) string {
	if caHash == "" {
		return ""
	}
	for rest := []byte(m.coreCA(ctx)); ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return ""
		}
		if cert, err := x509.ParseCertificate(block.Bytes); err == nil && cert.IsCA {
			sum := sha256.Sum256(cert.Raw)
			return hex.EncodeToString(sum[:])
		}
	}
}

// windowsInstaller is install.ps1 as this Core serves it: with a fork's
// release key, and the checksums of the agents it has. It ends without a
// line break, because the command joins the lines again and compares the
// digest of that.
func (m *Module) windowsInstaller() []byte {
	script := bytes.TrimRight(bytes.ReplaceAll(windowsScript, []byte("\r\n"), []byte("\n")), "\n")
	if key := strings.TrimSpace(os.Getenv(releasekey.Env)); key != "" && !strings.Contains(key, "'") {
		if _, err := releasekey.Parse([]byte(key)); err == nil {
			const marker = "$releaseKey = '"
			start := bytes.Index(script, []byte(marker)) + len(marker)
			end := start + bytes.IndexByte(script[start:], '\'')
			script = slices.Concat(script[:start], []byte(strings.ReplaceAll(key, "\r\n", "\n")), script[end:])
		}
	}
	sums, pairs := m.windowsChecksums(), []string{}
	for _, name := range []string{"windows-amd64", "windows-arm64"} {
		if sums[name] != "" {
			pairs = append(pairs, "'"+name+"' = '"+sums[name]+"'")
		}
	}
	return bytes.Replace(script, []byte("$checksums = @{}"), []byte("$checksums = @{ "+strings.Join(pairs, "; ")+" }"), 1)
}

// serveWindowsScript serves the Windows installer. Like install.sh it
// holds no secrets.
func (m *Module) serveWindowsScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(m.windowsInstaller())
}

// psQuote makes s one single-quoted PowerShell string. PowerShell takes the
// curly single quotes for the straight one, so they are doubled too.
func psQuote(s string) string {
	return "'" + strings.NewReplacer("'", "''", "\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019", "\u201a", "\u201a\u201a", "\u201b", "\u201b\u201b").Replace(s) + "'"
}

// windowsCommand is the PowerShell command that runs the installer with
// args. With caHash, the digest of Core's own authority, Windows does not
// trust Core's certificate: then the command names the digest of the script
// itself, and runs nothing else.
func (m *Module) windowsCommand(core, caHash, token string, args []string) (string, bool) {
	var b strings.Builder
	if token != "" {
		b.WriteString("$env:" + keyVariable + " = " + psQuote(token) + "; ")
	}
	all := append([]string{"--core", core}, args...)
	insecure := ""
	if caHash != "" {
		insecure = "k"
		all = append([]string{"--core", core, "--ca-sha256", caHash}, args...)
	}
	b.WriteString("$s = (curl.exe -fsSL" + insecure + " " + psQuote(core+"/agent/v1/install.ps1") + ") -join \"`n\"; ")
	run := "& ([scriptblock]::Create($s))"
	for _, a := range all {
		run += " " + psQuote(a)
	}
	if caHash == "" {
		b.WriteString("if ($s) { " + run + " }")
		return b.String(), false
	}
	sum := sha256.Sum256(m.windowsInstaller())
	b.WriteString("$h = -join ([Security.Cryptography.SHA256]::Create().ComputeHash([Text.Encoding]::UTF8.GetBytes($s)) | % { $_.ToString('x2') }); " +
		"if ($h -eq '" + hex.EncodeToString(sum[:]) + "') { " + run + " } else { Write-Error 'The installer is not the one this command names. Nothing was run.' }")
	return b.String(), true
}

// pinnedCA is the digest of Core's own authority when public ones do not
// trust Core's certificate, otherwise "".
func (m *Module) pinnedCA(ctx context.Context, core string) string {
	ca := m.coreCA(ctx)
	if ca == "" {
		return ""
	}
	if _, public := m.installTrust(ctx, core); public {
		return ""
	}
	sum := sha256.Sum256([]byte(ca))
	return hex.EncodeToString(sum[:])
}

// windowsRefused are the agent options that are for Linux, by name.
var windowsRefused = map[string]string{
	"machine-backups": "Machine Images", "builds": "Image Builds", "projects": "Git Stack Files", "compliance-tools": "Compliance Tools",
	"file-connector": "LAN File Sharing", "remote-assistance": "Remote Assistance", "docker-restricted": "Restrict Docker",
}

// windowsOptions separates the options a Windows agent has from the others.
func windowsOptions(want []string) (have, unavailable []string) {
	have, unavailable = []string{}, []string{}
	for _, o := range want {
		if windowsRefused[o] != "" {
			unavailable = append(unavailable, o)
		} else {
			have = append(have, o)
		}
	}
	return have, unavailable
}

// checkWindows refuses what a Windows agent cannot do, and names that its
// command line could not carry.
func (in *installInput) checkWindows() error {
	if strings.ContainsAny(in.Name, `"\`) {
		return errors.New("A Windows computer's name here has no quotes or backslashes")
	}
	for id, on := range map[string]bool{"machine-backups": in.MachineBackups, "builds": in.Builds, "projects": in.Projects, "compliance-tools": in.ComplianceTools,
		"file-connector": in.FileConnector, "remote-assistance": in.RemoteAssistance,
		"terminal": in.Terminal, "os-updates": in.OSUpdates, "host-scripts": in.HostScripts} {
		if on && windowsRefused[id] != "" {
			return errors.New(windowsRefused[id] + " is not available on Windows")
		}
	}
	return nil
}

// windowsArgs are the installer's arguments for the request.
func (in *installInput) windowsArgs(systemRoots bool) []string {
	args := []string{}
	if in.Name != "" {
		args = append(args, "--name", in.Name)
	}
	for _, f := range []struct {
		flag string
		on   bool
	}{{"--backups", in.Backups}, {"--host-management", in.HostManagement}, {"--terminal", in.Terminal}, {"--os-updates", in.OSUpdates}, {"--host-scripts", in.HostScripts},
		{"--uptime", in.Uptime}, {"--network-probes", in.NetworkProbes}, {"--backup-commands", in.BackupCommands}, {"--plugin-relay", in.PluginRelay}, {"--system-roots", systemRoots},
		// The tunnel that SSH Logins use on Linux reaches Remote Desktop here.
		{"--remote-desktop", in.SSHCertificates}, {"--firewall-rules", in.FirewallRules}} {
		if f.on {
			args = append(args, f.flag)
		}
	}
	if in.NetworkProbes && in.NetworkEchoPort > 0 {
		args = append(args, "--network-echo-port", strconv.Itoa(in.NetworkEchoPort))
	}
	if in.Profile == agentprotocol.ProfileWorkstation {
		args = append(args, "--profile", in.Profile)
		if in.Shares != nil {
			shares, _ := agentprotocol.ParseShares(strings.Join(in.Shares, ","))
			list := strings.Join(shares, ",")
			if list == "" {
				list = "none"
			}
			args = append(args, "--share", list)
		}
	}
	return args
}
