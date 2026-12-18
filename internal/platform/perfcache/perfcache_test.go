package perfcache

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// layer is a Layer on a fake Valkey with a vault of its own.
func layer(t *testing.T, settings Settings) (*Layer, *valkeytest.Server, *valkey.Client) {
	t.Helper()
	srv := valkeytest.Start(t, "secret")
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	vault, err := platform.NewVault(key)
	if err != nil {
		t.Fatal(err)
	}
	client := valkey.New(valkey.Options{Address: srv.Addr, Password: "secret", Timeout: time.Second})
	t.Cleanup(func() { client.Close() })
	l := &Layer{Prefix: "wmi:test:", Cache: client, Data: client, Seal: vault.SealFor, Open: vault.OpenFor, KeyMAC: vault.Derive("perfcache.keys"),
		Settings: func() Settings { return settings }}
	return l, srv, client
}

func answer(calls *atomic.Int64, v string) func(context.Context) ([]byte, error) {
	return func(context.Context) ([]byte, error) {
		calls.Add(1)
		return []byte(v), nil
	}
}

func TestRememberServesPagesOnly(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	var calls atomic.Int64
	ctx := tenant.With(context.Background(), 3)
	page := Page(ctx)
	for i := 0; i < 3; i++ {
		v, err := l.Remember(page, Proxmox, "pve:1", []string{"/cluster/status"}, answer(&calls, "status"))
		if err != nil || string(v) != "status" {
			t.Fatalf("page read %d: %q %v", i, v, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("pages read live %d times, want once", calls.Load())
	}
	// Background work (alerts, polls, jobs) always reads live.
	if _, err := l.Remember(ctx, Proxmox, "pve:1", []string{"/cluster/status"}, answer(&calls, "status")); err != nil || calls.Load() != 2 {
		t.Fatalf("background read was served from the cache (%d calls, %v)", calls.Load(), err)
	}
	// An explicit refresh reads past the cache and stores what it read.
	v, _ := l.Remember(Fresh(page), Proxmox, "pve:1", []string{"/cluster/status"}, answer(&calls, "newer"))
	if string(v) != "newer" || calls.Load() != 3 {
		t.Fatalf("refresh: %q after %d calls", v, calls.Load())
	}
	if v, _ = l.Remember(page, Proxmox, "pve:1", []string{"/cluster/status"}, answer(&calls, "x")); string(v) != "newer" {
		t.Fatalf("page after refresh read %q, want the refreshed answer", v)
	}
	if s := l.Stats(); s.Bypasses != 1 || s.Kinds[0].Hits != 3 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestRememberOffOrZeroLifetimeReadsLive(t *testing.T) {
	s := Defaults()
	s.Lifetimes[DNS] = 0
	l, _, _ := layer(t, s)
	var calls atomic.Int64
	page := Page(context.Background())
	for i := 0; i < 2; i++ {
		l.Remember(page, DNS, "reverse-dns", []string{"192.0.2.1"}, answer(&calls, "a"))
	}
	if calls.Load() != 2 {
		t.Fatalf("a kind with lifetime 0 was cached")
	}
	s.Enabled = false
	l.Settings = func() Settings { return s }
	for i := 0; i < 2; i++ {
		l.Remember(page, Proxmox, "pve:1", []string{"/version"}, answer(&calls, "a"))
	}
	if calls.Load() != 4 {
		t.Fatalf("the layer turned off still cached")
	}
	var nilLayer *Layer
	if v, err := nilLayer.Remember(page, Proxmox, "x", nil, answer(&calls, "direct")); err != nil || string(v) != "direct" {
		t.Fatalf("nil layer: %q %v", v, err)
	}
}

func TestRememberKeepsTenantsApart(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	var calls atomic.Int64
	one := Page(tenant.With(context.Background(), 1))
	two := Page(tenant.With(context.Background(), 2))
	l.Remember(one, Registry, "registry:r@host", []string{"tags", "app"}, answer(&calls, "one"))
	v, _ := l.Remember(two, Registry, "registry:r@host", []string{"tags", "app"}, answer(&calls, "two"))
	if string(v) != "two" || calls.Load() != 2 {
		t.Fatalf("tenant 2 read tenant 1's answer: %q", v)
	}
}

func TestRememberErrorsAreNotCached(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	page := Page(context.Background())
	failed := errors.New("refused")
	if _, err := l.Remember(page, Cloud, "cloud:1", []string{"/servers"}, func(context.Context) ([]byte, error) { return nil, failed }); !errors.Is(err, failed) {
		t.Fatalf("error lost: %v", err)
	}
	var calls atomic.Int64
	if v, _ := l.Remember(page, Cloud, "cloud:1", []string{"/servers"}, answer(&calls, "ok")); string(v) != "ok" || calls.Load() != 1 {
		t.Fatal("a failed read was cached")
	}
}

func TestValkeyDownFallsBack(t *testing.T) {
	l, srv, _ := layer(t, Defaults())
	srv.Close()
	var calls atomic.Int64
	page := Page(context.Background())
	for i := 0; i < 3; i++ {
		v, err := l.Remember(page, Proxmox, "pve:1", []string{"/version"}, answer(&calls, "live"))
		if err != nil || string(v) != "live" {
			t.Fatalf("read with Valkey down: %q %v", v, err)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d", calls.Load())
	}
	st := l.Stats()
	if !st.Down || st.Errors == 0 {
		t.Fatalf("an outage was not noticed: %+v", st)
	}
	if l.Seen(context.Background(), 1, "11111111-1111-1111-1111-111111111111", time.Now()) {
		t.Fatal("a last-seen time was kept with Valkey down; the caller must write it")
	}
	if l.Sample(context.Background(), 1, "11111111-1111-1111-1111-111111111111", time.Now(), []byte("{}")) {
		t.Fatal("a sample was kept with Valkey down")
	}
	if l.LiveEnabled() || len(l.LastSeen(context.Background(), 1, []string{"11111111-1111-1111-1111-111111111111"})) != 0 {
		t.Fatal("live state served with Valkey down")
	}
}

func TestMovedOrForgedValuesAreIgnored(t *testing.T) {
	l, _, client := layer(t, Defaults())
	ctx := context.Background()
	page := Page(tenant.With(ctx, 1))
	var calls atomic.Int64
	l.Remember(page, Proxmox, "pve:1", []string{"/version"}, answer(&calls, "tenant one"))
	keys, _ := l.scan(ctx, client, "wmi:test:perf:v1:ans:*", 10)
	if len(keys) != 1 {
		t.Fatalf("keys: %v", keys)
	}
	raw, _ := client.Do(ctx, "GET", keys[0])
	// Someone who reaches Valkey copies the value under tenant 2's key, and
	// writes a value of their own under another.
	other := Page(tenant.With(ctx, 2))
	moved := strings.Replace(keys[0], ":t1:", ":t2:", 1)
	client.Do(ctx, "SET", moved, raw.(string))
	if v, _ := l.Remember(other, Proxmox, "pve:1", []string{"/version"}, answer(&calls, "tenant two")); string(v) != "tenant two" {
		t.Fatalf("a value moved to another tenant's key was served: %q", v)
	}
	client.Do(ctx, "SET", keys[0], "forged")
	if v, _ := l.Remember(page, Proxmox, "pve:1", []string{"/version"}, answer(&calls, "live again")); string(v) != "live again" {
		t.Fatalf("a forged value was served: %q", v)
	}
	if l.Stats().Rejected < 2 {
		t.Fatalf("rejected = %d", l.Stats().Rejected)
	}
}

func TestKeysAndValuesHoldNoSecretsAndExpire(t *testing.T) {
	l, srv, client := layer(t, Defaults())
	ctx := context.Background()
	page := Page(ctx)
	var calls atomic.Int64
	l.Remember(page, Cloud, "cloud:connection-token-abc", []string{"https://api.example.test", "/servers?label=secret-label"}, answer(&calls, `{"servers":["visible-name"]}`))
	l.Seen(ctx, 1, "11111111-1111-1111-1111-111111111111", time.Now())
	l.Sample(ctx, 1, "22222222-2222-2222-2222-222222222222", time.Now(), []byte(`{"cpuPercent":12}`))
	l.PutLive(ctx, 1, "usage", "22222222-2222-2222-2222-222222222222", time.Now(), []byte(`{"cpu":12}`), time.Minute)
	keys, _ := l.scan(ctx, client, "wmi:test:*", 100)
	if len(keys) != 4 {
		t.Fatalf("keys: %v", keys)
	}
	for _, k := range keys {
		for _, secret := range []string{"token", "secret", "example", "servers"} {
			if strings.Contains(k, secret) {
				t.Fatalf("key %q holds %q", k, secret)
			}
		}
		v, _ := client.Do(ctx, "GET", k)
		if s := v.(string); strings.Contains(s, "visible-name") || strings.Contains(s, "cpu") {
			t.Fatalf("value of %q is readable: %q", k, s)
		}
		ttl, _ := client.Do(ctx, "TTL", k)
		if n, _ := ttl.(int64); n <= 0 {
			t.Fatalf("key %q has no expiry (TTL %v)", k, ttl)
		}
	}
	_ = srv
}

func TestForget(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	page := Page(context.Background())
	var calls atomic.Int64
	l.Remember(page, Proxmox, "pve:1", []string{"/a"}, answer(&calls, "a"))
	l.Remember(page, Proxmox, "pve:2", []string{"/a"}, answer(&calls, "b"))
	if !l.Forget(context.Background(), Proxmox, "pve:1") {
		t.Fatal("Forget failed")
	}
	l.Remember(page, Proxmox, "pve:1", []string{"/a"}, answer(&calls, "a2"))
	l.Remember(page, Proxmox, "pve:2", []string{"/a"}, answer(&calls, "b2"))
	if calls.Load() != 3 {
		t.Fatalf("Forget dropped the wrong scope: %d calls", calls.Load())
	}
}

func TestSeenBatchesAndFlushesOnce(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	ctx := context.Background()
	agent := "33333333-3333-3333-3333-333333333333"
	at := time.Now().Add(-time.Second).Truncate(time.Millisecond)
	if !l.Seen(ctx, 4, agent, at) {
		t.Fatal("not kept")
	}
	if got := l.LastSeen(ctx, 4, []string{agent}); !got[agent].Equal(at) {
		t.Fatalf("LastSeen = %v, want %v", got, at)
	}
	if got := l.LastSeen(ctx, 5, []string{agent}); len(got) != 0 {
		t.Fatalf("another tenant read the time: %v", got)
	}
	var written []Pending
	write := func(_ context.Context, p Pending) error { written = append(written, p); return nil }
	if n, err := l.FlushSeen(ctx, write); err != nil || n != 1 {
		t.Fatalf("flush: %d %v", n, err)
	}
	if len(written) != 1 || written[0].Tenant != 4 || written[0].IDs[0] != agent || !written[0].At[0].Equal(at) {
		t.Fatalf("written: %+v", written)
	}
	// Nothing new: nothing written again.
	if n, _ := l.FlushSeen(ctx, write); n != 0 {
		t.Fatalf("flushed an unchanged time again")
	}
	l.Seen(ctx, 4, agent, at.Add(time.Second))
	if n, _ := l.FlushSeen(ctx, write); n != 1 {
		t.Fatal("a newer time was not flushed")
	}
	// A failed write keeps the time for the next flush.
	l.Seen(ctx, 4, agent, at.Add(2*time.Second))
	if _, err := l.FlushSeen(ctx, func(context.Context, Pending) error { return errors.New("database down") }); err == nil {
		t.Fatal("the failure was lost")
	}
	if n, _ := l.FlushSeen(ctx, write); n != 1 {
		t.Fatal("a time whose write failed was not kept for the next flush")
	}
	off := Defaults()
	off.SeenBatchSeconds = 0
	l.Settings = func() Settings { return off }
	if l.Seen(ctx, 4, agent, time.Now()) {
		t.Fatal("kept with batching off")
	}
}

func TestSamplesFlushAndLeave(t *testing.T) {
	l, _, client := layer(t, Defaults())
	ctx := context.Background()
	server := "44444444-4444-4444-4444-444444444444"
	now := time.Now().Truncate(time.Millisecond)
	l.Sample(ctx, 2, server, now, []byte(`{"n":1}`))
	l.Sample(ctx, 2, server, now.Add(time.Second), []byte(`{"n":2}`))
	var got []Pending
	n, err := l.FlushSamples(ctx, func(_ context.Context, p Pending) error { got = append(got, p); return nil })
	if err != nil || n != 2 || len(got) != 1 || got[0].Tenant != 2 || len(got[0].Values) != 2 {
		t.Fatalf("flush: %d %v %+v", n, err, got)
	}
	if keys, _ := l.scan(ctx, client, "wmi:test:perf:v1:sample:*", 10); len(keys) != 0 {
		t.Fatalf("flushed samples stayed: %v", keys)
	}
	l.Sample(ctx, 2, server, now.Add(2*time.Second), []byte(`{"n":3}`))
	if _, err := l.FlushSamples(ctx, func(context.Context, Pending) error { return errors.New("down") }); err == nil {
		t.Fatal("failure lost")
	}
	if keys, _ := l.scan(ctx, client, "wmi:test:perf:v1:sample:*", 10); len(keys) != 1 {
		t.Fatal("a sample whose insert failed was dropped")
	}
}

func TestLiveValues(t *testing.T) {
	l, _, _ := layer(t, Defaults())
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)
	if !l.PutLive(ctx, 1, "usage", "a", now, []byte("1"), time.Minute) {
		t.Fatal("not kept")
	}
	got := l.Live(ctx, 1, "usage", []string{"a", "b"})
	if len(got) != 1 || string(got["a"].Value) != "1" || !got["a"].At.Equal(now) {
		t.Fatalf("live: %+v", got)
	}
	if len(l.Live(ctx, 2, "usage", []string{"a"})) != 0 {
		t.Fatal("another tenant read a live value")
	}
	l.DropLive(ctx, 1, "usage", "a")
	if len(l.Live(ctx, 1, "usage", []string{"a"})) != 0 {
		t.Fatal("dropped value still served")
	}
	off := Defaults()
	off.LiveState = false
	l.Settings = func() Settings { return off }
	if l.PutLive(ctx, 1, "usage", "a", now, []byte("1"), time.Minute) || l.LiveEnabled() {
		t.Fatal("live state kept while off")
	}
}

func TestBudgetStopsCacheWritesNearTheLimit(t *testing.T) {
	l, srv, client := layer(t, Defaults())
	// 200 MB of 256 MB used with noeviction: above the 50% share.
	srv.Extra = []string{"used_memory:209715200"}
	page := Page(context.Background())
	var calls atomic.Int64
	l.Remember(page, Proxmox, "pve:1", []string{"/v"}, answer(&calls, "a"))
	l.Remember(page, Proxmox, "pve:1", []string{"/v"}, answer(&calls, "a"))
	if calls.Load() != 2 {
		t.Fatal("an answer was cached above the cache's memory share")
	}
	if keys, _ := l.scan(context.Background(), client, "wmi:test:perf:v1:ans:*", 10); len(keys) != 0 {
		t.Fatalf("cache keys written: %v", keys)
	}
	// Batched writes are not cache entries: they still go to Valkey.
	if !l.Seen(context.Background(), 1, "11111111-1111-1111-1111-111111111111", time.Now()) {
		t.Fatal("a batched write was refused by the cache budget")
	}
	if l.Stats().BudgetSkips == 0 {
		t.Fatal("skips not counted")
	}
	mem, ok := l.MemoryNow(context.Background())
	if !ok || !mem.Over || mem.Policy != "noeviction" {
		t.Fatalf("memory: %+v %v", mem, ok)
	}
}

func TestMiddleware(t *testing.T) {
	var page, fresh bool
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, fresh = servable(r.Context()) || IsFresh(r.Context()), IsFresh(r.Context())
	}))
	for _, c := range []struct {
		method, header, value string
		page, fresh           bool
	}{
		{"GET", "", "", true, false},
		{"GET", RefreshHeader, "1", true, true},
		{"GET", "Cache-Control", "no-cache", true, true},
		{"POST", RefreshHeader, "1", false, false},
	} {
		r := httptest.NewRequest(c.method, "/api/x", nil)
		if c.header != "" {
			r.Header.Set(c.header, c.value)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		if page != c.page || fresh != c.fresh {
			t.Errorf("%s %s=%s: page %v fresh %v", c.method, c.header, c.value, page, fresh)
		}
	}
}

func TestSettingsValidate(t *testing.T) {
	if err := Defaults().Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(*Settings){
		func(s *Settings) { s.Lifetimes[Proxmox] = MaxLifetime + 1 },
		func(s *Settings) { s.Lifetimes["other"] = 5 },
		func(s *Settings) { s.SeenBatchSeconds = MaxSeenBatch + 1 },
		func(s *Settings) { s.SampleBatchSeconds = -1 },
		func(s *Settings) { s.CacheMemoryPercent = 95 },
	} {
		s := Defaults()
		bad(&s)
		if s.Validate() == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	n := Settings{Lifetimes: map[Kind]int{DNS: 5, "gone": 1}}.Normalize()
	if n.Lifetimes[DNS] != 5 || n.Lifetimes[Proxmox] != 15 || len(n.Lifetimes) != len(Kinds) || n.CacheMemoryPercent != 50 {
		t.Fatalf("normalize: %+v", n)
	}
}
