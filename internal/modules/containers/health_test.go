package containers

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/modules/environments"
)

// TestClusterHealthHangs gives up on a hanging cluster when the request's
// time is up, asks it only once meanwhile, and keeps the answer for the next
// request.
func TestClusterHealthHangs(t *testing.T) {
	var h clusterHealth
	env := environments.Environment{ID: "c1", Name: "prod", Endpoint: "https://cluster"}
	var calls atomic.Int32
	release := make(chan error)
	read := func(ctx context.Context, _ environments.Environment, _ *environments.TLSCredentials) (map[string]any, error) {
		calls.Add(1)
		if err := <-release; err != nil {
			return nil, err
		}
		return map[string]any{"name": "prod"}, nil
	}
	try := func() (map[string]any, string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		facts, res, err := h.read(ctx, env, nil, read)
		return facts, res.Error, err
	}
	for range 2 {
		if facts, _, err := try(); facts != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("hanging: %v %v", facts, err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("asked %d times at once", n)
	}
	release <- nil
	// Its answer is kept, though nobody waited for it any more.
	deadline := time.Now().Add(5 * time.Second)
	for {
		facts, reason, err := try()
		if err == nil && facts["name"] == "prod" && reason != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("late answer: %v %q %v", facts, reason, err)
		}
	}
	release <- errors.New("refused")
}
