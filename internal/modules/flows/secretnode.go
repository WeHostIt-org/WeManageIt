package flows

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

func init() { registerNode(secretNode{}) }

// secretNode asks for a secret's rotation or gives the reference that
// names it. No Flow gets a value from it.
type secretNode struct{}

var secretOperations = []string{"reference", "rotate"}

func (secretNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.secret", Version: 1, Title: "Secret", Group: "wmi", Mode: "perItem", PerItem: true, Icon: "key-round", Docs: "flow-nodes/secret.md",
		Description: "Gives the reference that names a secret, or asks for its rotation. Never gives a value.",
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: secretOperations, Required: true, Default: "reference"},
			{Name: "name", Label: "Secret", Type: "string", Required: true, Description: "Its name in Shared Configuration."},
			{Name: "reason", Label: "Reason", Type: "string", ShowWhen: show("operation", "rotate"), Description: "Written to the audit log."},
		}}
}
func (secretNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (secretNode) Check(n *Node, problem func(string, ...any)) {
	op := optionOr(n, "operation", "reference")
	if !strings.Contains(op, "{{") && !slices.Contains(secretOperations, op) {
		problem("choose an operation: %s", strings.Join(secretOperations, ", "))
	}
	required(n, problem, "name", "give the name of a secret")
	if op == "rotate" {
		required(n, problem, "reason", "give a reason for the rotation")
	}
}

func (secretNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	u, err := c.r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(str(p["name"]))
	var res map[string]any
	switch op := str(p["operation"]); op {
	case "reference", "":
		err = c.r.api(ctx, u, http.MethodGet, pathOf("api", "secret-references", name), nil, &res)
	case "rotate":
		err = c.r.api(ctx, u, http.MethodPost, pathOf("api", "secret-references", name, "rotate"), map[string]any{"reason": str(p["reason"])}, &res)
	default:
		return nil, fmt.Errorf("unknown operation %q", op)
	}
	if err != nil {
		return nil, err
	}
	return one([]Item{{JSON: res}}), nil
}
