// Package api exposes the supported HTTP contract and a bounded WebSocket transport.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"wemanageit/internal/platform"
)

// Each RPC uses the same protected HTTP handlers as an ordinary request. Identity
// is deliberately reloaded from the original credential, never from a frame.
type Module struct {
	Handler      http.Handler
	mu           sync.Mutex
	connections  map[string]int
	total        int
	PollInterval time.Duration
	Secure       bool
}

type Message struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Method string          `json:"method,omitempty"`
	Path   string          `json:"path,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
}
type Reply struct {
	ID       string          `json:"id"`
	Type     string          `json:"type"`
	Status   int             `json:"status"`
	Body     json.RawMessage `json:"body"`
	Location string          `json:"location,omitempty"`
}

func (m *Module) Register(private *http.ServeMux) {
	private.HandleFunc("GET /api/openapi.json", func(w http.ResponseWriter, r *http.Request) { platform.JSON(w, 200, Specification()) })
	private.HandleFunc("GET /api/ws", m.socket)
}

func resourcePath(raw string) bool {
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.Fragment != "" || u.RawPath != "" || strings.ContainsAny(u.Path, "\\\r\n") {
		return false
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	for _, prefix := range []string{"/api/environments", "/api/agents", "/api/agent-keys", "/api/stacks", "/api/stack-values", "/api/git", "/api/procedures", "/api/schedules", "/api/actions", "/api/monitoring", "/api/jobs", "/api/settings", "/api/audit", "/api/me"} {
		if u.Path == prefix || (prefix != "/api/me" && strings.HasPrefix(u.Path, prefix+"/")) {
			return true
		}
	}
	return false
}

type response struct {
	header   http.Header
	code     int
	body     bytes.Buffer
	overflow bool
}

func (w *response) Header() http.Header { return w.header }
func (w *response) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}
func (w *response) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = 200
	}
	if w.body.Len()+len(b) > 3<<20 {
		w.overflow = true
		return 0, errors.New("WebSocket response exceeds limit")
	}
	return w.body.Write(b)
}
func failure(id string, status int, message string) Reply {
	b, _ := json.Marshal(map[string]string{"error": message})
	return Reply{ID: id, Type: "response", Status: status, Body: b}
}
func (m *Module) dispatch(ctx context.Context, original *http.Request, frame Message) Reply {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if !resourcePath(frame.Path) {
		return failure(frame.ID, 400, "Use a supported /api resource path; account security requires HTTP")
	}
	switch frame.Method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		return failure(frame.ID, 400, "Use GET, POST, PUT or DELETE")
	}
	if frame.Method == "GET" && len(frame.Body) != 0 {
		return failure(frame.ID, 400, "GET requests cannot have a body")
	}
	req, err := http.NewRequestWithContext(ctx, frame.Method, frame.Path, bytes.NewReader(frame.Body))
	if err != nil {
		return failure(frame.ID, 400, "Invalid request path")
	}
	req.Host, req.RemoteAddr = original.Host, original.RemoteAddr
	for _, key := range []string{"Authorization", "Cookie"} {
		req.Header.Set(key, original.Header.Get(key))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	w := &response{header: make(http.Header)}
	m.Handler.ServeHTTP(w, req)
	if w.overflow {
		return failure(frame.ID, 413, "Response too large; use HTTP")
	}
	if w.code == 0 {
		w.code = 200
	}
	body := w.body.Bytes()
	if !json.Valid(body) {
		body, _ = json.Marshal(map[string]string{"text": string(body)})
	}
	return Reply{ID: frame.ID, Type: "response", Status: w.code, Body: body, Location: w.header.Get("Location")}
}

func (m *Module) socket(w http.ResponseWriter, r *http.Request) {
	// Browser cookies require an exact origin, including scheme. Non-browser
	// clients can omit Origin and authenticate with their Authorization header.
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		// Do not trust forwarded headers: TLS proxies must preserve the public Host.
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !strings.EqualFold(u.Host, r.Host) || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || ((r.TLS != nil || m.Secure) && u.Scheme != "https") {
			platform.Error(w, 403, "Cross-origin WebSocket rejected")
			return
		}
	} else if r.Header.Get("Authorization") == "" {
		platform.Error(w, 403, "Browser WebSockets require Origin")
		return
	}
	if r.URL.RawQuery != "" {
		platform.Error(w, 400, "WebSocket credentials and options must not appear in query strings")
		return
	}
	if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), "wmi.v1") {
		platform.Error(w, 400, "Request the wmi.v1 WebSocket subprotocol")
		return
	}
	id := platform.CurrentUser(r).ID
	m.mu.Lock()
	if m.connections == nil {
		m.connections = map[string]int{}
	}
	if m.total >= 64 || m.connections[id] >= 4 {
		m.mu.Unlock()
		platform.Error(w, 429, "WebSocket connection limit reached")
		return
	}
	m.total++
	m.connections[id]++
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.total--
		m.connections[id]--
		if m.connections[id] == 0 {
			delete(m.connections, id)
		}
		m.mu.Unlock()
	}()
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"wmi.v1"}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	if c.Subprotocol() != "wmi.v1" {
		c.Close(websocket.StatusPolicyViolation, "wmi.v1 required")
		return
	}
	c.SetReadLimit(2 << 20)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	frames := make(chan Message)
	go func() {
		defer cancel()
		for {
			kind, raw, err := c.Read(ctx)
			if err != nil {
				return
			}
			if kind != websocket.MessageText {
				c.Close(websocket.StatusUnsupportedData, "JSON text frames required")
				return
			}
			var f Message
			d := json.NewDecoder(bytes.NewReader(raw))
			d.DisallowUnknownFields()
			if !json.Valid(raw) || d.Decode(&f) != nil || len(f.ID) == 0 || len(f.ID) > 64 {
				c.Close(websocket.StatusPolicyViolation, "Invalid frame or request id")
				return
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	write := func(reply Reply) bool {
		writeCtx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		return wsjson.Write(writeCtx, c, reply) == nil
	}
	interval := m.PollInterval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()
	var subscription *Message
	var previous string
	for {
		select {
		case <-heartbeat.C:
			pingCtx, done := context.WithTimeout(ctx, 5*time.Second)
			err := c.Ping(pingCtx)
			done()
			if err != nil {
				return
			}
		case <-ctx.Done():
			c.Close(websocket.StatusGoingAway, "Connection ended; reconnect and read current state")
			return
		case frame := <-frames:
			var reply Reply
			switch frame.Type {
			case "request":
				reply = m.dispatch(ctx, r, frame)
			case "subscribe":
				if frame.Method != "GET" || !strings.HasPrefix(frame.Path, "/api/jobs/") || strings.ContainsAny(strings.TrimPrefix(frame.Path, "/api/jobs/"), "/?%") || strings.TrimPrefix(frame.Path, "/api/jobs/") == "settings" || len(frame.Body) != 0 {
					reply = failure(frame.ID, 400, "Subscribe with GET /api/jobs/{id}; one subscription per connection")
				} else {
					reply = m.dispatch(ctx, r, frame)
					if reply.Status == 200 {
						subscription = &frame
						previous = string(reply.Body)
						reply.Type = "snapshot"
					}
				}
			case "unsubscribe":
				subscription = nil
				previous = ""
				reply = Reply{ID: frame.ID, Type: "response", Status: 200, Body: json.RawMessage(`{"ok":true}`)}
			default:
				reply = failure(frame.ID, 400, "Use request, subscribe or unsubscribe")
			}
			if !write(reply) {
				return
			}
			if reply.Status == 401 {
				c.Close(websocket.StatusPolicyViolation, "Authentication expired")
				return
			}
		case <-ticker.C:
			// Revalidate even idle connections, including API-key revocation.
			probe := m.dispatch(ctx, r, Message{Type: "request", Method: "GET", Path: "/api/me"})
			if probe.Status != 200 {
				write(probe)
				c.Close(websocket.StatusPolicyViolation, "Authentication unavailable")
				return
			}
			if subscription != nil {
				reply := m.dispatch(ctx, r, *subscription)
				reply.Type = "snapshot"
				if reply.Status != 200 || string(reply.Body) != previous {
					if !write(reply) {
						return
					}
					previous = string(reply.Body)
				}
				if reply.Status != 200 {
					subscription = nil
				}
			}
		}
	}
}
