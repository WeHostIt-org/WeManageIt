// Package agent implements the Linux host's outbound connection to Core.
package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/filechannel"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/hoststats"
	"wemanageit/internal/imagebuild"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/stacks"
)

type Config struct {
	Core, Name, KeyFile, StateFile, Socket, CAFile, HostRoot string
	// CAFingerprint pins Core's certificate authority by its SHA-256
	// fingerprint: the agent downloads it from Core once and trusts it, so
	// a Core with its own authority needs no CA file.
	CAFingerprint string
	// SystemRoots also trusts the system's authorities for Core when a
	// private one is pinned (-ca, -ca-fingerprint or Core's CA from
	// enrolment); without it the pinned authority replaces them.
	SystemRoots bool
	// RequireSignedTasks refuses unsigned tasks from the start; by default
	// the agent requires signatures once it has seen one signed task.
	RequireSignedTasks bool
	// Terminal allows host shells; container exec needs only the Docker socket.
	Terminal bool
	// FileConnector are the LAN connector protocols this server may present
	// to its own network (nfs); Core cannot turn them on.
	FileConnector []string
	// Tunnel lets Core open byte tunnels to loopback ports (SSH Login to
	// this server's sshd, or an add-on such as step-ca reached through the
	// agent) and keep this server's SSH certificates in /etc/ssh/wemanageit.
	Tunnel bool
	// TunnelPorts, when set, are the only loopback ports tunnels may reach
	// (sshd, a step-ca add-on); empty allows any (Security 18).
	TunnelPorts []int
	// Jump lets Core reach hosts on this server's network through it
	// (Remote Access connections that use this server as their bastion).
	// Off by default; Core cannot turn it on. JumpPorts are the ports it may
	// reach (22 when empty); JumpNetworks, when set, the only networks.
	Jump         bool
	JumpPorts    []int
	JumpNetworks []netip.Prefix
	// DockerRestricted refuses Docker requests and Compose definitions that
	// would give whoever controls Core the host: privileged containers, host
	// paths, host namespaces, devices and added capabilities (Security 18;
	// dockerpolicy.go). Off by default, so existing deployments keep working.
	DockerRestricted bool
	// Async checks in every CheckinInterval with a snapshot instead of holding a
	// connection, and stays connected only while Core has work.
	Async           bool
	CheckinInterval time.Duration
	// Kubernetes serves read-only Kubernetes API requests with the pod's
	// service account instead of a Docker socket. The Kube* fields default to
	// the in-cluster configuration.
	Kubernetes                         bool
	KubeAPI, KubeTokenFile, KubeCAFile string
	// Checkouts is the directory repository checkouts are written to; empty
	// disables checkouts and their scripts.
	Checkouts string
	// SecretFiles is a directory in memory (tmpfs) for configuration files
	// with secrets; empty disables them.
	SecretFiles string
	// Projects is the directory Compose projects deployed with their
	// repository's files are kept in; empty disables them.
	Projects string
	// StackDirs are directories adopted Git Stacks may keep running in
	// (WMI_STACK_DIRS): Core writes their files into a working directory
	// below one, keeping what the repository does not track.
	StackDirs []string
	// Builds allows image builds (and their pre-build commands) on this server.
	Builds bool
	// Backups allows restic backups of paths and Docker volumes the agent
	// can read; BackupCommands also allows backup hooks and command sources.
	// Restic is the restic executable, found on PATH by default.
	Backups, BackupCommands bool
	Restic                  string
	// MachineBackups allows machine sources, which read every file (or
	// every listed disk) on the server. Recovery runs the agent in a
	// recovery environment, where it may rebuild disks for bare-metal
	// restores; normal agents refuse them.
	MachineBackups, Recovery bool
	// BackupMounts are the host directories backups may reach and where
	// the agent sees them; when set, policy paths, volume data and local
	// repositories are host paths translated through them, and nothing
	// outside them is reached.
	BackupMounts []BackupMount
	// Rclone is the rclone executable for rclone and SFTP repositories,
	// found on PATH by default.
	Rclone string
	// OSUpdates allows upgrading the host's packages from remediation
	// plans and reviewed package updates, and restarting the host after
	// them; it needs HostRoot.
	OSUpdates bool
	// ComplianceTools allows running Lynis, OpenSCAP and kube-bench when
	// they are installed on the host (they run as root); it needs HostRoot.
	ComplianceTools bool
	// OSCommand starts package managers and the restart; nil runs them on
	// the system. Tests replace it.
	OSCommand func(ctx context.Context, name string, args ...string) *exec.Cmd
	// System is the operating system the agent works as; empty is the one
	// it runs on. Tests replace it.
	System string
	// ProcRoot is the parent of the host's /proc; empty is /. Tests
	// replace it.
	ProcRoot string
	// PluginRelay lets Core relay plugins' HTTP requests through this
	// server, to services only it can reach.
	PluginRelay bool
	// Uptime runs uptime checks from the plan Core sends (a vantage point
	// for Status monitors), and lets Core make this server a watcher.
	Uptime bool
	// NetworkProbes measures the network to the links Core sends (Network
	// Quality), within the agent's own bounds; NetworkEchoPort also answers
	// other servers' signed UDP echoes on a port (0: it does not listen).
	// Core cannot turn either on.
	NetworkProbes   bool
	NetworkEchoPort int
	// HostScripts runs scripts Core sends on the host (Host Scripts), as
	// one of HostScriptUsers (root when empty); Core cannot widen either.
	HostScripts     bool
	HostScriptUsers []string
	// ExposureScanner lets this server run the external exposure scans
	// Core sends: TCP connections to public addresses Core verified as its
	// Servers' own, within the agent's own caps (exposure.go). Core cannot
	// turn it on.
	ExposureScanner bool
	// FirewallManage lets Core change this server's host firewall, only in
	// WeManageIt's own nftables table, with the agent's own checks and its
	// automatic rollback (fwmanage.go). Core cannot turn it on.
	FirewallManage bool
	// IDSManage lets Core change the Suricata add-on's rules on this
	// server, only in WeManageIt's own rule files, while Suricata runs as a
	// passive IDS, with the agent's automatic rollback (idsmanage.go). Core
	// cannot turn it on.
	IDSManage bool
	// Profile is server (the default) or workstation: a computer somebody
	// works on, whose agent refuses the work that would show Core their
	// files, screen or habits (device.go). Shares is what a workstation
	// tells Core beyond its hardware, system and security state. Core
	// cannot change either.
	Profile string
	Shares  []string
	// RemoteAssistance lets Core ask the person at this computer to share
	// their screen (assist.go). They are asked every time.
	RemoteAssistance bool
}

// Options names the opt-in options this agent runs with, by flag name
// (without the dash and without values such as paths), for Core's Change
// Agent Options dialog. Core only shows them; it cannot change them.
func (c Config) Options() []string {
	var out []string
	add := func(on bool, name string) {
		if on {
			out = append(out, name)
		}
	}
	add(c.HostRoot != "", "host-root")
	add(c.Terminal, "terminal")
	add(c.Tunnel, "tunnel")
	add(c.Jump, "jump")
	add(len(c.FileConnector) > 0, "file-connector")
	add(c.DockerRestricted, "docker-restricted")
	add(c.Async, "async")
	add(c.Kubernetes, "kubernetes")
	add(c.Checkouts != "", "checkouts")
	add(c.Projects != "", "projects")
	add(c.SecretFiles != "", "secret-files")
	add(len(c.StackDirs) > 0, "stack-dirs")
	add(c.Builds, "builds")
	add(c.Backups, "backups")
	add(c.BackupCommands, "backup-commands")
	add(c.MachineBackups, "machine-backups")
	add(c.Recovery, "recovery")
	add(c.OSUpdates, "os-updates")
	add(c.HostScripts, "host-scripts")
	add(c.ComplianceTools, "compliance-tools")
	add(c.PluginRelay, "plugin-relay")
	add(c.Uptime, "uptime")
	add(c.NetworkProbes, "network-probes")
	add(c.NetworkProbes && c.NetworkEchoPort > 0, "network-echo-port")
	add(c.ExposureScanner, "exposure-scanner")
	add(c.FirewallManage, "firewall-manage")
	add(c.IDSManage, "ids-manage")
	add(c.SystemRoots, "system-roots")
	add(c.RequireSignedTasks, "require-signed-tasks")
	add(c.Profile == agentprotocol.ProfileWorkstation, "workstation")
	add(c.RemoteAssistance, "remote-assistance")
	return out
}

