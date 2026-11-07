package flows

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"wemanageit/internal/modules/flows/llm"
)

// An AI Agent can reply as JSON of a schema (docs/FLOWS-AI.md, JSON
// replies), on every provider: with the provider's own structured output
// where it has it, else with a final_answer tool whose input is the reply,
// else by asking in the system prompt. Whichever way, Core checks the
// reply against the schema and asks once more when it does not fit.
//
// A run can also have a token budget of its own, over every tool round;
// it stops cleanly, before the call that would pass it.

// agentJSONModes are the ways to ask for a JSON reply.
var agentJSONModes = []string{"auto", "native", "tool", "prompt"}

// finalTool is the tool a model calls with its reply in tool mode.
const finalTool = "final_answer"

// agentJSON is how one agent run asks for its JSON reply.
type agentJSON struct {
	schema map[string]any
	// mode is native, tool or prompt; auto is resolved when the run
	// starts and moves from native to tool if the provider refuses the
	// schema.
	mode string
	auto bool
	// tool is the final tool's name; wrapped says its input is
	// {value: reply}, for schemas of a reply that is not an object.
	tool    string
	wrapped bool
}

// nativeJSONProviders take a JSON schema for the reply with tools.
var nativeJSONProviders = map[string]bool{"ai_anthropic": true, "ai_openai": true, "ai_gemini": true, "ai_xai": true, "ai_mistral": true}

// newAgentJSON is the JSON reply settings of an agent run's parameters,
// or nil for a text reply. mode is the run's earlier choice when it is
// resumed.
func newAgentJSON(p map[string]any, am *aiModel, taken map[string]bool, mode string) (*agentJSON, error) {
	if str(p["output"]) != "json" {
		return nil, nil
	}
	if err := checkReplySchema(p["schema"]); err != nil {
		return nil, err
	}
	aj := &agentJSON{schema: p["schema"].(map[string]any), tool: finalTool}
	for taken[aj.tool] {
		aj.tool = "_" + aj.tool
	}
	asked := orName(str(p["jsonMode"]), "auto")
	aj.auto = asked == "auto"
	switch {
	case mode != "":
		aj.mode = mode
	case aj.auto && nativeJSONProviders[am.provider]:
		aj.mode = "native"
	case aj.auto:
		aj.mode = "tool"
	default:
		aj.mode = asked
	}
	t := schemaTypes(aj.schema["type"])
	aj.wrapped = !(len(t) == 1 && t[0] == "object")
	return aj, nil
}

// apply sets a request up for the reply: system is the node's own prompt
// and defs its tools.
func (aj *agentJSON) apply(req *llm.Request, system string, defs []llm.Tool) {
	req.System, req.Tools, req.JSONSchema = system, defs, nil
	switch aj.mode {
	case "native":
		req.JSONSchema = aj.schema
	case "tool":
		schema := aj.schema
		if aj.wrapped {
			schema = map[string]any{"type": "object", "properties": map[string]any{"value": aj.schema}, "required": []any{"value"}}
		}
		req.Tools = append(append([]llm.Tool{}, defs...), llm.Tool{Name: aj.tool,
			Description: "Give your final answer. Call this once you have it, instead of replying with text; its input is the answer.", Schema: schema})
		req.System = joinPrompt(system, fmt.Sprintf("When you have the final answer, call the %s tool with it. Do not reply with text.", aj.tool))
	case "prompt":
		req.System = joinPrompt(system, "Reply with only a JSON value that fits this JSON schema, with no other text and no code fence:\n"+compactJSON(aj.schema))
	}
}

func joinPrompt(a, b string) string {
	if strings.TrimSpace(a) == "" {
		return b
	}
	return a + "\n\n" + b
}

// fromText reads and checks a text reply.
func (aj *agentJSON) fromText(text string) (any, error) {
	v, err := parseJSONReply(text)
	if err != nil {
		return nil, err
	}
	return v, checkJSONSchema(aj.schema, v)
}

