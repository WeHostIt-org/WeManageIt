// Package kumafake is an in-process Uptime Kuma for tests: the Engine.IO v4
// handshake and Socket.IO events over a WebSocket (login with optional 2FA,
// the lists Kuma sends after login, tags, maintenance links, status pages
// and heartbeats) and the public status page JSON. Its data comes from a
// fixture shaped like ../testdata/kuma2-live.json. It follows Kuma 2.0.2's
// server/server.js (afterLogin is awaited, so the lists arrive before the
// login answer, and messages are i18n keys) or, with V1, 1.23's (the
// answer comes first, the status page list 500 ms later, and messages are
// English text).
package kumafake

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type Server struct {
	*httptest.Server
	Username string
	Password string
	// Token is the 2FA code Kuma expects; empty turns 2FA off.
	Token string
	// RecentBeats moves the fixture's heartbeats to the last minutes, so
	// they fall inside retention.
	RecentBeats bool
	// V1 behaves as Kuma 1.23 instead of 2.0.
	V1 bool

	data map[string]json.RawMessage
	mu   sync.Mutex
	// Logins counts login attempts; BeatPeriods records getMonitorBeats'
	// period (hours) per monitor.
	Logins      int
	BeatPeriods map[string]int
}

// New serves fixture (JSON) as a Kuma that accepts admin / secret.
func New(fixture []byte) *Server {
	s := &Server{Username: "admin", Password: "secret", data: map[string]json.RawMessage{}, BeatPeriods: map[string]int{}}
	if err := json.Unmarshal(fixture, &s.data); err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/socket.io/", s.socket)
	mux.HandleFunc("GET /api/status-page/{slug}", s.page)
	s.Server = httptest.NewServer(mux)
	return s
}

func (s *Server) raw(key string) json.RawMessage {
	if v, ok := s.data[key]; ok {
		return v
	}
	return json.RawMessage("null")
}

