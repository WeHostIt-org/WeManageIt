package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// AgentGrant is what a coding agent's run may do with its token: call one
// model Credential through Core, which adds the key. The key itself never
// enters the sandbox. Unless API is on, the token opens nothing else.
type AgentGrant struct {
	Credential string `json:"credential"`
	Workspace  string `json:"workspace"`
	Flow       string `json:"flow"`
	Run        string `json:"run"`
	Node       string `json:"node"`
	// Model is the only model the run may use; empty allows any the
	// Credential and the workspace's AI policy do.
	Model string `json:"model,omitempty"`
	// MaxTokens ends the model calls once the run used this many; 0 is no
	// limit of its own.
	MaxTokens int64 `json:"maxTokens,omitempty"`
	// API also lets the token call the WeManageIt API as the run's user.
	API bool `json:"api,omitempty"`
	// Job and User are filled in from the token.
	Job  string        `json:"-"`
	User platform.User `json:"-"`
}

// AgentGrantOf reads the grant of a running coding agent's token.
func (m *Module) AgentGrantOf(ctx context.Context, token string) (AgentGrant, error) {
	var g AgentGrant
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT t.agent,t.job_id::text,u.id::text,u.username,u.role FROM action_tokens t JOIN jobs j ON j.id=t.job_id JOIN users u ON u.id=t.user_id
WHERE t.digest=$1 AND t.agent IS NOT NULL AND t.expires_at>now() AND j.state='running' AND NOT j.cancel_requested AND u.status='active'`, digest(token)).Scan(&raw, &g.Job, &g.User.ID, &g.User.Username, &g.User.Role)
	if err != nil {
		return g, errors.New("This token belongs to no running coding agent")
	}
	return g, json.Unmarshal(raw, &g)
}

// AgentImage runs coding agents whose sandbox template names no image: it
// has Node.js, npm, Python and Git.
const AgentImage = "node:24-bookworm"

// AgentUse is what a coding agent's model calls used, as Core counted it.
type AgentUse struct {
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Calls      int64  `json:"calls"`
	Input      int64  `json:"input"`
	Output     int64  `json:"output"`
	CacheRead  int64  `json:"cacheRead"`
	CacheWrite int64  `json:"cacheWrite"`
	Micros     int64  `json:"micros"`
	Unpriced   bool   `json:"unpriced"`
}

// Tokens are all the tokens used, as limits count them.
func (u AgentUse) Tokens() int64 { return u.Input + u.Output + u.CacheRead + u.CacheWrite }

// AgentUseOf reads what a run's agent used so far.
func (m *Module) AgentUseOf(ctx context.Context, job string) AgentUse {
	var u AgentUse
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT agent_use FROM action_results WHERE job_id::text=$1`, job).Scan(&raw) == nil && raw != nil {
		_ = json.Unmarshal(raw, &u)
	}
	return u
}

// AddAgentUse counts one model call of a run's agent.
func (m *Module) AddAgentUse(ctx context.Context, job string, add AgentUse) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var raw []byte
	if err = tx.QueryRow(ctx, `SELECT agent_use FROM action_results WHERE job_id::text=$1 FOR UPDATE`, job).Scan(&raw); err != nil {
		return err
	}
	var u AgentUse
	_ = json.Unmarshal(raw, &u)
	u.Provider, u.Model = add.Provider, add.Model
	u.Calls += add.Calls
	u.Input += add.Input
	u.Output += add.Output
	u.CacheRead += add.CacheRead
	u.CacheWrite += add.CacheWrite
	u.Micros += add.Micros
	u.Unpriced = u.Unpriced || add.Unpriced
	b, _ := json.Marshal(u)
	if _, err = tx.Exec(ctx, `UPDATE action_results SET agent_use=$2 WHERE job_id::text=$1`, job, b); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// maxAgentLine bounds one line of an agent's output that is read as JSON.
const maxAgentLine = 1 << 20

