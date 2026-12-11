package firewall

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/idsrules"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// idsRecordRow is a record as stored.
type idsRecordRow struct {
	id, engine, kind, client, server, name, rcode, qtype, ja3, ja3s, ja4, method, agent string
	at                                                                                  time.Time
	port, status                                                                        int32
	truncated                                                                           bool
}

// applyIDSRecords keeps DNS, TLS and HTTP records, the TLS fingerprints
// seen and DNS anomalies. Records with Port -1 come from alerts and only
// add their fingerprints.
// At most room records are kept; kept and over count what was kept and
// what was left out for the cap.
func (m *Module) applyIDSRecords(ctx context.Context, tx pgx.Tx, env string, now, cutoff time.Time, records []agentprotocol.IDSRecord, room int) (kept, over int, err error) {
	type fpKey struct{ kind, fp string }
	type fpSeen struct {
		n    int64
		name string
		at   time.Time
	}
	fps := map[fpKey]*fpSeen{}
	nx := map[string]int{}
	nxAt := map[string]time.Time{}
	type anomaly struct {
		kind, client, name, ref string
		score                   float64
		at                      time.Time
		trunc                   bool
	}
	var anomalies []anomaly
	var rows []idsRecordRow
	for _, r := range records {
		client, server := addrOrNil(r.Client), addrOrNil(r.Server)
		if client == nil || server == nil || r.At.IsZero() || r.At.After(now.Add(time.Minute)) {
			continue
		}
		if r.Kind != agentprotocol.IDSRecordDNS && r.Kind != agentprotocol.IDSRecordTLS && r.Kind != agentprotocol.IDSRecordHTTP {
			continue
		}
		at := r.At.UTC()
		if r.Engine != agentprotocol.IDSSuricata && r.Engine != agentprotocol.IDSZeek {
			r.Engine = agentprotocol.IDSSuricata
		}
		row := idsRecordRow{id: platform.ID(), at: at, engine: r.Engine, kind: r.Kind, name: cleanName(r.Name), rcode: clip(printable(r.RCode, 16), 16),
			qtype: clip(printable(r.QType, 12), 12), ja3: fingerprintOnly(r.JA3, 32), ja3s: fingerprintOnly(r.JA3S, 32), ja4: fingerprintOnly(r.JA4, 64),
			method: clip(printable(r.Method, 16), 16), status: int32(r.Status), agent: printable(r.UserAgent, 200), port: int32(max(min(r.Port, 65535), 0))}
		for _, f := range []fpKey{{"ja3", row.ja3}, {"ja3s", row.ja3s}, {"ja4", row.ja4}} {
			if f.fp == "" {
				continue
			}
			cur := fps[f]
			if cur == nil {
				cur = &fpSeen{}
				fps[f] = cur
			}
			cur.n++
			if row.name != "" {
				cur.name = row.name
			}
			if at.After(cur.at) {
				cur.at = at
			}
		}
		if r.Port == -1 {
			continue
		}
		row.client, row.server = *client, *server
		if at.Before(cutoff) {
			row.client, row.server, row.truncated = *truncate(client), *truncate(server), true
		}
		if r.Kind == agentprotocol.IDSRecordDNS {
			if kind, score := dnsAnomaly(row.name); kind != "" && len(anomalies) < 200 {
				anomalies = append(anomalies, anomaly{kind: kind, client: row.client, name: row.name, score: score, at: at, trunc: row.truncated, ref: kind + ":" + row.client + ":" + row.name})
			}
			if strings.EqualFold(row.rcode, "NXDOMAIN") {
				nx[row.client]++
				if at.After(nxAt[row.client]) {
					nxAt[row.client] = at
				}
			}
		}
		if len(rows) < min(room, agentprotocol.MaxIDSRecords) {
			rows = append(rows, row)
		} else {
			over++
		}
	}
	if len(rows) > 0 {
		var ids, engines, kinds, clients, servers, names, rcodes, qtypes, ja3, ja3s, ja4, methods, agents []string
		var ats []time.Time
		var ports, statuses []int32
		var truncs []bool
		for _, r := range rows {
			ids, ats, engines, kinds, clients, servers = append(ids, r.id), append(ats, r.at), append(engines, r.engine), append(kinds, r.kind), append(clients, r.client), append(servers, r.server)
			ports, names, rcodes, qtypes = append(ports, r.port), append(names, r.name), append(rcodes, r.rcode), append(qtypes, r.qtype)
			ja3, ja3s, ja4 = append(ja3, r.ja3), append(ja3s, r.ja3s), append(ja4, r.ja4)
			methods, statuses, agents, truncs = append(methods, r.method), append(statuses, r.status), append(agents, r.agent), append(truncs, r.truncated)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sec_ids_records(id,environment_id,at,engine,kind,client,server,port,name,rcode,qtype,ja3,ja3s,ja4,method,status,user_agent,ip_truncated)
 SELECT u.id::uuid,$1::uuid,u.at,u.engine,u.kind,u.client::inet,u.server::inet,NULLIF(u.port,0),u.name,u.rcode,u.qtype,u.ja3,u.ja3s,u.ja4,u.method,NULLIF(u.status,0),u.agent,u.trunc
 FROM unnest($2::text[],$3::timestamptz[],$4::text[],$5::text[],$6::text[],$7::text[],$8::int[],$9::text[],$10::text[],$11::text[],$12::text[],$13::text[],$14::text[],$15::text[],$16::int[],$17::text[],$18::boolean[])
 AS u(id,at,engine,kind,client,server,port,name,rcode,qtype,ja3,ja3s,ja4,method,status,agent,trunc)`,
			env, ids, ats, engines, kinds, clients, servers, ports, names, rcodes, qtypes, ja3, ja3s, ja4, methods, statuses, agents, truncs); err != nil {
			return 0, over, err
		}
	}
	for k, f := range fps {
		if _, err := tx.Exec(ctx, `INSERT INTO sec_tls_fingerprints(environment_id,kind,fingerprint,first_seen,last_seen,seen,sample_name) VALUES($1::uuid,$2,$3,$4,$4,$5,$6)
 ON CONFLICT(environment_id,kind,fingerprint) DO UPDATE SET last_seen=GREATEST(sec_tls_fingerprints.last_seen,EXCLUDED.last_seen),seen=sec_tls_fingerprints.seen+EXCLUDED.seen,
 sample_name=CASE WHEN EXCLUDED.sample_name<>'' THEN EXCLUDED.sample_name ELSE sec_tls_fingerprints.sample_name END`, env, k.kind, k.fp, f.at, f.n, f.name); err != nil {
			return 0, over, err
		}
	}
	for client, n := range nx {
		if n >= nxBurst {
			at := nxAt[client]
			anomalies = append(anomalies, anomaly{kind: "nxdomain_burst", client: client, score: float64(n), at: at, ref: "nxdomain_burst:" + client + ":" + at.Truncate(time.Hour).Format(time.RFC3339)})
		}
	}
	for _, a := range anomalies {
		count := 1
		if a.kind == "nxdomain_burst" {
			count = int(a.score)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sec_dns_anomalies(id,environment_id,at,kind,client,name,score,seen,ref,ip_truncated) VALUES($1::uuid,$2::uuid,$3,$4,$5::inet,$6,$7,$8,$9,$10)
 ON CONFLICT(environment_id,ref) DO UPDATE SET at=GREATEST(sec_dns_anomalies.at,EXCLUDED.at),seen=sec_dns_anomalies.seen+EXCLUDED.seen,
 score=CASE WHEN EXCLUDED.kind='nxdomain_burst' THEN sec_dns_anomalies.score+EXCLUDED.score ELSE EXCLUDED.score END`,
			platform.ID(), env, a.at, a.kind, a.client, a.name, a.score, count, clip(a.ref, 400), a.trunc); err != nil {
			return 0, over, err
		}
	}
	return len(rows), over, nil
}

