package flows

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Expressions evaluate the {{ }} templates in graph nodes' parameters.
type Expressions interface {
	Check(template string) error
	Eval(template string, scope *ExprScope) (any, error)
}

// ExprScope is what an expression sees.
type ExprScope struct {
	// Item is the current item; Index its position on the first input.
	Item  Item
	Index int
	// Input are the first input's items.
	Input []Item
	// Nodes returns a finished node's first output, by name.
	Nodes func(name string) ([]Item, bool)
	// Paired returns the item of a finished node that the current item
	// came from, following pairedItem back.
	Paired func(name string) (Item, bool)
	// NodeNames are the names Nodes knows.
	NodeNames []string
	Flow      map[string]any
	Execution map[string]any
	// Vars returns the non-secret Shared Values the Flow may read ($vars).
	Vars func() map[string]any
	// Zone is DateTime's default time zone; empty is UTC.
	Zone string
	// Budget is the run's expression time; nil is unlimited.
	Budget *ExprBudget
	// Legacy returns OpenFlow's variables (legacyNames), for converted
	// Flows.
	Legacy func(name string) any
	// Extra are variables a node adds for its own expressions, such as
	// HTTP Request's $response; each is bound when an expression names it.
	Extra map[string]any
}

// legacyNames are the OpenFlow variables converted Flows' expressions use;
// $iter is a converted loop's iteration ({value, index}), error a failure
// handler's failure ({message, step}).
var legacyNames = []string{"flow_input", "results", "previous_result", "resume", "$iter", "error"}

// graphExpressions is the evaluator graph runs use.
var graphExpressions Expressions = templates{}

// templates is the graph evaluator: {{ JavaScript }} on goja, with the
// helpers in program and the limits in expr.go. A template that is one
// {{ }} gives the value with its type; text with several interpolates them.
type templates struct{}

// segments splits a template into text and expressions.
func segments(t string) (parts []string, exprs []bool, err error) {
	for {
		at := strings.Index(t, "{{")
		if at < 0 {
			if t != "" {
				parts, exprs = append(parts, t), append(exprs, false)
			}
			return parts, exprs, nil
		}
		end := strings.Index(t[at+2:], "}}")
		if end < 0 {
			return nil, nil, errors.New("an expression opened with {{ is not closed with }}")
		}
		if at > 0 {
			parts, exprs = append(parts, t[:at]), append(exprs, false)
		}
		parts, exprs = append(parts, strings.TrimSpace(t[at+2:at+2+end])), append(exprs, true)
		t = t[at+2+end+2:]
	}
}

// Helpers defined in JavaScript, each added only when an expression names
// it.
const (
	inputHelper = `var $input = {all: function () { return __input; }, first: function () { return __input[0]; }, last: function () { return __input[__input.length - 1]; }, item: __item};`
	// nodeHelper builds $node and $() from __nodes: name → {ran, items,
	// paired}. A node's item and json are the item the current one came
	// from, or its first item when there is no pairing to follow.
	nodeHelper = `var $node = (function () {
	var t = {};
	Object.keys(__nodes).forEach(function (k) {
		var n = __nodes[k], items = n.items || [];
		if (!n.ran) {
			var notYet = function () { throw new ReferenceError("node " + JSON.stringify(k) + " has not run yet in this run"); };
			t[k] = Object.defineProperties({isExecuted: false, all: function () { return []; }, first: function () {}, last: function () {}},
				{json: {get: notYet}, item: {get: notYet}});
			return;
		}
		var item = n.paired || items[0];
		t[k] = {isExecuted: true, item: item, json: item ? item.json : {},
			all: function () { return items; }, first: function () { return items[0]; }, last: function () { return items[items.length - 1]; }};
	});
	return new Proxy(t, {get: function (o, k) {
		if (typeof k !== "string" || k in o) return o[k];
		throw new ReferenceError("no node called " + JSON.stringify(k) + " comes before this one");
	}});
})();
var $ = function (name) { return $node[name]; };`
	secretsHelper = `var $secrets = new Proxy({}, {get: function () { throw new ReferenceError("secrets are never readable from expressions; give the node a credential instead"); }});`
	ifEmptyHelper = `function $ifEmpty(v, fallback) {
	if (v === undefined || v === null || v === "") return fallback;
	if (typeof v === "object" && (Array.isArray(v) ? v.length === 0 : Object.keys(v).length === 0)) return fallback;
	return v;
}`
)

var (
	secretsUse = regexp.MustCompile(`\$secrets\b`)
	// computedNode names a node by something other than a literal, so
	// every node's output is passed.
	computedNode = regexp.MustCompile("\\$node\\s*\\[\\s*[^\"'`\\s]|\\$\\(\\s*[^\"'`\\s)]")
	datesUse     = regexp.MustCompile(`\bDateTime\b|\bDuration\b|\$now\b|\$today\b`)
)

