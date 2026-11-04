package flows

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"runtime/metrics"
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
		return fmt.Errorf("invalid expression: %s", firstLine(err.Error()))
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.Index(s, "\n"); i > 0 {
		return s[:i]
	}
	return s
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
	// exprMaxArray is the most elements the builtins that fill an array or
	// typed array from a short call (fill, Array.from, typed array and
	// ArrayBuffer constructors) may make.
	exprMaxArray = 1 << 20
	// exprMaxVars is the most JSON an evaluation's variables may be, and
	// exprMaxResult the most its value may be.
	exprMaxVars   = 16 << 20
	exprMaxResult = 16 << 20
	// exprMaxStack is the deepest an expression's calls may nest.
	exprMaxStack = 1000
	// exprMaxHeap is how much Core's heap may grow while an evaluation runs
	// before it is interrupted; exprHeapCheck is how often it is checked.
	exprMaxHeap   = 256 << 20
	exprHeapCheck = 10 * time.Millisecond
	// exprRunBudget is the expression time one graph run may use.
	exprRunBudget = time.Minute
	// exprMaxPrograms is how many compiled expressions are kept.
	exprMaxPrograms = 4096
)

// exprSlots bounds how many expressions evaluate at once across Core, so
// expressions cannot take every CPU; an evaluation waits up to exprTimeout
// for one.
var exprSlots = make(chan struct{}, 2*runtime.GOMAXPROCS(0))

// ExprBudget is the expression time a graph run has used.
type ExprBudget struct{ used atomic.Int64 }

func (b *ExprBudget) spend(d time.Duration) {
	if b != nil {
		b.used.Add(int64(d))
	}
}

func (b *ExprBudget) exhausted() bool {
	return b != nil && time.Duration(b.used.Load()) >= exprRunBudget
}

// exprEnv is what an evaluation adds to OpenFlow's.
type exprEnv struct {
	// dates installs DateTime and Duration, with zone the default zone.
	dates bool
	zone  string
	// stringify returns the value as JSON.stringify gives it (toJSON
	// included) rather than as goja exports it.
	stringify bool
	budget    *ExprBudget
	// show is the expression errors quote, when expr wraps it.
	show string
}

