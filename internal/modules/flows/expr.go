package flows

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlclark/regexp2/v2"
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

const (
	// exprMaxString is the longest string the builtins that build one from
	// a short call (repeat, padStart, padEnd, concat, join) may make.
	exprMaxString = 1 << 20
	// exprMaxStuck is how many abandoned evaluations (still running past
	// their deadline, in native code the interrupt cannot stop) may pile up
	// before new ones are refused.
	exprMaxStuck = 4
	// exprGrace is how long an interrupted evaluation gets to stop before it
	// is abandoned.
	exprGrace = 100 * time.Millisecond
)

// exprStuck counts abandoned evaluations that are still running.
var exprStuck atomic.Int32

func init() {
	// goja runs regular expressions RE2 cannot with regexp2, which
	// backtracks and does not see interrupts: bound each match instead.
	if regexp2.DefaultMatchTimeout > exprTimeout {
		regexp2.DefaultMatchTimeout = exprTimeout
	}
}

// exprStringLimit replaces the builtins that build a long string from a
// short call, in native code the interrupt cannot stop, with versions that
// refuse results over max characters.
const exprStringLimit = `(function (max, primLen) {
	var repeat = String.prototype.repeat, padStart = String.prototype.padStart,
		padEnd = String.prototype.padEnd, concat = String.prototype.concat,
		join = Array.prototype.join, seen = [];
	function tooLong(what) { throw new RangeError(what + " would make a string longer than " + max + " characters"); }
	function def(proto, name, fn) {
		Object.defineProperty(proto, name, {value: fn, writable: true, configurable: true, enumerable: false});
	}
	def(String.prototype, "repeat", function (n) {
		var s = String(this);
		if (s.length * Number(n) > max) tooLong("repeat");
		return repeat.call(s, n);
	});
	def(String.prototype, "padStart", function (n, fill) {
		if (Number(n) > max) tooLong("padStart");
		return padStart.call(this, n, fill);
	});
	def(String.prototype, "padEnd", function (n, fill) {
		if (Number(n) > max) tooLong("padEnd");
		return padEnd.call(this, n, fill);
	});
	def(String.prototype, "concat", function () {
		var s = String(this), len = s.length, parts = [];
		for (var i = 0; i < arguments.length; i++) {
			parts.push(String(arguments[i]));
			len += parts[i].length;
			if (len > max) tooLong("concat");
		}
		return concat.apply(s, parts);
	});
	def(Array.prototype, "join", function (sep) {
		var o = Object(this), n = Number(o.length);
		n = n > 0 ? Math.floor(n) : 0;
		sep = sep === undefined ? "," : String(sep);
		if (n > max || (n > 1 && (n - 1) * sep.length > max)) tooLong("join");
		if (seen.indexOf(o) >= 0) return "";
		var total = primLen(o, n);
		if (total >= 0) {
			if (total + (n > 1 ? (n - 1) * sep.length : 0) > max) tooLong("join");
			return join.call(o, sep);
		}
		seen.push(o);
		try {
			var parts = [], len = 0;
			for (var i = 0; i < n; i++) {
				var v = o[i], s = v === undefined || v === null ? "" : String(v);
				len += s.length + (i > 0 ? sep.length : 0);
				if (len > max) tooLong("join");
				parts.push(s);
			}
			return join.call(parts, sep);
		} finally {
			seen.pop();
		}
	});
})`

// exprPrimLen is exprStringLimit's primLen(o, n): at least the length the
// first n items of o make as strings, or -1 when one is an object (whose
// string the slow path works out). It runs natively, so join's check costs
// little on large arrays.
func exprPrimLen(vm *goja.Runtime) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		o := call.Argument(0).ToObject(vm)
		n := call.Argument(1).ToInteger()
		var total int64
		for i := int64(0); i < n; i++ {
			v := o.Get(strconv.FormatInt(i, 10))
			if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
				continue
			}
			if _, isObj := v.(*goja.Object); isObj {
				return vm.ToValue(-1)
			}
			// UTF-8 bytes, never fewer than UTF-16 units.
			total += int64(len(v.String()))
		}
		return vm.ToValue(total)
	}
}

var exprLimitProg = sync.OnceValues(func() (*goja.Program, error) {
	return goja.Compile("limit.js", exprStringLimit, false)
})

type exprOut struct {
	raw []byte
	err error
}

// evaluate runs an expression with the given variables, which cross into
// JavaScript as JSON so scripts see plain objects and arrays. It runs on
// its own goroutine so the deadline returns even when the expression is
// stuck in native code; it is then interrupted and left to finish.
func evaluate(expr string, vars map[string]any) (any, error) {
	if exprStuck.Load() >= exprMaxStuck {
		return nil, fmt.Errorf("expression %q not run: too many earlier expressions are still running", short(expr))
	}
	limit, err := exprLimitProg()
	if err != nil {
		return nil, err
	}
	vm := goja.New()
	done := make(chan exprOut, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- exprOut{err: fmt.Errorf("failed: %v", p)}
			}
		}()
		raw, err := runExpr(vm, limit, expr, vars)
		done <- exprOut{raw, err}
	}()
	timer := time.NewTimer(exprTimeout)
	defer timer.Stop()
	var out exprOut
	select {
	case out = <-done:
	case <-timer.C:
		vm.Interrupt("the expression took over a second")
		grace := time.NewTimer(exprGrace)
		defer grace.Stop()
		select {
		case out = <-done:
		case <-grace.C:
			exprStuck.Add(1)
			go func() {
				<-done
				exprStuck.Add(-1)
			}()
			return nil, fmt.Errorf("expression %q took over a second", short(expr))
		}
	}
	if out.err != nil {
		var interrupted *goja.InterruptedError
		if errors.As(out.err, &interrupted) {
			return nil, fmt.Errorf("expression %q took over a second", short(expr))
		}
		msg := out.err.Error()
		if i := strings.Index(msg, " at "); i > 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("expression %q: %s", short(expr), msg)
	}
	if out.raw == nil {
		return nil, nil
	}
	// Back to plain JSON values.
	var res any
	err = json.Unmarshal(out.raw, &res)
	return res, err
}

// runExpr sets up vm and runs expr. Its value comes back as JSON, so the
// caller never touches vm, or nil for undefined and null.
func runExpr(vm *goja.Runtime, limit *goja.Program, expr string, vars map[string]any) ([]byte, error) {
	lv, err := vm.RunProgram(limit)
	if err != nil {
		return nil, err
	}
	lf, _ := goja.AssertFunction(lv)
	if _, err = lf(goja.Undefined(), vm.ToValue(exprMaxString), vm.ToValue(exprPrimLen(vm))); err != nil {
		return nil, err
	}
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
	v, err := vm.RunString(wrap(expr))
	if err != nil {
		return nil, err
	}
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil, nil
	}
	raw, err := json.Marshal(v.Export())
	if err != nil {
		return nil, errors.New("returned something that is not JSON")
	}
	return raw, nil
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

// Compile checks an expression, for other modules that evaluate Flow
// expressions (Runbooks' pass-when).
func Compile(expr string) error { return compile(expr) }

// Truthy evaluates an expression as a condition over vars.
func Truthy(expr string, vars map[string]any) (bool, error) { return truthy(expr, vars) }