// sub reads data[key][id].
func (s *Server) sub(key, id string) json.RawMessage {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(s.raw(key), &m)
	if v, ok := m[id]; ok {
		return v
	}
	return json.RawMessage("[]")
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	var pages map[string]map[string]json.RawMessage
	_ = json.Unmarshal(s.raw("statusPages"), &pages)
	p, ok := pages[slug]
	if !ok {
		http.Error(w, `{"msg":"Not Found"}`, 404)
		return
	}
	var list map[string]json.RawMessage
	_ = json.Unmarshal(s.raw("statusPageList"), &list)
	for _, cfg := range list {
		var c struct {
			Slug string `json:"slug"`
		}
		if json.Unmarshal(cfg, &c) == nil && c.Slug == slug {
			// toPublicJSON: the settings without id and domainNameList.
			var pub map[string]any
			_ = json.Unmarshal(cfg, &pub)
			delete(pub, "id")
			delete(pub, "domainNameList")
			p["config"], _ = json.Marshal(pub)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(p)
}

func (s *Server) socket(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("EIO") != "4" || r.URL.Query().Get("transport") != "websocket" {
		http.Error(w, `{"code":0,"message":"Transport unknown"}`, 400)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(16 << 20)
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	send := func(msg string) { _ = c.Write(ctx, websocket.MessageText, []byte(msg)) }
	emit := func(name string, args ...any) {
		b, _ := json.Marshal(append([]any{name}, args...))
		send("42" + string(b))
	}
	// Engine.IO v4 open packet (socket.io 4.8 defaults); the server pings
	// and the client must answer, here at once rather than after 25 s.
	send(`0{"sid":"fake-sid","upgrades":[],"pingInterval":25000,"pingTimeout":20000,"maxPayload":1000000}`)
	send("2")
	logged := false
	// sendInfo(socket, true) on connection: the version is hidden.
	hiddenInfo := map[string]any{"primaryBaseURL": nil, "serverTimezone": "UTC", "serverTimezoneOffset": "+00:00"}
	afterLogin := func() {
		emit("monitorList", s.raw("monitorList"))
		lists := []string{"info", "maintenanceList", "notificationList", "proxyList", "dockerHostList", "apiKeyList"}
		if !s.V1 {
			lists = append(lists, "remoteBrowserList", "monitorTypeList")
		}
		for _, ev := range lists {
			if _, ok := s.data[ev]; ok {
				emit(ev, s.raw(ev))
			} else if ev == "monitorTypeList" {
				emit(ev, map[string]any{})
			} else {
				emit(ev, []any{})
			}
		}
		if s.V1 {
			time.Sleep(500 * time.Millisecond)
		}
		emit("statusPageList", s.raw("statusPageList"))
		var monitors map[string]json.RawMessage
		_ = json.Unmarshal(s.raw("monitorList"), &monitors)
		// sendHeartbeatList(socket, monitorID): the ID is the list's key.
		for id := range monitors {
			emit("heartbeatList", id, s.beats(id), false)
			if s.V1 {
				emit("importantHeartbeatList", id, s.beats(id), false)
			}
		}
	}
	for {
		_, msg, err := c.Read(ctx)
		if err != nil {
			return
		}
		m := string(msg)
		switch {
		case m == "40":
			send(`40{"sid":"fake-socket"}`)
			emit("info", hiddenInfo)
		case m == "3":
		case m == "41":
			return
		case strings.HasPrefix(m, "42"):
			rest := m[2:]
			i := 0
			for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
				i++
			}
			id := rest[:i]
			var args []json.RawMessage
			if json.Unmarshal([]byte(rest[i:]), &args) != nil || len(args) == 0 {
				continue
			}
			var name string
			_ = json.Unmarshal(args[0], &name)
			ack := func(v any) {
				if id == "" {
					return
				}
				b, _ := json.Marshal([]any{v})
				send("43" + id + string(b))
			}
			arg := func(n int) string {
				if len(args) <= n {
					return ""
				}
				var v any
				_ = json.Unmarshal(args[n], &v)
				switch t := v.(type) {
				case float64:
					return strconv.Itoa(int(t))
				case string:
					return t
				}
				return ""
			}
			if name == "login" {
				var in struct{ Username, Password, Token string }
				if len(args) > 1 {
					_ = json.Unmarshal(args[1], &in)
				}
				s.mu.Lock()
				s.Logins++
				s.mu.Unlock()
				fail := func(v1, v2 string) {
					if s.V1 {
						ack(map[string]any{"ok": false, "msg": v1})
					} else {
						ack(map[string]any{"ok": false, "msg": v2, "msgi18n": true})
					}
				}
				switch {
				case in.Username != s.Username || in.Password != s.Password:
					fail("Incorrect username or password.", "authIncorrectCreds")
				case s.Token != "" && in.Token == "":
					ack(map[string]any{"tokenRequired": true})
				case s.Token != "" && in.Token != s.Token:
					fail("Invalid Token!", "authInvalidToken")
				case s.V1:
					logged = true
					ack(map[string]any{"ok": true, "token": "jwt"})
					afterLogin()
				default:
					logged = true
					afterLogin()
					ack(map[string]any{"ok": true, "token": "jwt"})
				}
				continue
			}
			if !logged {
				ack(map[string]any{"ok": false, "msg": "You are not logged in."})
				continue
			}
			switch name {
			case "getTags":
				ack(map[string]any{"ok": true, "tags": s.raw("tags")})
			case "getMonitorMaintenance":
				ack(map[string]any{"ok": true, "monitors": s.sub("maintenanceMonitors", arg(1))})
			case "getMaintenanceStatusPage":
				ack(map[string]any{"ok": true, "statusPages": s.sub("maintenanceStatusPages", arg(1))})
			case "getStatusPage":
				var list map[string]map[string]any
				_ = json.Unmarshal(s.raw("statusPageList"), &list)
				found := false
				for _, p := range list {
					if p["slug"] == arg(1) {
						found = true
						ack(map[string]any{"ok": true, "config": p})
					}
				}
				if !found {
					ack(map[string]any{"ok": false, "msg": "No slug?"})
				}
			case "getMonitorBeats":
				if len(args) < 3 || string(args[2]) == "null" {
					ack(map[string]any{"ok": false, "msg": "Invalid period."})
					continue
				}
				period, _ := strconv.Atoi(arg(2))
				s.mu.Lock()
				s.BeatPeriods[arg(1)] = period
				s.mu.Unlock()
				ack(map[string]any{"ok": true, "data": s.beats(arg(1))})
			default:
				ack(map[string]any{"ok": false, "msg": fmt.Sprintf("unknown event %s", name)})
			}
		}
	}
}

func (s *Server) beats(id string) []map[string]any {
	list := []map[string]any{}
	_ = json.Unmarshal(s.sub("beats", id), &list)
	if s.RecentBeats {
		now := time.Now().UTC()
		for i := range list {
			list[i]["time"] = now.Add(-time.Duration(len(list)-i) * time.Minute).Format("2006-01-02 15:04:05.000")
		}
	}
	return list
}
