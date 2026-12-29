package agentprotocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Uptime checks from agents started with -uptime (docs/STATUS.md, vantage
// points). Core sends each such agent an "uptime-plan" task with the
// monitors it checks; the agent posts results to /agent/v1/uptime/results
// and answers "uptime-probe" tasks on demand.
const (
	UptimePlanTask  = "uptime-plan"
	UptimeProbeTask = "uptime-probe"
)

// UptimePlan is the body of an "uptime-plan" task: what one agent checks.
// Version grows with every change; the agent refuses an older version than
// the one it runs, a plan for another agent, and a plan whose Digest does
// not match its content.
type UptimePlan struct {
	Version int    `json:"version"`
	Agent   string `json:"agent"`
	// Name is the server's name in Core, used in watcher messages.
	Name string `json:"name"`
	// Core is Core's public address, named in watcher messages.
	Core     string          `json:"core"`
	Digest   string          `json:"digest"`
	Monitors []UptimeMonitor `json:"monitors"`
	// Watcher is set when this agent watches Core (Core-down fallback).
	Watcher *UptimeWatcher `json:"watcher,omitempty"`
}

// UptimeMonitor is one monitor an agent checks. Spec is the probe.Spec with
// the secrets it needs.
type UptimeMonitor struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Type     string          `json:"type"`
	Spec     json.RawMessage `json:"spec"`
	Interval int             `json:"interval"`
}

// UptimeWatcher makes an agent tell people directly when it cannot reach
// Core: Priority 1–3 (1 sends first), the Alerters it may use (kind and
// destination, sealed on disk with the plan), and the other watchers' Core
// addresses, which it tries before sending.
type UptimeWatcher struct {
	Priority int             `json:"priority"`
	Alerters []UptimeAlerter `json:"alerters"`
	Others   []UptimePeer    `json:"others"`
}

// UptimeAlerter is an Alerter an agent may send through: an alerts.Alerter's
// kind and destination.
type UptimeAlerter struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	Destination json.RawMessage `json:"destination"`
	// TechnicalDetails is false when its messages are written for readers
	// outside the team; a Core that does not send it means true.
	TechnicalDetails *bool `json:"technicalDetails,omitempty"`
}

// UptimePeer is another watcher and the Core address it uses.
type UptimePeer struct {
	Name     string `json:"name"`
	Priority int    `json:"priority"`
	Core     string `json:"core"`
}

// PlanDigest is the SHA-256 of a plan's content, without its version and
// digest.
func PlanDigest(p UptimePlan) string {
	b, _ := json.Marshal(struct {
		Agent, Name, Core string
		Monitors          []UptimeMonitor
		Watcher           *UptimeWatcher
	}{p.Agent, p.Name, p.Core, p.Monitors, p.Watcher})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// UptimeResult is one check of a monitor from an agent. Late marks results
// that were buffered while Core could not be reached.
type UptimeResult struct {
	Monitor   string    `json:"monitor"`
	At        time.Time `json:"at"`
	Up        bool      `json:"up"`
	LatencyMs int       `json:"latencyMs"`
	Message   string    `json:"message"`
	Late      bool      `json:"late,omitempty"`
	// Journey is what each step of a journey did (probe.JourneyResult).
	Journey json.RawMessage `json:"journey,omitempty"`
}

// UptimeResults is the body of POST /agent/v1/uptime/results: the plan
// version the agent runs, the Core address it uses, and results (at most
// MaxUptimeResults). An empty list still tells Core the agent checks.
// Types are the monitor types this agent's build runs; agents built
// without the heavy drivers (probe_lean) leave some out, and Core gives
// them only monitors they can check. Older agents send none.
type UptimeResults struct {
	Plan    int            `json:"plan"`
	Core    string         `json:"core"`
	Results []UptimeResult `json:"results"`
	Types   []string       `json:"types,omitempty"`
}

// MaxUptimeResults is the most results one post carries.
const MaxUptimeResults = 1000

// MaxUptimeJourneys is the most of them with a journey's steps.
const MaxUptimeJourneys = 100

// UptimeResultsReply is Core's answer: the plan version the agent should run.
type UptimeResultsReply struct {
	Plan int `json:"plan"`
}

// UptimeProbe is the body of an "uptime-probe" task: check these monitors
// now. The agent answers with UptimeProbeReply.
type UptimeProbe struct {
	Monitors []string `json:"monitors"`
}

// UptimeProbeReply answers an "uptime-probe" task.
type UptimeProbeReply struct {
	Results []UptimeResult `json:"results"`
}