// agentLog turns the JSON lines a coding agent's CLI prints into lines a
// person can follow. Anything else passes through.
type agentLog struct {
	out io.Writer
	buf bytes.Buffer
	// skip drops the rest of a line that is too long.
	skip bool
	// What the agent said last, its session and turns; tail is the end of
	// the plain output of an agent that prints no events.
	answer, session string
	turns           int
	failed          bool
	events          bool
	tail            []byte
}

// maxAgentAnswer bounds the answer kept from an agent's output.
const maxAgentAnswer = 256 << 10

// result is what the run returns when the agent wrote no result of its
// own.
func (l *agentLog) result() []byte {
	out := map[string]any{"result": clip(l.answer, maxAgentAnswer)}
	if !l.events {
		out["result"] = strings.TrimSpace(strings.ToValidUTF8(string(l.tail), ""))
	}
	if l.session != "" {
		out["session"] = l.session
	}
	if l.turns > 0 {
		out["turns"] = l.turns
	}
	b, _ := json.Marshal(out)
	return b
}

// note keeps what the result needs from an event.
func (l *agentLog) note(e agentEvent) {
	l.events = true
	if e.Session != "" {
		l.session = e.Session
	}
	if e.Thread != "" {
		l.session = e.Thread
	}
	switch {
	case e.Type == "result":
		l.failed = e.IsError
		l.turns += e.Turns
		if e.Result != "" {
			l.answer = e.Result
		}
	case e.Type == "turn.completed":
		l.turns++
	case e.Type == "turn.failed":
		l.failed = true
	case e.Type == "item.completed" && e.Item != nil && e.Item.Type == "agent_message":
		l.answer = e.Item.Text
	}
}

func (l *agentLog) Write(b []byte) (int, error) {
	n := len(b)
	for len(b) > 0 {
		at := bytes.IndexByte(b, '\n')
		part := b
		if at >= 0 {
			part = b[:at]
		}
		if !l.skip {
			l.buf.Write(part)
			if l.buf.Len() > maxAgentLine {
				l.skip = true
				l.buf.Reset()
				fmt.Fprintln(l.out, "[a line over 1 MB was left out]")
			}
		}
		if at < 0 {
			break
		}
		if err := l.flush(); err != nil {
			return n, err
		}
		b = b[at+1:]
	}
	return n, nil
}

func (l *agentLog) flush() error {
	line := l.buf.String()
	l.buf.Reset()
	if l.skip {
		l.skip = false
		return nil
	}
	text, e, ok := agentLine(line)
	if ok {
		l.note(e)
	}
	if !ok {
		text = line
		if l.tail = append(append(l.tail, line...), '\n'); len(l.tail) > 64<<10 {
			l.tail = append([]byte{}, l.tail[len(l.tail)-32<<10:]...)
		}
	} else if text == "" {
		return nil
	}
	_, err := fmt.Fprintln(l.out, text)
	return err
}

// Close writes what is left without a line end.
func (l *agentLog) Close() error {
	if l.buf.Len() == 0 {
		return nil
	}
	return l.flush()
}

