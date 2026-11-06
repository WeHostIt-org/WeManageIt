package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
)

// The Code node's JavaScript mode runs a script inside Core, on goja like
// expressions, with the same guards: no network, files, timers or modules,
// bounded strings, arrays and call depth. A script gets up to a minute
// (10 seconds unless the node says otherwise) and 64 MiB of heap growth,
// and sees $input, $json, $(), $flow, $execution, $vars and DateTime; what
// it returns becomes items. The Action runtime mode (any language, in the
// sandbox) is unchanged.

const (
	defaultCodeTimeout = 10
	maxCodeTimeout     = 60
	codeMaxHeap        = 64 << 20
	maxCodeLength      = 100000
	maxConsoleLines    = 100
	maxConsoleLine     = 2000
)

var codeModes = []string{"javascript", "runtime"}

// codeSlots bounds how many scripts run at once across Core.
var codeSlots = make(chan struct{}, max(runtime.GOMAXPROCS(0), 2))

// codeMode is how a Code node runs: javascript in Core, or runtime in an
// Action runtime. Nodes saved before the mode existed name a language and
// run in a runtime.
func codeMode(n *Node) string {
	if m := paramString(n, "mode"); m != "" {
		return m
	}
	if paramString(n, "language") != "" {
		return "runtime"
	}
	return "javascript"
}

// codeHarness wraps a script for all items or each item. The script is a
// function body; __items, __nodeItems and __paired come in as variables.
func codeHarness(code string, each bool) string {
	var b strings.Builder
	b.WriteString("(function () {\n")
	b.WriteString(`var __all = __items, $input = {all: function () { return __all; }, first: function () { return __all[0]; }, last: function () { return __all[__all.length - 1]; }, item: undefined};
var __nodesAt = function (i) {
	var o = {};
	for (var k in __nodeItems) {
		var n = __nodeItems[k], p = __paired[i] ? __paired[i][k] : undefined;
		o[k] = {ran: n.ran || p !== undefined, items: n.items, paired: p};
	}
	return o;
};
`)
	b.WriteString(secretsHelper + "\n" + ifEmptyHelper + "\n" + binaryHelper + "\n")
	fn := "(function ($json, $itemIndex, item, items, __nodes, $binary) {\n" + nodeHelper + "\n" + code + "\n})"
	if each {
		b.WriteString("var __fn = " + fn + ", __res = [];\n")
		b.WriteString("for (var __i = 0; __i < __all.length; __i++) { $input.item = __all[__i]; __res.push(__fn(__all[__i].json, __i, __all[__i], __all, __nodesAt(__i), __binaryFor(__i))); }\n")
		b.WriteString("return JSON.stringify(__res);\n")
	} else {
		b.WriteString("$input.item = __all[0];\n")
		b.WriteString("var __r = " + fn + "(__all.length ? __all[0].json : {}, 0, __all[0], __all, __nodesAt(0), __binaryFor(0));\n")
		b.WriteString("return __r === undefined ? null : JSON.stringify(__r);\n")
	}
	b.WriteString("})()")
	return b.String()
}

// checkCode compiles a script.
func checkCode(code string, each bool) error {
	if len(code) > maxCodeLength {
		return fmt.Errorf("keep scripts under %d characters", maxCodeLength)
	}
	if secretsUse.MatchString(code) {
		return errors.New("secrets are never readable from scripts; give an HTTP Request node a Credential instead")
	}
	if _, err := goja.Compile("code", codeHarness(code, each), true); err != nil {
		return fmt.Errorf("the script does not compile: %s", firstLine(err.Error()))
	}
	return nil
}

func (codeNode) checkJS(n *Node, problem func(string, ...any)) {
	code := paramString(n, "code")
	if strings.TrimSpace(code) == "" {
		problem("write the script")
		return
	}
	checkOption(n, "run", []string{"all", "each"}, problem)
	if err := checkCode(code, paramString(n, "run") == "each"); err != nil {
		problem("%v", err)
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxCodeTimeout) {
		problem("a script runs for 1 to %d seconds", maxCodeTimeout)
	}
}

