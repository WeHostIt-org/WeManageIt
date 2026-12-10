package databases

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// TestValkeyLiveDetail reads every part of the Valkey live view from the
// fake server: commands with their change, clients without the monitor's
// own connection, the slow log, latency events, pub/sub and nothing but
// the monitoring commands.
func TestValkeyLiveDetail(t *testing.T) {
	srv := valkeytest.Start(t, "monitor-secret-0123456789")
	srv.Slow(25000, "10.1.2.3:5555", "billing", "SET", "user:42:email", "person@example.com")
	srv.Latency("command", 12, 40)
	app := valkey.New(valkey.Options{Address: srv.Addr, Password: srv.Password, Name: "wmi:public:core:a"})
	defer app.Close()
	if _, err := app.Do(context.Background(), "GET", "x"); err != nil {
		t.Fatal(err)
	}
	defer subscribe(t, srv, "orders:42")()
	clock := at(0)
	r := &valkeyReader{client: valkey.New(valkey.Options{Address: srv.Addr, Password: srv.Password, Name: monitorClientName}), engine: "valkey", now: func() time.Time { return clock }}
	defer r.close()
	s, err := r.read(context.Background(), readOptions{Detail: true})
	if err != nil {
		t.Fatal(err)
	}
	d := s.Valkey
	if d == nil {
		t.Fatal("no detail")
	}
	if s.Info["maxmemory_policy"] != "noeviction" || s.Gauges["memory_used_ratio"] <= 0 || s.Info["rdb_last_bgsave_status"] != "ok" || s.counters["oom_rejections"] != 0 {
		t.Fatalf("overview %+v %+v", s.Gauges, s.Info)
	}
	var get *Command
	for i := range d.Commands {
		if d.Commands[i].Name == "get" {
			get = &d.Commands[i]
		}
	}
	if get == nil || get.Calls != 1 || get.CallsPerSecond != nil {
		t.Fatalf("commands %+v", d.Commands)
	}
	for _, c := range d.Clients {
		if c.Name == monitorClientName && c.Command == "client|list" {
			t.Fatal("the monitor's own connection is listed")
		}
	}
	if len(d.Clients) < 2 || !d.Clients[0].WeManageIt || d.Clients[0].Name != "wmi:public:core:a" || d.Clients[0].Addr == "" {
		t.Fatalf("clients %+v", d.Clients)
	}
	if len(d.SlowLog.Entries) != 1 || d.SlowLog.Length != 1 || d.SlowLog.Entries[0].Command != "set" || d.SlowLog.Entries[0].DurationMicros != 25000 ||
		d.SlowLog.Entries[0].Client != "10.1.2.3:5555" || d.SlowLog.Entries[0].ClientName != "billing" || len(d.SlowLog.Entries[0].Args) != 2 {
		t.Fatalf("slow log %+v", d.SlowLog)
	}
	if len(d.Latency) != 1 || d.Latency[0].Event != "command" || d.Latency[0].MaxMs != 40 {
		t.Fatalf("latency %+v", d.Latency)
	}
	if d.PubSub.Channels != 1 || len(d.PubSub.Top) != 1 || d.PubSub.Top[0].Channel != "orders:42" || d.PubSub.Top[0].Subscribers != 1 {
		t.Fatalf("pubsub %+v", d.PubSub)
	}
	for cmd := range srv.Commands {
		switch cmd {
		case "AUTH", "CLIENT", "INFO", "SLOWLOG", "LATENCY", "PUBSUB", "GET", "SUBSCRIBE":
		default:
			t.Errorf("sent %s", cmd)
		}
	}
	if srv.Count("KEYS") != 0 || srv.Count("SCAN") != 0 || srv.Count("MONITOR") != 0 {
		t.Fatal("a keyspace command was sent")
	}
	// The next reading has the per-second change.
	clock = at(5)
	s, err = r.read(context.Background(), readOptions{Detail: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range s.Valkey.Commands {
		if c.Name == "info" && (c.CallsPerSecond == nil || *c.CallsPerSecond != 0.2) {
			t.Fatalf("info %+v", c)
		}
	}
	// Without the detail, only INFO runs.
	before := srv.Count("SLOWLOG")
	if s, err = r.read(context.Background(), readOptions{}); err != nil || s.Valkey != nil || srv.Count("SLOWLOG") != before {
		t.Fatalf("background reading: %v %+v", err, s.Valkey)
	}
}

func subscribe(t *testing.T, srv *valkeytest.Server, channel string) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	go func() {
		_ = valkey.Subscribe(ctx, valkey.Options{Address: srv.Addr, Password: srv.Password, Name: "app"}, []string{channel}, func() { close(ready) }, func(string, string) {})
	}()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("not subscribed")
	}
	return cancel
}

