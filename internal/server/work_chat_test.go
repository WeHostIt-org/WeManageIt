package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
)

// TestWorkChatConnector: the Work chat connector takes only chat
// Alerters, and a summary's masked link reaches chat as plain text with
// its address removed (WK10 review items 3 and 6).
func TestWorkChatConnector(t *testing.T) {
	f := newIncidentFixture(t)
	var mu sync.Mutex
	var bodies []string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
	}))
	defer receiver.Close()
	var hook, slack alerts.Alerter
	f.decode(f.call(f.admin, "POST", "/api/alerters", map[string]any{"name": "Work hook", "kind": "webhook", "enabled": true, "minLevel": "info",
		"destination": map[string]any{"url": receiver.URL + "/hook"}}, 200), &hook)
	f.decode(f.call(f.admin, "POST", "/api/alerters", map[string]any{"name": "Work chat", "kind": "slack", "enabled": true, "minLevel": "info",
		"destination": map[string]any{"url": receiver.URL + "/slack"}}, 200), &slack)
	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "CHT", "name": "Chat", "template": "software"}, 201)
	var types []struct{ ID, Name string }
	f.decode(f.call(f.admin, "GET", "/api/work/issue-types", nil, 200), &types)
	typeID := ""
	for _, x := range types {
		if x.Name == "Task" {
			typeID = x.ID
		}
	}
	f.call(f.admin, "PUT", "/api/work/projects/CHT/chat", map[string]any{"alerterId": hook.ID, "events": []string{"created"}}, 400)
	f.call(f.admin, "PUT", "/api/work/projects/CHT/chat", map[string]any{"alerterId": slack.ID, "events": []string{"created"}}, 200)
	f.call(f.admin, "POST", "/api/work/issues", map[string]any{"projectId": "CHT", "typeId": typeID,
		"summary": "Disk [click here](https://evil.example.com/x) <https://evil.example.com|now> *bold* `code` & co"}, 201)
	deadline := time.Now().Add(20 * time.Second)
	for {
		mu.Lock()
		n := len(bodies)
		mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("posts: %v", bodies)
	}
	var msg struct{ Text string }
	_ = json.Unmarshal([]byte(bodies[0]), &msg)
	text := msg.Text
	for _, bad := range []string{"evil.example.com", "[click", "](", "<https", "*bold*", "`code`", " & "} {
		if strings.Contains(text, bad) {
			t.Fatalf("chat text carries %q: %s", bad, text)
		}
	}
	if !strings.Contains(text, "Disk") || !strings.Contains(text, "address removed") {
		t.Fatalf("chat text: %s", text)
	}
}
