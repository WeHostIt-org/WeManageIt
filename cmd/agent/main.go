package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"wemanageit/internal/agent"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fileconnector"
	"wemanageit/internal/selfupgrade"
	"wemanageit/internal/version"
	"wemanageit/internal/winagent"
)

// fatal logs an error and stops the agent, as log.Fatal did.
func fatal(msg string, args ...any) {
	slog.Error(msg, args...)
	os.Exit(1)
}

func main() {
	// The in-app upgrade's helper container runs this binary from the new image.
	if len(os.Args) > 1 && os.Args[1] == selfupgrade.Command {
		os.Exit(selfupgrade.Main(os.Args[2:]))
	}
	// A native upgrade's helper runs the new binary in a transient systemd unit.
	if len(os.Args) > 1 && os.Args[1] == agent.NativeUpgradeCommand {
		os.Exit(agent.NativeUpgradeMain(os.Args[2:]))
	}
	// Installing the agent as a Windows service, and changing its options.
	if len(os.Args) > 1 && os.Args[1] == winagent.Command {
		os.Exit(serviceMain(os.Args[2:]))
	}
	// The bar that says the screen is shared runs as the person at it.
	if len(os.Args) > 1 && os.Args[1] == agent.AssistBarCommand {
		os.Exit(agent.AssistBarMain(os.Args[2:]))
	}
	hostname, _ := os.Hostname()
	var config agent.Config
	keyFile, identity, socket := defaultPaths()
	flag.StringVar(&config.Core, "core", "", "Core HTTPS origin")
	flag.StringVar(&config.Name, "name", hostname, "Unique server name at enrollment")
	flag.StringVar(&config.KeyFile, "key-file", keyFile, "Enrollment key file; unused after identity is saved")
	flag.StringVar(&config.StateFile, "identity", identity, "Persistent private identity file")
	flag.StringVar(&config.Socket, "socket", socket, "Local Docker-compatible Unix socket, or named pipe on Windows")
	flag.StringVar(&config.CAFile, "ca", os.Getenv("WMI_CA"), "Optional private CA PEM for Core HTTPS")
	flag.StringVar(&config.CAFingerprint, "ca-fingerprint", os.Getenv("WMI_CA_FINGERPRINT"), "SHA-256 fingerprint of Core's certificate authority (Settings → HTTPS Certificate): the agent downloads the authority from Core and trusts it, instead of a -ca file")
	flag.BoolVar(&config.SystemRoots, "system-roots", os.Getenv("WMI_SYSTEM_ROOTS") == "true", "Also trust the system's certificate authorities for Core when a private authority is pinned (-ca, -ca-fingerprint or the one sent at enrolment), such as while Core moves to a publicly trusted certificate")
	flag.BoolVar(&config.RequireSignedTasks, "require-signed-tasks", os.Getenv("WMI_REQUIRE_SIGNED_TASKS") == "true", "Refuse every task Core has not signed, from the first one (by default the agent requires signatures once it has seen a signed task)")
	flag.StringVar(&config.HostRoot, "host-root", "", "Optional host filesystem root for read-only host management, such as /; disabled when empty")
	flag.BoolVar(&config.Terminal, "terminal", false, "Allow interactive host shells from Core administrators; container terminals do not need this")
	flag.BoolVar(&config.Tunnel, "tunnel", os.Getenv("WMI_TUNNEL") == "true", "Allow Core to open TCP tunnels to this server's loopback ports (Terminals › SSH Login, step-ca through the agent) and to keep its SSH certificates in /etc/ssh/wemanageit")
	flag.BoolVar(&config.Jump, "jump", os.Getenv("WMI_JUMP") == "true", "Allow Core to reach hosts on this server's network through it, as the bastion of Remote Access connections: only -jump-ports and private addresses or -jump-networks, never this server's own addresses (its interfaces and Docker gateways), link-local, multicast or cloud metadata addresses. Core cannot turn this on")
	jumpPorts := flag.String("jump-ports", os.Getenv("WMI_JUMP_PORTS"), "Comma-separated ports jumps may reach (default 22)")
	jumpNetworks := flag.String("jump-networks", os.Getenv("WMI_JUMP_NETWORKS"), "Comma-separated networks (CIDR) or addresses jumps may reach; private addresses only when empty (public ones must be named here)")
	fileConnector := flag.String("file-connector", os.Getenv("WMI_FILE_CONNECTOR"), "LAN connector protocols this server may present to its own network for File Sharing (nfs): it then listens on the private addresses an administrator picks in Core, for the client networks they allow. Core cannot turn this on")
	tunnelPorts := flag.String("tunnel-ports", os.Getenv("WMI_TUNNEL_PORTS"), "Comma-separated loopback ports tunnels may reach, such as 22 (sshd) and a step-ca add-on's port; any port when empty")
	flag.BoolVar(&config.DockerRestricted, "docker-restricted", os.Getenv("WMI_DOCKER_RESTRICTED") == "true", "Refuse privileged containers, host paths, host namespaces, devices, added capabilities, Docker plugins and image builds from Core, and check Git Stacks' Compose files after extraction, so whoever controls Core does not get root on this server through Docker (see docs/AGENT-SETUP.md)")
	flag.BoolVar(&config.Async, "async", false, "Check in on an interval with a snapshot instead of staying connected (for intermittent or outbound-only links)")
	flag.DurationVar(&config.CheckinInterval, "checkin", 5*time.Minute, "Check-in interval in async mode, 30s to 24h")
	flag.BoolVar(&config.Kubernetes, "kubernetes", false, "Run inside a Kubernetes cluster and serve read-only Kubernetes API requests with the pod's service account")
	flag.StringVar(&config.Checkouts, "checkouts", "", "Directory for repository checkouts from Core; their on-clone, on-pull and run scripts run as this agent's user. Disabled when empty")
	flag.StringVar(&config.SecretFiles, "secret-files", os.Getenv("WMI_SECRET_FILES"), "Directory in memory (tmpfs), such as /run/wemanageit-files, for configuration files with secrets from Core; nothing is written when it is on a disk. Disabled when empty")
	flag.StringVar(&config.Projects, "projects", os.Getenv("WMI_PROJECTS"), "Directory for Git Stacks and Compose projects deployed with their Git repository's files, so relative paths resolve; their Compose files can build and mount from it. Disabled when empty")
	dropSecretFiles := flag.Bool("drop-secret-files", false, "Remove the configuration files that go when the agent stops, and exit: for a service manager to run after an agent that was killed. The directory is WMI_SECRET_FILES or -secret-files, else /run/wemanageit-files")
	stackDirs := flag.String("stack-dirs", os.Getenv("WMI_STACK_DIRS"), "Comma-separated directories adopted Git Stacks may keep running in (such as /etc/komodo/stacks): Core writes a Stack's repository files into its working directory below one, keeping every file the repository does not track. Under systemd, also make them writable with ReadWritePaths=")
	flag.BoolVar(&config.Builds, "builds", false, "Allow Docker image builds from Core, including their pre-build commands, which run as this agent's user")
	flag.BoolVar(&config.Backups, "backups", false, "Allow restic backups of paths and Docker volumes this agent can read, to repositories set in Core")
	flag.BoolVar(&config.BackupCommands, "backup-commands", false, "Also allow backup hooks and command sources (such as database dumps), which run as this agent's user")
	flag.BoolVar(&config.MachineBackups, "machine-backups", false, "Allow machine images: every local file system, or whole disks, with the disk layout for bare-metal restores. Needs -backups and the agent running as root on the host")
	flag.BoolVar(&config.Recovery, "recovery", false, "Run in a recovery environment (a live system booted on the machine to restore): allows bare-metal restores, which erase the disks they are given")
	flag.StringVar(&config.Restic, "restic", "restic", "restic executable for backups (default: the one next to this agent, then restic on PATH)")
	flag.Func("backup-mount", "A host directory backups may reach, as host=agent (add :ro to never write there), such as /srv=/host/srv or C:\\=/host/c; repeatable. When set, policies name host paths and nothing outside these is reached", func(s string) error {
		m, err := agent.ParseBackupMount(s)
		config.BackupMounts = append(config.BackupMounts, m)
		return err
	})
	flag.StringVar(&config.Rclone, "rclone", "", "rclone executable for rclone and SFTP repositories (default: the one next to this agent, then rclone on PATH)")
	flag.BoolVar(&config.ComplianceTools, "compliance-tools", false, "Allow compliance scans to run Lynis, OpenSCAP and kube-bench when they are installed on the host, as root (needs -host-root; the agent never installs them)")
	flag.BoolVar(&config.OSUpdates, "os-updates", false, "Allow upgrading the host's packages from reviewed remediation plans and package updates, and restarting the host after them (needs -host-root; runs apt, apk, dnf or zypper, through chroot when the host root is not /)")
	flag.BoolVar(&config.PluginRelay, "plugin-relay", false, "Allow Core to relay installed plugins' HTTP requests through this server, to the hosts each plugin declares, such as a service on this server or its network")
	flag.BoolVar(&config.Uptime, "uptime", false, "Run uptime checks for Status monitors from the plan Core sends (this server becomes a vantage point, and can be made a Core-down watcher)")
	flag.BoolVar(&config.NetworkProbes, "network-probes", os.Getenv("WMI_NETWORK_PROBES") == "true", "Measure latency, loss and jitter to the other Servers and targets of Network Quality groups (ICMP, TCP or UDP echo, at most 100 packets a second and 1,400 bytes each) and take the path to them; loopback, link-local, multicast and cloud metadata addresses are always refused. Core cannot turn this on")
	flag.IntVar(&config.NetworkEchoPort, "network-echo-port", 0, "With -network-probes, also answer other Servers' UDP echoes on this port; only requests signed for one of this server's groups are answered. 0 does not listen")
	flag.BoolVar(&config.ExposureScanner, "exposure-scanner", os.Getenv("WMI_EXPOSURE_SCANNER") == "true", "Allow external exposure scans from this server (Firewall › Exposure): TCP connections to public addresses Core has verified as your Servers' own, at most 20 a second and 1,024 ports an address; private, loopback, link-local and metadata addresses are always refused. Core cannot turn this on")
	flag.BoolVar(&config.FirewallManage, "firewall-manage", os.Getenv("WMI_FIREWALL_MANAGE") == "true", "Allow Core to change this server's host firewall (Firewall › Rules), only in WeManageIt's own nftables table, with the agent's own lock-out checks and an automatic rollback unless Core confirms the change in time (needs -host-root and the host's network namespace). Core cannot turn this on")
	flag.BoolVar(&config.IDSManage, "ids-manage", os.Getenv("WMI_IDS_MANAGE") == "true", "Allow Core to change the Suricata add-on's rules on this server (Firewall › Intrusion Detection), only in WeManageIt's own rule files and only while Suricata runs as a passive IDS, with an automatic rollback unless Core confirms the change in time (needs -host-root and Docker). Core cannot turn this on")
	flag.BoolVar(&config.HostScripts, "host-scripts", false, "Allow Host Scripts: scripts (sh, bash, python3, perl or pwsh) Core administrators run on this host, outside the agent's sandbox, as one of -host-script-users. Core cannot turn this on")
	hostScriptUsers := flag.String("host-script-users", "root", "Comma-separated users Host Scripts may run as (with -host-scripts); Core cannot add to them")
	flag.StringVar(&config.Profile, "profile", cmp.Or(os.Getenv("WMI_PROFILE"), "server"), "What this computer is: server, or workstation for one somebody works on. A workstation checks in now and then, and shows Core only its hardware, system, updates and security state, plus what -share names; its files are never open to Core. Core cannot change this")
	shares := flag.String("share", cmp.Or(os.Getenv("WMI_SHARE"), strings.Join(agentprotocol.DefaultShares, ",")), "Comma-separated: what a workstation also shows Core: packages, services, sessions (who is signed in), network (addresses), compliance (configuration facts) and containers (Docker), or none. Core cannot add to it")
	flag.BoolVar(&config.RemoteAssistance, "remote-assistance", os.Getenv("WMI_REMOTE_ASSISTANCE") == "true", "Allow Core to ask the person at this computer to share their screen. They are asked every time, see it while it lasts and can stop it. Needs an X11 desktop, x11vnc, and zenity or kdialog. Core cannot turn this on")
	flag.Bool(winagent.ServiceFlag, false, "Run under the Windows service manager; the Windows installer sets it")
	showVersion := flag.Bool("version", false, "Print the version and exit")
	flag.Parse()
	if *dropSecretFiles {
		dir := config.SecretFiles
		if dir == "" {
			dir = "/run/wemanageit-files"
		}
		agent.DropSecretFiles(dir)
		return
	}
	var err error
	if config.FileConnector, err = fileconnector.Enabled(*fileConnector); err != nil {
		fatal("Invalid -file-connector", "error", err)
	}
	if list, bad := agentprotocol.ParseShares(*shares); bad != "" {
		fatal("-share has a value that is not known", "value", bad)
	} else {
		config.Shares = list
	}
	if config.Profile == agentprotocol.ProfileWorkstation {
		// A computer somebody carries around is often away: it checks in,
		// unless -async=false says to stay connected.
		set := false
		flag.Visit(func(f *flag.Flag) { set = set || f.Name == "async" })
		config.Async = config.Async || !set
	}
	if config.HostScriptUsers, err = agent.ParseHostScriptUsers(*hostScriptUsers); err != nil {
		fatal("Invalid -host-script-users", "error", err)
	}
	for _, dir := range strings.Split(*stackDirs, ",") {
		if dir = strings.TrimSpace(dir); dir != "" {
			config.StackDirs = append(config.StackDirs, dir)
		}
	}
	for _, p := range strings.Split(*tunnelPorts, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			fatal("-tunnel-ports has a value that is not a port", "port", p)
		}
		config.TunnelPorts = append(config.TunnelPorts, port)
	}
	for _, p := range strings.Split(*jumpPorts, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			fatal("-jump-ports has a value that is not a port", "port", p)
		}
		config.JumpPorts = append(config.JumpPorts, port)
	}
	if config.NetworkEchoPort < 0 || config.NetworkEchoPort > 65535 || (config.NetworkEchoPort > 0 && !config.NetworkProbes) {
		fatal("-network-echo-port takes a port and needs -network-probes", "port", config.NetworkEchoPort)
	}
	if config.JumpNetworks, err = agent.ParseJumpNetworks(*jumpNetworks); err != nil {
		fatal("Invalid -jump-networks", "error", err)
	}
	if *showVersion {
		fmt.Println(version.Version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, stopped := asService(ctx, config.StateFile)
	slog.Info("WeManageIt agent", "version", version.Version)
	if config.Async && (config.CheckinInterval < 30*time.Second || config.CheckinInterval > 24*time.Hour) {
		fatal("Use a check-in interval between 30s and 24h", "checkin", config.CheckinInterval)
	}
	if config.Recovery {
		// A recovery agent restores; it reads repositories like a backup agent.
		config.Backups = true
	}
	client, err := agent.New(config)
	if err != nil {
		stopped()
		fatal("Agent startup failed", "error", err)
	}
	err = client.Run(ctx)
	stopped()
	if err != nil {
		fatal("Agent stopped", "error", err)
	}
}
