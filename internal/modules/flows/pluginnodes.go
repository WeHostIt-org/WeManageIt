package flows

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/pluginkit"
)

// Plugin nodes (plugin API 7, docs/design/plugin-api-7.md): installed
// plugins add node types named plugin:<plugin>:<node>. API 7 plugins
// declare them (operations sent as declarative requests or run by node
// handlers, and triggers); every API 4–6 plugin's Flow steps become nodes
// (plugin:<plugin>:step:<step>) and its events one trigger
// (plugin:<plugin>:events). The types are built from the plugins module's
// list, kept for a few seconds and rebuilt when plugins change.

// pluginNodes are the node types plugins add, by type.
var pluginNodes atomic.Pointer[map[string]NodeType]

// pluginSource is the Module whose Plugins list them, and pluginStamp when
// they were last read.
var (
	pluginSource atomic.Pointer[Module]
	pluginStamp  atomic.Int64
	pluginMu     sync.Mutex
)

// pluginRefresh is how long plugin node types are kept.
const pluginRefresh = 5 * time.Second

// nodeType finds a node type: Core's, or an installed plugin's.
func nodeType(name string) (NodeType, bool) {
	if t, ok := nodeTypes[name]; ok {
		return t, true
	}
	if !strings.HasPrefix(name, "plugin:") {
		return nil, false
	}
	refreshPluginNodes(false)
	if p := pluginNodes.Load(); p != nil {
		t, ok := (*p)[name]
		return t, ok
	}
	return nil, false
}

// UsePlugins sets the plugins module that runs plugin steps and adds
// plugin nodes.
func (m *Module) UsePlugins(p PluginSteps) {
	m.Plugins = p
	pluginSource.Store(m)
	m.PluginsChanged()
}

// PluginsChanged makes the next lookup read the installed plugins again.
func (m *Module) PluginsChanged() {
	pluginStamp.Store(0)
	// Saved Flows' triggers are read again with the new node types.
	m.events.mu.Lock()
	m.events.flows = nil
	m.events.mu.Unlock()
}

// refreshPluginNodes rebuilds the plugin node types when they are older
// than pluginRefresh, or always with force.
func refreshPluginNodes(force bool) {
	if !force && time.Since(time.Unix(0, pluginStamp.Load())) < pluginRefresh {
		return
	}
	pluginMu.Lock()
	defer pluginMu.Unlock()
	if !force && time.Since(time.Unix(0, pluginStamp.Load())) < pluginRefresh {
		return
	}
	m := pluginSource.Load()
	if m == nil || m.Plugins == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	list, err := m.Plugins.NodePlugins(ctx)
	if err != nil {
		// Keep the last good list; try again on the next lookup.
		return
	}
	out := map[string]NodeType{}
	for _, p := range list {
		for _, t := range pluginNodeTypes(p) {
			out[t.Spec().Type] = t
		}
	}
	pluginNodes.Store(&out)
	pluginStamp.Store(time.Now().UnixNano())
}

// pluginNodeTypes are the node types one plugin adds.
func pluginNodeTypes(p plugins.NodePlugin) []NodeType {
	var out []NodeType
	mf := &p.Manifest
	if mf.API >= 7 {
		for _, n := range mf.Nodes {
			out = append(out, newPluginNode(p, n))
		}
	}
	if mf.Contributes != nil && mf.API >= 4 {
		for _, s := range mf.Contributes.FlowSteps {
			out = append(out, pluginStepNode{plugin: p, step: s})
		}
	}
	if mf.API >= 4 && len(mf.Events) > 0 {
		out = append(out, pluginEventsNode{plugin: p})
	}
	return out
}

// PluginInfo names the plugin a node comes from, for the node panel.
type PluginInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// Installed is false for a node a saved Flow uses whose plugin is gone.
	Installed bool `json:"installed"`
}

