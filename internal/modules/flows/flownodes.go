package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func init() {
	for _, t := range []NodeType{stopNode{}, loopNode{}} {
		registerNode(t)
	}
}

// --- Wait ----------------------------------------------------------------

// waitNode waits, then passes its items on. Short waits stay in memory;
// longer ones suspend the run, which resumes on another execution when
// the wait is over or its resume URL is called (waits.go).
type waitNode struct{}

var (
	waitModes = []string{"interval", "until", "webhook"}
	waitUnits = map[string]float64{"seconds": 1, "minutes": 60, "hours": 3600, "days": 86400}
)

// inMemoryWait is the longest wait a run holds its execution for.
const inMemoryWait = 60 * time.Second

func (waitNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.wait", Version: 1, Title: "Wait", Group: "flow", Mode: "once", Icon: "hourglass", Docs: "flow-nodes/wait.md",
		Description: "Waits for a time, until a date, or until its resume URL is called, up to 30 days, then passes its items on.",
		Parameters: []ParamSpec{
			{Name: "resume", Label: "Resume", Type: "options", Options: waitModes, Default: "interval", Description: "After a time, at a date and time, or when $execution.resumeUrl is called."},
			{Name: "amount", Label: "Wait", Type: "number", Default: 1, ShowWhen: show("resume", "interval")},
			{Name: "unit", Label: "Unit", Type: "options", Options: []string{"seconds", "minutes", "hours", "days"}, Default: "seconds", ShowWhen: show("resume", "interval")},
			{Name: "until", Label: "Until", Type: "string", ShowWhen: show("resume", "until"), Description: "An ISO 8601 date and time, such as {{ $json.sendAt }}; the Flow's time zone when it has no offset."},
			{Name: "timeout", Label: "Time out after (seconds)", Type: "number", ShowWhen: show("resume", "webhook"), Description: "Carry on without a call after this long; at most 30 days, the default."},
		}}
}
func (waitNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (waitNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "resume", waitModes, problem)
	if v, ok := n.Parameters["seconds"].(float64); ok && (v < 0 || v > maxApprovalWait) {
		problem("wait 0 to 30 days")
	}
	if u := paramString(n, "unit"); u != "" && waitUnits[u] == 0 {
		problem("wait in seconds, minutes, hours or days")
	}
	if a, ok := n.Parameters["amount"].(float64); ok {
		if s := a * max(waitUnits[optionOr(n, "unit", "seconds")], 1); s < 0 || s > maxApprovalWait {
			problem("wait 0 to 30 days")
		}
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 0 || t > maxApprovalWait) {
		problem("time out after at most 30 days")
	}
	if optionOr(n, "resume", "interval") == "until" && paramString(n, "until") == "" {
		problem("give the date and time to wait until")
	}
}

// waitSeconds is an interval wait's length: amount in unit, or the
// seconds parameter nodes saved before units have.
func waitSeconds(p map[string]any) (float64, error) {
	if _, ok := p["amount"]; !ok {
		if s, ok := num(p["seconds"]); ok {
			return s, nil
		}
	}
	a, ok := num(p["amount"])
	if !ok {
		return 0, fmt.Errorf("the time to wait is %s, not a number", describe(p["amount"]))
	}
	unit := str(p["unit"])
	if unit == "" {
		unit = "seconds"
	}
	return a * waitUnits[unit], nil
}

func (waitNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	mode := str(p["resume"])
	if mode == "" {
		mode = "interval"
	}
	pass := func() ([][]Item, error) {
		c.passLegacy()
		return one(c.input0()), nil
	}
	var due time.Time
	switch mode {
	case "interval":
		seconds, err := waitSeconds(p)
		if err != nil {
			return nil, err
		}
		seconds = min(max(seconds, 0), maxApprovalWait)
		due = time.Now().Add(time.Duration(seconds * float64(time.Second)))
	case "until":
		zone := exprZone(c.r.zone())
		if zone == nil {
			zone = time.UTC
		}
		var ok bool
		if due, ok = parseDate(str(p["until"]), zone); !ok {
			if ms, isNum := num(p["until"]); isNum {
				due, ok = time.UnixMilli(int64(ms)), true
			}
		}
		if !ok {
			return nil, fmt.Errorf("%s is not a date and time", describe(p["until"]))
		}
		if time.Until(due) > maxApprovalWait*time.Second {
			return nil, errors.New("wait at most 30 days")
		}
	case "webhook":
		timeout, _ := num(p["timeout"])
		if timeout <= 0 || timeout > maxApprovalWait {
			timeout = maxApprovalWait
		}
		payload, err := c.r.timedWait(ctx, c, "webhook", time.Now().Add(time.Duration(timeout)*time.Second))
		if err != nil {
			return nil, err
		}
		c.passLegacy()
		out := make([]Item, len(c.All))
		for i, it := range c.All {
			out[i] = cloneItem(it)
			out[i].JSON["resume"] = payload
		}
		return one(out), nil
	default:
		return nil, fmt.Errorf("unknown resume mode %q", mode)
	}
	if left := time.Until(due); left <= inMemoryWait && !c.r.hasWait(ctx, c) {
		if left > 0 {
			c.Logf("waiting %s.", left.Round(time.Second))
			c.r.note(c.Path, "waited "+left.Round(time.Second).String())
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(left):
			}
		}
		return pass()
	}
	if _, err := c.r.timedWait(ctx, c, "timer", due); err != nil {
		return nil, err
	}
	return pass()
}