type storedIdentity struct {
	Core string
	agentprotocol.Identity
	// SignedTasks is set once Core has sent a validly signed task; from
	// then on unsigned tasks are refused.
	SignedTasks bool `json:",omitempty"`
}
type Client struct {
	config   Config
	http     *http.Client
	docker   *http.Client
	mu       sync.RWMutex
	identity agentprotocol.Identity
	procRoot string // Host /proc parent; replaced in tests.
	// secretMu holds the secret files (secretfiles.go) to one change at a
	// time; secretMemory replaces the check for tmpfs in tests.
	secretMu sync.Mutex
	// work is the last long change of this computer (windowsextra.go).
	work windowsWork
	// secretStopped: the agent stops, and takes no files any more.
	secretStopped bool
	secretMemory  func(dir string) error
	// reachDial dials for drill reach checks; replaced in tests.
	reachDial func(ctx context.Context, network, address string) (net.Conn, error)
	terminals chan struct{}
	// traffic keeps the last traffic sample's counters and the DNS answer
	// watcher (traffic.go).
	trafficOnce sync.Once
	traffic     *trafficState
	// hostScripts bounds Host Scripts running at once, outside the
	// operation slots (agentprotocol.HostScriptConcurrent).
	hostScripts chan struct{}
	// fwWatching: a watch of the host firewall runs (fwwatch.go).
	fwWatching atomic.Bool
	// tenantSlots bounds tenant tasks running at once, outside the
	// operation slots (tenantConcurrent, tenantpolicy.go).
	tenantSlots chan struct{}
	// fenceMu serialises loading the tenant network fence (tenantnet.go);
	// fenceLoad replaces nft, fenceFlush conntrack and netnsCheck the
	// network namespace check in tests. fenceFlushed are the subnets whose
	// tracked connections were forgotten (under fenceMu).
	fenceMu      sync.Mutex
	fenceLoad    func(ctx context.Context, script string) error
	fenceFlush   func(ctx context.Context, subnets []netip.Prefix)
	fenceFlushed map[netip.Prefix]bool
	netnsCheck   func() (same, known bool)
	// inContainer is set when the agent finds it runs in a container, even
	// when the engine cannot say which; Host Scripts are then refused.
	inContainer bool
	// personal is set while Core says this is a personal device
	// (personal.go).
	personal atomic.Bool
	// assist is the remote assistance session, if there is one.
	assist assistState
	// fileChannels bounds open file channels (filechannel.MaxChannels).
	fileChannels chan struct{}
	// conns are the running LAN connectors (-file-connector).
	conns connectors
	kube  *http.Client
	// containers keeps the running containers' limits and out-of-memory
	// events (observe_limits.go).
	containers containerWatch
	// buildCommand starts docker for image builds; tests replace it.
	buildCommand imagebuild.Command
	// osCommand starts package managers; tests replace it.
	osCommand func(ctx context.Context, name string, args ...string) *exec.Cmd
	// sysCommand runs disk and system commands for machine images and
	// bare-metal restores; tests replace it. goos is the platform tests
	// pretend to be.
	sysCommand func(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error)
	goos       string
	// winLook keeps what Windows said about its firewall.
	winLook windowsFirewallLook
	// resticFrom is where a Windows agent gets restic; tests replace it.
	resticFrom resticSource
	// recoveryDir replaces /mnt/wmi-target in tests.
	recoveryDir string
	// caFile is -ca's PEM; pinnedCA the authority -ca-fingerprint fetched.
	caFile   []byte
	pinnedCA string
	// uptime runs uptime checks (-uptime); nil otherwise.
	uptime *uptimeRunner
	// images holds containers that start to the supply chain rules; nil in a
	// cluster.
	images *imageWatch
	// mesh measures the network with -network-probes; nil otherwise.
	mesh *meshRunner
	// coreOK is when a request to Core last got an answer; coreErr is the
	// last failure. Watchers read them.
	coreMu  sync.Mutex
	coreOK  time.Time
	coreErr string
	// lastChain is the certificate chain Core presented in the last
	// verified handshake; problemAt when an unverifiable certificate was
	// last reported (see trust.go). systemRoots returns the system's
	// authorities; tests replace it. reports tracks the reports still being
	// sent, so tests can wait for them before the next client starts.
	lastChain   []*x509.Certificate
	problemAt   time.Time
	reports     sync.WaitGroup
	systemRoots func() (*x509.CertPool, error)
	// install is "systemd" or "windows" when the agent runs as the system
	// service and can upgrade itself (nativeupgrade.go); upgradeCommand runs
	// systemd-run and the new binary there, replaced in tests. confirmOnce
	// confirms a pending upgrade once Core has been reached.
	install        string
	upgradeCommand func(ctx context.Context, name string, args ...string) (string, error)
	confirmOnce    sync.Once
	// signedTasks requires task signatures (see storedIdentity); seen holds
	// the IDs of tasks accepted, until their deadline, so none runs twice;
	// artifacts the digests of accepted tasks' artifacts by task ID.
	taskMu sync.Mutex
	// renewBy is when Core last asked for a renewal (Identity.RenewBy).
	renewBy     time.Time
	signedTasks bool
	// instance identifies this process to Core (Poll.Instance): a task
	// is confirmed to one process only.
	instance  string
	seen      map[string]time.Time
	seenMu    sync.Mutex // serialises writes of seen-tasks.json
	artifacts map[string]string
	// crowdsecBusy is held while a CrowdSec plan or backup changes or stops
	// CrowdSec (crowdsecmanage.go): one at a time.
	crowdsecBusy sync.Mutex
	// trusted is when Core's authority and task key were last refreshed.
	trusted time.Time
	// obs collects metrics and logs once Core sends collection settings.
	// ownName is the agent container's name, when it runs in one.
	ownName string
	obs     *observer
	obsOnce sync.Once
	// fw keeps a firewall change waiting for confirmation (fwmanage.go).
	fw     *fwManager
	fwOnce sync.Once
	// ids is the intrusion detection rule change manager (idsmanage.go).
	ids     *idsManager
	idsOnce sync.Once
}

// coreState reports when Core last answered and the last failure.
func (c *Client) coreState() (time.Time, string) {
	c.coreMu.Lock()
	defer c.coreMu.Unlock()
	return c.coreOK, c.coreErr
}

// reached records whether a request reached Core: any answer below 500
// means it is up; proxies answer 502–504 when it is not.
func (c *Client) reached(status int, err error) {
	c.coreMu.Lock()
	defer c.coreMu.Unlock()
	switch {
	case err != nil:
		c.coreErr = err.Error()
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			c.coreErr = urlErr.Err.Error()
		}
	case status >= 500:
		c.coreErr = fmt.Sprintf("HTTP %d", status)
	default:
		c.coreOK = time.Now()
	}
}

