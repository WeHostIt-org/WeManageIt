package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
)

// claude calls Anthropic's Messages API through the official Go SDK. The
// SDK's own key and environment are never used: requests go to doer,
// which adds the Credential's key, with any key header the SDK set
// removed first.
type claude struct {
	client anthropic.Client
	model  string
}

// noKey stands in for the key in the SDK; egress replaces it.
const noKey = "added-at-egress"

func newAnthropic(base, model string, doer Doer) *claude {
	c := anthropic.NewClient(
		option.WithBaseURL(base+"/"),
		option.WithAPIKey(noKey),
		option.WithHTTPClient(stripKeys{doer}),
		// The caller retries, asking the AI policy before every attempt.
		option.WithMaxRetries(0),
	)
	return &claude{client: c, model: model}
}

// stripKeys drops the key headers the SDK set (from the environment, say)
// so that only the Credential's reaches Anthropic.
type stripKeys struct{ doer Doer }

func (s stripKeys) Do(req *http.Request) (*http.Response, error) {
	req.Header.Del("X-Api-Key")
	req.Header.Del("Authorization")
	return s.doer.Do(req)
}

// claudeMaxTokens is a reply's default cap; streaming keeps long replies
// within the request timeout.
const claudeMaxTokens = 16000

func (c *claude) Chat(ctx context.Context, req Request) (Response, error) {
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(c.model),
		MaxTokens: int64(req.MaxTokens),
		Messages:  claudeMessages(req.Messages),
	}
	if params.MaxTokens <= 0 {
		params.MaxTokens = claudeMaxTokens
	}
	if req.System != "" {
		params.System = []anthropic.TextBlockParam{{Text: req.System}}
	}
	for _, t := range req.Tools {
		props, _ := t.Schema["properties"]
		if props == nil {
			props = map[string]any{}
		}
		required := Required(t.Schema)
		tp := anthropic.ToolParam{Name: t.Name, Description: anthropic.String(t.Description),
			InputSchema: anthropic.ToolInputSchemaParam{Properties: props, Required: required}}
		if req.Stream {
			// Inputs stream as they are written; the agent checks each
			// against its schema before running the tool.
			tp.EagerInputStreaming = anthropic.Bool(true)
		}
		params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfTool: &tp})
	}
	if ws := req.WebSearch; ws != nil {
		// The basic version: every model and platform takes it, and it
		// searches without running code on Anthropic's side.
		wp := anthropic.WebSearchTool20250305Param{AllowedDomains: ws.Allowed, BlockedDomains: ws.Blocked}
		if ws.MaxUses > 0 {
			wp.MaxUses = anthropic.Int(int64(ws.MaxUses))
		}
		params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfWebSearchTool20250305: &wp})
	}
	if req.Effort != "" {
		params.OutputConfig.Effort = anthropic.OutputConfigEffort(req.Effort)
	}
	if req.JSONSchema != nil {
		params.OutputConfig.Format = anthropic.JSONOutputFormatParam{Schema: req.JSONSchema}
	}
	// Tools and the system prompt are the same on every turn of a run:
	// cache them.
	params.CacheControl = anthropic.NewCacheControlEphemeralParam()
	var msg anthropic.Message
	if req.Stream {
		stream := c.client.Messages.NewStreaming(ctx, params)
		for stream.Next() {
			ev := stream.Current()
			if err := msg.Accumulate(ev); err != nil {
				return Response{}, err
			}
			if d, ok := ev.AsAny().(anthropic.ContentBlockDeltaEvent); ok && req.OnText != nil {
				if t, ok := d.Delta.AsAny().(anthropic.TextDelta); ok && t.Text != "" {
					req.OnText(t.Text)
				}
			}
		}
		if err := stream.Err(); err != nil {
			return Response{}, claudeError(err)
		}
	} else {
		res, err := c.client.Messages.New(ctx, params)
		if err != nil {
			return Response{}, claudeError(err)
		}
		msg = *res
	}
	return claudeResponse(msg), nil
}

func claudeError(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		e := &Error{Provider: "Anthropic", Status: apiErr.StatusCode, Message: http.StatusText(apiErr.StatusCode)}
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(apiErr.RawJSON()), &body) == nil && body.Error.Message != "" {
			e.Message = body.Error.Message
		}
		return e
	}
	return err
}

