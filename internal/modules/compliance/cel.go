package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/ext"
)

// Limits on one evaluation: CEL's cost units and wall-clock time. A policy
// over either is an error, never a pass.
const (
	costLimit   = 100000
	evalTimeout = 50 * time.Millisecond
	maxExpr     = 8 << 10
)

// variables are what every expression may read. facts are what an agent
// or Core collected about an asset (checks); input is an admission or
// continuous subject (policies); params are the benchmark's or policy's
// parameters; env, actor and asset describe the context.
var variables = []string{"facts", "input", "params", "env", "actor", "asset"}

var celEnv = func() *cel.Env {
	opts := []cel.EnvOption{cel.Variable("now", cel.TimestampType), ext.Strings(), ext.Sets(), ext.Lists(), ext.Math()}
	for _, v := range variables {
		opts = append(opts, cel.Variable(v, cel.DynType))
	}
	env, err := cel.NewEnv(opts...)
	if err != nil {
		panic(err)
	}
	return env
}()

var compiling sync.Mutex

type compiled struct {
	prg     cel.Program
	outType string
}

// Compile parses and checks an expression. want is "bool", "string" or ""
// (any type); the error names the position of a syntax or type error.
func Compile(expr, want string) (cel.Program, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, errors.New("The expression is empty")
	}
	if len(expr) > maxExpr {
		return nil, fmt.Errorf("Expressions are limited to %d characters", maxExpr)
	}
	// One at a time: the parser underneath CEL keeps prediction caches that
	// every parse shares and that two parses at once write without a lock.
	// Compiling is rare (programs are cached) and quick, so waiting is cheap.
	compiling.Lock()
	ast, issues := celEnv.Compile(expr)
	compiling.Unlock()
	if issues != nil && issues.Err() != nil {
		return nil, fmt.Errorf("CEL: %s", strings.TrimSpace(issues.Err().Error()))
	}
	switch want {
	case "bool":
		if t := ast.OutputType(); t != cel.BoolType && t != cel.DynType {
			return nil, fmt.Errorf("CEL: the expression must be true or false, not %s", t)
		}
	case "string":
		if t := ast.OutputType(); t != cel.StringType && t != cel.DynType {
			return nil, fmt.Errorf("CEL: the message must be a string, not %s", t)
		}
	}
	return celEnv.Program(ast, cel.CostLimit(costLimit), cel.InterruptCheckFrequency(100), cel.EvalOptions(cel.OptOptimize))
}

// program returns a cached compiled expression.
func (m *Module) program(expr, want string) (cel.Program, error) {
	key := want + "\x00" + expr
	m.mu.Lock()
	if c, ok := m.cache[key]; ok {
		m.mu.Unlock()
		return c.prg, nil
	}
	m.mu.Unlock()
	prg, err := Compile(expr, want)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if len(m.cache) > 4096 {
		m.cache = map[string]compiled{}
	}
	m.cache[key] = compiled{prg: prg, outType: want}
	m.mu.Unlock()
	return prg, nil
}

// Vars are the values an expression reads.
type Vars struct {
	Facts, Input, Params, Env, Actor, Asset any
	Now                                     time.Time
}

func (v Vars) activation() map[string]any {
	norm := func(x any) any {
		if x == nil {
			return map[string]any{}
		}
		return plain(x)
	}
	now := v.Now
	if now.IsZero() {
		now = time.Now()
	}
	return map[string]any{"facts": norm(v.Facts), "input": norm(v.Input), "params": norm(v.Params), "env": norm(v.Env), "actor": norm(v.Actor), "asset": norm(v.Asset), "now": now.UTC()}
}

// plain turns Go structs into the maps and lists CEL reads, through JSON,
// so field names are their JSON names. Whole numbers become integers, so
// expressions compare and print ports and IDs as integers.
func plain(x any) any {
	switch x.(type) {
	case map[string]any, []any, string, bool, float64, int64, int:
		return integers(x)
	}
	b, err := json.Marshal(x)
	if err != nil {
		return map[string]any{}
	}
	var out any
	if json.Unmarshal(b, &out) != nil {
		return map[string]any{}
	}
	return integers(out)
}

func integers(x any) any {
	switch t := x.(type) {
	case float64:
		if t == float64(int64(t)) && t < 1<<53 && t > -(1<<53) {
			return int64(t)
		}
		return t
	case int:
		return int64(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, v := range t {
			out[k] = integers(v)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, v := range t {
			out[i] = integers(v)
		}
		return out
	case []string:
		out := make([]any, len(t))
		for i, v := range t {
			out[i] = v
		}
		return out
	}
	return x
}

// Eval runs a compiled expression with the time and cost limits.
func Eval(ctx context.Context, prg cel.Program, v Vars) (ref.Val, error) {
	ctx, cancel := context.WithTimeout(ctx, evalTimeout)
	defer cancel()
	out, _, err := prg.ContextEval(ctx, v.activation())
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("CEL: the evaluation took longer than its limit")
		}
		return nil, fmt.Errorf("CEL: %s", err)
	}
	return out, nil
}

// EvalBool evaluates an expression that must give true or false.
func (m *Module) EvalBool(ctx context.Context, expr string, v Vars) (bool, error) {
	prg, err := m.program(expr, "bool")
	if err != nil {
		return false, err
	}
	out, err := Eval(ctx, prg, v)
	if err != nil {
		return false, err
	}
	b, ok := out.(types.Bool)
	if !ok {
		return false, fmt.Errorf("CEL: the expression gave %s, not true or false", out.Type().TypeName())
	}
	return bool(b), nil
}

// EvalString evaluates a message expression; a message that is not an
// expression (no quotes, operators or variables) is used as written.
func (m *Module) EvalString(ctx context.Context, expr string, v Vars) string {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return ""
	}
	prg, err := m.program(expr, "string")
	if err != nil {
		return expr
	}
	out, err := Eval(ctx, prg, v)
	if err != nil {
		return expr
	}
	if s, ok := out.(types.String); ok {
		return string(s)
	}
	return fmt.Sprint(out.Value())
}

// EvalValue evaluates an evidence expression into plain JSON values.
func (m *Module) EvalValue(ctx context.Context, expr string, v Vars) (any, error) {
	prg, err := m.program(expr, "")
	if err != nil {
		return nil, err
	}
	out, err := Eval(ctx, prg, v)
	if err != nil {
		return nil, err
	}
	return native(out), nil
}

// native converts a CEL value to plain JSON values.
func native(v ref.Val) any {
	switch t := v.(type) {
	case types.Bool:
		return bool(t)
	case types.Int:
		return int64(t)
	case types.Uint:
		return uint64(t)
	case types.Double:
		return float64(t)
	case types.String:
		return string(t)
	case types.Null:
		return nil
	case types.Timestamp:
		return t.Time.UTC().Format(time.RFC3339)
	case traits.Mapper:
		out := map[string]any{}
		for it := t.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			out[fmt.Sprint(native(k))] = native(t.Get(k))
		}
		return out
	case traits.Lister:
		out := []any{}
		for it := t.Iterator(); it.HasNext() == types.True; {
			out = append(out, native(it.Next()))
		}
		return out
	}
	return fmt.Sprint(v.Value())
}
