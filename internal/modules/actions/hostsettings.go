package actions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Server Hosts (Settings.Placement host): the script runs on each target
// Server itself, through its agent's Host Scripts task, with no container.
// Only interpreters the agent offers are host-capable.

// hostInterpreters maps host-capable runtimes to the agent's interpreter.
var hostInterpreters = map[string]string{
	"sh":         "sh",
	"bash":       "bash",
	"python":     "python3",
	"perl":       "perl",
	"powershell": "pwsh",
}

// HostCapable reports whether a runtime can run on Server hosts.
func HostCapable(runtime string) bool { _, ok := hostInterpreters[runtime]; return ok }

// HostInterpreter is the agent interpreter for a host-capable runtime.
func HostInterpreter(runtime string) string { return hostInterpreters[runtime] }

// Host defaults and limits.
const (
	hostDefaultRunAs   = "root"
	hostDefaultTimeout = agentprotocol.HostScriptDefaultTimeout
	hostMaxTimeout     = agentprotocol.HostScriptMaxTimeout
	// hostMaxTargets bounds each kind of target an Action names.
	hostMaxTargets = 200
	// hostParallel is how many Servers a run reaches at once.
	hostParallel = 64
	// hostKeptOutput is how much output is kept per Server.
	hostKeptOutput = 1 << 20
)

// HostSettings are the settings of a script placed on Server hosts.
type HostSettings struct {
	// RunAs is the user the script runs as on each host; the agent's
	// -host-script-users must allow it. Empty is root.
	RunAs string `json:"runAs,omitempty"`
	// TimeoutSeconds stops the script on a host after this long: 1 to
	// 86400, 0 for 600.
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
	// Targets are the Servers it runs on.
	Targets HostTargets `json:"targets"`
	// Approvers are the workspace groups who may approve a run; empty is
	// the workspace's administrators.
	Approvers []string `json:"approvers,omitempty"`
	// AllowStarterApproval lets whoever started a run approve it.
	AllowStarterApproval bool `json:"allowStarterApproval,omitempty"`
}

// HostTargets name Servers by ID, by Server tag and by Fleet group.
type HostTargets struct {
	Servers []string `json:"servers"`
	Tags    []string `json:"tags"`
	Fleets  []string `json:"fleets"`
}

// Empty reports whether no target is named.
func (t HostTargets) Empty() bool { return len(t.Servers)+len(t.Tags)+len(t.Fleets) == 0 }

var unixUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// cleanList trims, drops empties and duplicates, keeping the order.
func cleanList(in []string, lower bool) []string {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if lower {
			s = strings.ToLower(s)
		}
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// normalized checks host settings and fills in their defaults.
func (h HostSettings) normalized() (HostSettings, error) {
	h.RunAs = strings.TrimSpace(h.RunAs)
	if h.RunAs == "" {
		h.RunAs = hostDefaultRunAs
	}
	if h.TimeoutSeconds == 0 {
		h.TimeoutSeconds = hostDefaultTimeout
	}
	h.Targets.Servers = cleanList(h.Targets.Servers, true)
	h.Targets.Tags = cleanList(h.Targets.Tags, true)
	h.Targets.Fleets = cleanList(h.Targets.Fleets, true)
	h.Approvers = cleanList(h.Approvers, false)
	switch {
	case !unixUser.MatchString(h.RunAs):
		return h, errors.New("Run As is a Unix user name, such as root or deploy")
	case h.TimeoutSeconds < 1 || h.TimeoutSeconds > hostMaxTimeout:
		return h, errors.New("A host script times out after 1 second to 24 hours")
	case h.Targets.Empty():
		return h, errors.New("Choose the Servers, Server tags or Fleets it runs on")
	case len(h.Targets.Servers) > hostMaxTargets || len(h.Targets.Tags) > hostMaxTargets || len(h.Targets.Fleets) > hostMaxTargets:
		return h, fmt.Errorf("Name at most %d Servers, %d tags and %d Fleets", hostMaxTargets, hostMaxTargets, hostMaxTargets)
	case len(h.Approvers) > 20:
		return h, errors.New("Name at most 20 approver groups")
	}
	for _, id := range append(slices.Clone(h.Targets.Servers), h.Targets.Fleets...) {
		if !uuidLike.MatchString(id) {
			return h, errors.New("Name Servers and Fleets by their IDs")
		}
	}
	for _, t := range h.Targets.Tags {
		if len(t) > 64 {
			return h, errors.New("Server tags are at most 64 characters")
		}
	}
	return h, nil
}

var uuidLike = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// hostServer is a Server a run's targets resolve to, with what Core knows
// about its agent.
type hostServer struct {
	ID, Name, Kind string
	// Agent: managed by an agent; Enabled: it reports host-scripts;
	// Container: the agent runs in a container.
	Agent, Enabled, Container bool
	// Personal: it is a personal device (docs/DEVICES.md).
	Personal bool
}

// Skip reasons, shown as they are.
const (
	reasonNotEnabled  = "Host Scripts Not Enabled"
	reasonNoAgent     = "Not Managed by an Agent"
	reasonCluster     = "Kubernetes Clusters Do Not Run Host Scripts"
	reasonContainer   = "Agent Runs in a Container"
	reasonNotApproved = "Not Approved"
	reasonPersonal    = "Personal Device"
	reasonOffline     = "Server Offline"
	reasonOverlap     = "Still Running from an Earlier Run"
)

// skipReason is why a Server is skipped, or "" when it can run the script.
func skipReason(s hostServer) string {
	switch {
	case s.Kind == "kubernetes":
		return reasonCluster
	case !s.Agent:
		return reasonNoAgent
	case s.Personal:
		return reasonPersonal
	case s.Container:
		return reasonContainer
	case !s.Enabled:
		return reasonNotEnabled
	}
	return ""
}

// HostTarget is one Server of a run, as it was resolved.
type HostTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Reason is why it is skipped; empty when it runs.
	Reason string `json:"reason,omitempty"`
}

