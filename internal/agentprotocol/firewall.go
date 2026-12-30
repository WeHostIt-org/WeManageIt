package agentprotocol

import "time"

// FirewallStateTask reads a server's host firewall, read-only: which
// engines are installed and active (nftables, UFW, iptables and ip6tables,
// firewalld, Docker's chains, Fail2ban, CrowdSec), their default policies
// and rules in a normalised form, conflicts between them, and firewall log
// lines written since the cursor Core sends (body FirewallStateRequest).
// The agent runs only fixed commands with fixed arguments and reads fixed
// files; nothing in the request becomes part of a command. Agents that
// predate it answer "Unknown agent operation" and Core says to upgrade.
const FirewallStateTask = "firewall-state"

// Firewall engine IDs.
const (
	EngineNftables  = "nftables"
	EngineUFW       = "ufw"
	EngineIptables  = "iptables"
	EngineIp6tables = "ip6tables"
	EngineFirewalld = "firewalld"
	EngineDocker    = "docker"
	EngineFail2ban  = "fail2ban"
	EngineCrowdSec  = "crowdsec"
	// EngineProxmox is the Proxmox VE firewall (pve-firewall, or the
	// nftables-based proxmox-firewall), read from /etc/pve.
	EngineProxmox = "proxmox-firewall"
)

// Firewall states, of the whole read and of each engine.
const (
	FirewallOK           = "ok"
	FirewallNotInstalled = "not_installed"
	FirewallInactive     = "inactive"
	FirewallUnavailable  = "unavailable"
	FirewallError        = "error"
)

// Adapter capabilities, which the web shows per engine and which decide
// what it offers there. The catalog in internal/modules/firewall/engines.go
// says what each engine can do in this version; an agent reports what it can
// do on its server now.
const (
	CapDetect    = "detect"
	CapReadState = "read_state"
	CapReadLogs  = "read_logs"
	// CapStream: a change shows while somebody watches, without waiting for
	// the next read.
	CapStream   = "stream"
	CapReadBans = "read_bans"
	// CapDiff: a rule set is compared with what the engine has before it is
	// written, and drift is found afterwards. CapValidate: the engine itself
	// checks it first, without loading it. CapApply writes it, and
	// CapRollback takes it back unless it is confirmed.
	CapDiff     = "diff"
	CapValidate = "validate"
	CapApply    = "apply"
	CapRollback = "rollback"
	// CapBan and CapUnban: addresses are blocked and released through it.
	CapBan   = "ban"
	CapUnban = "unban"
)

// FirewallStateRequest is the body of a FirewallStateTask. LogCursor is
// what the last answer returned (empty the first time: the agent then
// starts at the end of the log, reading nothing old). MaxEvents caps the
// log events one answer carries; more are counted in Dropped.
type FirewallStateRequest struct {
	LogCursor string `json:"logCursor,omitempty"`
	MaxEvents int    `json:"maxEvents,omitempty"`
	// Logs turns log reading on; off, the agent reads no log files.
	Logs bool `json:"logs,omitempty"`
}