// --- Stop and Error ------------------------------------------------------

// stopNode fails the run on purpose.
type stopNode struct{}

func (stopNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.stopAndError", Version: 1, Title: "Stop and Error", Group: "flow", Mode: "once", Icon: "octagon-x", Docs: "flow-nodes/stop-and-error.md",
		Description: "Fails the run with a message or an error object; failure handlers and the On Failure trigger run as usual.",
		Parameters: []ParamSpec{
			{Name: "errorType", Label: "Error", Type: "options", Options: []string{"message", "object"}, Default: "message"},
			{Name: "message", Label: "Message", Type: "string", ShowWhen: show("errorType", "message"), Description: "Such as Order {{ $json.id }} has no address."},
			{Name: "object", Label: "Error object", Type: "expression", ShowWhen: show("errorType", "object"), Description: "An expression giving an object with a message, such as {{ { message: 'Out of stock', code: 409 } }}."},
		}}
}
func (stopNode) Ports(*Node) ([]string, []string) { return mainHandle, nil }
func (stopNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "errorType", []string{"message", "object"}, problem)
	switch optionOr(n, "errorType", "message") {
	case "message":
		if strings.TrimSpace(paramString(n, "message")) == "" {
			problem("write the error message")
		}
	case "object":
		if !strings.Contains(paramString(n, "object"), "{{") {
			problem("write the error object as an expression")
		}
	}
}

// stoppedError is the error a Stop and Error node raises.
type stoppedError struct {
	message string
	object  map[string]any
}

func (e *stoppedError) Error() string { return e.message }

func (stopNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	if optionOr(c.Node, "errorType", "message") == "object" {
		obj, ok := p["object"].(map[string]any)
		if !ok {
			return nil, &stoppedError{message: str(p["object"])}
		}
		msg := str(obj["message"])
		if msg == "" {
			b, _ := json.Marshal(obj)
			msg = string(b)
		}
		return nil, &stoppedError{message: msg, object: obj}
	}
	return nil, &stoppedError{message: strings.TrimSpace(str(p["message"]))}
}

// --- Loop Over Items -----------------------------------------------------

// loopNode runs the nodes after its loop output once per batch of its
// items. Those nodes connect back to its back input; once every batch is
// done, it sends what came back on its done output (graphloop.go).
type loopNode struct{}

const loopType = "core.loop"

func (loopNode) Spec() NodeSpec {
	return NodeSpec{Type: loopType, Version: 1, Title: "Loop Over Items", Group: "flow", Mode: "once", Icon: "repeat", Docs: "flow-nodes/loop-over-items.md",
		Description: "Splits items into batches and runs the nodes on its Loop output once per batch; connect the last of them back to its Back input. When every batch is done, everything that came back goes out on Done.",
		Parameters: []ParamSpec{
			{Name: "batchSize", Label: "Batch size", Type: "number", Default: 1, Required: true, Description: "Items per pass, 1 to 10,000."},
		}}
}
func (loopNode) Ports(*Node) ([]string, []string) {
	return []string{"main", "back"}, []string{"loop", "done"}
}
func (loopNode) Check(n *Node, problem func(string, ...any)) {
	if v, ok := n.Parameters["batchSize"].(float64); ok && (v < 1 || v > maxNodeItems) {
		problem("a batch is 1 to %d items", maxNodeItems)
	}
}

func (loopNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	size := 1
	if f, ok := num(p["batchSize"]); ok {
		size = min(max(int(f), 1), maxNodeItems)
	}
	st := c.r.loopOf(c.Path)
	if st == nil || st.Done {
		items := c.input0()
		st = &loopState{Items: make([]Item, len(items))}
		for i, it := range items {
			st.Items[i] = Item{JSON: it.JSON, Binary: it.Binary, PairedItem: []Pair{{Item: i}}}
		}
	} else {
		// What came back from the last batch, paired to that batch's items.
		back := []Item{}
		if len(c.Inputs) > 1 {
			back = c.Inputs[1]
		}
		for i, it := range back {
			o := Item{JSON: it.JSON, Binary: it.Binary}
			switch {
			case len(back) == st.Last:
				o.PairedItem = []Pair{{Item: st.Pos - st.Last + i}}
			default:
				for k := st.Pos - st.Last; k < st.Pos; k++ {
					o.PairedItem = append(o.PairedItem, Pair{Item: k})
				}
			}
			st.Results = append(st.Results, o)
		}
		if len(st.Results) > maxNodeItems {
			return nil, fmt.Errorf("the loop gathered more than %d items", maxNodeItems)
		}
	}
	if st.Pass >= maxLoopPasses && st.Pos < len(st.Items) {
		return nil, fmt.Errorf("a loop runs at most %d passes", maxLoopPasses)
	}
	if st.Pos < len(st.Items) {
		end := min(st.Pos+size, len(st.Items))
		batch := append([]Item{}, st.Items[st.Pos:end]...)
		st.Last, st.Pos = end-st.Pos, end
		st.Pass++
		c.r.setLoop(c.Path, st)
		c.r.note(c.Path, fmt.Sprintf("pass %d: items %d to %d of %d", st.Pass, end-st.Last+1, end, len(st.Items)))
		return [][]Item{batch, {}}, nil
	}
	st.Done = true
	c.r.setLoop(c.Path, st)
	c.r.note(c.Path, fmt.Sprintf("done after %d passes", st.Pass))
	return [][]Item{{}, st.Results}, nil
}