// runJS runs a Code node's script.
func (c *NodeCall) runJS(ctx context.Context) ([][]Item, error) {
	code := paramString(c.Node, "code")
	each := paramString(c.Node, "run") == "each"
	timeout := defaultCodeTimeout * time.Second
	if t, ok := num(c.Node.Parameters["timeout"]); ok {
		timeout = time.Duration(min(max(int(t), 1), maxCodeTimeout)) * time.Second
	}
	// Per item, the engine gives each run its one item.
	items := c.All
	if c.perItem {
		items = c.input0()
	}
	if items == nil {
		items = []Item{}
	}
	s := c.scope(0)
	vars := s.vars(code)
	delete(vars, "__input")
	delete(vars, "__item")
	delete(vars, "__nodes")
	vars["__items"] = items
	// $() and $node: every node's items once, and per item the items its
	// item came from.
	nodeItems, paired := map[string]any{}, make([]map[string]any, len(items))
	if usesNodes(code) {
		all := computedNode.MatchString(code)
		for _, name := range s.NodeNames {
			if !all && !strings.Contains(code, name) {
				continue
			}
			n := map[string]any{"ran": false}
			if out, ok := s.Nodes(name); ok {
				n["ran"], n["items"] = true, out
			}
			nodeItems[name] = n
		}
		for i := range items {
			if !each && i > 0 {
				break
			}
			si := c.scope(i)
			for name := range nodeItems {
				if it, ok := si.Paired(name); ok {
					if paired[i] == nil {
						paired[i] = map[string]any{}
					}
					paired[i][name] = it
				}
			}
		}
	}
	vars["__nodeItems"], vars["__paired"] = nodeItems, paired

	var logs []string
	var logMu sync.Mutex
	files := c.scriptFiles(ctx, items)
	raw, err := runScript(ctx, codeHarness(code, each), vars, s.Zone, timeout, files.natives(), func(line string) {
		logMu.Lock()
		defer logMu.Unlock()
		if len(logs) < maxConsoleLines {
			if len(line) > maxConsoleLine {
				line = line[:maxConsoleLine] + "…"
			}
			logs = append(logs, line)
		} else if len(logs) == maxConsoleLines {
			logs = append(logs, "(further console output dropped)")
		}
	})
	for _, l := range logs {
		c.Logf("console: %s", l)
	}
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return one([]Item{}), nil
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, errors.New("the script returned something that is not JSON")
	}
	if !each {
		out, err := codeItems(v, -1)
		if err == nil {
			err = files.check(out)
		}
		if err != nil {
			return nil, err
		}
		return one(out), nil
	}
	results, _ := v.([]any)
	out := []Item{}
	for i, r := range results {
		got, err := codeItems(r, i)
		if err == nil {
			err = files.check(got)
		}
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		out = append(out, got...)
	}
	return one(out), nil
}

// codeItems turns what a script returned into items: an item ({json,
// pairedItem?}), an object, or a list of either; nothing is no items.
// Items from a per-item run pair with that item.
func codeItems(v any, from int) ([]Item, error) {
	var list []any
	switch x := v.(type) {
	case nil:
		return []Item{}, nil
	case []any:
		list = x
	case map[string]any:
		list = []any{x}
	default:
		return nil, fmt.Errorf("the script returned %s; return an object, an item or a list of them", describe(v))
	}
	out := make([]Item, 0, len(list))
	for k, e := range list {
		obj, ok := e.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("entry %d is %s; return objects or items ({json: {...}})", k, describe(e))
		}
		it := Item{JSON: obj}
		if j, ok := obj["json"].(map[string]any); ok {
			it = Item{JSON: j}
			if p, ok := obj["pairedItem"]; ok {
				it.PairedItem = pairsOf(p)
			}
			if b, ok := obj["binary"].(map[string]any); ok && len(b) > 0 {
				raw, _ := json.Marshal(b)
				if json.Unmarshal(raw, &it.Binary) != nil {
					return nil, fmt.Errorf("entry %d's binary is not files by name", k)
				}
			}
		}
		if from >= 0 && it.PairedItem == nil {
			it.PairedItem = []Pair{{Item: from}}
		}
		out = append(out, it)
	}
	return out, nil
}

// pairsOf reads a returned pairedItem: an index, {item}, or a list.
func pairsOf(v any) []Pair {
	switch x := v.(type) {
	case float64:
		return []Pair{{Item: int(x)}}
	case map[string]any:
		if n, ok := num(x["item"]); ok {
			in, _ := num(x["input"])
			return []Pair{{Item: int(n), Input: int(in)}}
		}
	case []any:
		var out []Pair
		for _, e := range x {
			out = append(out, pairsOf(e)...)
		}
		return out
	}
	return nil
}

