package firewall

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// load is how much TestFirewallLoad simulates.
type load struct {
	servers, sampled int // Servers, and those whose traffic is sampled
	events           int // blocked packets a Server reports each minute
	flows            int // connections a sampled Server has each minute
	days, flowDays   int // how far back events and the minutes of traffic go
	hourDays         int // how far back the hours of traffic go
	minutes          int // live minutes that are measured
}

// TestFirewallLoad measures the firewall workspace at a realistic rate with
// everything retention keeps already there: Servers that report blocked
// packets and traffic every minute, the jobs that count events by hour,
// shorten addresses and remove what is too old, and the pages on top. By
// default it is small and catches a job or page that no longer fits its
// interval. WMI_FIREWALL_LOAD=full is the size of the figures in
// docs/FIREWALL.md; it needs about 5 GB of disk and a few minutes.
func TestFirewallLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("load test")
	}
	size := load{servers: 10, sampled: 4, events: 6, flows: 40, days: 7, flowDays: 1, hourDays: 7, minutes: 3}
	// A page of a day, a page of a week or a report, and a job.
	page, week, job := 3*time.Second, 5*time.Second, 10*time.Second
	if os.Getenv("WMI_FIREWALL_LOAD") == "full" {
		size = load{servers: 50, sampled: 20, events: 10, flows: 40, days: 7, flowDays: 3, hourDays: 30, minutes: 10}
		page, week, job = 2*time.Second, 10*time.Second, 20*time.Second
	}
	f := newFixture(t)
	exec := func(what, sql string, args ...any) int64 {
		t.Helper()
		tag, err := f.m.DB.Exec(f.ctx, sql, args...)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return tag.RowsAffected()
	}
	s, _ := f.m.Settings(f.ctx)
	s.EventDays, s.CountDays, s.FullIPDays, s.PacketDays = size.days, size.flowDays, size.flowDays, 1
	saveSettings(t, f, s)

	servers := []target{{ID: f.env, Name: "web-1", Agent: "agent-1"}}
	for i := 1; i < size.servers; i++ {
		x := target{ID: platform.ID(), Name: fmt.Sprintf("srv-%d", i), Agent: fmt.Sprintf("agent-%d", i+1)}
		exec("a Server", `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,$3)`, x.ID, x.Name, "agent://"+x.Agent)
		exec("host management", `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, x.ID)
		servers = append(servers, x)
	}
	// What is there already. Attackers come back: a few of them make most of
	// the noise. The oldest hour is due to go.
	exec("numbers", `CREATE TABLE load_servers AS SELECT id,row_number() OVER(ORDER BY name)-1 n FROM environments`)
	perDay := size.servers * size.events * 1440
	began := time.Now()
	events := exec("events", `INSERT INTO sec_events(at,source,action,src_ip,port,proto,rule,environment_id,ip_truncated)
 SELECT $1::timestamptz-make_interval(secs=>86400.0*x.n/$2),'host_fw',CASE WHEN x.n%20=0 THEN 'allow' ELSE 'block' END,
 CASE WHEN x.n>$5 THEN network(set_masklen(a,24))::inet ELSE a END,(ARRAY[22,23,80,443,445,3389,5060,8080])[1+x.n%8],CASE WHEN x.n%9=0 THEN 'udp' ELSE 'tcp' END,'INPUT policy',l.id,x.n>$5
 FROM (SELECT n,'20.0.0.0'::inet+(power(hashint8(n)&16383,2)/1700+n/$2*200000)::bigint a FROM generate_series(1,$3::bigint) n) x JOIN load_servers l ON l.n=x.n%$4`,
		f.now, perDay, perDay*size.days+perDay/24, size.servers, perDay*size.flowDays+perDay/24)
	flow := func(table string, step time.Duration, rows, span int) int64 {
		return exec(table, `INSERT INTO `+table+`(environment_id,at,direction,proto,remote,port,process,container,bytes_in,bytes_out,packets_in,packets_out,connections,ip_truncated)
 SELECT l.id,date_trunc('hour',$1::timestamptz)-(m*$2::interval),(ARRAY['out','in','out','local'])[1+c%4],'tcp',
 CASE WHEN m*$2::interval>$5::interval THEN network(set_masklen('30.0.0.0'::inet+(hashint8(c*7919+m%97*(c%4/3))&65535),24))::inet ELSE '30.0.0.0'::inet+(hashint8(c*7919+m%97*(c%4/3))&65535) END,443+c,'','shop/service-'||c%12,c*900,c*1700,c,c*2,1,m*$2::interval>$5::interval
 FROM generate_series(1,$3::bigint) m,generate_series(1,$4::bigint) c,load_servers l WHERE l.n<$6 ON CONFLICT DO NOTHING`, f.now, step, span, rows, time.Duration(size.flowDays)*24*time.Hour, size.sampled)
	}
	minutes := flow("sec_flows", time.Minute, size.flows, size.flowDays*1440+60)
	hours := flow("sec_flows_hourly", time.Hour, size.flows*5, size.hourDays*24)
	exec("statistics", `ANALYZE`)
	t.Logf("%d Servers, %d events, %d minutes and %d hours of traffic, written in %v", size.servers, events, minutes, hours, time.Since(began).Round(time.Second))

	timed := func(what string, budget time.Duration, run func()) {
		t.Helper()
		start := time.Now()
		run()
		took := time.Since(start)
		t.Logf("%-22s %8.0f ms", what, float64(took.Microseconds())/1000)
		if !raceEnabled && took > budget {
			t.Errorf("%s took %v, over its budget of %v", what, took, budget)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	timed("first rollup", 3*time.Minute, func() { must(f.m.rollup(f.ctx)) })

	// Live: each minute every Server reports, traffic arrives in four
	// samples, and the jobs of the minute run.
	var slowest, rollups time.Duration
	st := baseState()
	for minute := range size.minutes {
		f.advance(time.Minute)
		start := time.Now()
		for i, x := range servers {
			st.CheckedAt, st.Events = f.now, nil
			for e := range size.events {
				st.Events = append(st.Events, agentprotocol.FirewallEvent{At: f.now.Add(-time.Duration(e) * time.Second), Action: "block", Source: fmt.Sprintf("20.0.%d.%d", (i*7+minute)%256, e+1), Port: 22, Proto: "tcp", Rule: "INPUT policy"})
			}
			must(f.m.apply(f.ctx, x, s, st))
			if i >= size.sampled {
				continue
			}
			for range 4 {
				sample := agentprotocol.TrafficSample{State: agentprotocol.TrafficOK, Conntrack: "procfs", Connections: size.flows}
				for c := range size.flows {
					sample.Flows = append(sample.Flows, agentprotocol.TrafficFlow{Minute: f.now.Truncate(time.Minute), Direction: "out", Proto: "tcp", Remote: fmt.Sprintf("30.0.%d.%d", (c*31+minute)%256, c+1), Port: 443 + c, Container: fmt.Sprintf("shop/service-%d", c%12), BytesIn: 900, BytesOut: 1700, Connections: 1})
				}
				must(f.m.applyTraffic(f.ctx, x, s, sample))
			}
		}
		f.m.matchThreats(f.ctx)
		f.m.runResponses(f.ctx, false)
		counted := time.Now()
		must(f.m.rollup(f.ctx))
		rollups = max(rollups, time.Since(counted))
		slowest = max(slowest, time.Since(start))
	}
	t.Logf("%-22s %8.0f ms, of which counting by hour %.0f ms", "the slowest minute", float64(slowest.Microseconds())/1000, float64(rollups.Microseconds())/1000)
	if !raceEnabled && slowest > 20*time.Second {
		t.Errorf("a minute's work took %v", slowest)
	}

	// The hourly jobs, with an hour of each kind due.
	count := func(sql string) (n int64) {
		t.Helper()
		must(f.m.DB.QueryRow(f.ctx, sql).Scan(&n))
		return n
	}
	before := count(`SELECT COALESCE(sum(events),0) FROM sec_event_hours`)
	timed("shorten addresses", job, func() {
		n, err := f.m.truncateOld(f.ctx, s)
		if must(err); n == 0 {
			t.Error("no address was due")
		}
	})
	timed("remove old events", job, func() { must(f.m.prune(f.ctx, s)) })
	timed("shorten traffic", job, func() {
		_, err := f.m.truncateTraffic(f.ctx, s)
		must(err)
	})
	timed("remove old traffic", job, func() { must(f.m.pruneTraffic(f.ctx, s)) })
	timed("count by hour", job, func() { must(f.m.rollup(f.ctx)) })
	if left := count(`SELECT count(*) FROM sec_events`); left >= events+int64(size.minutes*size.servers*size.events) {
		t.Errorf("nothing was removed: %d events", left)
	}
	if after := count(`SELECT COALESCE(sum(events),0) FROM sec_event_hours`); after != before {
		t.Errorf("the hourly counts went from %d to %d with the events they were made of", before, after)
	}

	for _, p := range []struct{ name, path string }{
		{"Overview", "/api/firewall"}, {"events", "/api/firewall/events"}, {"blocked addresses", "/api/firewall/blocks"},
		{"Traffic, 1 hour", "/api/firewall/traffic?hours=1"}, {"Traffic, 24 hours", "/api/firewall/traffic?hours=24"}, {"Traffic, 7 days", "/api/firewall/traffic?hours=168"},
		{"flows, 24 hours", "/api/firewall/traffic/flows?hours=24"}, {"attackers", "/api/firewall/attackers"}, {"attackers, 7 days", "/api/firewall/attackers?hours=168"}, {"threat intel", "/api/firewall/threat-intel"},
		{"threat groups", "/api/firewall/threat-intel/groups"}, {"an address", "/api/firewall/investigate/address?address=20.0.0.1"},
		{"a Server", "/api/environments/" + f.env + "/firewall/investigation"}, {"timeline", "/api/firewall/investigate/timeline?address=20.0.0.1"},
		{"a hunt, 7 days", "/api/firewall/hunt?sources=host_fw&port=22&hours=168"}, {"exposure", "/api/firewall/exposure"}, {"a report", "/api/firewall/reports/attacks"},
	} {
		budget := page
		if strings.HasSuffix(p.path, "hours=168") || strings.Contains(p.path, "/reports/") {
			budget = week
		}
		timed(p.name, budget, func() {
			if code, body := f.call("admin", "GET", p.path, nil); code != 200 {
				t.Errorf("%s: %d %.300s", p.path, code, body)
			}
		})
	}
}
