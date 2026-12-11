package agentprotocol

import "time"

// TrafficTask samples a server's network connections, read-only: the
// kernel's connection tracking table (/proc/net/nf_conntrack, else the
// conntrack tool's listing), the socket table in /proc/net for the process
// behind each connection, the containers' addresses for container
// attribution and, when asked, the names in DNS answers the host receives.
// The agent keeps the previous sample's counters, so each answer carries
// what changed since the last one, as flow records per minute (body
// TrafficRequest, answer TrafficSample). No packet payload is kept or sent;
// nothing in the request becomes part of a command. Agents that predate it
// answer "Unknown agent operation" and Core says to upgrade.
const TrafficTask = "traffic-sample"

// Limits of one traffic sample, enforced on the agent whatever Core asks.
const (
	// MaxTrafficRows is the most flow records one answer carries; the
	// smallest are left out first and counted in Dropped and DroppedBytes.
	MaxTrafficRows = 2000
	// MaxTrafficNames is the most DNS names one answer carries.
	MaxTrafficNames = 500
	// MaxTrafficTracked is the most connections the agent remembers between
	// samples; connections beyond it are counted in Untracked, not measured.
	MaxTrafficTracked = 50000
	// TrafficBudget is the most wall time one sample may take; a sample
	// that reaches it stops reading and says Truncated.
	TrafficBudget = 250 * time.Millisecond
	// TrafficMinInterval is the shortest time between two samples; an
	// earlier request is answered TrafficTooSoon without reading anything.
	TrafficMinInterval = 4 * time.Second
)

// TrafficRequest is the body of a TrafficTask.
type TrafficRequest struct {
	// MaxRows caps the flow records of the answer (at most MaxTrafficRows).
	MaxRows int `json:"maxRows,omitempty"`
	// DNS turns on the DNS answer watcher, which notes the names of
	// addresses the host looks up. It stops by itself when no sample asks
	// for it for three intervals (at least a minute).
	DNS bool `json:"dns,omitempty"`
	// IntervalSeconds is how often Core samples this server (5–60).
	IntervalSeconds int `json:"intervalSeconds,omitempty"`
}

// Traffic sample states.
const (
	TrafficOK          = "ok"
	TrafficUnavailable = "unavailable"
	TrafficError       = "error"
	TrafficTooSoon     = "too_soon"
)

// Flow directions, seen from the server.
const (
	FlowOut     = "out"     // the server or one of its containers connected out
	FlowIn      = "in"      // something connected to the server
	FlowLocal   = "local"   // between the server and its own containers
	FlowForward = "forward" // passed through the server (it routes)
)

// TrafficSample answers a TrafficTask.
type TrafficSample struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	// Conntrack is where connections were read: "procfs"
	// (/proc/net/nf_conntrack), "conntrack" (conntrack -L) or "" when
	// connection tracking could not be read.
	Conntrack string `json:"conntrack,omitempty"`
	// Accounting says byte and packet counters are kept by the kernel
	// (net.netfilter.nf_conntrack_acct=1); without them only connections
	// are counted.
	Accounting bool `json:"accounting"`
	// Sockets says the socket table was read, so connections of the
	// server's own processes carry the process name.
	Sockets bool `json:"sockets"`
	// DNS is the DNS answer watcher's state: "" (not asked), "on", or why
	// it cannot run.
	DNS string `json:"dns,omitempty"`
	// Baseline is set on the first sample after the agent started or the
	// table was lost: counters were noted and nothing was counted yet.
	Baseline bool          `json:"baseline,omitempty"`
	Flows    []TrafficFlow `json:"flows"`
	Names    []TrafficName `json:"names"`
	// Connections is how many tracked connections the table held.
	Connections int `json:"connections"`
	// Dropped and DroppedBytes are flow records left out by MaxRows.
	Dropped      int   `json:"dropped,omitempty"`
	DroppedBytes int64 `json:"droppedBytes,omitempty"`
	// Untracked counts connections beyond MaxTrafficTracked.
	Untracked int `json:"untracked,omitempty"`
	// DNSDropped counts DNS answers the watcher left out under its rate cap.
	DNSDropped int `json:"dnsDropped,omitempty"`
	// Truncated says the sample stopped at TrafficBudget or a size cap.
	Truncated bool      `json:"truncated,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
	// TookMillis is the sample's wall time; CPUMillis the agent process's
	// CPU time during it; MemoryBytes an estimate of what the sampler keeps
	// between samples.
	TookMillis  int64 `json:"tookMillis"`
	CPUMillis   int64 `json:"cpuMillis"`
	MemoryBytes int64 `json:"memoryBytes"`
}

// TrafficFlow is what one kind of connection carried in one minute: the
// other side's address, the service port (the other side's for outgoing
// connections, the server's own for incoming ones), and the process or
// container on the server.
type TrafficFlow struct {
	Minute    time.Time `json:"minute"`
	Direction string    `json:"direction"`
	Proto     string    `json:"proto"`
	Remote    string    `json:"remote"`
	Port      int       `json:"port,omitempty"`
	Process   string    `json:"process,omitempty"`
	Container string    `json:"container,omitempty"`
	// BytesIn and PacketsIn are what the server received; BytesOut and
	// PacketsOut what it sent.
	BytesIn    int64 `json:"bytesIn"`
	BytesOut   int64 `json:"bytesOut"`
	PacketsIn  int64 `json:"packetsIn"`
	PacketsOut int64 `json:"packetsOut"`
	// Connections is how many new connections began.
	Connections int `json:"connections"`
}

// TrafficName is a name a DNS answer gave for an address.
type TrafficName struct {
	Address string    `json:"address"`
	Name    string    `json:"name"`
	At      time.Time `json:"at"`
}
