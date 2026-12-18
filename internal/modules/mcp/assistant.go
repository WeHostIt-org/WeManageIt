package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"wemanageit/internal/modules/ai"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretscan"
)

// The built-in assistant (docs/AI-ASSISTANT.md) uses this tool layer the
// way an AI client does: the same tools, decided one by one by the AI
// permission engine for its person, narrowed by its tier, with propose and
// act tools opening an Approval. It runs inside Core, so it reaches the
// layer through these two functions rather than over HTTP; every tool's
// API call is still authorized and audited as the person.

// assistantRequest is an in-process request as the person, carrying the
// assistant as its AI principal.
func (m *Module) assistantRequest(ctx context.Context, userID string, p platform.AIPrincipal) (*http.Request, error) {
	if m.ActiveUser == nil || m.AI == nil {
		return nil, errors.New("the tool layer is not available in this edition")
	}
	u, ok := m.ActiveUser(ctx, userID)
	if !ok {
		return nil, errors.New("the person is no longer active")
	}
	p.UserID = userID
	ctx = platform.WithAIPrincipal(platform.WithUser(platform.WithoutDelegation(platform.WithoutFlowRun(ctx)), u), p)
	ctx = tenant.With(ctx, tenant.Platform)
	return http.NewRequestWithContext(ctx, "POST", "/api/mcp", nil)
}

// AssistantRead reads Core's API for an AI helper (AI4) as the person:
// GET, or the POST routes that only read, with their own rights checked
// afresh, so a helper sees only what the person could open. Secrets that
// look like secrets are masked before the answer leaves this function.
func (m *Module) AssistantRead(ctx context.Context, userID string, p platform.AIPrincipal, method, path string, body any) (string, error) {
	r, err := m.assistantRequest(ctx, userID, p)
	if err != nil {
		return "", err
	}
	r = r.WithContext(context.WithValue(r.Context(), readOnlyKey{}, true))
	var out json.RawMessage
	if err := m.api(r, method, path, body, &out); err != nil {
		return "", err
	}
	return secretscan.Mask(string(out), true), nil
}

// ContainerName resolves a container's name as the person sees it (its
// summary), so logs for AI are decided by what is read, not by what a
// request calls it.
func (m *Module) ContainerName(ctx context.Context, userID string, p platform.AIPrincipal, server, container string) (string, error) {
	r, err := m.assistantRequest(ctx, userID, p)
	if err != nil {
		return "", err
	}
	return m.containerName(r, server, container)
}

func (m *Module) containerName(r *http.Request, server, container string) (string, error) {
	var out map[string]any
	if err := m.api(r, "GET", "/api/environments/"+url.PathEscape(server)+"/containers/"+url.PathEscape(container)+"/summary", nil, &out); err != nil {
		return "", err
	}
	for _, k := range []string{"name", "Name"} {
		if s, ok := out[k].(string); ok && strings.TrimPrefix(s, "/") != "" {
			return strings.TrimPrefix(s, "/"), nil
		}
	}
	return "", errors.New("the container has no name")
}

// AssistantTools lists the tools the assistant may offer its person now.
func (m *Module) AssistantTools(ctx context.Context, userID string, p platform.AIPrincipal) ([]ai.AssistantTool, error) {
	r, err := m.assistantRequest(ctx, userID, p)
	if err != nil {
		return nil, err
	}
	specs, err := m.clientSpecs(r, true)
	if err != nil {
		return nil, err
	}
	decide := m.decider(r, p.Tier)
	out := []ai.AssistantTool{}
	for _, s := range specs {
		if ok, _ := m.permits(r, p, decide, s); ok {
			t := ai.AssistantTool{Name: s.Name, Title: s.Title, Description: s.Description, Schema: s.InputSchema, Tier: s.Tier, Node: s.Node}
			if s.authored != "" {
				// An Action's or Flow's own words are its author's, not ours:
				// the assistant passes them to its model as data.
				t.Description, t.Authored = "Ask to run one of the person's Actions or Flows. A person approves before it runs, as them.", s.authored
			}
			out = append(out, t)
		}
	}
	return out, nil
}

// AssistantCall calls one tool for the assistant: decided again, as the
// person, with the same caps and paging as an AI client's call. A propose
// or act tool answers with the request it opened; nothing has run.
func (m *Module) AssistantCall(ctx context.Context, userID string, p platform.AIPrincipal, name string, args map[string]any) (any, error) {
	r, err := m.assistantRequest(ctx, userID, p)
	if err != nil {
		return nil, err
	}
	if args == nil {
		args = map[string]any{}
	}
	max := 100
	if s, err := m.AI.Access(r.Context()); err == nil {
		max = s.MaxResults
	}
	out, err := m.clientCall(r, p, name, args)
	if err != nil {
		return nil, err
	}
	return shape(out, args, max), nil
}

// AssistantLogs reads one container's logs for Error Help and log
// explanations (AI4): as the person, through the same log access as the
// Logs tab, so only logs they could read already. Secrets are masked
// before the text leaves this function; the caller decides the AI rules,
// the window and the line count, and redacts again for the provider.
func (m *Module) AssistantLogs(ctx context.Context, userID string, p platform.AIPrincipal, server, container string, lines int, since, until, text string) (string, int, error) {
	r, err := m.assistantRequest(ctx, userID, p)
	if err != nil {
		return "", 0, err
	}
	q := url.Values{"tail": {strconv.Itoa(lines)}}
	if since != "" {
		q.Set("since", since)
	}
	if until != "" {
		q.Set("until", until)
	}
	if text != "" {
		q.Set("q", text)
	}
	var out struct {
		Logs    string `json:"logs"`
		Matched int    `json:"matched"`
	}
	if err := m.api(r, "GET", "/api/environments/"+url.PathEscape(server)+"/containers/"+url.PathEscape(container)+"/logs?"+q.Encode(), nil, &out); err != nil {
		return "", 0, err
	}
	return secretscan.Mask(out.Logs, true), out.Matched, nil
}