func usesNodes(expr string) bool {
	return strings.Contains(expr, "$node") || strings.Contains(expr, "$(")
}

// program wraps an expression with the helpers it names.
func program(expr string) string {
	var b strings.Builder
	b.WriteString("(function () {\n")
	if strings.Contains(expr, "$input") {
		b.WriteString(inputHelper + "\n")
	}
	if usesNodes(expr) {
		b.WriteString(nodeHelper + "\n")
	}
	if secretsUse.MatchString(expr) {
		b.WriteString(secretsHelper + "\n")
	}
	if strings.Contains(expr, "$ifEmpty") {
		b.WriteString(ifEmptyHelper + "\n")
	}
	b.WriteString("return (")
	b.WriteString(expr)
	b.WriteString("\n);\n})()")
	return b.String()
}

func (templates) Check(t string) error {
	if len(t) > 10000 {
		return errors.New("keep expressions under 10,000 characters")
	}
	parts, exprs, err := segments(t)
	if err != nil {
		return err
	}
	for i, p := range parts {
		if !exprs[i] {
			continue
		}
		if p == "" {
			return errors.New("write an expression between {{ and }}")
		}
		if secretsUse.MatchString(p) {
			return errors.New("secrets are never readable from expressions; give the node a credential instead")
		}
		if err := compile(program(p)); err != nil {
			return err
		}
	}
	return nil
}

func (templates) Eval(t string, s *ExprScope) (any, error) {
	parts, exprs, err := segments(t)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return t, nil
	}
	one := len(parts) == 1 && exprs[0]
	var b strings.Builder
	for i, p := range parts {
		if !exprs[i] {
			b.WriteString(p)
			continue
		}
		env := exprEnv{dates: datesUse.MatchString(p), zone: s.Zone, stringify: true, budget: s.Budget, show: p}
		v, err := evaluateIn(program(p), s.vars(p), env)
		if err != nil {
			return nil, err
		}
		if one {
			return v, nil
		}
		switch x := v.(type) {
		case nil:
		case string:
			b.WriteString(x)
		default:
			raw, _ := json.Marshal(x)
			b.WriteString(string(raw))
		}
	}
	return b.String(), nil
}

// vars are the variables an expression uses; ones it does not name are
// left out, since each crosses into JavaScript as JSON.
func (s *ExprScope) vars(expr string) map[string]any {
	vars := map[string]any{"$json": s.Item.JSON}
	if strings.Contains(expr, "$input") {
		vars["__input"] = s.Input
		vars["__item"] = s.Item
	}
	if usesNodes(expr) {
		all := computedNode.MatchString(expr)
		nodes := map[string]any{}
		for _, name := range s.NodeNames {
			if !all && !strings.Contains(expr, name) {
				continue
			}
			n := map[string]any{"ran": false}
			if s.Nodes != nil {
				if items, ok := s.Nodes(name); ok {
					n["ran"], n["items"] = true, items
				}
			}
			if s.Paired != nil {
				if it, ok := s.Paired(name); ok {
					n["ran"], n["paired"] = true, it
				}
			}
			nodes[name] = n
		}
		vars["__nodes"] = nodes
	}
	if strings.Contains(expr, "$binary") {
		vars["$binary"] = s.Item.Binary
	}
	if strings.Contains(expr, "$itemIndex") {
		vars["$itemIndex"] = s.Index
	}
	if strings.Contains(expr, "$flow") {
		vars["$flow"] = s.Flow
	}
	if strings.Contains(expr, "$execution") {
		vars["$execution"] = s.Execution
	}
	if strings.Contains(expr, "$vars") {
		values := map[string]any{}
		if s.Vars != nil {
			values = s.Vars()
		}
		vars["$vars"] = values
	}
	for k, v := range s.Extra {
		if strings.Contains(expr, k) {
			vars[k] = v
		}
	}
	if s.Legacy != nil {
		for _, k := range legacyNames {
			if strings.Contains(expr, k) {
				vars[k] = s.Legacy(k)
			}
		}
	}
	return vars
}

// evalParams evaluates every expression in a node's parameters.
func evalParams(v any, s *ExprScope) (any, error) {
	switch x := v.(type) {
	case string:
		if !strings.Contains(x, "{{") {
			return x, nil
		}
		return graphExpressions.Eval(x, s)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			r, err := evalParams(e, s)
			if err != nil {
				return nil, errors.New(k + ": " + err.Error())
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			r, err := evalParams(e, s)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return v, nil
}
