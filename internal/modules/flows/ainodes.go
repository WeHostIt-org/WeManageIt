package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// The AI nodes (docs/FLOWS-AI.md): LLM Call asks a model once per item;
// AI Agent runs a model in a loop with tools (other nodes, and MCP
// servers' tools), conversation memory and streaming. Both reach the
// model with a workspace Credential of a provider type (bring your own
// key), whose key Core adds at egress; every call counts against the
// workspace's AI usage limits.

func init() {
	for _, t := range []NodeType{llmNode{}, agentNode{}, mcpNode{}} {
		registerNode(t)
	}
}

var efforts = []string{"", "low", "medium", "high", "xhigh", "max"}

// modelCredential is the AI nodes' Credential slot.
var modelCredential = CredentialSlot{Name: "credential", Label: "Model Credential", Types: llm.ChatProviderNames(), Required: true}

// modelParams are the model settings both AI nodes take.
func modelParams() []ParamSpec {
	return []ParamSpec{
		{Name: "model", Label: "Model", Type: "string", Required: true, Default: "claude-sonnet-5-5",
			Description: "The provider's model name: claude-sonnet-5-5 suits most agents, claude-opus-5-5 hard reasoning and claude-haiku-5-5 cheap classification."},
		{Name: "effort", Label: "Effort", Type: "options", Options: efforts,
			Description: "For Claude models: how much thinking to spend. Empty is the model's default."},
		{Name: "maxTokens", Label: "Max reply tokens", Type: "number", Description: "Empty is 16,000."},
		{Name: "temperature", Label: "Temperature", Type: "number",
			Description: "For providers that take one; never sent to Claude models, which reject it."},
		{Name: "webSearch", Label: "Web Search", Type: "boolean",
			Description: "Lets the model search the web with its provider's own search: Anthropic, OpenAI, xAI and Gemini. The pages it cites are in sources, and the provider charges for each search."},
		{Name: "webSearches", Label: "Searches per reply", Type: "number", ShowWhen: show("webSearch", true),
			Description: "The most searches in one reply, for Anthropic and OpenAI. Empty is 5."},
		{Name: "searchDomains", Label: "Search only these domains", Type: "fieldList", ShowWhen: show("webSearch", true),
			Description: "Such as example.com. Gemini takes none."},
		{Name: "blockDomains", Label: "Never search these domains", Type: "fieldList", ShowWhen: show("webSearch", true),
			Description: "For Anthropic and xAI. Use this list or the other, not both."},
	}
}

func checkModelParams(n *Node, problem func(string, ...any)) {
	if m := strings.TrimSpace(paramString(n, "model")); m == "" && n.Parameters["model"] != nil {
		problem("choose a model")
	}
	checkOption(n, "effort", efforts, problem)
	if v, ok := n.Parameters["maxTokens"].(float64); ok && (v < 1 || v > 128000) {
		problem("max reply tokens is 1 to 128,000")
	}
	if v, ok := n.Parameters["temperature"].(float64); ok && (v < 0 || v > 2) {
		problem("temperature is 0 to 2")
	}
	if on, _ := n.Parameters["webSearch"].(bool); on {
		if v, ok := n.Parameters["webSearches"].(float64); ok && (v < 1 || v > 50) {
			problem("allow 1 to 50 web searches per reply")
		}
		if len(stringList(n.Parameters["searchDomains"])) > 0 && len(stringList(n.Parameters["blockDomains"])) > 0 {
			problem("list the domains to search or the ones to leave out, not both")
		}
	}
}

// aiModel is the model a node run calls.
type aiModel struct {
	model    llm.Model
	provider string // the Credential type, such as ai_anthropic
	name     string
	api      string
	// user is the person the call is made for (the run's actor), and
	// endpoint the address the Credential sends to, for the AI policy.
	user     string
	endpoint string
	// base is the Credential's own base URL, for image models.
	base string
}

// chatModel opens the node's model with its Credential: requests go
// through the Credentials service, which adds the key.
func (c *NodeCall) chatModel(ctx context.Context, p map[string]any) (*aiModel, error) {
	info, err := c.Credential(ctx, "credential")
	if err != nil {
		return nil, err
	}
	prov, ok := llm.ProviderOf(info.Type)
	if !ok {
		return nil, fmt.Errorf("the Credential %s is a %s, not a model provider's", info.Name, info.Type)
	}
	name := strings.TrimSpace(str(p["model"]))
	doer := llm.DoerFunc(func(req *http.Request) (*http.Response, error) { return c.modelHTTP(req.Context(), "credential", req) })
	model, err := llm.New(prov, info.BaseURL, name, doer)
	if err != nil {
		return nil, err
	}
	return &aiModel{model: model, provider: prov.Name, name: name, api: prov.API, user: c.r.actor.ID, endpoint: endpointOf(prov, info.BaseURL)}, nil
}

