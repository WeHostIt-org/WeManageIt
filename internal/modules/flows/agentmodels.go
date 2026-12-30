package flows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// The model endpoint of coding agents (/hooks/agent-models/v1/…): a run's
// token opens it while the run lasts, Core asks the AI policy and limits,
// adds the Credential's key, passes the call on and counts what it used.
// Only the calls agents make to a model are passed on.

const maxAgentCall = 32 << 20

var agentModelPath = regexp.MustCompile(`^models/[A-Za-z0-9._:-]{1,200}$`)

// agentCalls are the calls each kind of provider takes; true ones use
// tokens.
var agentCalls = map[string]map[string]bool{
	"anthropic": {"POST messages": true, "POST messages/count_tokens": false, "GET models": false},
	"openai":    {"POST responses": true, "POST chat/completions": true, "POST responses/compact": true, "GET models": false},
}

// passedHeaders go to the provider as the agent sent them.
var passedHeaders = []string{"Content-Type", "Accept", "Anthropic-Version", "Anthropic-Beta", "Openai-Beta"}

// returnedHeaders come back from it.
var returnedHeaders = []string{"Content-Type", "Retry-After", "Request-Id", "X-Request-Id"}

// agentCallError answers in the shape the provider's own errors have, so
// agents show the reason.
func agentCallError(w http.ResponseWriter, api string, status int, message string) {
	kind := "permission_error"
	switch status {
	case 400, 413:
		kind = "invalid_request_error"
	case 401:
		kind = "authentication_error"
	case 404:
		kind = "not_found_error"
	case 502:
		kind = "api_error"
	}
	body := map[string]any{"error": map[string]any{"type": kind, "message": "WeManageIt: " + message}}
	if api == "anthropic" {
		body["type"] = "error"
	}
	platform.JSON(w, status, body)
}

