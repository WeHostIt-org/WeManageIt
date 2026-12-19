package flows

import (
	"context"
	"net/http"
	"slices"
)

// MR 1's Approval and Run Action nodes, as Automation v2's WeManageIt
// nodes present them: Approval is Wait for Approval among the WeManageIt
// nodes, and Run Action asks for an Approval on every run of an Action
// that makes changes. They keep their types, so saved Flows and the
// converter are unchanged; these registrations replace MR 1's (init runs
// after graphnodes.go's).

func init() {
	registerNode(waitForApproval{})
	registerNode(gatedAction{})
}

type waitForApproval struct{ approvalNode }

func (w waitForApproval) Spec() NodeSpec {
	s := w.approvalNode.Spec()
	s.Title, s.Group = "Wait for Approval", "wmi"
	return s
}

type gatedAction struct{ actionNode }

func (g gatedAction) Spec() NodeSpec {
	s := g.actionNode.Spec()
	s.Docs = "flow-nodes/run-action.md"
	s.Description = "Runs an Action of the workspace with inputs; what it returns becomes items. An Action that makes changes asks for an Approval on every run."
	s.Parameters = lockGate(append(slices.Clone(s.Parameters), gateSpec...))
	return s
}

func (g gatedAction) Check(n *Node, problem func(string, ...any)) {
	g.actionNode.Check(n, problem)
	checkGate(n, problem)
}

// Run asks for an Approval first when the Action makes changes (Actions
// make changes unless the change calendar marks them otherwise). Run per
// item, the node's items share one Approval.
func (g gatedAction) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	snap := r.p.Steps[r.prefix+c.Node.ID]
	changes := true
	if snap.ActionID != "" {
		_ = r.m.DB.QueryRow(ctx, `SELECT makes_changes FROM actions WHERE id::text=$1`, snap.ActionID).Scan(&changes)
	}
	if !changes {
		return r.childStep(ctx, c)
	}
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	label := "Run Action " + orName(snap.Name, paramString(c.Node, "action"))
	ops := []gateOp{{Label: label, Method: http.MethodPost, Path: pathOf("api", "actions", snap.ActionID, "run"),
		Change: &changeCheck{Kind: "action.run", Resource: "action:" + snap.ActionID, Label: label}}}
	by, err := r.gate(ctx, c, u, label, ops)
	if err != nil {
		return nil, err
	}
	res, err := r.op(ctx, c, c.Index, func() (string, any, error) {
		out, err := r.childStep(ctx, c)
		if err != nil {
			return "", nil, err
		}
		return "", jsonOf(out[0]), nil
	}, nil)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	r.audit(ctx, c, u, "action.run", "action:"+snap.ActionID, outcome, by, map[string]any{"action": snap.Name, "item": c.Index})
	if err != nil {
		return nil, err
	}
	return one(itemsOf(res)), nil
}