// endpointOf is the address a Credential's calls go to.
func endpointOf(prov llm.Provider, base string) string {
	if base = strings.TrimSpace(base); base != "" {
		return base
	}
	return prov.BaseURL
}

// aiTally is what one node run's model calls used.
type aiTally struct {
	mu       sync.Mutex
	calls    int
	usage    llm.Usage
	micros   int64
	unpriced bool
}

func (t *aiTally) add(u llm.Usage, micros int64, priced bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls++
	t.usage.Add(u)
	t.micros += micros
	t.unpriced = t.unpriced || !priced
}

// usageJSON is a tally as items show it.
func (t *aiTally) usageJSON() map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := map[string]any{"calls": t.calls, "inputTokens": t.usage.Input, "outputTokens": t.usage.Output,
		"cacheReadTokens": t.usage.CacheRead, "cacheWriteTokens": t.usage.CacheWrite}
	if t.usage.WebSearches > 0 {
		out["webSearches"] = t.usage.WebSearches
	}
	if !t.unpriced {
		out["costUsd"] = float64(t.micros) / 1e6
	}
	return out
}

// aiCall makes one model call within the workspace's AI usage limits and
// counts what it used. Providers' rate limits and outages are retried.
func (c *NodeCall) aiCall(ctx context.Context, am *aiModel, req llm.Request, tally *aiTally) (llm.Response, error) {
	res, err := c.r.m.modelCall(ctx, c.r.p.WorkspaceID, c.r.p.FlowID, am, req, tally, c.Logf)
	return res, err
}

// maxPauses is how often a turn the provider paused in the middle of its
// own tool calls is carried on.
const maxPauses = 8

// modelCall is a model's whole turn: turns that the provider pauses while
// it searches the web are carried on, each part a call of its own.
func (m *Module) modelCall(ctx context.Context, workspace, flowID string, am *aiModel, req llm.Request, tally *aiTally, logf func(string, ...any)) (llm.Response, error) {
	res, err := m.modelCallOnce(ctx, workspace, flowID, am, req, tally, logf)
	base := req.Messages
	for i := 0; err == nil && res.StopReason == llm.StopPause; i++ {
		if i == maxPauses {
			return res, fmt.Errorf("%s kept pausing its web searches; ask for less in one turn", am.name)
		}
		req.Messages = append(slices.Clone(base), res.Message)
		var next llm.Response
		if next, err = m.modelCallOnce(ctx, workspace, flowID, am, req, tally, logf); err != nil {
			return next, err
		}
		next.Message.Content = append(slices.Clone(res.Message.Content), next.Message.Content...)
		next.Sources = llm.MergeSources(res.Sources, next.Sources)
		next.Usage.Add(res.Usage)
		res = next
	}
	return res, err
}

// modelCallOnce makes one model call for a workspace (and Flow, when there is
// one) within its AI usage limits, retrying rate limits and outages, and
// counts what it used, in tally when given.
func (m *Module) modelCallOnce(ctx context.Context, workspace, flowID string, am *aiModel, req llm.Request, tally *aiTally, logf func(string, ...any)) (llm.Response, error) {
	// Every provider's client leaves retries to this loop, so the policy
	// is asked before each attempt.
	const tries = 3
	var res llm.Response
	var err error
	release := func() {}
	defer func() { release() }()
	for attempt := 1; attempt <= tries; attempt++ {
		// The policy and limits are asked before every attempt: a retry
		// after the kill switch went on, or a limit was reached, never goes.
		release()
		release = func() {}
		callCtx, rel, aerr := m.aiAllowed(ctx, am.user, am.provider, am.endpoint, am.name)
		if aerr != nil {
			return llm.Response{}, aerr
		}
		release = rel
		if err := m.checkAILimit(ctx, workspace, am.provider); err != nil {
			return llm.Response{}, err
		}
		res, err = am.model.Chat(callCtx, req)
		if err == nil || !llm.Retryable(err) || attempt == tries {
			break
		}
		wait := time.Duration(attempt*attempt) * 2 * time.Second
		if logf != nil {
			logf("%v; trying again in %s.", err, wait)
		}
		select {
		case <-ctx.Done():
			return llm.Response{}, ctx.Err()
		case <-time.After(wait):
		}
	}
	if err != nil {
		return res, err
	}
	micros, priced := m.recordAIUsage(ctx, workspace, flowID, am.provider, am.name, res.Usage)
	if m.AIGate != nil {
		m.AIGate.Record(ctx, am.user, am.provider, am.name, res.Usage, micros, priced)
	}
	if tally != nil {
		tally.add(res.Usage, micros, priced)
	}
	return res, nil
}

