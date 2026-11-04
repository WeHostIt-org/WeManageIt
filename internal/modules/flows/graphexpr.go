package flows

import (
	"encoding/json"
	"errors"
	"strings"
)

// Expressions evaluate the {{ }} templates in graph nodes' parameters.
// Expressions v2 (MR 2) replaces the default with Luxon, $vars,
// autocomplete and its own limits.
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
	// NodeNames are the names Nodes knows.
	NodeNames []string
	Flow      map[string]any
	Execution map[string]any
	// Legacy returns OpenFlow's variables (legacyNames), for converted
	// Flows.
	Legacy func(name string) any
}

// legacyNames are the OpenFlow variables converted Flows' expressions use;
// $iter is a converted loop's iteration ({value, index}), error a failure
// handler's failure ({message, step}).
var legacyNames = []string{"flow_input", "results", "previous_result", "resume", "$iter", "error"}

// graphExpressions is the evaluator graph runs use.
var graphExpressions Expressions = templates{}

// templates is the default evaluator: {{ JavaScript }} on goja, with the
// OpenFlow expressions' limits. A template that is one {{ }} gives the
// value with its type; text with several interpolates them.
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

// program wraps an expression with the helpers the scope gives.
func program(expr string) string {
	var b strings.Builder
	b.WriteString("(function () {\n")
	if strings.Contains(expr, "$input") {
		b.WriteString(`var $input = {all: function () { return __input; }, first: function () { return __input[0]; }, last: function () { return __input[__input.length - 1]; }, item: __item};` + "\n")
	}
	if strings.Contains(expr, "$node") {
		b.WriteString(`var $node = {}; Object.keys(__nodes).forEach(function (k) { var items = __nodes[k]; $node[k] = {json: items.length ? items[0].json : {}, item: items.length ? items[0] : undefined, all: function () { return items; }, first: function () { return items[0]; }}; });` + "\n")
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
		v, err := evaluate(program(p), s.vars(p))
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
	if strings.Contains(expr, "$node") && s.Nodes != nil {
		nodes := map[string]any{}
		for _, name := range s.NodeNames {
			if strings.Contains(expr, name) {
				if items, ok := s.Nodes(name); ok {
					nodes[name] = items
				}
			}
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
