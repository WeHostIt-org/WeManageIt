package valkey_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/timing"
	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

func TestClient(t *testing.T) {
	srv := valkeytest.Start(t, "secret-0123456789")
	ctx := context.Background()
	bad := valkey.New(valkey.Options{Address: srv.Addr, Password: "wrong-password-xyz"})
	if _, err := bad.Do(ctx, "PING"); err == nil || !strings.Contains(err.Error(), "sign-in refused") {
		t.Fatalf("wrong password: %v", err)
	}
	c := valkey.New(valkey.Options{Address: srv.Addr, Password: srv.Password, Name: "wmi:public:core:a"})
	defer c.Close()
	if v, err := c.Do(ctx, "PING"); err != nil || v != "PONG" {
		t.Fatalf("ping %v %v", v, err)
	}
	if _, err := c.Do(ctx, "NOPE"); err == nil {
		t.Fatal("an unknown command succeeded")
	}
	// A refused command keeps the connection.
	if _, err := c.Do(ctx, "PING"); err != nil {
		t.Fatal(err)
	}
	raw, _ := c.Do(ctx, "INFO")
	info := valkey.Info(raw.(string))
	if info["used_memory"] != "1048576" || info["maxmemory_policy"] != "noeviction" {
		t.Fatalf("info %v", info)
	}
	raw, _ = c.Do(ctx, "CLIENT", "LIST")
	if names := valkey.ClientNames(raw.(string)); len(names) != 1 || names[0] != "wmi:public:core:a" {
		t.Fatalf("clients %v", names)
	}
}

// TestTiming counts a command as the cache time of the request it is for.
func TestTiming(t *testing.T) {
	srv := valkeytest.Start(t, "secret-0123456789")
	c := valkey.New(valkey.Options{Address: srv.Addr, Password: srv.Password})
	defer c.Close()
	ctx, clock := timing.With(context.Background())
	clock.ShowDetail()
	if _, err := c.Do(ctx, "PING"); err != nil {
		t.Fatal(err)
	}
	if h := clock.String(); !strings.Contains(h, `cache;desc="Cache";dur=`) {
		t.Fatalf("Server-Timing %q", h)
	}
}

func TestStoreLimitAndPublish(t *testing.T) {
	srv := valkeytest.Start(t, "secret-0123456789")
	ctx := context.Background()
	opts := valkey.Options{Address: srv.Addr, Password: srv.Password}
	// Two Cores share one count.
	a := &valkey.Store{Client: valkey.New(opts), Prefix: "wmi:public:"}
	b := &valkey.Store{Client: valkey.New(opts), Prefix: "wmi:public:"}
	for i, s := range []*valkey.Store{a, b, a} {
		if over, err := s.Limit(ctx, "auth:1.2.3.4", 3, time.Minute); err != nil || over {
			t.Fatalf("hit %d: %v %v", i, over, err)
		}
	}
	if over, _ := b.Limit(ctx, "auth:1.2.3.4", 3, time.Minute); !over {
		t.Fatal("the fourth hit across Cores was allowed")
	}
	got := make(chan string, 1)
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- valkey.Subscribe(sctx, opts, []string{"wmi:public:live"}, func() { close(ready) }, func(ch, msg string) { got <- ch + " " + msg })
	}()
	<-ready
	if err := a.Publish(ctx, "live", `{"k":"api","i":"/x"}`); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-got:
		if m != `wmi:public:live {"k":"api","i":"/x"}` {
			t.Fatalf("message %q", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
	}
	// The server going away ends the subscription and fails commands.
	srv.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the subscription ended without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the subscription outlived the server")
	}
	if _, err := a.Limit(ctx, "auth:1.2.3.4", 3, time.Minute); err == nil {
		t.Fatal("a command succeeded without a server")
	}
}