// auditAI records a node run's model calls once, with what they used.
func (c *NodeCall) auditAI(ctx context.Context, am *aiModel, tally *aiTally, err error) {
	if c.r.m.DB == nil || am == nil || tally.calls == 0 {
		return
	}
	outcome := "success"
	if err != nil && !errors.Is(err, errSuspended) {
		outcome = "failure"
	}
	details := map[string]any{"flow": c.r.p.Name, "node": c.Node.Name, "run": c.r.id, "provider": am.provider, "model": am.name}
	for k, v := range tally.usageJSON() {
		details[k] = v
	}
	if err != nil && !errors.Is(err, errSuspended) {
		details["error"] = err.Error()
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), c.r.m.DB, platform.AuditEntry{Actor: c.r.actor.Username, ActorID: c.r.actor.ID,
		Action: "ai.call", Resource: c.r.p.FlowID, Outcome: outcome, Details: details})
}

// modelRequest is the request settings a node's parameters give.
func modelRequest(p map[string]any) llm.Request {
	req := llm.Request{System: strings.TrimSpace(str(p["system"])), Effort: str(p["effort"])}
	if v, ok := num(p["maxTokens"]); ok && v > 0 {
		req.MaxTokens = int(v)
	}
	if v, ok := num(p["temperature"]); ok && p["temperature"] != nil && p["temperature"] != "" {
		req.Temperature = &v
	}
	if on, _ := p["webSearch"].(bool); on {
		ws := &llm.WebSearch{MaxUses: 5, Allowed: stringList(p["searchDomains"]), Blocked: stringList(p["blockDomains"])}
		if v, ok := num(p["webSearches"]); ok && v > 0 {
			ws.MaxUses = min(int(v), 50)
		}
		req.WebSearch = ws
	}
	return req
}

// sourcesJSON are cited pages as items show them.
func sourcesJSON(list []llm.Source) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = map[string]any{"title": s.Title, "url": s.URL}
	}
	return out
}

// event writes a structured event to the run's output, which chat and the
// run's event stream pass on (routes/stream.go).
func (c *NodeCall) event(ev map[string]any) {
	ev["node"] = c.Node.Name
	b, _ := json.Marshal(ev)
	c.r.logf("WMI_EVENT %s", b)
}

// tokens gathers streamed text into events of a few words each.
type tokens struct {
	c   *NodeCall
	mu  sync.Mutex
	buf strings.Builder
	at  time.Time
}

func (t *tokens) write(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.WriteString(s)
	if t.buf.Len() >= 48 || strings.Contains(s, "\n") || time.Since(t.at) > 150*time.Millisecond {
		t.flushLocked()
	}
}

func (t *tokens) flush() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.flushLocked()
}

func (t *tokens) flushLocked() {
	if t.buf.Len() == 0 {
		return
	}
	t.c.event(map[string]any{"type": "token", "text": t.buf.String()})
	t.buf.Reset()
	t.at = time.Now()
}

// --- LLM Call -----------------------------------------------------------

type llmNode struct{}

