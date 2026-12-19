package agentprotocol

import (
	"regexp"
	"strings"
)

// DrillSandboxTask makes, reads or removes a recovery drill's sandbox on
// a Docker host (Recovery's Docker drill targets, WMI-1483): an internal
// Docker network, which has no route out of the host, and one container on
// it alone, from an image already on the host (never pulled), read-only,
// with no capabilities, no privileges and small limits (body
// DrillSandboxRequest, answer DrillSandboxResult). Everything it makes is
// labelled with the drill's run and named after it; it removes only what
// carries that label. Agents that predate it answer "Unknown agent
// operation".
const DrillSandboxTask = "drill-sandbox"

// Drill sandbox operations.
const (
	DrillSandboxCreate  = "create"
	DrillSandboxInspect = "inspect"
	DrillSandboxRemove  = "remove"
)

// DrillLabel is the Docker label that names the drill a sandbox belongs to.
const DrillLabel = "wemanageit.recovery-drill"

// DrillSandboxRequest is the body of a DrillSandboxTask.
type DrillSandboxRequest struct {
	Op string `json:"op"`
	// Run is the drill's run ID: the sandbox's label and, shortened, its
	// name.
	Run string `json:"run"`
	// Image is the sandbox container's image, for create.
	Image string `json:"image,omitempty"`
}

// DrillSandboxResult answers a DrillSandboxTask. State is ok, error or
// unavailable (no Docker on the host).
type DrillSandboxResult struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Name    string `json:"name"`
	// Internal says the network exists and Docker reports it internal;
	// Running that the container runs; Networks are every network the
	// container is attached to (only the sandbox's own, when set apart).
	Internal bool     `json:"internal"`
	Running  bool     `json:"running"`
	Networks []string `json:"networks"`
	// Gone says nothing of the sandbox is left (after remove).
	Gone bool `json:"gone"`
}

var drillRun = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// DrillImage is an image reference a sandbox may use.
var DrillImage = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,199}(:[A-Za-z0-9._-]{1,128})?(@sha256:[a-f0-9]{64})?$`)

// DrillSandboxName is the network's and the container's name for a run,
// or "" for a run ID that is not one.
func DrillSandboxName(run string) string {
	if !drillRun.MatchString(run) {
		return ""
	}
	return "wmi-drill-" + strings.ReplaceAll(run, "-", "")[:12]
}

// Isolated says the sandbox is set apart: the network is internal, the
// container runs and is attached to that network alone.
func (r DrillSandboxResult) Isolated() bool {
	return r.State == "ok" && r.Internal && r.Running && len(r.Networks) == 1 && r.Networks[0] == r.Name
}
