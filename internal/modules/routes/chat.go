package routes

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Chat nodes' chats: GET /hooks/chat/<path> describes the chat for its
// page (/chat/<path>, the web app's) or the widget (/chat/widget.js), and
// POST /chat/<path>/messages sends a message and streams the reply as
// server-sent events:
//   - token: {"text"}, more of the reply as the model writes it
//   - tool: {"tool", "state"}, a tool call starting, done or failed
//   - approval: {"tool", "approvalId"}, a tool call waiting for approval
//   - done: {"output"}, the whole reply, last
//   - error: {"error"}, last
//
// The Builder's Test Chat (testChat) gets a run event first: {"jobId"}.
//
// Unlike the run streams below /api, a chat stream never carries the run's
// output, step records or result, only these events. A public chat may be
// embedded by the sites its node allows, and needs its public token
// (X-Chat-Token, pub_...), which is kept as a digest and shown once when
// it is made; a signed-in chat is only on this server's own pages, since
// it runs as whoever is signed in. Every chat is rate-limited per route,
// per address and per session.

const (
	maxChatBody = 64 << 10
	// chatPerIP and chatPerSession are the messages a minute one address
	// and one session may send; a session sends one at a time.
	chatPerIP, chatPerSession = 30, 12
)

//go:embed chat-widget.js
var widgetJS []byte

func chatWidget(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(widgetJS)
}

// chatRoute finds the enabled chat route for a request's path, with its
// chat's description. A public chat needs its token.
func (m *Module) chatRoute(w http.ResponseWriter, r *http.Request) (Route, map[string]string, map[string]any, bool) {
	path := "/" + r.PathValue("path")
	if strings.HasPrefix(r.URL.Path, "/chat/") {
		var ok bool
		if path, ok = strings.CutSuffix(path, "/messages"); !ok {
			platform.Error(w, 404, "Send messages to /chat/<path>/messages")
			return Route{}, nil, nil, false
		}
	}
	route, params, _, ok := m.match(r.Context(), "chat", "POST", path)
	if ok && m.Flows != nil {
		if info, err := m.Flows.Chat(r.Context(), route.FlowID, route.NodeID); err == nil {
			if r.Method == "OPTIONS" || route.Auth != "none" || m.chatTokenOK(r, route) {
				return route, params, info, true
			}
		}
	}
	platform.Error(w, 404, "This chat is not available")
	return Route{}, nil, nil, false
}

func (m *Module) chatTokenOK(r *http.Request, route Route) bool {
	token := r.Header.Get("X-Chat-Token")
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	var want string
	if token == "" || m.DB.QueryRow(r.Context(), `SELECT chat_token FROM http_routes WHERE id=$1`, route.ID).Scan(&want) != nil || want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(digest(token)), []byte(want)) == 1
}

// chatOrigin allows a request from this server's pages and, for a public
// chat, the sites its node allows. It sets the CORS headers for those.
func chatOrigin(w http.ResponseWriter, r *http.Request, route Route, info map[string]any) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if u, err := url.Parse(origin); err == nil && strings.EqualFold(u.Host, r.Host) {
		return true
	}
	allowed, _ := info["allowedOrigins"].([]string)
	if route.Auth != "none" || !slices.Contains(allowed, strings.ToLower(origin)) {
		platform.Error(w, 403, "This chat may not be embedded on "+origin)
		return false
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Add("Vary", "Origin")
	h.Set("Access-Control-Allow-Methods", "GET, POST")
	h.Set("Access-Control-Allow-Headers", "Content-Type, X-Chat-Token")
	h.Set("Access-Control-Max-Age", "600")
	return true
}

func (m *Module) chatPreflight(w http.ResponseWriter, r *http.Request) {
	route, _, info, ok := m.chatRoute(w, r)
	if ok && chatOrigin(w, r, route, info) {
		w.WriteHeader(204)
	}
}

// chatInfo answers GET /hooks/chat/<path>: the chat, for its page or widget.
func (m *Module) chatInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	route, _, info, ok := m.chatRoute(w, r)
	if !ok || !chatOrigin(w, r, route, info) {
		return
	}
	delete(info, "allowedOrigins")
	info["signIn"] = route.Auth == "user"
	platform.JSON(w, 200, info)
}

