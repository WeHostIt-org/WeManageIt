//go:build !probe_lean

package probe

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlclark/regexp2/v2"
	"github.com/dop251/goja"
)

func init() {
	Register("json-query", checkJSONQuery)
	RegisterValidator("json-query", func(s *Spec) error {
		if err := validateHTTP(s); err != nil {
			return err
		}
		if err := need("JSON query", s.JSONQuery); err != nil {
			return err
		}
		if s.JSONOperator != "" && !slices.Contains(Operators, s.JSONOperator) {
			return fmt.Errorf("operator must be one of %s", strings.Join(Operators, ", "))
		}
		return nil
	})
}

func checkJSONQuery(ctx context.Context, s *Spec, env *Env) Result {
	f := httpFetch(ctx, s, env)
	if !f.passed {
		return f.finish(s, f.r)
	}
	r := jsonQueryResult(ctx, s.JSONQuery, s.JSONOperator, s.ExpectedValue, f.body)
	if !r.Up && s.RetryOnlyOnStatusCodeFailure {
		r.NoRetry = true
	}
	r.Cert = f.r.Cert
	return f.finish(s, r)
}

// jsonQueryResult evaluates a JSONata expression over body and compares its
// result with want. MQTT's json-query check shares it.
func jsonQueryResult(ctx context.Context, expr, op, want string, body []byte) Result {
	got, defined, err := evalJSONata(ctx, expr, body)
	if err != nil {
		return fail("JSON query failed: %v", err)
	}
	if op == "" {
		op = "=="
	}
	if !defined {
		return fail("query returned nothing, expected %s %q", op, want)
	}
	passed, err := compare(got, op, want)
	if err != nil {
		return fail("query returned %q: %v", got, err)
	}
	if passed {
		return ok("query returned %q, expected %s %q", got, op, want)
	}
	return fail("query returned %q, expected %s %q", got, op, want)
}

//go:embed jsonata/jsonata.min.js
var jsonataSource string

// jsonataGlue parses the input (JSON, or the raw text when it is not JSON),
// evaluates the expression and turns the result into a string: strings as
// they are, anything else as JSON.
const jsonataGlue = `(function (expr, input) {
	var data;
	try { data = JSON.parse(input); } catch (e) { data = input; }
	return jsonata(expr).evaluate(data).then(function (r) {
		if (r === undefined) return undefined;
		if (typeof r === "string") return r;
		return JSON.stringify(r);
	});
})`

// jsonataTimeout bounds one evaluation of an expression; loading JSONata
// into the evaluation's VM first is bounded by jsonataLoadTimeout.
const jsonataTimeout = time.Second

// jsonataLoadTimeout bounds loading JSONata into a fresh VM;
// jsonataLoading runs at the end of loading (tests slow it down).
var (
	jsonataLoadTimeout = 15 * time.Second
	jsonataLoading     = func() {}
)

const (
	// jsonataMaxInput bounds the document a query runs over, like
	// httpBodyLimit does for HTTP responses.
	jsonataMaxInput = 1 << 20
	// jsonataMaxExpr bounds the expression.
	jsonataMaxExpr = 10000
	// jsMaxString is the longest string the builtins that build one from a
	// short call (repeat, padStart, padEnd, concat, join) may make.
	jsMaxString = 1 << 20
	// jsonataMaxStuck is how many abandoned evaluations (still running past
	// their deadline, in native code the interrupt cannot stop) may pile up
	// before new ones are refused.
	jsonataMaxStuck = 4
	// jsonataGrace is how long an interrupted evaluation gets to stop before
	// it is abandoned.
	jsonataGrace = 100 * time.Millisecond
)

// jsonataStuck counts abandoned evaluations that are still running.
var jsonataStuck atomic.Int32

func init() {
	// goja runs regular expressions RE2 cannot with regexp2, which
	// backtracks and does not see interrupts: bound each match instead.
	if regexp2.DefaultMatchTimeout > jsonataTimeout {
		regexp2.DefaultMatchTimeout = jsonataTimeout
	}
}