func New(config Config) (*Client, error) {
	u, err := url.Parse(config.Core)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("Core must be an HTTPS origin")
	}
	if !filepath.IsAbs(config.Socket) || !filepath.IsAbs(config.StateFile) || (config.HostRoot != "" && !filepath.IsAbs(config.HostRoot)) || (config.Checkouts != "" && !filepath.IsAbs(config.Checkouts)) || (config.SecretFiles != "" && !filepath.IsAbs(config.SecretFiles)) || (config.Projects != "" && !filepath.IsAbs(config.Projects)) {
		return nil, errors.New("Socket, identity file, host root, checkouts and projects directories must be absolute paths")
	}
	config.Core = strings.TrimRight(config.Core, "/")
	switch config.Profile {
	case "":
		config.Profile = agentprotocol.ProfileServer
	case agentprotocol.ProfileServer, agentprotocol.ProfileWorkstation:
	default:
		return nil, errors.New("The profile is server or workstation")
	}
	if config.HostScriptUsers, err = ParseHostScriptUsers(strings.Join(config.HostScriptUsers, ",")); err != nil {
		return nil, err
	}
	protectOwnFiles(config)
	useBundled(&config)
	var caFile []byte
	if config.CAFile != "" {
		if caFile, err = os.ReadFile(config.CAFile); err != nil {
			return nil, err
		}
		if !x509.NewCertPool().AppendCertsFromPEM(caFile) {
			return nil, errors.New("Invalid Core CA file")
		}
	}
	c := &Client{config: config, goos: config.System, procRoot: firstNonEmpty(config.ProcRoot, "/"), osCommand: config.OSCommand, caFile: caFile, docker: &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialDocker(ctx, config.Socket)
	}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	c.terminals = make(chan struct{}, 16)
	c.hostScripts = make(chan struct{}, agentprotocol.HostScriptConcurrent)
	c.tenantSlots = make(chan struct{}, tenantConcurrent)
	c.fileChannels = make(chan struct{}, filechannel.MaxChannels)
	c.seen, c.artifacts = map[string]time.Time{}, map[string]string{}
	c.loadSeen()
	c.loadPersonal()
	c.instance = newInstance()
	if config.Uptime {
		c.uptime = newUptime(c)
	}
	if !config.Kubernetes {
		c.images = newImageWatch(c)
	}
	if config.NetworkProbes {
		c.mesh = newMesh(c)
	}
	if config.Kubernetes {
		if err = c.configureKubernetes(); err != nil {
			return nil, err
		}
	}
	c.identifyContainer()
	c.identifyInstall()
	// A firewall change left waiting by a stopped agent is rolled back now
	// if its window passed, or when it does: Core need not answer, and the
	// agent need not still run with -firewall-manage.
	c.recoverFirewall()
	c.recoverIDS()
	c.cleanHostScripts()
	c.install = agentprotocol.Install
	restrictions := "none"
	if config.DockerRestricted {
		restrictions = "docker"
	}
	agentprotocol.SetInfo(&agentprotocol.Restrictions, restrictions)
	agentprotocol.SetInfo(&agentprotocol.Options, agentprotocol.FormatOptions(config.Options()))
	// Tenant work needs the tenant network fence, which needs the host
	// root and the host's network namespace: without them the agent
	// reports no policy and gets no tenant work.
	agentprotocol.SetInfo(&agentprotocol.Tenancy, c.tenancyPolicy())
	if err := keepPrivate(config.StateFile); err != nil {
		return nil, fmt.Errorf("The identity file is not private: %w", err)
	}
	raw, err := os.ReadFile(config.StateFile)
	if err == nil {
		var saved storedIdentity
		if json.Unmarshal(raw, &saved) != nil || saved.Core != config.Core {
			return nil, errors.New("Identity belongs to another Core or is invalid")
		}
		if _, err = privateKey(saved.Identity); err != nil {
			return nil, err
		}
		c.identity, c.signedTasks = saved.Identity, saved.SignedTasks
		// An identity with Core's authority but no task key was saved by
		// an agent from before Security 12, which trusted the system's
		// authorities as well as Core's. Keep trusting both, so an upgrade
		// never cuts the agent off a Core it reached before; Settings →
		// HTTPS → Agent Trust can narrow it later.
		if c.identity.CoreTrust == "" && c.identity.CoreCA != "" && c.identity.TaskKey == "" {
			c.identity.CoreTrust = agentprotocol.TrustBoth
			if err := c.writeState(c.identity); err != nil {
				return nil, err
			}
			slog.Info("Trusting the system's certificate authorities for Core as well as its own, as the previous version of the agent did; Settings → HTTPS → Agent Trust in Core changes this")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	// Core's HTTPS is verified against the system roots, -ca and the CA
	// Core sent at enrolment, rebuilt for each connection (see dialCore).
	c.http = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialTLSContext: c.dialCore, ForceAttemptHTTP2: false},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if config.CAFingerprint != "" && c.identity.CoreCA == "" {
		if c.pinnedCA, err = fetchPinnedCA(config.Core, config.CAFingerprint); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// dialCore opens a verified TLS connection to Core. It offers the agent
// protocol name, so a Core that terminates TLS itself asks for the
// agent's certificate and the connection is mutually authenticated; behind
// a TLS-terminating proxy, the signed requests alone authenticate it.
func (c *Client) dialCore(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	raw, err := (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: c.roots(),
		NextProtos: []string{"http/1.1", agentprotocol.ALPN}, GetClientCertificate: c.clientCertificate})
	hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err = conn.HandshakeContext(hctx); err != nil {
		raw.Close()
		if verr, ok := asVerificationError(err); ok {
			return nil, c.untrusted(verr)
		}
		return nil, err
	}
	c.sawChain(conn.ConnectionState().PeerCertificates)
	return conn, nil
}

// clientCertificate presents the agent's identity, or nothing before it has
// one (enrolment).
func (c *Client) clientCertificate(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	c.mu.RLock()
	identity := c.identity
	c.mu.RUnlock()
	if identity.ID == "" {
		return &tls.Certificate{}, nil
	}
	key, err := privateKey(identity)
	if err != nil {
		return &tls.Certificate{}, nil
	}
	der, _ := base64.StdEncoding.DecodeString(identity.Certificate)
	// An expired certificate would fail the handshake; without one, Core
	// may still accept a renewal within the grace an administrator set.
	if c, err := x509.ParseCertificate(der); err == nil && time.Now().After(c.NotAfter) {
		return &tls.Certificate{}, nil
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// fetchPinnedCA downloads Core's certificate authority from
// /agent/v1/ca.pem and accepts it only when its SHA-256 fingerprint (of
// the DER certificate, as Settings shows it) is the one given. The download
// itself cannot be verified yet; the fingerprint, copied from Core's
// signed-in UI, is what authenticates it, and nothing else is sent or
// trusted on that connection.
func fetchPinnedCA(core, fingerprint string) (string, error) {
	want := strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(fingerprint))
	if len(want) != 64 {
		return "", errors.New("-ca-fingerprint must be a SHA-256 fingerprint (64 hex digits, colons allowed)")
	}
	// The fingerprint below authenticates what this connection returns.
	insecure := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true} // #nosec G402 -- checked against the pinned fingerprint
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: insecure},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(core + "/agent/v1/ca.pem")
	if err != nil {
		return "", fmt.Errorf("download Core's certificate authority: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("download Core's certificate authority: HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return "", err
	}
	for rest := body; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		sum := sha256.Sum256(block.Bytes)
		if hex.EncodeToString(sum[:]) != want {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !cert.IsCA {
			return "", errors.New("the certificate matching -ca-fingerprint is not a certificate authority")
		}
		return string(pem.EncodeToMemory(block)), nil
	}
	return "", errors.New("Core's certificate authority does not match -ca-fingerprint; check the fingerprint in Settings → HTTPS")
}
func privateKey(identity agentprotocol.Identity) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(identity.PrivateKey)
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, errors.New("Invalid agent private key")
	}
	certDER, err := base64.StdEncoding.DecodeString(identity.Certificate)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, err
	}
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	key := ed25519.PrivateKey(raw)
	if !ok || !bytes.Equal(pub, key.Public().(ed25519.PublicKey)) || cert.Subject.CommonName != identity.ID {
		return nil, errors.New("Agent identity does not match its private key")
	}
	return key, nil
}
func makeCSR() (string, ed25519.PrivateKey, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", nil, err
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	return base64.StdEncoding.EncodeToString(der), key, err
}
func (c *Client) save(identity agentprotocol.Identity) error {
	if _, err := privateKey(identity); err != nil {
		return err
	}
	// Keep trusting Core's authority when a response leaves it out (older
	// Core, or a publicly trusted certificate since).
	c.mu.RLock()
	if identity.CoreCA == "" {
		identity.CoreCA = c.identity.CoreCA
	}
	if identity.CoreCA == "" {
		identity.CoreCA = c.pinnedCA
	}
	// The trust mode changes only through refreshTrust, which checks it.
	identity.CoreTrust = c.identity.CoreTrust
	// The task key is pinned: the first one received stays, whatever a
	// later answer says.
	if pinned := c.identity.TaskKey; pinned != "" {
		if identity.TaskKey != pinned && identity.TaskKey != "" {
			slog.Warn("Core sent a different task key; keeping the pinned one (re-enrol the server to change it)")
		}
		identity.TaskKey = pinned
	}
	c.mu.RUnlock()
	if err := c.writeState(identity); err != nil {
		return err
	}
	c.mu.Lock()
	c.identity = identity
	c.mu.Unlock()
	// The uptime plan is sealed with a key derived from the identity key.
	if c.uptime != nil {
		c.uptime.reseal()
	}
	// New connections present the new certificate (mutual TLS).
	if c.http != nil {
		if t, ok := c.http.Transport.(*http.Transport); ok {
			t.CloseIdleConnections()
		}
	}
	return nil
}

// writeState replaces the identity file atomically with identity and
// whether signed tasks are required.
func (c *Client) writeState(identity agentprotocol.Identity) error {
	c.taskMu.Lock()
	signed := c.signedTasks
	c.taskMu.Unlock()
	dir := filepath.Dir(c.config.StateFile)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(storedIdentity{c.config.Core, identity, signed})
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".identity-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err = file.Chmod(0600); err == nil {
		_, err = file.Write(raw)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = keepPrivate(temp); err != nil {
		return err
	}
	return os.Rename(temp, c.config.StateFile)
}

