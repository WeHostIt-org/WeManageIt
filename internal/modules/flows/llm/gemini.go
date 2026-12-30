package llm

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// geminiCallID starts the IDs given to calls Gemini sent without one.
const geminiCallID = "call_wmi_"

// gemini calls Google's generateContent API.
type gemini struct {
	base  string
	model string
	doer  Doer
}

type gmPart struct {
	Text             string      `json:"text,omitempty"`
	InlineData       *gmBlob     `json:"inlineData,omitempty"`
	FunctionCall     *gmCall     `json:"functionCall,omitempty"`
	FunctionResponse *gmResponse `json:"functionResponse,omitempty"`
	ThoughtSignature string      `json:"thoughtSignature,omitempty"`
	Thought          bool        `json:"thought,omitempty"`
	// ToolCall and ToolResponse are Google's own searches, sent back as
	// they came.
	ToolCall     json.RawMessage `json:"toolCall,omitempty"`
	ToolResponse json.RawMessage `json:"toolResponse,omitempty"`
}

type gmBlob struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type gmCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type gmResponse struct {
	ID       string         `json:"id,omitempty"`
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type gmContent struct {
	Role  string   `json:"role,omitempty"`
	Parts []gmPart `json:"parts"`
}

type gmReply struct {
	Candidates []struct {
		Content      gmContent `json:"content"`
		FinishReason string    `json:"finishReason"`
		Grounding    struct {
			WebSearchQueries []string `json:"webSearchQueries"`
			GroundingChunks  []struct {
				Web struct {
					URI   string `json:"uri"`
					Title string `json:"title"`
				} `json:"web"`
			} `json:"groundingChunks"`
		} `json:"groundingMetadata"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount        int64 `json:"promptTokenCount"`
		CandidatesTokenCount    int64 `json:"candidatesTokenCount"`
		ThoughtsTokenCount      int64 `json:"thoughtsTokenCount"`
		CachedContentTokenCount int64 `json:"cachedContentTokenCount"`
	} `json:"usageMetadata"`
	ModelVersion   string `json:"modelVersion"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
}

func gmContents(msgs []Message) []gmContent {
	// A function response names its call; the calls are earlier.
	names := map[string]string{}
	// Google's call IDs go back with the call and its answer; ours do not.
	idOf := func(id string) string {
		if strings.HasPrefix(id, geminiCallID) {
			return ""
		}
		return id
	}
	var out []gmContent
	for _, m := range msgs {
		c := gmContent{Role: "user"}
		if m.Role == "assistant" {
			c.Role = "model"
		}
		for _, p := range m.Content {
			switch p.Type {
			case PartText:
				if p.Text != "" {
					c.Parts = append(c.Parts, gmPart{Text: p.Text})
				}
			case PartImage:
				c.Parts = append(c.Parts, gmPart{InlineData: &gmBlob{MimeType: p.MediaType, Data: p.Data}})
			case PartToolUse:
				names[p.ID] = p.Name
				gp := gmPart{FunctionCall: &gmCall{ID: idOf(p.ID), Name: p.Name, Args: p.Input}}
				// Gemini's thought signature rides on the call it came with.
				if p.Raw != nil {
					var sig struct{ Signature string }
					if json.Unmarshal(p.Raw, &sig) == nil {
						gp.ThoughtSignature = sig.Signature
					}
				}
				c.Parts = append(c.Parts, gp)
			case PartOpaque:
				var gp gmPart
				if p.Provider == "gemini" && json.Unmarshal(p.Raw, &gp) == nil {
					c.Parts = append(c.Parts, gp)
				}
			case PartToolResult:
				var res any
				if json.Unmarshal([]byte(p.Text), &res) != nil {
					res = p.Text
				}
				key := "result"
				if p.IsError {
					key = "error"
				}
				c.Parts = append(c.Parts, gmPart{FunctionResponse: &gmResponse{ID: idOf(p.ToolUseID), Name: names[p.ToolUseID], Response: map[string]any{key: res}}})
			}
		}
		if len(c.Parts) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// gmSchema keeps the JSON Schema keywords Gemini's function declarations
// take.
func gmSchema(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			switch k {
			case "type", "description", "enum", "items", "properties", "required", "format", "nullable", "minimum", "maximum":
				out[k] = gmSchema(e)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = gmSchema(e)
		}
		return out
	}
	return v
}

func (g *gemini) Chat(ctx context.Context, req Request) (Response, error) {
	body := map[string]any{"contents": gmContents(req.Messages)}
	if req.System != "" {
		body["systemInstruction"] = map[string]any{"parts": []map[string]any{{"text": req.System}}}
	}
	cfg := map[string]any{}
	if req.MaxTokens > 0 {
		cfg["maxOutputTokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		cfg["temperature"] = *req.Temperature
	}
	if req.JSONSchema != nil {
		cfg["responseMimeType"] = "application/json"
		cfg["responseSchema"] = gmSchema(req.JSONSchema)
	}
	if len(cfg) > 0 {
		body["generationConfig"] = cfg
	}
	var tools []map[string]any
	if ws := req.WebSearch; ws != nil {
		if len(ws.Allowed)+len(ws.Blocked) > 0 {
			return Response{}, errors.New("Google Search takes no list of domains; leave the web search domains empty for Gemini")
		}
		tools = append(tools, map[string]any{"googleSearch": map[string]any{}})
		if len(req.Tools) > 0 {
			body["toolConfig"] = map[string]any{"includeServerSideToolInvocations": true, "functionCallingConfig": map[string]any{"mode": "VALIDATED"}}
		}
	}
	if len(req.Tools) > 0 {
		decls := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			decls[i] = map[string]any{"name": t.Name, "description": t.Description, "parameters": gmSchema(t.Schema)}
		}
		tools = append(tools, map[string]any{"functionDeclarations": decls})
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	raw, _ := json.Marshal(body)
	method := "generateContent"
	if req.Stream {
		method = "streamGenerateContent?alt=sse"
	}
	u := fmt.Sprintf("%s/models/%s:%s", g.base, url.PathEscape(g.model), method)
	hr, err := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(raw))
	if err != nil {
		return Response{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	res, err := g.doer.Do(hr)
	if err != nil {
		return Response{}, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return Response{}, httpError("Gemini", res)
	}
	r := Response{Message: Message{Role: "assistant"}}
	var text strings.Builder
	finish, blocked := "", ""
	add := func(reply gmReply) {
		if reply.ModelVersion != "" {
			r.Model = reply.ModelVersion
		}
		if u := reply.UsageMetadata; u.PromptTokenCount+u.CandidatesTokenCount > 0 {
			searches := r.Usage.WebSearches
			r.Usage = Usage{WebSearches: searches, Input: u.PromptTokenCount - u.CachedContentTokenCount, Output: u.CandidatesTokenCount + u.ThoughtsTokenCount,
				CacheRead: u.CachedContentTokenCount}
		}
		if reply.PromptFeedback != nil && reply.PromptFeedback.BlockReason != "" {
			blocked = reply.PromptFeedback.BlockReason
		}
		for _, c := range reply.Candidates {
			if c.FinishReason != "" {
				finish = c.FinishReason
			}
			r.Usage.WebSearches = max(r.Usage.WebSearches, int64(len(c.Grounding.WebSearchQueries)))
			for _, g := range c.Grounding.GroundingChunks {
				r.Sources = addSource(r.Sources, g.Web.Title, g.Web.URI)
			}
			for _, p := range c.Content.Parts {
				switch {
				case p.Thought:
				case p.ToolCall != nil || p.ToolResponse != nil:
					raw, _ := json.Marshal(p)
					r.Message.Content = append(r.Message.Content, Part{Type: PartOpaque, Provider: "gemini", Raw: raw})
				case p.FunctionCall != nil:
					id := p.FunctionCall.ID
					if id == "" {
						// An ID names one call of a whole conversation:
						// approvals and resumed runs go by it.
						id = geminiCallID + rand.Text()
					}
					args := p.FunctionCall.Args
					if len(args) == 0 {
						args = json.RawMessage("{}")
					}
					part := Part{Type: PartToolUse, ID: id, Name: p.FunctionCall.Name, Input: args}
					if p.ThoughtSignature != "" {
						part.Raw, _ = json.Marshal(map[string]string{"signature": p.ThoughtSignature})
					}
					r.Message.Content = append(r.Message.Content, part)
				case p.Text != "":
					text.WriteString(p.Text)
					if req.OnText != nil {
						req.OnText(p.Text)
					}
				}
			}
		}
	}
	if req.Stream && strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		err = readSSE(res.Body, func(data string) bool {
			var reply gmReply
			if json.Unmarshal([]byte(data), &reply) == nil {
				add(reply)
			}
			return true
		})
	} else {
		var reply gmReply
		if err = json.NewDecoder(io.LimitReader(res.Body, maxReply)).Decode(&reply); err == nil {
			add(reply)
		}
	}
	if err != nil {
		return Response{}, err
	}
	if text.Len() > 0 {
		r.Message.Content = append([]Part{{Type: PartText, Text: text.String()}}, r.Message.Content...)
	}
	switch {
	case blocked != "" || finish == "SAFETY" || finish == "PROHIBITED_CONTENT" || finish == "BLOCKLIST" || finish == "RECITATION":
		r.StopReason = StopRefusal
	case len(r.Message.ToolCalls()) > 0:
		r.StopReason = StopToolUse
	case finish == "MAX_TOKENS":
		r.StopReason = StopMaxTokens
	default:
		r.StopReason = StopEnd
	}
	return r, nil
}