// jsStringLimit replaces the builtins that build a long string from a short
// call, in native code the interrupt cannot stop, with versions that refuse
// results over max characters. JSONata's $pad and $join use
// Array.prototype.join.
const jsStringLimit = `(function (max, primLen) {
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
		var seps = n > 1 ? (n - 1) * sep.length : 0;
		if (n > max || seps > max) tooLong("join");
		if (seen.indexOf(o) >= 0) return "";
		var total = primLen(o, n, max - seps);
		if (total >= 0) {
			if (total + seps > max) tooLong("join");
			// Only separators, as in $pad's new Array(n + 1).join(char):
			// the native join would still visit every hole.
			if (total === 0) return n > 1 ? repeat.call(sep, n - 1) : "";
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

// jsPrimLen is jsStringLimit's primLen(o, n, budget): at least the length
// the first n items of o make as strings, or -1 when one is an object (whose
// string the slow path works out). It stops counting once the total passes
// budget. It visits only o's own keys, so the holes of $pad's
// new Array(n + 1) cost nothing, and it runs natively, so join's check costs
// little on large arrays.
func jsPrimLen(vm *goja.Runtime) func(goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		o := call.Argument(0).ToObject(vm)
		n := call.Argument(1).ToInteger()
		budget := call.Argument(2).ToInteger()
		var total int64
		for _, k := range o.Keys() {
			i, err := strconv.ParseInt(k, 10, 64)
			if err != nil || i < 0 || i >= n || strconv.FormatInt(i, 10) != k {
				continue // not an item, such as JSONata's "sequence" flag
			}
			v := o.Get(k)
			if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
				continue
			}
			if _, isObj := v.(*goja.Object); isObj {
				return vm.ToValue(-1)
			}
			// UTF-8 bytes, never fewer than UTF-16 units.
			if total += int64(len(v.String())); total > budget {
				break
			}
		}
		return vm.ToValue(total)
	}
}

var jsonataProgs struct {
	once             sync.Once
	limit, lib, glue *goja.Program
	compileErr       error
}

type jsonataOut struct {
	result  string
	defined bool
	err     error
}

// evalJSONata evaluates a JSONata expression over body. defined is false
// when the expression matched nothing. The evaluation runs on its own
// goroutine so the deadline returns even when it is stuck in native code;
// it is then interrupted and left to finish.
func evalJSONata(ctx context.Context, expr string, body []byte) (result string, defined bool, err error) {
	p := &jsonataProgs
	p.once.Do(func() {
		p.limit, p.compileErr = goja.Compile("limit.js", jsStringLimit, false)
		if p.compileErr == nil {
			p.lib, p.compileErr = goja.Compile("jsonata.min.js", jsonataSource, false)
		}
		if p.compileErr == nil {
			p.glue, p.compileErr = goja.Compile("glue.js", jsonataGlue, false)
		}
	})
	if p.compileErr != nil {
		return "", false, p.compileErr
	}
	if len(expr) > jsonataMaxExpr {
		return "", false, fmt.Errorf("the expression is longer than %d characters", jsonataMaxExpr)
	}
	if len(body) > jsonataMaxInput {
		return "", false, fmt.Errorf("the input is larger than %d KiB", jsonataMaxInput>>10)
	}
	if jsonataStuck.Load() >= jsonataMaxStuck {
		return "", false, errors.New("too many earlier evaluations are still running")
	}
	vm := goja.New()
	done := make(chan jsonataOut, 1)
	loaded := make(chan struct{})
	go func() {
		defer func() {
			if v := recover(); v != nil {
				done <- jsonataOut{err: fmt.Errorf("evaluation failed: %v", v)}
			}
		}()
		r, d, err := runJSONata(vm, expr, body, func() { close(loaded) })
		done <- jsonataOut{r, d, err}
	}()
	// jsonataTimeout bounds the expression, not loading JSONata into the
	// fresh VM, which is trusted and takes longer on a busy machine (or
	// under the race detector); loading has its own, wider bound.
	why := "timeout"
	load := time.NewTimer(jsonataLoadTimeout)
	defer load.Stop()
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	select {
	case out := <-done:
		return out.result, out.defined, out.err
	case <-loaded:
		limit := jsonataTimeout
		if d, has := ctx.Deadline(); has && time.Until(d) < limit {
			limit = max(time.Until(d), time.Millisecond)
		}
		timer.Reset(limit)
		select {
		case out := <-done:
			return out.result, out.defined, out.err
		case <-timer.C:
		case <-ctx.Done():
			why = "canceled"
		}
	case <-load.C:
		why = "load"
	case <-ctx.Done():
		why = "canceled"
	}
	vm.Interrupt(why)
	grace := time.NewTimer(jsonataGrace)
	defer grace.Stop()
	select {
	case out := <-done:
		return out.result, out.defined, out.err
	case <-grace.C:
	}
	jsonataStuck.Add(1)
	go func() {
		<-done
		jsonataStuck.Add(-1)
	}()
	switch why {
	case "timeout":
		return "", false, fmt.Errorf("evaluation took longer than %s", jsonataTimeout)
	case "load":
		return "", false, fmt.Errorf("JSONata did not load within %s", jsonataLoadTimeout)
	}
	return "", false, errors.New("evaluation canceled")
}

// runJSONata loads JSONata into a fresh vm and evaluates expr over body.
// loaded is called once JSONata is loaded, just before expr is evaluated.
func runJSONata(vm *goja.Runtime, expr string, body []byte, loaded func()) (string, bool, error) {
	p := &jsonataProgs
	lv, err := vm.RunProgram(p.limit)
	if err != nil {
		return "", false, jsonataErr(err)
	}
	lf, isFn := goja.AssertFunction(lv)
	if !isFn {
		return "", false, errors.New("JSONata did not load")
	}
	if _, err = lf(goja.Undefined(), vm.ToValue(jsMaxString), vm.ToValue(jsPrimLen(vm))); err != nil {
		return "", false, jsonataErr(err)
	}
	if _, err := vm.RunProgram(p.lib); err != nil {
		return "", false, jsonataErr(err)
	}
	fnv, err := vm.RunProgram(p.glue)
	if err != nil {
		return "", false, jsonataErr(err)
	}
	fn, isFn := goja.AssertFunction(fnv)
	if !isFn {
		return "", false, errors.New("JSONata did not load")
	}
	jsonataLoading()
	loaded()
	// Promise jobs run when the call returns to Go, so the promise is
	// settled here unless the evaluation was interrupted.
	pv, err := fn(goja.Undefined(), vm.ToValue(expr), vm.ToValue(string(body)))
	if err != nil {
		return "", false, jsonataErr(err)
	}
	prom, isProm := pv.Export().(*goja.Promise)
	if !isProm {
		return "", false, errors.New("JSONata did not return a promise")
	}
	switch prom.State() {
	case goja.PromiseStateRejected:
		return "", false, jsonataErr(prom.Result())
	case goja.PromiseStatePending:
		return "", false, errors.New("evaluation did not finish")
	}
	v := prom.Result()
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return "", false, nil
	}
	return v.String(), true, nil
}

// jsonataErr is a short message for a JSONata failure: an interrupt, a
// thrown JSONata error object ({code, message, position}) or a JS error.
func jsonataErr(e any) error {
	var ie *goja.InterruptedError
	if err, isErr := e.(error); isErr && errors.As(err, &ie) {
		if ie.Value() == "timeout" {
			return fmt.Errorf("evaluation took longer than %s", jsonataTimeout)
		}
		return errors.New("evaluation canceled")
	}
	var v goja.Value
	switch x := e.(type) {
	case *goja.Exception:
		v = x.Value()
	case goja.Value:
		v = x
	case error:
		return x
	}
	if obj, isObj := v.(*goja.Object); isObj {
		if m := obj.Get("message"); m != nil && !goja.IsUndefined(m) {
			msg := m.String()
			if pos := obj.Get("position"); pos != nil && !goja.IsUndefined(pos) {
				msg += fmt.Sprintf(" (at %s)", pos.String())
			}
			return errors.New(msg)
		}
	}
	if v != nil {
		return errors.New(v.String())
	}
	return fmt.Errorf("%v", e)
}
