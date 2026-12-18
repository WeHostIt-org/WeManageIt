package perfcache

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// twoCores is two Cores' limiters on one Valkey.
func twoCores(t *testing.T, settings *Settings) (*Limiter, *Limiter, *valkeytest.Server, *valkey.Client) {
	t.Helper()
	l, srv, client := layer(t, *settings)
	get := func() Settings { return *settings }
	l.Settings = get
	other := &Layer{Prefix: l.Prefix, Cache: l.Cache, Data: l.Data, Seal: l.Seal, Open: l.Open, KeyMAC: l.KeyMAC, Settings: get}
	return &Limiter{Layer: l, Settings: get}, &Limiter{Layer: other, Settings: get}, srv, client
}

func TestLimitsAreCountedForEveryCore(t *testing.T) {
	s := Defaults()
	s.APIKeyPerMinute, s.WebhookPerMinute = 10, 5
	a, b, _, client := twoCores(t, &s)
	ctx := context.Background()
	for i := range 10 {
		c := a
		if i%2 == 1 {
			c = b
		}
		if c.Over(ctx, 1, LimitAPIKey, "key-1", 1) {
			t.Fatalf("hit %d refused", i+1)
		}
	}
	if !a.Over(ctx, 1, LimitAPIKey, "key-1", 1) || !b.Over(ctx, 1, LimitAPIKey, "key-1", 1) {
		t.Fatal("the eleventh hit across two Cores was allowed")
	}
	// Another key and another tenant count apart.
	if a.Over(ctx, 1, LimitAPIKey, "key-2", 1) || a.Over(ctx, 2, LimitAPIKey, "key-1", 1) {
		t.Fatal("limits were shared between keys or tenants")
	}
	// Events count by their number.
	if a.Over(ctx, 1, LimitWebhook, "integration", 5) || !b.Over(ctx, 1, LimitWebhook, "integration", 1) {
		t.Fatal("events were not counted by their number")
	}
	// Keys name the tenant and kind, never what was counted, and expire.
	for _, k := range keysOf(t, client, "*") {
		if strings.Contains(k, "key-1") || strings.Contains(k, "integration") {
			t.Fatalf("a key holds what it counts: %s", k)
		}
		if ttl, _ := client.Do(ctx, "TTL", k); ttl.(int64) <= 0 {
			t.Fatalf("%s has no expiry", k)
		}
	}
	if a.Layer.Stats().Limited == 0 {
		t.Fatal("refusals were not counted")
	}
	// 0 is no limit; a nil limiter limits nothing.
	s.APIKeyPerMinute = 0
	if a.Over(ctx, 1, LimitAPIKey, "key-1", 1) || (*Limiter)(nil).Over(ctx, 1, LimitAPIKey, "key-1", 1) {
		t.Fatal("no limit refused")
	}
}

// TestLimitsHoldWithoutValkey: with Valkey gone, each Core counts alone, so
// a limit is never lifted.
func TestLimitsHoldWithoutValkey(t *testing.T) {
	s := Defaults()
	s.DomainPerMinute = 3
	a, _, srv, _ := twoCores(t, &s)
	srv.Close()
	ctx := context.Background()
	for range 3 {
		if a.Over(ctx, 1, LimitDomain, "10.0.0.0/24", 1) {
			t.Fatal("refused under the limit")
		}
	}
	if !a.Over(ctx, 1, LimitDomain, "10.0.0.0/24", 1) {
		t.Fatal("a limit was lifted because Valkey is down")
	}
	// Without a layer at all, too.
	solo := &Limiter{Settings: func() Settings { return s }}
	for range 3 {
		solo.Over(ctx, 1, LimitDomain, "x", 1)
	}
	if !solo.Over(ctx, 1, LimitDomain, "x", 1) {
		t.Fatal("a Core without Valkey did not limit")
	}
	// With the performance layer off, too: limits and duplicates are not
	// a cache.
	off := s
	off.Enabled = false
	offline := &Limiter{Settings: func() Settings { return off }}
	for range 3 {
		offline.Over(ctx, 1, LimitDomain, "y", 1)
	}
	if !offline.Over(ctx, 1, LimitDomain, "y", 1) {
		t.Fatal("turning the performance layer off lifted a limit")
	}
	offline.Delivered(ctx, 1, "webhook", "k", 1, "d", "answer")
	if got, ok := offline.Duplicate(ctx, 1, "webhook", "k", "d"); !ok || got != "answer" {
		t.Fatal("turning the performance layer off forgot deliveries")
	}
}

