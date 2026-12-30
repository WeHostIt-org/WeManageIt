package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/modules/actions"
)

// NodeType is a kind of graph node. Core nodes register here; MR 5, 6
// and plugins (MR 12) add their own.
type NodeType interface {
	Spec() NodeSpec
	// Ports are a node's input and output handles, which may depend on its
	// parameters.
	Ports(n *Node) (in, out []string)
	// Check reports what is wrong with a node's parameters.
	Check(n *Node, problem func(format string, args ...any))
	// Run turns a node's input items (one list per input handle) into its
	// output items (one list per output handle).
	Run(ctx context.Context, c *NodeCall) ([][]Item, error)
}

// NodeSpec describes a node type, for the node panel and node details.
type NodeSpec struct {
	Type        string `json:"type"`
	Version     int    `json:"version"`
	Title       string `json:"title"`
	Group       string `json:"group"`
	Description string `json:"description"`
	Trigger     bool   `json:"trigger,omitempty"`
	// Mode is how the node runs by default: once for all items, or
	// perItem; PerItem says whether it can run per item at all.
	Mode        string           `json:"mode"`
	PerItem     bool             `json:"perItem,omitempty"`
	Parameters  []ParamSpec      `json:"parameters"`
	Credentials []CredentialSlot `json:"credentials,omitempty"`
	// ChildJob nodes run as executions of their own; the others run in
	// Core.
	ChildJob bool `json:"childJob,omitempty"`
	// Icon is a Lucide icon name, or a plugin icon's address; Docs the
	// node's page under docs/.
	Icon string `json:"icon,omitempty"`
	Docs string `json:"docs,omitempty"`
	// Plugin is the plugin a node comes from, Subgroup its heading under
	// the plugin, and Operations what a plugin node does (plugin API 7).
	Plugin     *PluginInfo     `json:"plugin,omitempty"`
	Subgroup   string          `json:"subgroup,omitempty"`
	Operations []OperationSpec `json:"operations,omitempty"`
}