func (m *Module) agentModels(w http.ResponseWriter, r *http.Request) {
	api := "openai"
	if r.Header.Get("Anthropic-Version") != "" {
		api = "anthropic"
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		token = r.Header.Get("X-Api-Key")
	}
	steps, ok := m.Actions.(AgentSteps)
	if !ok || m.Credentials == nil || !strings.HasPrefix(token, "wmia_") || len(token) > 200 {
		agentCallError(w, api, 401, "This address is for running coding agents")
		return
	}
	ctx := r.Context()
	grant, err := steps.AgentGrantOf(ctx, token)
	if err != nil {
		agentCallError(w, api, 401, err.Error())
		return
	}
	if grant.Credential == "" {
		agentCallError(w, api, 403, "The Coding Agent has no Model Credential")
		return
	}
	use := credentials.Use{Workspace: grant.Workspace, UserID: grant.User.ID, Job: grant.Job, Flow: grant.Flow, Node: grant.Node, Credential: grant.Credential, Purpose: credentials.PurposeAIModel}
	info, err := m.Credentials.Describe(ctx, use)
	if err != nil {
		agentCallError(w, api, 403, err.Error())
		return
	}
	prov, ok := llm.ProviderOf(info.Type)
	if !ok {
		agentCallError(w, api, 403, "The Credential is not a model provider's")
		return
	}
	api = prov.API
	call := strings.Trim(r.PathValue("call"), "/")
	billed, known := agentCalls[api][r.Method+" "+call]
	if !known && r.Method == "GET" && agentModelPath.MatchString(call) && agentCalls[api] != nil {
		known = true
	}
	if !known {
		agentCallError(w, api, 404, "Coding agents cannot make this call: "+r.Method+" "+platform.CleanLogText(call, 100))
		return
	}
	var body []byte
	fields := map[string]json.RawMessage{}
	model := ""
	if r.Method == "POST" {
		if body, err = io.ReadAll(io.LimitReader(r.Body, maxAgentCall+1)); err != nil {
			return
		}
		if len(body) > maxAgentCall {
			agentCallError(w, api, 413, "A call holds at most 32 MB")
			return
		}
		if json.Unmarshal(body, &fields) != nil || json.Unmarshal(fields["model"], &model) != nil || model == "" {
			agentCallError(w, api, 400, "The call names no model")
			return
		}
		if grant.Model != "" && model != grant.Model {
			agentCallError(w, api, 403, "This agent may only use "+grant.Model+", not "+platform.CleanLogText(model, 100))
			return
		}
	}
	if billed && grant.MaxTokens > 0 && steps.AgentUseOf(ctx, grant.Job).Tokens() >= grant.MaxTokens {
		agentCallError(w, api, 403, "This run used the most tokens its Coding Agent step allows")
		return
	}
	callCtx, release, err := m.aiAllowed(ctx, grant.User.ID, prov.Name, endpointOf(prov, info.BaseURL), model)
	if err != nil {
		agentCallError(w, api, 403, err.Error())
		return
	}
	defer release()
	if err = m.checkAILimit(ctx, grant.Workspace, prov.Name); err != nil {
		agentCallError(w, api, 403, err.Error())
		return
	}
	if call == "chat/completions" && string(bytes.TrimSpace(fields["stream"])) == "true" {
		// Streams say what they used only when asked.
		fields["stream_options"] = json.RawMessage(`{"include_usage":true}`)
		body, _ = json.Marshal(fields)
	}
	base := strings.TrimRight(endpointOf(prov, info.BaseURL), "/")
	if api == "anthropic" {
		base = strings.TrimSuffix(base, "/v1") + "/v1"
	}
	url := base + "/" + call
	if q := r.URL.Query(); api == "anthropic" && q.Get("beta") == "true" {
		url += "?beta=true"
	}
	req, err := http.NewRequestWithContext(callCtx, r.Method, url, bytes.NewReader(body))
	if err != nil {
		agentCallError(w, api, 502, "The Credential's address cannot be called")
		return
	}
	for _, h := range passedHeaders {
		if v := r.Header.Values(h); len(v) > 0 {
			req.Header[h] = v
		}
	}
	res, err := m.Credentials.Do(callCtx, use, req)
	if err != nil {
		if ctx.Err() == nil {
			agentCallError(w, api, 502, err.Error())
		}
		return
	}
	defer res.Body.Close()
	for _, h := range returnedHeaders {
		if v := res.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	// An answer may stream for longer than Core lets other requests take.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.WriteHeader(res.StatusCode)
	meter := &agentMeter{}
	stream := strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream")
	copyFlushed(w, res.Body, func(b []byte) {
		if billed && res.StatusCode < 300 {
			meter.read(b, stream)
		}
	})
	if !billed || res.StatusCode >= 300 {
		return
	}
	// Counted also when the agent hung up in the middle of an answer.
	m.countAgent(context.WithoutCancel(ctx), steps, grant, prov.Name, model, meter.done(stream))
}

func (m *Module) countAgent(ctx context.Context, steps AgentSteps, g actions.AgentGrant, provider, model string, u llm.Usage) {
	micros, priced := m.recordAIUsage(ctx, g.Workspace, g.Flow, provider, model, u)
	if m.AIGate != nil {
		m.AIGate.Record(ctx, g.User.ID, provider, model, u, micros, priced)
	}
	_ = steps.AddAgentUse(ctx, g.Job, actions.AgentUse{Provider: provider, Model: model, Calls: 1, Input: u.Input, Output: u.Output,
		CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Micros: micros, Unpriced: !priced})
}

// copyFlushed passes a body on as it arrives.
func copyFlushed(w http.ResponseWriter, body io.Reader, seen func([]byte)) {
	flush := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			seen(buf[:n])
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if ferr := flush.Flush(); ferr != nil && !errors.Is(ferr, http.ErrNotSupported) {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// agentMeter reads what a call used from its answer: one JSON object, or
// a stream whose events carry it.
type agentMeter struct {
	buf   bytes.Buffer
	usage llm.Usage
}

const maxMeterLine = 32 << 20

func (a *agentMeter) read(b []byte, stream bool) {
	if a.buf.Len()+len(b) > maxMeterLine {
		a.buf.Reset()
	}
	a.buf.Write(b)
	if !stream {
		return
	}
	for {
		at := bytes.IndexByte(a.buf.Bytes(), '\n')
		if at < 0 {
			return
		}
		line := bytes.TrimSpace(a.buf.Next(at + 1))
		if data, ok := bytes.CutPrefix(line, []byte("data:")); ok && bytes.Contains(data, []byte(`"usage"`)) {
			a.take(bytes.TrimSpace(data))
		}
	}
}

func (a *agentMeter) done(stream bool) llm.Usage {
	if rest := bytes.TrimSpace(a.buf.Bytes()); len(rest) > 0 {
		if stream {
			rest = bytes.TrimSpace(bytes.TrimPrefix(rest, []byte("data:")))
		}
		a.take(rest)
	}
	return a.usage
}

// take keeps the largest counts seen: a stream's counts only grow.
func (a *agentMeter) take(raw []byte) {
	type details struct {
		Cached int64 `json:"cached_tokens"`
	}
	type counts struct {
		Input      int64    `json:"input_tokens"`
		Output     int64    `json:"output_tokens"`
		CacheRead  int64    `json:"cache_read_input_tokens"`
		CacheWrite int64    `json:"cache_creation_input_tokens"`
		InDetails  *details `json:"input_tokens_details"`
		Prompt     int64    `json:"prompt_tokens"`
		Completion int64    `json:"completion_tokens"`
		PrDetails  *details `json:"prompt_tokens_details"`
		Server     *struct {
			Searches int64 `json:"web_search_requests"`
		} `json:"server_tool_use"`
	}
	var e struct {
		Usage   *counts `json:"usage"`
		Message *struct {
			Usage *counts `json:"usage"`
		} `json:"message"`
		Response *struct {
			Usage *counts `json:"usage"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	c := e.Usage
	if c == nil && e.Message != nil {
		c = e.Message.Usage
	}
	if c == nil && e.Response != nil {
		c = e.Response.Usage
	}
	if c == nil {
		return
	}
	u := llm.Usage{Input: c.Input + c.Prompt, Output: c.Output + c.Completion, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite}
	// These providers count cached tokens among the input.
	for _, d := range []*details{c.InDetails, c.PrDetails} {
		if d != nil && d.Cached <= u.Input {
			u.Input -= d.Cached
			u.CacheRead += d.Cached
		}
	}
	if c.Server != nil {
		u.WebSearches = c.Server.Searches
	}
	a.usage.Input, a.usage.Output = max(a.usage.Input, u.Input), max(a.usage.Output, u.Output)
	a.usage.CacheRead, a.usage.CacheWrite = max(a.usage.CacheRead, u.CacheRead), max(a.usage.CacheWrite, u.CacheWrite)
	a.usage.WebSearches = max(a.usage.WebSearches, u.WebSearches)
}
