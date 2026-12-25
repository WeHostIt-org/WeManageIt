package agentprotocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Network quality probes from agents started with -network-probes
// (docs/NETWORK-QUALITY.md). Core sends each such agent a "netmesh-plan"
// task with the links it measures; the agent posts rounds to
// /agent/v1/netmesh/results and answers "netmesh-trace" tasks, which take
// the network path to one link of its plan.
const (
	NetMeshPlanTask  = "netmesh-plan"
	NetMeshTraceTask = "netmesh-trace"
)

// The agent's own bounds: a plan beyond them is cut to them, whatever Core
// asks, so Core cannot turn an agent into a flood.
const (
	NetMeshMaxLinks       = 500
	NetMeshMaxCount       = 20
	NetMeshMaxSize        = 1400
	NetMeshMinInterval    = 5
	NetMeshMaxInterval    = 60
	NetMeshMaxTimeoutMs   = 5000
	NetMeshPacketsASecond = 100
	NetMeshMaxResults     = 1000
	NetMeshMaxHops        = 30
	// NetMeshKeep is how long rounds Core could not receive are kept.
	NetMeshKeep = time.Hour
)

// Probe methods.
const (
	NetMeshICMP = "icmp"
	NetMeshTCP  = "tcp"
	NetMeshUDP  = "udp"
)

// NetMeshPlan is the body of a "netmesh-plan" task. The agent refuses a
// plan for another agent and one whose Digest does not match its content.
type NetMeshPlan struct {
	Version int           `json:"version"`
	Agent   string        `json:"agent"`
	Digest  string        `json:"digest"`
	Links   []NetMeshLink `json:"links"`
	// Echo are the groups whose UDP echo requests this agent answers, when
	// it was started with -network-echo-port.
	Echo []NetMeshEcho `json:"echo"`
}

// NetMeshLink is one direction of a link: this agent to an address.
type NetMeshLink struct {
	ID string `json:"id"`
	// Address is an IP address, or a host name for external targets.
	Address string `json:"address"`
	Method  string `json:"method"`
	Port    int    `json:"port,omitempty"`
	// Interval is the seconds between rounds, Count the packets of one,
	// Size their payload in bytes and TimeoutMs the wait for each answer.
	Interval  int `json:"interval"`
	Count     int `json:"count"`
	Size      int `json:"size"`
	TimeoutMs int `json:"timeoutMs"`
	// Group names the group whose Echo key signs UDP echo requests.
	Group string `json:"group,omitempty"`
}

// NetMeshEcho is a group's UDP echo key: only requests signed with it are
// answered.
type NetMeshEcho struct {
	Group string `json:"group"`
	Key   []byte `json:"key"`
}

// NetMeshDigest is the SHA-256 of a plan's content, without its version
// and digest.
func NetMeshDigest(p NetMeshPlan) string {
	b, _ := json.Marshal(struct {
		Agent string
		Links []NetMeshLink
		Echo  []NetMeshEcho
	}{p.Agent, p.Links, p.Echo})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// NetMeshRound is one round of probes over a link. Times are microseconds;
// they are zero when nothing answered.
type NetMeshRound struct {
	Link     string    `json:"link"`
	At       time.Time `json:"at"`
	Sent     int       `json:"sent"`
	Received int       `json:"received"`
	MinUs    int       `json:"minUs"`
	AvgUs    int       `json:"avgUs"`
	P50Us    int       `json:"p50Us"`
	P95Us    int       `json:"p95Us"`
	MaxUs    int       `json:"maxUs"`
	JitterUs int       `json:"jitterUs"`
	// Error says why nothing could be sent (no permission for ICMP, an
	// address that does not resolve); such a round counts for nothing.
	Error string `json:"error,omitempty"`
}

// NetMeshResults is the body of POST /agent/v1/netmesh/results. An empty
// list still tells Core which plan runs and where the server is reached.
type NetMeshResults struct {
	Plan int `json:"plan"`
	// Now is the agent's clock, so Core can read its times when it is off.
	Now    time.Time      `json:"now"`
	Rounds []NetMeshRound `json:"rounds"`
	// Addresses are the server's own unicast interface addresses, without
	// loopback, link-local and container bridge ones.
	Addresses []string `json:"addresses"`
	// EchoPort is the UDP echo responder's port, 0 when it does not run.
	EchoPort int `json:"echoPort"`
	// Problem says what this server cannot do, such as ICMP.
	Problem string `json:"problem,omitempty"`
}

// NetMeshResultsReply is Core's answer: the plan version to run.
type NetMeshResultsReply struct {
	Plan int `json:"plan"`
}

// NetMeshTrace is the body of a "netmesh-trace" task: a link of the plan.
type NetMeshTrace struct {
	Link string `json:"link"`
}

// NetMeshHop is one hop of a path. Address is empty when the hop did not
// answer.
type NetMeshHop struct {
	TTL      int    `json:"ttl"`
	Address  string `json:"address"`
	Sent     int    `json:"sent"`
	Received int    `json:"received"`
	AvgUs    int    `json:"avgUs"`
}

// NetMeshPath answers a "netmesh-trace" task.
type NetMeshPath struct {
	At      time.Time    `json:"at"`
	Address string       `json:"address"`
	Reached bool         `json:"reached"`
	Hops    []NetMeshHop `json:"hops"`
	Error   string       `json:"error,omitempty"`
}