// acceptTask decides whether to run a task from Core. Once a task key is
// pinned, which a current Core sends at enrolment, every task must carry a
// signature that verifies (for this agent, unchanged, before its deadline);
// unsigned tasks are refused from the moment the key is stored (Security
// 18). Only an agent enrolled with a Core from before task keys, which has
// none, accepts unsigned tasks, and -require-signed-tasks refuses even
// those. A task ID runs at most once, across restarts (seen.go).
func (c *Client) acceptTask(task agentprotocol.Task) error {
	c.mu.RLock()
	id, encoded := c.identity.ID, c.identity.TaskKey
	c.mu.RUnlock()
	now := time.Now()
	c.taskMu.Lock()
	c.pruneSeen(now)
	_, dup := c.seen[task.ID]
	required := c.signedTasks || c.config.RequireSignedTasks || encoded != ""
	wasSigned := c.signedTasks
	c.taskMu.Unlock()
	if task.ID == "" {
		return errors.New("task has no ID")
	}
	if dup {
		return errDuplicateTask
	}
	verified := false
	if encoded == "" {
		if required {
			return errors.New("signed tasks are required but no task key is pinned; re-enrol the server")
		}
	} else {
		pub, _ := base64.StdEncoding.DecodeString(encoded)
		if err := agentprotocol.VerifyTask(id, task, ed25519.PublicKey(pub), now); err != nil {
			return err
		}
		// Core always signs an artifact's digest with the task; one
		// without would be downloaded unchecked.
		if task.Artifact && task.ArtifactSHA256 == "" {
			return errors.New("task has an artifact but no signed digest for it")
		}
		verified = true
	}
	deadline := task.Deadline
	if deadline.IsZero() || deadline.Sub(now) > agentprotocol.MaxTaskLifetime {
		deadline = now.Add(agentprotocol.MaxTaskLifetime)
	}
	c.taskMu.Lock()
	c.seen[task.ID] = deadline
	if task.ArtifactSHA256 != "" {
		c.artifacts[task.ID] = task.ArtifactSHA256
	}
	c.signedTasks = c.signedTasks || verified
	c.taskMu.Unlock()
	// A task whose ID is not on disk could run again after a restart, if
	// Core offered it again: it is refused (and stays refused in memory).
	if err := c.saveSeen(); err != nil {
		slog.Error("Could not record task as run", "task_id", task.ID, "error", err)
		return fmt.Errorf("could not record the task's ID on disk, so it was not run: %w", err)
	}
	if verified && !wasSigned {
		c.mu.RLock()
		identity := c.identity
		c.mu.RUnlock()
		if err := c.writeState(identity); err != nil {
			slog.Error("Could not record that Core signs tasks", "error", err)
		}
	}
	return nil
}

// errDuplicateTask is a task ID offered again. Core offers a task again
// when it did not confirm it to this agent (the poll's answer may have
// been lost); the process that has it waits for Core's confirmation (see
// confirm) and the offer is ignored, so the task never runs twice.
var errDuplicateTask = errors.New("task was already accepted once")

// refuse tells Core a task was not run.
func (c *Client) refuse(ctx context.Context, task agentprotocol.Task, err error) {
	slog.WarnContext(ctx, "Refused task", "kind", task.Kind, "task_id", task.ID, "error", err)
	out := &resultWriter{c: c, ctx: ctx, id: task.ID, status: 403, header: http.Header{}}
	_ = out.send(nil, true, fmt.Errorf("The agent refused this task: %w", err))
}

// trustEvery is how often the agent asks Core what to trust: at start and
// then hourly, so moving Core to a publicly trusted certificate reaches
// every agent before the certificate changes.
var trustEvery = time.Hour

// refreshTrust asks Core, at start and every trustEvery, for the authority
// to trust for its HTTPS (which changes when the local authority is
// rotated), the trust mode (see trust.go) and, if none is pinned yet, its
// task key. Cores without the operation are left alone.
func (c *Client) refreshTrust(ctx context.Context) {
	c.taskMu.Lock()
	due := time.Since(c.trusted) > trustEvery
	if due {
		c.trusted = time.Now()
	}
	c.taskMu.Unlock()
	if !due {
		return
	}
	var answer agentprotocol.Identity
	_, got, err := c.send(ctx, "trust", struct{}{}, &answer, true)
	if err != nil {
		return
	}
	c.mu.RLock()
	identity := c.identity
	c.mu.RUnlock()
	if err := c.answerTrusted(identity, answer, got); err != nil {
		slog.WarnContext(ctx, "Ignoring Core's trust answer; keeping the current trust", "error", err)
		return
	}
	changed := false
	if answer.CoreCA != "" && answer.CoreCA != identity.CoreCA && c.caFile == nil {
		identity.CoreCA, changed = answer.CoreCA, true
	}
	if identity.TaskKey == "" && answer.TaskKey != "" {
		identity.TaskKey, changed = answer.TaskKey, true
	}
	if agentprotocol.ValidTrust(answer.CoreTrust) && answer.CoreTrust != identity.CoreTrust {
		if mode := c.adoptTrust(answer.CoreTrust, identity); mode != identity.CoreTrust {
			identity.CoreTrust, changed = mode, true
			slog.InfoContext(ctx, "Core set how this agent trusts its certificate", "mode", mode)
		}
	}
	if answer.RenewBy != nil {
		c.taskMu.Lock()
		c.renewBy = *answer.RenewBy
		c.taskMu.Unlock()
	}
	if !changed {
		return
	}
	if err := c.writeState(identity); err != nil {
		slog.ErrorContext(ctx, "Could not save Core's trust", "error", err)
		return
	}
	c.mu.Lock()
	c.identity = identity
	c.mu.Unlock()
}

// postWith sends one signed request through client, other than the agent's
// own (see reportTrustProblem), and reads only its status.
func (c *Client) postWith(ctx context.Context, client *http.Client, path string, in any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.config.Core+"/agent/v1/"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.mu.RLock()
	identity := c.identity
	c.mu.RUnlock()
	key, err := privateKey(identity)
	if err != nil {
		return err
	}
	agentprotocol.Sign(req, body, identity.Certificate, key)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return nil
}

func (c *Client) post(ctx context.Context, path string, in, out any, signed bool) (int, error) {
	status, _, err := c.send(ctx, path, in, out, signed)
	return status, err
}

// reply is what an Identity answer (trust or renewal) needs to be checked:
// the nonce of the request it answers and the chain Core presented on the
// connection that carried it.
type reply struct {
	nonce string
	chain []*x509.Certificate
}