// splitTargets orders Servers by name and says which run and which are
// skipped, and why.
func splitTargets(servers []hostServer) (run, skipped []HostTarget) {
	sort.SliceStable(servers, func(i, j int) bool {
		if servers[i].Name != servers[j].Name {
			return servers[i].Name < servers[j].Name
		}
		return servers[i].ID < servers[j].ID
	})
	run, skipped = []HostTarget{}, []HostTarget{}
	seen := map[string]bool{}
	for _, s := range servers {
		if seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		if why := skipReason(s); why != "" {
			skipped = append(skipped, HostTarget{ID: s.ID, Name: s.Name, Reason: why})
		} else {
			run = append(run, HostTarget{ID: s.ID, Name: s.Name})
		}
	}
	return run, skipped
}

// hostKey is the overlap key of an Action on one Server: one run of an
// Action at a time per Server.
func hostKey(actionID, serverID string) string { return "action-host:" + actionID + ":" + serverID }

// targetsDigest identifies exactly what an Approval covers: the script's
// SHA-256, the user and interpreter, and the Servers it runs on.
func targetsDigest(scriptSHA, interpreter, runAs string, servers []HostTarget, inputs string) string {
	ids := make([]string, 0, len(servers))
	for _, s := range servers {
		ids = append(ids, s.ID)
	}
	sort.Strings(ids)
	h := sha256.Sum256([]byte(scriptSHA + "\n" + interpreter + "\n" + runAs + "\n" + strings.Join(ids, ",") + "\n" + inputs))
	return hex.EncodeToString(h[:])
}

// inputsHash is the SHA-256 of what each host is sent besides the saved
// script: the script as sent (with its set -- line) and its variables, in
// a canonical order. An Approval's digest binds it.
func inputsHash(script string, env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	fmt.Fprintf(h, "%d:%s", len(script), script)
	for _, k := range keys {
		fmt.Fprintf(h, "\n%d:%s=%d:%s", len(k), k, len(env[k]), env[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// describeInputs lists a run's inputs for its Approval, by name, each value
// as JSON cut at 200 characters, at most 3000 characters in all; the
// digest binds every input whatever is shown.
func describeInputs(env map[string]string) string {
	var args map[string]any
	_ = json.Unmarshal([]byte(env["WMI_ARGS"]), &args)
	if len(args) == 0 {
		return "- None"
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		raw, _ := json.Marshal(args[k])
		v := string(raw)
		if r := []rune(v); len(r) > 200 {
			v = string(r[:200]) + "…"
		}
		line := fmt.Sprintf("- %s: `%s`\n", k, strings.ReplaceAll(v, "`", "'"))
		if b.Len()+len(line) > 3000 {
			fmt.Fprintf(&b, "- … and %d more\n", len(keys)-i)
			break
		}
		b.WriteString(line)
	}
	return strings.TrimRight(b.String(), "\n")
}

// hostRunLimit is the longest an action.host execution may take; runs
// that might take longer are refused (hostFits).
const hostRunLimit = 72 * time.Hour

// hostDuration is the longest a run on n Servers may take: they run in
// batches of hostParallel, and in each batch a Server may wait for its
// agent, run to its timeout and report.
func hostDuration(n, timeoutSeconds int) time.Duration {
	batches := (n + hostParallel - 1) / hostParallel
	if batches < 1 {
		batches = 1
	}
	per := hostAgentWait + time.Duration(timeoutSeconds)*time.Second + 2*time.Minute
	return time.Duration(batches)*per + 10*time.Minute
}

// hostAgentWait is the longest a run waits for an offline Server's agent.
const hostAgentWait = 15 * time.Minute

// hostFits refuses a run that might not finish within hostRunLimit.
func hostFits(n, timeoutSeconds int) error {
	if hostDuration(n, timeoutSeconds) <= hostRunLimit {
		return nil
	}
	batches := (n + hostParallel - 1) / hostParallel
	return fmt.Errorf("%d Servers run in %d batches of %d, and with a timeout of %d seconds that could take longer than %d hours; shorten the timeout or target fewer Servers",
		n, batches, hostParallel, timeoutSeconds, int(hostRunLimit.Hours()))
}

// hostScript is what a host runs for a script with arguments: the script
// unchanged, with the arguments as WMI_ARGS (JSON). Shell scripts with a
// main function's inputs also get them positionally, as in their container
// wrapper: a first line sets $1, $2, … from WMI_ARG_1, WMI_ARG_2, ….
func hostScript(runtime, script string, schema *Schema, args map[string]any) (string, map[string]string) {
	raw, _ := json.Marshal(args)
	env := map[string]string{"WMI_ARGS": string(raw)}
	if runtime != "sh" && runtime != "bash" {
		return script, env
	}
	var order []string
	if schema != nil && schema.Main {
		order = schema.Order
	}
	values := positional(order, args)
	if len(values) == 0 {
		return script, env
	}
	refs := make([]string, len(values))
	for i, v := range values {
		name := fmt.Sprintf("WMI_ARG_%d", i+1)
		env[name] = v
		refs[i] = `"$` + name + `"`
	}
	prefix := "set -- " + strings.Join(refs, " ") + "\n"
	// A shebang stays the first line.
	if strings.HasPrefix(script, "#!") {
		first, rest, _ := strings.Cut(script, "\n")
		return first + "\n" + prefix + rest, env
	}
	return prefix + script, env
}
