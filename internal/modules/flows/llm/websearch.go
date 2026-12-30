package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// Web search is the provider's own: it runs on the provider's side, and
// its sources come back with the reply. Anthropic and Gemini take it as a
// tool of their usual API; OpenAI and xAI only in the Responses API, which
// this file calls for requests that ask for it.

// webSearchProviders are the providers whose models can search the web.
var webSearchProviders = []string{"ai_anthropic", "ai_openai", "ai_xai", "ai_gemini"}

// CanSearch says a provider has a web search of its own.
func CanSearch(provider string) bool { return slices.Contains(webSearchProviders, provider) }

// searchPrices are what 1,000 searches cost in US dollars, where the
// provider's documentation gives one price (read 2026-12-29).
var searchPrices = map[string]float64{"ai_anthropic": 10, "ai_gemini": 14}

// SearchCost is what searches cost at a provider, in micro-dollars; false
// when no price is known.
func SearchCost(provider string, searches int64) (int64, bool) {
	if searches == 0 {
		return 0, true
	}
	p, ok := searchPrices[provider]
	return int64(p * 1000 * float64(searches)), ok
}

// addSource adds a cited page once.
func addSource(list []Source, title, url string) []Source {
	if url == "" || slices.ContainsFunc(list, func(s Source) bool { return s.URL == url }) {
		return list
	}
	if title == "" {
		title = url
	}
	return append(list, Source{Title: title, URL: url})
}

// MergeSources joins two lists of cited pages.
func MergeSources(a, b []Source) []Source {
	for _, s := range b {
		a = addSource(a, s.Title, s.URL)
	}
	return a
}

const responsesProvider = "openai-responses"

// responsesInput is a conversation as the Responses API's input items.
func responsesInput(msgs []Message) []any {
	out := []any{}
	for _, m := range msgs {
		var parts []map[string]any
		flush := func() {
			if len(parts) > 0 {
				out = append(out, map[string]any{"type": "message", "role": m.Role, "content": parts})
				parts = nil
			}
		}
		textType := "input_text"
		if m.Role == "assistant" {
			textType = "output_text"
		}
		for _, p := range m.Content {
			switch p.Type {
			case PartText:
				if p.Text != "" {
					parts = append(parts, map[string]any{"type": textType, "text": p.Text})
				}
			case PartImage:
				parts = append(parts, map[string]any{"type": "input_image", "image_url": "data:" + p.MediaType + ";base64," + p.Data})
			case PartToolUse:
				flush()
				args := string(p.Input)
				if args == "" {
					args = "{}"
				}
				out = append(out, map[string]any{"type": "function_call", "call_id": p.ID, "name": p.Name, "arguments": args})
			case PartToolResult:
				flush()
				out = append(out, map[string]any{"type": "function_call_output", "call_id": p.ToolUseID, "output": p.Text})
			case PartOpaque:
				if p.Provider == responsesProvider {
					flush()
					out = append(out, p.Raw)
				}
			}
		}
		flush()
	}
	return out
}