// fromTool reads and checks the final tool's input.
func (aj *agentJSON) fromTool(input json.RawMessage) (any, error) {
	var v any
	if len(strings.TrimSpace(string(input))) == 0 {
		input = json.RawMessage("{}")
	}
	if err := json.Unmarshal(input, &v); err != nil {
		return nil, errors.New("the answer is not JSON")
	}
	if aj.wrapped {
		obj, _ := v.(map[string]any)
		val, ok := obj["value"]
		if !ok {
			return nil, &schemaError{"$", "give the answer as value"}
		}
		v = val
	}
	return v, checkJSONSchema(aj.schema, v)
}

// finalCall is the final tool's call in a message, if there is one.
func (aj *agentJSON) finalCall(m llm.Message) (llm.Part, bool) {
	if aj == nil || aj.mode != "tool" || m.Role != "assistant" {
		return llm.Part{}, false
	}
	for _, c := range m.ToolCalls() {
		if c.Name == aj.tool {
			return c, true
		}
	}
	return llm.Part{}, false
}

// retryText asks the model for its reply again.
func (aj *agentJSON) retryText(err error) string {
	if aj.mode == "tool" {
		return fmt.Sprintf("Your answer does not fit the schema: %v. Call %s again with an answer that fits it.", err, aj.tool)
	}
	return fmt.Sprintf("Your reply does not fit the schema: %v. Reply again with only JSON that fits this schema:\n%s", err, compactJSON(aj.schema))
}

// refusesSchema says a provider turned down the request for its JSON
// schema, so auto mode asks with the final tool instead.
func refusesSchema(err error) bool {
	var e *llm.Error
	return errors.As(err, &e) && (e.Status == 400 || e.Status == 422)
}

// --- Token budget -------------------------------------------------------

// errTokenBudget is an agent run stopped by its own token budget.
var errTokenBudget = errors.New("token budget reached")

// agentBudget is a run's token budget; 0 is none.
type agentBudget struct {
	in, out int64
}

func budgetOf(p map[string]any) agentBudget {
	var b agentBudget
	if v, ok := num(p["maxInputTokens"]); ok && v > 0 {
		b.in = int64(v)
	}
	if v, ok := num(p["maxOutputTokens"]); ok && v > 0 {
		b.out = int64(v)
	}
	return b
}

// inputOf counts every input token, cached or not.
func inputOf(u llm.Usage) int64 { return u.Input + u.CacheRead + u.CacheWrite }

// budgetError stops a run at its budget, with what it used; the error
// output item carries the usage.
type budgetError struct {
	msg   string
	usage map[string]any
}

func (e *budgetError) Error() string           { return e.msg }
func (e *budgetError) Is(target error) bool    { return target == errTokenBudget }
func (e *budgetError) Details() map[string]any { return map[string]any{"usage": e.usage} }

// check refuses the next call once the run has used its budget.
func (b agentBudget) check(t *aiTally) error {
	t.mu.Lock()
	in, out, calls := inputOf(t.usage), t.usage.Output, t.calls
	t.mu.Unlock()
	switch {
	case b.in > 0 && in >= b.in:
		return &budgetError{fmt.Sprintf("%v: the agent used %d input tokens of its budget of %d, over %d model calls, before it finished", errTokenBudget, in, b.in, calls), t.usageJSON()}
	case b.out > 0 && out >= b.out:
		return &budgetError{fmt.Sprintf("%v: the agent used %d output tokens of its budget of %d, over %d model calls, before it finished", errTokenBudget, out, b.out, calls), t.usageJSON()}
	}
	return nil
}

// clamp keeps the next reply within what is left of the output budget.
func (b agentBudget) clamp(req *llm.Request, t *aiTally, maxTokens int) {
	req.MaxTokens = maxTokens
	if b.out <= 0 {
		return
	}
	t.mu.Lock()
	left := b.out - t.usage.Output
	t.mu.Unlock()
	if left > 0 && (req.MaxTokens == 0 || int64(req.MaxTokens) > left) {
		req.MaxTokens = int(left)
	}
}

// budgetJSON is the budget as the item's usage shows it.
func (b agentBudget) json() map[string]any {
	out := map[string]any{}
	if b.in > 0 {
		out["inputTokens"] = b.in
	}
	if b.out > 0 {
		out["outputTokens"] = b.out
	}
	return out
}

// taken are the names of an agent's tools.
func taken(defs []llm.Tool) map[string]bool {
	out := make(map[string]bool, len(defs))
	for _, d := range defs {
		out[d.Name] = true
	}
	return out
}
