package iac

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
)

// Policy evaluation runs in a child process: Core's own binary, started in
// a policy-evaluation mode with an empty environment, that limits itself
// before it reads anything (memory, and on Linux no new files or sockets),
// reads one policy and its input on stdin, compiles and evaluates it under
// the time limit and writes the verdict on stdout. Core kills it at the
// limit whatever it is doing, and runs at most policyWorkers at once.
// Where the platform offers no such limit, nothing is evaluated: policies
// then fail closed with a clear message.
//
// A policy may only call the builtins in allowedBuiltins: pure functions of
// data, strings, numbers, sets, objects, regular expressions and time.
// Nothing reaches the network, files, the environment or the runtime.

// allowedBuiltins are the Rego builtins policies may call; every other one
// is refused when a policy is saved or evaluated.
var allowedBuiltins = map[string]bool{}

func init() {
	for _, n := range []string{
		// Comparison, assignment and membership.
		"eq", "assign", "equal", "neq", "lt", "lte", "gt", "gte", "internal.member_2", "internal.member_3",
		// Numbers.
		"plus", "minus", "mul", "div", "rem", "abs", "round", "ceil", "floor", "numbers.range", "numbers.range_step", "to_number",
		"bits.or", "bits.and", "bits.negate", "bits.xor", "bits.lsh", "bits.rsh", "units.parse", "units.parse_bytes",
		// Aggregates, arrays and sets.
		"count", "sum", "product", "max", "min", "sort", "array.concat", "array.slice", "array.reverse", "and", "or", "intersection", "union",
		// Objects and data.
		"object.get", "object.keys", "object.remove", "object.subset", "object.union", "object.union_n", "object.filter",
		"json.filter", "json.remove", "json.patch", "json.marshal", "json.marshal_with_options", "json.unmarshal", "json.is_valid", "walk",
		"graph.reachable", "graph.reachable_paths",
		// Types.
		"is_number", "is_string", "is_boolean", "is_array", "is_set", "is_object", "is_null", "type_name",
		// Strings.
		"concat", "contains", "endswith", "startswith", "format_int", "indexof", "indexof_n", "lower", "upper", "replace", "split",
		"sprintf", "substring", "trim", "trim_left", "trim_prefix", "trim_right", "trim_space", "trim_suffix",
		"strings.any_prefix_match", "strings.any_suffix_match", "strings.count", "strings.replace_n", "strings.reverse",
		"glob.match", "glob.quote_meta",
		// Regular expressions (RE2: linear time).
		"regex.match", "regex.is_valid", "regex.split", "regex.find_n", "regex.find_all_string_submatch_n", "regex.replace",
		"regex.template_match", "regex.globs_match",
		// Time.
		"time.now_ns", "time.parse_ns", "time.parse_rfc3339_ns", "time.parse_duration_ns", "time.date", "time.clock", "time.weekday",
		"time.add_date", "time.diff", "time.format",
	} {
		allowedBuiltins[n] = true
	}
}

// policyCapabilities are this version's builtins narrowed to the allowed
// ones, with no network.
var policyCapabilities = sync.OnceValue(func() *ast.Capabilities {
	c := ast.CapabilitiesForThisVersion()
	keep := c.Builtins[:0:0]
	for _, b := range c.Builtins {
		if allowedBuiltins[b.Name] {
			keep = append(keep, b)
		}
	}
	c.Builtins = keep
	c.AllowNet = []string{}
	return c
})

// Bounds of the evaluation process.
const (
	// policyMemory is the most memory one evaluation may take.
	policyMemory = 512 << 20
	// maxPolicyInput bounds what a policy is given: a larger plan is not
	// evaluated, and enforced policies fail closed.
	maxPolicyInput = 16 << 20
	// maxPolicyOutput bounds what Core reads back.
	maxPolicyOutput = 1 << 20
	// policyWorkers is how many evaluations run at once.
	policyWorkers = 2
)

// policyStart is the time a child process may take to start, on top of
// policyTimeout (which covers its compilation and evaluation).
var policyStart = 3 * time.Second

// policyChildEnv starts Core's binary in its policy-evaluation mode.
const policyChildEnv = "WMI_POLICY_EVAL"

var policySlots = make(chan struct{}, policyWorkers)

