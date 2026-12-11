package live

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform/shared"
)

// bus is a shared store that delivers in process, as Valkey would to
// every subscribed Core; down makes it fail.
type bus struct {
	down      atomic.Bool
	published atomic.Int32
}

func (b *bus) Limit(context.Context, string, int, time.Duration) (bool, error) { return false, nil }
func (b *bus) Publish(_ context.Context, topic, message string) error {
	if b.down.Load() {
		return errors.New("unreachable")
	}
	b.published.Add(1)
	go shared.Deliver(topic, message)
	return nil
}

// With the Valkey add-on in use, API writes reach every Core's streams
// through it; when it fails, they go through Postgres as before; and a
// subscription that may have missed messages makes streams refetch.
func TestWatchThroughSharedStore(t *testing.T) {
	t.Cleanup(func() { shared.Set(nil) })
	open := testDB(t)
	writer := core(t, open())
	reader := core(t, open())
	s, _ := reader.subscribe("u1", 0)
	defer reader.unsubscribe(s)
	h := writer.Watch(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	b := &bus{}
	shared.Set(b)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("PUT", "/api/hosts/a", nil))
	batch, _ := next(t, s)
	if got := ids(batch); !slices.Equal(got, []string{"api:/hosts/a"}) || b.published.Load() != 1 {
		t.Fatalf("through Valkey: %v (%d published)", got, b.published.Load())
	}
	// Valkey unreachable: the write is published with NOTIFY instead.
	b.down.Store(true)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("PUT", "/api/hosts/b", nil))
	batch, _ = next(t, s)
	if got := ids(batch); !slices.Equal(got, []string{"api:/hosts/b"}) || b.published.Load() != 1 {
		t.Fatalf("fallback: %v", got)
	}
	// No store at all behaves the same.
	shared.Set(nil)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("PUT", "/api/hosts/c", nil))
	batch, _ = next(t, s)
	if got := ids(batch); !slices.Equal(got, []string{"api:/hosts/c"}) {
		t.Fatalf("without Valkey: %v", got)
	}
	shared.Resync()
	if _, resync := next(t, s); !resync {
		t.Fatal("a missed subscription did not ask streams to refetch")
	}
}