// send is post that also returns the request's nonce and the connection's
// certificate chain.
func (c *Client) send(ctx context.Context, path string, in, out any, signed bool) (int, reply, error) {
	var a reply
	body, err := json.Marshal(in)
	if err != nil {
		return 0, a, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.config.Core+"/agent/v1/"+path, bytes.NewReader(body))
	if err != nil {
		return 0, a, err
	}
	req.Header.Set("Content-Type", "application/json")
	if signed {
		c.mu.RLock()
		identity := c.identity
		c.mu.RUnlock()
		key, err := privateKey(identity)
		if err != nil {
			return 0, a, err
		}
		agentprotocol.Sign(req, body, identity.Certificate, key)
		a.nonce = req.Header.Get("X-WMI-Nonce")
		// Core shows which servers trust what for its certificate.
		req.Header.Set("X-WMI-Agent-Trust", c.effectiveTrust())
		// And a native upgrade that was rolled back.
		if note := c.upgradeNote(); note != "" {
			req.Header.Set("X-WMI-Agent-Upgrade", note)
		}
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.reached(0, err)
		return 0, a, err
	}
	defer res.Body.Close()
	if res.TLS != nil {
		a.chain = res.TLS.PeerCertificates
	}
	c.reached(res.StatusCode, nil)
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, a, fmt.Errorf("Core rejected %s (HTTP %d)", path, res.StatusCode)
	}
	if signed {
		// An upgraded agent that reaches Core confirms its upgrade.
		c.confirmUpgrade()
	}
	if out != nil && res.StatusCode != 204 {
		err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
	}
	return res.StatusCode, a, err
}
func (c *Client) enroll(ctx context.Context) error {
	raw, err := os.ReadFile(c.config.KeyFile)
	if err != nil {
		return fmt.Errorf("read enrollment key file: %w", err)
	}
	csr, key, err := makeCSR()
	if err != nil {
		return err
	}
	var identity agentprotocol.Identity
	_, err = c.post(ctx, "enroll", agentprotocol.Enrollment{Key: strings.TrimSpace(string(raw)), Name: c.config.Name, CSR: csr, Kind: c.kind()}, &identity, false)
	if err != nil {
		return err
	}
	identity.PrivateKey = base64.StdEncoding.EncodeToString(key)
	if err = c.save(identity); err != nil {
		return fmt.Errorf("enrolled but could not persist identity: %w; revoke this server in Core before enrolling again", err)
	}
	// The administrator compares this with the fingerprint Core shows
	// before approving the server.
	sum := sha256.Sum256(key.Public().(ed25519.PublicKey))
	slog.InfoContext(ctx, "Identity fingerprint (Core shows it while the server waits for approval)", "fingerprint", hex.EncodeToString(sum[:]))
	return nil
}
func (c *Client) renew(ctx context.Context) error {
	c.mu.RLock()
	encoded := c.identity.Certificate
	c.mu.RUnlock()
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	if !renewDue(cert, c.renewRequested(), time.Now()) {
		return nil
	}
	csr, key, err := makeCSR()
	if err != nil {
		return err
	}
	var identity agentprotocol.Identity
	_, got, err := c.send(ctx, "renew", struct{ CSR string }{csr}, &identity, true)
	if err != nil {
		return err
	}
	// The new certificate is usable whoever sent it (it must match the new
	// key, and Core checks it on every request), but Core's authority and
	// task key come only from an answer the agent can trust.
	c.mu.RLock()
	current := c.identity
	c.mu.RUnlock()
	if err := c.answerTrusted(current, identity, got); err != nil {
		slog.WarnContext(ctx, "Keeping Core's authority and task key from before the renewal", "error", err)
		identity.CoreCA, identity.TaskKey = "", ""
	}
	identity.PrivateKey = base64.StdEncoding.EncodeToString(key)
	return c.save(identity)
}
func (c *Client) Run(ctx context.Context) error {
	if c.identity.ID == "" {
		if err := c.enroll(ctx); err != nil {
			return err
		}
		slog.InfoContext(ctx, "Server enrolled; identity saved")
	}
	// No restore test runs yet: any left from before the agent stopped goes.
	if c.config.StateFile != "" {
		for _, p := range sweepRestoreTests(filepath.Dir(c.config.StateFile), 0) {
			slog.InfoContext(ctx, "Removed a restore test directory left from before", "path", p)
		}
	}
	if c.uptime != nil {
		uctx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); c.uptime.run(uctx) }()
		defer func() { stop(); <-done }()
	}
	if c.images != nil {
		ictx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); c.images.run(ictx) }()
		defer func() { stop(); <-done }()
	}
	if c.mesh != nil {
		mctx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); c.mesh.run(mctx) }()
		defer func() { stop(); <-done }()
	}
	defer c.stopObserving()
	defer c.assistStop()
	// An agent that was killed or crashed could not empty them.
	c.dropSecretFiles(false)
	go c.watchSecretFiles(ctx)
	defer c.dropSecretFiles(true)
	if c.tenancyReady() == "" {
		fctx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); c.tenantFenceLoop(fctx) }()
		defer func() { stop(); <-done }()
	}
	if c.config.Async {
		return c.runAsync(ctx)
	}
	return c.serve(ctx, "standard")
}

// serve long-polls Core for operations. Asynchronous agents return when Core
// lets them sleep; standard agents serve until ctx ends.
func (c *Client) serve(ctx context.Context, mode string) error {
	slots := make(chan struct{}, 4)
	var workers sync.WaitGroup
	defer workers.Wait()
	retry := time.Second
	for ctx.Err() == nil {
		if err := c.renew(ctx); err != nil {
			slog.ErrorContext(ctx, "Certificate renewal failed", "error", err)
		}
		c.refreshTrust(ctx)
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		var task agentprotocol.Task
		status, err := c.post(ctx, "poll", agentprotocol.Poll{Mode: mode, Observe: c.observeDigest(), Instance: c.instance, Capabilities: []string{agentprotocol.SafeReoffer}, SecretFiles: c.config.SecretFiles}, &task, true)
		if err != nil {
			<-slots
			if ctx.Err() != nil {
				return nil
			}
			slog.WarnContext(ctx, "Agent connection failed; retrying", "retry_in", retry, "error", err)
			select {
			case <-time.After(retry):
			case <-ctx.Done():
				return nil
			}
			if retry < 30*time.Second {
				retry *= 2
			}
			continue
		}
		retry = time.Second
		if status == 204 {
			<-slots
			continue
		}
		if task.Kind == agentprotocol.SleepTask {
			<-slots
			return nil
		}
		if err := c.acceptTask(task); err != nil {
			<-slots
			if errors.Is(err, errDuplicateTask) {
				slog.DebugContext(ctx, "Task offered again; already accepted", "task_id", task.ID)
				continue
			}
			go c.refuse(ctx, task, err)
			continue
		}
		// Host Scripts can run for hours: they have their own small limit
		// instead of an operation slot, and more are refused.
		if task.Kind == agentprotocol.HostScriptTask {
			<-slots
			select {
			case c.hostScripts <- struct{}{}:
				workers.Add(1)
				go func() { defer workers.Done(); defer func() { <-c.hostScripts }(); c.execute(ctx, task) }()
			default:
				go c.refuse(ctx, task, fmt.Errorf("%d Host Scripts already run on this server; try again when one ends", agentprotocol.HostScriptConcurrent))
			}
			continue
		}
		// Tenant work has its own few slots, never the operation slots: a
		// tenant's Compose run may wait minutes (health checks, grace
		// periods), and tenants must not be able to keep the platform's
		// work on this server waiting. More is refused, to be retried.
		if task.Tenant != "" {
			<-slots
			if release, ok := c.tenantSlot(); ok {
				workers.Add(1)
				go func() { defer workers.Done(); defer release(); c.execute(ctx, task) }()
			} else {
				go c.refuse(ctx, task, errTenantBusy)
			}
			continue
		}
		// Terminals are long-lived; they must not hold one of the operation slots.
		if task.Kind == "terminal" {
			<-slots
			workers.Add(1)
			go func() { defer workers.Done(); c.terminal(ctx, task) }()
			continue
		}
		// Nor may a watch of the firewall, of which there is one at a time.
		if task.Kind == agentprotocol.FirewallWatchTask {
			<-slots
			if c.fwWatching.CompareAndSwap(false, true) {
				workers.Add(1)
				go func() { defer workers.Done(); defer c.fwWatching.Store(false); c.execute(ctx, task) }()
			} else {
				go c.refuse(ctx, task, errors.New("The firewall is being watched already"))
			}
			continue
		}
		workers.Add(1)
		go func() { defer workers.Done(); defer func() { <-slots }(); c.execute(ctx, task) }()
	}
	return nil
}

// The task lease: the first renewal Core answers 200 confirms the task to
// this process (see confirm), and nothing runs before it; then one every
// leaseEvery. The lease is lost when Core says the task is no longer active
// (it ended, was canceled, offered to another process, or Core restarted),
// or when no renewal got through for leaseGrace. A slow or failed renewal
// alone does not end the work: on a busy Core one often takes longer than
// the interval, so each may take what is left of the grace, and at least
// the client's own timeout. The work therefore stops within leaseGrace +
// leaseEvery + requestTimeout (125 seconds) of the last renewal, before
// Core gives up on it (150 seconds).
var (
	leaseEvery = 5 * time.Second
	leaseGrace = 90 * time.Second
)

// requestTimeout is the longest a request to Core may take.
const requestTimeout = 30 * time.Second

// errNotConfirmed is a task Core did not confirm to this process.
var errNotConfirmed = errors.New("Core did not confirm the operation to this agent")

// renewLease sends one lease renewal for task id, whose lease was last
// renewed at renewed.
func (c *Client) renewLease(ctx context.Context, id string, renewed time.Time) (int, error) {
	leaseCtx, stop := context.WithTimeout(ctx, max(leaseGrace-time.Since(renewed), requestTimeout))
	defer stop()
	return c.post(leaseCtx, "lease", agentprotocol.Lease{ID: id, Instance: c.instance}, nil, true)
}

// confirm sends a task's first lease and waits for Core to confirm it to
// this process. Every Core has the lease operation, so a 404 comes from
// something in front of Core (a proxy while Core restarts) and confirms
// nothing. Without a confirmation, nothing of the task runs: Core ended it (410:
// it was canceled, or offered to another process of this agent), or none
// got through for leaseGrace, and Core may offer it again.
func (c *Client) confirm(ctx context.Context, id string) error {
	start := time.Now()
	for {
		status, err := c.renewLease(ctx, id, start)
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case status == http.StatusGone:
			return errNotConfirmed
		case time.Since(start) > leaseGrace:
			return fmt.Errorf("%w within %s: %v", errNotConfirmed, leaseGrace, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(leaseEvery):
		}
	}
}