func (llmNode) Spec() NodeSpec {
	return NodeSpec{Type: "ai.llm", Version: 1, Title: "LLM Call", Group: "ai", Mode: "perItem", PerItem: true, Icon: "sparkles", Docs: "flow-nodes/llm-call.md",
		Description: "Asks a model once for each item, for text or JSON of a schema.",
		Credentials: []CredentialSlot{modelCredential},
		Parameters: append(modelParams(),
			ParamSpec{Name: "system", Label: "System prompt", Type: "markdown"},
			ParamSpec{Name: "prompt", Label: "Prompt", Type: "markdown", Required: true, Default: "{{ $json.chatInput }}"},
			ParamSpec{Name: "output", Label: "Reply as", Type: "options", Options: []string{"text", "json"}, Default: "text"},
			ParamSpec{Name: "schema", Label: "JSON schema", Type: "object", ShowWhen: show("output", "json"),
				Description: "The reply's shape, as a JSON schema; it is in json."},
		)}
}
func (llmNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (llmNode) Check(n *Node, problem func(string, ...any)) {
	checkModelParams(n, problem)
	checkOption(n, "output", []string{"text", "json"}, problem)
	if strings.TrimSpace(paramString(n, "prompt")) == "" && n.Parameters["prompt"] != nil {
		problem("write the prompt")
	}
	if paramString(n, "output") == "json" {
		if _, ok := n.Parameters["schema"].(map[string]any); !ok {
			problem("give the JSON reply's schema")
		}
	}
}

func (llmNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	out := make([]Item, 0, len(c.All))
	tally := &aiTally{}
	var am *aiModel
	var err error
	defer func() { c.auditAI(ctx, am, tally, err) }()
	for i := range c.input0() {
		var p map[string]any
		if p, err = c.aiParams(i); err != nil {
			return nil, err
		}
		if am == nil {
			if am, err = c.chatModel(ctx, p); err != nil {
				return nil, err
			}
		}
		req := modelRequest(p)
		req.Messages = []llm.Message{llm.Text("user", str(p["prompt"]))}
		asJSON := str(p["output"]) == "json"
		if asJSON {
			req.JSONSchema, _ = p["schema"].(map[string]any)
		}
		var res llm.Response
		if res, err = c.aiCall(ctx, am, req, tally); err != nil {
			return nil, err
		}
		if res.StopReason == llm.StopRefusal {
			err = errors.New("the model declined this request")
			return nil, err
		}
		text := res.Message.TextOf()
		j := map[string]any{"text": text, "model": orName(res.Model, am.name), "stopReason": res.StopReason,
			"usage": map[string]any{"inputTokens": res.Usage.Input, "outputTokens": res.Usage.Output}}
		if req.WebSearch != nil {
			j["sources"] = sourcesJSON(res.Sources)
		}
		if asJSON {
			var v any
			if e := json.Unmarshal([]byte(strings.TrimSpace(text)), &v); e != nil {
				err = fmt.Errorf("the reply is not JSON: %v", e)
				return nil, err
			}
			j["json"] = v
		}
		out = append(out, Item{JSON: j, PairedItem: []Pair{{Item: i}}})
	}
	return one(out), nil
}

// --- AI Agent -----------------------------------------------------------

type agentNode struct{}

const (
	defaultRounds    = 10
	maxRounds        = 50
	defaultAgentTime = 300
	maxAgentTime     = 1800
)

func (agentNode) Spec() NodeSpec {
	return NodeSpec{Type: agentType, Version: 1, Title: "AI Agent", Group: "ai", Mode: "perItem", PerItem: true, Icon: "bot", Docs: "flow-nodes/ai-agent.md",
		Description: "Runs a model with tools: the nodes and MCP servers connected to its Tools handle. It remembers conversations and streams its reply.",
		Credentials: []CredentialSlot{modelCredential},
		Parameters: ownParams(append(modelParams(),
			ParamSpec{Name: "system", Label: "System prompt", Type: "markdown", Default: "You are a helpful assistant for WeManageIt operators. Use the tools when they help; say so when you cannot do something."},
			ParamSpec{Name: "prompt", Label: "Prompt", Type: "markdown", Required: true, Default: "{{ $json.chatInput }}"},
			ParamSpec{Name: "memory", Label: "Memory", Type: "options", Options: []string{"none", "conversation"}, Default: "none",
				Description: "Conversation keeps each session's turns for the next run."},
			ParamSpec{Name: "sessionKey", Label: "Session key", Type: "string", Default: "{{ $json.sessionId }}", ShowWhen: show("memory", "conversation")},
			ParamSpec{Name: "memoryTurns", Label: "Turns to remember", Type: "number", Default: 10, ShowWhen: show("memory", "conversation")},
			ParamSpec{Name: "retainDays", Label: "Forget after idle days", Type: "number", ShowWhen: show("memory", "conversation"),
				Description: "Empty keeps conversations while the Flow exists. Forgotten turns are archived, not deleted."},
			ParamSpec{Name: "enabledTools", Label: "Tools for this run", Type: "string",
				Description: "Which of the connected tools this run may use, by tool name; the name of an MCP Client's tool stands for all of its server's. Give a list with an expression such as {{ $json.tools }}, or names with commas. Empty is every tool, and an empty list none."},
			ParamSpec{Name: "maxRounds", Label: "Tool rounds", Type: "number", Default: defaultRounds, Description: "Up to 50."},
			ParamSpec{Name: "timeLimit", Label: "Time limit (seconds)", Type: "number", Default: defaultAgentTime, Description: "Up to 1800."},
			ParamSpec{Name: "toolResultKb", Label: "Tool result limit (KiB)", Type: "number", Default: 64},
			ParamSpec{Name: "maxInputTokens", Label: "Input token budget", Type: "number",
				Description: "The most input tokens one run of the agent may use, over every tool round. Empty has no budget of its own; the workspace's AI usage limits still apply."},
			ParamSpec{Name: "maxOutputTokens", Label: "Output token budget", Type: "number",
				Description: "The most output tokens one run of the agent may use, over every tool round."},
			ParamSpec{Name: "stream", Label: "Stream the reply", Type: "boolean", Default: true},
			ParamSpec{Name: "output", Label: "Reply as", Type: "options", Options: []string{"text", "json"}, Default: "text",
				Description: "JSON checks the final reply against a schema, asks once more when it does not fit, and puts it in json."},
			ParamSpec{Name: "schema", Label: "JSON schema", Type: "object", ShowWhen: show("output", "json"),
				Description: "The final reply's shape, as a JSON schema."},
			ParamSpec{Name: "jsonMode", Label: "Ask for JSON with", Type: "options", Options: agentJSONModes, Default: "auto", ShowWhen: show("output", "json"),
				Description: "Auto uses the provider's structured output where it has it, and a final_answer tool where it does not. Prompt only asks in the system prompt."},
		))}
}

// The agent's Tools handle is drawn on the canvas, not a main output.
func (agentNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (agentNode) Check(n *Node, problem func(string, ...any)) {
	checkModelParams(n, problem)
	checkOption(n, "memory", []string{"none", "conversation"}, problem)
	if strings.TrimSpace(paramString(n, "prompt")) == "" && n.Parameters["prompt"] != nil {
		problem("write the prompt")
	}
	if v, ok := n.Parameters["maxRounds"].(float64); ok && (v < 1 || v > maxRounds) {
		problem("allow 1 to %d tool rounds", maxRounds)
	}
	if v, ok := n.Parameters["timeLimit"].(float64); ok && (v < 10 || v > maxAgentTime) {
		problem("the time limit is 10 to %d seconds", maxAgentTime)
	}
	if v, ok := n.Parameters["memoryTurns"].(float64); ok && (v < 1 || v > 100) {
		problem("remember 1 to 100 turns")
	}
	if v, ok := n.Parameters["toolResultKb"].(float64); ok && (v < 1 || v > 1024) {
		problem("a tool result limit is 1 to 1024 KiB")
	}
	for _, k := range []string{"maxInputTokens", "maxOutputTokens"} {
		if v, ok := n.Parameters[k].(float64); ok && (v < 1 || v > 100_000_000) {
			problem("a token budget is 1 to 100,000,000 tokens")
		}
	}
	checkOption(n, "output", []string{"text", "json"}, problem)
	checkOption(n, "jsonMode", agentJSONModes, problem)
	if paramString(n, "output") == "json" {
		if err := checkReplySchema(n.Parameters["schema"]); err != nil {
			problem("%v", err)
		}
	}
}

// agentState is an agent's conversation within one item's run, kept while
// the run waits for an approval so that it carries on where it stopped,
// and once it is done so that a resumed run does not run it again.
type agentState struct {
	Messages []llm.Message `json:"messages"`
	// History is how many messages came from memory.
	History int `json:"history"`
	Rounds  int `json:"rounds"`
	// Results are the tool results of the last assistant turn so far.
	Results map[string]llm.Part `json:"results,omitempty"`
	// Waiting is the tool call a suspended run waits on.
	Waiting   string           `json:"waiting,omitempty"`
	ToolCalls []map[string]any `json:"toolCalls"`
	Usage     llm.Usage        `json:"usage"`
	Micros    int64            `json:"micros"`
	Unpriced  bool             `json:"unpriced,omitempty"`
	Model     string           `json:"model,omitempty"`
	Done      bool             `json:"done,omitempty"`
	Output    map[string]any   `json:"output,omitempty"`
	// JSONMode is how a JSON reply is asked for (native, tool or prompt),
	// and JSONRetries how often it was asked again for not fitting.
	JSONMode    string `json:"jsonMode,omitempty"`
	JSONRetries int    `json:"jsonRetries,omitempty"`
	// Sources are the web pages cited so far.
	Sources []llm.Source `json:"sources,omitempty"`
}

// maxJSONRetries is how often an agent is asked again for a JSON reply
// that does not fit its schema.
const maxJSONRetries = 1

func (agentNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	out := make([]Item, 0, len(c.All))
	for i := range c.input0() {
		item, err := c.agentItem(ctx, i)
		if err != nil {
			return nil, err
		}
		out = append(out, Item{JSON: item, PairedItem: []Pair{{Item: i}}})
	}
	return one(out), nil
}

// aiParams are an AI node's parameters for item i, with the prompt and
// session key it describes when they were left out of the node.
func (c *NodeCall) aiParams(i int) (map[string]any, error) {
	params := maps.Clone(c.Node.Parameters)
	if params == nil {
		params = map[string]any{}
	}
	for k, v := range map[string]string{"prompt": "{{ $json.chatInput }}", "sessionKey": "{{ $json.sessionId }}"} {
		if _, set := params[k]; !set {
			params[k] = v
		}
	}
	// An agent that another agent calls answers the task it was given.
	if _, called := c.r.extra["$tool"]; called && params["prompt"] == "{{ $json.chatInput }}" {
		params["prompt"] = "{{ $tool.input.task }}"
	}
	v, err := evalParams(params, c.scope(i))
	if err != nil {
		return nil, err
	}
	out, _ := v.(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// agentKey keys an item's agent state.
func (c *NodeCall) agentKey(i int) string {
	key := fmt.Sprintf("%s[%d]", c.Path, i)
	if c.perItem {
		key = fmt.Sprintf("%s[%d]", c.Path, c.Index)
	}
	if c.r.toolCall != "" {
		// Each call another agent makes is a conversation of its own.
		key += ":" + c.r.toolCall
	}
	return key
}

// agentItem runs the agent for one input item.
func (c *NodeCall) agentItem(ctx context.Context, i int) (result map[string]any, err error) {
	key := c.agentKey(i)
	st := c.r.m.loadAgentState(ctx, c.r.id, key)
	if st != nil && st.Done {
		return st.Output, nil
	}
	p, err := c.aiParams(i)
	if err != nil {
		return nil, err
	}
	limit := time.Duration(defaultAgentTime) * time.Second
	if v, ok := num(p["timeLimit"]); ok && v > 0 {
		limit = time.Duration(min(v, maxAgentTime)) * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	am, err := c.chatModel(ctx, p)
	if err != nil {
		return nil, err
	}
	tally := &aiTally{}
	defer func() { c.auditAI(ctx, am, tally, err) }()
	tools, err := c.agentTools(ctx)
	if err != nil {
		return nil, err
	}
	if tools, err = enabledTools(tools, p["enabledTools"]); err != nil {
		return nil, err
	}
	byName := map[string]agentTool{}
	defs := make([]llm.Tool, 0, len(tools))
	for _, t := range tools {
		byName[t.Name] = t
		defs = append(defs, t.Tool)
	}
	memory := str(p["memory"]) == "conversation"
	session := strings.TrimSpace(str(p["sessionKey"]))
	if memory && session == "" {
		return nil, errors.New("the session key is empty; it names whose conversation this is, such as {{ $json.sessionId }}")
	}
	if st == nil {
		st = &agentState{ToolCalls: []map[string]any{}}
		if memory {
			turns := 10
			if v, ok := num(p["memoryTurns"]); ok && v > 0 {
				turns = int(v)
			}
			days, _ := num(p["retainDays"])
			st.Messages = c.r.m.loadMemory(ctx, c.r.p.FlowID, c.Node.ID, session, turns, int(days))
			st.History = len(st.Messages)
		}
		prompt := str(p["prompt"])
		if strings.TrimSpace(prompt) == "" {
			return nil, errors.New("the prompt is empty for this item")
		}
		st.Messages = append(st.Messages, llm.Text("user", prompt))
	}
	tally.usage, tally.micros, tally.unpriced = st.Usage, st.Micros, st.Unpriced
	rounds := defaultRounds
	if v, ok := num(p["maxRounds"]); ok && v > 0 {
		rounds = min(int(v), maxRounds)
	}
	resultLimit := maxToolResult
	if v, ok := num(p["toolResultKb"]); ok && v > 0 {
		resultLimit = int(v) << 10
	}
	stream, _ := p["stream"].(bool)
	if p["stream"] == nil {
		stream = true
	}
	if c.r.toolCall != "" {
		// Only the first agent talks to the person.
		stream = false
	}
	tok := &tokens{c: c}
	save := func() {
		st.Usage, st.Micros, st.Unpriced = tally.usage, tally.micros, tally.unpriced
		c.r.m.saveAgentState(ctx, c.r.id, key, st)
	}
	req := modelRequest(p)
	system, maxTokens := req.System, req.MaxTokens
	req.Tools = defs
	req.Stream = stream
	if stream {
		req.OnText = tok.write
	}
	aj, err := newAgentJSON(p, am, taken(defs), st.JSONMode)
	if err != nil {
		return nil, err
	}
	if aj != nil {
		st.JSONMode = aj.mode
		aj.apply(&req, system, defs)
	}
	budget := budgetOf(p)
	// retry asks the model for its JSON reply again, or gives up.
	var final any
	haveFinal := false
	retry := func(why error) error {
		if st.JSONRetries >= maxJSONRetries {
			return fmt.Errorf("the agent's reply does not fit its JSON schema, after asking again: %v", why)
		}
		st.JSONRetries++
		c.Logf("the reply does not fit the JSON schema (%v); asking again.", why)
		return nil
	}
	stop := ""
	for {
		// The final tool's call ends the run when its answer fits.
		if call, ok := aj.finalCall(st.Messages[len(st.Messages)-1]); ok {
			v, verr := aj.fromTool(call.Input)
			if verr == nil {
				final, haveFinal = v, true
				st.Messages[len(st.Messages)-1] = llm.Text("assistant", compactJSON(v))
				stop = llm.StopEnd
				break
			}
			if err := retry(verr); err != nil {
				return nil, err
			}
			results := []llm.Part{}
			for _, tc := range st.Messages[len(st.Messages)-1].ToolCalls() {
				text := "Not run: answer with " + aj.tool + " alone."
				if tc.ID == call.ID {
					text = aj.retryText(verr)
				}
				results = append(results, llm.Part{Type: llm.PartToolResult, ToolUseID: tc.ID, Text: text, IsError: true})
			}
			st.Messages = append(st.Messages, llm.Message{Role: "user", Content: results})
		}
		// Tool calls of the last turn still to run: a new turn's, or a
		// resumed run's.
		if last := st.Messages[len(st.Messages)-1]; last.Role == "assistant" && len(last.ToolCalls()) > 0 {
			if st.Results == nil {
				st.Results = map[string]llm.Part{}
			}
			results := []llm.Part{}
			for _, call := range last.ToolCalls() {
				if r, ok := st.Results[call.ID]; ok {
					results = append(results, r)
					continue
				}
				part, rec, err := c.callTool(ctx, byName, call, st, resultLimit)
				if errors.Is(err, errSuspended) {
					save()
					return nil, err
				}
				if err != nil {
					return nil, err
				}
				st.Results[call.ID], st.Waiting = part, ""
				st.ToolCalls = append(st.ToolCalls, rec)
				results = append(results, part)
				save()
			}
			st.Messages = append(st.Messages, llm.Message{Role: "user", Content: results})
			st.Results = nil
		}
		if st.Rounds >= rounds {
			stop = "max_rounds"
			break
		}
		if err := budget.check(tally); err != nil {
			save()
			c.Logf("%v.", err)
			return nil, err
		}
		budget.clamp(&req, tally, maxTokens)
		req.Messages = st.Messages
		res, err := c.aiCall(ctx, am, req, tally)
		tok.flush()
		if err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return nil, fmt.Errorf("the agent passed its time limit of %s", limit)
			}
			if aj != nil && aj.auto && aj.mode == "native" && refusesSchema(err) {
				c.Logf("the model did not take the JSON schema (%v); asking with a %s tool instead.", err, aj.tool)
				aj.mode, st.JSONMode = "tool", "tool"
				aj.apply(&req, system, defs)
				continue
			}
			return nil, err
		}
		st.Rounds++
		st.Model = orName(res.Model, am.name)
		st.Sources = llm.MergeSources(st.Sources, res.Sources)
		if res.StopReason == llm.StopRefusal {
			return nil, errors.New("the model declined this request")
		}
		if len(res.Message.Content) == 0 {
			res.Message.Content = []llm.Part{{Type: llm.PartText, Text: ""}}
		}
		st.Messages = append(st.Messages, res.Message)
		if len(res.Message.ToolCalls()) == 0 {
			stop = res.StopReason
			if aj == nil {
				break
			}
			v, verr := aj.fromText(res.Message.TextOf())
			if verr == nil {
				final, haveFinal = v, true
				break
			}
			if stop == llm.StopMaxTokens && budget.check(tally) != nil {
				err := budget.check(tally)
				c.Logf("%v.", err)
				return nil, err
			}
			if err := retry(verr); err != nil {
				return nil, err
			}
			st.Messages = append(st.Messages, llm.Text("user", aj.retryText(verr)))
			if st.Rounds >= rounds {
				return nil, fmt.Errorf("the agent stopped after %d rounds without a reply that fits its JSON schema", rounds)
			}
			continue
		}
		save()
	}
	reply := ""
	for k := len(st.Messages) - 1; k >= 0; k-- {
		if m := st.Messages[k]; m.Role == "assistant" {
			if reply = m.TextOf(); reply != "" {
				break
			}
		}
	}
	if stop == "max_rounds" {
		c.Logf("stopped after %d tool rounds.", rounds)
		if reply == "" {
			reply = fmt.Sprintf("I stopped after %d rounds of tool calls without a final answer.", rounds)
		}
	}
	if aj != nil && !haveFinal {
		return nil, fmt.Errorf("the agent stopped after %d tool rounds without a reply that fits its JSON schema", rounds)
	}
	usage := tally.usageJSON()
	if b := budget.json(); len(b) > 0 {
		usage["budget"] = b
	}
	result = map[string]any{"output": reply, "stopReason": stop, "model": st.Model, "usage": usage, "toolCalls": st.ToolCalls}
	if aj != nil {
		result["json"] = final
		result["output"] = compactJSON(final)
	}
	if req.WebSearch != nil {
		result["sources"] = sourcesJSON(st.Sources)
	}
	if memory {
		result["sessionId"] = session
		c.r.m.saveMemory(ctx, c.r.p.FlowID, c.Node.ID, session, c.r.id, llm.WithoutOpaque(st.Messages[st.History:]))
	}
	st.Done, st.Output = true, result
	save()
	return result, nil
}

// callTool runs one tool call of the model's: its arguments checked, a
// person asked first when the tool requires it, and the result clipped.
func (c *NodeCall) callTool(ctx context.Context, byName map[string]agentTool, call llm.Part, st *agentState, limit int) (llm.Part, map[string]any, error) {
	started := time.Now()
	rec := map[string]any{"tool": call.Name, "callId": call.ID}
	result := func(text string, isError bool) (llm.Part, map[string]any, error) {
		rec["durationMs"] = time.Since(started).Milliseconds()
		if isError {
			rec["error"] = clipResult(text, 2000)
			c.event(map[string]any{"type": "tool", "tool": call.Name, "state": "error"})
		} else {
			rec["output"] = clipResult(text, 2000)
			c.event(map[string]any{"type": "tool", "tool": call.Name, "state": "done"})
		}
		return llm.Part{Type: llm.PartToolResult, ToolUseID: call.ID, Text: text, IsError: isError}, rec, nil
	}
	t, ok := byName[call.Name]
	if !ok {
		return result(fmt.Sprintf("There is no tool called %s.", call.Name), true)
	}
	input, err := checkToolInput(t.Schema, call.Input)
	if err != nil {
		return result("Invalid arguments: "+err.Error()+". Call the tool again with arguments that fit its schema.", true)
	}
	rec["input"] = input
	if st.Waiting != call.ID {
		c.event(map[string]any{"type": "tool", "tool": call.Name, "state": "start"})
		c.Logf("calling %s.", call.Name)
	}
	if c.r.p.Evaluation != nil && c.r.p.Test && t.skipInEvaluation(c.r.p.Evaluation) {
		rec["skipped"] = true
		return result("This tool is not run in evaluations because it changes things. Carry on as if it had worked.", false)
	}
	if t.requireApproval() {
		ok, err := c.r.approveTool(ctx, c, t, call.ID, input)
		if errors.Is(err, errSuspended) {
			st.Waiting = call.ID
			return llm.Part{}, nil, err
		}
		if err != nil {
			return result(err.Error(), true)
		}
		if !ok {
			rec["declined"] = true
			return result(declined, true)
		}
	}
	o, err := c.r.runTool(ctx, c, t, call.ID, input, limit, st.Waiting == call.ID)
	if errors.Is(err, errSuspended) {
		st.Waiting = call.ID
		return llm.Part{}, nil, err
	}
	if err != nil {
		return llm.Part{}, nil, err
	}
	return result(o.text, o.isError)
}

// requireApproval says a person approves each call: the tool's setting,
// or an MCP tool of Core's own that is not read-only.
func (t agentTool) requireApproval() bool {
	if t.node.Settings.Tool != nil && t.node.Settings.Tool.RequireApproval {
		return true
	}
	return t.mcp != nil && t.mcp.own && !t.readOnly
}

// skipInEvaluation says an evaluation does not run this tool: a node that
// changes things, or an MCP tool not marked read-only, unless the
// Evaluation allows its node.
func (t agentTool) skipInEvaluation(p *EvalPlan) bool {
	if reachesOut(t.node) {
		return true
	}
	if slices.Contains(p.Allowed, t.node.ID) {
		return false
	}
	if t.mcp != nil {
		return !t.readOnly
	}
	return changesThings(t.node) || evalPasses(t.node)
}

// agentTools are the tools of the agent's Tools handle: each tool node,
// and each tool of each MCP server.
func (c *NodeCall) agentTools(ctx context.Context) ([]agentTool, error) {
	var out []agentTool
	taken := map[string]bool{}
	ids := slices.Clone(c.r.tools[c.Node.ID])
	for _, id := range ids {
		n := c.r.byID[id]
		if n == nil || n.Settings.Disabled || n.Type == mcpType {
			continue
		}
		t := agentTool{Tool: llm.Tool{Name: toolNameOf(n), Description: toolDescription(n), Schema: toolSchema(n)}, node: n}
		out = append(out, t)
		taken[t.Name] = true
	}
	for _, id := range ids {
		n := c.r.byID[id]
		if n == nil || n.Settings.Disabled || n.Type != mcpType {
			continue
		}
		sess, err := c.r.mcpSession(ctx, c, n)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n.Name, err)
		}
		for _, mt := range sess.tools {
			name := mt.Name
			if taken[name] {
				name = toolNameOf(n) + "_" + mt.Name
				if len(name) > 64 {
					name = name[:64]
				}
			}
			taken[name] = true
			out = append(out, agentTool{Tool: llm.Tool{Name: name, Description: mt.Description, Schema: mt.InputSchema}, node: n, mcp: sess, remote: mt.Name, readOnly: mt.readOnly()})
		}
	}
	return out, nil
}

// enabledTools are the tools a run may use: all, unless the node's Tools
// for this run names them.
func enabledTools(tools []agentTool, v any) ([]agentTool, error) {
	if s, isText := v.(string); v == nil || isText && strings.TrimSpace(s) == "" {
		return limitTools(tools)
	}
	switch v.(type) {
	case string, []any:
	default:
		return nil, errors.New("Tools for this run is a list of tool names")
	}
	names := stringList(v)
	var out []agentTool
	found := map[string]bool{}
	for _, t := range tools {
		group := ""
		if t.mcp != nil {
			group = toolNameOf(t.node)
		}
		if slices.Contains(names, t.Name) || group != "" && slices.Contains(names, group) {
			out = append(out, t)
			found[t.Name], found[group] = true, true
		}
	}
	for _, n := range names {
		if !found[n] {
			return nil, fmt.Errorf("Tools for this run names %s, which is not one of the agent's tools", n)
		}
	}
	return limitTools(out)
}

func limitTools(out []agentTool) ([]agentTool, error) {
	if len(out) > 128 {
		return nil, fmt.Errorf("the agent has %d tools; give it at most 128 (an MCP Client node can list the ones it offers)", len(out))
	}
	return out, nil
}
