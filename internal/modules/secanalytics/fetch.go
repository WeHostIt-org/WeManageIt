package secanalytics

import (
	"context"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// LogLine is one of Observe's log lines.
type LogLine struct {
	At       time.Time
	Env      string
	Labels   map[string]string
	Severity string
	Body     string
	// Key is unique per line (its time and store ID).
	Key string
}

// LogReader reads Observe's log lines of [from, to], oldest first, at most
// limit, on the Servers envs (and lines of no Server when all is set). It
// says whether more lines were left.
type LogReader func(ctx context.Context, envs []string, all bool, from, to time.Time, limit int) ([]LogLine, bool, error)

// read is one read of a source.
type read struct {
	scope
	// From and To bound the records' time when set.
	From, To time.Time
	// AfterID reads id sources (events, audit) after an ID.
	AfterID int64
	Push    []pushdown
	Limit   int
	// Hourly reads hourly traffic instead of per-minute traffic.
	Hourly bool
}

// fetched is what a read returned.
type fetched struct {
	recs []*Record
	// maxID is the highest ID read (id sources).
	maxID int64
	// more says the limit was reached.
	more bool
	// last is the latest record time read (time sources).
	last time.Time
}

// pushSQL turns pre-filters into bound conditions on fixed columns.
func pushSQL(alias string, push []pushdown, args *[]any) string {
	var b strings.Builder
	for _, p := range push {
		*args = append(*args, p.Values)
		fmt.Fprintf(&b, " AND lower(%s.%s) = ANY($%d)", alias, p.Column, len(*args))
	}
	return b.String()
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func (m *Module) fetch(ctx context.Context, source string, q read) (fetched, error) {
	if q.Limit <= 0 {
		q.Limit = 50000
	}
	switch source {
	case "events":
		return m.fetchEvents(ctx, q)
	case "audit":
		return m.fetchAudit(ctx, q)
	case "flows":
		return m.fetchFlows(ctx, q)
	case "logs":
		return m.fetchLogs(ctx, q)
	case "fim":
		return m.fetchFIM(ctx, q)
	}
	return fetched{}, fmt.Errorf("Unknown source %q", source)
}

func addrValue(s string, truncated bool) any {
	if s == "" {
		return nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return nil
	}
	if truncated {
		if p, err := a.Prefix(map[bool]int{true: 24, false: 48}[a.Is4()]); err == nil {
			return p
		}
	}
	return a
}

func set(f map[string]any, k string, v any) {
	switch x := v.(type) {
	case nil:
		return
	case string:
		if x == "" {
			return
		}
	}
	f[k] = v
}

func (m *Module) fetchEvents(ctx context.Context, q read) (fetched, error) {
	args := []any{q.Envs, q.All, nullTime(q.From), nullTime(q.To), q.AfterID}
	where := pushSQL("s", q.Push, &args)
	args = append(args, q.Limit+1)
	order := "s.id"
	if q.AfterID == 0 {
		order = "s.at, s.id"
	}
	rows, err := m.DB.Query(ctx, `SELECT s.id,s.at,s.source,s.action,COALESCE(host(s.src_ip),''),COALESCE(host(s.dst_ip),''),s.ip_truncated,COALESCE(s.port,0),s.proto,s.rule,
 COALESCE(s.environment_id::text,''),COALESCE(e.name,''),s.geo,COALESCE(s.asn,0),s.as_org,s.weight,s.host,s.method,s.path,COALESCE(s.status,0),s.user_agent
 FROM sec_events s LEFT JOIN environments e ON e.id=s.environment_id
 WHERE (s.environment_id::text = ANY($1) OR ($2 AND s.environment_id IS NULL))
 AND ($3::timestamptz IS NULL OR s.at >= $3) AND ($4::timestamptz IS NULL OR s.at < $4) AND ($5=0 OR s.id > $5)`+where+`
 ORDER BY `+order+` LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return fetched{}, err
	}
	defer rows.Close()
	var out fetched
	for rows.Next() {
		var id, asn int64
		var at time.Time
		var source, action, src, dst, proto, rule, env, server, geo, asOrg, host, method, path, ua string
		var truncated bool
		var port, weight, status int
		if err := rows.Scan(&id, &at, &source, &action, &src, &dst, &truncated, &port, &proto, &rule, &env, &server, &geo, &asn, &asOrg, &weight, &host, &method, &path, &status, &ua); err != nil {
			return out, err
		}
		if len(out.recs) == q.Limit {
			out.more = true
			break
		}
		f := map[string]any{"source": source, "action": action, "proto": proto, "rule": rule, "environment": env, "server": server, "geo": geo,
			"asOrg": asOrg, "host": host, "method": method, "path": path, "userAgent": ua}
		set(f, "srcIp", addrValue(src, truncated))
		set(f, "dstIp", addrValue(dst, truncated))
		if port > 0 {
			f["port"] = int64(port)
		}
		if asn > 0 {
			f["asn"] = asn
		}
		if status > 0 {
			f["status"] = int64(status)
		}
		out.recs = append(out.recs, &Record{Key: "e" + strconv.FormatInt(id, 10), At: at, Env: env, Server: server, Weight: weight, F: f})
		if id > out.maxID {
			out.maxID = id
		}
		if at.After(out.last) {
			out.last = at
		}
	}
	return out, rows.Err()
}

// fetchAudit reads the audit trail. It belongs to no Server, so only
// administrators' scopes read it.
func (m *Module) fetchAudit(ctx context.Context, q read) (fetched, error) {
	if !q.All {
		return fetched{}, nil
	}
	args := []any{nullTime(q.From), nullTime(q.To), q.AfterID}
	where := pushSQL("a", q.Push, &args)
	args = append(args, q.Limit+1)
	order := "a.id"
	if q.AfterID == 0 {
		order = "a.created_at, a.id"
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id,a.created_at,a.actor,a.actor_id,a.action,a.resource,a.outcome,a.category,a.address,COALESCE(u.role,'')
 FROM audit a LEFT JOIN users u ON u.id::text=a.actor_id
 WHERE ($1::timestamptz IS NULL OR a.created_at >= $1) AND ($2::timestamptz IS NULL OR a.created_at < $2) AND ($3=0 OR a.id > $3)`+where+`
 ORDER BY `+order+` LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return fetched{}, err
	}
	defer rows.Close()
	var out fetched
	_, fullIPDays := m.retention(ctx)
	cutoff := m.now().Add(-time.Duration(fullIPDays) * 24 * time.Hour)
	for rows.Next() {
		var id int64
		var at time.Time
		var actor, actorID, action, resource, outcome, category, address, role string
		if err := rows.Scan(&id, &at, &actor, &actorID, &action, &resource, &outcome, &category, &address, &role); err != nil {
			return out, err
		}
		if len(out.recs) == q.Limit {
			out.more = true
			break
		}
		f := map[string]any{"actor": actor, "actorRole": role, "action": action, "resource": resource, "outcome": outcome, "category": category}
		if a := addrValue(address, false); a != nil {
			addr := a.(netip.Addr)
			geo, asn, org := m.lookup(addr.String())
			set(f, "geo", geo)
			set(f, "asOrg", org)
			if asn > 0 {
				f["asn"] = asn
			}
			// The audit trail keeps addresses; a detection keeps them only
			// as long as the event store does.
			set(f, "address", addrValue(address, at.Before(cutoff)))
		}
		out.recs = append(out.recs, &Record{Key: "a" + strconv.FormatInt(id, 10), At: at, Weight: 1, F: f})
		if id > out.maxID {
			out.maxID = id
		}
		if at.After(out.last) {
			out.last = at
		}
	}
	return out, rows.Err()
}

func (m *Module) fetchFlows(ctx context.Context, q read) (fetched, error) {
	table := "sec_flows"
	if q.Hourly {
		table = "sec_flows_hourly"
	}
	args := []any{q.Envs, nullTime(q.From), nullTime(q.To)}
	where := pushSQL("f", q.Push, &args)
	args = append(args, q.Limit+1)
	rows, err := m.DB.Query(ctx, `SELECT f.environment_id::text,e.name,f.at,f.direction,f.proto,host(f.remote),f.ip_truncated,f.port,f.process,f.container,f.geo,COALESCE(f.asn,0),f.as_org,
 f.bytes_in,f.bytes_out,f.connections FROM `+table+` f JOIN environments e ON e.id=f.environment_id
 WHERE f.environment_id::text = ANY($1) AND ($2::timestamptz IS NULL OR f.at >= $2) AND ($3::timestamptz IS NULL OR f.at < $3)`+where+`
 ORDER BY f.at LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return fetched{}, err
	}
	defer rows.Close()
	var out fetched
	for rows.Next() {
		var env, server, dir, proto, remote, process, container, geo, asOrg string
		var at time.Time
		var truncated bool
		var port int
		var asn, bin, bout int64
		var conns int
		if err := rows.Scan(&env, &server, &at, &dir, &proto, &remote, &truncated, &port, &process, &container, &geo, &asn, &asOrg, &bin, &bout, &conns); err != nil {
			return out, err
		}
		if len(out.recs) == q.Limit {
			out.more = true
			break
		}
		f := map[string]any{"direction": dir, "proto": proto, "process": process, "container": container, "environment": env, "server": server,
			"geo": geo, "asOrg": asOrg, "bytesIn": bin, "bytesOut": bout, "connections": int64(conns)}
		set(f, "remote", addrValue(remote, truncated))
		if port > 0 {
			f["port"] = int64(port)
		}
		if asn > 0 {
			f["asn"] = asn
		}
		key := strings.Join([]string{"f", env, at.UTC().Format(time.RFC3339), dir, proto, remote, strconv.Itoa(port), process, container}, "|")
		out.recs = append(out.recs, &Record{Key: key, At: at, Env: env, Server: server, Weight: 1, F: f})
		out.last = at
	}
	return out, rows.Err()
}

func (m *Module) fetchLogs(ctx context.Context, q read) (fetched, error) {
	if m.Logs == nil {
		return fetched{}, errNoLogs
	}
	to := q.To
	if to.IsZero() {
		to = m.now()
	}
	lines, more, err := m.Logs(ctx, q.Envs, q.All, q.From, to, q.Limit)
	if err != nil {
		return fetched{}, err
	}
	names := map[string]string{}
	if len(lines) > 0 {
		rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments`)
		if err == nil {
			for rows.Next() {
				var id, n string
				if rows.Scan(&id, &n) == nil {
					names[id] = n
				}
			}
			rows.Close()
		}
	}
	out := fetched{more: more}
	_, fullIPDays := m.retention(ctx)
	cutoff := m.now().Add(-time.Duration(fullIPDays) * 24 * time.Hour)
	for _, l := range lines {
		body, old := l.Body, l.At.Before(cutoff)
		if old {
			body = maskText(body)
		}
		f := map[string]any{"body": body, "severity": l.Severity, "environment": l.Env, "server": names[l.Env]}
		if a := firstAddress(l.Body); a.IsValid() {
			set(f, "bodyIp", addrValue(a.String(), old))
		}
		for k, v := range l.Labels {
			if len(k) <= 64 && v != "" {
				f["label."+k] = v
			}
		}
		out.recs = append(out.recs, &Record{Key: "l" + l.Key, At: l.At, Env: l.Env, Server: names[l.Env], Weight: 1, F: f})
		if l.At.After(out.last) {
			out.last = l.At
		}
	}
	return out, nil
}

// firstAddress is the first IP address in a line, such as the client in
// "Failed password for root from 203.0.113.5 port 22".
func firstAddress(s string) netip.Addr {
	for _, m := range addrInText.FindAllString(s, 4) {
		if a, err := netip.ParseAddr(m); err == nil {
			return a.Unmap()
		}
	}
	return netip.Addr{}
}