// lease renews a task's lease until ctx ends, and cancels the task when the
// lease is lost.
func (c *Client) lease(ctx context.Context, cancel context.CancelFunc, id string) {
	renewed := time.Now()
	for {
		status, err := c.renewLease(ctx, id, renewed)
		switch {
		case ctx.Err() != nil:
			return
		case err == nil:
			renewed = time.Now()
		case status == http.StatusGone:
			slog.WarnContext(ctx, "Core ended the operation; stopping it", "task_id", id)
			cancel()
			return
		case time.Since(renewed) > leaseGrace:
			slog.WarnContext(ctx, "Lost the operation's lease; stopping it", "task_id", id, "error", err)
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(leaseEvery):
		}
	}
}

// resultWriter sends a task's results to Core in order, each with its
// sequence number. A result Core did not take (it was busy, or briefly
// unreachable) is kept and sent again with the same number: a 409 says an
// earlier attempt got through, and a 410 that Core no longer has the task.
// Up to resultBuffer is kept while the work goes on; past it, and for the
// final result, the writer waits, backing off, for up to resultPatience.
type resultWriter struct {
	c        *Client
	ctx      context.Context // delivery: outlives the work's own deadline
	id       string
	sequence int
	status   int
	header   http.Header
	mu       sync.Mutex
	queue    []agentprotocol.Result
	size     int
	// ended is set once Core answered 410; stop then stops the work.
	ended bool
	stop  context.CancelFunc
}

// The bounds of result delivery (tests shorten them).
var (
	resultBuffer   = 8 << 20
	resultRetry    = time.Second
	resultRetryMax = 15 * time.Second
	resultPatience = 90 * time.Second
)

// errTaskEnded is Core answering 410: it no longer has the task.
var errTaskEnded = errors.New("Core no longer has this operation")

func (w *resultWriter) send(body []byte, done bool, operationErr error) error {
	result := agentprotocol.Result{ID: w.id, Status: w.status, Header: w.header.Clone(), Body: body, Done: done, Instance: w.c.instance}
	if operationErr != nil {
		result.Error = operationErr.Error()
	}
	w.queue = append(w.queue, result)
	w.size += len(body)
	err := w.flush(done || w.size > resultBuffer)
	if done && errors.Is(err, errTaskEnded) {
		return nil // nothing is waiting for it
	}
	return err
}

// flush sends the kept results in order; with wait, until all are taken.
func (w *resultWriter) flush(wait bool) error {
	backoff, since := resultRetry, time.Time{}
	for len(w.queue) > 0 && !w.ended {
		result := w.queue[0]
		result.Sequence = w.sequence
		status, err := w.c.post(w.ctx, "result", result, nil, true)
		switch {
		case err == nil, status == http.StatusConflict:
			w.queue, w.size, w.sequence = w.queue[1:], w.size-len(result.Body), w.sequence+1
			backoff, since = resultRetry, time.Time{}
			continue
		case status == http.StatusGone:
			w.ended = true
		case status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge:
			return err // Core refuses it: sending it again would not help
		case !wait:
			return nil
		default:
			if since.IsZero() {
				since = time.Now()
			}
			if time.Since(since) > resultPatience {
				return fmt.Errorf("Core did not take the operation's results for %s: %w", resultPatience, err)
			}
			select {
			case <-w.ctx.Done():
				return w.ctx.Err()
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, resultRetryMax)
		}
	}
	if w.ended {
		w.queue, w.size = nil, 0
		if w.stop != nil {
			w.stop()
		}
		return errTaskEnded
	}
	return nil
}