func claudeMessages(msgs []Message) []anthropic.MessageParam {
	out := make([]anthropic.MessageParam, 0, len(msgs))
	for _, m := range msgs {
		var blocks []anthropic.ContentBlockParamUnion
		for _, p := range m.Content {
			switch p.Type {
			case PartText:
				if p.Provider == "anthropic" && len(p.Raw) > 0 {
					blocks = append(blocks, param.Override[anthropic.ContentBlockParamUnion](p.Raw))
				} else if p.Text != "" {
					blocks = append(blocks, anthropic.NewTextBlock(p.Text))
				}
			case PartImage:
				blocks = append(blocks, anthropic.NewImageBlockBase64(p.MediaType, p.Data))
			case PartToolUse:
				var input any = map[string]any{}
				if len(p.Input) > 0 {
					_ = json.Unmarshal(p.Input, &input)
				}
				blocks = append(blocks, anthropic.NewToolUseBlock(p.ID, input, p.Name))
			case PartToolResult:
				blocks = append(blocks, anthropic.NewToolResultBlock(p.ToolUseID, p.Text, p.IsError))
			case PartOpaque:
				if p.Provider != "anthropic" {
					continue
				}
				var b struct{ Type, Thinking, Signature, Data string }
				if json.Unmarshal(p.Raw, &b) != nil {
					continue
				}
				switch b.Type {
				case "thinking":
					blocks = append(blocks, anthropic.NewThinkingBlock(b.Signature, b.Thinking))
				case "redacted_thinking":
					blocks = append(blocks, anthropic.NewRedactedThinkingBlock(b.Data))
				case "server_tool_use", "web_search_tool_result":
					blocks = append(blocks, param.Override[anthropic.ContentBlockParamUnion](p.Raw))
				}
			}
		}
		if len(blocks) == 0 {
			continue
		}
		if m.Role == "assistant" {
			out = append(out, anthropic.NewAssistantMessage(blocks...))
		} else {
			out = append(out, anthropic.NewUserMessage(blocks...))
		}
	}
	return out
}

func claudeResponse(msg anthropic.Message) Response {
	r := Response{Model: string(msg.Model), Message: Message{Role: "assistant"}}
	for _, b := range msg.Content {
		switch v := b.AsAny().(type) {
		case anthropic.TextBlock:
			part := Part{Type: PartText, Text: v.Text}
			if len(v.Citations) > 0 {
				part.Provider, part.Raw = "anthropic", claudeRaw(b)
				for _, c := range v.Citations {
					r.Sources = addSource(r.Sources, c.Title, c.URL)
				}
			}
			r.Message.Content = append(r.Message.Content, part)
		case anthropic.ServerToolUseBlock, anthropic.WebSearchToolResultBlock:
			r.Message.Content = append(r.Message.Content, Part{Type: PartOpaque, Provider: "anthropic", Raw: claudeRaw(b)})
		case anthropic.ToolUseBlock:
			input := json.RawMessage(v.JSON.Input.Raw())
			if len(input) == 0 {
				input = v.Input
			}
			r.Message.Content = append(r.Message.Content, Part{Type: PartToolUse, ID: v.ID, Name: v.Name, Input: input})
		case anthropic.ThinkingBlock:
			raw, _ := json.Marshal(map[string]string{"type": "thinking", "thinking": v.Thinking, "signature": v.Signature})
			r.Message.Content = append(r.Message.Content, Part{Type: PartOpaque, Provider: "anthropic", Raw: raw})
		case anthropic.RedactedThinkingBlock:
			raw, _ := json.Marshal(map[string]string{"type": "redacted_thinking", "data": v.Data})
			r.Message.Content = append(r.Message.Content, Part{Type: PartOpaque, Provider: "anthropic", Raw: raw})
		}
	}
	switch msg.StopReason {
	case anthropic.StopReasonToolUse:
		r.StopReason = StopToolUse
	case anthropic.StopReasonMaxTokens, anthropic.StopReasonModelContextWindowExceeded:
		r.StopReason = StopMaxTokens
	case anthropic.StopReasonPauseTurn:
		r.StopReason = StopPause
	case anthropic.StopReasonRefusal:
		r.StopReason = StopRefusal
	default:
		r.StopReason = StopEnd
	}
	r.Usage = Usage{Input: msg.Usage.InputTokens, Output: msg.Usage.OutputTokens,
		CacheRead: msg.Usage.CacheReadInputTokens, CacheWrite: msg.Usage.CacheCreationInputTokens,
		WebSearches: msg.Usage.ServerToolUse.WebSearchRequests}
	return r
}

// claudeRaw is a content block as Anthropic sent it, for sending back.
func claudeRaw(b anthropic.ContentBlockUnion) json.RawMessage {
	return json.RawMessage(b.RawJSON())
}
