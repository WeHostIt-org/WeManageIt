package agentprotocol

import (
	"crypto/sha256"
	"encoding/hex"
)

// Observability collection on agents (docs/design/observability-workspace.md
// §5.1, §5.2, §5.4). Core sends each agent an "observe.config" task whose
// Body is the collection settings (the observability module's AgentConfig
// as JSON); like every task it is signed, so only Core decides what an
// agent collects. The agent posts what it collects to /agent/v1/telemetry
// (Telemetry as JSON, gzip allowed); an asynchronous agent instead puts the
// same document in its check-in under Snapshot["observability"].
const (
	ObserveConfigTask = "observe.config"
	// TelemetrySnapshot is the check-in snapshot key for telemetry.
	TelemetrySnapshot = "observability"
	// MaxTelemetryBody bounds a telemetry post as sent (compressed) and
	// MaxTelemetryDecoded after decompression.
	MaxTelemetryBody    = 16 << 20
	MaxTelemetryDecoded = 64 << 20
	// NoObserveConfig is the digest an agent reports before it has any
	// collection settings.
	NoObserveConfig = "none"
)

// ObserveDigest identifies a collection configuration: agents report the
// digest of the one they run with every poll and check-in, so Core sends
// the configuration again when it differs (as after an agent restarts).
func ObserveDigest(body []byte) string {
	if len(body) == 0 {
		return NoObserveConfig
	}
	h := sha256.Sum256(body)
	return hex.EncodeToString(h[:12])
}

// Poll is the body of a poll. Observe is the digest of the collection
// configuration the agent runs; agents predating observability leave it
// empty and are never sent one. Instance identifies the agent process (a
// new one each start), and Capabilities what it supports (SafeReoffer);
// older agents send neither.
type Poll struct {
	Mode         string
	Observe      string   `json:",omitempty"`
	Instance     string   `json:",omitempty"`
	Capabilities []string `json:",omitempty"`
	// SecretFiles is the directory the agent keeps files with secrets in,
	// so that Core gives it to no container (also in a Checkin).
	SecretFiles string `json:",omitempty"`
}

// SafeReoffer is the capability of an agent that may be offered a task
// again: it keeps the IDs of the tasks it accepted on disk (and refuses a
// task whose ID it cannot save), and starts nothing before Core has
// confirmed its first lease of the task, so a task Core has not confirmed
// never ran. Core offers a task again only to agents that report it.
const SafeReoffer = "safe-reoffer"

// Lease is the body of a lease renewal. The first one Core answers 200
// confirms the task to Instance (the process that took it); a lease from
// any other process of the agent is answered 410.
type Lease struct {
	ID       string
	Instance string `json:",omitempty"`
}

// OwnerLabel is the label an agent puts on the logs and metrics of a tenant's
// container, with the tenant's ID: set from Docker's record of the container
// (its tenant label and its name together), never from what the container
// emits. Core keeps it only on these lines and series (TN5); older agents do
// not send it, and their telemetry stays the platform's.
const OwnerLabel = "wmi_owner"

// Telemetry is what an agent sends: metric series, log lines and the text
// of agent-side scrapes. Field names are short because the payload is large
// and frequent.
type Telemetry struct {
	Metrics []MetricSeries `json:"m,omitempty"`
	Logs    []LogEntry     `json:"l,omitempty"`
	Scrapes []ScrapeResult `json:"s,omitempty"`
}

// MetricSeries is one series: its labels, with the metric name under
// "__name__", and samples as [unix milliseconds, value] pairs.
type MetricSeries struct {
	Labels  map[string]string `json:"l"`
	Samples [][2]float64      `json:"s"`
}

// LogEntry is one log line: T is in nanoseconds since the epoch; Severity
// is trace, debug, info, warn, error or fatal ("" when unknown).
type LogEntry struct {
	T        int64             `json:"t"`
	Labels   map[string]string `json:"l"`
	Severity string            `json:"v,omitempty"`
	Body     string            `json:"b"`
	Attrs    map[string]string `json:"a,omitempty"`
}

// ScrapeResult is one agent-side scrape: the exposition text as served, or
// the error. Millis is when it was taken (unix milliseconds).
type ScrapeResult struct {
	Job      string `json:"job"`
	Instance string `json:"instance"`
	Text     string `json:"text,omitempty"`
	Error    string `json:"error,omitempty"`
	Millis   int64  `json:"millis"`
	// Notes say what an SNMP device lacks of what is read.
	Notes []string `json:"notes,omitempty"`
}