// TestValkeyMissingCommandsSayWhichGrant shows a login whose ACL leaves out
// the slow log: the rest is read, and the grant is named.
func TestValkeyMissingCommandsSayWhichGrant(t *testing.T) {
	srv := valkeytest.Start(t, "")
	srv.Refuse = map[string]bool{"SLOWLOG": true, "CLIENT LIST": true}
	r := &valkeyReader{client: valkey.New(valkey.Options{Address: srv.Addr}), engine: "valkey"}
	defer r.close()
	s, err := r.read(context.Background(), readOptions{Detail: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.Valkey.SlowLog.Problem == "" || s.Valkey.ClientsProblem == "" || len(s.Missing) != 1 || !strings.Contains(s.Missing[0].Grant, "+slowlog|get") {
		t.Fatalf("%+v %+v", s.Valkey, s.Missing)
	}
	srv.Refuse = map[string]bool{"INFO": true}
	if s, err = r.read(context.Background(), readOptions{}); err == nil || len(s.Missing) != 1 {
		t.Fatalf("INFO refused: %v %+v", err, s)
	}
}

// TestValkeyViewerMasking shows that a viewer without the sensitive right
// gets no slow log arguments, addresses or channel names, and that the
// shared sample keeps them.
func TestValkeyViewerMasking(t *testing.T) {
	secret := "person@example.com"
	shared := Sample{OK: true, Engine: "valkey", Valkey: &ValkeyDetail{
		Clients:  []ValkeyClient{{ID: "1", Name: "app", Addr: "10.0.0.9:4000"}},
		SlowLog:  SlowLog{Entries: []SlowEntry{{Command: "set", Args: []string{"user:42:email", secret}, Client: "10.0.0.9:4000"}}},
		PubSub:   PubSub{Channels: 1, Top: []ChannelCount{{Channel: "user:42", Subscribers: 1}}},
		Replicas: []Replica{{Name: "Replica 1", Addr: "10.0.0.8:6379"}},
	}}
	masked := shared.forViewer(false, false)
	body, _ := json.Marshal(masked)
	for _, s := range []string{secret, "user:42", "10.0.0.9", "10.0.0.8"} {
		if strings.Contains(string(body), s) {
			t.Errorf("%s reached a viewer without the right: %s", s, body)
		}
	}
	if !masked.Valkey.SlowLog.Entries[0].ArgsMasked || masked.Valkey.SlowLog.Entries[0].Command != "set" || !masked.Valkey.Clients[0].AddrHidden || !masked.Valkey.PubSub.NamesHidden {
		t.Fatalf("%s", body)
	}
	if shared.Valkey.SlowLog.Entries[0].Args[1] != secret || shared.Valkey.Clients[0].Addr == "" {
		t.Fatal("masking changed the shared sample")
	}
	if raw := shared.forViewer(true, true); raw.Valkey.SlowLog.Entries[0].Args[1] != secret {
		t.Fatal("raw viewers get the arguments")
	}
	if shared.summary().Valkey != nil {
		t.Fatal("history keeps the live detail")
	}
}

func TestValkeyInfoReadsReplicationAndRejectedWrites(t *testing.T) {
	info := valkey.Info("role:master\r\nmaster_repl_offset:5000\r\nslave0:ip=10.0.0.2,port=6380,state=online,offset=4200,lag=1\r\nslave1:ip=10.0.0.3,port=6380,state=online,offset=5000,lag=0\r\n" +
		"errorstat_OOM:count=7\r\nused_memory:900\r\nmaxmemory:1000\r\nredis_version:7.4.1\r\n")
	s := valkeySample("redis", info)
	if s.Gauges["replication_lag_bytes"] != 800 || s.counters["oom_rejections"] != 7 || s.Gauges["memory_used_ratio"] != 0.9 || s.Engine != "redis" {
		t.Fatalf("%+v %+v", s.Gauges, s.counters)
	}
	rs := replicas(info)
	if len(rs) != 2 || rs[0].Addr != "10.0.0.2:6380" || *rs[0].LagBytes != 800 || *rs[0].LagSeconds != 1 {
		t.Fatalf("%+v", rs)
	}
}
