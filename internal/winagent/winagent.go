// Package winagent installs the agent as a Windows service and keeps its
// files private: what install.sh does on Linux. The install command and the
// MSI run it as "wemanageit-agent.exe service …", so the logic is in the
// signed agent and not in a script.
package winagent

import (
	"flag"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/agentprotocol"
)

const (
	// Command is the argument that runs the installer.
	Command = "service"
	// ServiceFlag is the agent flag its Windows service starts with.
	ServiceFlag = "service"
	// ServiceName and DisplayName are the Windows service's.
	ServiceName = "WeManageItAgent"
	DisplayName = "WeManageIt Agent"
	// Folder is the agent's folder below Program Files and ProgramData. Core
	// on Windows has its own (WeManageIt), which its service account can
	// change, so the agent never shares it.
	Folder = "WeManageIt Agent"
	// Exe is the program's name there.
	Exe = "wemanageit-agent.exe"
	// KeyVariable carries the onboarding key, never the command line.
	KeyVariable = "WMI_ONBOARDING_KEY"
)

// managed are the agent flags the installer sets; true ones take a value.
// Every other flag the service runs with is kept as it is.
var managed = map[string]bool{
	"host-root": true, "profile": true, "share": true, "jump-ports": true, "jump-networks": true, "network-echo-port": true, "host-script-users": true, "tunnel-ports": true,
	"backups": false, "backup-commands": false, "terminal": false, "os-updates": false, "host-scripts": false, "uptime": false,
	"network-probes": false, "plugin-relay": false, "system-roots": false, "jump": false, "tunnel": false, "docker-restricted": false, "firewall-manage": false,
}

// keptUnlessGiven stay as they are when the options are changed without
// naming them, as with install.sh --update-options.
var keptUnlessGiven = []string{"profile", "share", "host-script-users", "network-echo-port", "backup-commands", "plugin-relay", "docker-restricted"}

// Options are what the install command asks for, under the names
// install.sh gives them.
type Options struct {
	Core, Name, CAFile, Key string
	// Anchor is the fingerprint of Core's own authority, which the agent
	// then fetches from Core itself.
	Anchor       string
	Force, Quiet bool
	set          map[string]string // agent flag → value ("true" when it takes none)
	off          map[string]bool
}

