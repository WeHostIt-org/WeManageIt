package flows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/version"
)

// MCP Client nodes give an AI Agent the tools of a Model Context Protocol
// server: one reached over Streamable HTTP, with a Credential Core adds at
// egress, or This WeManageIt, Core's own MCP tools called in-process as
// the run's owner. They have no main input or output; they are only ever
// an agent's tools. The agent opens one session per run and node.

const (
	mcpType     = "ai.mcp"
	mcpProtocol = "2025-06-18"
	maxMCPReply = 8 << 20
)

type mcpNode struct{}

func (mcpNode) Spec() NodeSpec {
	return NodeSpec{Type: mcpType, Version: 1, Title: "MCP Client", Group: "ai", Mode: "once", Icon: "plug", Docs: "flow-nodes/mcp-client.md",
		Description: "Gives an AI Agent the tools of an MCP server: connect it to the agent's Tools.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Credential", Types: []string{"bearer_token", "header_auth", "api_key", "oauth2"}}},
		Parameters: []ParamSpec{
			{Name: "server", Label: "Server", Type: "options", Options: []string{"url", "wemanageit"}, Default: "url",
				Description: "An MCP server's address, or This WeManageIt: Core's own tools, called as the run's owner."},
			{Name: "url", Label: "Server URL", Type: "string", ShowWhen: show("server", "url"),
				Description: "Its Streamable HTTP endpoint, such as https://mcp.example.com/mcp."},
			{Name: "tools", Label: "Tools", Type: "fieldList",
				Description: "Only these of the server's tools; empty offers them all."},
			{Name: "excludeTools", Label: "Tools to leave out", Type: "fieldList",
				Description: "Never these, also when the server adds to its tools later. Use this list or the other, not both."},
		}}
}

// MCP Client nodes are only tools: no main input, and an output for the
// tool calls' results that the canvas does not draw.
func (mcpNode) Ports(*Node) ([]string, []string) { return nil, mainHandle }

func (mcpNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "server", []string{"url", "wemanageit"}, problem)
	if optionOr(n, "server", "url") == "url" && !strings.Contains(paramString(n, "url"), "{{") {
		u, err := url.Parse(paramString(n, "url"))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			problem("give the MCP server's http or https address")
		}
	}
	if len(stringList(n.Parameters["tools"])) > 0 && len(stringList(n.Parameters["excludeTools"])) > 0 {
		problem("list the tools to offer or the ones to leave out, not both")
	}
}

// Run makes one tool call, for an agent that called one of the server's
// tools ($tool.remote, $tool.input).
func (mcpNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	call, _ := c.r.extra["$tool"].(map[string]any)
	if call == nil {
		return nil, errors.New("an MCP Client node runs only as an AI Agent's tool")
	}
	sess, err := c.r.mcpSession(ctx, c, c.Node)
	if err != nil {
		return nil, err
	}
	input, _ := call["input"].(map[string]any)
	res, err := sess.call(ctx, "tools/call", map[string]any{"name": str(call["remote"]), "arguments": input})
	if err != nil {
		return nil, err
	}
	out := readMCPResult(res)
	if out.IsError {
		return nil, errors.New(out.Text)
	}
	j := map[string]any{"text": out.Text}
	if out.Structured != nil {
		j["structured"] = out.Structured
	}
	return one([]Item{{JSON: j}}), nil
}

// mcpResult is what a tool call returned, as text.
type mcpResult struct {
	Text       string
	Structured any
	IsError    bool
}

func readMCPResult(raw json.RawMessage) mcpResult {
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent any  `json:"structuredContent"`
		IsError           bool `json:"isError"`
	}
	_ = json.Unmarshal(raw, &out)
	var text []string
	for _, p := range out.Content {
		if p.Type == "text" {
			text = append(text, p.Text)
		} else {
			text = append(text, "["+p.Type+" content]")
		}
	}
	return mcpResult{Text: strings.Join(text, "\n"), Structured: out.StructuredContent, IsError: out.IsError}
}

// mcpTool is a tool an MCP server lists.
type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

func (t mcpTool) readOnly() bool { v, _ := t.Annotations["readOnlyHint"].(bool); return v }

// mcpSession is a session with one MCP server for one run.
type mcpSession struct {
	mu     sync.Mutex
	send   func(ctx context.Context, body []byte, headers map[string]string) (*http.Response, error)
	id     string
	nextID int
	tools  []mcpTool
	// own says the server is This WeManageIt.
	own bool
}

