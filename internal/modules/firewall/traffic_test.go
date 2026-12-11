package firewall

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func trafficAnswer(at time.Time, remote string) agentprotocol.TrafficSample {
	minute := at.UTC().Truncate(time.Minute)
	return agentprotocol.TrafficSample{State: agentprotocol.TrafficOK, Conntrack: "procfs", Accounting: true, Sockets: true, DNS: "on", Connections: 3, TookMillis: 12, CPUMillis: 9, MemoryBytes: 4096,
		Flows: []agentprotocol.TrafficFlow{
			{Minute: minute, Direction: "out", Proto: "tcp", Remote: remote, Port: 443, Process: "curl", BytesIn: 9000, BytesOut: 1000, PacketsIn: 9, PacketsOut: 5, Connections: 1},
			{Minute: minute, Direction: "in", Proto: "tcp", Remote: "198.51.100.7", Port: 8080, Container: "shop/web", BytesIn: 700, BytesOut: 5000, Connections: 2},
			{Minute: minute, Direction: "sideways", Proto: "tcp", Remote: "192.0.2.1"},
			{Minute: minute, Direction: "out", Proto: "tcp", Remote: "not an address"},
		},
		Names: []agentprotocol.TrafficName{{Address: remote, Name: "www.example.com", At: at}, {Address: remote, Name: "bad name!", At: at}},
	}
}

func enableTraffic(t *testing.T, f *fixture, dns bool) {
	t.Helper()
	code, body := f.call("admin", "PUT", "/api/environments/"+f.env+"/firewall/collect", Collect{ProxyLog: true, Traffic: true, TrafficSeconds: 5, TrafficDNS: dns})
	if code != 200 {
		t.Fatalf("collect %d %s", code, body)
	}
}

// TestTrafficSampleAndView samples only Servers that collect traffic, adds
// records that arrive in two samples, keeps DNS names, and serves the view
// and flow list only for Servers the person may read.
func TestTrafficSampleAndView(t *testing.T) {
	f := newFixture(t)
	var asked []agentprotocol.TrafficRequest
	f.m.Traffic = func(_ context.Context, agent string, in agentprotocol.TrafficRequest) (agentprotocol.TrafficSample, error) {
		asked = append(asked, in)
		return trafficAnswer(f.m.now(), "93.184.216.34"), nil
	}
	f.m.readTrafficDue(f.ctx)
	if len(asked) != 0 {
		t.Fatal("sampled a Server whose traffic is off by default")
	}
	enableTraffic(t, f, true)
	f.m.readTrafficDue(f.ctx)
	if len(asked) != 1 || !asked[0].DNS || asked[0].IntervalSeconds != 5 || asked[0].MaxRows != agentprotocol.MaxTrafficRows {
		t.Fatalf("asked %+v", asked)
	}
	f.m.readTrafficDue(f.ctx)
	if len(asked) != 1 {
		t.Fatal("sampled again before the interval")
	}
	f.advance(6 * time.Second)
	f.m.readTrafficDue(f.ctx)
	if len(asked) != 2 {
		t.Fatalf("not sampled after the interval: %d", len(asked))
	}
	code, body := f.call("viewer", "GET", "/api/firewall/traffic?hours=1", nil)
	var v TrafficView
	json.Unmarshal(body, &v)
	if code != 200 || len(v.Servers) != 1 || v.Servers[0].State != "ok" || !v.Servers[0].Accounting || v.Servers[0].Collect.TrafficSeconds != 5 {
		t.Fatalf("view %d %s", code, body)
	}
	if v.Totals.BytesIn != 2*(9000+700) || v.Totals.BytesOut != 2*(1000+5000) || v.Totals.Connections != 6 || v.Remotes != 2 || v.Step != "minute" {
		t.Fatalf("totals %+v remotes %d", v.Totals, v.Remotes)
	}
	if len(v.Talkers) != 2 || v.Talkers[0].Address != "93.184.216.34" || len(v.Talkers[0].Names) != 1 || v.Talkers[0].Names[0] != "www.example.com" || v.Talkers[0].Ports[0] != 443 {
		t.Fatalf("talkers %+v", v.Talkers)
	}
	if len(v.Processes) != 1 || v.Processes[0].Key != "curl" || len(v.Containers) != 1 || v.Containers[0].Key != "shop/web" || v.Containers[0].BytesOut != 10000 || len(v.Ports) != 2 {
		t.Fatalf("keys %+v %+v %+v", v.Processes, v.Containers, v.Ports)
	}
	// The hourly records hold the same.
	_, body = f.call("viewer", "GET", "/api/firewall/traffic?hours=24", nil)
	json.Unmarshal(body, &v)
	if v.Step != "hour" || v.Totals.BytesIn != 2*(9000+700) {
		t.Fatalf("hourly %+v", v.Totals)
	}
	// The flow list narrows by range and port.
	code, body = f.call("viewer", "GET", "/api/firewall/traffic/flows?q=93.184.216.0/24&port=443", nil)
	var flows []TrafficFlowRecord
	json.Unmarshal(body, &flows)
	if code != 200 || len(flows) != 1 || flows[0].Process != "curl" || flows[0].BytesIn != 18000 || flows[0].Server != "web-1" || flows[0].Names[0] != "www.example.com" {
		t.Fatalf("flows %d %s", code, body)
	}
	// A record without names lists none, not null.
	if _, body = f.call("viewer", "GET", "/api/firewall/traffic/flows?port=8080", nil); !strings.Contains(string(body), `"names":[]`) {
		t.Fatalf("names %s", body)
	}
	if code, _ = f.call("viewer", "GET", "/api/firewall/traffic/flows?q=nonsense", nil); code != 400 {
		t.Fatalf("bad q %d", code)
	}
	if code, _ = f.call("viewer", "GET", "/api/firewall/traffic?direction=up", nil); code != 400 {
		t.Fatalf("bad direction %d", code)
	}
	// A person who may not read the Server sees nothing.
	f.m.CanRead = func(context.Context, string, string, string) bool { return false }
	_, body = f.call("viewer", "GET", "/api/firewall/traffic", nil)
	json.Unmarshal(body, &v)
	if len(v.Servers) != 0 || v.Totals.BytesIn != 0 || len(v.Talkers) != 0 {
		t.Fatalf("hidden %s", body)
	}
	if code, _ = f.call("viewer", "GET", "/api/firewall/traffic/flows?server="+f.env, nil); code != 403 {
		t.Fatalf("hidden server %d", code)
	}
	_, body = f.call("viewer", "GET", "/api/firewall/traffic/flows", nil)
	if strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("hidden flows %s", body)
	}
	// Metrics use the wmi_netflow_ prefix.
	names := map[string]bool{}
	for _, s := range f.m.TrafficSamples(f.ctx) {
		names[s.Name] = true
	}
	if !names["wmi_netflow_bytes_5m"] || !names["wmi_netflow_sample_ms"] || !names["wmi_netflow_new_destinations_24h"] {
		t.Fatalf("metrics %v", names)
	}
}

