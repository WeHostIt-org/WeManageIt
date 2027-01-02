package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Change Agent Options (docs/AGENT-SETUP.md): the agent's opt-in options
// are set on the server, never by Core, so a compromised Core or
// administrator account cannot give itself more access to a server. Core
// only shows what the agent reports (agents.options, from the
// X-WMI-Agent-Options header) and writes the command an administrator runs
// on the server, as root, to change them: install.sh --update-options for
// the systemd service, or the flags to put in compose.yaml for a container.
// The command carries no key: --update-options works on an enrolled agent
// without one.

// agentOption is an option the dialog offers, by the agent flag it turns
// on (as agents report it), with the install.sh argument that sets it.
type agentOption struct {
	ID string
	// Arg is install.sh's argument; Off turns the option off, for options
	// --update-options keeps when they are not given (empty for options
	// it sets to exactly the ones given).
	Arg, Off string
	// Docker is the flag for a container's compose.yaml; empty when the
	// option needs the systemd service.
	Docker string
	// Windows is set for an option only the Windows service has.
	Windows bool
}

// agentOptions are in the order the command names them.
var agentOptions = []agentOption{
	{ID: "host-root", Arg: "--host-management", Docker: "-host-root=/host"},
	{ID: "backups", Arg: "--backups", Docker: "-backups"},
	{ID: "backup-commands", Arg: "--backup-commands", Off: "--no-backup-commands", Docker: "-backup-commands"},
	{ID: "machine-backups", Arg: "--machine-backups"},
	{ID: "builds", Arg: "--builds", Docker: "-builds"},
	{ID: "projects", Arg: "--projects", Off: "--no-projects"},
	{ID: "terminal", Arg: "--terminal"},
	{ID: "os-updates", Arg: "--os-updates"},
	// The users scripts may run as (-host-script-users) are kept by
	// --update-options; they are set on the server only.
	{ID: "host-scripts", Arg: "--host-scripts"},
	{ID: "compliance-tools", Arg: "--compliance-tools", Off: "--no-compliance-tools"},
	{ID: "uptime", Arg: "--uptime", Docker: "-uptime"},
	{ID: "network-probes", Arg: "--network-probes", Docker: "-network-probes"},
	{ID: "tunnel", Arg: "--ssh-certificates"},
	{ID: "file-connector", Arg: "--file-connector nfs"},
	{ID: "plugin-relay", Arg: "--plugin-relay", Off: "--no-plugin-relay", Docker: "-plugin-relay"},
	// Jumps (Remote Access) take their ports and networks from the
	// request's jumpPorts and jumpNetworks (jumpArgs).
	{ID: "jump", Arg: "--jump", Docker: "-jump"},
	// The person at the computer is asked every time (docs/DEVICES.md).
	{ID: "remote-assistance", Arg: "--remote-assistance"},
	{ID: "system-roots", Arg: "--system-roots", Docker: "-system-roots"},
	// On Linux it is set by hand (docs/FIREWALL.md).
	{ID: "firewall-manage", Arg: "--firewall-rules", Windows: true},
	{ID: "docker-restricted", Arg: "--docker-restricted", Off: "--no-docker-restricted", Docker: "-docker-restricted"},
}

// installMethod is how a server's agent is installed, as far as Core can
// tell: systemd (the installer's service), windows (the Windows service), docker (a container), kubernetes,
// or unknown (installed by hand, or an agent from before it reported).
func installMethod(kind, install, container string) string {
	switch {
	case kind == "kubernetes":
		return "kubernetes"
	case install == agentprotocol.InstallSystemd || install == agentprotocol.InstallWindows:
		return install
	case container != "" && container != "none":
		return "docker"
	}
	return "unknown"
}

// OptionsCommand is the answer to POST /api/agents/{id}/options-command.
type OptionsCommand struct {
	// Method is installMethod's answer for the server.
	Method string `json:"method"`
	// Command runs install.sh --update-options with the options asked for
	// (systemd, and unknown, where it is a suggestion); empty otherwise.
	Command string `json:"command"`
	// Flags are the agent flags for the options asked for, for a
	// container's compose.yaml or an agent set up by hand.
	Flags []string `json:"flags"`
	// Unavailable are options asked for that need the systemd service on a
	// server whose agent runs in a container; they are left out.
	Unavailable []string `json:"unavailable"`
	// PinnedAuthority is set when the command first fetches Core's
	// certificate authority and checks its digest.
	PinnedAuthority bool `json:"pinnedAuthority"`
}