func (w *resultWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	written := 0
	for len(p) > 0 {
		n := len(p)
		if n > 64<<10 {
			n = 64 << 10
		}
		if err := w.send(bytes.Clone(p[:n]), false, nil); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}
func (c *Client) execute(parent context.Context, task agentprotocol.Task) {
	deadline, limit := task.Deadline, 2*time.Hour
	if task.Kind == "backup" || task.Kind == "os-update" || task.Kind == agentprotocol.HostScriptTask || task.Kind == agentprotocol.StackRelocateTask {
		limit = 24 * time.Hour
	}
	if deadline.IsZero() || time.Until(deadline) > limit {
		deadline = time.Now().Add(limit)
	}
	// life carries the lease and the delivery of results: it outlives the
	// work's deadline until the final result is delivered.
	life, endLife := context.WithCancel(parent)
	defer endLife()
	ctx, cancel := context.WithDeadline(life, deadline)
	defer cancel()
	defer func() {
		c.taskMu.Lock()
		delete(c.artifacts, task.ID)
		c.taskMu.Unlock()
	}()
	// Nothing runs before Core has confirmed the task to this process: one
	// it does not confirm did not run here, so Core may offer it again.
	// Losing the lease then cancels the work; an engine mutation already
	// accepted by Docker may still finish. The lease keeps its own copy of
	// the ID: task is replaced below once the tenant policy has checked it.
	id := task.ID
	if err := c.confirm(ctx, id); err != nil {
		slog.WarnContext(ctx, "Operation not run: Core did not confirm it", "task_id", id, "kind", task.Kind, "error", err)
		return
	}
	go c.lease(life, cancel, id)
	// Tenant work is checked against the tenant workload policy before
	// anything runs, whatever Core sent (tenantpolicy.go).
	checked, terr := c.tenantTask(ctx, task)
	if terr != nil {
		c.refuse(life, task, terr)
		return
	}
	task = checked
	if err := c.workstationRefuses(task); err != nil {
		c.refuse(life, task, err)
		return
	}
	if c.windows() && notOnWindows[task.Kind] {
		c.refuse(life, task, errors.New("This is not available on Windows"))
		return
	}
	if err := c.personalRefuses(task); err != nil {
		c.refuse(life, task, err)
		return
	}
	if task.Tenant != "" {
		// A network the task created is fenced before the next task can
		// start anything on it (tenantnet.go).
		defer func() {
			if err := c.tenantFence(context.WithoutCancel(ctx)); err != nil {
				slog.WarnContext(ctx, "Tenant network fence not loaded", "error", err)
			}
		}()
	}
	out := &resultWriter{c: c, ctx: life, id: task.ID, status: 200, header: http.Header{}, stop: cancel}
	var err error
	switch task.Kind {
	case "docker":
		var target *url.URL
		target, err = url.Parse(task.Path)
		if err == nil && (target.IsAbs() || target.Host != "" || !strings.HasPrefix(task.Path, "/") || strings.HasPrefix(task.Path, "//")) {
			err = errors.New("Invalid local engine path")
		}
		if err == nil {
			err = c.checkDocker(task.Method, task.Path, task.Body)
		}
		if err == nil {
			// A request body too large for the task, such as a volume archive,
			// comes from Core as the task's artifact.
			var body io.Reader = bytes.NewReader(task.Body)
			if task.Artifact {
				var artifact io.ReadCloser
				if artifact, err = c.download(ctx, task.ID); err == nil {
					defer artifact.Close()
					body = artifact
				}
			}
			var req *http.Request
			if err == nil {
				req, err = http.NewRequestWithContext(ctx, task.Method, "http://docker"+task.Path, body)
			}
			if err == nil {
				req.Header.Set("Content-Type", task.Header.Get("Content-Type"))
				// Registry credentials for pulls, resolved by Core for this request only.
				if auth := task.Header.Get("X-Registry-Auth"); auth != "" {
					req.Header.Set("X-Registry-Auth", auth)
				}
				// An image export that stalls (Docker sends nothing) is stopped
				// rather than holding the operation slot until the deadline.
				var stalled *idleWatch
				if task.Method == http.MethodGet && imageExport.MatchString(strings.SplitN(task.Path, "?", 2)[0]) {
					stalled = watchIdle(exportIdle, cancel)
					defer stalled.stop()
				}
				var res *http.Response
				res, err = c.docker.Do(req)
				if err == nil {
					out.status = res.StatusCode
					out.header.Set("Content-Type", res.Header.Get("Content-Type"))
					err = out.send(nil, false, nil)
					if err == nil {
						var body io.Reader = res.Body
						if stalled != nil {
							body = stalled.reader(res.Body)
						}
						_, err = io.Copy(out, body)
					}
					res.Body.Close()
				}
				if err != nil && stalled.fired() {
					err = fmt.Errorf("Docker sent no data for %s, so the image export was stopped", exportIdle)
				}
			}
		}
	// Under -docker-restricted, Compose definitions are checked as sent and,
	// before anything runs, as Compose resolves them (restrictProject).
	case "compose":
		if err = c.checkCompose(task.Definition, nil); err != nil {
			break
		}
		if len(task.Definition) > 1<<20 {
			err = errors.New("Compose definition too large")
		} else {
			env := c.restrictProject(environments.Environment{Endpoint: c.dockerHost()})
			if task.Tenant != "" {
				// A tenant's file is also checked as Compose itself resolves
				// it before anything runs (tenantpolicy.go, tenantCompose).
				env = tenantProject(env)
			}
			if task.Tenant != "" && task.Action == "deploy" {
				// Networks first, without starting anything, then the fence
				// over them, then the start: no tenant container runs on a
				// network the fence does not cover yet (tenantnet.go).
				if err = (&stacks.Module{}).ExecuteDefinition(ctx, "create", task.Project, task.Definition, env, nil, out); err == nil {
					err = c.tenantFence(ctx)
				}
			}
			if err == nil {
				err = (&stacks.Module{}).ExecuteDefinition(ctx, task.Action, task.Project, task.Definition, env, nil, out)
			}
		}
	// v3 may carry a Stack command (agentprotocol.ComposeV3Task), which
	// runs in the Stack's working directory below WMI_STACK_DIRS and is
	// refused under -docker-restricted (restrictProject's Security).
	case "compose-v2", agentprotocol.ComposeV3Task:
		if err = checkBundleCommand(task.Kind, task.Body); err != nil {
			break
		}
		if err = c.checkCompose(task.Definition, task.Body); err != nil {
			break
		}
		if len(task.Definition)+len(task.Body) > 2<<20 {
			err = errors.New("Compose bundle too large")
		} else {
			err = (&stacks.Module{ProjectsDir: c.config.Projects, StackDirs: c.config.StackDirs}).ExecuteBundle(ctx, task.Action, task.Project, task.Definition, task.Body, c.restrictProject(environments.Environment{Endpoint: c.dockerHost()}), nil, out)
		}
	case "stats":
		// Aggregate usage only; unlike host management this needs no -host-root.
		var sample *hoststats.Sample
		if sample, err = hoststats.Collect(ctx, c.procRoot, 500*time.Millisecond); err == nil {
			var body []byte
			if body, err = json.Marshal(sample); err == nil {
				out.header.Set("Content-Type", "application/json")
				_, err = out.Write(body)
			}
		}
	case "kubernetes":
		err = c.kubernetes(ctx, task, out)
	case agentprotocol.SecretFilesTask:
		var body []byte
		var state agentprotocol.SecretFilesState
		if state, err = c.secretFiles(ctx, task); err == nil {
			if body, err = json.Marshal(state); err == nil {
				out.header.Set("Content-Type", "application/json")
				_, err = out.Write(body)
			}
		}
	case "checkout":
		err = c.checkout(ctx, task, out)
	// v3 is v2 from agents that check a working directory and moved bind
	// mounts; Core sends Git Stacks only as v3.
	// Under -docker-restricted their Compose files are checked after
	// extraction (restrictProject).
	case "compose-tree-v2", "compose-tree-v3":
		err = c.composeTreeV2(ctx, task, out)
	case "compose-tree":
		err = c.composeTree(ctx, task, out)
	case "build":
		if err = c.refuseUnchecked("image builds"); err == nil {
			err = c.build(ctx, task, out)
		}
	case "backup":
		err = c.backup(ctx, task, out, out.header)
	case "os-update":
		err = c.osUpdate(ctx, task, out)
	case "os-reboot":
		err = c.osReboot(ctx, out)
	case "os-check":
		var body []byte
		if body, err = json.Marshal(c.osCheck(ctx)); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case "os-candidates", "os-processes", "os-restart":
		var result any
		switch task.Kind {
		case "os-candidates":
			result = c.osCandidates(ctx, task)
		case "os-processes":
			result = c.osProcesses(ctx, task)
		default:
			result, err = c.osRestart(ctx, task, io.Discard)
		}
		if err == nil {
			var body []byte
			if body, err = json.Marshal(result); err == nil {
				out.header.Set("Content-Type", "application/json")
				_, err = out.Write(body)
			}
		}
	case "packages":
		out.header.Set("Content-Type", "application/x-tar")
		if c.windows() {
			err = c.windowsPackages(ctx, out)
		} else {
			err = c.packages(out)
		}
	case agentprotocol.Fail2banStatusTask, agentprotocol.Fail2banActionTask, agentprotocol.CrowdSecStatusTask, agentprotocol.CrowdSecActionTask:
		var result any
		switch task.Kind {
		case agentprotocol.Fail2banStatusTask:
			result = c.fail2banStatus(ctx)
		case agentprotocol.Fail2banActionTask:
			result = c.fail2banAction(ctx, task)
		case agentprotocol.CrowdSecStatusTask:
			result = c.crowdsecStatus(ctx)
		default:
			result = c.crowdsecAction(ctx, task)
		}
		var body []byte
		if body, err = json.Marshal(result); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.CrowdSecConfigTask, agentprotocol.CrowdSecApplyTask, agentprotocol.CrowdSecBackupTask:
		// CrowdSec hub and configuration management (crowdsecmanage.go):
		// fixed programs and files only, masked reads, validated plans.
		var result any
		switch task.Kind {
		case agentprotocol.CrowdSecConfigTask:
			result = c.crowdsecConfig(ctx, task)
		case agentprotocol.CrowdSecApplyTask:
			result = c.crowdsecApply(ctx, task)
		default:
			result = c.crowdsecBackup(ctx, task)
		}
		var body []byte
		if body, err = json.Marshal(result); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.FirewallStateTask:
		// Read-only: fixed commands and files (internal/agent/firewall.go).
		var body []byte
		if body, err = json.Marshal(c.firewallState(ctx, task)); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.FirewallWatchTask:
		// Read-only, the same commands and files (internal/agent/fwwatch.go).
		out.header.Set("Content-Type", "application/x-ndjson")
		err = c.firewallWatch(ctx, task, out)
	case agentprotocol.FIMScanTask:
		// Read-only: metadata and hashes of files below allowed paths, never
		// their contents (internal/agent/fim.go).
		var body []byte
		if body, err = json.Marshal(c.fimScan(ctx, task)); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.FirewallApplyTask, agentprotocol.FirewallConfirmTask, agentprotocol.FirewallRollbackTask:
		// Changes to WeManageIt's own nftables table only, with -firewall-
		// manage, the agent's own checks and its automatic rollback
		// (internal/agent/fwmanage.go).
		var result any
		if task.Kind == agentprotocol.FirewallApplyTask {
			result = c.firewallApply(ctx, task)
		} else {
			result = c.firewallChange(ctx, task)
		}
		var body []byte
		if body, err = json.Marshal(result); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.IDSReadTask, agentprotocol.IDSApplyTask, agentprotocol.IDSConfirmTask, agentprotocol.IDSRollbackTask:
		// Reads Suricata's and Zeek's logs in WeManageIt's own directories
		// (internal/agent/ids.go); rule changes go only to WeManageIt's own
		// rule files, with -ids-manage, the agent's own checks and its
		// automatic rollback (internal/agent/idsmanage.go).
		var result any
		switch task.Kind {
		case agentprotocol.IDSReadTask:
			result = c.idsRead(ctx, task)
		case agentprotocol.IDSApplyTask:
			result = c.idsApply(ctx, task)
		default:
			result = c.idsChange(ctx, task)
		}
		var body []byte
		if body, err = json.Marshal(result); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.ProxyLogTask:
		// Read-only: a checked access log file or a Traefik container's
		// output (internal/agent/proxylog.go).
		var body []byte
		if body, err = json.Marshal(c.proxyLog(ctx, task)); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.TrafficTask:
		// Read-only: the connection and socket tables, and DNS answers when
		// asked (internal/agent/traffic.go).
		var body []byte
		if body, err = json.Marshal(c.trafficSample(ctx, task)); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.ExposureListenTask, agentprotocol.ExposureScanTask:
		// Listening sockets and interface addresses (read-only), or an
		// external scan from this server, which needs -exposure-scanner
		// and keeps the agent's own caps (internal/agent/exposure.go).
		var result any
		if task.Kind == agentprotocol.ExposureListenTask {
			result = c.exposureListen(ctx, task)
		} else {
			result = c.exposureScan(ctx, task)
		}
		var body []byte
		if body, err = json.Marshal(result); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.NetworkFactsTask:
		// Read-only: interfaces, routes and neighbours (internal/agent/network.go).
		var body []byte
		if body, err = json.Marshal(c.networkFacts()); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.DrillReachTask:
		// Whether a recovery drill's Server can reach production
		// (internal/agent/drillreach.go).
		var body []byte
		if body, err = json.Marshal(c.drillReach(ctx, task)); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.DrillSandboxTask:
		// A recovery drill's internal network and sandbox container
		// (internal/agent/drillsandbox.go).
		var body []byte
		if body, err = json.Marshal(c.drillSandbox(ctx, task)); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.DeviceTask:
		// Typed device commands (internal/agent/device.go).
		var body []byte
		if body, err = json.Marshal(c.deviceTask(ctx, task)); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case "facts", "compliance-tool":
		var result any
		if task.Kind == "facts" {
			result = c.facts(ctx, task)
		} else {
			result = c.complianceTool(ctx, task)
		}
		var body []byte
		if body, err = json.Marshal(result); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.StackDriftTask:
		// Read-only: a Git Stack's directory, for config drift.
		var in agentprotocol.StackDriftRequest
		if len(task.Body) > 4<<20 || json.Unmarshal(task.Body, &in) != nil {
			err = errors.New("Invalid drift check")
			break
		}
		// An agent's projects belong to its own Server: no per-Server subdirectory.
		in.EnvironmentID = ""
		result := (&stacks.Module{ProjectsDir: c.config.Projects, StackDirs: c.config.StackDirs}).Probe(in)
		var body []byte
		if body, err = json.Marshal(result); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.StackCommandsTask:
		// Read-only: scripts in a Stack's working directory to suggest.
		var in agentprotocol.StackCommandsRequest
		if len(task.Body) > 64<<10 || json.Unmarshal(task.Body, &in) != nil {
			err = errors.New("Invalid Stack commands request")
			break
		}
		var body []byte
		if body, err = json.Marshal(stacks.DetectCommands(in.Directory, (&stacks.Module{ProjectsDir: c.config.Projects, StackDirs: c.config.StackDirs}).RunDirs(in.Directory))); err == nil {
			out.header.Set("Content-Type", "application/json")
			_, err = out.Write(body)
		}
	case agentprotocol.StackRelocateTask:
		err = c.relocateStack(ctx, task, out)
	case "http":
		err = c.relay(ctx, task, out)
	case agentprotocol.PreviewTask:
		err = c.previewHTTP(ctx, task, out)
	case agentprotocol.UptimePlanTask, agentprotocol.UptimeProbeTask:
		err = c.uptimeTask(ctx, task, out)
	case agentprotocol.ImageRulesTask:
		if c.images == nil {
			err = errors.New("Containers that start are not watched in a cluster")
			break
		}
		out.header.Set("Content-Type", "application/json")
		err = c.imageRules(task, out)
	case agentprotocol.NetMeshPlanTask, agentprotocol.NetMeshTraceTask:
		err = c.meshTask(ctx, task, out)
	case agentprotocol.NativeUpgradeTask:
		err = c.nativeUpgrade(ctx, task, out)
	case agentprotocol.ObserveConfigTask:
		err = c.observeTask(task, out)
	case agentprotocol.SSHHostTask:
		err = c.sshHost(ctx, task, out)
	case agentprotocol.SNMPReadTask:
		err = c.snmpRead(ctx, task, out)
	case agentprotocol.WakeTask:
		err = c.wake(ctx, task, out)
	case agentprotocol.HostScriptTask:
		err = c.hostScript(ctx, task, out, out.header)
	case FileConnectorInfoTask:
		out.header.Set("Content-Type", "application/json")
		err = c.fileConnectorInfo(out)
	case "host":
		var body []byte
		if c.windows() {
			out.status, body = hostAnswer(c.config.HostRoot, task.Action, func() (any, error) { return c.windowsHost(ctx, task.Action) })
		} else if hostinfo.IsChange(task.Action) {
			out.status, body = c.hostChange(ctx, task)
		} else {
			out.status, body = hostResult(c.config.HostRoot, task.Action, task.Path)
		}
		out.header.Set("Content-Type", "application/json")
		_, err = out.Write(body)
	default:
		err = errors.New("Unknown agent operation")
	}
	out.mu.Lock()
	defer out.mu.Unlock()
	if sendErr := out.send(nil, true, err); sendErr != nil {
		slog.WarnContext(ctx, "Could not deliver the operation's result to Core", "task_id", id, "error", sendErr)
	}
}

// hostResult answers a host-management request. Host access stays disabled unless
// the agent was started with -host-root; Core's per-environment switch also applies.
func hostResult(root, action, path string) (int, []byte) {
	return hostAnswer(root, action, func() (any, error) { return hostinfo.Handle(root, action, path) })
}

func hostAnswer(root, action string, do func() (any, error)) (int, []byte) {
	fail := func(status int, message string) (int, []byte) {
		b, _ := json.Marshal(map[string]string{"message": message})
		return status, b
	}
	if root == "" {
		return fail(403, "Host access is not enabled on this server. Restart the agent with -host-root.")
	}
	result, err := do()
	var hostErr *hostinfo.Error
	if errors.As(err, &hostErr) {
		return fail(hostErr.Status, hostErr.Message)
	}
	if err != nil {
		slog.Error("Host action failed", "action", action, "error", err)
		return fail(500, "The agent could not read host information")
	}
	b, err := json.Marshal(result)
	if err != nil {
		return fail(500, "The agent could not encode host information")
	}
	return 200, b
}

// protectOwnFiles keeps host changes away from the agent's identity, keys
// and executable wherever they are (hostinfo also refuses their usual
// places): a write there would let Core replace who the agent trusts or
// what runs as root. They are protected as host paths, so only when they
// lie inside the host root.
func protectOwnFiles(config Config) {
	if config.HostRoot == "" {
		return
	}
	own := []string{filepath.Dir(config.StateFile), config.KeyFile, config.CAFile}
	if exe, err := os.Executable(); err == nil {
		own = append(own, exe)
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			own = append(own, real)
		}
	}
	for _, p := range own {
		if hp, ok := hostPathOf(config.HostRoot, p); ok {
			hostinfo.Protect(hp)
		}
	}
}