// TestTrafficNewDestinations writes a new_destination event only for a
// network first seen after the first day of sampling.
func TestTrafficNewDestinations(t *testing.T) {
	f := newFixture(t)
	remote := "93.184.216.34"
	f.m.Traffic = func(context.Context, string, agentprotocol.TrafficRequest) (agentprotocol.TrafficSample, error) {
		return trafficAnswer(f.m.now(), remote), nil
	}
	enableTraffic(t, f, false)
	f.m.readTrafficDue(f.ctx)
	count := func() int {
		var n int
		f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_events WHERE source='netflow' AND action='new_destination'`).Scan(&n)
		return n
	}
	if count() != 0 {
		t.Fatal("new destination during the first day")
	}
	f.advance(25 * time.Hour)
	f.m.readTrafficDue(f.ctx)
	if count() != 0 {
		t.Fatal("a known destination counted as new")
	}
	// Another address in the same /24 is not new; another network is.
	remote = "93.184.216.99"
	f.advance(6 * time.Second)
	f.m.readTrafficDue(f.ctx)
	if count() != 0 {
		t.Fatal("same network counted as new")
	}
	remote = "203.0.113.50"
	f.advance(6 * time.Second)
	f.m.readTrafficDue(f.ctx)
	if count() != 1 {
		t.Fatalf("new destinations %d", count())
	}
	_, body := f.call("viewer", "GET", "/api/firewall/traffic", nil)
	var v TrafficView
	json.Unmarshal(body, &v)
	if len(v.NewDestinations) != 1 || v.NewDestinations[0].DstIP != "203.0.113.50" || v.NewDestinations[0].Port != 443 || v.NewDestinations[0].Rule != "process curl" {
		t.Fatalf("new %+v", v.NewDestinations)
	}
	// The netflow source turned off: no samples at all.
	f.m.DB.Exec(f.ctx, `INSERT INTO settings(key,value) VALUES('firewall','{"sources":{"netflow":false},"version":1}') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`)
	f.advance(time.Minute)
	calls := 0
	f.m.Traffic = func(context.Context, string, agentprotocol.TrafficRequest) (agentprotocol.TrafficSample, error) {
		calls++
		return agentprotocol.TrafficSample{}, nil
	}
	f.m.readTrafficDue(f.ctx)
	if calls != 0 {
		t.Fatal("sampled with the netflow source off")
	}
}

// TestTrafficRetention stores addresses older than the full-address period
// as their network, merging records, and prunes old records and names.
func TestTrafficRetention(t *testing.T) {
	f := newFixture(t)
	n := 0
	f.m.Traffic = func(context.Context, string, agentprotocol.TrafficRequest) (agentprotocol.TrafficSample, error) {
		n++
		remote := "93.184.216.34"
		if n == 2 {
			remote = "93.184.216.35"
		}
		return trafficAnswer(f.m.now(), remote), nil
	}
	enableTraffic(t, f, true)
	f.m.readTrafficDue(f.ctx)
	f.advance(6 * time.Second)
	f.m.readTrafficDue(f.ctx)
	f.advance(31 * 24 * time.Hour)
	s, _ := f.m.Settings(f.ctx)
	s.CountDays = 30
	if _, err := f.m.truncateTraffic(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	var whole, truncated int
	var bytesIn int64
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE NOT ip_truncated),count(*) FILTER (WHERE ip_truncated) FROM sec_flows`).Scan(&whole, &truncated)
	f.m.DB.QueryRow(f.ctx, `SELECT bytes_in FROM sec_flows WHERE remote='93.184.216.0/24'::inet AND port=443`).Scan(&bytesIn)
	if whole != 0 || truncated != 2 || bytesIn != 18000 {
		t.Fatalf("whole %d truncated %d merged bytes %d", whole, truncated, bytesIn)
	}
	var names int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_dns_names`).Scan(&names)
	if names != 0 {
		t.Fatal("names kept past the full-address period")
	}
	// The view shows truncated records as networks.
	code, body := f.call("admin", "GET", "/api/firewall/traffic/flows?hours=168&end="+f.m.now().Add(-30*24*time.Hour-23*time.Hour).Format(time.RFC3339), nil)
	if code != 200 || !strings.Contains(string(body), `"remote":"93.184.216.0/24"`) || !strings.Contains(string(body), `"truncated":true`) {
		t.Fatalf("truncated view %d %s", code, body)
	}
	s.CountDays, s.EventDays = 7, 7
	if err := f.m.pruneTraffic(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	var left int
	f.m.DB.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM sec_flows)+(SELECT count(*) FROM sec_flows_hourly)+(SELECT count(*) FROM fw_flow_destinations)`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d records left after pruning", left)
	}
}

