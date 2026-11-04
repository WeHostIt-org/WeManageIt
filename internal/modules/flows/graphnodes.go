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
	"time"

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
}

// ParamSpec is one of a node type's parameters.
type ParamSpec struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Description string   `json:"description,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Default     any      `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// nodeTypes are the registered node types, by type.
var nodeTypes = map[string]NodeType{}

func registerNode(t NodeType) { nodeTypes[t.Spec().Type] = t }

// NodeTypes lists the node types, for the Builder.
func NodeTypes() []NodeSpec {
	out := make([]NodeSpec, 0, len(nodeTypes))
	for _, t := range nodeTypes {
		out = append(out, t.Spec())
	}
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
}

// scope is the expression scope for the node's ith input item.
func (c *NodeCall) scope(i int) *ExprScope {
	var item Item
	if len(c.Inputs) > 0 && i < len(c.Inputs[0]) {
		item = c.Inputs[0][i]
	}
	return c.r.exprScope(c.Node, item, c.Index+i, c.All)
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

// Eval evaluates one template for input item i.
func (c *NodeCall) Eval(template string, i int) (any, error) {
	return graphExpressions.Eval(template, c.scope(i))
}

// Credential resolves the node's credential for a slot; its values are
// masked in the run.
func (c *NodeCall) Credential(ctx context.Context, slot string) (Credential, error) {
	return c.r.credential(ctx, c.Node, slot)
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
	return NodeSpec{Type: "trigger.manual", Version: 1, Title: "Start", Group: "trigger", Trigger: true, Mode: "once",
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
	return NodeSpec{Type: "trigger.error", Version: 1, Title: "On Failure", Group: "trigger", Trigger: true, Mode: "once",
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
	return NodeSpec{Type: "core.noop", Version: 1, Title: "No Operation", Group: "flow", Mode: "once",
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
	return NodeSpec{Type: "core.merge", Version: 1, Title: "Merge", Group: "flow", Mode: "once",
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
	return NodeSpec{Type: "core.if", Version: 1, Title: "If", Group: "flow", Mode: "once",
		Description: "Sends each item to the true or the false output, by a condition.",
		Parameters:  []ParamSpec{{Name: "condition", Label: "Condition", Type: "expression", Required: true, Description: "An expression such as {{ $json.count > 0 }}."}}}
}
func (ifNode) Ports(*Node) ([]string, []string) { return mainHandle, []string{"true", "false"} }
func (ifNode) Check(n *Node, problem func(string, ...any)) {
	if !strings.Contains(paramString(n, "condition"), "{{") {
		problem("write the condition as an expression, such as {{ $json.ok }}")
	}
}
func (ifNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	c.passLegacy()
	out := [][]Item{{}, {}}
	for i, it := range c.input0() {
		v, err := c.Eval(paramString(c.Node, "condition"), i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		h := 1
		if truth(v) {
			h = 0
		}
		out[h] = append(out[h], it)
	}
	return out, nil
}

// switchNode routes each item by rules.
type switchNode struct{}

func (switchNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.switch", Version: 1, Title: "Switch", Group: "flow", Mode: "once",
		Description: "Routes each item to the output of the first rule it matches, or of every rule it matches, with a fallback.",
		Parameters: []ParamSpec{
			{Name: "rules", Label: "Rules", Type: "list", Required: true, Description: "Each rule has a condition expression and an optional name."},
			{Name: "matchAll", Label: "Send to every matching output", Type: "boolean", Default: false},
			{Name: "fallback", Label: "Fallback output", Type: "boolean", Default: true, Description: "Items that match no rule go to the fallback output."},
		}}
}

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
	for i := range switchRules(n) {
		out = append(out, "out"+strconv.Itoa(i))
	}
	if switchFallback(n) {
		out = append(out, "fallback")
	}
	return mainHandle, out
}

func (switchNode) Check(n *Node, problem func(string, ...any)) {
	rules := switchRules(n)
	if len(rules) == 0 || len(rules) > 31 {
		problem("give 1 to 31 rules")
	}
	for i, r := range rules {
		if !strings.Contains(str(r["condition"]), "{{") {
			problem("rule %d: write the condition as an expression", i+1)
		}
		checkParams(r["condition"], func(err error) { problem("rule %d: %v", i+1, err) })
	}
}

func (switchNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	c.passLegacy()
	rules := switchRules(c.Node)
	all, _ := c.Node.Parameters["matchAll"].(bool)
	_, outs := switchNode{}.Ports(c.Node)
	out := make([][]Item, len(outs))
	for h := range out {
		out[h] = []Item{}
	}
	for i, it := range c.input0() {
		matched := false
		for k, r := range rules {
			v, err := c.Eval(str(r["condition"]), i)
			if err != nil {
				return nil, fmt.Errorf("rule %d, item %d: %w", k+1, i, err)
			}
			if truth(v) {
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

// --- Data -------------------------------------------------------------

// splitOutNode turns a list into items.
type splitOutNode struct{}

func (splitOutNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.splitOut", Version: 1, Title: "Split Out", Group: "data", Mode: "once",
		Description: "Turns a list into one item per entry: objects as they are, other values as {value}.",
		Parameters: []ParamSpec{
			{Name: "list", Label: "List", Type: "expression", Required: true, Description: "An expression for the list, such as {{ $json.users }}."},
			{Name: "withIndex", Label: "Include the index", Type: "boolean", Description: "Every item is {value, index}."},
		}}
}
func (splitOutNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (splitOutNode) Check(n *Node, problem func(string, ...any)) {
	if paramString(n, "list") == "" {
		problem("give the list to split out")
	}
}
func (splitOutNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	withIndex, _ := c.Node.Parameters["withIndex"].(bool)
	inputs := c.input0()
	if len(inputs) == 0 {
		inputs = []Item{{JSON: map[string]any{}}}
	}
	out := []Item{}
	for i := range inputs {
		v, err := c.Eval(paramString(c.Node, "list"), i)
		if err != nil {
			return nil, err
		}
		list, ok := v.([]any)
		if !ok {
			if v != nil {
				return nil, fmt.Errorf("the list is %T, not a list", v)
			}
			list = []any{}
		}
		for k, e := range list {
			it := Item{PairedItem: []Pair{{Item: i}}}
			obj, isObj := e.(map[string]any)
			switch {
			case withIndex:
				it.JSON = map[string]any{"value": e, "index": k}
			case isObj:
				it.JSON = obj
			default:
				it.JSON = map[string]any{"value": e}
			}
			out = append(out, it)
		}
	}
	return one(out), nil
}

// aggregateNode gathers items into one.
type aggregateNode struct{}

func (aggregateNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.aggregate", Version: 1, Title: "Aggregate", Group: "data", Mode: "once",
		Description: "Gathers every item's JSON into one item, as a list under a field.",
		Parameters:  []ParamSpec{{Name: "field", Label: "Field", Type: "string", Default: "items"}}}
}
func (aggregateNode) Ports(*Node) ([]string, []string)  { return mainHandle, mainHandle }
func (aggregateNode) Check(*Node, func(string, ...any)) {}
func (aggregateNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	field := paramString(c.Node, "field")
	if field == "" {
		field = "items"
	}
	in := c.input0()
	pairs := make([]Pair, len(in))
	for i := range in {
		pairs[i] = Pair{Item: i}
	}
	// A converted loop's result: every iteration's.
	if paramString(c.Node, "legacyResult") == "list" {
		c.legacy(c.r.legacyList(c.Node, in))
	}
	return one([]Item{{JSON: map[string]any{field: jsonOf(in)}, PairedItem: pairs}}), nil
}

// waitNode waits, then passes its items on.
type waitNode struct{}

func (waitNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.wait", Version: 1, Title: "Wait", Group: "flow", Mode: "once",
		Description: "Waits up to 6 hours, then passes its items on.",
		Parameters:  []ParamSpec{{Name: "seconds", Label: "Seconds", Type: "number", Required: true}}}
}
func (waitNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (waitNode) Check(n *Node, problem func(string, ...any)) {
	if v, ok := n.Parameters["seconds"].(float64); ok && (v < 0 || v > maxSleep) {
		problem("wait 0 to %d seconds", maxSleep)
	}
}
func (waitNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	seconds, _ := num(p["seconds"])
	seconds = min(max(seconds, 0), maxSleep)
	if seconds > 0 {
		c.Logf("waiting %g seconds.", seconds)
		c.r.note(c.Path, fmt.Sprintf("waited %gs", seconds))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(seconds * float64(time.Second))):
		}
	}
	c.passLegacy()
	return one(c.input0()), nil
}

// approvalNode waits for an Approval: the run ends its execution and
// resumes on another once someone responds.
type approvalNode struct{}

func (approvalNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.approval", Version: 1, Title: "Approval", Group: "flow", Mode: "once",
		Description: "Waits for someone to approve, up to 30 days; the response is on each item as approval.",
		Parameters: []ParamSpec{
			{Name: "title", Label: "Title", Type: "string"},
			{Name: "description", Label: "Description", Type: "markdown"},
			{Name: "form", Label: "Form", Type: "schema"},
			{Name: "timeout", Label: "Wait (seconds)", Type: "number", Default: 7 * 24 * 3600},
			{Name: "groups", Label: "Groups who may respond", Type: "list"},
			{Name: "requireAuth", Label: "Only signed-in members", Type: "boolean"},
			{Name: "disallowSelf", Label: "Not whoever started the run", Type: "boolean"},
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

// codeNode runs an inline script in any Action runtime, sandboxed.
type codeNode struct{}

func (codeNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.code", Version: 1, Title: "Code", Group: "data", Mode: "once", PerItem: true, ChildJob: true,
		Description: "Runs a script in any Action runtime, in the sandbox; what it returns becomes items.",
		Parameters: []ParamSpec{
			{Name: "language", Label: "Language", Type: "options", Options: Languages(), Required: true},
			{Name: "runtime", Label: "Runtime", Type: "string", Description: "An Action runtime the language does not name."},
			{Name: "code", Label: "Code", Type: "code", Required: true},
			{Name: "settings", Label: "Runtime settings", Type: "object"},
			{Name: "inputs", Label: "Inputs", Type: "inputs"},
		}}
}
func (codeNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (codeNode) Check(n *Node, problem func(string, ...any)) {
	if _, err := runtimeOf(codeModule(n)); err != nil {
		problem("%v", err)
	}
	if strings.TrimSpace(paramString(n, "code")) == "" {
		problem("write the script")
	}
	if s, ok := n.Parameters["settings"]; ok && s != nil {
		if _, err := codeSettings(n); err != nil {
			problem("runtime settings: %v", err)
		}
	}
	checkInputs(n, problem)
}
func (codeNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) { return c.r.childStep(ctx, c) }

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
	return s, nil
}

// subflowNode runs another Flow, of either kind, inside this run.
type subflowNode struct{}

func (subflowNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.subflow", Version: 1, Title: "Run Flow", Group: "flow", Mode: "once", PerItem: true,
		Description: "Runs another Flow of the workspace with inputs; its result becomes items.",
		Parameters: []ParamSpec{
			{Name: "flow", Label: "Flow", Type: "flow", Required: true},
			{Name: "inputs", Label: "Inputs", Type: "inputs"},
		}}
}
func (subflowNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (subflowNode) Check(n *Node, problem func(string, ...any)) {
	if strings.TrimSpace(paramString(n, "flow")) == "" {
		problem("choose the Flow to run")
	}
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
