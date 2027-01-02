package agents

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// installOption is an agent option an install command turns on.
type installOption struct {
	name, detail string
	on           bool
	// systemd options are left out of a container install.
	systemd bool
}

func (in *installInput) options() []installOption {
	return []installOption{
		{"Host Management", "Reads the Server's files, disks and packages", in.HostManagement || in.OSUpdates || in.ComplianceTools, false},
		{"Backups", "Backs up folders and volumes to stored repositories", in.Backups || in.BackupCommands || in.MachineBackups, false},
		{"Backup Commands", "Runs backup hooks as the agent's user", in.BackupCommands, false},
		{"Machine Images", "Reads whole disks", in.MachineBackups, false},
		{"Image Builds", "Builds images, including their commands", in.Builds, false},
		{"Git Stack Files", "Writes the files of Git Stacks", in.Projects, true},
		{"Host Terminal", "Opens root shells", in.Terminal, true},
		{"OS Updates", "Upgrades packages and restarts the Server", in.OSUpdates, true},
		{"Host Scripts", "Runs scripts as root", in.HostScripts, true},
		{"Compliance Tools", "Runs scanners as root", in.ComplianceTools, true},
		{"Uptime Checks", "Checks Status monitors from the Server", in.Uptime, false},
		{"Network Probes", "Measures the network to other Servers for Network Quality", in.NetworkProbes, false},
		{"SSH Logins", "sshd trusts short-lived certificates", in.SSHCertificates, true},
		{"LAN File Sharing", "Shares files on the Server's network, read-only", in.FileConnector, true},
		{"Plugin Relay", "Plugins reach their hosts through the Server", in.PluginRelay, false},
		{"Firewall Rules", "Writes WeManageIt's own Windows Firewall rules", in.FirewallRules, false},
		{"Remote Assistance", "Asks the person at it to share their screen", in.RemoteAssistance, true},
	}
}

// reviewInstall answers with what an install command would connect and
// allow. It takes the same body as the command itself and creates no key.
func (m *Module) reviewInstall(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in installInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	core, err := m.checkInstall(ctx, &in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	out := platform.Review{Action: "Create Install Command"}
	name := in.Name
	if name == "" {
		name = "Any Host"
	}
	out.Fact("Server", name)
	out.Fact("Installs as", map[string]string{"systemd": "System service", "docker": "Docker container", "recovery": "Recovery system", methodWindows: "Windows service"}[in.Method])
	out.Fact("Connects to", core)
	out.Fact("Tags", strings.Join(in.Tags, ", "))
	out.Fact("Command works until", time.Now().Add(time.Duration(in.Hours)*time.Hour).UTC().Format("2006-01-02 15:04")+" UTC")

	out.Check("WeManageIt has an HTTPS address", platform.CheckMet, "The Server connects out to it; no port is opened on the Server")
	if in.Name != "" {
		var taken bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE lower(name)=lower($1))`, in.Name).Scan(&taken) == nil && taken {
			out.Check("Name is free", platform.CheckWarning, "A Server named "+in.Name+" exists already")
		} else {
			out.Check("Name is free", platform.CheckMet, "")
		}
	}
	if in.Method == "docker" {
		out.Check("Docker on the Server", platform.CheckUnknown, "The command needs Docker running and root through sudo")
	} else if in.Method == methodWindows {
		out.Check("Windows 10, 11, or Server 2019 and newer", platform.CheckUnknown, "The command needs PowerShell opened with Run as administrator")
	} else {
		out.Check("Linux with systemd", platform.CheckUnknown, "The command needs a systemd service manager and root through sudo")
	}
	restricted := (in.DockerRestricted == nil || *in.DockerRestricted) && in.Method != methodWindows
	if in.Builds && restricted {
		out.Check("Image Builds", platform.CheckWarning, "Builds are refused while Docker is restricted")
	}
	out.Change(platform.ReviewChange{Name: name, Kind: "Server", Effect: "create", Detail: "Added when the command runs on it"})
	if in.Method != "recovery" {
		for _, o := range in.options() {
			if o.on && (!o.systemd || in.Method == "systemd" || in.Method == methodWindows) {
				out.Change(platform.ReviewChange{Name: o.name, Kind: "Capability", Effect: "change", Detail: o.detail, Where: name})
			}
		}
		if restricted {
			out.Change(platform.ReviewChange{Name: "Restrict Docker", Kind: "Limit", Effect: "change", Detail: "Refuses privileged containers, host paths and devices", Where: name})
		} else if in.Method != methodWindows {
			out.Check("Docker restrictions", platform.CheckWarning, "Without them, whoever controls WeManageIt has root on the Server through Docker")
		}
	}
	scope := fmt.Sprintf("Enrols one Server, once, within %d hours", in.Hours)
	if in.Hours == 1 {
		scope = "Enrols one Server, once, within an hour"
	}
	out.Uses("Onboarding key", "Created with the command and shown once", scope)
	out.Uses("Permission", "Administrator", "Servers")
	if in.AutoApprove {
		out.Approval = &platform.ReviewApproval{State: "none", Detail: "The Server receives work as soon as it enrols"}
	} else {
		out.Approval = &platform.ReviewApproval{State: "required", Detail: "An administrator approves the Server after it enrols, before it receives work"}
	}
	out.Effect("Nothing is installed until you run the command on the Server")
	platform.SendReview(w, out)
}