// TestTrafficAgentStates says to upgrade an agent that does not know the
// task, keeps the reason a Server cannot be sampled, and ignores a sample
// refused as too soon.
func TestTrafficAgentStates(t *testing.T) {
	f := newFixture(t)
	enableTraffic(t, f, false)
	f.m.Traffic = func(context.Context, string, agentprotocol.TrafficRequest) (agentprotocol.TrafficSample, error) {
		return agentprotocol.TrafficSample{}, errUnknownOp
	}
	f.m.readTrafficDue(f.ctx)
	_, body := f.call("admin", "GET", "/api/firewall/traffic", nil)
	var v TrafficView
	json.Unmarshal(body, &v)
	if v.Servers[0].State != agentprotocol.TrafficUnavailable || !strings.Contains(v.Servers[0].Message, "upgrade") {
		t.Fatalf("old agent %+v", v.Servers[0])
	}
	// Asked again after ten minutes, not every interval.
	calls := 0
	f.m.Traffic = func(context.Context, string, agentprotocol.TrafficRequest) (agentprotocol.TrafficSample, error) {
		calls++
		return agentprotocol.TrafficSample{State: agentprotocol.TrafficTooSoon}, nil
	}
	f.advance(time.Minute)
	f.m.readTrafficDue(f.ctx)
	if calls != 0 {
		t.Fatal("an unavailable Server was asked again within ten minutes")
	}
	f.advance(10 * time.Minute)
	f.m.readTrafficDue(f.ctx)
	_, body = f.call("admin", "GET", "/api/firewall/traffic", nil)
	json.Unmarshal(body, &v)
	if calls != 1 || v.Servers[0].State != agentprotocol.TrafficUnavailable {
		t.Fatalf("too soon overwrote the state: %d %+v", calls, v.Servers[0])
	}
	// Collection off: the Server shows as off.
	code, _ := f.call("admin", "PUT", "/api/environments/"+f.env+"/firewall/collect", Collect{ProxyLog: true, Traffic: false, TrafficSeconds: 5, Version: 1})
	_, body = f.call("admin", "GET", "/api/firewall/traffic", nil)
	json.Unmarshal(body, &v)
	if code != 200 || v.Servers[0].State != "off" || v.Servers[0].StaleReason == "" {
		t.Fatalf("off %d %+v", code, v.Servers[0])
	}
}