// FirewallState answers a FirewallStateTask.
type FirewallState struct {
	// State is ok when the host's firewall could be read; unavailable when
	// the agent cannot read the host (no -host-root, or not in the host's
	// network namespace, which would show the agent's own container
	// firewall instead), with Message saying why.
	State   string           `json:"state"`
	Message string           `json:"message,omitempty"`
	Engines []FirewallEngine `json:"engines"`
	Rules   []FirewallRule   `json:"rules"`
	// Truncated is set when rules beyond MaxFirewallRules were left out.
	Truncated bool `json:"truncated,omitempty"`
	// Controlling is the engine that manages the host's rules, as the agent
	// judges it (ufw or firewalld over nftables or iptables), or "".
	Controlling string `json:"controlling,omitempty"`
	// Conflicts are warnings about engines that coexist, in sentences.
	Conflicts []string `json:"conflicts"`
	// Published are Docker's published ports, which bypass UFW and
	// firewalld's zones.
	Published []PublishedPort `json:"published"`
	// Digest is a hash of engines and rules without counters, so Core can
	// tell a changed ruleset from changed counters.
	Digest    string          `json:"digest"`
	Events    []FirewallEvent `json:"events"`
	LogCursor string          `json:"logCursor,omitempty"`
	LogSource string          `json:"logSource,omitempty"`
	// Dropped counts log events left out because of MaxEvents.
	Dropped   int       `json:"dropped,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
	// TookMillis is how long the read took on the agent.
	TookMillis int64 `json:"tookMillis"`
	// Managed is WeManageIt's own table (FW5); agents before FW5 leave it
	// out, and Core then refuses changes with a message to upgrade.
	Managed *ManagedState `json:"managed,omitempty"`
}

// FirewallWatchTask keeps reading a server's host firewall while someone
// looks at it (body FirewallWatchRequest) and answers FirewallFrame, one
// JSON object a line, when something changes: at once for a changed
// ruleset, at most once a second for log lines and once every
// FirewallCounterSeconds for counters, and then also when nothing changed.
// It reads what a FirewallStateTask reads and holds no operation slot. An
// agent runs one at a time.
const FirewallWatchTask = "firewall-watch"

const (
	// FirewallCounterSeconds is the time between two readings of counters.
	FirewallCounterSeconds = 4
	// FirewallWatchSeconds is the longest one watch lasts; Core starts
	// another while someone still looks.
	FirewallWatchSeconds = 300
)

// FirewallWatchRequest is the body of a FirewallWatchTask.
type FirewallWatchRequest struct {
	FirewallStateRequest
	Seconds int `json:"seconds,omitempty"`
}

// FirewallCounter is the counters of the rule at Rule in the last State.
type FirewallCounter struct {
	Rule    int    `json:"r"`
	Packets uint64 `json:"p"`
	Bytes   uint64 `json:"b"`
}

// FirewallFrame is one answer of a watch. State is set in the first and
// whenever the ruleset, an engine or WeManageIt's own table changed;
// otherwise Counters has the counters that changed since the last frame.
type FirewallFrame struct {
	At        time.Time         `json:"at"`
	State     *FirewallState    `json:"state,omitempty"`
	Counters  []FirewallCounter `json:"counters,omitempty"`
	Events    []FirewallEvent   `json:"events,omitempty"`
	LogCursor string            `json:"logCursor,omitempty"`
	LogSource string            `json:"logSource,omitempty"`
	Dropped   int               `json:"dropped,omitempty"`
	// Took is how long the last read took on the agent, in milliseconds;
	// Every how many seconds pass between reads, more than
	// FirewallCounterSeconds when reads are slow.
	Took  int64 `json:"took,omitempty"`
	Every int   `json:"every"`
}

// MaxFirewallRules is the most rules one answer carries.
const MaxFirewallRules = 5000

// FirewallEngine is one engine on the host.
type FirewallEngine struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
	// Backend is iptables' backend: nf_tables or legacy.
	Backend      string           `json:"backend,omitempty"`
	Message      string           `json:"message,omitempty"`
	Capabilities []string         `json:"capabilities"`
	Policies     []FirewallPolicy `json:"policies"`
	Rules        int              `json:"rules"`
}

// FirewallPolicy is a default policy: a base chain's (nftables, iptables),
// UFW's per direction, or a firewalld zone's target.
type FirewallPolicy struct {
	Scope     string `json:"scope"`
	Direction string `json:"direction"`
	Policy    string `json:"policy"`
}

// FirewallRule is a rule in the normalised model. Fields the engine does
// not say are empty. Native is the rule as the engine writes it; Expressed
// is false when the normalised fields do not capture all of it (the rule
// is then native and read-only).
type FirewallRule struct {
	Engine      string `json:"engine"`
	Family      string `json:"family,omitempty"`
	Table       string `json:"table,omitempty"`
	Chain       string `json:"chain,omitempty"`
	Direction   string `json:"direction,omitempty"`
	Action      string `json:"action"`
	Target      string `json:"target,omitempty"`
	Proto       string `json:"proto,omitempty"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination,omitempty"`
	Ports       string `json:"ports,omitempty"`
	SourcePorts string `json:"sourcePorts,omitempty"`
	InInterface string `json:"inInterface,omitempty"`
	OutIface    string `json:"outInterface,omitempty"`
	State       string `json:"state,omitempty"`
	Comment     string `json:"comment,omitempty"`
	Log         bool   `json:"log,omitempty"`
	// Set names the address set the rule matches, when it matches one.
	Set       string `json:"set,omitempty"`
	NativeID  string `json:"nativeId,omitempty"`
	Native    string `json:"native,omitempty"`
	Expressed bool   `json:"expressed"`
	Packets   uint64 `json:"packets,omitempty"`
	Bytes     uint64 `json:"bytes,omitempty"`
	// Members are the addresses of Set when a drop or reject rule matches
	// a named set (at most MaxSetMembers).
	Members []string `json:"members,omitempty"`
}

// MaxSetMembers is the most set members one rule carries.
const MaxSetMembers = 5000

// PublishedPort is a port Docker publishes on the host.
type PublishedPort struct {
	Container string `json:"container"`
	HostIP    string `json:"hostIp,omitempty"`
	HostPort  int    `json:"hostPort"`
	Port      int    `json:"port"`
	Proto     string `json:"proto"`
}

// FirewallEvent is a firewall log line in the normalised event shape.
type FirewallEvent struct {
	At          time.Time `json:"at"`
	Action      string    `json:"action"`
	Rule        string    `json:"rule,omitempty"`
	Source      string    `json:"source"`
	Destination string    `json:"destination,omitempty"`
	Port        int       `json:"port,omitempty"`
	Proto       string    `json:"proto,omitempty"`
	InInterface string    `json:"inInterface,omitempty"`
}