// optionArgs is the install.sh arguments that set an agent's options to
// want: the options --update-options sets exactly are named when wanted,
// and those it keeps when not given are turned off only when the agent
// reports them on (current; nil when unknown, so they are kept).
func optionArgs(want, current []string) []string {
	args := []string{"--update-options"}
	machine := slices.Contains(want, "machine-backups")
	for _, o := range agentOptions {
		on := slices.Contains(want, o.ID)
		switch {
		case on && o.ID == "backups" && machine:
			// --machine-backups includes --backups.
		case on:
			args = append(args, o.Arg)
		case o.Off != "" && slices.Contains(current, o.ID):
			args = append(args, o.Off)
		}
	}
	return args
}

// linuxOptions separates the options install.sh has from the others.
func linuxOptions(want []string) (have, unavailable []string) {
	have, unavailable = []string{}, []string{}
	for _, id := range want {
		if slices.ContainsFunc(agentOptions, func(o agentOption) bool { return o.ID == id && o.Windows }) {
			unavailable = append(unavailable, id)
		} else {
			have = append(have, id)
		}
	}
	return have, unavailable
}

// dockerFlags is the compose.yaml flags for want, and the options in it
// that need the systemd service.
func dockerFlags(want []string) (flags, unavailable []string) {
	flags, unavailable = []string{}, []string{}
	for _, o := range agentOptions {
		if !slices.Contains(want, o.ID) {
			continue
		}
		if o.Docker == "" {
			unavailable = append(unavailable, o.ID)
			continue
		}
		flags = append(flags, o.Docker)
	}
	return flags, unavailable
}

// manualFlags is the agent flags for want, for an agent set up by hand.
func manualFlags(want []string) []string {
	out := []string{}
	for _, o := range agentOptions {
		if !slices.Contains(want, o.ID) {
			continue
		}
		switch o.ID {
		case "host-root":
			out = append(out, "-host-root /")
		case "projects":
			out = append(out, "-projects /var/lib/wemanageit-agent/projects")
		case "file-connector":
			out = append(out, "-file-connector nfs")
		default:
			out = append(out, "-"+o.ID)
		}
	}
	return out
}

