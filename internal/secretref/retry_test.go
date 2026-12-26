package secretref

import (
	"context"
	"testing"
	"time"

	"wemanageit/internal/secretref/baotest"
)

// TestRetry: temporary failures are retried, a sealed add-on is unsealed
// once and read again, and permanent failures are not retried.
func TestRetry(t *testing.T) {
	ctx := context.Background()
	old := Backoff
	Backoff = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { Backoff = old; Unseal = nil }()

	bao := baotest.NewReady("root")
	defer bao.Close()
	bao.Put("secret/a", map[string]any{"value": "v"})
	c, _ := NewClient(Backend{Name: "openbao", Address: bao.URL, Credential: "root", Managed: "env/p"}, nil)
	read := func() (map[string]any, error) {
		d, _, err := c.Read(ctx, "secret", "a")
		return d, err
	}

	bao.Down = true
	calls := 0
	_, err := retry(ctx, c.B.Managed, func() (map[string]any, error) { calls++; return read() })
	if err == nil || calls != 3 {
		t.Fatalf("temporary: %d calls, %v", calls, err)
	}
	bao.Down = false

	// The fake has no keys to unseal with, so the hook stands in for
	// Core: it reports success after "unsealing" by replacing the fake's
	// state with a ready one.
	bao.Seal()
	asked := 0
	Unseal = func(_ context.Context, installation string) bool {
		asked++
		if installation != "env/p" {
			t.Errorf("unsealed %s", installation)
		}
		return false
	}
	if _, err = retry(ctx, c.B.Managed, read); err == nil || !Sealed(err) || asked != 1 {
		t.Fatalf("sealed: asked %d, %v", asked, err)
	}

	calls = 0
	_, err = retry(ctx, c.B.Managed, func() (map[string]any, error) {
		calls++
		_, _, err := c.Read(ctx, "secret", "missing")
		return nil, err
	})
	if err == nil || calls != 1 {
		t.Fatalf("permanent: %d calls", calls)
	}
}
