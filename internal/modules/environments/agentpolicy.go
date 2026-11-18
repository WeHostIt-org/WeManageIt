package environments

import (
	"encoding/json"
	"errors"
)

// AgentRestricted is the policy an agent started with -docker-restricted
// enforces itself, whatever Core sends (Security 18): the Environment
// Security restrictions that keep Docker from giving away the host.
var AgentRestricted = Security{DenyBindMounts: true, DenyPrivileged: true, DenyHostNamespaces: true, DenyDevices: true, DenyCapabilities: true}

// AgentRestrictedName names such a server in refusals.
const AgentRestrictedName = "This server (-docker-restricted)"

// Finding is a container, Swarm service or Stack that an agent with
// -docker-restricted would refuse to create, update or deploy, and why. A
// Stack whose configuration Core cannot check yet has Unchecked instead
// of Reasons.
type Finding struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Detail    string   `json:"detail,omitempty"`
	Reasons   []string `json:"reasons,omitempty"`
	Unchecked string   `json:"unchecked,omitempty"`
}

// RestrictionFindings is what -docker-restricted would refuse on one
// server. Containers count every container, running or not; Checked*
// count what was checked.
type RestrictionFindings struct {
	Containers        []Finding `json:"containers"`
	Services          []Finding `json:"services"`
	Stacks            []Finding `json:"stacks"`
	CheckedContainers int       `json:"checkedContainers"`
	CheckedServices   int       `json:"checkedServices"`
	CheckedStacks     int       `json:"checkedStacks"`
}

// Reasons are the restrictions err reports, or err's message when it is
// not a refusal (a configuration that could not be read).
func Reasons(err error) []string {
	if err == nil {
		return nil
	}
	var r *Restricted
	if errors.As(err, &r) && len(r.Reasons) > 0 {
		return r.Reasons
	}
	if errors.As(err, &r) {
		return []string{r.What}
	}
	return []string{err.Error()}
}

// CheckInspected checks an existing container as Docker inspects it
// (GET /containers/{id}/json) against s, as if it were created again.
// Values Docker fills in itself are left out: the cgroup namespace is
// "host" by default on cgroup v1 hosts.
func (s Security) CheckInspected(env string, inspect json.RawMessage) error {
	var c struct {
		HostConfig map[string]any
	}
	if json.Unmarshal(inspect, &c) != nil {
		return errors.New("Unreadable container configuration")
	}
	if c.HostConfig == nil {
		c.HostConfig = map[string]any{}
	}
	delete(c.HostConfig, "CgroupnsMode")
	return s.CheckContainer(env, map[string]any{"HostConfig": c.HostConfig})
}
