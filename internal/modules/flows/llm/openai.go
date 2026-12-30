package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
)

// openAI calls an OpenAI Chat Completions endpoint, the shape OpenAI, xAI,
// DeepSeek, Mistral, Ollama and many gateways serve.
type openAI struct {
	name     string // the Credential type
	provider string
	base     string
	model    string
	doer     Doer
}

type oaMessage struct {
	Role       string       `json:"role"`
	Content    any          `json:"content"`
	ToolCalls  []oaToolCall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
}

type oaToolCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func oaMessages(system string, msgs []Message) []oaMessage {
	var out []oaMessage
	if system != "" {
		out = append(out, oaMessage{Role: "system", Content: system})
	}
	for _, m := range msgs {
		var texts []string
		var images []map[string]any
		var calls []oaToolCall
		for _, p := range m.Content {
			switch p.Type {
			case PartText:
				texts = append(texts, p.Text)
			case PartImage:
				images = append(images, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:" + p.MediaType + ";base64," + p.Data}})
			case PartToolUse:
				var c oaToolCall
				c.ID, c.Type, c.Function.Name = p.ID, "function", p.Name
				c.Function.Arguments = string(p.Input)
				if c.Function.Arguments == "" {
					c.Function.Arguments = "{}"
				}
				calls = append(calls, c)
			case PartToolResult:
				// Each result is a message of its own.
				out = append(out, oaMessage{Role: "tool", ToolCallID: p.ToolUseID, Content: p.Text})
			}
		}
		text := strings.Join(texts, "")
		switch {
		case m.Role == "assistant" && (text != "" || len(calls) > 0):
			om := oaMessage{Role: "assistant", ToolCalls: calls}
			if text != "" {
				om.Content = text
			}
			out = append(out, om)
		case m.Role != "assistant" && len(images) > 0:
			parts := []map[string]any{}
			if text != "" {
				parts = append(parts, map[string]any{"type": "text", "text": text})
			}
			out = append(out, oaMessage{Role: "user", Content: append(parts, images...)})
		case m.Role != "assistant" && text != "":
			out = append(out, oaMessage{Role: "user", Content: text})
		}
	}
	return out
}

func (o *openAI) Chat(ctx context.Context, req Request) (Response, error) {
	if req.WebSearch != nil {
		// Search is a tool of the Responses API only.
		return o.responses(ctx, req)
	}
	body := map[string]any{"model": o.model, "messages": oaMessages(req.System, req.Messages)}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil && !IsClaude(o.model) {
		body["temperature"] = *req.Temperature
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			tools[i] = map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Schema}}
		}
		body["tools"] = tools
	}
	if req.JSONSchema != nil {
		body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "reply", "schema": req.JSONSchema, "strict": false}}
	}
	if req.Stream {
		body["stream"] = true
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	raw, _ := json.Marshal(body)
	hr, err := http.NewRequestWithContext(ctx, "POST", o.base+"/chat/completions", bytes.NewReader(raw))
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
	if req.Stream && strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		return o.stream(res.Body, req.OnText)
	}
	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content   *string      `json:"content"`
				ToolCalls []oaToolCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage oaUsage `json:"usage"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxReply)).Decode(&out); err != nil {
		return Response{}, err
	}
	r := Response{Model: out.Model, Message: Message{Role: "assistant"}, Usage: oaUsageOf(out.Usage)}
	finish := ""
	if len(out.Choices) > 0 {
		c := out.Choices[0]
		finish = c.FinishReason
		if c.Message.Content != nil && *c.Message.Content != "" {
			r.Message.Content = append(r.Message.Content, Part{Type: PartText, Text: *c.Message.Content})
			if req.OnText != nil {
				req.OnText(*c.Message.Content)
			}
		}
		for _, tc := range c.Message.ToolCalls {
			r.Message.Content = append(r.Message.Content, oaCall(tc))
		}
	}
	r.StopReason = oaStop(finish, r.Message)
	return r, nil
}

// stream reads a streamed completion, joining tool calls' arguments by
// index.
func (o *openAI) stream(body io.Reader, onText func(string)) (Response, error) {
	r := Response{Message: Message{Role: "assistant"}}
	var text strings.Builder
	calls := map[int]*oaToolCall{}
	finish := ""
	err := readSSE(body, func(data string) bool {
		var chunk struct {
			Model   string `json:"model"`
			Choices []struct {
				Delta struct {
					Content   string       `json:"content"`
					ToolCalls []oaToolCall `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *oaUsage `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			return true
		}
		if chunk.Model != "" {
			r.Model = chunk.Model
		}
		if chunk.Usage != nil {
			r.Usage = oaUsageOf(*chunk.Usage)
		}
		for _, c := range chunk.Choices {
			if c.Delta.Content != "" {
				text.WriteString(c.Delta.Content)
				if onText != nil {
					onText(c.Delta.Content)
				}
			}
			for k, tc := range c.Delta.ToolCalls {
				i := k
				if tc.Index != nil {
					i = *tc.Index
				}
				cur := calls[i]
				if cur == nil {
					cur = &oaToolCall{}
					calls[i] = cur
				}
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				if tc.Function.Name != "" {
					cur.Function.Name += tc.Function.Name
				}
				cur.Function.Arguments += tc.Function.Arguments
			}
			if c.FinishReason != nil {
				finish = *c.FinishReason
			}
		}
		return true
	})
	if err != nil {
		return Response{}, err
	}
	if text.Len() > 0 {
		r.Message.Content = append(r.Message.Content, Part{Type: PartText, Text: text.String()})
	}
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		r.Message.Content = append(r.Message.Content, oaCall(*calls[i]))
	}
	r.StopReason = oaStop(finish, r.Message)
	return r, nil
}

func oaCall(tc oaToolCall) Part {
	args := strings.TrimSpace(tc.Function.Arguments)
	if args == "" {
		args = "{}"
	}
	return Part{Type: PartToolUse, ID: tc.ID, Name: tc.Function.Name, Input: json.RawMessage(args)}
}

func oaStop(finish string, m Message) string {
	switch finish {
	case "tool_calls", "function_call":
		return StopToolUse
	case "length":
		return StopMaxTokens
	case "content_filter":
		return StopRefusal
	}
	if len(m.ToolCalls()) > 0 {
		return StopToolUse
	}
	return StopEnd
}

func oaUsageOf(u oaUsage) Usage {
	cached := u.PromptTokensDetails.CachedTokens
	return Usage{Input: u.PromptTokens - cached, Output: u.CompletionTokens, CacheRead: cached}
}