func TestDuplicatesAreTheLatestDeliveryOnly(t *testing.T) {
	s := Defaults()
	a, b, _, client := twoCores(t, &s)
	ctx := context.Background()
	if _, dup := a.Duplicate(ctx, 1, "alert", "int:disk-full", "d-trigger"); dup {
		t.Fatal("a first delivery was a duplicate")
	}
	a.Delivered(ctx, 1, "alert", "int:disk-full", 1, "d-trigger", "queued")
	// The same delivery on another Core is answered as before.
	if answer, dup := b.Duplicate(ctx, 1, "alert", "int:disk-full", "d-trigger"); !dup || answer != "queued" {
		t.Fatalf("a repeat was not suppressed: %v %q", dup, answer)
	}
	// Another tenant's same key is not.
	if _, dup := b.Duplicate(ctx, 2, "alert", "int:disk-full", "d-trigger"); dup {
		t.Fatal("a duplicate across tenants")
	}
	// Trigger, resolve, trigger again: every one is processed.
	if _, dup := b.Duplicate(ctx, 1, "alert", "int:disk-full", "d-resolve"); dup {
		t.Fatal("a resolve was suppressed")
	}
	b.Delivered(ctx, 1, "alert", "int:disk-full", 2, "d-resolve", "queued")
	if _, dup := a.Duplicate(ctx, 1, "alert", "int:disk-full", "d-trigger"); dup {
		t.Fatal("an alert that triggered again was suppressed")
	}
	// Marks expire with the window, and a mark kept past its window (its
	// expiry removed by someone who writes Valkey) is no mark.
	keys := keysOf(t, client, "*:mark:*")
	if len(keys) != 1 || strings.Contains(keys[0], "disk-full") {
		t.Fatalf("marks: %v", keys)
	}
	if ttl, _ := client.Do(ctx, "TTL", keys[0]); ttl.(int64) <= 0 || ttl.(int64) > 60 {
		t.Fatalf("mark expiry %v", ttl)
	}
	k := a.markKey(1, "alert", "int:old")
	client.Do(ctx, "SET", k, a.Layer.seal(k, time.Now().Add(-2*time.Minute), "d-old\nqueued"))
	if _, dup := a.Duplicate(ctx, 1, "alert", "int:old", "d-old"); dup {
		t.Fatal("a mark older than the window suppressed a delivery")
	}
	// A mark sealed for another key is refused.
	client.Do(ctx, "SET", a.markKey(1, "alert", "int:other"), a.Layer.seal(k, time.Now(), "d-old\nqueued"))
	if _, dup := a.Duplicate(ctx, 1, "alert", "int:other", "d-old"); dup {
		t.Fatal("a mark moved from another key suppressed a delivery")
	}
	// 0 remembers nothing.
	s.DuplicateSeconds = 0
	if _, dup := b.Duplicate(ctx, 1, "alert", "int:disk-full", "d-resolve"); dup {
		t.Fatal("suppressed with the window off")
	}
	if b.Layer.Stats().Duplicates == 0 {
		t.Fatal("duplicates were not counted")
	}
}

// TestDuplicatesWithoutValkey: a Core whose Valkey is down remembers its
// own deliveries only; nothing new is ever dropped.
func TestDuplicatesWithoutValkey(t *testing.T) {
	s := Defaults()
	a, b, srv, _ := twoCores(t, &s)
	ctx := context.Background()
	a.Delivered(ctx, 1, "webhook", "trigger", 1, "d1", "job")
	srv.Close()
	if _, dup := b.Duplicate(ctx, 1, "webhook", "trigger", "d1"); dup {
		t.Fatal("a mark nobody can read suppressed a delivery")
	}
	a.Delivered(ctx, 1, "webhook", "trigger", 2, "d2", "job2")
	if answer, dup := a.Duplicate(ctx, 1, "webhook", "trigger", "d2"); !dup || answer != "job2" {
		t.Fatal("this Core's own delivery was not remembered")
	}
	if _, dup := a.Duplicate(ctx, 1, "webhook", "trigger", "d3"); dup {
		t.Fatal("a new delivery was suppressed")
	}
}

// TestALateTriggerMarkNeverHidesARetrigger: a trigger committed before a
// resolve but marked after it must not leave its mark standing, or the
// next real trigger would be answered as a repeat.
func TestALateTriggerMarkNeverHidesARetrigger(t *testing.T) {
	s := Defaults()
	a, b, _, _ := twoCores(t, &s)
	ctx := context.Background()
	b.Delivered(ctx, 1, "alert", "int:k", 2, "d-resolve", "queued")
	a.Delivered(ctx, 1, "alert", "int:k", 1, "d-trigger", "queued") // late
	for _, c := range []*Limiter{a, b} {
		if _, dup := c.Duplicate(ctx, 1, "alert", "int:k", "d-trigger"); dup {
			t.Fatal("a stale trigger mark suppressed a re-trigger")
		}
	}
	// This Core alone, too.
	solo := &Limiter{Settings: func() Settings { return s }}
	solo.Delivered(ctx, 1, "alert", "k", 2, "d-resolve", "queued")
	solo.Delivered(ctx, 1, "alert", "k", 1, "d-trigger", "queued")
	if _, dup := solo.Duplicate(ctx, 1, "alert", "k", "d-trigger"); dup {
		t.Fatal("a stale local mark suppressed a re-trigger")
	}
	if _, dup := solo.Duplicate(ctx, 1, "alert", "k", "d-resolve"); !dup {
		t.Fatal("the newest mark was lost")
	}
}

// TestLocalCountsAreBoundedPerKind: a full map takes no new keys; it does
// not forget the keys it counts, nor touch other kinds.
func TestLocalCountsAreBoundedPerKind(t *testing.T) {
	var c localCounts
	for i := range localMax {
		c.add("domain", strconv.Itoa(i), 1, 1)
	}
	if c.add("domain", "new", 1, 5) != 0 {
		t.Fatal("a full map took a new key")
	}
	if c.add("domain", "0", 1, 1) != 2 {
		t.Fatal("a full map forgot a key it counted")
	}
	if c.add("apikey", "x", 1, 3) != 3 {
		t.Fatal("one kind's full map stopped another kind")
	}
}