// errPolicyLimits is answered where no process limit is available.
var errPolicyLimits = errors.New("Policies cannot be evaluated on this platform: Core cannot limit the evaluation's memory, so it fails closed")

func init() {
	if os.Getenv(policyChildEnv) == "1" {
		os.Exit(policyChild(os.Stdin, os.Stdout))
	}
}

// childRequest is what the parent sends; Check only compiles the policy.
type childRequest struct {
	Name  string `json:"name"`
	Rego  string `json:"rego"`
	Check bool   `json:"check"`
	// Millis is the time limit for compiling and evaluating.
	Millis int64           `json:"millis"`
	Input  json.RawMessage `json:"input"`
}

type childResult struct {
	Deny  []string `json:"deny"`
	Warn  []string `json:"warn"`
	Error string   `json:"error"`
	// Limited says the child applied its limits before it read anything.
	Limited bool `json:"limited"`
}

// childLimit is the time limit a child works with. Core, which asks for
// policyTimeout, also stops a child that goes on after it.
func childLimit(millis int64) time.Duration {
	if millis <= 0 {
		return policyTimeout
	}
	return time.Duration(min(millis, maxPolicyTimeout.Milliseconds())) * time.Millisecond
}

// policyChild is the evaluation process's whole life.
func policyChild(in io.Reader, out io.Writer) int {
	write := func(r childResult) int {
		_ = json.NewEncoder(out).Encode(r)
		return 0
	}
	debug.SetMemoryLimit(policyMemory * 3 / 4)
	if err := limitProcess(policyMemory); err != nil {
		return write(childResult{Error: errPolicyLimits.Error()})
	}
	var req childRequest
	if err := json.NewDecoder(io.LimitReader(in, maxPolicyInput+2*maxPolicyBytes)).Decode(&req); err != nil {
		return write(childResult{Error: "The policy's input could not be read", Limited: true})
	}
	// Everything is read: from here on nothing more is opened.
	if err := closeProcess(); err != nil {
		return write(childResult{Error: errPolicyLimits.Error()})
	}
	limit := childLimit(req.Millis)
	policyTimeout = limit
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if err := checkRegoHere(req.Name, req.Rego); err != nil {
		return write(childResult{Error: err.Error(), Limited: true})
	}
	if req.Check {
		return write(childResult{Limited: true})
	}
	var input any
	if len(req.Input) > 0 {
		if err := json.Unmarshal(req.Input, &input); err != nil {
			return write(childResult{Error: "The policy's input could not be read", Limited: true})
		}
	}
	deny, warn, err := evalRegoHere(ctx, req.Name, req.Rego, input)
	if err != nil {
		return write(childResult{Error: err.Error(), Limited: true})
	}
	return write(childResult{Deny: deny, Warn: warn, Limited: true})
}

// checkRegoHere parses and compiles a policy in this process: package wmi,
// within the size limit, using only the allowed builtins.
func checkRegoHere(name, src string) error {
	if len(src) > maxPolicyBytes {
		return fmt.Errorf("The policy is longer than %d KB", maxPolicyBytes>>10)
	}
	mod, err := ast.ParseModuleWithOpts(name, src, ast.ParserOptions{Capabilities: policyCapabilities(), RegoVersion: ast.RegoV1})
	if err != nil {
		return fmt.Errorf("The policy could not be read: %s", clip(err.Error(), 300))
	}
	if mod.Package.Path.String() != "data.wmi" {
		return errors.New("The policy's package must be wmi (package wmi)")
	}
	c := ast.NewCompiler().WithCapabilities(policyCapabilities())
	if c.Compile(map[string]*ast.Module{name: mod}); c.Failed() {
		return fmt.Errorf("The policy could not be compiled: %s", clip(c.Errors.Error(), 300))
	}
	return nil
}

