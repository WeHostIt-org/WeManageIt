package firewall

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/metrics"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Traffic (FW3): each Server whose collection has traffic on is sampled by
// its agent every TrafficSeconds (5–60), and every 5 seconds while someone
// watches the Traffic tab. The agent sends what changed since the last
// sample as flow records per minute; Core keeps them per minute (CountDays)
// and per hour (EventDays), truncates their addresses after FullIPDays,
// keeps the names DNS answers gave (FullIPDays), and notes the networks
// each Server talks to, so a new one after the first day is a
// new_destination event (source netflow). Nothing here changes a Server.

// learning is how long a Server's traffic is sampled before a destination
// it has not talked to counts as new.
const learning = 24 * time.Hour

// maxNewDestinations is the most new_destination events one sample writes.
const maxNewDestinations = 50

// trafficOn is the SQL condition for Servers whose traffic is sampled.
const trafficOn = `COALESCE((SELECT c.traffic FROM fw_collect c WHERE c.environment_id::text=t.id),false)`

// readTrafficDue samples the Servers whose last sample is older than their
// interval. A Server that cannot be sampled is asked again after ten
// minutes.
func (m *Module) readTrafficDue(ctx context.Context) {
	if m.Traffic == nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil || !s.SourceOn("netflow") {
		return
	}
	now := m.now()
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,t.agent FROM (`+eligible+`) t(id,name,agent)
 JOIN fw_collect c ON c.environment_id::text=t.id AND c.traffic
 LEFT JOIN fw_traffic_hosts h ON h.environment_id::text=t.id
 WHERE h.checked_at IS NULL OR (h.state IN ('ok','error') AND h.checked_at <= $1::timestamptz - make_interval(secs => c.traffic_seconds - 1)) OR h.checked_at < $1::timestamptz - interval '10 minutes'
 ORDER BY h.checked_at NULLS FIRST LIMIT 200`, now)
	if err != nil {
		return
	}
	var due []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.ID, &t.Name, &t.Agent) == nil {
			due = append(due, t)
		}
	}
	rows.Close()
	done := make(chan struct{}, len(due))
	for _, t := range due {
		go func(t target) {
			defer func() { done <- struct{}{} }()
			if err := m.readTraffic(ctx, t); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Firewall: sampling traffic failed", "server_id", t.ID, "server", t.Name, "error", err)
			}
		}(t)
	}
	for range due {
		<-done
	}
}

// readTraffic samples one Server and keeps what it sent.
func (m *Module) readTraffic(ctx context.Context, t target) error {
	if _, busy := m.reading.LoadOrStore("traffic:"+t.ID, true); busy {
		return nil
	}
	defer m.reading.Delete("traffic:" + t.ID)
	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	c, err := m.readCollect(ctx, m.DB, t.ID)
	if err != nil || !c.Traffic {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	res, err := m.Traffic(rctx, t.Agent, agentprotocol.TrafficRequest{MaxRows: agentprotocol.MaxTrafficRows, DNS: c.TrafficDNS, IntervalSeconds: c.TrafficSeconds})
	if err != nil {
		res = agentprotocol.TrafficSample{State: agentprotocol.TrafficError, Message: err.Error()}
		if strings.Contains(err.Error(), "predates") || strings.Contains(err.Error(), "Unknown agent operation") {
			res.State, res.Message = agentprotocol.TrafficUnavailable, "This Server's agent predates traffic sampling; upgrade it"
		}
	}
	if res.State == agentprotocol.TrafficTooSoon {
		// Another read just sampled it; that one is kept.
		return nil
	}
	return m.applyTraffic(ctx, t, s, res)
}

// flowRow is a flow record as stored.
type flowRow struct {
	at                               time.Time
	dir, proto, remote               string
	port                             int
	process, container               string
	truncated                        bool
	bytesIn, bytesOut, pktIn, pktOut int64
	conns                            int
	geo, asOrg                       string
	asn                              int64
}

type flowRowKey struct {
	at                 time.Time
	dir, proto, remote string
	port               int
	process, container string
}

var flowDirections = map[string]bool{agentprotocol.FlowOut: true, agentprotocol.FlowIn: true, agentprotocol.FlowLocal: true, agentprotocol.FlowForward: true}

// applyTraffic keeps a sample: the Server's sampler state, its flow
// records per minute and per hour, DNS names, and new destinations.
func (m *Module) applyTraffic(ctx context.Context, t target, s Settings, res agentprotocol.TrafficSample) error {
	now := m.now().UTC()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if res.State != agentprotocol.TrafficOK {
		if _, err = tx.Exec(ctx, `INSERT INTO fw_traffic_hosts(environment_id,state,message,checked_at) VALUES($1::uuid,$2,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET state=EXCLUDED.state,message=EXCLUDED.message,checked_at=EXCLUDED.checked_at`, t.ID, res.State, clip(res.Message, 500), now); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	sampled := res.Dropped > 0 || res.Untracked > 0 || res.Truncated
	var since *time.Time
	if err = tx.QueryRow(ctx, `INSERT INTO fw_traffic_hosts(environment_id,state,message,conntrack,accounting,sockets,dns,connections,dropped,untracked,truncated,sampled_at,took_ms,cpu_ms,memory_bytes,since,checked_at,ok_at)
 VALUES($1::uuid,'ok','',$2,$3,$4,$5,$6,$7,$8,$9,CASE WHEN $10 THEN $11::timestamptz END,$12,$13,$14,$11,$11,$11)
 ON CONFLICT(environment_id) DO UPDATE SET state='ok',message='',conntrack=EXCLUDED.conntrack,accounting=EXCLUDED.accounting,sockets=EXCLUDED.sockets,dns=EXCLUDED.dns,
 connections=EXCLUDED.connections,dropped=EXCLUDED.dropped,untracked=EXCLUDED.untracked,truncated=EXCLUDED.truncated,
 sampled_at=COALESCE(EXCLUDED.sampled_at,fw_traffic_hosts.sampled_at),took_ms=EXCLUDED.took_ms,cpu_ms=EXCLUDED.cpu_ms,memory_bytes=EXCLUDED.memory_bytes,
 since=COALESCE(fw_traffic_hosts.since,EXCLUDED.since),checked_at=EXCLUDED.checked_at,ok_at=EXCLUDED.ok_at RETURNING since`,
		t.ID, clip(res.Conntrack, 20), res.Accounting, res.Sockets, clip(res.DNS, 300), res.Connections, res.Dropped, res.Untracked, res.Truncated, sampled, now,
		res.TookMillis, res.CPUMillis, res.MemoryBytes).Scan(&since); err != nil {
		return err
	}
	if !s.SourceOn("netflow") {
		// Turned off: the sampler's state is kept, its records are not.
		return tx.Commit(ctx)
	}
	cutoff := now.Add(-time.Duration(s.FullIPDays) * 24 * time.Hour)
	geo := m.geoLookup()
	minutes := map[flowRowKey]*flowRow{}
	hours := map[flowRowKey]*flowRow{}
	type dest struct {
		network, remote string
		port            int
		proto, owner    string
		geo, asOrg      string
		asn             int64
	}
	dests := map[string]dest{}
	for _, f := range res.Flows {
		a, err := netip.ParseAddr(f.Remote)
		if err != nil || !flowDirections[f.Direction] || f.Port < 0 || f.Port > 65535 || f.Minute.IsZero() || f.Minute.After(now.Add(time.Minute)) {
			continue
		}
		a = a.Unmap()
		r := flowRow{at: f.Minute.UTC().Truncate(time.Minute), dir: f.Direction, proto: clip(strings.ToLower(f.Proto), 16), remote: a.String(), port: f.Port,
			process: clip(f.Process, 100), container: clip(f.Container, 200), bytesIn: max(f.BytesIn, 0), bytesOut: max(f.BytesOut, 0),
			pktIn: max(f.PacketsIn, 0), pktOut: max(f.PacketsOut, 0), conns: max(f.Connections, 0)}
		if geo != nil && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() {
			r.geo, r.asn, r.asOrg = geo.lookup(a)
			r.asOrg = clip(r.asOrg, 200)
		}
		p, _ := TruncatedPrefix(r.remote)
		if r.at.Before(cutoff) {
			r.remote, r.truncated = p.String(), true
		}
		for _, agg := range []struct {
			m  map[flowRowKey]*flowRow
			at time.Time
		}{{minutes, r.at}, {hours, r.at.Truncate(time.Hour)}} {
			k := flowRowKey{agg.at, r.dir, r.proto, r.remote, r.port, r.process, r.container}
			if cur := agg.m[k]; cur != nil {
				cur.bytesIn, cur.bytesOut, cur.pktIn, cur.pktOut, cur.conns = cur.bytesIn+r.bytesIn, cur.bytesOut+r.bytesOut, cur.pktIn+r.pktIn, cur.pktOut+r.pktOut, cur.conns+r.conns
			} else {
				c := r
				c.at = agg.at
				agg.m[k] = &c
			}
		}
		if r.dir == agentprotocol.FlowOut && (a.IsGlobalUnicast() && !a.IsPrivate()) {
			key := p.String() + "|" + strconv.Itoa(r.port) + "|" + r.proto
			if _, ok := dests[key]; !ok {
				owner := ""
				switch {
				case r.container != "":
					owner = "container " + r.container
				case r.process != "":
					owner = "process " + r.process
				}
				dests[key] = dest{network: p.String(), remote: a.String(), port: r.port, proto: r.proto, owner: owner, geo: r.geo, asOrg: r.asOrg, asn: r.asn}
			}
		}
	}
	for _, tbl := range []struct {
		name string
		rows map[flowRowKey]*flowRow
	}{{"sec_flows", minutes}, {"sec_flows_hourly", hours}} {
		if len(tbl.rows) == 0 {
			continue
		}
		var at []time.Time
		var dir, proto, remote, process, container, geos, orgs []string
		var port, conns []int32
		var trunc []bool
		var bin, bout, pin, pout, asns []int64
		for _, r := range tbl.rows {
			at, dir, proto, remote, process, container = append(at, r.at), append(dir, r.dir), append(proto, r.proto), append(remote, r.remote), append(process, r.process), append(container, r.container)
			port, conns, trunc = append(port, int32(r.port)), append(conns, int32(r.conns)), append(trunc, r.truncated)
			bin, bout, pin, pout = append(bin, r.bytesIn), append(bout, r.bytesOut), append(pin, r.pktIn), append(pout, r.pktOut)
			geos, orgs, asns = append(geos, r.geo), append(orgs, r.asOrg), append(asns, r.asn)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO `+tbl.name+`(environment_id,at,direction,proto,remote,port,process,container,ip_truncated,bytes_in,bytes_out,packets_in,packets_out,connections,geo,asn,as_org)
 SELECT $1::uuid,u.at,u.dir,u.proto,u.remote::inet,u.port,u.process,u.container,u.trunc,u.bin,u.bout,u.pin,u.pout,u.conns,u.geo,NULLIF(u.asn,0),u.org
 FROM unnest($2::timestamptz[],$3::text[],$4::text[],$5::text[],$6::int[],$7::text[],$8::text[],$9::boolean[],$10::bigint[],$11::bigint[],$12::bigint[],$13::bigint[],$14::int[],$15::text[],$16::bigint[],$17::text[])
 AS u(at,dir,proto,remote,port,process,container,trunc,bin,bout,pin,pout,conns,geo,asn,org)
 ON CONFLICT(environment_id,at,direction,proto,remote,port,process,container) DO UPDATE SET bytes_in=`+tbl.name+`.bytes_in+EXCLUDED.bytes_in,
 bytes_out=`+tbl.name+`.bytes_out+EXCLUDED.bytes_out,packets_in=`+tbl.name+`.packets_in+EXCLUDED.packets_in,packets_out=`+tbl.name+`.packets_out+EXCLUDED.packets_out,
 connections=`+tbl.name+`.connections+EXCLUDED.connections`,
			t.ID, at, dir, proto, remote, port, process, container, trunc, bin, bout, pin, pout, conns, geos, asns, orgs); err != nil {
			return err
		}
	}
	// Names from DNS answers.
	var nAddr, nName []string
	seenName := map[string]bool{}
	for _, n := range res.Names {
		a, err := netip.ParseAddr(n.Address)
		name := cleanName(n.Name)
		if err != nil || name == "" || len(nAddr) >= agentprotocol.MaxTrafficNames {
			continue
		}
		k := a.Unmap().String() + " " + name
		if seenName[k] {
			continue
		}
		seenName[k] = true
		nAddr, nName = append(nAddr, a.Unmap().String()), append(nName, name)
	}
	if len(nAddr) > 0 {
		if _, err = tx.Exec(ctx, `INSERT INTO sec_dns_names(environment_id,address,name,first_seen,last_seen)
 SELECT $1::uuid,u.a::inet,u.n,$4,$4 FROM unnest($2::text[],$3::text[]) AS u(a,n)
 ON CONFLICT(environment_id,address,name) DO UPDATE SET last_seen=EXCLUDED.last_seen`, t.ID, nAddr, nName, now); err != nil {
			return err
		}
	}
	// Destinations: a network first seen after the learning period is new.
	if len(dests) > 0 {
		var nets, protos []string
		var ports []int32
		keys := make([]string, 0, len(dests))
		for k := range dests {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			d := dests[k]
			nets, ports, protos = append(nets, d.network), append(ports, int32(d.port)), append(protos, d.proto)
		}
		rows, err := tx.Query(ctx, `INSERT INTO fw_flow_destinations(environment_id,network,port,proto,first_seen,last_seen)
 SELECT $1::uuid,u.n::cidr,u.p,u.pr,$5,$5 FROM unnest($2::text[],$3::int[],$4::text[]) AS u(n,p,pr)
 ON CONFLICT(environment_id,network,port,proto) DO UPDATE SET last_seen=EXCLUDED.last_seen
 RETURNING network::text,port,proto,(xmax=0)`, t.ID, nets, ports, protos, now)
		if err != nil {
			return err
		}
		var fresh []dest
		for rows.Next() {
			var n, pr string
			var p int
			var inserted bool
			if rows.Scan(&n, &p, &pr, &inserted) == nil && inserted {
				if d, ok := dests[n+"|"+strconv.Itoa(p)+"|"+pr]; ok {
					fresh = append(fresh, d)
				}
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		if !res.Baseline && since != nil && now.Sub(*since) >= learning && len(fresh) > 0 {
			sort.Slice(fresh, func(i, j int) bool { return fresh[i].network < fresh[j].network })
			weight := 1
			if len(fresh) > maxNewDestinations {
				weight = (len(fresh) + maxNewDestinations - 1) / maxNewDestinations
				fresh = fresh[:maxNewDestinations]
			}
			events := make([]Event, 0, len(fresh))
			for _, d := range fresh {
				events = append(events, Event{At: now, Action: "new_destination", DstIP: d.remote, Port: d.port, Proto: d.proto, Rule: d.owner, EnvironmentID: t.ID,
					Geo: d.geo, ASN: d.asn, ASOrg: d.asOrg, Weight: weight, Ref: "nd:" + t.ID + ":" + d.network + ":" + strconv.Itoa(d.port) + ":" + d.proto})
			}
			if _, err = m.write(ctx, tx, s, "netflow", events); err != nil {
				return err
			}
			if err = live.Publish(ctx, tx, "/firewall"); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// cleanName keeps a host name made of letters, digits, hyphens,
// underscores and dots, lowercased.
func cleanName(s string) string {
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
	if s == "" || len(s) > 253 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return s
}

// truncateTraffic stores flow addresses older than FullIPDays as their
// network, merging records that then fall together, and forgets DNS names
// not seen for as long.
func (m *Module) truncateTraffic(ctx context.Context, s Settings) (int64, error) {
	cut := m.now().Add(-time.Duration(s.FullIPDays) * 24 * time.Hour)
	var total int64
	for _, tbl := range []string{"sec_flows", "sec_flows_hourly"} {
		tag, err := m.DB.Exec(ctx, `WITH old AS (DELETE FROM `+tbl+` WHERE NOT ip_truncated AND at < $1 RETURNING *)
 INSERT INTO `+tbl+`(environment_id,at,direction,proto,remote,port,process,container,ip_truncated,bytes_in,bytes_out,packets_in,packets_out,connections,geo,asn,as_org)
 SELECT environment_id,at,direction,proto,network(set_masklen(remote, CASE WHEN family(remote)=4 THEN 24 ELSE 48 END))::inet,port,process,container,true,
 sum(bytes_in),sum(bytes_out),sum(packets_in),sum(packets_out),sum(connections),max(geo),max(asn),max(as_org)
 FROM old GROUP BY 1,2,3,4,5,6,7,8
 ON CONFLICT(environment_id,at,direction,proto,remote,port,process,container) DO UPDATE SET bytes_in=`+tbl+`.bytes_in+EXCLUDED.bytes_in,
 bytes_out=`+tbl+`.bytes_out+EXCLUDED.bytes_out,packets_in=`+tbl+`.packets_in+EXCLUDED.packets_in,packets_out=`+tbl+`.packets_out+EXCLUDED.packets_out,
 connections=`+tbl+`.connections+EXCLUDED.connections`, cut)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
	}
	_, err := m.DB.Exec(ctx, `DELETE FROM sec_dns_names WHERE last_seen < $1`, cut)
	return total, err
}

// pruneTraffic removes flow records per minute older than CountDays and
// per hour older than EventDays, and destinations not seen for EventDays.
func (m *Module) pruneTraffic(ctx context.Context, s Settings) error {
	now := m.now()
	if _, err := m.DB.Exec(ctx, `DELETE FROM sec_flows WHERE at < $1`, now.Add(-time.Duration(s.CountDays)*24*time.Hour)); err != nil {
		return err
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM sec_flows_hourly WHERE at < $1`, now.Add(-time.Duration(s.EventDays)*24*time.Hour)); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `DELETE FROM fw_flow_destinations WHERE last_seen < $1`, now.Add(-time.Duration(s.EventDays)*24*time.Hour))
	return err
}

// TrafficHost is one Server on the Traffic tab.
type TrafficHost struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	// State is off (traffic is not collected), unknown, ok, unavailable or
	// error.
	State      string `json:"state"`
	Message    string `json:"message"`
	Conntrack  string `json:"conntrack"`
	Accounting bool   `json:"accounting"`
	Sockets    bool   `json:"sockets"`
	DNS        string `json:"dns"`
	// Connections is how many connections the last sample saw.
	Connections int `json:"connections"`
	// Sampled says the last sample left records or connections out, or
	// stopped at its time budget.
	Sampled     bool       `json:"sampled"`
	TookMillis  int        `json:"tookMillis"`
	CPUMillis   int        `json:"cpuMillis"`
	MemoryBytes int64      `json:"memoryBytes"`
	Since       *time.Time `json:"since"`
	CheckedAt   *time.Time `json:"checkedAt"`
	StaleReason string     `json:"staleReason"`
	Collect     Collect    `json:"collect"`
	MayCollect  bool       `json:"mayCollect"`
	Totals      FlowCount  `json:"totals"`
}

// FlowCount is traffic in both directions.
type FlowCount struct {
	BytesIn     int64 `json:"bytesIn"`
	BytesOut    int64 `json:"bytesOut"`
	PacketsIn   int64 `json:"packetsIn"`
	PacketsOut  int64 `json:"packetsOut"`
	Connections int64 `json:"connections"`
}

// FlowPoint is a minute or an hour of traffic.
type FlowPoint struct {
	At time.Time `json:"at"`
	FlowCount
}

// TrafficRemote is an address (a network once truncated) with its traffic.
type TrafficRemote struct {
	Address   string   `json:"address"`
	Truncated bool     `json:"truncated"`
	Names     []string `json:"names"`
	Geo       string   `json:"geo,omitempty"`
	ASN       int64    `json:"asn,omitempty"`
	ASOrg     string   `json:"asOrg,omitempty"`
	Ports     []int    `json:"ports"`
	Servers   int      `json:"servers"`
	FlowCount
}

// TrafficKey is a port, process, container, country or network with its
// traffic.
type TrafficKey struct {
	Key       string `json:"key"`
	Server    string `json:"server,omitempty"`
	Proto     string `json:"proto,omitempty"`
	Direction string `json:"direction,omitempty"`
	Remotes   int64  `json:"remotes"`
	FlowCount
}

// TrafficView is the Traffic tab.
type TrafficView struct {
	Servers []TrafficHost `json:"servers"`
	Hours   int           `json:"hours"`
	Start   time.Time     `json:"start"`
	End     time.Time     `json:"end"`
	// Step is the series' step: minute or hour.
	Step       string          `json:"step"`
	Totals     FlowCount       `json:"totals"`
	Remotes    int64           `json:"remotes"`
	Series     []FlowPoint     `json:"series"`
	Talkers    []TrafficRemote `json:"talkers"`
	Ports      []TrafficKey    `json:"ports"`
	Processes  []TrafficKey    `json:"processes"`
	Containers []TrafficKey    `json:"containers"`
	Countries  []TrafficKey    `json:"countries"`
	Networks   []TrafficKey    `json:"networks"`
	// NewDestinations are new_destination events in the window.
	NewDestinations []Event `json:"newDestinations"`
	// Sampled says a sample in the window left something out.
	Sampled     bool      `json:"sampled"`
	Live        LiveInfo  `json:"live"`
	GeoIP       bool      `json:"geoip"`
	GeneratedAt time.Time `json:"generatedAt"`
}

// trafficStale explains a sample older than LiveMax.
func trafficStale(h TrafficHost, s Settings, now time.Time) string {
	switch {
	case !h.Collect.Traffic && !h.Collect.IDSFlows:
		return "Traffic is not collected on this Server"
	case h.CheckedAt == nil:
		return "Not sampled yet"
	case now.Sub(*h.CheckedAt) <= LiveMax:
		return ""
	case h.State != agentprotocol.TrafficOK && h.Message != "":
		return h.Message
	case !s.SourceOn("netflow"):
		return "Traffic is turned off in the firewall settings"
	case !s.Live:
		return "Live reads are turned off in the firewall settings; sampled every " + strconv.Itoa(h.Collect.TrafficSeconds) + " seconds"
	}
	return "Sampled every " + strconv.Itoa(h.Collect.TrafficSeconds) + " seconds"
}

// trafficWindow reads hours (1, 24 or 168) and end (an RFC 3339 time, at
// most now) from a request.
func trafficWindow(r *http.Request, now time.Time) (hours int, start, end time.Time) {
	hours, _ = strconv.Atoi(r.URL.Query().Get("hours"))
	if hours != 24 && hours != 168 {
		hours = 1
	}
	end = now
	if e, err := time.Parse(time.RFC3339, r.URL.Query().Get("end")); err == nil && e.Before(now) && e.After(now.Add(-31*24*time.Hour)) {
		end = e.UTC()
	}
	return hours, end.Add(-time.Duration(hours) * time.Hour), end
}

// flowTable is the table a window reads: minutes for an hour, hours for
// longer.
func flowTable(hours int) (string, string, time.Duration) {
	if hours > 1 {
		return "sec_flows_hourly", "hour", time.Hour
	}
	return "sec_flows", "minute", time.Minute
}

const flowSums = `COALESCE(sum(bytes_in),0),COALESCE(sum(bytes_out),0),COALESCE(sum(packets_in),0),COALESCE(sum(packets_out),0),COALESCE(sum(connections),0)`

func scanFlowCount(scan func(...any) error, extra ...any) (FlowCount, error) {
	var c FlowCount
	err := scan(append(extra, &c.BytesIn, &c.BytesOut, &c.PacketsIn, &c.PacketsOut, &c.Connections)...)
	return c, err
}

// remoteText shows a truncated remote as its network and a whole one as an
// address.
const remoteText = `CASE WHEN ip_truncated THEN remote::text ELSE host(remote) END`

// trafficServers lists the Servers a person may read with their sampler
// state, optionally one of them.
func (m *Module) trafficServers(ctx context.Context, u platform.User, s Settings, only string, now time.Time) ([]TrafficHost, error) {
	visible := m.visibleTo(ctx, u)
	may := m.mayCollect(ctx, u)
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,COALESCE(h.state,'unknown'),COALESCE(h.message,''),COALESCE(h.conntrack,''),COALESCE(h.accounting,false),COALESCE(h.sockets,false),
 COALESCE(h.dns,''),COALESCE(h.connections,0),COALESCE(h.dropped>0 OR h.untracked>0 OR h.truncated,false),COALESCE(h.took_ms,0),COALESCE(h.cpu_ms,0),COALESCE(h.memory_bytes,0),h.since,h.checked_at
 FROM (`+eligible+`) t(id,name,agent) LEFT JOIN fw_traffic_hosts h ON h.environment_id::text=t.id ORDER BY t.name`)
	if err != nil {
		return nil, err
	}
	out := []TrafficHost{}
	for rows.Next() {
		var h TrafficHost
		if rows.Scan(&h.EnvironmentID, &h.Name, &h.State, &h.Message, &h.Conntrack, &h.Accounting, &h.Sockets, &h.DNS, &h.Connections, &h.Sampled, &h.TookMillis, &h.CPUMillis,
			&h.MemoryBytes, &h.Since, &h.CheckedAt) != nil || !visible(h.EnvironmentID) || (only != "" && h.EnvironmentID != only) {
			continue
		}
		h.MayCollect = may
		out = append(out, h)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Collect, _ = m.readCollect(ctx, m.DB, out[i].EnvironmentID)
		if !out[i].Collect.Traffic && !out[i].Collect.IDSFlows {
			out[i].State = "off"
		}
		out[i].StaleReason = trafficStale(out[i], s, now)
	}
	return out, nil
}

func (m *Module) trafficView(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall settings")
		return
	}
	now := m.now().UTC()
	hours, start, end := trafficWindow(r, now)
	only := r.URL.Query().Get("server")
	dir := r.URL.Query().Get("direction")
	if dir != "" && !flowDirections[dir] {
		platform.Error(w, 400, "direction is out, in, local or forward")
		return
	}
	servers, err := m.trafficServers(ctx, u, s, only, now)
	if err != nil {
		platform.Error(w, 500, "Could not read the traffic")
		return
	}
	table, step, d := flowTable(hours)
	v := TrafficView{Servers: servers, Hours: hours, Start: start, End: end, Step: step, Series: []FlowPoint{}, Talkers: []TrafficRemote{}, Ports: []TrafficKey{},
		Processes: []TrafficKey{}, Containers: []TrafficKey{}, Countries: []TrafficKey{}, Networks: []TrafficKey{}, NewDestinations: []Event{}, GeneratedAt: now,
		GeoIP: s.GeoIP, Live: LiveInfo{On: s.Live, MaxAgeSeconds: int(LiveMax / time.Second), BackgroundSeconds: s.BackgroundSeconds}}
	envs := []string{}
	for _, h := range servers {
		envs = append(envs, h.EnvironmentID)
	}
	if r.URL.Query().Get("live") == "1" && s.Live && m.Traffic != nil && end.Equal(now) {
		// While someone watches, a Server is sampled every 5 seconds (the
		// agent refuses more often than every 4).
		max := liveMax(r)
		if max < LiveMax {
			max = LiveMax
		}
		for _, h := range servers {
			if !h.Collect.Traffic || (h.State != agentprotocol.TrafficOK && h.State != "unknown") || (h.CheckedAt != nil && now.Sub(*h.CheckedAt) < max) {
				continue
			}
			if t, err := m.targetOf(ctx, h.EnvironmentID); err == nil {
				go func(t target) {
					c, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
					defer cancel()
					_ = m.readTraffic(c, t)
				}(t)
			}
		}
	}
	for i := range v.Servers {
		v.Sampled = v.Sampled || v.Servers[i].Sampled
	}
	if err = m.trafficSums(ctx, &v, table, d, envs, dir); err != nil {
		platform.Error(w, 500, "Could not read the traffic")
		return
	}
	m.addNames(ctx, envs, v.Talkers)
	// New destinations always belong to a Server, so only readable ones count.
	if evs, err := m.queryEvents(ctx, eventFilter{Envs: envs, Sources: []string{"netflow"}, Action: "new_destination", Limit: 50, From: &start, Until: &end}); err == nil {
		v.NewDestinations = evs
	}
	platform.JSON(w, 200, v)
}

// trafficSums fills the view from the records of its window, limited to
// the Servers in envs. A week of a fleet is hundreds of thousands of
// records, so they are read once: added up per connection first, and each
// list then from those sums.
func (m *Module) trafficSums(ctx context.Context, v *TrafficView, table string, step time.Duration, envs []string, dir string) error {
	tx, err := m.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The sums stay in memory instead of temporary files.
	if _, err = tx.Exec(ctx, `SET LOCAL work_mem='64MB'`); err != nil {
		return err
	}
	where := ` WHERE environment_id=ANY($1::uuid[]) AND at>=$2 AND at<$3 AND ($4='' OR direction=$4)`
	args := []any{envs, v.Start, v.End, dir}
	by := map[time.Time]FlowCount{}
	rows, err := tx.Query(ctx, `SELECT at,`+flowSums+` FROM `+table+where+` GROUP BY 1`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var at time.Time
		c, err := scanFlowCount(rows.Scan, &at)
		if err != nil {
			rows.Close()
			return err
		}
		by[at.UTC()] = c
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for t := v.Start.Truncate(step).Add(step); !t.After(v.End); t = t.Add(step) {
		v.Series = append(v.Series, FlowPoint{At: t, FlowCount: by[t]})
	}
	const sums = `COALESCE(sum(bytes_in),0)::bigint bytes_in,COALESCE(sum(bytes_out),0)::bigint bytes_out,COALESCE(sum(packets_in),0)::bigint packets_in,COALESCE(sum(packets_out),0)::bigint packets_out,COALESCE(sum(connections),0)::bigint connections`
	// list adds up by key, first per remote so that those are counted
	// without sorting them.
	list := func(kind, group, key, server, proto, direction, extra, filter string, limit int) string {
		return `SELECT '` + kind + `'::text kind,` + key + `::text key,` + server + `::text server,` + proto + `::text proto,` + direction + `::text direction,count(*) remotes,` + sums + `,` + extra + `
 FROM (SELECT ` + group + `remote,max(as_org) as_org,` + sums + ` FROM f WHERE true` + filter + ` GROUP BY ` + group + `remote) x
 GROUP BY ` + strings.TrimSuffix(group, ",") + ` ORDER BY sum(bytes_in)+sum(bytes_out) DESC,sum(connections) DESC LIMIT ` + strconv.Itoa(limit)
	}
	const none = `false truncated,''::text geo,0::bigint asn,''::text as_org,0::bigint servers,NULL::int[] ports`
	parts := []string{
		`SELECT 'total'::text,''::text,''::text,''::text,''::text,(SELECT count(*) FROM (SELECT 1 FROM f GROUP BY remote) d),` + sums + `,` + none + ` FROM f`,
		`SELECT 'server'::text,environment_id::text,''::text,''::text,''::text,0::bigint,` + sums + `,` + none + ` FROM f GROUP BY environment_id`,
		`SELECT 'talker'::text,` + remoteText + `,''::text,''::text,''::text,0::bigint,` + sums + `,ip_truncated,max(geo),COALESCE(max(asn),0),max(as_org),count(DISTINCT environment_id),(array_agg(DISTINCT port ORDER BY port))[1:5]
 FROM f JOIN (SELECT remote,ip_truncated FROM f GROUP BY 1,2 ORDER BY sum(bytes_in)+sum(bytes_out) DESC,sum(connections) DESC,1 LIMIT 25) t USING(remote,ip_truncated) GROUP BY remote,ip_truncated`,
		list("port", "port,proto,direction,", "port", "''", "proto", "direction", none, ` AND port>0`, 15),
		list("process", "process,environment_id,", "process", "environment_id", "''", "''", none, ` AND process<>''`, 15),
		list("container", "container,environment_id,", "container", "environment_id", "''", "''", none, ` AND container<>''`, 15),
		list("country", "geo,", "geo", "''", "''", "''", none, ` AND geo<>''`, 15),
		list("network", "asn,", "x.asn", "''", "''", "''", `false,''::text,x.asn,max(as_org),0::bigint,NULL::int[]`, ` AND asn IS NOT NULL`, 15),
	}
	rows, err = tx.Query(ctx, `WITH f AS MATERIALIZED (SELECT environment_id,direction,proto,remote,ip_truncated,port,process,container,max(geo) geo,max(asn) asn,max(as_org) as_org,`+sums+` FROM `+table+where+`
 GROUP BY environment_id,direction,proto,remote,ip_truncated,port,process,container) (`+strings.Join(parts, `) UNION ALL (`)+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	names := map[string]int{}
	for i, h := range v.Servers {
		names[h.EnvironmentID] = i
	}
	for rows.Next() {
		var kind string
		var k TrafficKey
		var t TrafficRemote
		var ports []int32
		c := FlowCount{}
		if err = rows.Scan(&kind, &k.Key, &k.Server, &k.Proto, &k.Direction, &k.Remotes, &c.BytesIn, &c.BytesOut, &c.PacketsIn, &c.PacketsOut, &c.Connections, &t.Truncated, &t.Geo, &t.ASN, &t.ASOrg, &t.Servers, &ports); err != nil {
			return err
		}
		k.FlowCount, t.FlowCount = c, c
		if at, ok := names[k.Server]; ok {
			k.Server = v.Servers[at].Name
		}
		switch kind {
		case "total":
			v.Totals, v.Remotes = c, k.Remotes
		case "server":
			if at, ok := names[k.Key]; ok {
				v.Servers[at].Totals = c
			}
		case "talker":
			t.Address, t.Names, t.Ports = k.Key, []string{}, []int{}
			for _, p := range ports {
				t.Ports = append(t.Ports, int(p))
			}
			v.Talkers = append(v.Talkers, t)
		case "port":
			v.Ports = append(v.Ports, k)
		case "process":
			v.Processes = append(v.Processes, k)
		case "container":
			v.Containers = append(v.Containers, k)
		case "country":
			v.Countries = append(v.Countries, k)
		case "network":
			k.Key = strings.TrimSpace("AS" + k.Key + " " + t.ASOrg)
			v.Networks = append(v.Networks, k)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	largest := func(a, b FlowCount) int {
		return cmp.Or(cmp.Compare(b.BytesIn+b.BytesOut, a.BytesIn+a.BytesOut), cmp.Compare(b.Connections, a.Connections))
	}
	slices.SortFunc(v.Talkers, func(a, b TrafficRemote) int {
		return cmp.Or(largest(a.FlowCount, b.FlowCount), cmp.Compare(a.Address, b.Address))
	})
	for _, l := range [][]TrafficKey{v.Ports, v.Processes, v.Containers, v.Countries, v.Networks} {
		slices.SortStableFunc(l, func(a, b TrafficKey) int { return cmp.Or(largest(a.FlowCount, b.FlowCount), cmp.Compare(a.Key, b.Key)) })
	}
	return nil
}

// addNames adds the names DNS answers gave for each address, most recent
// first, at most three.
func (m *Module) addNames(ctx context.Context, envs []string, list []TrafficRemote) {
	var addrs []string
	for _, t := range list {
		if !t.Truncated {
			addrs = append(addrs, t.Address)
		}
	}
	if len(addrs) == 0 {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT host(address),name FROM sec_dns_names WHERE environment_id::text=ANY($1) AND host(address)=ANY($2)
 GROUP BY 1,2 ORDER BY max(last_seen) DESC`, envs, addrs)
	if err != nil {
		return
	}
	defer rows.Close()
	names := map[string][]string{}
	for rows.Next() {
		var a, n string
		if rows.Scan(&a, &n) == nil && len(names[a]) < 3 {
			names[a] = append(names[a], n)
		}
	}
	for i := range list {
		if n := names[list[i].Address]; n != nil {
			list[i].Names = n
		}
	}
}

// TrafficFlowRecord is one kind of connection over a window.
type TrafficFlowRecord struct {
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	Direction     string    `json:"direction"`
	Proto         string    `json:"proto"`
	Remote        string    `json:"remote"`
	Truncated     bool      `json:"truncated"`
	Names         []string  `json:"names"`
	Port          int       `json:"port,omitempty"`
	Process       string    `json:"process,omitempty"`
	Container     string    `json:"container,omitempty"`
	Geo           string    `json:"geo,omitempty"`
	ASN           int64     `json:"asn,omitempty"`
	ASOrg         string    `json:"asOrg,omitempty"`
	First         time.Time `json:"first"`
	Last          time.Time `json:"last"`
	FlowCount
}

// trafficFlows lists flow records over a window, largest first, narrowed
// by Server, direction, address or range (q), port, process and container.
func (m *Module) trafficFlows(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	q := r.URL.Query()
	now := m.now().UTC()
	hours, start, end := trafficWindow(r, now)
	dir := q.Get("direction")
	if dir != "" && !flowDirections[dir] {
		platform.Error(w, 400, "direction is out, in, local or forward")
		return
	}
	var prefix *string
	if s := strings.TrimSpace(q.Get("q")); s != "" {
		p, err := parseQuery(s)
		if err != nil {
			platform.Error(w, 400, "Search for an address or a range")
			return
		}
		ps := p.String()
		prefix = &ps
	}
	port, _ := strconv.Atoi(q.Get("port"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	envs, err := m.visibleEnvs(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read the traffic")
		return
	}
	if env := q.Get("server"); env != "" {
		ok := false
		for _, e := range envs {
			ok = ok || e == env
		}
		if !ok {
			platform.Error(w, 403, "You do not have permission for this operation")
			return
		}
		envs = []string{env}
	}
	table, _, _ := flowTable(hours)
	rows, err := m.DB.Query(ctx, `SELECT f.environment_id::text,e.name,f.direction,f.proto,`+remoteText+`,bool_or(f.ip_truncated),f.port,f.process,f.container,max(f.geo),COALESCE(max(f.asn),0),max(f.as_org),
 min(f.at),max(f.at),`+flowSums+` FROM `+table+` f JOIN environments e ON e.id=f.environment_id
 WHERE f.environment_id=ANY($1::uuid[]) AND f.at>=$2 AND f.at<$3 AND ($4='' OR f.direction=$4) AND ($5::cidr IS NULL OR f.remote <<= $5::cidr OR f.remote >>= $5::cidr)
 AND ($6=0 OR f.port=$6) AND ($7='' OR f.process=$7) AND ($8='' OR f.container=$8)
 GROUP BY 1,2,3,4,5,7,8,9 ORDER BY sum(f.bytes_in+f.bytes_out) DESC,sum(f.connections) DESC,5 LIMIT $9`,
		envs, start, end, dir, prefix, port, q.Get("process"), q.Get("container"), limit)
	if err != nil {
		platform.Error(w, 500, "Could not read the traffic")
		return
	}
	out := []TrafficFlowRecord{}
	for rows.Next() {
		var f TrafficFlowRecord
		c, err := scanFlowCount(rows.Scan, &f.EnvironmentID, &f.Server, &f.Direction, &f.Proto, &f.Remote, &f.Truncated, &f.Port, &f.Process, &f.Container, &f.Geo, &f.ASN, &f.ASOrg, &f.First, &f.Last)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read the traffic")
			return
		}
		f.FlowCount, f.Names = c, []string{}
		out = append(out, f)
	}
	rows.Close()
	remotes := make([]TrafficRemote, len(out))
	for i, f := range out {
		remotes[i] = TrafficRemote{Address: f.Remote, Truncated: f.Truncated, Names: []string{}}
	}
	m.addNames(ctx, envs, remotes)
	for i := range out {
		out[i].Names = remotes[i].Names
	}
	platform.JSON(w, 200, out)
}

// TrafficSamples are the traffic metrics on Core's /metrics
// (docs/METRICS.md). Their prefix is wmi_netflow_, as wmi_flow_ is
// Automation's Flows.
func (m *Module) TrafficSamples(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var out []metrics.Sample
	rows, err := m.DB.Query(ctx, `SELECT e.name,COALESCE(sum(bytes_in),0),COALESCE(sum(bytes_out),0),COALESCE(sum(connections),0),count(DISTINCT f.remote)
 FROM sec_flows f JOIN environments e ON e.id=f.environment_id WHERE f.at>=$1 GROUP BY 1 ORDER BY 1 LIMIT 2000`, m.now().Add(-5*time.Minute).Truncate(time.Minute))
	if err == nil {
		for rows.Next() {
			var server string
			var in, outb, conns, remotes int64
			if rows.Scan(&server, &in, &outb, &conns, &remotes) != nil {
				continue
			}
			out = append(out,
				metrics.Sample{Name: "wmi_netflow_bytes_5m", Help: "Bytes a Server received (in) and sent (out) over sampled connections in the last 5 minutes.", Labels: []string{"server", server, "direction", "in"}, Value: float64(in)},
				metrics.Sample{Name: "wmi_netflow_bytes_5m", Help: "Bytes a Server received (in) and sent (out) over sampled connections in the last 5 minutes.", Labels: []string{"server", server, "direction", "out"}, Value: float64(outb)},
				metrics.Sample{Name: "wmi_netflow_connections_5m", Help: "New connections a Server's traffic sampler saw in the last 5 minutes.", Labels: []string{"server", server}, Value: float64(conns)},
				metrics.Sample{Name: "wmi_netflow_remotes_5m", Help: "Distinct remote addresses a Server exchanged traffic with in the last 5 minutes.", Labels: []string{"server", server}, Value: float64(remotes)})
		}
		rows.Close()
	}
	rows, err = m.DB.Query(ctx, `SELECT e.name,h.took_ms,h.cpu_ms,h.memory_bytes,
 (SELECT count(*) FROM fw_flow_destinations d WHERE d.environment_id=h.environment_id AND d.first_seen>=$1 AND h.since<=d.first_seen-interval '24 hours')
 FROM fw_traffic_hosts h JOIN environments e ON e.id=h.environment_id WHERE h.state='ok' ORDER BY 1 LIMIT 2000`, m.now().Add(-24*time.Hour))
	if err == nil {
		for rows.Next() {
			var server string
			var took, cpu, mem, fresh int64
			if rows.Scan(&server, &took, &cpu, &mem, &fresh) != nil {
				continue
			}
			out = append(out,
				metrics.Sample{Name: "wmi_netflow_sample_ms", Help: "Wall time of a Server's last traffic sample in milliseconds.", Labels: []string{"server", server}, Value: float64(took)},
				metrics.Sample{Name: "wmi_netflow_sample_cpu_ms", Help: "Agent CPU time of a Server's last traffic sample in milliseconds.", Labels: []string{"server", server}, Value: float64(cpu)},
				metrics.Sample{Name: "wmi_netflow_sampler_memory_bytes", Help: "Estimated memory a Server's traffic sampler keeps between samples.", Labels: []string{"server", server}, Value: float64(mem)},
				metrics.Sample{Name: "wmi_netflow_new_destinations_24h", Help: "Networks a Server talked to for the first time in the last 24 hours, after its first day of sampling.", Labels: []string{"server", server}, Value: float64(fresh)})
		}
		rows.Close()
	}
	return out
}