// chatMessage answers POST /hooks/chat/<path>: the run starts with the
// message, and its reply streams back.
func (m *Module) chatMessage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	route, params, info, ok := m.chatRoute(w, r)
	if !ok || !chatOrigin(w, r, route, info) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxChatBody))
	if err != nil {
		platform.Error(w, 413, "Send a message of up to 32 KiB")
		return
	}
	var msg struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(body, &msg)
	now := time.Now()
	for _, l := range []struct {
		key              string
		rate, concurrent int
	}{
		{route.ID, route.RateLimit, route.MaxConcurrent},
		{route.ID + "|ip|" + platform.ClientIP(r), chatPerIP, 3},
		{route.ID + "|session|" + msg.SessionID, chatPerSession, 1},
	} {
		release, wait, ok := m.limits.acquire(l.key, l.rate, l.concurrent, now)
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
			platform.Error(w, 429, "Too many messages to this chat; try again shortly")
			return
		}
		defer release()
	}
	m.gate(w, r, route, body, func(w http.ResponseWriter, r *http.Request) {
		req := request(r, params, body, false)
		var who platform.User
		if route.Auth == "user" {
			who = platform.CurrentUser(r)
			req["user"] = map[string]any{"id": who.ID, "username": who.Username}
		} else if who, err = m.owner(r.Context(), route); err != nil {
			platform.Error(w, 503, "This chat is not available")
			return
		}
		starter, err := m.Flows.PrepareTrigger(r.Context(), route.FlowID, route.NodeID, req)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		tx, err := m.DB.Begin(r.Context())
		if err != nil {
			platform.Error(w, 503, "Could not send the message")
			return
		}
		defer tx.Rollback(r.Context())
		job, ref, err := starter(r.Context(), tx, who, true)
		if err == nil {
			err = tx.Commit(r.Context())
		}
		if err != nil {
			m.failed(w, err)
			return
		}
		m.chatStream(w, r, route, job, ref, false)
	})
}

// testChat answers POST /api/flows/{id}/nodes/{node}/test-chat: the
// Builder's Test Chat sends a message to the saved Flow's Chat node as the
// signed-in person, whether the chat is public or not, and streams the
// reply as the chat page gets it, after a run event naming the run.
func (m *Module) testChat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	route, ok := m.chatNode(w, r, 2)
	if !ok {
		return
	}
	if m.Flows == nil {
		platform.Error(w, 404, "This chat is not available")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxChatBody))
	if err != nil {
		platform.Error(w, 413, "Send a message of up to 32 KiB")
		return
	}
	who := platform.CurrentUser(r)
	release, wait, ok := m.limits.acquire(route.ID+"|test|"+who.ID, chatPerSession, 1, time.Now())
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
		platform.Error(w, 429, "Wait for the reply before sending another message")
		return
	}
	defer release()
	req := request(r, map[string]string{}, body, false)
	req["user"] = map[string]any{"id": who.ID, "username": who.Username}
	starter, err := m.Flows.PrepareTrigger(r.Context(), route.FlowID, route.NodeID, req)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Could not send the message")
		return
	}
	defer tx.Rollback(r.Context())
	job, ref, err := starter(r.Context(), tx, who, true)
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		m.failed(w, err)
		return
	}
	platform.Audit(m.DB, r, "flow.chat.test", route.FlowID+"/"+route.NodeID, "success")
	m.chatStream(w, r, route, job, ref, true)
}

