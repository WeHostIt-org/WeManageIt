package flows

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dop251/goja"
)

// Expressions are JavaScript, evaluated with goja inside Core: no network,
// files or timers, at most a second each. They see:
//
//	flow_input       the flow's inputs (in loops, flow_input.iter.value and .index)
//	results          completed steps' results by step ID
//	previous_result  the previous step's result
//	result           the step's own result (stop conditions)
//	error            the failure, in the failure handler
const exprTimeout = time.Second

func compile(expr string) error {
	if len(expr) > 10000 {
		return errors.New("keep expressions under 10,000 characters")
	}
	if _, err := goja.Compile("expr", wrap(expr), true); err != nil {
		msg := err.Error()
		if i := strings.Index(msg, "\n"); i > 0 {
			msg = msg[:i]
		}
		return fmt.Errorf("invalid expression: %s", msg)
	}
	return nil
}

// wrap makes an expression a program whose value is the expression's.
func wrap(expr string) string {
	return "(" + expr + "\n)"
}

// evaluate runs an expression with the given variables, which cross into
// JavaScript as JSON so scripts see plain objects and arrays.
func evaluate(expr string, vars map[string]any) (any, error) {
	vm := goja.New()
	for name, value := range vars {
		b, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("%s cannot be passed to an expression: %w", name, err)
		}
		if err = vm.Set("__"+name, string(b)); err != nil {
			return nil, err
		}
		if _, err = vm.RunString("var " + name + " = JSON.parse(__" + name + "); delete globalThis.__" + name + ";"); err != nil {
			return nil, err
		}
	}
	timer := time.AfterFunc(exprTimeout, func() { vm.Interrupt("the expression took over a second") })
	defer timer.Stop()
	v, err := vm.RunString(wrap(expr))
	if err != nil {
		var interrupted *goja.InterruptedError
		if errors.As(err, &interrupted) {
			return nil, fmt.Errorf("expression %q took over a second", short(expr))
		}
		msg := err.Error()
		if i := strings.Index(msg, " at "); i > 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("expression %q: %s", short(expr), msg)
	}
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil, nil
	}
	// Back to plain JSON values.
	raw, err := json.Marshal(v.Export())
	if err != nil {
		return nil, fmt.Errorf("expression %q returned something that is not JSON", short(expr))
	}
	var out any
	err = json.Unmarshal(raw, &out)
	return out, err
}

func truthy(expr string, vars map[string]any) (bool, error) {
	v, err := evaluate("!!("+expr+")", vars)
	if err != nil {
		return false, err
	}
	b, _ := v.(bool)
	return b, nil
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 60 {
		return s[:57] + "…"
	}
	return s
}
