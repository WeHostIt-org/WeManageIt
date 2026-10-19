//go:build !probe_lean

package probe

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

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

// jsonataTimeout bounds one evaluation.
const jsonataTimeout = time.Second

var jsonataProgs struct {
	once       sync.Once
	lib, glue  *goja.Program
	compileErr error
}

// evalJSONata evaluates a JSONata expression over body. defined is false
// when the expression matched nothing.
func evalJSONata(ctx context.Context, expr string, body []byte) (result string, defined bool, err error) {
	p := &jsonataProgs
	p.once.Do(func() {
		p.lib, p.compileErr = goja.Compile("jsonata.min.js", jsonataSource, false)
		if p.compileErr == nil {
			p.glue, p.compileErr = goja.Compile("glue.js", jsonataGlue, false)
		}
	})
	if p.compileErr != nil {
		return "", false, p.compileErr
	}
	vm := goja.New()
	limit := jsonataTimeout
	if d, has := ctx.Deadline(); has && time.Until(d) < limit {
		limit = max(time.Until(d), time.Millisecond)
	}
	timer := time.AfterFunc(limit, func() { vm.Interrupt("timeout") })
	defer timer.Stop()
	stop := context.AfterFunc(ctx, func() { vm.Interrupt("canceled") })
	defer stop()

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