// cleanIDSManaged bounds and checks what an agent says about WeManageIt's
// Suricata rule files before it is kept: a rule set that is not valid, or
// whose digest differs, is taken as files changed outside WeManageIt.
func cleanIDSManaged(st *agentprotocol.IDSManaged) *agentprotocol.IDSManaged {
	if st == nil {
		return nil
	}
	out := &agentprotocol.IDSManaged{Writable: st.Writable, Message: printable(st.Message, 300)}
	switch {
	case st.Digest == idsrules.DigestAbsent || st.Digest == idsrules.DigestForeign:
		out.Digest = st.Digest
	case digestRE.MatchString(st.Digest) && st.Ruleset != nil:
		if rs, err := idsrules.Normalize(*st.Ruleset); err == nil && idsrules.Digest(rs) == st.Digest {
			out.Digest, out.Ruleset = st.Digest, &rs
		} else {
			out.Digest = idsrules.DigestForeign
		}
	case digestRE.MatchString(st.Digest):
		out.Digest = idsrules.DigestForeign
	}
	if st.Pending != nil && uuidLike(st.Pending.ChangeID) {
		out.Pending = &agentprotocol.ManagedPending{ChangeID: st.Pending.ChangeID, Until: st.Pending.Until.UTC()}
	}
	if uuidLike(st.Confirmed) {
		out.Confirmed = st.Confirmed
	}
	if rb := st.LastRollback; rb != nil && (uuidLike(rb.ChangeID) || rb.ChangeID == "") {
		out.LastRollback = &agentprotocol.ManagedRollback{ChangeID: rb.ChangeID, At: rb.At.UTC(), Reason: printable(rb.Reason, 300), OK: rb.OK}
	}
	return out
}