// evalRegoHere evaluates a checked policy in this process.
func evalRegoHere(ctx context.Context, name, src string, input any) (deny, warn []string, err error) {
	q, err := rego.New(rego.Query("data.wmi"), rego.Module(name, src), rego.Capabilities(policyCapabilities()),
		rego.StrictBuiltinErrors(true), rego.SetRegoVersion(ast.RegoV1)).PrepareForEval(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("The policy ran longer than %s", policyTimeout)
		}
		return nil, nil, fmt.Errorf("The policy could not be compiled: %s", clip(err.Error(), 300))
	}
	rs, err := q.Eval(ctx, rego.EvalInput(input))
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("The policy ran longer than %s", policyTimeout)
		}
		return nil, nil, fmt.Errorf("The policy failed: %s", clip(err.Error(), 300))
	}
	for _, r := range rs {
		for _, e := range r.Expressions {
			if doc, ok := e.Value.(map[string]any); ok {
				deny = append(deny, messages(doc["deny"])...)
				warn = append(warn, messages(doc["warn"])...)
			}
		}
	}
	return deny, warn, nil
}

// checkRego checks a policy in a child process.
func checkRego(name, src string) error {
	if len(src) > maxPolicyBytes {
		return fmt.Errorf("The policy is longer than %d KB", maxPolicyBytes>>10)
	}
	_, _, err := runPolicyChild(context.Background(), childRequest{Name: name, Rego: src, Check: true})
	return err
}

// evalRego evaluates one policy on input in a child process, bounded in
// time, memory and what it reports.
func evalRego(ctx context.Context, name, src string, input any) (deny, warn []string, err error) {
	if len(src) > maxPolicyBytes {
		return nil, nil, fmt.Errorf("The policy is longer than %d KB", maxPolicyBytes>>10)
	}
	b, err := json.Marshal(input)
	if err != nil {
		return nil, nil, errors.New("The policy's input could not be prepared")
	}
	if len(b) > maxPolicyInput {
		return nil, nil, errTooLarge
	}
	return runPolicyChild(ctx, childRequest{Name: name, Rego: src, Input: b})
}

// errTooLarge is a plan too large to give a policy in full.
var errTooLarge = fmt.Errorf("The plan is too large to check in full (its masked changes are over %d MB), so enforced policies fail", maxPolicyInput>>20)

func runPolicyChild(ctx context.Context, req childRequest) (deny, warn []string, err error) {
	if !limitsAvailable() {
		return nil, nil, errPolicyLimits
	}
	select {
	case policySlots <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, errors.New("The policy was not evaluated: the run ended")
	}
	defer func() { <-policySlots }()
	exe, err := os.Executable()
	if err != nil {
		return nil, nil, errors.New("The policy evaluator could not be started")
	}
	req.Millis = policyTimeout.Milliseconds()
	body, err := json.Marshal(req)
	if err != nil {
		return nil, nil, errors.New("The policy's input could not be prepared")
	}
	cctx, cancel := context.WithTimeout(ctx, policyTimeout+policyStart)
	defer cancel()
	cmd := exec.CommandContext(cctx, exe)
	cmd.Env = []string{policyChildEnv + "=1", "GOMAXPROCS=2", "GOTRACEBACK=none"}
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"))
	}
	cmd.Dir = os.TempDir()
	cmd.Stdin = bytes.NewReader(body)
	stdout := &capped{max: maxPolicyOutput}
	cmd.Stdout = stdout
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	runErr := cmd.Run()
	if cctx.Err() != nil && ctx.Err() == nil {
		return nil, nil, fmt.Errorf("The policy ran longer than %s", policyTimeout)
	}
	var res childResult
	if json.Unmarshal(stdout.Bytes(), &res) != nil {
		if runErr != nil {
			return nil, nil, errors.New("The policy evaluation stopped: it used more memory than allowed, or failed")
		}
		return nil, nil, errors.New("The policy evaluation gave no verdict")
	}
	if res.Error != "" {
		return nil, nil, errors.New(clip(res.Error, 400))
	}
	if !res.Limited {
		return nil, nil, errPolicyLimits
	}
	deny, warn = clipMessages(res.Deny), clipMessages(res.Warn)
	return deny, warn, nil
}

// clipMessages keeps what a child reported within the bounds a policy's
// messages have.
func clipMessages(in []string) []string {
	out := []string{}
	for _, m := range in {
		if len(out) >= maxPolicyMessages {
			out = append(out, "(more messages left out)")
			break
		}
		out = append(out, clip(m, 300))
	}
	sort.Strings(out)
	return out
}

// capped keeps at most max bytes of what is written, and drops the rest.
type capped struct {
	bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
