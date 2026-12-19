package flows

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// --- Create Proxmox Guest ---------------------------------------------------

// proxmoxGuestNode creates a Proxmox guest as the create wizard does, from
// a profile or a template, after an Approval of exactly that guest: it
// plans first (name, node, address, actions), shows the plan in the
// Approval, then creates it with the planned name as the confirmation. The
// Approval stands in for the recent sign-in a run cannot give
// (platform.WithApprovedStep); the guest is internal only, as publishing
// one through a proxy is a person's.
type proxmoxGuestNode struct{}

func init() { registerNode(proxmoxGuestNode{}) }

func (proxmoxGuestNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.proxmox.guest", Version: 1, Title: "Create Proxmox Guest", Group: "wmi", Mode: "once", Docs: "flow-nodes/create-proxmox-guest.md",
		Description: "Creates a Proxmox virtual machine or container from a profile or template, internal only; asks for an Approval of the planned guest on every run.",
		Parameters: withGate(
			ParamSpec{Name: "cluster", Label: "Cluster", Type: "string", Required: true, Description: "The Proxmox cluster, by name or ID."},
			ParamSpec{Name: "kind", Label: "Kind", Type: "options", Options: []string{"qemu", "lxc"}, Required: true, Default: "qemu"},
			ParamSpec{Name: "profile", Label: "Profile", Type: "string", Description: "A provisioning profile's ID; empty creates the guest without one."},
			ParamSpec{Name: "template", Label: "Template ID", Type: "number", Description: "Virtual machines: the template to clone."},
			ParamSpec{Name: "osTemplate", Label: "Container Template", Type: "string", Description: "Containers: a volume such as local:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst."},
			ParamSpec{Name: "node", Label: "Node", Type: "string", Required: true},
			ParamSpec{Name: "storage", Label: "Storage", Type: "string", Required: true},
			ParamSpec{Name: "bridge", Label: "Bridge", Type: "string", Required: true, Default: "vmbr0"},
			ParamSpec{Name: "vlan", Label: "VLAN Tag", Type: "number"},
			ParamSpec{Name: "cores", Label: "Cores", Type: "number", Default: 2},
			ParamSpec{Name: "memoryMiB", Label: "Memory (MiB)", Type: "number", Default: 2048},
			ParamSpec{Name: "diskGiB", Label: "Disk (GiB)", Type: "number"},
			ParamSpec{Name: "name", Label: "Name", Type: "string", Description: "Empty takes the profile's naming pattern."},
			ParamSpec{Name: "tags", Label: "Tags", Type: "list"},
			ParamSpec{Name: "ipMode", Label: "Address", Type: "options", Options: []string{"dhcp", "pool", "static"}, Default: "dhcp"},
			ParamSpec{Name: "network", Label: "Network", Type: "string", Description: "An address registry network's ID, for pool and static addresses."},
			ParamSpec{Name: "address", Label: "Static Address", Type: "string"},
			ParamSpec{Name: "start", Label: "Start it", Type: "boolean", Default: true},
			ParamSpec{Name: "wait", Label: "Wait until it finishes", Type: "boolean", Default: true},
		)}
}

func (proxmoxGuestNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (proxmoxGuestNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "cluster", "choose the Proxmox cluster")
	required(n, problem, "node", "choose the node")
	required(n, problem, "storage", "choose the storage")
	if k := paramString(n, "kind"); k != "" && !strings.Contains(k, "{{") && k != "qemu" && k != "lxc" {
		problem("choose qemu or lxc")
	}
	checkGate(n, problem)
}

type proxmoxCluster struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type proxmoxPlan struct {
	Name     string   `json:"name"`
	Node     string   `json:"node"`
	Address  string   `json:"address"`
	Actions  []string `json:"actions"`
	Missing  []string `json:"missing"`
	Warnings []string `json:"warnings"`
}

