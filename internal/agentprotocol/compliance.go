package agentprotocol

// FactsRequest is the body of a "facts" task: the fact families Core needs
// for compliance checks and drift (see internal/agent/facts.go for the
// vocabulary). Unknown families are reported as errors, never read as
// paths.
type FactsRequest struct {
	Families []string `json:"families"`
}

// Facts answers a "facts" task. Facts maps a family to its value; Errors
// maps a family to why it could not be collected (permissions, a missing
// tool). Everything is redacted on the agent before it is sent.
type Facts struct {
	Facts        map[string]any    `json:"facts"`
	Errors       map[string]string `json:"errors"`
	AgentVersion string            `json:"agentVersion"`
	// Families lists what this agent can collect, so Core can tell an old
	// agent from a missing fact.
	Families []string `json:"families"`
}

// ComplianceToolRequest is the body of a "compliance-tool" task, which an
// agent runs only when started with -compliance-tools: Tool is lynis,
// openscap or kube-bench; Profile and Datastream choose OpenSCAP's content;
// Timeout is in seconds.
type ComplianceToolRequest struct {
	Tool       string `json:"tool"`
	Profile    string `json:"profile,omitempty"`
	Datastream string `json:"datastream,omitempty"`
	Timeout    int    `json:"timeout,omitempty"`
}

// ComplianceToolResult is a tool's report: Report is Lynis' report file,
// OpenSCAP's ARF or kube-bench's JSON (at most 16 MiB), with its SHA-256.
type ComplianceToolResult struct {
	Tool    string `json:"tool"`
	Version string `json:"version"`
	Report  []byte `json:"report"`
	SHA256  string `json:"sha256"`
	Output  string `json:"output"`
	Error   string `json:"error,omitempty"`
}