// optionsCommand writes the command that changes a server's agent options.
// It needs the same role as an install command (administrator) and the
// server in reach; it changes nothing and holds no secret, and is recorded
// in Activity with the options asked for.
func (m *Module) optionsCommand(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if !platform.Reaching(r, "write")("server", id) {
		platform.Error(w, 404, "Server not found")
		return
	}
	var in struct {
		Options []string
		// Core is the address the browser uses, when Settings has no public
		// address.
		Core string
		// JumpPorts and JumpNetworks are -jump-ports and -jump-networks,
		// comma-separated, when jump is asked for (empty: the agent's
		// defaults, port 22 and any network its own rules allow).
		JumpPorts, JumpNetworks string
		// NetworkEchoPort is -network-echo-port, when network-probes is
		// asked for (0: it does not listen).
		NetworkEchoPort int
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ports, networks, err := jumpArgs(in.JumpPorts, in.JumpNetworks)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.NetworkEchoPort < 0 || in.NetworkEchoPort > 65535 {
		platform.Error(w, 400, "The network echo port is a port from 1 to 65535")
		return
	}
	want := []string{}
	for _, o := range in.Options {
		if !slices.ContainsFunc(agentOptions, func(a agentOption) bool { return a.ID == o }) {
			platform.Error(w, 400, "Unknown agent option "+o)
			return
		}
		if !slices.Contains(want, o) {
			want = append(want, o)
		}
	}
	var kind, install, container, purpose string
	var current []string
	var revoked bool
	if err := m.DB.QueryRow(r.Context(), `SELECT e.kind,a.install,a.container,a.options,a.revoked,a.purpose FROM agents a JOIN environments e ON e.id=a.id WHERE a.id::text=$1`, id).
		Scan(&kind, &install, &container, &current, &revoked, &purpose); err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	if revoked || purpose == "recovery" {
		platform.Error(w, 409, "This Server's agent cannot change options: it is revoked or a recovery agent")
		return
	}
	out := OptionsCommand{Method: installMethod(kind, install, container), Unavailable: []string{}}
	jump := slices.Contains(want, "jump")
	echo := ""
	if in.NetworkEchoPort > 0 && slices.Contains(want, "network-probes") {
		echo = strconv.Itoa(in.NetworkEchoPort)
	}
	switch out.Method {
	case "docker":
		out.Flags, out.Unavailable = dockerFlags(want)
		if jump && ports != "" {
			out.Flags = append(out.Flags, "-jump-ports="+ports)
		}
		if jump && networks != "" {
			out.Flags = append(out.Flags, "-jump-networks="+networks)
		}
		if echo != "" {
			out.Flags = append(out.Flags, "-network-echo-port="+echo)
		}
	case methodWindows:
		want, out.Unavailable = windowsOptions(want)
		jump = slices.Contains(want, "jump")
		out.Flags = []string{}
	default:
		out.Flags = manualFlags(want)
		if jump && ports != "" {
			out.Flags = append(out.Flags, "-jump-ports "+ports)
		}
		if jump && networks != "" {
			out.Flags = append(out.Flags, "-jump-networks "+networks)
		}
		if echo != "" {
			out.Flags = append(out.Flags, "-network-echo-port "+echo)
		}
	}
	if out.Method == "systemd" {
		want, out.Unavailable = linuxOptions(want)
	}
	args := optionArgs(want, current)
	if out.Method == methodWindows {
		if i := slices.Index(args, "--ssh-certificates"); i >= 0 {
			args[i] = "--remote-desktop"
		}
	}
	if jump && ports != "" {
		args = append(args, "--jump-ports "+ports)
	}
	if jump && networks != "" {
		args = append(args, "--jump-networks "+networks)
	}
	if echo != "" {
		args = append(args, "--network-echo-port "+echo)
	}
	if out.Method == "systemd" || out.Method == "unknown" || out.Method == methodWindows {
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
		if out.Method == methodWindows {
			out.Command, out.PinnedAuthority = m.windowsCommand(core, m.pinnedCA(r.Context(), core), "", strings.Fields(strings.Join(args, " ")))
		} else {
			out.Command, out.PinnedAuthority = m.updateCommand(r.Context(), core, args)
		}
	}
	platform.Audit(m.DB, r, "agent.options.command", id+" "+strings.Join(want, ","), "success")
	platform.JSON(w, 200, out)
}

// updateCommand is the one-line command that runs Core's install.sh with
// args as root. When public authorities do not trust Core's certificate it
// first fetches Core's authority and accepts it only with its digest, as
// install commands do.
func (m *Module) updateCommand(ctx context.Context, core string, args []string) (string, bool) {
	script := "curl -fsSL " + quote(core+"/agent/v1/install.sh") + " | sudo sh -s -- " + strings.Join(args, " ")
	_, publicCert := m.installTrust(ctx, core)
	ca := m.coreCA(ctx)
	if ca == "" || publicCert {
		return script, false
	}
	sum := sha256.Sum256([]byte(ca))
	hash := hex.EncodeToString(sum[:])
	return `ca=$(mktemp) && curl -fsSLk -o "$ca" ` + quote(core+"/agent/v1/ca.pem") + ` && echo "` + hash + `  $ca" | sha256sum -c --quiet && ` +
		`curl -fsSL --cacert "$ca" ` + quote(core+"/agent/v1/install.sh") + ` | sudo sh -s -- ` + strings.Join(args, " "), true
}

// jumpArgs checks a jump's ports and networks and writes them in one
// form (ports in order without repeats, networks as CIDR), so nothing
// but digits, addresses and commas reaches the command.
func jumpArgs(ports, networks string) (string, string, error) {
	var ps []string
	for _, p := range strings.Split(ports, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
			return "", "", errors.New("Jump ports are port numbers from 1 to 65535, separated by commas")
		}
		if !slices.Contains(ps, p) {
			ps = append(ps, p)
		}
	}
	var ns []string
	for _, s := range strings.Split(networks, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(s)
		if err != nil {
			addr, aerr := netip.ParseAddr(s)
			if aerr != nil || addr.Zone() != "" {
				return "", "", errors.New("Jump networks are networks such as 10.20.0.0/16 or addresses, separated by commas")
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if s = prefix.Masked().String(); !slices.Contains(ns, s) {
			ns = append(ns, s)
		}
	}
	if len(ps) > 32 || len(ns) > 64 {
		return "", "", errors.New("Too many jump ports or networks")
	}
	return strings.Join(ps, ","), strings.Join(ns, ","), nil
}