// ParamSpec is one of a node type's parameters. Types are string,
// number, boolean, options, expression, code, markdown, object, list,
// inputs, schema and the references (action, flow), plus the structured
// ones the Builder renders as editors: conditions (conditionsParam),
// keyValues ([{name, value}]), fieldList ([]string), sortFields
// ([{field, order}]), aggregations ([{operation, field, as}]), fields
// (Edit Fields' [{name, type, value}]); schema is an Action input schema,
// as Approval and Form nodes' forms. A list parameter's rows are
// described by Fields.
type ParamSpec struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Description string   `json:"description,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Default     any      `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"`
	// ShowWhen shows the parameter only while each named parameter has
	// one of the listed values (a missing one counts as its default).
	ShowWhen map[string][]any `json:"showWhen,omitempty"`
	// Fields are the columns of a list's rows.
	Fields []ParamSpec `json:"fields,omitempty"`
	// Choices label Options; Load says the choices come from POST
	// /api/flows/node-options, Search that it searches as you type,
	// DependsOn the parameters they depend on. Advanced parameters show
	// under Options, collapsed.
	Choices     []Choice `json:"choices,omitempty"`
	Load        bool     `json:"load,omitempty"`
	Search      bool     `json:"search,omitempty"`
	DependsOn   []string `json:"dependsOn,omitempty"`
	Advanced    bool     `json:"advanced,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	// Locked keeps the parameter at its Default: shown, never changed
	// (Require Recent Sign-In on nodes that change infrastructure).
	Locked bool `json:"locked,omitempty"`
}

// show is ShowWhen for one value list.
func show(pairs ...any) map[string][]any {
	out := map[string][]any{}
	for i := 0; i+1 < len(pairs); i += 2 {
		k := pairs[i].(string)
		switch v := pairs[i+1].(type) {
		case []any:
			out[k] = v
		case []string:
			for _, s := range v {
				out[k] = append(out[k], s)
			}
		default:
			out[k] = []any{v}
		}
	}
	return out
}

// nodeTypes are the registered node types, by type.
var nodeTypes = map[string]NodeType{}

func registerNode(t NodeType) { nodeTypes[t.Spec().Type] = t }

// NodeTypes lists the node types, for the Builder.
func NodeTypes() []NodeSpec {
	out := make([]NodeSpec, 0, len(nodeTypes))
	for name, t := range nodeTypes {
		// The node of tenants' own is offered inside tenants only.
		if name != workloadType {
			out = append(out, t.Spec())
		}
	}
	out = append(out, pluginNodeSpecs()...)
	slices.SortFunc(out, func(a, b NodeSpec) int { return strings.Compare(a.Group+a.Title, b.Group+b.Title) })
	return out
}

func init() {
	for _, t := range []NodeType{manualTrigger{}, errorTrigger{}, noopNode{}, mergeNode{}, ifNode{}, switchNode{},
		splitOutNode{}, aggregateNode{}, waitNode{}, approvalNode{}, actionNode{}, codeNode{}, subflowNode{}, pluginNode{}} {
		registerNode(t)
	}
}

// NodeCall is one run of a node: its inputs, and what it may use.
type NodeCall struct {
	r    *graphRun
	Node *Node
	Path string
	// Inputs are the items on each input handle; a perItem run gets the
	// one item it runs for, at Index of the first input.
	Inputs [][]Item
	Index  int
	// All are the first input's items, for $input.all().
	All []Item
	// Arrived is the input that arrived first, for a Merge that takes it.
	Arrived int
	perItem bool
	// creds are the Credentials the node run used.
	creds *nodeCreds
}

// scope is the expression scope for the node's ith input item.
func (c *NodeCall) scope(i int) *ExprScope {
	var item Item
	if len(c.Inputs) > 0 && i < len(c.Inputs[0]) {
		item = c.Inputs[0][i]
	}
	s := c.r.exprScope(c.Node, item, c.Index+i, c.All)
	s.Extra = c.r.extra
	return s
}

// Params are the node's parameters with expressions evaluated for its
// first input item.
func (c *NodeCall) Params() (map[string]any, error) { return c.ParamsFor(0) }

// ParamsFor evaluates the node's parameters for input item i.
func (c *NodeCall) ParamsFor(i int) (map[string]any, error) {
	v, err := evalParams(c.Node.Parameters, c.scope(i))
	if err != nil {
		return nil, err
	}
	out, _ := v.(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// ParamsExcept is ParamsFor without the named parameters, which the node
// evaluates itself later with variables of its own (EvalWith).
func (c *NodeCall) ParamsExcept(i int, names ...string) (map[string]any, error) {
	params := make(map[string]any, len(c.Node.Parameters))
	for k, v := range c.Node.Parameters {
		if !slices.Contains(names, k) {
			params[k] = v
		}
	}
	v, err := evalParams(params, c.scope(i))
	if err != nil {
		return nil, err
	}
	out, _ := v.(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// Eval evaluates one template for input item i.
func (c *NodeCall) Eval(template string, i int) (any, error) {
	return graphExpressions.Eval(template, c.scope(i))
}

func (c *NodeCall) Logf(format string, args ...any) {
	c.r.logf("%s: "+format, append([]any{c.Node.Name}, args...)...)
}

// legacy records the raw value the node returned, for converted
// expressions.
func (c *NodeCall) legacy(v any) { c.r.setLegacy(c.Path, c.perItem, c.Index, v) }

func one(items []Item) [][]Item { return [][]Item{items} }

// input0 is the first input's items.
func (c *NodeCall) input0() []Item {
	if len(c.Inputs) == 0 {
		return nil
	}
	return c.Inputs[0]
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

// truth is JavaScript's truthiness for JSON values.
func truth(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	}
	return true
}

func paramString(n *Node, name string) string { return str(n.Parameters[name]) }

func paramInt(n *Node, name string, def int) int {
	if f, ok := num(n.Parameters[name]); ok {
		return int(f)
	}
	return def
}

// mainHandle is the single main handle.
var mainHandle = []string{"main"}

// --- Triggers ---------------------------------------------------------

// manualTrigger starts runs: Run, Schedules, Routes, webhooks and calls
// give it the Flow's inputs as one item.
type manualTrigger struct{}

func (manualTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.manual", Version: 1, Title: "Start", Group: "trigger", Trigger: true, Mode: "once", Icon: "play", Docs: "flow-nodes/start.md",
		Description: "Starts the Flow when it is run, scheduled or called, with its inputs as one item.", Parameters: []ParamSpec{}}
}
func (manualTrigger) Ports(*Node) ([]string, []string)  { return nil, mainHandle }
func (manualTrigger) Check(*Node, func(string, ...any)) {}
func (manualTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return one(c.input0()), nil
}

// errorTrigger starts the nodes after it when the run fails.
type errorTrigger struct{}

func (errorTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.error", Version: 1, Title: "On Failure", Group: "trigger", Trigger: true, Mode: "once", Icon: "alert", Docs: "flow-nodes/on-failure.md",
		Description: "Runs the nodes after it when a node fails the run, with the error (message and node) as one item.", Parameters: []ParamSpec{}}
}
func (errorTrigger) Ports(*Node) ([]string, []string)  { return nil, mainHandle }
func (errorTrigger) Check(*Node, func(string, ...any)) {}
func (errorTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return one(c.input0()), nil
}

// --- Flow control -----------------------------------------------------

type noopNode struct{}

func (noopNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.noop", Version: 1, Title: "No Operation", Group: "flow", Mode: "once", Icon: "arrow-right", Docs: "flow-nodes/no-operation.md",
		Description: "Passes its items on unchanged.", Parameters: []ParamSpec{}}
}
func (noopNode) Ports(*Node) ([]string, []string)  { return mainHandle, mainHandle }
func (noopNode) Check(*Node, func(string, ...any)) {}
func (noopNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	c.passLegacy()
	return one(c.input0()), nil
}

// mergeNode joins the items of several inputs.
type mergeNode struct{}

var mergeModes = []string{"append", "combineByPosition", "combineByKey", "allCombinations", "chooseInput", "firstArrived"}

func (mergeNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.merge", Version: 1, Title: "Merge", Group: "flow", Mode: "once", Icon: "merge", Docs: "flow-nodes/merge.md",
		Description: "Joins items from several inputs: appends them, combines them by position or key, makes every combination, picks one input, or takes the first to arrive.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Mode", Type: "options", Options: mergeModes, Default: "append", Required: true},
			{Name: "inputs", Label: "Inputs", Type: "number", Default: 2, Description: "2 to 10."},
			{Name: "field1", Label: "Key on input 1", Type: "string", Description: "Combine by key: the field to match on the first input."},
			{Name: "field2", Label: "Key on input 2", Type: "string", Description: "Combine by key: the field to match on the second input; the first's when empty."},
			{Name: "join", Label: "Keep", Type: "options", Options: []string{"inner", "left", "outer"}, Default: "inner", Description: "Combine by key or position: matches only, all of the first input, or everything."},
			{Name: "choose", Label: "Input", Type: "number", Default: 1, Description: "Choose input: which one to output."},
		}}
}

func mergeInputs(n *Node) int { return min(max(paramInt(n, "inputs", 2), 2), 10) }

func (mergeNode) Ports(n *Node) ([]string, []string) {
	in := make([]string, mergeInputs(n))
	for i := range in {
		in[i] = "in" + strconv.Itoa(i)
	}
	return in, mainHandle
}

func (mergeNode) Check(n *Node, problem func(string, ...any)) {
	mode := paramString(n, "mode")
	if mode == "" {
		mode = "append"
	}
	if !slices.Contains(mergeModes, mode) {
		problem("unknown merge mode %q", mode)
	}
	if k := paramInt(n, "inputs", 2); k < 2 || k > 10 {
		problem("merge 2 to 10 inputs")
	}
	switch mode {
	case "combineByKey":
		if paramString(n, "field1") == "" {
			problem("name the field to match on")
		}
		fallthrough
	case "allCombinations":
		if mergeInputs(n) != 2 {
			problem("this mode merges two inputs")
		}
	case "chooseInput":
		if c := paramInt(n, "choose", 1); c < 1 || c > mergeInputs(n) {
			problem("choose an input from 1 to %d", mergeInputs(n))
		}
	}
	if j := paramString(n, "join"); j != "" && !slices.Contains([]string{"inner", "left", "outer"}, j) {
		problem("keep matches only (inner), all of the first input (left) or everything (outer)")
	}
}

// firstArrives says the merge runs as soon as one input has items.
func (mergeNode) firstArrives(n *Node) bool { return paramString(n, "mode") == "firstArrived" }

func combine(items ...Item) Item {
	out := Item{JSON: map[string]any{}}
	for in, it := range items {
		maps.Copy(out.JSON, it.JSON)
		if it.Binary != nil {
			if out.Binary == nil {
				out.Binary = map[string]BinaryRef{}
			}
			maps.Copy(out.Binary, it.Binary)
		}
		out.PairedItem = append(out.PairedItem, withInput(it.PairedItem, in)...)
	}
	return out
}

func withInput(p []Pair, in int) []Pair {
	out := make([]Pair, len(p))
	for i, x := range p {
		out[i] = Pair{Item: x.Item, Input: in}
	}
	return out
}

// lookup reads a dotted field path from an item's JSON.
func lookup(j map[string]any, path string) (any, bool) {
	var cur any = j
	for _, part := range strings.Split(path, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = obj[part]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func (mergeNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	out, err := merge(c)
	if err != nil {
		return nil, err
	}
	// A converted branch step's result: the branch that ran's (last), or
	// every branch's (list).
	switch paramString(c.Node, "legacyResult") {
	case "last":
		for h, items := range c.Inputs {
			if len(items) > 0 {
				c.legacy(c.r.inputLegacy(c.Node, h))
				break
			}
		}
	case "list":
		list := make([]any, len(c.Inputs))
		for h := range c.Inputs {
			list[h] = c.r.inputLegacy(c.Node, h)
		}
		c.legacy(list)
	}
	return out, nil
}

func merge(c *NodeCall) ([][]Item, error) {
	n := c.Node
	// Each input's items pair to their place on that input.
	ins := make([][]Item, len(c.Inputs))
	for h, items := range c.Inputs {
		ins[h] = make([]Item, len(items))
		for i, it := range items {
			ins[h][i] = Item{JSON: it.JSON, Binary: it.Binary, PairedItem: []Pair{{Item: i, Input: h}}}
		}
	}
	join := paramString(n, "join")
	if join == "" {
		join = "inner"
	}
	switch paramString(n, "mode") {
	case "", "append":
		out := []Item{}
		for _, items := range ins {
			out = append(out, items...)
		}
		return one(out), nil
	case "combineByPosition":
		longest, shortest := 0, -1
		for _, items := range ins {
			longest = max(longest, len(items))
			if shortest < 0 || len(items) < shortest {
				shortest = len(items)
			}
		}
		count := longest
		switch join {
		case "inner":
			count = shortest
		case "left":
			count = len(ins[0])
		}
		out := make([]Item, 0, count)
		for i := 0; i < count; i++ {
			var parts []Item
			for _, items := range ins {
				if i < len(items) {
					parts = append(parts, items[i])
				}
			}
			out = append(out, combine(parts...))
		}
		return one(out), nil
	case "combineByKey":
		f1, f2 := paramString(n, "field1"), paramString(n, "field2")
		if f2 == "" {
			f2 = f1
		}
		right := map[string][]int{}
		for i, it := range ins[1] {
			if v, ok := lookup(it.JSON, f2); ok {
				right[str(v)] = append(right[str(v)], i)
			}
		}
		used := make([]bool, len(ins[1]))
		out := []Item{}
		for _, it := range ins[0] {
			v, ok := lookup(it.JSON, f1)
			matches := right[str(v)]
			if !ok || len(matches) == 0 {
				if join != "inner" {
					out = append(out, combine(it))
				}
				continue
			}
			for _, j := range matches {
				used[j] = true
				out = append(out, combine(it, ins[1][j]))
			}
		}
		if join == "outer" {
			for j, it := range ins[1] {
				if !used[j] {
					out = append(out, Item{JSON: it.JSON, Binary: it.Binary, PairedItem: []Pair{{Item: j, Input: 1}}})
				}
			}
		}
		return one(out), nil
	case "allCombinations":
		out := make([]Item, 0, len(ins[0])*len(ins[1]))
		if len(ins[0])*len(ins[1]) > maxNodeItems {
			return nil, fmt.Errorf("%d combinations is more than %d items", len(ins[0])*len(ins[1]), maxNodeItems)
		}
		for _, a := range ins[0] {
			for _, b := range ins[1] {
				out = append(out, combine(a, b))
			}
		}
		return one(out), nil
	case "chooseInput":
		k := paramInt(n, "choose", 1) - 1
		if k < 0 || k >= len(ins) {
			return nil, errors.New("the chosen input does not exist")
		}
		return one(ins[k]), nil
	case "firstArrived":
		if c.Arrived < 0 || c.Arrived >= len(ins) {
			return one([]Item{}), nil
		}
		return one(ins[c.Arrived]), nil
	}
	return nil, fmt.Errorf("unknown merge mode %q", paramString(n, "mode"))
}

// ifNode sends each item to true or false.
type ifNode struct{}

func (ifNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.if", Version: 1, Title: "If", Group: "flow", Mode: "once", Icon: "split", Docs: "flow-nodes/if.md",
		Description: "Sends each item to the true or the false output, by conditions or an expression.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Test with", Type: "options", Options: []string{"conditions", "expression"}, Default: "conditions"},
			conditionsSpec("conditions", "Conditions", show("mode", "conditions")),
			{Name: "condition", Label: "Condition", Type: "expression", Required: true, Description: "An expression such as {{ $json.count > 0 }}.", ShowWhen: show("mode", "expression")},
		}}
}

// testMode is how an If or Filter tests items: conditions, or an
// expression (what nodes saved before conditions use).
func testMode(n *Node) string {
	switch m := paramString(n, "mode"); {
	case m != "":
		return m
	case n.Parameters["conditions"] == nil && n.Parameters["condition"] != nil:
		return "expression"
	}
	return "conditions"
}

func checkTest(n *Node, problem func(string, ...any)) {
	switch testMode(n) {
	case "expression":
		if !strings.Contains(paramString(n, "condition"), "{{") {
			problem("write the condition as an expression, such as {{ $json.ok }}")
		}
	case "conditions":
		checkConditions(n.Parameters["conditions"], problem)
	default:
		problem("test with conditions or an expression")
	}
}

// passes says whether input item i passes an If's or Filter's test.
func (c *NodeCall) passes(i int) (bool, error) {
	if testMode(c.Node) == "expression" {
		v, err := c.Eval(paramString(c.Node, "condition"), i)
		return truth(v), err
	}
	return c.itemConditions("conditions", i)
}

func (ifNode) Ports(*Node) ([]string, []string)            { return mainHandle, []string{"true", "false"} }
func (ifNode) Check(n *Node, problem func(string, ...any)) { checkTest(n, problem) }
func (ifNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	c.passLegacy()
	out := [][]Item{{}, {}}
	for i, it := range c.input0() {
		ok, err := c.passes(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		h := 1
		if ok {
			h = 0
		}
		out[h] = append(out[h], it)
	}
	return out, nil
}

// switchNode routes each item by rules, or to the output an expression
// names.
type switchNode struct{}

func (switchNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.switch", Version: 1, Title: "Switch", Group: "flow", Mode: "once", Icon: "signpost", Docs: "flow-nodes/switch.md",
		Description: "Routes each item to the output of the first rule it matches, or of every rule it matches, with a fallback; or to the output an expression gives.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Route by", Type: "options", Options: []string{"rules", "expression"}, Default: "rules"},
			{Name: "rules", Label: "Rules", Type: "list", Required: true, ShowWhen: show("mode", "rules"),
				Description: "Each rule has conditions (or a condition expression) and an optional output name.",
				Fields: []ParamSpec{
					{Name: "name", Label: "Output name", Type: "string"},
					{Name: "conditions", Label: "Conditions", Type: "conditions"},
				}},
			{Name: "matchAll", Label: "Send to every matching output", Type: "boolean", Default: false, ShowWhen: show("mode", "rules")},
			{Name: "fallback", Label: "Fallback output", Type: "boolean", Default: true, ShowWhen: show("mode", "rules"), Description: "Items that match no rule go to the fallback output."},
			{Name: "outputs", Label: "Outputs", Type: "number", Default: 2, ShowWhen: show("mode", "expression"), Description: "1 to 31."},
			{Name: "output", Label: "Output number", Type: "expression", ShowWhen: show("mode", "expression"), Description: "An expression giving the output for each item, from 0, such as {{ $json.priority }}."},
		}}
}

func switchExpression(n *Node) bool { return paramString(n, "mode") == "expression" }

func switchRules(n *Node) []map[string]any {
	list, _ := n.Parameters["rules"].([]any)
	out := []map[string]any{}
	for _, r := range list {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func switchFallback(n *Node) bool {
	f, ok := n.Parameters["fallback"].(bool)
	return f || !ok
}

func (switchNode) Ports(n *Node) ([]string, []string) {
	out := []string{}
	if switchExpression(n) {
		for i := range min(max(paramInt(n, "outputs", 2), 1), 31) {
			out = append(out, "out"+strconv.Itoa(i))
		}
		return mainHandle, out
	}
	for i := range switchRules(n) {
		out = append(out, "out"+strconv.Itoa(i))
	}
	if switchFallback(n) {
		out = append(out, "fallback")
	}
	return mainHandle, out
}

func (switchNode) Check(n *Node, problem func(string, ...any)) {
	switch paramString(n, "mode") {
	case "", "rules":
	case "expression":
		if k := paramInt(n, "outputs", 2); k < 1 || k > 31 {
			problem("give 1 to 31 outputs")
		}
		if !strings.Contains(paramString(n, "output"), "{{") {
			problem("write the output number as an expression, such as {{ $json.priority }}")
		}
		return
	default:
		problem("route by rules or an expression")
		return
	}
	rules := switchRules(n)
	if len(rules) == 0 || len(rules) > 31 {
		problem("give 1 to 31 rules")
	}
	for i, r := range rules {
		if r["conditions"] != nil {
			checkConditions(r["conditions"], func(f string, a ...any) { problem("rule %d: "+f, append([]any{i + 1}, a...)...) })
			continue
		}
		if !strings.Contains(str(r["condition"]), "{{") {
			problem("rule %d: give conditions or a condition expression", i+1)
		}
		checkParams(r["condition"], func(err error) { problem("rule %d: %v", i+1, err) })
	}
}

func (switchNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	c.passLegacy()
	_, outs := switchNode{}.Ports(c.Node)
	out := make([][]Item, len(outs))
	for h := range out {
		out[h] = []Item{}
	}
	if switchExpression(c.Node) {
		for i, it := range c.input0() {
			v, err := c.Eval(paramString(c.Node, "output"), i)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			k, ok := num(v)
			if !ok || k != float64(int(k)) || int(k) < 0 || int(k) >= len(out) {
				return nil, fmt.Errorf("item %d: the output is %s; give a whole number from 0 to %d", i, describe(v), len(out)-1)
			}
			out[int(k)] = append(out[int(k)], it)
		}
		return out, nil
	}
	rules := switchRules(c.Node)
	all, _ := c.Node.Parameters["matchAll"].(bool)
	for i, it := range c.input0() {
		var p map[string]any
		matched := false
		for k, r := range rules {
			var hit bool
			if r["conditions"] != nil {
				if p == nil {
					var err error
					if p, err = c.ParamsFor(i); err != nil {
						return nil, fmt.Errorf("item %d: %w", i, err)
					}
				}
				evaluated, _ := p["rules"].([]any)
				var row map[string]any
				if k < len(evaluated) {
					row, _ = evaluated[k].(map[string]any)
				}
				cs, err := parseConditions(row["conditions"])
				if err == nil {
					hit, err = cs.test()
				}
				if err != nil {
					return nil, fmt.Errorf("rule %d, item %d: %w", k+1, i, err)
				}
			} else {
				v, err := c.Eval(str(r["condition"]), i)
				if err != nil {
					return nil, fmt.Errorf("rule %d, item %d: %w", k+1, i, err)
				}
				hit = truth(v)
			}
			if hit {
				out[k] = append(out[k], it)
				matched = true
				if !all {
					break
				}
			}
		}
		if !matched && switchFallback(c.Node) {
			out[len(out)-1] = append(out[len(out)-1], it)
		}
	}
	return out, nil
}

// approvalNode waits for an Approval: the run ends its execution and
// resumes on another once someone responds.
type approvalNode struct{}

func (approvalNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.approval", Version: 1, Title: "Approval", Group: "flow", Mode: "once", Icon: "check", Docs: "flow-nodes/approval.md",
		Description: "Waits for someone to approve, up to 30 days; the response is on each item as approval.",
		Parameters: []ParamSpec{
			{Name: "title", Label: "Title", Type: "string"},
			{Name: "description", Label: "Description", Type: "markdown"},
			{Name: "form", Label: "Form", Type: "schema"},
			{Name: "timeout", Label: "Wait (seconds)", Type: "number", Default: 7 * 24 * 3600},
			{Name: "groups", Label: "Groups who may respond", Type: "list"},
			{Name: "requireAuth", Label: "Only signed-in members", Type: "boolean"},
			{Name: "disallowSelf", Label: "Not whoever started the run", Type: "boolean"},
			stepUpSpec,
		}}
}
func (approvalNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (approvalNode) Check(n *Node, problem func(string, ...any)) {
	if t := paramInt(n, "timeout", 0); t < 0 || t > maxApprovalWait {
		problem("wait for an approval at most 30 days")
	}
	if f, ok := n.Parameters["form"]; ok && f != nil {
		var s actions.Schema
		b, _ := json.Marshal(f)
		if json.Unmarshal(b, &s) != nil {
			problem("the form is not a schema")
		} else {
			if s.Type == "" {
				s.Type = "object"
			}
			if err := s.Validate(); err != nil {
				problem("form: %v", err)
			}
		}
	}
	if len(paramString(n, "description")) > 10000 {
		problem("an approval description is at most 10000 characters")
	}
}
func (approvalNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	return c.r.approve(ctx, c)
}

// --- Steps that run elsewhere ------------------------------------------

// actionNode runs an Action as a child execution.
type actionNode struct{}

func (actionNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.action", Version: 1, Title: "Run Action", Group: "wmi", Mode: "once", PerItem: true, ChildJob: true,
		Description: "Runs an Action of the workspace with inputs; what it returns becomes items.",
		Parameters: []ParamSpec{
			{Name: "action", Label: "Action", Type: "action", Required: true},
			{Name: "inputs", Label: "Inputs", Type: "inputs"},
		}}
}
func (actionNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (actionNode) Check(n *Node, problem func(string, ...any)) {
	if strings.TrimSpace(paramString(n, "action")) == "" {
		problem("choose the Action to run")
	}
	checkInputs(n, problem)
}
func (actionNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	return c.r.childStep(ctx, c)
}

func checkInputs(n *Node, problem func(string, ...any)) {
	if v, ok := n.Parameters["inputs"]; ok && v != nil {
		in, isMap := v.(map[string]any)
		if !isMap {
			problem("inputs are a set of named values")
			return
		}
		for name := range in {
			if !inputName.MatchString(name) {
				problem("invalid input name %q", name)
			}
		}
	}
}

// codeNode runs a script: JavaScript inside Core (jscode.go), or any
// Action runtime's language in the sandbox.
type codeNode struct{}

const defaultScript = `// $input.all() are the input items; return the items to output.
return $input.all().map(item => ({json: {...item.json, checked: true}}));`

func (codeNode) Spec() NodeSpec {
	runtime := show("mode", "runtime")
	js := show("mode", "javascript")
	return NodeSpec{Type: "core.code", Version: 1, Title: "Code", Group: "data", Mode: "once", PerItem: true, ChildJob: true, Icon: "code", Docs: "flow-nodes/code.md",
		Description: "Runs JavaScript inside Core, or a script in any Action runtime in the sandbox; what it returns becomes items.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Run in", Type: "options", Options: codeModes, Default: "javascript",
				Description: "JavaScript runs inside Core in moments; an Action runtime runs any language as an execution of its own."},
			{Name: "run", Label: "Run the script", Type: "options", Options: []string{"all", "each"}, Default: "all", ShowWhen: js,
				Description: "Once for all items, or once for each item ($json is the item)."},
			{Name: "language", Label: "Language", Type: "options", Options: Languages(), ShowWhen: runtime},
			{Name: "runtime", Label: "Runtime", Type: "string", ShowWhen: runtime, Description: "An Action runtime the language does not name."},
			{Name: "code", Label: "Code", Type: "code", Required: true, Default: defaultScript},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultCodeTimeout, ShowWhen: js, Description: "Up to 60."},
			{Name: "sandbox", Label: "Sandbox Template", Type: "sandboxTemplate", Default: "", ShowWhen: runtime,
				Description: "A template from the Agent Library: the image, limits, network and server the script gets."},
			{Name: "settings", Label: "Runtime settings", Type: "object", ShowWhen: runtime},
			{Name: "inputs", Label: "Inputs", Type: "inputs", ShowWhen: runtime},
		}}
}
func (codeNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (t codeNode) Check(n *Node, problem func(string, ...any)) {
	switch codeMode(n) {
	case "javascript":
		t.checkJS(n, problem)
		return
	case "runtime":
	default:
		problem("run the script as javascript or in a runtime")
		return
	}
	if _, err := runtimeOf(codeModule(n)); err != nil {
		problem("%v", err)
	}
	if strings.TrimSpace(paramString(n, "code")) == "" {
		problem("write the script")
	}
	if strings.Contains(paramString(n, "sandbox"), "{{") {
		problem("the sandbox template is chosen, not an expression")
	}
	if s, ok := n.Parameters["settings"]; ok && s != nil {
		if _, err := codeSettings(n); err != nil {
			problem("runtime settings: %v", err)
		}
	}
	checkInputs(n, problem)
}
func (codeNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	if codeMode(c.Node) == "javascript" {
		return c.runJS(ctx)
	}
	return c.r.childStep(ctx, c)
}

// codeModule is a code node as the OpenFlow step it matches.
func codeModule(n *Node) ModuleValue {
	return ModuleValue{Type: "rawscript", Language: paramString(n, "language"), Runtime: paramString(n, "runtime"), Content: paramString(n, "code")}
}

func codeSettings(n *Node) (actions.Settings, error) {
	var s actions.Settings
	if v, ok := n.Parameters["settings"]; ok && v != nil {
		b, _ := json.Marshal(v)
		if err := json.Unmarshal(b, &s); err != nil {
			return s, err
		}
	}
	if t := paramString(n, "sandbox"); t != "" {
		s.Template = t
	}
	return s, nil
}

// subflowNode runs another Flow, of either kind, inside this run.
type subflowNode struct{}

func (subflowNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.subflow", Version: 1, Title: "Run Flow", Group: "flow", Mode: "once", PerItem: true, Icon: "workflow", Docs: "flow-nodes/run-flow.md",
		Description: "Runs another Flow of the workspace with inputs, or with all the items; its result becomes items.",
		Parameters: []ParamSpec{
			{Name: "flow", Label: "Flow", Type: "flow", Required: true},
			{Name: "source", Label: "Send", Type: "options", Options: []string{"inputs", "items"}, Default: "inputs",
				Description: "The inputs below, or all the input items at once as the input items (a list of their JSON)."},
			{Name: "inputs", Label: "Inputs", Type: "inputs"},
			{Name: "wait", Label: "Wait for it to finish", Type: "boolean", Default: true,
				Description: "Off starts the Flow as a run of its own and carries on at once with {flowRunId}."},
		}}
}
func (subflowNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (subflowNode) Check(n *Node, problem func(string, ...any)) {
	if strings.TrimSpace(paramString(n, "flow")) == "" {
		problem("choose the Flow to run")
	}
	checkOption(n, "source", []string{"inputs", "items"}, problem)
	checkInputs(n, problem)
}
func (subflowNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	return c.r.subflow(ctx, c)
}

// pluginNode runs a plugin's Flow step.
type pluginNode struct{}

func (pluginNode) Spec() NodeSpec {
	return NodeSpec{Type: "plugin.step", Version: 1, Title: "Plugin Step", Group: "plugin", Mode: "once", PerItem: true,
		Description: "Runs a plugin's Flow step, as whoever started the run.",
		Parameters: []ParamSpec{
			{Name: "step", Label: "Step", Type: "string", Required: true, Description: "plugin:<plugin>:<step>"},
			{Name: "connection", Label: "Connection", Type: "string"},
			{Name: "inputs", Label: "Inputs", Type: "inputs"},
		}}
}
func (pluginNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (pluginNode) Check(n *Node, problem func(string, ...any)) {
	if p := paramString(n, "step"); !strings.HasPrefix(p, "plugin:") || strings.Count(p, ":") != 2 {
		problem("choose the plugin step to run")
	}
	if len(paramString(n, "connection")) > 80 {
		problem("a connection name is up to 80 characters")
	}
	checkInputs(n, problem)
}
func (pluginNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	return c.r.pluginStep(ctx, c)
}

// EvalWith evaluates a template for input item i with extra variables,
// such as $response.
func (c *NodeCall) EvalWith(template string, i int, extra map[string]any) (any, error) {
	s := c.scope(i)
	if len(s.Extra) > 0 {
		merged := maps.Clone(s.Extra)
		maps.Copy(merged, extra)
		extra = merged
	}
	s.Extra = extra
	return graphExpressions.Eval(template, s)
}