// clip shortens text for one log line.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// agentEvent is one event of `claude --output-format stream-json` or
// `codex exec --json`, as far as Core reads it.
type agentEvent struct {
	Session string          `json:"session_id"`
	Thread  string          `json:"thread_id"`
	Type    string          `json:"type"`
	Subtype string          `json:"subtype"`
	Model   string          `json:"model"`
	Message json.RawMessage `json:"message"`
	Result  string          `json:"result"`
	IsError bool            `json:"is_error"`
	Turns   int             `json:"num_turns"`
	Attempt int             `json:"attempt"`
	// Codex
	Item *struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Command string `json:"command"`
		Exit    *int   `json:"exit_code"`
		Query   string `json:"query"`
		Message string `json:"message"`
		Changes []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"changes"`
	} `json:"item"`
	Error json.RawMessage `json:"error"`
	Usage *struct {
		Input  int64 `json:"input_tokens"`
		Output int64 `json:"output_tokens"`
	} `json:"usage"`
}

// agentLine describes an event for the log; ok is false for anything
// else, and an empty text leaves the event out.
func agentLine(line string) (string, agentEvent, bool) {
	var e agentEvent
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &e) != nil || e.Type == "" {
		return "", e, false
	}
	text, ok := e.describe()
	return text, e, ok
}

func (e agentEvent) describe() (string, bool) {
	switch e.Type {
	case "system":
		switch e.Subtype {
		case "init":
			return "Agent started with " + e.Model + ".", true
		case "api_retry":
			return fmt.Sprintf("The model did not answer; trying again (%d).", e.Attempt), true
		}
		return "", true
	case "assistant", "user":
		var msg struct {
			Content json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(e.Message, &msg)
		var blocks []struct {
			Type    string          `json:"type"`
			Text    string          `json:"text"`
			Name    string          `json:"name"`
			Input   json.RawMessage `json:"input"`
			IsError bool            `json:"is_error"`
			Content json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(msg.Content, &blocks)
		out := []string{}
		for _, b := range blocks {
			switch {
			case b.Type == "text" && e.Type == "assistant":
				out = append(out, clip(b.Text, 4000))
			case b.Type == "tool_use":
				out = append(out, "> "+b.Name+" "+toolSubject(b.Input))
			case b.Type == "tool_result" && b.IsError:
				out = append(out, "  failed: "+clip(plainText(b.Content), 500))
			}
		}
		return strings.TrimSpace(strings.Join(out, "\n")), true
	case "result":
		if e.IsError {
			return "Agent stopped: " + clip(e.Result, 2000), true
		}
		return fmt.Sprintf("Agent finished after %d turns.", e.Turns), true
	case "thread.started", "turn.started", "item.updated", "stream_event", "rate_limit_event":
		return "", true
	case "turn.completed":
		if e.Usage != nil {
			return fmt.Sprintf("Turn finished: %d tokens in, %d out.", e.Usage.Input, e.Usage.Output), true
		}
		return "Turn finished.", true
	case "turn.failed", "error":
		text := plainText(e.Error)
		if text == "" {
			text = plainText(e.Message)
		}
		return "Agent error: " + clip(text, 2000), true
	case "item.started", "item.completed":
		if e.Item == nil {
			return "", true
		}
		done := e.Type == "item.completed"
		switch e.Item.Type {
		case "agent_message":
			return clip(e.Item.Text, 4000), true
		case "command_execution":
			if !done {
				return "> " + clip(e.Item.Command, 300), true
			}
			if e.Item.Exit != nil && *e.Item.Exit != 0 {
				return fmt.Sprintf("  exited with status %d", *e.Item.Exit), true
			}
		case "file_change":
			if done {
				out := []string{}
				for _, c := range e.Item.Changes {
					out = append(out, "> "+c.Kind+" "+c.Path)
				}
				return strings.Join(out, "\n"), true
			}
		case "web_search":
			if done {
				return "> search " + clip(e.Item.Query, 300), true
			}
		case "error":
			return "Agent warning: " + clip(e.Item.Message, 500), true
		}
		return "", true
	}
	return "", false
}

// toolSubject is what a tool call is about, for one line.
func toolSubject(raw json.RawMessage) string {
	var in map[string]any
	_ = json.Unmarshal(raw, &in)
	for _, k := range []string{"command", "file_path", "path", "pattern", "url", "query", "description", "prompt"} {
		if s, ok := in[k].(string); ok && s != "" {
			return clip(strings.ReplaceAll(s, "\n", " "), 300)
		}
	}
	return ""
}

// plainText reads text out of a string, a message or content blocks.
func plainText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &o) == nil && o.Message != "" {
		return o.Message
	}
	var list []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &list)
	out := []string{}
	for _, b := range list {
		out = append(out, b.Text)
	}
	return strings.Join(out, "\n")
}
