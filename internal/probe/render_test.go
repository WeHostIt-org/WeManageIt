package probe

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestRenderAllowedOnlyCore(t *testing.T) {
	core := "https://core.example.test:8443"
	for raw, want := range map[string]bool{
		"https://core.example.test:8443/render/jobs/x":   true,
		"https://CORE.example.test:8443/assets/app.js":   true,
		"wss://core.example.test:8443/api/live":          true,
		"data:image/png;base64,AAAA":                     true,
		"blob:https://core.example.test:8443/1234":       true,
		"https://core.example.test/render/jobs/x":        false, // other port
		"http://core.example.test:8443/render/jobs/x":    false, // other scheme
		"https://other.example.test:8443/":               false,
		"https://core.example.test.evil.test:8443/":      false,
		"https://user@core.example.test:8443/":           false,
		"http://169.254.169.254/latest/meta-data/":       false,
		"http://127.0.0.1:8080/":                         false,
		"file:///etc/passwd":                             false,
		"chrome://settings":                              false,
		"ftp://core.example.test:8443/":                  false,
		"https://fonts.googleapis.com/css?family=Inter":  false,
		"javascript:alert(1)":                            false,
		"https://core.example.test:8443@evil.test/steal": false,
	} {
		if got := RenderAllowed(raw, core); got != want {
			t.Errorf("RenderAllowed(%q) = %v, want %v", raw, got, want)
		}
	}
	if RenderAllowed("https://core.example.test/", "") {
		t.Fatal("no Core origin must allow nothing")
	}
}

func TestRenderRefusesOtherPages(t *testing.T) {
	_, err := Render(context.Background(), &Env{}, RenderOptions{Browser: "ws://127.0.0.1:1", PageURL: "https://elsewhere.test/", CoreOrigin: "https://core.test"})
	if !errors.Is(err, ErrRenderRefused) {
		t.Fatalf("render of another host: %v", err)
	}
}

// recordCDP answers every command with an empty result and records them.
type recordCDP struct {
	mu   sync.Mutex
	sent []cdpMessage
	in   chan []byte
	once sync.Once
}

func (f *recordCDP) send(_ context.Context, b []byte) error {
	var m cdpMessage
	_ = json.Unmarshal(b, &m)
	f.mu.Lock()
	f.sent = append(f.sent, m)
	f.mu.Unlock()
	reply, _ := json.Marshal(cdpMessage{ID: m.ID, Result: json.RawMessage(`{}`)})
	f.in <- reply
	return nil
}
func (f *recordCDP) recv() ([]byte, error) {
	b, ok := <-f.in
	if !ok {
		return nil, errors.New("closed")
	}
	return b, nil
}
func (f *recordCDP) close(bool) { f.once.Do(func() { close(f.in) }) }

func TestRenderGuardBlocksOtherHosts(t *testing.T) {
	f := &recordCDP{in: make(chan []byte, 16)}
	c := newCDPConn(f, nil)
	defer c.close(context.Background())
	g := &renderGuard{c: c, sess: "s", o: RenderOptions{CoreOrigin: "https://core.test", Header: "X-WMI-Render-Token", HeaderValue: "job-token"}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ev := func(id, u string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"requestId": id, "request": map[string]any{"url": u, "headers": map[string]string{"Accept": "*/*", "Cookie": "a=b"}}})
		return b
	}
	g.paused(ctx, ev("1", "https://attacker.test/x"))
	g.paused(ctx, ev("2", "http://10.0.0.5/admin"))
	g.paused(ctx, ev("3", "https://core.test/public/api/x"))
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) != 3 {
		t.Fatalf("sent %d commands", len(f.sent))
	}
	for i, want := range []string{"Fetch.failRequest", "Fetch.failRequest", "Fetch.continueRequest"} {
		if f.sent[i].Method != want {
			t.Fatalf("request %d: %s, want %s", i+1, f.sent[i].Method, want)
		}
	}
	var p struct {
		Headers []map[string]string `json:"headers"`
	}
	_ = json.Unmarshal(f.sent[2].Params, &p)
	token, cookie := false, false
	for _, h := range p.Headers {
		token = token || (h["name"] == "X-WMI-Render-Token" && h["value"] == "job-token")
		cookie = cookie || h["name"] == "Cookie"
	}
	if !token || cookie {
		t.Fatalf("Core request headers: %v", p.Headers)
	}
	for _, s := range f.sent[:2] {
		var fp map[string]any
		_ = json.Unmarshal(s.Params, &fp)
		if _, has := fp["headers"]; has {
			t.Fatal("a refused request carried headers")
		}
	}
	if g.blockedCount() != 2 {
		t.Fatalf("blocked %d", g.blockedCount())
	}
}