// Parse reads the arguments of "service install" and "service options". A
// setup code stands for the arguments in it.
func Parse(args []string, out io.Writer) (Options, error) {
	for i, a := range args {
		v, ok := strings.CutPrefix(a, "--code=")
		if !ok {
			continue
		}
		rest := slices.Concat(args[:i], args[i+1:])
		if strings.TrimSpace(v) == "" {
			return Parse(rest, out)
		}
		c, err := ParseCode(v)
		if err != nil {
			return Options{}, err
		}
		o, err := Parse(slices.Concat([]string{"--core", c.Core}, c.Options, rest), out)
		o.Key, o.Anchor = c.Key, c.Anchor
		return o, err
	}
	o := Options{set: map[string]string{}, off: map[string]bool{}}
	fs := flag.NewFlagSet(Command, flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&o.Core, "core", "", "Core's HTTPS address")
	fs.StringVar(&o.Name, "name", "", "Server name in Core (default: this computer's name)")
	fs.StringVar(&o.CAFile, "ca-file", "", "Core's certificate authority, when Windows does not trust Core's certificate")
	fs.BoolVar(&o.Force, "force", false, "Replace an existing identity: the computer enrols again as a new server")
	fs.BoolVar(&o.Quiet, "if-needed", false, "Leave an agent that is already enrolled as it is (for the MSI)")
	on := func(name, flagName, usage string) {
		fs.BoolFunc(name, usage, func(v string) error {
			yes, err := strconv.ParseBool(v)
			if err != nil {
				return err
			}
			if yes {
				o.set[flagName] = "true"
			}
			return nil
		})
	}
	on("host-management", "host-root", "Read the system, its disks and its programs")
	on("backups", "backups", "Backup policies")
	on("backup-commands", "backup-commands", "Backup hooks and command sources")
	on("terminal", "terminal", "Terminals for administrators")
	on("os-updates", "os-updates", "Install Windows updates and restart, from reviewed plans")
	on("host-scripts", "host-scripts", "Run scripts administrators start")
	on("uptime", "uptime", "Uptime checks for Status")
	on("network-probes", "network-probes", "Measure the network to other servers")
	on("plugin-relay", "plugin-relay", "Relay installed plugins' requests")
	on("system-roots", "system-roots", "Also trust Windows' certificate authorities for Core")
	on("jump", "jump", "Reach hosts on this computer's network for Remote Access")
	on("remote-desktop", "tunnel", "Reach this computer's own Remote Desktop (port 3389) from Remote Access")
	on("firewall-rules", "firewall-manage", "Write WeManageIt's own Windows Firewall rules, which come back when a change is not confirmed")
	on("docker-restricted", "docker-restricted", "Refuse privileged containers from Core")
	for _, name := range []string{"backup-commands", "plugin-relay", "docker-restricted"} {
		fs.BoolFunc("no-"+name, "Turn "+name+" off", func(string) error { o.off[name] = true; return nil })
	}
	for _, name := range []string{"profile", "share", "jump-ports", "jump-networks", "network-echo-port", "host-script-users"} {
		fs.Func(name, "The agent's -"+name, func(v string) error {
			if v != "" {
				o.set[name] = v
			}
			return nil
		})
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unknown option %s", fs.Arg(0))
	}
	if o.Core != "" {
		u, err := url.Parse(o.Core)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return o, fmt.Errorf("--core must be an https address such as https://core.example.org")
		}
		o.Core = strings.TrimRight(o.Core, "/")
	}
	if p := o.set["profile"]; p != "" && p != agentprotocol.ProfileServer && p != agentprotocol.ProfileWorkstation {
		return o, fmt.Errorf("--profile is server or workstation")
	}
	if _, bad := agentprotocol.ParseShares(o.set["share"]); bad != "" {
		return o, fmt.Errorf("--share does not know %s", bad)
	}
	// What needs to read the system turns that on, and backup commands need
	// backups.
	if o.set["os-updates"] != "" || o.set["firewall-manage"] != "" || o.set["profile"] == agentprotocol.ProfileWorkstation {
		o.set["host-root"] = "true"
	}
	if o.set["tunnel"] != "" {
		o.set["tunnel-ports"] = "3389"
	}
	if o.set["backup-commands"] != "" {
		o.set["backups"] = "true"
	}
	return o, nil
}

// Flags are the service's arguments for o: kept flags from current (the
// service's arguments now, nil for a new one) that the installer does not
// manage, then the managed ones. root is the system drive, for -host-root.
func (o Options) Flags(current []string, root string) []string {
	out, now := split(current)
	want := map[string]string{}
	for name, v := range o.set {
		want[name] = v
	}
	if want["host-root"] != "" {
		want["host-root"] = root
	}
	for _, name := range keptUnlessGiven {
		if v, was := now[name]; was && want[name] == "" && !o.off[name] {
			want[name] = v
		}
	}
	names := make([]string, 0, len(want))
	for name := range want {
		if !o.off[name] {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if managed[name] {
			out = append(out, "-"+name, want[name])
		} else if want[name] == "true" {
			out = append(out, "-"+name)
		}
	}
	return out
}

// split separates the flags the installer manages from the others.
func split(args []string) (kept []string, now map[string]string) {
	now = map[string]string{}
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		takes, ours := managed[name]
		if !strings.HasPrefix(args[i], "-") || !ours {
			kept = append(kept, args[i])
			// The value of a flag that is kept is kept with it, also when it
			// looks like one of ours ("-name backups" has no dash).
			continue
		}
		switch {
		case inline:
		case takes && i+1 < len(args):
			i++
			value = args[i]
		default:
			value = "true"
		}
		now[name] = value
	}
	return kept, now
}