// mcpSession opens, or finds, the run's session with an MCP Client node's
// server, listing its tools.
func (r *graphRun) mcpSession(ctx context.Context, c *NodeCall, n *Node) (*mcpSession, error) {
	key := r.prefix + n.ID
	r.store.mu.Lock()
	if r.store.mcp == nil {
		r.store.mcp = map[string]*mcpSession{}
	}
	sess := r.store.mcp[key]
	r.store.mu.Unlock()
	if sess != nil {
		return sess, nil
	}
	call := &NodeCall{r: r, Node: n, Path: c.Path, Inputs: c.Inputs, All: c.All, creds: c.creds}
	p, err := call.Params()
	if err != nil {
		return nil, err
	}
	sess = &mcpSession{}
	switch str(p["server"]) {
	case "wemanageit":
		if r.m.WMI == nil {
			return nil, errors.New("This WeManageIt is unavailable here")
		}
		sess.own = true
		sess.send = func(ctx context.Context, body []byte, _ map[string]string) (*http.Response, error) {
			var out json.RawMessage
			var msg any
			_ = json.Unmarshal(body, &msg)
			if err := r.api(ctx, r.actor, "POST", "/api/mcp", msg, &out); err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(out))}, nil
		}
	default:
		u := strings.TrimSpace(str(p["url"]))
		if parsed, err := url.Parse(u); err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			return nil, errors.New("give the MCP server's http or https address")
		}
		sess.send = func(ctx context.Context, body []byte, headers map[string]string) (*http.Response, error) {
			req, err := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(body))
			if err != nil {
				return nil, err
			}
			req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			if call.HasCredential("credential") {
				return call.HTTP(ctx, "credential", req)
			}
			return r.m.egressClient(ctx, 2*time.Minute).Do(req)
		}
	}
	if err := sess.open(ctx, stringList(p["tools"]), stringList(p["excludeTools"])); err != nil {
		return nil, err
	}
	r.store.mu.Lock()
	r.store.mcp[key] = sess
	r.store.mu.Unlock()
	return sess, nil
}

// open starts the session and lists the server's tools: only tools, when
// it names some, and never those of exclude.
func (s *mcpSession) open(ctx context.Context, tools, exclude []string) error {
	if _, err := s.call(ctx, "initialize", map[string]any{"protocolVersion": mcpProtocol, "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "WeManageIt", "version": version.Version}}); err != nil {
		return fmt.Errorf("could not open a session with the MCP server: %w", err)
	}
	_ = s.notify(ctx, "notifications/initialized")
	allow := map[string]bool{}
	for _, t := range tools {
		allow[t] = true
	}
	// A tool to leave out that the server does not have is no error: it may
	// have been renamed or removed since.
	cursor := ""
	for page := 0; page < 20; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		res, err := s.call(ctx, "tools/list", params)
		if err != nil {
			return fmt.Errorf("could not list the MCP server's tools: %w", err)
		}
		var list struct {
			Tools      []mcpTool `json:"tools"`
			NextCursor string    `json:"nextCursor"`
		}
		if err := json.Unmarshal(res, &list); err != nil {
			return errors.New("the MCP server's tool list is not valid")
		}
		for _, t := range list.Tools {
			if !toolName.MatchString(t.Name) || (len(allow) > 0 && !allow[t.Name]) || slices.Contains(exclude, t.Name) {
				continue
			}
			if t.InputSchema == nil {
				t.InputSchema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			s.tools = append(s.tools, t)
		}
		if cursor = list.NextCursor; cursor == "" {
			break
		}
	}
	for name := range allow {
		if !slices.ContainsFunc(s.tools, func(t mcpTool) bool { return t.Name == name }) {
			return fmt.Errorf("the MCP server has no tool %s", name)
		}
	}
	return nil
}

func (s *mcpSession) headers() map[string]string {
	h := map[string]string{"MCP-Protocol-Version": mcpProtocol}
	if s.id != "" {
		h["Mcp-Session-Id"] = s.id
	}
	return h
}

// notify sends a notification, which gets no answer.
func (s *mcpSession) notify(ctx context.Context, method string) error {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	s.mu.Lock()
	h := s.headers()
	s.mu.Unlock()
	res, err := s.send(ctx, body, h)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

// call sends a request and returns its result.
func (s *mcpSession) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	h := s.headers()
	s.mu.Unlock()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	res, err := s.send(ctx, body, h)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		return nil, fmt.Errorf("the MCP server answered %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	if sid := res.Header.Get("Mcp-Session-Id"); sid != "" && method == "initialize" {
		s.mu.Lock()
		s.id = sid
		s.mu.Unlock()
	}
	type reply struct {
		ID     any             `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	var found *reply
	match := func(raw []byte) bool {
		var r reply
		if json.Unmarshal(raw, &r) != nil || r.ID == nil {
			return false
		}
		if fmt.Sprint(r.ID) != fmt.Sprint(id) {
			return false
		}
		found = &r
		return true
	}
	body2 := io.LimitReader(res.Body, maxMCPReply)
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		err = llm.ReadEvents(body2, func(data string) bool { return !match([]byte(data)) })
	} else {
		var raw []byte
		raw, err = io.ReadAll(body2)
		if err == nil && !match(raw) {
			// A batch answer.
			var batch []json.RawMessage
			if json.Unmarshal(raw, &batch) == nil {
				for _, b := range batch {
					if match(b) {
						break
					}
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, errors.New("the MCP server sent no answer")
	}
	if found.Error != nil {
		return nil, fmt.Errorf("%s (%d)", found.Error.Message, found.Error.Code)
	}
	return found.Result, nil
}
