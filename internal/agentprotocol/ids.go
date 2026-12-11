package agentprotocol

import (
	"time"

	"wemanageit/internal/idsrules"
)

// Intrusion detection (Firewall Management, phase FW7). Suricata and Zeek
// run as Core add-ons on the hosts chosen for them and write their logs
// into WeManageIt's own directories (IDSSuricataLogDir, IDSZeekLogDir).
//
// IDSReadTask reads those logs, read-only, from the cursors Core sends:
// Suricata's alerts, flow records and DNS, TLS and HTTP records from
// eve.json, and Zeek's dns, ssl and http logs, with each engine's state
// (body IDSReadRequest, answer IDSRead). Packet snippets of alerts are sent
// only when Core asks, at most MaxIDSPacketBytes each. The only change it
// makes is to remove WeManageIt's own rotated log files older than
// IDSLogKeep, already read, inside those two directories.
//
// IDSApplyTask, IDSConfirmTask and IDSRollbackTask change Suricata's rules
// through WeManageIt's own files (idsrules.HostDir), like the host firewall
// changes of FW5: the agent needs -ids-manage (Core cannot turn it on),
// validates and renders the rule set itself, refuses when Suricata runs
// inline (where a rule could drop traffic), saves what it replaces, and
// restores it by itself unless Core confirms within the window. Agents that
// predate these tasks answer "Unknown agent operation" and Core says to
// upgrade.
const (
	IDSReadTask     = "ids-read"
	IDSApplyTask    = "ids-apply"
	IDSConfirmTask  = "ids-confirm"
	IDSRollbackTask = "ids-rollback"
)

// Log directories below the host root, WeManageIt's own: the add-ons mount
// them as their log directories.
const (
	IDSSuricataLogDir = "var/log/wmi-suricata"
	IDSZeekLogDir     = "var/log/wmi-zeek"
)

// Limits of one read, enforced on the agent whatever Core asks.
const (
	// MaxIDSAlerts is the most alerts one answer carries; the rest are
	// counted in Dropped (an even sample is kept).
	MaxIDSAlerts = 500
	// MaxIDSRecords is the most DNS, TLS and HTTP records one answer
	// carries; the rest are counted in DroppedRecords.
	MaxIDSRecords = 1000
	// MaxIDSPackets is the most packet snippets one answer carries, and
	// MaxIDSPacketBytes the most bytes of one (the packet is cut there).
	MaxIDSPackets     = 50
	MaxIDSPacketBytes = 16 << 10
	// IDSReadBytes is the most log one read takes, across files.
	IDSReadBytes = 8 << 20
	// IDSLogKeep is how long the agent keeps rotated log files it has read.
	IDSLogKeep = 24 * time.Hour
)

// Engines.
const (
	IDSSuricata = "suricata"
	IDSZeek     = "zeek"
)

// IDS read states.
const (
	IDSOK          = "ok"
	IDSNotFound    = "not_found" // no add-on and no logs on this host
	IDSUnavailable = "unavailable"
	IDSError       = "error"
)

// Engine states and modes.
const (
	IDSRunning = "running"
	IDSStopped = "stopped"
	IDSAbsent  = "absent"
	// IDSModeIDS watches a copy of the traffic and drops nothing;
	// IDSModeInline sits in the path (NFQUEUE or an inline af-packet copy
	// mode), where a rule could drop packets. WeManageIt changes rules only
	// in IDS mode.
	IDSModeIDS    = "ids"
	IDSModeInline = "inline"
)

// IDSReadRequest is the body of an IDSReadTask.
type IDSReadRequest struct {
	// Cursors are what the last answer returned, by engine; empty the
	// first time, when the agent starts at the end and reads nothing old.
	Cursors map[string]string `json:"cursors,omitempty"`
	// Flows asks for Suricata's flow records as traffic per minute.
	Flows bool `json:"flows,omitempty"`
	// Records asks for DNS, TLS and HTTP records.
	Records bool `json:"records,omitempty"`
	// Packets asks for the packet of each alert (when Suricata logged one).
	Packets bool `json:"packets,omitempty"`
	// MaxAlerts caps the alerts (at most MaxIDSAlerts).
	MaxAlerts int `json:"maxAlerts,omitempty"`
}

// IDSRead answers an IDSReadTask.
type IDSRead struct {
	State   string      `json:"state"`
	Message string      `json:"message,omitempty"`
	Engines []IDSEngine `json:"engines"`
	// Cursors are to be sent with the next request.
	Cursors map[string]string `json:"cursors,omitempty"`
	Alerts  []IDSAlert        `json:"alerts"`
	Flows   []TrafficFlow     `json:"flows"`
	Records []IDSRecord       `json:"records"`
	// Lines is how many log lines were read; Unparsed how many could not.
	Lines    int `json:"lines"`
	Unparsed int `json:"unparsed,omitempty"`
	// Dropped counts alerts and DroppedRecords records left out by the caps.
	Dropped        int `json:"dropped,omitempty"`
	DroppedRecords int `json:"droppedRecords,omitempty"`
	// Pruned counts rotated log files the agent removed.
	Pruned int `json:"pruned,omitempty"`
	// Managed is WeManageIt's Suricata rule files on the host.
	Managed    *IDSManaged `json:"managed,omitempty"`
	CheckedAt  time.Time   `json:"checkedAt"`
	TookMillis int64       `json:"tookMillis"`
}

