package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// POST /api/flows/node-options loads a plugin node parameter's choices
// (optionsFrom), as the user, read-only and never cached: from a read
// handler, or a declarative request.

// NodeOptionsInput asks for one parameter's choices.
type NodeOptionsInput struct {
	WorkspaceID string            `json:"workspaceId"`
	FlowID      string            `json:"flowId"`
	Type        string            `json:"type"`
	Parameter   string            `json:"parameter"`
	Parameters  map[string]any    `json:"parameters"`
	Credentials map[string]string `json:"credentials"`
	Search      string            `json:"search"`
	Cursor      string            `json:"cursor"`
}

// NodeOptions are a page of choices.
type NodeOptions struct {
	Options []Choice `json:"options"`
	Cursor  string   `json:"cursor,omitempty"`
}

// maxOptions bounds one page of choices.
const maxOptions = 1000

func (m *Module) nodeOptions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in NodeOptionsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.mayEdit(w, r, &in.WorkspaceID, in.FlowID) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	// As the caller with their own role, not the administrator a workspace
	// developer's request is raised to (L-5).
	out, err := m.loadOptions(ctx, workspaces.Caller(r.Context()), in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// loadOptions loads a parameter's choices with the node's Credential or
// connection, as u.
func (m *Module) loadOptions(ctx context.Context, u platform.User, in NodeOptionsInput) (NodeOptions, error) {
	if core, ok := typeOf(in.Type).(coreOptions); ok {
		out, err := core.options(ctx, m, u, in)
		return clipOptions(out), err
	}
	t, ok := typeOf(in.Type).(apiNode)
	if !ok {
		if typeOf(in.Type) == nil {
			return NodeOptions{}, errors.New("this node's plugin is not installed")
		}
		return NodeOptions{}, errors.New("this node has no choices to load")
	}
	n := &Node{ID: "options", Name: t.spec.Title, Type: in.Type, Parameters: in.Parameters, Credentials: in.Credentials}
	if n.Parameters == nil {
		n.Parameters = map[string]any{}
	}
	param, op, ok := t.optionParam(n, in.Parameter)
	if !ok || param.OptionsFrom == nil {
		return NodeOptions{}, fmt.Errorf("%s has no choices to load", in.Parameter)
	}
	g := &Graph{Nodes: []Node{*n}}
	run, err := m.exprRun(ctx, Flow{ID: in.FlowID, Name: "Builder", WorkspaceID: in.WorkspaceID}, g, "", u)
	if err != nil {
		return NodeOptions{}, err
	}
	c := &NodeCall{r: run, Node: &g.Nodes[0], Path: "options", creds: &nodeCreds{}}
	defer run.credentialsDone(context.WithoutCancel(ctx), c.creds, nil)
	use, err := run.pluginUse(ctx, c, t, "read", op.WorkspaceRole)
	if err != nil {
		return NodeOptions{}, err
	}
	// Parameters still holding expressions are left out: they have no
	// value until the Flow runs.
	p := map[string]any{}
	for k, v := range n.Parameters {
		if s, ok := v.(string); ok && strings.Contains(s, "{{") {
			continue
		}
		p[k] = v
	}
	from := param.OptionsFrom
	if from.Handler != "" {
		raw, err := m.Plugins.RunNode(ctx, use.access, from.Handler, map[string]any{"parameters": p, "search": in.Search, "cursor": in.Cursor,
			"credential": use.fields})
		if err != nil {
			return NodeOptions{}, err
		}
		var res struct {
			Options []pluginkit.NodeOption `json:"options"`
			Cursor  string                 `json:"cursor"`
		}
		// A handler may also return the list itself.
		if json.Unmarshal(raw, &res) != nil || res.Options == nil {
			_ = json.Unmarshal(raw, &res.Options)
		}
		out := NodeOptions{Options: []Choice{}, Cursor: res.Cursor}
		for _, o := range res.Options {
			out.Options = append(out.Options, Choice{Value: o.Value, Label: cmpOr(o.Label, o.Value), Description: o.Description})
		}
		return clipOptions(out), nil
	}
	vars := pluginVars(p, use.fields)
	vars["$search"], vars["$cursor"] = in.Search, in.Cursor
	base := pluginkit.MergeRequests(t.node.Request, from.Request)
	req, err := c.pluginRequest(ctx, &base, nil, p, vars, 0)
	if err != nil {
		return NodeOptions{}, err
	}
	res, err := run.pluginSend(ctx, c, t, use, req, false)
	if err != nil {
		return NodeOptions{}, err
	}
	rv := res.value()
	vars["$response"] = rv
	list, err := pluginPath(c, cmpOr(from.Items, "body"), rv, 0, vars)
	if err != nil {
		return NodeOptions{}, fmt.Errorf("optionsFrom.items: %w", err)
	}
	entries, _ := list.([]any)
	out := NodeOptions{Options: []Choice{}}
	for _, e := range entries {
		vars["$item"] = e
		ev := func(tpl, def string) string {
			if tpl == "" {
				return def
			}
			v, err := c.evalTemplate(tpl, 0, vars)
			if err != nil {
				return def
			}
			return str(v)
		}
		value := ev(from.Value, str(e))
		out.Options = append(out.Options, Choice{Value: value, Label: ev(from.Label, value), Description: ev(from.Description, "")})
	}
	return clipOptions(out), nil
}

func clipOptions(o NodeOptions) NodeOptions {
	if len(o.Options) > maxOptions {
		o.Options = o.Options[:maxOptions]
	}
	return o
}

// optionParam finds a parameter of the node, or of its chosen operation.
func (t apiNode) optionParam(n *Node, name string) (pluginkit.NodeParam, pluginkit.Operation, bool) {
	o, _ := t.operation(n)
	for _, list := range [][]pluginkit.NodeParam{o.Parameters, t.node.Parameters} {
		for _, p := range list {
			if p.Name == name {
				return p, o, true
			}
		}
	}
	return pluginkit.NodeParam{}, o, false
}