// runScript runs src, a program whose value is JSON text, with vars as
// globals and console.log reporting through log. It is interrupted at the
// timeout, when ctx ends, or when Core's heap grows by codeMaxHeap.
func runScript(ctx context.Context, src string, vars map[string]any, zone string, timeout time.Duration, natives map[string]any, log func(string)) (string, error) {
	if exprStuck.Load() >= exprMaxStuck {
		return "", errors.New("not run: too many earlier scripts and expressions are still running")
	}
	limit, err := exprLimitProg()
	if err != nil {
		return "", err
	}
	prog, err := goja.Compile("code", src, true)
	if err != nil {
		return "", fmt.Errorf("the script does not compile: %s", firstLine(err.Error()))
	}
	select {
	case codeSlots <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(exprMaxStack)
	done := make(chan exprOut, 1)
	go func() {
		defer func() { <-codeSlots }()
		defer func() {
			if p := recover(); p != nil {
				done <- exprOut{err: fmt.Errorf("failed: %v", p)}
			}
		}()
		done <- setupScript(vm, limit, prog, vars, zone, natives, log)
	}()
	out, reason := watchScript(ctx, vm, done, timeout)
	if reason != "" {
		return "", errors.New(reason)
	}
	if out.err != nil {
		var interrupted *goja.InterruptedError
		if errors.As(out.err, &interrupted) {
			return "", errors.New(scriptInterrupt(interrupted.Value(), timeout))
		}
		var stack *goja.StackOverflowError
		if errors.As(out.err, &stack) {
			return "", fmt.Errorf("the script's calls nest more than %d deep", exprMaxStack)
		}
		var ex *goja.Exception
		if errors.As(out.err, &ex) {
			msg := ex.Value().String()
			if line := scriptLine(ex); line != "" {
				msg += " (" + line + ")"
			}
			return "", errors.New(msg)
		}
		return "", out.err
	}
	if len(out.raw) > exprMaxResult {
		return "", fmt.Errorf("the script returned over %d MiB", exprMaxResult>>20)
	}
	return string(out.raw), nil
}

// scriptLine is where in the script an exception was thrown.
func scriptLine(ex *goja.Exception) string {
	for _, f := range ex.Stack() {
		p := f.Position()
		if p.Filename == "code" && p.Line > 0 {
			// The harness puts the script after its own lines.
			if l := p.Line - harnessLines; l > 0 {
				return fmt.Sprintf("line %d", l)
			}
		}
	}
	return ""
}

// harnessLines is how many lines codeHarness puts before the script.
var harnessLines = strings.Count(codeHarness("\x00", false)[:strings.Index(codeHarness("\x00", false), "\x00")], "\n")

func setupScript(vm *goja.Runtime, limit, prog *goja.Program, vars map[string]any, zone string, natives map[string]any, log func(string)) exprOut {
	lv, err := vm.RunProgram(limit)
	if err != nil {
		return exprOut{err: err}
	}
	lf, _ := goja.AssertFunction(lv)
	if _, err = lf(goja.Undefined(), vm.ToValue(exprMaxString), vm.ToValue(exprPrimLen(vm)), vm.ToValue(exprMaxArray)); err != nil {
		return exprOut{err: err}
	}
	if err = installDates(vm, zone); err != nil {
		return exprOut{err: err}
	}
	console := vm.NewObject()
	print := func(call goja.FunctionCall) goja.Value {
		parts := make([]string, len(call.Arguments))
		for i, a := range call.Arguments {
			if s, ok := a.Export().(string); ok {
				parts[i] = s
				continue
			}
			b, err := json.Marshal(a.Export())
			if err != nil {
				parts[i] = a.String()
			} else {
				parts[i] = string(b)
			}
		}
		line := strings.Join(parts, " ")
		if !utf8.ValidString(line) {
			line = strings.ToValidUTF8(line, "?")
		}
		log(line)
		return goja.Undefined()
	}
	for _, name := range []string{"log", "info", "warn", "error", "debug"} {
		_ = console.Set(name, print)
	}
	_ = vm.Set("console", console)
	for name, f := range natives {
		_ = vm.Set(name, f)
	}
	b, err := json.Marshal(vars)
	if err != nil {
		return exprOut{err: fmt.Errorf("the script's data is not JSON: %w", err)}
	}
	if len(b) > exprMaxVars {
		return exprOut{err: fmt.Errorf("the data the script sees is over %d MiB", exprMaxVars>>20)}
	}
	set, err := exprSetVars()
	if err != nil {
		return exprOut{err: err}
	}
	if err = vm.Set("__vars", string(b)); err != nil {
		return exprOut{err: err}
	}
	if _, err = vm.RunProgram(set); err != nil {
		return exprOut{err: err}
	}
	v, err := vm.RunProgram(prog)
	if err != nil {
		return exprOut{err: err}
	}
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return exprOut{}
	}
	return exprOut{raw: []byte(v.String())}
}

// watchScript waits for a script like watch does for an expression, with
// the script's own deadline and heap allowance, and ctx.
func watchScript(ctx context.Context, vm *goja.Runtime, done chan exprOut, timeout time.Duration) (exprOut, string) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	tick := time.NewTicker(exprHeapCheck)
	defer tick.Stop()
	base := heapBytes()
	reason := ""
	for reason == "" {
		select {
		case out := <-done:
			return out, ""
		case <-ctx.Done():
			reason = "cancelled"
		case <-timer.C:
			reason = interruptTime
		case <-tick.C:
			if heapBytes() > base+codeMaxHeap {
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
		return exprOut{}, scriptInterrupt(reason, timeout)
	}
}

func scriptInterrupt(reason any, timeout time.Duration) string {
	switch reason {
	case interruptMemory:
		return fmt.Sprintf("the script used too much memory (Core's heap grew by over %d MiB while it ran)", codeMaxHeap>>20)
	case "cancelled":
		return "the script was stopped: the run was cancelled or timed out"
	}
	return fmt.Sprintf("the script took over %s", timeout)
}