// hostPathOf returns the host path of the agent's path p when it lies
// inside root.
func hostPathOf(root, p string) (string, bool) {
	if p == "" || !filepath.IsAbs(p) {
		return "", false
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return path.Clean("/" + filepath.ToSlash(rel)), true
}

// hostChange applies a host file change (hostinfo.Change in the signed
// task body). A write brings its content as the task's artifact, which the
// agent checks against the digest the signature covers.
func (c *Client) hostChange(ctx context.Context, task agentprotocol.Task) (int, []byte) {
	fail := func(status int, message string) (int, []byte) {
		b, _ := json.Marshal(map[string]string{"message": message})
		return status, b
	}
	if c.config.HostRoot == "" {
		return fail(403, "Host access is not enabled on this server. Restart the agent with -host-root.")
	}
	var change hostinfo.Change
	if err := json.Unmarshal(task.Body, &change); err != nil {
		return fail(400, "Invalid file change")
	}
	var src io.Reader = strings.NewReader("")
	if task.Action == "write" || task.Action == hostinfo.FolderWrite {
		if !task.Artifact || task.ArtifactSHA256 == "" {
			return fail(400, "A file write needs its content from Core")
		}
		body, err := c.download(ctx, task.ID)
		if err != nil {
			slog.ErrorContext(ctx, "Host write failed", "error", err)
			return fail(502, "The agent could not fetch the file from Core")
		}
		defer body.Close()
		src = body
	}
	entry, err := hostinfo.HandleChange(c.config.HostRoot, task.Action, task.Path, change, src)
	var hostErr *hostinfo.Error
	if errors.As(err, &hostErr) {
		return fail(hostErr.Status, hostErr.Message)
	}
	if err != nil {
		slog.ErrorContext(ctx, "Host action failed", "action", task.Action, "error", err)
		return fail(500, "The agent could not change the file: "+err.Error())
	}
	b, _ := json.Marshal(map[string]any{"entry": entry})
	return 200, b
}

func (c *Client) renewRequested() time.Time {
	c.taskMu.Lock()
	defer c.taskMu.Unlock()
	return c.renewBy
}

// renewDue reports whether to renew cert now: in the last third of its
// life (so at least 4.6 days before a 14-day certificate expires), when it
// has expired, or when Core asked for a renewal after it was issued (to
// move the Server to another authority).
func renewDue(cert *x509.Certificate, requested, now time.Time) bool {
	life := cert.NotAfter.Sub(cert.NotBefore)
	if cert.NotAfter.Sub(now) < life/3 || cert.NotAfter.Sub(now) < 7*24*time.Hour {
		return true
	}
	return !requested.IsZero() && !requested.After(now.Add(time.Minute)) && cert.NotBefore.Add(2*time.Minute).Before(requested)
}

// newInstance is a random ID for this agent process.
func newInstance() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