// chatStream streams a chat run's reply until the run ends or the route's
// timeout passes. A Builder test (test) first names the run, and sees
// tools as a signed-in chat does.
func (m *Module) chatStream(w http.ResponseWriter, r *http.Request, route Route, job, ref string, test bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		platform.Error(w, 500, "Streaming is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	send := func(event string, data any) {
		raw, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		flusher.Flush()
	}
	signedIn := route.Auth == "user" || test
	if test {
		send("run", map[string]any{"jobId": job})
	}
	ctx := r.Context()
	deadline, ping := time.Now().Add(time.Duration(route.TimeoutSeconds)*time.Second), time.Now()
	sent, partial := 0, ""
	for {
		// Whether it answered or ended is asked first, so that what the run
		// wrote before that is sent before the reply.
		resp, answered := m.Flows.Response(ctx, job)
		var state, message string
		var result json.RawMessage
		if !answered {
			if state, message, result = m.Outcome(ctx, ref); state != "" {
				resp, answered = m.Flows.Response(ctx, job)
			}
		}
		if j, err := m.Jobs.Get(ctx, job); err == nil && len(j.Output) > sent {
			lines := strings.Split(partial+j.Output[sent:], "\n")
			sent, partial = len(j.Output), lines[len(lines)-1]
			for _, l := range lines[:len(lines)-1] {
				if ev, ok := chatEvent(l, signedIn); ok {
					send(ev["type"].(string), ev)
				}
			}
		}
		if answered {
			send("done", map[string]any{"output": chatReply(resp.Body)})
			return
		}
		if state != "" {
			if state == "succeeded" {
				send("done", map[string]any{"output": chatReply(result)})
			} else if signedIn && message != "" {
				send("error", map[string]any{"error": message})
			} else {
				send("error", map[string]any{"error": "The assistant could not answer; try again"})
			}
			return
		}
		if time.Since(ping) > 15*time.Second {
			fmt.Fprint(w, ": still thinking\n\n")
			flusher.Flush()
			ping = time.Now()
		}
		if time.Now().After(deadline) {
			send("error", map[string]any{"error": "The assistant is taking too long; try again shortly"})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// chatEvent is an output line's event a chat may see, with only its
// public fields; an approval's ID only for someone signed in, who may be
// the one to approve it.
func chatEvent(line string, signedIn bool) (map[string]any, bool) {
	i := strings.Index(line, eventPrefix)
	if i < 0 {
		return nil, false
	}
	var ev map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(line[i+len(eventPrefix):])), &ev) != nil {
		return nil, false
	}
	t, _ := ev["type"].(string)
	switch t {
	case "token":
		text, _ := ev["text"].(string)
		return map[string]any{"type": t, "text": text}, text != ""
	case "tool":
		return map[string]any{"type": t, "tool": ev["tool"], "state": ev["state"]}, true
	case "approval":
		out := map[string]any{"type": t, "tool": ev["tool"]}
		if signedIn {
			out["approvalId"] = ev["approvalId"]
		}
		return out, true
	}
	return nil, false
}

// chatReply is the text a run answered with: a Respond to Webhook node's
// body or the run's result, taking an agent's output or a text field from
// the first item, else the JSON.
func chatReply(raw []byte) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	for range 4 {
		switch x := v.(type) {
		case string:
			return x
		case []any:
			if len(x) == 0 {
				return ""
			}
			v = x[0]
			continue
		case map[string]any:
			if j, ok := x["json"].(map[string]any); ok && len(x) <= 3 {
				v = j
				continue
			}
			for _, k := range []string{"output", "text", "message", "reply"} {
				if s, ok := x[k].(string); ok {
					return s
				}
			}
		}
		break
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

// ChatSettings is a Chat node's chat as the Builder shows it.
type ChatSettings struct {
	Path     string `json:"path"`
	Public   bool   `json:"public"`
	HasToken bool   `json:"hasToken"`
	Enabled  bool   `json:"enabled"`
}

// chatNode finds a Chat node's route, for a caller with at least level on
// its Flow.
func (m *Module) chatNode(w http.ResponseWriter, r *http.Request, level int) (Route, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return Route{}, false
	}
	route, err := m.nodeRoute(r.Context(), r.PathValue("id"), r.PathValue("node"))
	if err != nil || route.Surface != "chat" {
		platform.Error(w, 404, "Save the Flow first: the Chat node has no chat yet")
		return Route{}, false
	}
	if got, _ := workspaces.CallerItemLevel(r.Context(), m.DB, "flow", route.FlowID); got < level {
		platform.Error(w, 404, "Flow not found")
		return Route{}, false
	}
	return route, true
}

// chatSettings answers GET /api/flows/{id}/nodes/{node}/chat.
func (m *Module) chatSettings(w http.ResponseWriter, r *http.Request) {
	route, ok := m.chatNode(w, r, 1)
	if !ok {
		return
	}
	var token string
	_ = m.DB.QueryRow(r.Context(), `SELECT chat_token FROM http_routes WHERE id=$1`, route.ID).Scan(&token)
	platform.JSON(w, 200, ChatSettings{Path: route.Path, Public: route.Auth == "none", HasToken: token != "", Enabled: route.Enabled})
}

// rotateChatToken answers POST /api/flows/{id}/nodes/{node}/chat-token: a
// new public token, shown once; the old one stops working.
func (m *Module) rotateChatToken(w http.ResponseWriter, r *http.Request) {
	route, ok := m.chatNode(w, r, 3)
	if !ok {
		return
	}
	if route.Auth != "none" {
		platform.Error(w, 400, "Only a public chat has a token; this one asks people to sign in")
		return
	}
	token := secret("pub_")
	if _, err := m.DB.Exec(r.Context(), `UPDATE http_routes SET chat_token=$2,updated_at=now() WHERE id=$1`, route.ID, digest(token)); err != nil {
		platform.Error(w, 500, "Could not make a token")
		return
	}
	platform.Audit(m.DB, r, "flow.chat.token.rotate", route.FlowID+"/"+route.NodeID, "success")
	platform.JSON(w, 200, map[string]string{"token": token})
}
