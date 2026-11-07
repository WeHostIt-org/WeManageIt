package flows

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// redisResource is a redis resource for a server at addr ("host:port").
func redisResource(t *testing.T, addr, user, password string, db int) *fakeResources {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	return protoResources("redis", map[string]any{"host": host, "port": float64(p), "user": user, "password": password, "database": float64(db)})
}

func TestRedisNode(t *testing.T) {
	s := valkeytest.Start(t, "redis-secret-pw")
	s.Username = "flows"
	f := redisResource(t, s.Addr, "flows", "redis-secret-pw", 2)
	run := func(params map[string]any, in ...Item) []Item {
		t.Helper()
		out, _, err := runIntegration(t, f, "core.redis", params, "", in...)
		if err != nil {
			t.Fatalf("%v: %v", params["operation"], err)
		}
		return out[0]
	}
	// Set stores text as it is and other values as JSON, per item.
	out := run(map[string]any{"operation": "set", "key": "{{ $json.id }}", "value": "{{ $json.data }}"},
		Item{JSON: map[string]any{"id": "job:1", "data": map[string]any{"state": "ok"}}}, Item{JSON: map[string]any{"id": "job:2", "data": "plain"}})
	if len(out) != 2 || out[0].JSON["set"] != true || out[1].PairedItem[0].Item != 1 {
		t.Fatalf("set: %v", out)
	}
	// Get puts the value in the item, parsed when it is JSON.
	out = run(map[string]any{"operation": "get", "key": "{{ $json.id }}", "field": "cached"},
		Item{JSON: map[string]any{"id": "job:1", "keep": true}}, Item{JSON: map[string]any{"id": "job:2"}}, Item{JSON: map[string]any{"id": "missing"}})
	if out[0].JSON["cached"].(map[string]any)["state"] != "ok" || out[0].JSON["keep"] != true || out[1].JSON["cached"] != "plain" || out[2].JSON["cached"] != nil {
		t.Fatalf("get: %v", out)
	}
	out = run(map[string]any{"operation": "get", "key": "job:1", "parseJSON": false})
	if out[0].JSON["value"] != `{"state":"ok"}` {
		t.Fatalf("get without parsing: %v", out)
	}
	// Only if the key is new.
	out = run(map[string]any{"operation": "set", "key": "job:1", "value": "again", "condition": "notExists"})
	if out[0].JSON["set"] != false {
		t.Fatalf("set NX: %v", out)
	}
	run(map[string]any{"operation": "set", "key": "lease", "value": "x", "expire": 30.0})
	if ttl, err := valkey.New(valkey.Options{Address: s.Addr, Username: "flows", Password: "redis-secret-pw", Database: 2}).Do(context.Background(), "TTL", "lease"); err != nil || ttl.(int64) < 29 {
		t.Fatalf("expiry: %v %v", ttl, err)
	}
	// Increment counts, and gives a new key its expiry.
	out = run(map[string]any{"operation": "incr", "key": "hits", "by": 5.0, "expire": 60.0})
	out2 := run(map[string]any{"operation": "incr", "key": "hits"})
	if out[0].JSON["value"] != int64(5) || out2[0].JSON["value"] != int64(6) {
		t.Fatalf("incr: %v %v", out, out2)
	}
	// List Keys scans by pattern, with values.
	out = run(map[string]any{"operation": "keys", "pattern": "job:*", "withValues": true})
	if len(out) != 2 || out[0].JSON["key"] != "job:1" || out[1].JSON["value"] != "plain" {
		t.Fatalf("keys: %v", out)
	}
	out = run(map[string]any{"operation": "keys", "pattern": "*", "limit": 2.0})
	if len(out) != 2 {
		t.Fatalf("a limit of 2: %v", out)
	}
	// Delete.
	out = run(map[string]any{"operation": "delete", "key": "job:2"})
	if out[0].JSON["deleted"] != int64(1) {
		t.Fatalf("delete: %v", out)
	}
	// Publish sends the item as JSON when no message is given.
	sub := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	go valkey.Subscribe(ctx, valkey.Options{Address: s.Addr, Username: "flows", Password: "redis-secret-pw"}, []string{"events"}, func() { close(ready) }, func(_, m string) { sub <- m })
	<-ready
	out = run(map[string]any{"operation": "publish", "channel": "events"}, Item{JSON: map[string]any{"id": 7.0}})
	if out[0].JSON["receivers"] != int64(1) || <-sub != `{"id":7}` {
		t.Fatalf("publish: %v", out)
	}
	// Each node run's use of the resource is audited once.
	if len(f.done) != 11 {
		t.Fatalf("%d audit entries for 11 node runs", len(f.done))
	}
}