// IDSEngine is one engine on the host.
type IDSEngine struct {
	Engine    string `json:"engine"`
	State     string `json:"state"`
	Mode      string `json:"mode,omitempty"`
	Container string `json:"container,omitempty"`
	Image     string `json:"image,omitempty"`
	Interface string `json:"interface,omitempty"`
	// RulesLoaded and RulesFailed are from Suricata's last stats record.
	RulesLoaded int `json:"rulesLoaded,omitempty"`
	RulesFailed int `json:"rulesFailed,omitempty"`
	// LastLog is when the engine last wrote a line the agent read.
	LastLog *time.Time `json:"lastLog,omitempty"`
	Message string     `json:"message,omitempty"`
}

// IDSAlert is one alert.
type IDSAlert struct {
	At          time.Time `json:"at"`
	Engine      string    `json:"engine"`
	GID         int64     `json:"gid"`
	SID         int64     `json:"sid"`
	Rev         int64     `json:"rev"`
	Signature   string    `json:"signature"`
	Category    string    `json:"category,omitempty"`
	Severity    int       `json:"severity"`
	Action      string    `json:"action,omitempty"`
	SrcIP       string    `json:"srcIp"`
	SrcPort     int       `json:"srcPort,omitempty"`
	DstIP       string    `json:"dstIp"`
	DstPort     int       `json:"dstPort,omitempty"`
	Proto       string    `json:"proto"`
	AppProto    string    `json:"appProto,omitempty"`
	FlowID      int64     `json:"flowId,omitempty"`
	CommunityID string    `json:"communityId,omitempty"`
	// Name is the DNS query, TLS server name or HTTP host of the flow.
	Name string `json:"name,omitempty"`
	JA3  string `json:"ja3,omitempty"`
	JA4  string `json:"ja4,omitempty"`
	// Packet is the packet that raised the alert, cut at
	// MaxIDSPacketBytes; PacketLength is its length before that, LinkType
	// its pcap link type.
	Packet       []byte `json:"packet,omitempty"`
	PacketLength int    `json:"packetLength,omitempty"`
	LinkType     int    `json:"linkType,omitempty"`
}

// Record kinds.
const (
	IDSRecordDNS  = "dns"
	IDSRecordTLS  = "tls"
	IDSRecordHTTP = "http"
)

// IDSRecord is a DNS answer, TLS handshake or HTTP request one engine saw.
// URLs, bodies and cookies are never sent.
type IDSRecord struct {
	At     time.Time `json:"at"`
	Engine string    `json:"engine"`
	Kind   string    `json:"kind"`
	Client string    `json:"client"`
	Server string    `json:"server"`
	Port   int       `json:"port,omitempty"`
	// Name is the DNS query, TLS server name or HTTP host.
	Name      string `json:"name,omitempty"`
	RCode     string `json:"rcode,omitempty"`
	QType     string `json:"qtype,omitempty"`
	JA3       string `json:"ja3,omitempty"`
	JA3S      string `json:"ja3s,omitempty"`
	JA4       string `json:"ja4,omitempty"`
	Method    string `json:"method,omitempty"`
	Status    int    `json:"status,omitempty"`
	UserAgent string `json:"userAgent,omitempty"`
}

// IDSManaged is WeManageIt's Suricata rule files on the host.
type IDSManaged struct {
	// Writable is set when the agent may change them (-ids-manage,
	// -host-root, Docker and a running Suricata add-on); Message says what
	// is missing otherwise.
	Writable bool   `json:"writable"`
	Message  string `json:"message,omitempty"`
	// Digest is idsrules.FilesDigest of the files as they are, "absent"
	// when there are none. Ruleset is the rule set they were rendered
	// from when the agent applied them and they are unchanged since.
	Digest       string            `json:"digest"`
	Ruleset      *idsrules.Ruleset `json:"ruleset,omitempty"`
	Pending      *ManagedPending   `json:"pending,omitempty"`
	Confirmed    string            `json:"confirmed,omitempty"`
	LastRollback *ManagedRollback  `json:"lastRollback,omitempty"`
}

// IDSApplyRequest is the body of an IDSApplyTask. The agent renders the
// rule set itself and refuses when its files' digest differs from
// FilesDigest, or when the files changed since PreviousDigest.
// UpdateSources downloads ET Open again (suricata-update inside the
// add-on's container); otherwise the last download is used.
type IDSApplyRequest struct {
	ChangeID       string           `json:"changeId"`
	Ruleset        idsrules.Ruleset `json:"ruleset"`
	FilesDigest    string           `json:"filesDigest"`
	PreviousDigest string           `json:"previousDigest"`
	UpdateSources  bool             `json:"updateSources,omitempty"`
	WindowSeconds  int              `json:"windowSeconds"`
}

// IDSApplyResult answers an IDSApplyTask; State is one of the Apply*
// results.
type IDSApplyResult struct {
	State          string     `json:"state"`
	Message        string     `json:"message,omitempty"`
	Until          *time.Time `json:"until,omitempty"`
	PreviousDigest string     `json:"previousDigest,omitempty"`
	Digest         string     `json:"digest,omitempty"`
	RulesLoaded    int        `json:"rulesLoaded,omitempty"`
	RulesFailed    int        `json:"rulesFailed,omitempty"`
}
