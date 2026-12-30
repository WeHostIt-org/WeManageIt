// Package llm talks to language models for the AI nodes (docs/FLOWS-AI.md)
// in one neutral shape: messages of text, tool calls and tool results,
// tools with JSON schemas, and usage. Three adapters cover the providers:
// Anthropic natively through its Go SDK, the OpenAI Chat Completions shape
// (OpenAI, xAI, DeepSeek, Mistral, Ollama and compatible endpoints), and
// Gemini natively. Adapters never hold a key: every request goes through a
// Doer, which in Core is the Credentials service that adds the key at
// egress, so a key never reaches a node, an item or a log.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Doer sends a request; Core's adds the Credential's key at egress.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// DoerFunc is a Doer of a function.
type DoerFunc func(*http.Request) (*http.Response, error)

func (f DoerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

// Part types.
const (
	PartText       = "text"
	PartImage      = "image"
	PartToolUse    = "tool_use"
	PartToolResult = "tool_result"
	// PartOpaque is a provider's own block that must go back to it as it
	// came within one conversation turn, such as Claude's thinking. It is
	// never stored in conversation memory.
	PartOpaque = "opaque"
)

// Part is one piece of a message.
type Part struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	// MediaType and Data (base64) are an image's.
	MediaType string `json:"mediaType,omitempty"`
	Data      string `json:"data,omitempty"`
	// ID, Name and Input are a tool call's.
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// ToolUseID, Text and IsError are a tool result's.
	ToolUseID string `json:"toolUseId,omitempty"`
	IsError   bool   `json:"isError,omitempty"`
	// Provider and Raw are an opaque block's, or a cited text's as its
	// provider wrote it.
	Provider string          `json:"provider,omitempty"`
	Raw      json.RawMessage `json:"raw,omitempty"`
}

// Message is a user or assistant turn.
type Message struct {
	Role    string `json:"role"`
	Content []Part `json:"content"`
}

// Text is a message of text.
func Text(role, text string) Message {
	return Message{Role: role, Content: []Part{{Type: PartText, Text: text}}}
}

// TextOf is a message's text.
func (m Message) TextOf() string {
	var b strings.Builder
	for _, p := range m.Content {
		if p.Type == PartText {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// ToolCalls are a message's tool calls.
func (m Message) ToolCalls() []Part {
	var out []Part
	for _, p := range m.Content {
		if p.Type == PartToolUse {
			out = append(out, p)
		}
	}
	return out
}

// WithoutOpaque drops provider blocks, for memory kept across runs.
func WithoutOpaque(msgs []Message) []Message {
	out := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		c := Message{Role: m.Role}
		for _, p := range m.Content {
			if p.Type != PartOpaque {
				if p.Type == PartText {
					// A cited text's raw block names search results that
					// are dropped here.
					p.Provider, p.Raw = "", nil
				}
				c.Content = append(c.Content, p)
			}
		}
		if len(c.Content) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// Tool is a tool the model may call.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"schema"`
}

// Required are a JSON schema's required properties, whether the schema
// was built here or read from JSON.
func Required(schema map[string]any) []string {
	switch r := schema["required"].(type) {
	case []string:
		return r
	case []any:
		out := make([]string, 0, len(r))
		for _, v := range r {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Request is one call to a model.
type Request struct {
	Model    string
	System   string
	Messages []Message
	Tools    []Tool
	// MaxTokens caps the reply; 0 is the adapter's default.
	MaxTokens int
	// Effort is Claude's low, medium, high, xhigh or max; empty is the
	// model's default. Other providers ignore it.
	Effort string
	// Temperature is sent only when set, and never to Claude models,
	// which reject sampling parameters.
	Temperature *float64
	// JSONSchema asks for a reply that is JSON of this schema.
	JSONSchema map[string]any
	// Stream sends the reply's text to OnText as it is written.
	Stream bool
	OnText func(string)
	// WebSearch lets the model search the web with its provider's own
	// search; nil does not.
	WebSearch *WebSearch
}

// WebSearch are the settings of a provider's own web search. Providers
// take different ones: a setting one does not take is an error, never
// dropped (websearch.go).
type WebSearch struct {
	// MaxUses caps the searches in one reply; 0 is the provider's default.
	MaxUses int
	// Allowed and Blocked are domains; at most one of them is set.
	Allowed, Blocked []string
}

// Source is a web page a reply cites.
type Source struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Stop reasons.
const (
	StopEnd       = "end"
	StopToolUse   = "tool_use"
	StopMaxTokens = "max_tokens"
	StopRefusal   = "refusal"
	// StopPause is a turn the provider paused in the middle of its own
	// tool calls: sending the reply back carries on.
	StopPause = "pause"
)

// Usage is what a call used, in tokens.
type Usage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cacheRead,omitempty"`
	CacheWrite int64 `json:"cacheWrite,omitempty"`
	// WebSearches are the provider's own web searches.
	WebSearches int64 `json:"webSearches,omitempty"`
}

// Add sums usage.
func (u *Usage) Add(o Usage) {
	u.Input += o.Input
	u.Output += o.Output
	u.CacheRead += o.CacheRead
	u.CacheWrite += o.CacheWrite
	u.WebSearches += o.WebSearches
}

// Total is every token counted.
func (u Usage) Total() int64 { return u.Input + u.Output + u.CacheRead + u.CacheWrite }

// Response is a model's reply.
type Response struct {
	Message    Message
	StopReason string
	Usage      Usage
	// Model is the model that answered, as the provider names it.
	Model string
	// Sources are the web pages the reply cites.
	Sources []Source
}

// Model is a provider's model.
type Model interface {
	Chat(ctx context.Context, req Request) (Response, error)
}

// Error is a provider's refusal of a request: its HTTP status and
// message. It never holds a key: providers do not echo them, and Core
// hides a Credential's secrets in run output anyway.
type Error struct {
	Provider string
	Status   int
	Message  string
}

func (e *Error) Error() string {
	switch e.Status {
	case 401, 403:
		return fmt.Sprintf("%s refused the Credential (%d): %s", e.Provider, e.Status, e.Message)
	case 429:
		return fmt.Sprintf("%s is rate limiting this key (429): %s", e.Provider, e.Message)
	}
	return fmt.Sprintf("%s answered %d: %s", e.Provider, e.Status, e.Message)
}

// Retryable says a failed call may succeed later.
func Retryable(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Status == 429 || e.Status >= 500)
}

// httpError reads a provider's error response.
func httpError(provider string, res *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	msg := strings.TrimSpace(string(b))
	var shaped struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(b, &shaped) == nil && shaped.Error != nil {
		switch e := shaped.Error.(type) {
		case string:
			msg = e
		case map[string]any:
			if s, ok := e["message"].(string); ok {
				msg = s
			}
		}
	}
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	if msg == "" {
		msg = http.StatusText(res.StatusCode)
	}
	return &Error{Provider: provider, Status: res.StatusCode, Message: msg}
}

// maxReply caps a reply read whole.
const maxReply = 32 << 20