// proxmoxCreateInput is the create wizard's request from a node's
// parameters for one item.
func proxmoxCreateInput(p map[string]any) map[string]any {
	in := map[string]any{"kind": firstOf(str(p["kind"]), "qemu"), "profile": str(p["profile"]), "osTemplate": str(p["osTemplate"]), "node": str(p["node"]),
		"storage": str(p["storage"]), "bridge": firstOf(str(p["bridge"]), "vmbr0"), "name": str(p["name"]), "tags": strList(p["tags"]),
		"ipMode": firstOf(str(p["ipMode"]), "dhcp"), "network": str(p["network"]), "address": str(p["address"]), "start": p["start"] != false}
	for _, k := range []string{"template", "vlan", "cores", "memoryMiB", "diskGiB"} {
		if f, ok := num(p[k]); ok {
			in[k] = int(f)
		}
	}
	return in
}

func firstOf(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func (proxmoxGuestNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	params, err := allParams(c)
	if err != nil {
		return nil, err
	}
	var clusters []proxmoxCluster
	if err := r.api(ctx, u, http.MethodGet, "/api/proxmox", nil, &clusters); err != nil {
		return nil, err
	}
	type planned struct {
		cluster proxmoxCluster
		in      map[string]any
		plan    proxmoxPlan
	}
	list := make([]planned, len(params))
	var ops []gateOp
	for i, p := range params {
		cl, err := pickRef("Proxmox cluster", str(p["cluster"]), clusters, func(x proxmoxCluster) string { return x.ID }, func(x proxmoxCluster) string { return x.Name })
		if err != nil {
			return nil, err
		}
		in := proxmoxCreateInput(p)
		var plan proxmoxPlan
		if err := r.api(ctx, u, http.MethodPost, pathOf("api", "proxmox", cl.ID, "provision", "plan"), in, &plan); err != nil {
			return nil, fmt.Errorf("planning the guest: %w", err)
		}
		if len(plan.Missing) > 0 {
			return nil, fmt.Errorf("the guest's profile needs values the node does not give: %s", strings.Join(plan.Missing, ", "))
		}
		list[i] = planned{cl, in, plan}
		label := fmt.Sprintf("Create Proxmox guest %s on %s (%s)", plan.Name, firstOf(plan.Node, str(in["node"])), cl.Name)
		if plan.Address != "" {
			label += ", address " + plan.Address
		}
		ops = append(ops, gateOp{Label: label, Method: http.MethodPost, Path: pathOf("api", "proxmox", cl.ID, "provision"),
			Change: &changeCheck{Kind: "proxmox.provisioning.create", Resource: "proxmox:" + cl.ID, Label: label}})
	}
	what := "Create Proxmox guest " + list[0].plan.Name
	if len(list) > 1 {
		what = fmt.Sprintf("Create %d Proxmox guests", len(list))
	}
	by, err := r.gate(ctx, c, u, what, ops)
	if err != nil {
		return nil, err
	}
	var out []Item
	for i, t := range list {
		wait := true
		if v, ok := params[i]["wait"].(bool); ok {
			wait = v
		}
		body := t.in
		body["confirm"] = t.plan.Name
		res, err := r.op(ctx, c, i, func() (string, any, error) {
			var j jobs.Job
			// The Approval of this very guest stands in for the recent
			// sign-in a run cannot give.
			if err := r.api(platform.WithApprovedStep(ctx, orName(by.By, "an approver")), u, http.MethodPost, pathOf("api", "proxmox", t.cluster.ID, "provision"), body, &j); err != nil {
				return "", nil, err
			}
			r.logf("%s: queued %s [%s].", c.Node.Name, j.Label, j.ID)
			return j.ID, map[string]any{"job": j.ID, "state": j.State, "label": j.Label}, nil
		}, followIf(ctx, wait, r, c))
		r.audit(ctx, c, u, "proxmox.provision", "proxmox:"+t.cluster.ID, outcomeOf(err), by, map[string]any{"guest": t.plan.Name, "node": t.plan.Node, "cluster": t.cluster.Name})
		if err != nil {
			return nil, err
		}
		m := toMap(res)
		m["guest"] = map[string]any{"name": t.plan.Name, "node": t.plan.Node, "address": t.plan.Address, "cluster": t.cluster.ID}
		out = append(out, pairedTo([]Item{{JSON: m}}, i)...)
	}
	return one(out), nil
}