// Why an evaluation was interrupted.
const (
	interruptTime   = "time"
	interruptMemory = "memory"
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
const exprStringLimit = `(function (max, primLen, maxArray) {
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
	var fill = Array.prototype.fill, from = Array.from;
	function tooMany(what) { throw new RangeError(what + " would make more than " + maxArray + " elements"); }
	def(Array.prototype, "fill", function () {
		if (Number(Object(this).length) > maxArray) tooMany("fill");
		return fill.apply(this, arguments);
	});
	def(Array, "from", function (items) {
		if (items !== null && items !== undefined && Number(items.length) > maxArray) tooMany("Array.from");
		return from.apply(this, arguments);
	});
	["ArrayBuffer", "SharedArrayBuffer", "Int8Array", "Uint8Array", "Uint8ClampedArray", "Int16Array", "Uint16Array",
		"Int32Array", "Uint32Array", "Float32Array", "Float64Array", "BigInt64Array", "BigUint64Array"].forEach(function (name) {
		var T = globalThis[name];
		if (typeof T !== "function") return;
		var limit = name.indexOf("Buffer") > 0 ? maxArray * 8 : maxArray;
		globalThis[name] = new Proxy(T, {construct: function (t, args, nt) {
			var n = args[0];
			if (typeof n === "number" && n > limit) tooMany(name);
			if (n !== null && typeof n === "object" && Number(n.length) > limit) tooMany(name);
			return Reflect.construct(t, args, nt);
		}});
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
// JavaScript as JSON so scripts see plain objects and arrays.
func evaluate(expr string, vars map[string]any) (any, error) {
	return evaluateIn(expr, vars, exprEnv{})
}

// evaluateIn runs an expression on its own goroutine, so the deadline
// returns even when the expression is stuck in native code; it is then
// interrupted and left to finish.
func evaluateIn(expr string, vars map[string]any, env exprEnv) (any, error) {
	shown := expr
	if env.show != "" {
		shown = env.show
	}
	if env.budget.exhausted() {
		return nil, fmt.Errorf("expression %q not run: this run's expressions have used their %s", short(shown), exprRunBudget)
	}
	if exprStuck.Load() >= exprMaxStuck {
		return nil, fmt.Errorf("expression %q not run: too many earlier expressions are still running", short(shown))
	}
	limit, err := exprLimitProg()
	if err != nil {
		return nil, err
	}
	prog, err := exprProgram(wrap(expr))
	if err != nil {
		return nil, fmt.Errorf("expression %q: %s", short(shown), firstLine(err.Error()))
	}
	wait := time.NewTimer(exprTimeout)
	select {
	case exprSlots <- struct{}{}:
		wait.Stop()
	case <-wait.C:
		return nil, fmt.Errorf("expression %q not run: Core is busy with other expressions", short(shown))
	}
	start := time.Now()
	defer func() { env.budget.spend(time.Since(start)) }()
	vm := goja.New()
	vm.SetMaxCallStackSize(exprMaxStack)
	done := make(chan exprOut, 1)
	go func() {
		// The slot is held until the evaluation ends, abandoned or not.
		defer func() { <-exprSlots }()
		defer func() {
			if p := recover(); p != nil {
				done <- exprOut{err: fmt.Errorf("failed: %v", p)}
			}
		}()
		raw, err := runExpr(vm, limit, prog, vars, env)
		done <- exprOut{raw, err}
	}()
	out, abandoned := watch(vm, done)
	if abandoned != "" {
		return nil, fmt.Errorf("expression %q %s", short(shown), abandoned)
	}
	if out.err != nil {
		var interrupted *goja.InterruptedError
		if errors.As(out.err, &interrupted) {
			return nil, fmt.Errorf("expression %q %s", short(shown), interruptMessage(interrupted.Value()))
		}
		var stack *goja.StackOverflowError
		if errors.As(out.err, &stack) {
			return nil, fmt.Errorf("expression %q: calls nest more than %d deep", short(shown), exprMaxStack)
		}
		msg := out.err.Error()
		if i := strings.Index(msg, " at "); i > 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("expression %q: %s", short(shown), msg)
	}
	if out.raw == nil {
		return nil, nil
	}
	// Back to plain JSON values.
	var res any
	err = json.Unmarshal(out.raw, &res)
	return res, err
}

// watch waits for an evaluation, interrupting it at the deadline or when
// Core's heap grows too much while it runs. An evaluation that does not
// stop within the grace period is abandoned, and watch says why.
func watch(vm *goja.Runtime, done chan exprOut) (exprOut, string) {
	timer := time.NewTimer(exprTimeout)
	defer timer.Stop()
	tick := time.NewTicker(exprHeapCheck)
	defer tick.Stop()
	base := heapBytes()
	reason := ""
	for reason == "" {
		select {
		case out := <-done:
			return out, ""
		case <-timer.C:
			reason = interruptTime
		case <-tick.C:
			if heapBytes() > base+exprMaxHeap {
				reason = interruptMemory
			}
		}
	}
	vm.Interrupt(reason)
	grace := time.NewTimer(exprGrace)
	defer grace.Stop()
	select {
	case out := <-done:
		return out, ""
	case <-grace.C:
		exprStuck.Add(1)
		go func() {
			<-done
			exprStuck.Add(-1)
		}()
		return exprOut{}, interruptMessage(reason)
	}
}

func interruptMessage(reason any) string {
	if reason == interruptMemory {
		return fmt.Sprintf("used too much memory (Core's heap grew by over %d MiB while it ran)", exprMaxHeap>>20)
	}
	return "took over a second"
}

var (
	heapMu     sync.Mutex
	heapSample = []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
)

// heapBytes is the memory Core's heap objects take now.
func heapBytes() uint64 {
	heapMu.Lock()
	defer heapMu.Unlock()
	metrics.Read(heapSample)
	if heapSample[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return heapSample[0].Value.Uint64()
}

// exprPrograms caches compiled expressions; a program runs in any runtime.
var exprPrograms = struct {
	sync.Mutex
	m map[string]*goja.Program
}{m: map[string]*goja.Program{}}

func exprProgram(src string) (*goja.Program, error) {
	exprPrograms.Lock()
	p := exprPrograms.m[src]
	exprPrograms.Unlock()
	if p != nil {
		return p, nil
	}
	p, err := goja.Compile("expr", src, false)
	if err != nil {
		return nil, err
	}
	exprPrograms.Lock()
	if len(exprPrograms.m) >= exprMaxPrograms {
		clear(exprPrograms.m)
	}
	exprPrograms.m[src] = p
	exprPrograms.Unlock()
	return p, nil
}

// exprSetVars makes __vars' entries global variables.
var exprSetVars = sync.OnceValues(func() (*goja.Program, error) {
	return goja.Compile("vars.js", `(function () { var v = JSON.parse(globalThis.__vars); delete globalThis.__vars; for (var k in v) globalThis[k] = v[k]; })()`, false)
})

// runExpr sets up vm and runs prog. Its value comes back as JSON, so the
// caller never touches vm, or nil for undefined and null.
func runExpr(vm *goja.Runtime, limit, prog *goja.Program, vars map[string]any, env exprEnv) ([]byte, error) {
	lv, err := vm.RunProgram(limit)
	if err != nil {
		return nil, err
	}
	lf, _ := goja.AssertFunction(lv)
	if _, err = lf(goja.Undefined(), vm.ToValue(exprMaxString), vm.ToValue(exprPrimLen(vm)), vm.ToValue(exprMaxArray)); err != nil {
		return nil, err
	}
	if env.dates {
		if err = installDates(vm, env.zone); err != nil {
			return nil, err
		}
	}
	stringify, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("stringify"))
	if len(vars) > 0 {
		b, err := json.Marshal(vars)
		if err != nil {
			for name, value := range vars {
				if _, err := json.Marshal(value); err != nil {
					return nil, fmt.Errorf("%s cannot be passed to an expression: %w", name, err)
				}
			}
			return nil, err
		}
		if len(b) > exprMaxVars {
			return nil, fmt.Errorf("the data it sees is over the %d MiB an expression may see", exprMaxVars>>20)
		}
		set, err := exprSetVars()
		if err != nil {
			return nil, err
		}
		if err = vm.Set("__vars", string(b)); err != nil {
			return nil, err
		}
		if _, err = vm.RunProgram(set); err != nil {
			return nil, err
		}
	}
	v, err := vm.RunProgram(prog)
	if err != nil {
		return nil, err
	}
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil, nil
	}
	var raw []byte
	if env.stringify {
		s, err := stringify(goja.Undefined(), v)
		if err != nil {
			return nil, err
		}
		if goja.IsUndefined(s) {
			return nil, nil
		}
		raw = []byte(s.String())
	} else if raw, err = json.Marshal(v.Export()); err != nil {
		return nil, errors.New("returned something that is not JSON")
	}
	if len(raw) > exprMaxResult {
		return nil, fmt.Errorf("its value is over the %d MiB an expression may return", exprMaxResult>>20)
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