func (m *Module) saveIDSManaged(ctx context.Context, tx pgx.Tx, env string, st *agentprotocol.IDSManaged) error {
	mg := cleanIDSManaged(st)
	if mg == nil {
		return nil
	}
	raw, _ := json.Marshal(mg)
	_, err := tx.Exec(ctx, `UPDATE fw_ids_hosts SET managed=$2 WHERE environment_id::text=$1`, env, raw)
	return err
}

// idsManagedOf is what the agent last said about WeManageIt's rule files,
// and when (nil when the last read failed).
func (m *Module) idsManagedOf(ctx context.Context, env string) (*agentprotocol.IDSManaged, *time.Time) {
	var raw []byte
	var at *time.Time
	if m.DB.QueryRow(ctx, `SELECT managed,CASE WHEN state IN ('ok','not_found') THEN checked_at END FROM fw_ids_hosts WHERE environment_id::text=$1`, env).Scan(&raw, &at) != nil || raw == nil {
		return nil, at
	}
	var st agentprotocol.IDSManaged
	if json.Unmarshal(raw, &st) != nil {
		return nil, at
	}
	return &st, at
}

// raiseIDS opens or refreshes a Server's intrusion detection alert.
func (m *Module) raiseIDS(ctx context.Context, t target, a agentprotocol.IDSAlert, n int) {
	if m.Raise == nil {
		return
	}
	level := "warning"
	if a.Severity == 1 {
		level = "critical"
	}
	_ = m.Raise(ctx, alerts.Event{Key: "firewall-ids:" + t.ID, Type: alerts.FirewallIDS, Level: level, EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
		Title:   "Intrusion detection alert on " + t.Name,
		Message: printable(a.Signature, 200) + " from " + a.SrcIP + " to " + a.DstIP + ". Intrusion detection watches and blocks nothing; see Firewall, Intrusion Detection.",
		Details: map[string]string{"signature": printable(a.Signature, 200), "sid": strconv.FormatInt(a.SID, 10), "alerts": strconv.Itoa(n)}})
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_ids_hosts SET alerting=true WHERE environment_id::text=$1`, t.ID)
}

// resolveIDS resolves the alerts of Servers without an alert for an hour.
func (m *Module) resolveIDS(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `UPDATE fw_ids_hosts SET alerting=false WHERE alerting AND (last_alert_at IS NULL OR last_alert_at < $1) RETURNING environment_id::text`, m.now().Add(-time.Hour))
	if err != nil {
		return
	}
	var envs []string
	for rows.Next() {
		var env string
		if rows.Scan(&env) == nil {
			envs = append(envs, env)
		}
	}
	rows.Close()
	for _, env := range envs {
		if m.Resolve != nil {
			_ = m.Resolve(ctx, "firewall-ids:"+env, "No intrusion detection alert for an hour")
		}
	}
}

// truncateIDS truncates addresses of alerts, records and DNS anomalies
// older than FullIPDays; a packet holds addresses too, so it goes with
// them, and so do what is derived from whole addresses: an alert's
// Community ID and flow ID, and an anomaly's reference.
func (m *Module) truncateIDS(ctx context.Context, s Settings) (int64, error) {
	cut := m.now().Add(-time.Duration(s.FullIPDays) * 24 * time.Hour)
	var total int64
	tag, err := m.DB.Exec(ctx, `DELETE FROM sec_ids_packets WHERE at < $1`, cut)
	if err != nil {
		return 0, err
	}
	total += tag.RowsAffected()
	for _, q := range []string{
		`UPDATE sec_ids_alerts SET src_ip=network(set_masklen(src_ip, CASE WHEN family(src_ip)=4 THEN 24 ELSE 48 END))::inet,
 dst_ip=network(set_masklen(dst_ip, CASE WHEN family(dst_ip)=4 THEN 24 ELSE 48 END))::inet,has_packet=false,community_id='',flow_id=0,ip_truncated=true WHERE NOT ip_truncated AND at < $1`,
		`UPDATE sec_ids_records SET client=network(set_masklen(client, CASE WHEN family(client)=4 THEN 24 ELSE 48 END))::inet,
 server=network(set_masklen(server, CASE WHEN family(server)=4 THEN 24 ELSE 48 END))::inet,ip_truncated=true WHERE NOT ip_truncated AND at < $1`,
		// The reference names the client too: it becomes the row's own.
		`UPDATE sec_dns_anomalies SET client=network(set_masklen(client, CASE WHEN family(client)=4 THEN 24 ELSE 48 END))::inet,ref='truncated:'||id::text,ip_truncated=true WHERE NOT ip_truncated AND at < $1`,
	} {
		tag, err := m.DB.Exec(ctx, q, cut)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
	}
	return total, nil
}

// pruneIDS removes packets older than PacketDays, records older than
// CountDays, and alerts, fingerprints and anomalies older than EventDays.
func (m *Module) pruneIDS(ctx context.Context, s Settings) error {
	now := m.now()
	for _, q := range []struct {
		sql  string
		days int
	}{
		{`DELETE FROM sec_ids_packets WHERE at < $1`, s.PacketDays},
		{`UPDATE sec_ids_alerts SET has_packet=false WHERE has_packet AND at < $1`, s.PacketDays},
		{`DELETE FROM sec_ids_records WHERE at < $1`, s.CountDays},
		{`DELETE FROM sec_ids_alerts WHERE at < $1`, s.EventDays},
		{`DELETE FROM sec_tls_fingerprints WHERE last_seen < $1`, s.EventDays},
		{`DELETE FROM sec_dns_anomalies WHERE at < $1`, s.EventDays},
	} {
		if _, err := m.DB.Exec(ctx, q.sql, now.Add(-time.Duration(q.days)*24*time.Hour)); err != nil {
			return err
		}
	}
	return nil
}
