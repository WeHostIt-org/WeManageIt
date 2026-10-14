package swarm

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"

	"wemanageit/internal/platform"
)

// Node is one node of a Swarm.
type Node struct {
	ID            string            `json:"id"`
	Hostname      string            `json:"hostname"`
	Role          string            `json:"role"`
	Availability  string            `json:"availability"`
	State         string            `json:"state"`
	Message       string            `json:"message"`
	Addr          string            `json:"addr"`
	Leader        bool              `json:"leader"`
	Reachability  string            `json:"reachability,omitempty"`
	ManagerAddr   string            `json:"managerAddr,omitempty"`
	EngineVersion string            `json:"engineVersion"`
	OS            string            `json:"os"`
	Architecture  string            `json:"architecture"`
	CPUs          float64           `json:"cpus"`
	Memory        int64             `json:"memory"`
	Labels        map[string]string `json:"labels"`
	EngineLabels  map[string]string `json:"engineLabels"`
	// Via marks the node of the manager Core is connected through.
	Via       bool   `json:"via"`
	Version   int    `json:"version"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

func (n rawNode) node(via string) Node {
	out := Node{ID: n.ID, Hostname: n.Description.Hostname, Role: n.Spec.Role, Availability: n.Spec.Availability, State: n.Status.State, Message: n.Status.Message,
		Addr: n.Status.Addr, EngineVersion: n.Description.Engine.EngineVersion, OS: n.Description.Platform.OS, Architecture: n.Description.Platform.Architecture,
		CPUs: float64(n.Description.Resources.NanoCPUs) / 1e9, Memory: n.Description.Resources.MemoryBytes, Labels: n.Spec.Labels, EngineLabels: n.Description.Engine.Labels,
		Via: n.ID == via, Version: n.Version.Index, CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt}
	if n.ManagerStatus != nil {
		out.Leader, out.Reachability, out.ManagerAddr = n.ManagerStatus.Leader, n.ManagerStatus.Reachability, n.ManagerStatus.Addr
	}
	if out.Labels == nil {
		out.Labels = map[string]string{}
	}
	if out.EngineLabels == nil {
		out.EngineLabels = map[string]string{}
	}
	return out
}

func (m *Module) listNodes(w http.ResponseWriter, r *http.Request) {
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var raw []rawNode
	if err := call(r.Context(), c.Engine, "GET", "/nodes", nil, &raw); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	out := []Node{}
	for _, n := range raw {
		out = append(out, n.node(c.NodeID))
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Role == "manager") != (out[j].Role == "manager") {
			return out[i].Role == "manager"
		}
		return out[i].Hostname < out[j].Hostname
	})
	platform.JSON(w, 200, out)
}

func nodePath(w http.ResponseWriter, r *http.Request) (string, bool) {
	ref := r.PathValue("node")
	if !objectRef.MatchString(ref) {
		platform.Error(w, 400, "Invalid node")
		return "", false
	}
	return "/nodes/" + url.PathEscape(ref), true
}

func (m *Module) inspectNode(w http.ResponseWriter, r *http.Request) {
	path, ok := nodePath(w, r)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var raw json.RawMessage
	if err := call(r.Context(), c.Engine, "GET", path, nil, &raw); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.JSON(w, 200, raw)
}

// NodeInput changes a node: availability (active, pause or drain), role
// (worker or manager) and labels. Fields left empty keep their value.
type NodeInput struct {
	Availability string             `json:"availability"`
	Role         string             `json:"role"`
	Labels       *map[string]string `json:"labels"`
}

var labelKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-/]{0,127}$`)

func validLabels(labels map[string]string) error {
	if len(labels) > 64 {
		return errors.New("Use at most 64 labels")
	}
	for k, v := range labels {
		if !labelKey.MatchString(k) || len(v) > 1024 || containsControl(v) {
			return fmt.Errorf("Label %q is not valid", k)
		}
	}
	return nil
}

func containsControl(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != '\t' {
			return true
		}
	}
	return false
}

func (m *Module) updateNode(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	path, ok := nodePath(w, r)
	if !ok {
		return
	}
	var in NodeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	switch in.Availability {
	case "", "active", "pause", "drain":
	default:
		platform.Error(w, 400, "Availability is active, pause or drain")
		return
	}
	switch in.Role {
	case "", "worker", "manager":
	default:
		platform.Error(w, 400, "Role is worker or manager")
		return
	}
	if in.Labels != nil {
		if err := validLabels(*in.Labels); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var node rawNode
	if err := call(r.Context(), c.Engine, "GET", path, nil, &node); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if in.Role == "worker" && node.ID == c.NodeID {
		platform.Error(w, 409, "This is the manager WeManageIt is connected through; demote it through another manager")
		return
	}
	spec := map[string]any{"Name": node.Spec.Name, "Labels": node.Spec.Labels, "Role": node.Spec.Role, "Availability": node.Spec.Availability}
	if in.Availability != "" {
		spec["Availability"] = in.Availability
	}
	if in.Role != "" {
		spec["Role"] = in.Role
	}
	if in.Labels != nil {
		spec["Labels"] = *in.Labels
	}
	resource := c.Swarm.ID + "/node/" + node.Description.Hostname
	if err := call(r.Context(), c.Engine, "POST", path+"/update?version="+strconv.Itoa(node.Version.Index), spec, nil); err != nil {
		platform.Audit(m.DB, r, "swarm.node.update", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.node.update", resource, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// removeNode removes a node that has left (or, with force, one that has
// not). Managers must be demoted first.
func (m *Module) removeNode(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	path, ok := nodePath(w, r)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var node rawNode
	if err := call(r.Context(), c.Engine, "GET", path, nil, &node); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if node.Spec.Role == "manager" {
		platform.Error(w, 409, "Demote this manager to a worker before removing it")
		return
	}
	force := r.URL.Query().Get("force") == "1"
	if node.Status.State == "ready" && !force {
		platform.Error(w, 409, "This node is still up; run docker swarm leave on it first, or remove it by force")
		return
	}
	resource := c.Swarm.ID + "/node/" + node.Description.Hostname
	if err := call(r.Context(), c.Engine, "DELETE", path+"?force="+strconv.FormatBool(force), nil, nil); err != nil {
		platform.Audit(m.DB, r, "swarm.node.remove", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.node.remove", resource, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// join returns the commands that add workers and managers to the Swarm.
// The tokens are secrets: only administrators read them, and every read is
// audited.
func (m *Module) join(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var sw struct {
		JoinTokens struct{ Worker, Manager string }
	}
	var info struct {
		Swarm struct {
			NodeAddr       string
			RemoteManagers []struct{ Addr string }
		}
	}
	if err := call(r.Context(), c.Engine, "GET", "/swarm", nil, &sw); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if err := call(r.Context(), c.Engine, "GET", "/info", nil, &info); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	addr := info.Swarm.NodeAddr + ":2377"
	for _, rm := range info.Swarm.RemoteManagers {
		if rm.Addr != "" {
			addr = rm.Addr
			break
		}
	}
	platform.Audit(m.DB, r, "swarm.join.read", c.Swarm.ID, "success")
	platform.JSON(w, 200, map[string]string{"address": addr,
		"worker":  "docker swarm join --token " + sw.JoinTokens.Worker + " " + addr,
		"manager": "docker swarm join --token " + sw.JoinTokens.Manager + " " + addr})
}