func TestRedisNodeErrors(t *testing.T) {
	s := valkeytest.Start(t, "redis-secret-pw")
	f := redisResource(t, s.Addr, "", "wrong-password-123", 0)
	_, _, err := runIntegration(t, f, "core.redis", map[string]any{"operation": "get", "key": "k"}, "")
	if err == nil || !strings.Contains(err.Error(), "sign-in refused") || strings.Contains(err.Error(), "wrong-password-123") {
		t.Fatalf("a refused sign-in: %v", err)
	}
	// A loopback server is refused unless an administrator saved the
	// resource or allowed the host.
	f = redisResource(t, s.Addr, "", "redis-secret-pw", 0)
	r := f.res["res"]
	r.AdminSaved = false
	f.res["res"] = r
	_, _, err = runIntegration(t, f, "core.redis", map[string]any{"operation": "get", "key": "k"}, "")
	if err == nil || !strings.Contains(err.Error(), "private network address blocked") {
		t.Fatalf("a private address: %v", err)
	}
	for params, want := range map[string]string{
		`{"operation":"get"}`:                       "name the key",
		`{"operation":"publish"}`:                   "name the channel",
		`{"operation":"keys","limit":0}`:            "a limit is 1",
		`{"operation":"set","key":"k","expire":-1}`: "whole number of seconds",
		`{"operation":"flush"}`:                     "operation is one of",
	} {
		if p := checkProblemsJSON(t, "core.redis", params); !strings.Contains(p, want) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
}

func TestRedisTrigger(t *testing.T) {
	s := valkeytest.Start(t, "redis-secret-pw")
	f := redisResource(t, s.Addr, "", "redis-secret-pw", 0)
	tl := startListener(t, f, "trigger.redis", map[string]any{"channels": []any{"orders", "alerts.*"}})
	tl.ready()
	pub := valkey.New(valkey.Options{Address: s.Addr, Password: "redis-secret-pw"})
	defer pub.Close()
	if _, err := pub.Do(context.Background(), "PUBLISH", "orders", `{"id":1}`); err != nil {
		t.Fatal(err)
	}
	if it := tl.next(); it["channel"] != "orders" || it["payload"].(map[string]any)["id"] != 1.0 || it["pattern"] != nil {
		t.Fatalf("a channel message: %v", it)
	}
	_, _ = pub.Do(context.Background(), "PUBLISH", "alerts.disk", "full")
	if it := tl.next(); it["channel"] != "alerts.disk" || it["pattern"] != "alerts.*" || it["payload"] != "full" {
		t.Fatalf("a pattern message: %v", it)
	}
	_, _ = pub.Do(context.Background(), "PUBLISH", "other", "x")
	tl.none(200 * time.Millisecond)
	if err := tl.stop(); err != nil {
		t.Fatalf("stopping: %v", err)
	}
	if len(f.done) != 1 || f.done[0] != nil {
		t.Fatalf("the connection's audit: %v", f.done)
	}
}

func TestRedisTriggerEnds(t *testing.T) {
	// A run that cannot start ends the connection, so the supervisor
	// tries again later.
	s := valkeytest.Start(t, "")
	f := redisResource(t, s.Addr, "", "", 0)
	boom := errors.New("the owner may not run the Flow")
	tl := startListenerWith(t, f, "trigger.redis", map[string]any{"channels": "jobs"}, func(tl *testListener) { tl.fail = boom })
	tl.ready()
	pub := valkey.New(valkey.Options{Address: s.Addr})
	defer pub.Close()
	_, _ = pub.Do(context.Background(), "PUBLISH", "jobs", "x")
	if err := tl.ended(); !errors.Is(err, boom) {
		t.Fatalf("ended with %v", err)
	}
	// The server going away ends it too.
	tl = startListener(t, f, "trigger.redis", map[string]any{"channels": "jobs"})
	tl.ready()
	s.Close()
	if err := tl.ended(); err == nil {
		t.Fatal("a lost connection ended cleanly")
	}
}

// TestRedisLive runs the node against a real server when
// WMI_TEST_REDIS_ADDR (host:port) is set, with WMI_TEST_REDIS_PASSWORD.
func TestRedisLive(t *testing.T) {
	addr := os.Getenv("WMI_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("no Redis server: set WMI_TEST_REDIS_ADDR")
	}
	f := redisResource(t, addr, "", os.Getenv("WMI_TEST_REDIS_PASSWORD"), 0)
	key := "wmi-test:" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, _, err := runIntegration(t, f, "core.redis", map[string]any{"operation": "set", "key": key, "value": "v", "expire": 60.0}, ""); err != nil {
		t.Fatal(err)
	}
	out, _, err := runIntegration(t, f, "core.redis", map[string]any{"operation": "get", "key": key}, "")
	if err != nil || out[0][0].JSON["value"] != "v" {
		t.Fatalf("get: %v %v", out, err)
	}
	if _, _, err := runIntegration(t, f, "core.redis", map[string]any{"operation": "delete", "key": key}, ""); err != nil {
		t.Fatal(err)
	}
}
