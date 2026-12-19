package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// TestPerformanceSettings: the performance layer's settings are read and
// changed by administrators only, validated, versioned and audited, and
// take effect at once; its status names how Core reaches Valkey without
// the address or password; its keys are under the schema's prefix; and
// with Valkey gone, Core keeps answering.
func TestPerformanceSettings(t *testing.T) {
	srv := valkeytest.Start(t, "perf-valkey-password-1")
	f := newInfraFixtureWith(t, "performance", nil, Options{StartLeaderLater: true, Valkey: &valkey.Options{Address: srv.Addr, Password: "perf-valkey-password-1"}})
	type view struct {
		perfcache.Settings
		Version int `json:"version"`
	}
	var v view
	f.decode(f.call(f.admin, "GET", "/api/performance/settings", nil, 200), &v)
	if !v.Enabled || v.Lifetimes[perfcache.Proxmox] != 15 || v.SeenBatchSeconds != 10 || v.CacheMemoryPercent != 50 || v.Version != 1 {
		t.Fatalf("defaults %+v", v)
	}
	viewer := f.user("perf-viewer", "viewer")
	f.call(viewer, "GET", "/api/performance/settings", nil, 403)
	f.call(viewer, "GET", "/api/performance/status", nil, 403)
	f.call(viewer, "PUT", "/api/performance/settings", v, 403)

	bad := v
	bad.SeenBatchSeconds = 99
	f.call(f.admin, "PUT", "/api/performance/settings", bad, 400)
	bad = v
	bad.Lifetimes = map[perfcache.Kind]int{perfcache.DNS: 99999}
	f.call(f.admin, "PUT", "/api/performance/settings", bad, 400)
	f.call(f.admin, "PUT", "/api/performance/settings", map[string]any{"enabled": true, "version": 1}, 400)

	next := v
	next.Lifetimes = map[perfcache.Kind]int{}
	for k, n := range v.Lifetimes {
		next.Lifetimes[k] = n
	}
	next.Lifetimes[perfcache.DNS] = 0
	next.SeenBatchSeconds = 0
	f.decode(f.call(f.admin, "PUT", "/api/performance/settings", next, 200), &v)
	if v.Version != 2 || v.Lifetimes[perfcache.DNS] != 0 {
		t.Fatalf("saved %+v", v)
	}
	f.call(f.admin, "PUT", "/api/performance/settings", next, 409)
	if s := f.app.Performance.Layer.Current(); s.SeenBatchSeconds != 0 || f.app.Performance.Layer.SeenBatching() {
		t.Fatalf("the change did not take effect at once: %+v", s)
	}
	var audited int
	f.app.Performance.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='performance.settings'`).Scan(&audited)
	if audited != 1 {
		t.Fatalf("audited %d changes, want 1", audited)
	}
	// The audit entry carries the limits, before and after.
	var entry string
	f.app.Performance.DB.QueryRow(f.ctx, `SELECT a::text FROM audit a WHERE action='performance.settings'`).Scan(&entry)
	for _, want := range []string{"before", "apiKeyPerMinute", "webhookPerMinute", "domainPerMinute", "duplicateSeconds"} {
		if !strings.Contains(entry, want) {
			t.Fatalf("the audit entry leaves out %s: %s", want, entry)
		}
	}
	// An older client that does not send the limits keeps them as they are.
	older := map[string]any{"enabled": true, "lifetimes": next.Lifetimes, "seenBatchSeconds": 0, "sampleBatchSeconds": 10, "liveState": true, "cacheMemoryPercent": 50, "version": 2}
	f.decode(f.call(f.admin, "PUT", "/api/performance/settings", older, 200), &v)
	if v.APIKeyPerMinute != 1200 || v.WebhookPerMinute != 120 || v.DomainPerMinute != 300 || v.DuplicateSeconds != 60 {
		t.Fatalf("an older client turned limits off: %+v", v)
	}
	// A row saved before the limits existed reads their defaults.
	if _, err := f.app.Performance.DB.Exec(f.ctx, `UPDATE settings SET value=value-'apiKeyPerMinute'-'webhookPerMinute'-'domainPerMinute'-'duplicateSeconds' WHERE key='performance'`); err != nil {
		t.Fatal(err)
	}
	f.decode(f.call(f.admin, "GET", "/api/performance/settings", nil, 200), &v)
	if v.APIKeyPerMinute != 1200 || v.DuplicateSeconds != 60 {
		t.Fatalf("an older row turned limits off: %+v", v)
	}
	body := string(f.call(f.admin, "GET", "/api/performance/status", nil, 200))
	var status struct {
		Connection struct{ Configured, Password, TLS, Separate bool }
		Memory     *perfcache.Memory
		Stats      perfcache.Stats
	}
	f.decode([]byte(body), &status)
	if !status.Connection.Configured || !status.Connection.Password || status.Connection.Separate || status.Memory == nil || status.Memory.Policy != "noeviction" || len(status.Stats.Kinds) != len(perfcache.Kinds) {
		t.Fatalf("status %s", body)
	}
	if strings.Contains(body, srv.Addr) || strings.Contains(body, "perf-valkey-password-1") {
		t.Fatal("the status names Valkey's address or password")
	}

	// What the layer keeps is under this Core's schema, with an expiry.
	layer := f.app.Performance.Layer
	layer.PutLive(context.Background(), 1, "usage", "11111111-1111-1111-1111-111111111111", time.Now(), []byte("{}"), time.Minute)
	if !strings.HasPrefix(layer.Prefix, "wmi:performance_test_") {
		t.Fatalf("prefix %q", layer.Prefix)
	}
	c := valkey.New(valkey.Options{Address: srv.Addr, Password: "perf-valkey-password-1"})
	defer c.Close()
	keys, _ := c.Do(f.ctx, "KEYS", "*perf:*")
	list, _ := keys.([]any)
	if len(list) == 0 {
		t.Fatal("nothing kept")
	}
	for _, k := range list {
		if !strings.HasPrefix(k.(string), layer.Prefix) {
			t.Fatalf("key %q outside the schema's prefix", k)
		}
	}

	// Valkey gone: pages still answer, from PostgreSQL.
	srv.Close()
	f.call(f.admin, "GET", "/api/performance/status", nil, 200)
	f.call(f.admin, "GET", "/api/monitoring", nil, 200)
	f.call(f.admin, "GET", "/api/environments", nil, 200)
}