type responsesReply struct {
	Model  string            `json:"model"`
	Status string            `json:"status"`
	Output []json.RawMessage `json:"output"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
	Incomplete *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Usage struct {
		Input   int64 `json:"input_tokens"`
		Output  int64 `json:"output_tokens"`
		Details struct {
			Cached int64 `json:"cached_tokens"`
		} `json:"input_tokens_details"`
	} `json:"usage"`
}

// responses makes one call of the Responses API with web search. Nothing
// is stored at the provider: its reasoning comes back encrypted, and goes
// with the conversation.
func (o *openAI) responses(ctx context.Context, req Request) (Response, error) {
	if !CanSearch(o.name) {
		return Response{}, fmt.Errorf("%s has no web search of its own that WeManageIt can use; turn Web Search off, or use Anthropic, OpenAI, xAI or Gemini", o.provider)
	}
	ws := req.WebSearch
	search := map[string]any{"type": "web_search"}
	switch {
	case len(ws.Allowed) > 0:
		search["filters"] = map[string]any{"allowed_domains": ws.Allowed}
	case len(ws.Blocked) > 0 && o.name == "ai_xai":
		search["filters"] = map[string]any{"excluded_domains": ws.Blocked}
	case len(ws.Blocked) > 0:
		return Response{}, errors.New("OpenAI's web search cannot leave domains out; list the ones to search instead")
	}
	tools := []map[string]any{search}
	for _, t := range req.Tools {
		tools = append(tools, map[string]any{"type": "function", "name": t.Name, "description": t.Description, "parameters": t.Schema, "strict": false})
	}
	body := map[string]any{"model": o.model, "input": responsesInput(req.Messages), "tools": tools, "store": false,
		"include": []string{"reasoning.encrypted_content"}}
	if ws.MaxUses > 0 && o.name == "ai_openai" {
		body["max_tool_calls"] = ws.MaxUses
	}
	if req.System != "" {
		body["instructions"] = req.System
	}
	if req.MaxTokens > 0 {
		body["max_output_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.JSONSchema != nil {
		body["text"] = map[string]any{"format": map[string]any{"type": "json_schema", "name": "reply", "schema": req.JSONSchema, "strict": false}}
	}
	if req.Stream {
		body["stream"] = true
	}
	raw, _ := json.Marshal(body)
	hr, err := http.NewRequestWithContext(ctx, "POST", o.base+"/responses", bytes.NewReader(raw))
	if err != nil {
		return Response{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	res, err := o.doer.Do(hr)
	if err != nil {
		return Response{}, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return Response{}, httpError(o.provider, res)
	}
	var reply *responsesReply
	if req.Stream && strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		var failed string
		err = readSSE(res.Body, func(data string) bool {
			var ev struct {
				Type     string          `json:"type"`
				Delta    string          `json:"delta"`
				Message  string          `json:"message"`
				Response *responsesReply `json:"response"`
			}
			// Other events' delta is not always text.
			if json.Unmarshal([]byte(data), &ev) != nil {
				return true
			}
			switch ev.Type {
			case "response.output_text.delta":
				if req.OnText != nil {
					req.OnText(ev.Delta)
				}
			case "response.completed", "response.incomplete", "response.failed":
				reply = ev.Response
				return false
			case "error":
				failed = ev.Message
				return false
			}
			return true
		})
		if err == nil && failed != "" {
			err = &Error{Provider: o.provider, Status: http.StatusBadGateway, Message: failed}
		}
	} else {
		err = json.NewDecoder(io.LimitReader(res.Body, maxReply)).Decode(&reply)
	}
	if err != nil {
		return Response{}, err
	}
	if reply == nil {
		return Response{}, errors.New(o.provider + " ended the stream before its reply was complete")
	}
	if reply.Error != nil {
		return Response{}, &Error{Provider: o.provider, Status: http.StatusBadGateway, Message: reply.Error.Message}
	}
	return responsesResponse(*reply), nil
}

func responsesResponse(reply responsesReply) Response {
	r := Response{Model: reply.Model, Message: Message{Role: "assistant"}, StopReason: StopEnd,
		Usage: Usage{Input: reply.Usage.Input - reply.Usage.Details.Cached, Output: reply.Usage.Output, CacheRead: reply.Usage.Details.Cached}}
	refused := false
	for _, raw := range reply.Output {
		var item struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Action    struct {
				Type string `json:"type"`
			} `json:"action"`
			Content []struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Annotations []struct {
					Type  string `json:"type"`
					URL   string `json:"url"`
					Title string `json:"title"`
				} `json:"annotations"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		switch item.Type {
		case "message":
			for _, c := range item.Content {
				if c.Type == "refusal" {
					refused = true
				}
				if c.Type != "output_text" || c.Text == "" {
					continue
				}
				r.Message.Content = append(r.Message.Content, Part{Type: PartText, Text: c.Text})
				for _, a := range c.Annotations {
					if a.Type == "url_citation" {
						r.Sources = addSource(r.Sources, a.Title, a.URL)
					}
				}
			}
		case "function_call":
			args := strings.TrimSpace(item.Arguments)
			if args == "" {
				args = "{}"
			}
			r.Message.Content = append(r.Message.Content, Part{Type: PartToolUse, ID: item.CallID, Name: item.Name, Input: json.RawMessage(args)})
			r.StopReason = StopToolUse
		case "web_search_call", "reasoning":
			if item.Type == "web_search_call" && (item.Action.Type == "" || item.Action.Type == "search") {
				r.Usage.WebSearches++
			}
			r.Message.Content = append(r.Message.Content, Part{Type: PartOpaque, Provider: responsesProvider, Raw: slices.Clone(raw)})
		}
	}
	switch {
	case refused:
		r.StopReason = StopRefusal
	case reply.Status == "incomplete" && reply.Incomplete != nil && reply.Incomplete.Reason == "content_filter":
		r.StopReason = StopRefusal
	case reply.Status == "incomplete":
		r.StopReason = StopMaxTokens
	}
	return r
}