// OperationSpec is a plugin node's operation, for the Builder's Resource
// and Operation selects and the node panel's search.
type OperationSpec struct {
	ID          string `json:"id"`
	Resource    string `json:"resource,omitempty"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	// Action is read, write or infra (an Approval on every run).
	Action string `json:"action"`
}

// Choice is a labelled option of a parameter.
type Choice struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	// Group is the operation's resource, for an Operation select.
	Group string `json:"group,omitempty"`
}

// connectionType is the credential type a slot names for a plugin's own
// connection.
func connectionType(plugin string) string { return "plugin-connection:" + plugin }

// pluginIcon is a node's icon: a Lucide name, or the address the plugins
// module serves its SVG at.
func pluginIcon(plugin, icon string) string {
	if name, ok := strings.CutPrefix(icon, "lucide:"); ok {
		return name
	}
	if icon == "" {
		return "puzzle"
	}
	return "/api/plugins/" + plugin + "/icons/" + icon
}

// paramType maps a plugin parameter's type to the Builder's.
func paramType(t string) string {
	switch t {
	case "json":
		return "object"
	case "dateTime", "color":
		return "string"
	}
	return t
}

// paramSpec turns a plugin node parameter into the Builder's.
func paramSpec(p pluginkit.NodeParam, show map[string][]any) ParamSpec {
	s := ParamSpec{Name: p.Name, Label: p.Label, Type: paramType(p.Type), Description: p.Description, Required: p.Required, Default: p.Default,
		Placeholder: p.Placeholder, Load: p.OptionsFrom != nil, Search: p.Search, DependsOn: p.DependsOn, Advanced: p.Advanced}
	for _, o := range p.Options {
		s.Options = append(s.Options, o.Value)
		s.Choices = append(s.Choices, Choice{Value: o.Value, Label: cmpOr(o.Label, o.Value), Description: o.Description})
	}
	if len(p.ShowWhen) > 0 || len(show) > 0 {
		s.ShowWhen = map[string][]any{}
		for k, v := range p.ShowWhen {
			s.ShowWhen[k] = v
		}
		for k, v := range show {
			s.ShowWhen[k] = v
		}
	}
	for _, f := range p.Fields {
		s.Fields = append(s.Fields, paramSpec(f, nil))
	}
	return s
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// slots are a plugin node's credential slots, in Core's type names.
func slots(plugin string, list []pluginkit.NodeCredential) []CredentialSlot {
	var out []CredentialSlot
	for _, c := range list {
		s := CredentialSlot{Name: c.Name, Label: cmpOr(c.Label, "Credential"), Required: c.Required}
		for _, t := range c.Types {
			switch {
			case t == "connection":
				s.Types = append(s.Types, connectionType(plugin))
			case slices.Contains(pluginkit.BuiltinCredentialTypes, t):
				s.Types = append(s.Types, t)
			default:
				s.Types = append(s.Types, pluginkit.CredentialTypeName(plugin, t))
			}
		}
		out = append(out, s)
	}
	return out
}

// apiNode is an API 7 plugin node.
type apiNode struct {
	plugin plugins.NodePlugin
	node   pluginkit.Node
	spec   NodeSpec
}

func newPluginNode(p plugins.NodePlugin, n pluginkit.Node) apiNode {
	mf := &p.Manifest
	icon := n.Icon
	if icon == "" {
		icon = mf.Icon
	}
	spec := NodeSpec{Type: pluginkit.NodeType(p.ID, n.ID), Version: n.NodeVersion(), Title: n.Title, Group: "plugin", Description: n.Description,
		Trigger: n.Trigger != nil, Mode: "once", Icon: pluginIcon(p.ID, icon), Credentials: slots(p.ID, n.Credentials),
		Plugin: &PluginInfo{ID: p.ID, Name: mf.Name, Version: p.Version, Installed: true}, Subgroup: n.Group}
	if n.Description == "" {
		spec.Description = mf.Summary
	}
	if t := n.Trigger; t != nil && t.Poll != nil {
		spec.Parameters = append(spec.Parameters, ParamSpec{Name: "every", Label: "Check every", Type: "string",
			Default: t.Poll.Interval().String(), Description: "How often to look for new items, at least 1m."})
	}
	for _, x := range n.Parameters {
		spec.Parameters = append(spec.Parameters, paramSpec(x, nil))
	}
	many := len(n.Operations) > 1
	if many {
		op := ParamSpec{Name: "operation", Label: "Operation", Type: "options", Required: true, Default: n.Operations[0].ID}
		for _, o := range n.Operations {
			op.Options = append(op.Options, o.ID)
			op.Choices = append(op.Choices, Choice{Value: o.ID, Label: o.Title, Description: o.Description, Group: o.Resource})
		}
		spec.Parameters = append(spec.Parameters, op)
	}
	var infra []any
	for _, o := range n.Operations {
		action := mf.DefaultAction(o)
		spec.Operations = append(spec.Operations, OperationSpec{ID: o.ID, Resource: o.Resource, Title: o.Title, Description: o.Description, Action: action})
		var show map[string][]any
		if many {
			show = map[string][]any{"operation": {o.ID}}
		}
		for _, x := range o.Parameters {
			spec.Parameters = append(spec.Parameters, paramSpec(x, show))
		}
		if action == "infra" {
			infra = append(infra, o.ID)
		}
	}
	if len(infra) > 0 {
		for _, g := range gateSpec {
			if many {
				g.ShowWhen = map[string][]any{"operation": infra}
			}
			spec.Parameters = append(spec.Parameters, g)
		}
	}
	return apiNode{plugin: p, node: n, spec: spec}
}

func (t apiNode) Spec() NodeSpec { return t.spec }

func (t apiNode) Ports(*Node) ([]string, []string) {
	if t.node.Trigger != nil {
		return nil, mainHandle
	}
	return mainHandle, mainHandle
}

// operation is the operation a node's parameters choose.
func (t apiNode) operation(n *Node) (pluginkit.Operation, bool) {
	return t.node.Operation(paramString(n, "operation"))
}

func (t apiNode) Check(n *Node, problem func(string, ...any)) {
	if n.TypeVersion > 0 && n.TypeVersion != t.spec.Version {
		problem("%s was updated to version %d; review the node's parameters", t.plugin.Manifest.Name, t.spec.Version)
	}
	for _, s := range t.node.Credentials {
		if s.Required && credentialRef(n, s.Name) == "" && !(len(s.Types) == 1 && s.Types[0] == "connection" && !t.plugin.Manifest.Connection.Multiple) {
			problem("choose a %s", strings.ToLower(cmpOr(s.Label, "credential")))
		}
	}
	if t.node.Trigger != nil {
		if p := t.node.Trigger.Poll; p != nil {
			if e := paramString(n, "every"); e != "" && !strings.Contains(e, "{{") {
				if d, err := time.ParseDuration(e); err != nil || d < time.Minute || d > 24*time.Hour {
					problem("check every 1m to 24h")
				}
			}
		}
		return
	}
	o, ok := t.operation(n)
	if !ok {
		problem("choose an operation")
		return
	}
	shown := func(p pluginkit.NodeParam) bool {
		for k, want := range p.ShowWhen {
			v, ok := n.Parameters[k]
			if !ok || !slices.ContainsFunc(want, func(w any) bool { return fmt.Sprint(w) == fmt.Sprint(v) }) {
				return false
			}
		}
		return true
	}
	for _, p := range append(slices.Clone(t.node.Parameters), o.Parameters...) {
		if !p.Required || !shown(p) || p.Default != nil {
			continue
		}
		if v, ok := n.Parameters[p.Name]; !ok || v == nil || v == "" {
			problem("%s is required", p.Label)
		}
	}
	if t.plugin.Manifest.DefaultAction(o) == "infra" {
		checkGate(n, problem)
	}
}

func (t apiNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	if t.node.Trigger != nil {
		return c.r.pluginTrigger(ctx, c, t)
	}
	o, ok := t.operation(c.Node)
	if !ok {
		return nil, errors.New("choose an operation")
	}
	return c.r.pluginOperation(ctx, c, t, o)
}

// pluginStepNode is an API 4–6 plugin's Flow step as a node.
type pluginStepNode struct {
	plugin plugins.NodePlugin
	step   pluginkit.FlowStep
}

func (t pluginStepNode) Spec() NodeSpec {
	mf := &t.plugin.Manifest
	spec := NodeSpec{Type: pluginkit.NodeType(t.plugin.ID, "step:"+t.step.ID), Version: 1, Title: t.step.Label, Group: "plugin",
		Description: cmpOr(t.step.Description, mf.Summary), Mode: "once", PerItem: true, Icon: pluginIcon(t.plugin.ID, mf.Icon),
		Plugin: &PluginInfo{ID: t.plugin.ID, Name: mf.Name, Version: t.plugin.Version, Installed: true}}
	if mf.Connection.Multiple {
		spec.Credentials = []CredentialSlot{{Name: "connection", Label: "Connection", Types: []string{connectionType(t.plugin.ID)}, Required: true}}
	}
	for _, f := range t.step.Inputs {
		p := ParamSpec{Name: f.ID, Label: f.Label, Type: fieldParamType(f), Description: f.Hint, Required: f.Required, Default: f.Default, Placeholder: f.Placeholder,
			Load: f.OptionsFrom != ""}
		for _, o := range f.Options {
			p.Options = append(p.Options, o.Value)
			p.Choices = append(p.Choices, Choice{Value: o.Value, Label: o.Label})
		}
		spec.Parameters = append(spec.Parameters, p)
	}
	return spec
}

// fieldParamType maps an API 4–6 field's type to a parameter type.
func fieldParamType(f pluginkit.Field) string {
	switch f.Type {
	case "number":
		return "number"
	case "boolean":
		return "boolean"
	case "select":
		if f.Multiple {
			return "multiOptions"
		}
		return "options"
	case "textarea", "code":
		return "code"
	case "list":
		return "list"
	}
	return "string"
}

func (pluginStepNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (t pluginStepNode) Check(n *Node, problem func(string, ...any)) {
	if t.plugin.Manifest.Connection.Multiple && credentialRef(n, "connection") == "" {
		problem("choose a connection")
	}
	for _, f := range t.step.Inputs {
		if v, ok := n.Parameters[f.ID]; f.Required && f.Default == nil && (!ok || v == nil || v == "") && len(f.When) == 0 {
			problem("%s is required", f.Label)
		}
	}
}

func (t pluginStepNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	if r.m.Plugins == nil {
		return nil, errors.New("plugin steps are unavailable")
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	args := map[string]any{}
	for _, f := range t.step.Inputs {
		if v, ok := p[f.ID]; ok && v != nil && v != "" {
			args[f.ID] = v
		}
	}
	ref := "plugin:" + t.plugin.ID + ":" + t.step.ID
	conn, _ := strings.CutPrefix(credentialRef(c.Node, "connection"), "connection:")
	r.logf("%s: running %s.", c.Node.Name, ref)
	res, err := r.m.Plugins.RunFlowStep(ctx, r.actor, ref, conn, args, r.id+"/"+c.Path)
	if err != nil {
		return nil, err
	}
	c.legacy(res)
	return one(itemsOf(res)), nil
}

// pluginEventsNode starts a Flow on an API 4 plugin's events.
type pluginEventsNode struct {
	plugin plugins.NodePlugin
}

func (t pluginEventsNode) Spec() NodeSpec {
	mf := &t.plugin.Manifest
	spec := NodeSpec{Type: pluginkit.NodeType(t.plugin.ID, "events"), Version: 1, Title: "On " + mf.Name + " Event", Group: "trigger", Trigger: true, Mode: "once",
		Description: "Starts the Flow when " + mf.Name + " reports an event, with the event as one item. Runs act as whoever last saved the Flow.",
		Icon:        pluginIcon(t.plugin.ID, mf.Icon), Plugin: &PluginInfo{ID: t.plugin.ID, Name: mf.Name, Version: t.plugin.Version, Installed: true}}
	events := ParamSpec{Name: "events", Label: "Events", Type: "multiOptions", Required: true}
	for _, e := range mf.Events {
		events.Options = append(events.Options, e.ID)
		events.Choices = append(events.Choices, Choice{Value: e.ID, Label: e.Label})
	}
	spec.Parameters = []ParamSpec{events, {Name: "condition", Label: "Condition", Type: "expression", Description: "Starts only when this is true for the event's item."}}
	if mf.Connection.Multiple {
		spec.Credentials = []CredentialSlot{{Name: "connection", Label: "Connection", Types: []string{connectionType(t.plugin.ID)}, Required: true}}
	}
	return spec
}

func (pluginEventsNode) Ports(*Node) ([]string, []string) { return nil, mainHandle }
func (t pluginEventsNode) Check(n *Node, problem func(string, ...any)) {
	if len(eventList(n)) == 0 {
		problem("choose the events that start the Flow")
	}
	for _, e := range eventList(n) {
		if _, ok := t.plugin.Manifest.Event(e); !ok {
			problem("%s reports no event %q", t.plugin.Manifest.Name, e)
		}
	}
	if t.plugin.Manifest.Connection.Multiple && credentialRef(n, "connection") == "" {
		problem("choose a connection")
	}
}
func (pluginEventsNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return one(c.input0()), nil
}

// missingPluginNode stands in for a node whose plugin is not installed,
// so the Builder can still show it.
func missingPluginNode(typ string) NodeSpec {
	plugin, _, _ := pluginkit.ParseNodeType(typ)
	return NodeSpec{Type: typ, Version: 1, Title: "Plugin Not Installed", Group: "plugin", Mode: "once", Icon: "puzzle",
		Description: "The plugin " + plugin + " that adds this node is not installed.", Plugin: &PluginInfo{ID: plugin, Name: plugin}}
}

// typeOf is a node type, or nil when there is none by that name.
func typeOf(name string) NodeType {
	t, _ := nodeType(name)
	return t
}

// specOf is a node type's spec; an empty one when there is none.
func specOf(name string) NodeSpec {
	if t := typeOf(name); t != nil {
		return t.Spec()
	}
	return NodeSpec{}
}

// pluginNodeSpecs are the node types installed plugins add, for the
// Builder's catalogue.
func pluginNodeSpecs() []NodeSpec {
	refreshPluginNodes(false)
	p := pluginNodes.Load()
	if p == nil {
		return nil
	}
	out := make([]NodeSpec, 0, len(*p))
	for _, t := range *p {
		out = append(out, t.Spec())
	}
	return out
}
