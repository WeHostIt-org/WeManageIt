package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"wemanageit/internal/platform"
)

func TestResourceBoundary(t *testing.T) {
	for _, p := range []string{"https://evil/api/jobs", "//evil/api/jobs", "/api/auth/login", "/api/users", "/api/me/api-keys", "/api/ws", "/api/jobs/../auth/login", "/api/jobs/%2e%2e/auth/login", "/api/jobs\\x", "/api/jobs%2Fx", "/api/jobs#token"} {
		if resourcePath(p) {
			t.Errorf("accepted %q", p)
		}
	}
	for _, p := range []string{"/api/jobs?state=running", "/api/environments/abc/containers", "/api/me"} {
		if !resourcePath(p) {
			t.Errorf("rejected %q", p)
		}
	}
}

func TestSocketProtocolAndLimits(t *testing.T) {
	var valid atomic.Bool
	valid.Store(true)
	var revision atomic.Int32
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !valid.Load() {
			platform.Error(w, 401, "revoked")
			return
		}
		if r.Header.Get("Cookie") != "wmi_session=test" {
			t.Error("credential not forwarded")
		}
		if r.URL.Path == "/api/me" {
			platform.JSON(w, 200, platform.User{ID: "one", Role: "admin"})
			return
		}
		if r.URL.Path == "/api/jobs/large" {
			w.Write([]byte(strings.Repeat("x", 4<<20)))
			return
		}
		if r.Method == "POST" {
			if r.Header.Get("X-WMI-Request") != "1" {
				t.Error("missing request protection")
			}
			w.Header().Set("Location", "/api/jobs/test")
			platform.JSON(w, 202, map[string]string{"id": "test"})
			return
		}
		platform.JSON(w, 200, map[string]any{"version": revision.Load()})
	})
	m := &Module{Handler: h, PollInterval: 20 * time.Millisecond}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.socket(w, r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "one", Role: "admin"})))
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	opts := func(origin string) *websocket.DialOptions {
		return &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}, "Cookie": {"wmi_session=test"}}, Subprotocols: []string{"wmi.v1"}}
	}
	for _, origin := range []string{"https://evil.test", "null", ""} {
		c, r, e := websocket.Dial(ctx, srv.URL, opts(origin))
		if e == nil {
			c.CloseNow()
			t.Fatalf("accepted origin %q", origin)
		}
		if r.StatusCode != 403 {
			t.Fatal(r.StatusCode)
		}
	}
	if c, r, e := websocket.Dial(ctx, srv.URL+"?token=secret", opts(srv.URL)); e == nil {
		c.CloseNow()
		t.Fatal("query accepted")
	} else if r.StatusCode != 400 {
		t.Fatal(r.StatusCode)
	}
	connections := []*websocket.Conn{}
	for i := 0; i < 4; i++ {
		c, _, e := websocket.Dial(ctx, srv.URL, opts(srv.URL))
		if e != nil {
			t.Fatal(e)
		}
		connections = append(connections, c)
		defer c.CloseNow()
	}
	if c, r, e := websocket.Dial(ctx, srv.URL, opts(srv.URL)); e == nil {
		c.CloseNow()
		t.Fatal("limit bypassed")
	} else if r.StatusCode != 429 {
		t.Fatal(r.StatusCode)
	}
	c := connections[0]
	call := func(f Message, want int) Reply {
		t.Helper()
		if err := wsjson.Write(ctx, c, f); err != nil {
			t.Fatal(err)
		}
		var reply Reply
		if err := wsjson.Read(ctx, c, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Status != want || reply.ID != f.ID {
			t.Fatalf("reply %+v", reply)
		}
		return reply
	}
	call(Message{ID: "bad", Type: "request", Method: "GET", Path: "/api/me/api-keys"}, 400)
	call(Message{ID: "large", Type: "request", Method: "GET", Path: "/api/jobs/large"}, 413)
	r := call(Message{ID: "run", Type: "request", Method: "POST", Path: "/api/stacks/a/deploy", Body: json.RawMessage(`{"version":1}`)}, 202)
	if r.Location != "/api/jobs/test" {
		t.Fatal(r)
	}
	r = call(Message{ID: "watch", Type: "subscribe", Method: "GET", Path: "/api/jobs/test"}, 200)
	if r.Type != "snapshot" {
		t.Fatal(r)
	}
	revision.Add(1)
	if err := wsjson.Read(ctx, c, &r); err != nil || r.Type != "snapshot" || !strings.Contains(string(r.Body), `"version":1`) {
		t.Fatalf("updated snapshot: %+v %v", r, err)
	}
	call(Message{ID: "off", Type: "unsubscribe"}, 200)
	valid.Store(false)
	if err := wsjson.Read(ctx, c, &r); err != nil || r.Status != 401 {
		t.Fatalf("revocation: %+v %v", r, err)
	}
}

func TestSocketRejectsMalformedFrames(t *testing.T) {
	m := &Module{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { platform.JSON(w, 200, map[string]bool{"ok": true}) })}
	srv := httptest.NewServer(http.HandlerFunc(m.socket))
	defer srv.Close()
	for i, body := range []string{`{}`, `{"id":"x","type":"request","credential":"no"}`, `{"id":"x"} {}`, strings.Repeat("x", (2<<20)+1)} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c, _, err := websocket.Dial(ctx, srv.URL, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {srv.URL}}, Subprotocols: []string{"wmi.v1"}})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseNow()
			_ = c.Write(ctx, websocket.MessageText, []byte(body))
			_, _, err = c.Read(ctx)
			if err == nil {
				t.Fatal("malformed frame accepted")
			}
		})
	}
}
