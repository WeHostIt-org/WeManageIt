package flows

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/flows/llm"
)

// countingGate allows the first call only, as if the kill switch went on
// while the call was failing; it counts what it was asked.
type countingGate struct {
	mu              sync.Mutex
	allows, charges int
	released        int
}

var errStopped = errors.New("stopped by the kill switch")

func (g *countingGate) Allow(context.Context, string, string, string, string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.allows++
	if g.allows > 1 {
		return false, errStopped
	}
	return false, nil
}

func (g *countingGate) Charge(context.Context, string, string, bool) (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.charges++
	return func() {
		g.mu.Lock()
		g.released++
		g.mu.Unlock()
	}, nil
}

func (g *countingGate) Record(context.Context, string, string, string, llm.Usage, int64, bool) {}

// TestAIRetryAsksThePolicy: a retry after an outage asks the AI policy
// again, so a call the policy stopped meanwhile never goes, and every hold
// on the person's limits is released.
func TestAIRetryAsksThePolicy(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(500)
		fmt.Fprint(w, `{"type":"error","error":{"type":"api_error","message":"overloaded"}}`)
	}))
	defer srv.Close()
	gate := &countingGate{}
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: srv.URL}, AIGate: gate}
	g := &Graph{Nodes: []Node{
		{ID: "start", Name: "Start", Type: "trigger.manual"},
		{ID: "llm", Name: "Ask", Type: "ai.llm", Credentials: map[string]string{"credential": "c"},
			Parameters: map[string]any{"model": "claude-haiku-5-5", "prompt": "Hello"}},
	}, Edges: []Edge{{ID: "a", Source: "start", Target: "llm"}}}
	_, _, err := runAgent(t, m, g, map[string]any{})
	if err == nil || !strings.Contains(err.Error(), errStopped.Error()) {
		t.Fatalf("the retry is refused by the policy: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Fatalf("the provider got %d requests, want 1: a retry went without asking the policy", hits)
	}
	if gate.allows != 2 || gate.released != gate.charges {
		t.Fatalf("allows=%d charges=%d released=%d", gate.allows, gate.charges, gate.released)
	}
}
