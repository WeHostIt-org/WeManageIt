package flows

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// Infrastructure as code nodes: Run Plan and Run Playbook start a plan, or
// an Ansible check, of an environment as the Flow's owner, through the
// API and its rights. They never apply: an apply is asked for and approved
// by people in the web app.

func init() {
	registerNode(iacPlanNode{})
	registerNode(iacPlaybookNode{})
}

type iacPlanNode struct{}

func (iacPlanNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.iac.plan", Version: 1, Title: "Run Plan", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/run-plan.md",
		Description: "Starts an OpenTofu or Terraform plan of an infrastructure-as-code environment. It never applies: applies are asked for and approved in the web app.",
		Parameters: []ParamSpec{
			{Name: "environment", Label: "Environment", Type: "string", Required: true, Description: "The environment's ID, from IaC Projects."},
			{Name: "commit", Label: "Commit", Type: "string", Description: "A full commit SHA; empty for the branch's newest."},
		}}
}
func (iacPlanNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (iacPlanNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "environment", "choose the environment")
}
func (iacPlanNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	return startIacRun(ctx, c, false)
}

type iacPlaybookNode struct{}

func (iacPlaybookNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.iac.playbook", Version: 1, Title: "Run Playbook", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/run-playbook.md",
		Description: "Starts a check (check mode) of an Ansible environment's playbook, optionally limited to hosts and tags. It connects to the hosts only as the Check Login, when an administrator allowed automatic checks on hosts. It never runs the playbook for real: that is asked for and approved in the web app.",
		Parameters: []ParamSpec{
			{Name: "environment", Label: "Environment", Type: "string", Required: true, Description: "The environment's ID, from IaC Projects."},
			{Name: "commit", Label: "Commit", Type: "string", Description: "A full commit SHA; empty for the branch's newest."},
			{Name: "limit", Label: "Limit to hosts", Type: "string", Description: "Hosts or groups, separated by commas."},
			{Name: "tags", Label: "Tags", Type: "string", Description: "Playbook tags, separated by commas."},
		}}
}
func (iacPlaybookNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (iacPlaybookNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "environment", "choose the environment")
}
func (iacPlaybookNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	return startIacRun(ctx, c, true)
}

// startIacRun starts a run as the Flow's owner, for one item.
func startIacRun(ctx context.Context, c *NodeCall, playbook bool) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	env := strings.TrimSpace(str(p["environment"]))
	if env == "" {
		return nil, fmt.Errorf("choose the environment")
	}
	body := map[string]any{"commit": strings.TrimSpace(str(p["commit"]))}
	if playbook {
		body["limit"], body["tags"] = strings.TrimSpace(str(p["limit"])), strings.TrimSpace(str(p["tags"]))
	}
	var run map[string]any
	if err := r.api(ctx, u, http.MethodPost, pathOf("api", "iac", "environments", env, "plan"), body, &run); err != nil {
		return nil, err
	}
	if playbook && run["tool"] != "ansible" {
		r.logf("%s: the environment is not an Ansible project's; a plan started instead.", c.Node.Name)
	}
	r.logf("%s: started run %v.", c.Node.Name, run["id"])
	return one([]Item{{JSON: map[string]any{"run": run, "link": fmt.Sprintf("#IaC%%20runs?run=%v", run["id"])}}}), nil
}
