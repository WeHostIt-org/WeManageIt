package firewall

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Intrusion detection (FW7). Suricata and Zeek run as Core add-ons on the
// Servers chosen for them and write their logs into WeManageIt's own
// directories; each Server's agent reads them from Core's cursors
// (internal/agent/ids.go). Core keeps the alerts (also as security events
// of source ids), the DNS, TLS and HTTP records, the TLS fingerprints seen
// and DNS anomalies, and, when a Server's collection asks, Suricata's flow
// records as its traffic and the packet that raised each alert. Packets
// are kept PacketDays and downloaded as pcap only with the evidence right,
// audited. Addresses are truncated after FullIPDays like everywhere else.
//
// Suricata runs as a passive IDS: it watches a copy of the traffic on the
// interface (af-packet), so it sees traffic to ports Docker publishes
// before Docker forwards it, but not traffic between containers on the same
// bridge, and it blocks nothing. Bans stay with Fail2ban, CrowdSec and
// Cloudflare and their guards.

// schemaIDS is FW7's tables.
const schemaIDS = `
ALTER TABLE fw_collect ADD COLUMN ids boolean NOT NULL DEFAULT true, ADD COLUMN ids_flows boolean NOT NULL DEFAULT false, ADD COLUMN ids_packets boolean NOT NULL DEFAULT false;
CREATE TABLE fw_ids_hosts(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 state text NOT NULL, message text NOT NULL DEFAULT '', engines jsonb NOT NULL DEFAULT '[]', cursors jsonb NOT NULL DEFAULT '{}', managed jsonb,
 lines bigint NOT NULL DEFAULT 0, unparsed bigint NOT NULL DEFAULT 0, dropped bigint NOT NULL DEFAULT 0, took_ms integer NOT NULL DEFAULT 0,
 since timestamptz, checked_at timestamptz, ok_at timestamptz, last_alert_at timestamptz, alerting boolean NOT NULL DEFAULT false);
CREATE TABLE sec_ids_alerts(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, at timestamptz NOT NULL,
 engine text NOT NULL, gid bigint NOT NULL DEFAULT 1, sid bigint NOT NULL, rev bigint NOT NULL DEFAULT 0, signature text NOT NULL DEFAULT '', category text NOT NULL DEFAULT '',
 severity smallint NOT NULL, action text NOT NULL DEFAULT '', src_ip inet, src_port integer, dst_ip inet, dst_port integer, proto text NOT NULL DEFAULT '',
 app_proto text NOT NULL DEFAULT '', flow_id bigint NOT NULL DEFAULT 0, community_id text NOT NULL DEFAULT '', name text NOT NULL DEFAULT '',
 ja3 text NOT NULL DEFAULT '', ja4 text NOT NULL DEFAULT '', ip_truncated boolean NOT NULL DEFAULT false, has_packet boolean NOT NULL DEFAULT false,
 geo text NOT NULL DEFAULT '', asn bigint, as_org text NOT NULL DEFAULT '');
CREATE INDEX sec_ids_alerts_env ON sec_ids_alerts(environment_id, at DESC);
CREATE INDEX sec_ids_alerts_at ON sec_ids_alerts(at);
CREATE INDEX sec_ids_alerts_sid ON sec_ids_alerts(sid, at DESC);
CREATE TABLE sec_ids_packets(
 alert_id uuid PRIMARY KEY REFERENCES sec_ids_alerts(id) ON DELETE CASCADE, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 at timestamptz NOT NULL, link_type integer NOT NULL, length integer NOT NULL, data bytea NOT NULL);
CREATE INDEX sec_ids_packets_at ON sec_ids_packets(at);
CREATE TABLE sec_ids_records(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, at timestamptz NOT NULL,
 engine text NOT NULL, kind text NOT NULL CHECK(kind IN ('dns','tls','http')), client inet, server inet, port integer, name text NOT NULL DEFAULT '',
 rcode text NOT NULL DEFAULT '', qtype text NOT NULL DEFAULT '', ja3 text NOT NULL DEFAULT '', ja3s text NOT NULL DEFAULT '', ja4 text NOT NULL DEFAULT '',
 method text NOT NULL DEFAULT '', status integer, user_agent text NOT NULL DEFAULT '', ip_truncated boolean NOT NULL DEFAULT false);
CREATE INDEX sec_ids_records_env ON sec_ids_records(environment_id, kind, at DESC);
CREATE INDEX sec_ids_records_at ON sec_ids_records(at);
CREATE TABLE sec_tls_fingerprints(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, kind text NOT NULL CHECK(kind IN ('ja3','ja3s','ja4')), fingerprint text NOT NULL,
 first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL, seen bigint NOT NULL DEFAULT 0, sample_name text NOT NULL DEFAULT '',
 PRIMARY KEY(environment_id, kind, fingerprint));
CREATE INDEX sec_tls_fingerprints_seen ON sec_tls_fingerprints(last_seen);
CREATE TABLE sec_dns_anomalies(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, at timestamptz NOT NULL,
 kind text NOT NULL CHECK(kind IN ('long_name','high_entropy','nxdomain_burst')), client inet, name text NOT NULL DEFAULT '', score double precision NOT NULL DEFAULT 0,
 seen integer NOT NULL DEFAULT 1, ref text NOT NULL, ip_truncated boolean NOT NULL DEFAULT false);
CREATE UNIQUE INDEX sec_dns_anomalies_ref ON sec_dns_anomalies(environment_id, ref);
CREATE INDEX sec_dns_anomalies_at ON sec_dns_anomalies(at);
CREATE TABLE fw_ids_rulesets(
 id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '', rules jsonb NOT NULL, digest text NOT NULL, version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL, archived_at timestamptz);
CREATE UNIQUE INDEX fw_ids_rulesets_name ON fw_ids_rulesets(lower(name)) WHERE archived_at IS NULL;
CREATE TABLE fw_ids_servers(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE, ruleset_id uuid NOT NULL REFERENCES fw_ids_rulesets(id),
 applied_digest text NOT NULL DEFAULT '', applied_version integer NOT NULL DEFAULT 0, applied_at timestamptz, bound_by text NOT NULL DEFAULT '', bound_at timestamptz NOT NULL);
CREATE INDEX fw_ids_servers_set ON fw_ids_servers(ruleset_id);
CREATE TABLE fw_ids_changes(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, server_name text NOT NULL DEFAULT '',
 ruleset_id uuid REFERENCES fw_ids_rulesets(id), ruleset_name text NOT NULL DEFAULT '', ruleset_version integer NOT NULL DEFAULT 0,
 state text NOT NULL CHECK(state IN ('approval','queued','applying','confirming','confirmed','unchanged','rolled_back','failed','rejected','cancelled')),
 previous jsonb, next jsonb NOT NULL, previous_digest text NOT NULL, next_digest text NOT NULL, update_sources boolean NOT NULL DEFAULT false,
 diff jsonb NOT NULL DEFAULT '[]', digest text NOT NULL, window_seconds integer NOT NULL, confirm_mode text NOT NULL CHECK(confirm_mode IN ('auto','manual')),
 broad boolean NOT NULL DEFAULT false, reasons jsonb NOT NULL DEFAULT '[]', approval_id text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '',
 rules_loaded integer NOT NULL DEFAULT 0, rules_failed integer NOT NULL DEFAULT 0,
 requested_by text NOT NULL DEFAULT '', requested_by_name text NOT NULL DEFAULT '', answered_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, applied_at timestamptz, until timestamptz, finished_at timestamptz);
CREATE UNIQUE INDEX fw_ids_changes_one ON fw_ids_changes(environment_id) WHERE state IN ('approval','queued','applying','confirming');
CREATE INDEX fw_ids_changes_env ON fw_ids_changes(environment_id, created_at DESC);
ALTER TABLE fw_ids_hosts ADD COLUMN day date, ADD COLUMN day_alerts integer NOT NULL DEFAULT 0, ADD COLUMN day_records integer NOT NULL DEFAULT 0,
 ADD COLUMN day_packets integer NOT NULL DEFAULT 0, ADD COLUMN capped_at timestamptz;
INSERT INTO module_migrations VALUES('firewall',9);`

// Storage caps of one Server a day (UTC), so a noisy or hostile sensor
// cannot fill the database: what is over is counted as dropped, not kept,
// and the Server shows as capped until the day ends. One read keeps at
// most the agent's own caps (MaxIDSAlerts, MaxIDSRecords, MaxIDSPackets)
// whatever an agent sends.
const (
	idsDayAlerts  = 20000
	idsDayRecords = 100000
	idsDayPackets = 1000
)

// IDSRight lets its holder manage Suricata rule sets and change the rules
// of the Servers they may run things on (the right's Applies To).
const IDSRight = "firewall.ids"

// EvidenceRight lets its holder download the packets that raised
// intrusion detection alerts on the Servers they may read.
const EvidenceRight = "firewall.ids.evidence"

// idsOn is the SQL condition for Servers whose IDS logs are read.
const idsOn = `COALESCE((SELECT c.ids FROM fw_collect c WHERE c.environment_id::text=t.id),true)`

// idsScope is the Servers a person may read, for queries: all for
// administrators (and without a reader), otherwise the eligible Servers
// passing CanRead. Queries take both, so the filter is in the query.
func (m *Module) idsScope(ctx context.Context, u platform.User) (bool, []string) {
	if u.Role == "admin" || m.CanRead == nil {
		return true, []string{}
	}
	visible := m.visibleTo(ctx, u)
	out := []string{}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments`)
	if err != nil {
		return false, out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && visible(id) {
			out = append(out, id)
		}
	}
	return false, out
}

// envFilter is the SQL condition for idsScope, with $n and $n+1.
func envFilter(col string, n int) string {
	return "($" + strconv.Itoa(n) + " OR " + col + "::text = ANY($" + strconv.Itoa(n+1) + "))"
}

// readIDSDue reads the IDS logs of Servers not read for the background
// interval; one without the add-on, or whose agent is too old, is asked
// again after ten minutes.
func (m *Module) readIDSDue(ctx context.Context) {
	if m.IDSRead == nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil || !s.SourceOn("ids") {
		return
	}
	now := m.now()
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,t.agent FROM (`+eligible+`) t(id,name,agent)
 LEFT JOIN fw_ids_hosts h ON h.environment_id::text=t.id
 WHERE `+idsOn+` AND (h.checked_at IS NULL OR (h.state IN ('ok','error') AND h.checked_at < $1) OR h.checked_at < $2)
 ORDER BY h.checked_at NULLS FIRST LIMIT 200`, now.Add(-time.Duration(s.BackgroundSeconds)*time.Second+5*time.Second), now.Add(-10*time.Minute))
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
			if err := m.readIDS(ctx, t); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Firewall: reading intrusion detection logs failed", "server_id", t.ID, "server", t.Name, "error", err)
			}
		}(t)
	}
	for range due {
		<-done
	}
}

// readIDS reads one Server's IDS logs and keeps them.
func (m *Module) readIDS(ctx context.Context, t target) error {
	if _, busy := m.reading.LoadOrStore("ids:"+t.ID, true); busy {
		return nil
	}
	defer m.reading.Delete("ids:" + t.ID)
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
	if err != nil || !c.IDS {
		return err
	}
	var raw []byte
	_ = m.DB.QueryRow(ctx, `SELECT cursors FROM fw_ids_hosts WHERE environment_id::text=$1`, t.ID).Scan(&raw)
	cursors := map[string]string{}
	_ = json.Unmarshal(raw, &cursors)
	rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	res, err := m.IDSRead(rctx, t.Agent, agentprotocol.IDSReadRequest{Cursors: cursors, Flows: c.IDSFlows, Records: true, Packets: c.IDSPackets, MaxAlerts: agentprotocol.MaxIDSAlerts})
	if err != nil {
		res = agentprotocol.IDSRead{State: agentprotocol.IDSError, Message: err.Error()}
		if strings.Contains(err.Error(), "predates") || strings.Contains(err.Error(), "Unknown agent operation") {
			res.State, res.Message = agentprotocol.IDSUnavailable, "This Server's agent predates intrusion detection; upgrade it"
		}
	}
	return m.applyIDS(ctx, t, s, c, res)
}

// idsAlertRow is an alert as stored.
type idsAlertRow struct {
	id                         string
	a                          agentprotocol.IDSAlert
	src, dst                   *string
	truncated                  bool
	geo, asOrg                 string
	asn                        int64
	packet                     []byte
	packetLength, linkType     int
	severityOK, packetOK, keep bool
}

// cleanCursors keeps the engines' cursors in their form.
func cleanCursors(in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		if (k == "suricata" || strings.HasPrefix(k, "zeek.")) && len(k) <= 16 && len(v) <= 300 && printable(v, 300) == v && len(out) < 8 {
			out[k] = v
		}
	}
	return out
}

// cleanEngines bounds what an agent says about its engines.
func cleanEngines(list []agentprotocol.IDSEngine) []agentprotocol.IDSEngine {
	out := []agentprotocol.IDSEngine{}
	for _, e := range list {
		if (e.Engine != agentprotocol.IDSSuricata && e.Engine != agentprotocol.IDSZeek) || len(out) >= 2 {
			continue
		}
		c := agentprotocol.IDSEngine{Engine: e.Engine, State: clip(e.State, 16), Container: printable(e.Container, 120), Image: printable(e.Image, 200),
			Interface: printable(e.Interface, 32), RulesLoaded: max(e.RulesLoaded, 0), RulesFailed: max(e.RulesFailed, 0), Message: printable(e.Message, 300)}
		if e.Mode == agentprotocol.IDSModeIDS || e.Mode == agentprotocol.IDSModeInline {
			c.Mode = e.Mode
		}
		if e.LastLog != nil {
			t := e.LastLog.UTC()
			c.LastLog = &t
		}
		out = append(out, c)
	}
	return out
}

// applyIDS keeps a read: the host's state and cursors, alerts (and as
// security events), packets, records, fingerprints, DNS anomalies and,
// when the collection asks, flow records as traffic.
func (m *Module) applyIDS(ctx context.Context, t target, s Settings, c Collect, res agentprotocol.IDSRead) error {
	now := m.now().UTC()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if res.State != agentprotocol.IDSOK {
		// A Server without the add-on is not an error; one whose engines are
		// known keeps them.
		engines, _ := json.Marshal(cleanEngines(res.Engines))
		if _, err = tx.Exec(ctx, `INSERT INTO fw_ids_hosts(environment_id,state,message,engines,checked_at) VALUES($1::uuid,$2,$3,$4,$5)
 ON CONFLICT(environment_id) DO UPDATE SET state=EXCLUDED.state,message=EXCLUDED.message,engines=CASE WHEN EXCLUDED.state='not_found' THEN EXCLUDED.engines ELSE fw_ids_hosts.engines END,checked_at=EXCLUDED.checked_at`,
			t.ID, res.State, printable(res.Message, 500), engines, now); err != nil {
			return err
		}
		if res.State == agentprotocol.IDSNotFound {
			if err = m.saveIDSManaged(ctx, tx, t.ID, res.Managed); err != nil {
				return err
			}
		}
		return tx.Commit(ctx)
	}
	engines, _ := json.Marshal(cleanEngines(res.Engines))
	cursors, _ := json.Marshal(cleanCursors(res.Cursors))
	var since *time.Time
	if err = tx.QueryRow(ctx, `INSERT INTO fw_ids_hosts(environment_id,state,message,engines,cursors,lines,unparsed,dropped,took_ms,since,checked_at,ok_at)
 VALUES($1::uuid,'ok','',$2,$3,$4,$5,$6,$7,$8,$8,$8)
 ON CONFLICT(environment_id) DO UPDATE SET state='ok',message='',engines=EXCLUDED.engines,cursors=EXCLUDED.cursors,lines=fw_ids_hosts.lines+EXCLUDED.lines,
 unparsed=fw_ids_hosts.unparsed+EXCLUDED.unparsed,dropped=fw_ids_hosts.dropped+EXCLUDED.dropped,took_ms=EXCLUDED.took_ms,
 since=COALESCE(fw_ids_hosts.since,EXCLUDED.since),checked_at=EXCLUDED.checked_at,ok_at=EXCLUDED.ok_at RETURNING since`,
		t.ID, engines, cursors, max(res.Lines, 0), max(res.Unparsed, 0), max(res.Dropped, 0)+max(res.DroppedRecords, 0), max(res.TookMillis, 0), now).Scan(&since); err != nil {
		return err
	}
	if err = m.saveIDSManaged(ctx, tx, t.ID, res.Managed); err != nil {
		return err
	}
	if !s.SourceOn("ids") {
		return tx.Commit(ctx)
	}
	// Whatever the agent sent, one read keeps at most the agent's own caps,
	// and a Server at most its daily caps.
	extra := 0
	if len(res.Alerts) > agentprotocol.MaxIDSAlerts {
		extra += len(res.Alerts) - agentprotocol.MaxIDSAlerts
		res.Alerts = res.Alerts[:agentprotocol.MaxIDSAlerts]
	}
	if len(res.Records) > agentprotocol.MaxIDSRecords {
		extra += len(res.Records) - agentprotocol.MaxIDSRecords
		res.Records = res.Records[:agentprotocol.MaxIDSRecords]
	}
	today := now.Truncate(24 * time.Hour)
	var dayAlerts, dayRecords, dayPackets int
	if err = tx.QueryRow(ctx, `UPDATE fw_ids_hosts SET day_alerts=CASE WHEN day=$2 THEN day_alerts ELSE 0 END,day_records=CASE WHEN day=$2 THEN day_records ELSE 0 END,
 day_packets=CASE WHEN day=$2 THEN day_packets ELSE 0 END,capped_at=CASE WHEN day=$2 THEN capped_at END,day=$2 WHERE environment_id::text=$1
 RETURNING day_alerts,day_records,day_packets`, t.ID, today).Scan(&dayAlerts, &dayRecords, &dayPackets); err != nil {
		return err
	}
	alertRoom, recordRoom := max(idsDayAlerts-dayAlerts, 0), max(idsDayRecords-dayRecords, 0)
	packetRoom := min(max(idsDayPackets-dayPackets, 0), agentprotocol.MaxIDSPackets)
	stored, packets := 0, 0
	cutoff := now.Add(-time.Duration(s.FullIPDays) * 24 * time.Hour)
	geo := m.geoLookup()
	var events []Event
	var worst *agentprotocol.IDSAlert
	weight := 1
	if res.Dropped > 0 && len(res.Alerts) > 0 {
		weight = (res.Dropped + 2*len(res.Alerts) - 1) / len(res.Alerts)
	}
	for _, a := range res.Alerts {
		src, dst := addrOrNil(a.SrcIP), addrOrNil(a.DstIP)
		if src == nil || dst == nil || a.At.IsZero() || a.At.After(now.Add(time.Minute)) || a.SID <= 0 || a.SID > math.MaxInt32*4 {
			continue
		}
		if stored >= alertRoom {
			// Over the day's cap: counted, not kept; the worst still raises
			// the Server's one alert.
			extra++
			if sev := min(max(a.Severity, 1), 4); sev <= s.IDSAlertSeverity && (worst == nil || sev < worst.Severity) {
				cp := a
				cp.Severity, cp.Signature = sev, printable(a.Signature, 300)
				worst = &cp
			}
			continue
		}
		stored++
		a.Proto = strings.ToLower(printable(a.Proto, 16))
		if a.Engine != agentprotocol.IDSSuricata && a.Engine != agentprotocol.IDSZeek {
			a.Engine = agentprotocol.IDSSuricata
		}
		at := a.At.UTC()
		row := idsAlertRow{id: platform.ID(), a: a, src: src, dst: dst}
		row.a.Severity = min(max(a.Severity, 1), 4)
		if geo != nil {
			if ad, err := netip.ParseAddr(*src); err == nil && !ad.IsPrivate() && !ad.IsLoopback() {
				row.geo, row.asn, row.asOrg = geo.lookup(ad)
			}
		}
		if at.Before(cutoff) {
			row.src, row.dst, row.truncated = truncate(src), truncate(dst), true
			a.CommunityID, a.FlowID = "", 0
		}
		hasPacket := c.IDSPackets && len(a.Packet) > 0 && len(a.Packet) <= agentprotocol.MaxIDSPacketBytes && !row.truncated && packets < packetRoom
		if hasPacket {
			packets++
		}
		if _, err = tx.Exec(ctx, `INSERT INTO sec_ids_alerts(id,environment_id,at,engine,gid,sid,rev,signature,category,severity,action,src_ip,src_port,dst_ip,dst_port,proto,app_proto,
 flow_id,community_id,name,ja3,ja4,ip_truncated,has_packet,geo,asn,as_org)
 VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::inet,NULLIF($13,0),$14::inet,NULLIF($15,0),$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,NULLIF($26,0),$27)`,
			row.id, t.ID, at, a.Engine, a.GID, a.SID, a.Rev, printable(a.Signature, 300), printable(a.Category, 120), row.a.Severity, printable(a.Action, 16),
			row.src, a.SrcPort, row.dst, a.DstPort, a.Proto, printable(a.AppProto, 24), a.FlowID, printable(a.CommunityID, 64),
			cleanName(a.Name), fingerprintOnly(a.JA3, 32), fingerprintOnly(a.JA4, 64), row.truncated, hasPacket, clip(row.geo, 2), row.asn, clip(row.asOrg, 200)); err != nil {
			return err
		}
		if hasPacket {
			link := a.LinkType
			if link <= 0 || link > 300 {
				link = 1
			}
			if _, err = tx.Exec(ctx, `INSERT INTO sec_ids_packets(alert_id,environment_id,at,link_type,length,data) VALUES($1,$2::uuid,$3,$4,$5,$6)`,
				row.id, t.ID, at, link, max(a.PacketLength, len(a.Packet)), a.Packet); err != nil {
				return err
			}
		}
		events = append(events, Event{At: at, Action: "alert", SrcIP: a.SrcIP, DstIP: a.DstIP, Port: a.DstPort, Proto: a.Proto,
			Rule: clip(strconv.FormatInt(a.SID, 10)+" "+printable(a.Signature, 180), 200), EnvironmentID: t.ID, Geo: row.geo, ASN: row.asn, ASOrg: row.asOrg, Weight: weight,
			Ref: "ids:" + row.id})
		if row.a.Severity <= s.IDSAlertSeverity && (worst == nil || row.a.Severity < worst.Severity) {
			cp := row.a
			worst = &cp
		}
		if a.JA3 != "" || a.JA4 != "" {
			res.Records = append(res.Records, agentprotocol.IDSRecord{At: at, Engine: a.Engine, Kind: agentprotocol.IDSRecordTLS, Client: a.SrcIP, Server: a.DstIP, Name: a.Name, JA3: a.JA3, JA4: a.JA4, Port: -1})
		}
	}
	if len(events) > 0 {
		if _, err = m.write(ctx, tx, s, "ids", events); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE fw_ids_hosts SET last_alert_at=$2 WHERE environment_id::text=$1`, t.ID, now); err != nil {
			return err
		}
	}
	kept, over, err := m.applyIDSRecords(ctx, tx, t.ID, now, cutoff, res.Records, recordRoom)
	if err != nil {
		return err
	}
	extra += over
	if _, err = tx.Exec(ctx, `UPDATE fw_ids_hosts SET day_alerts=day_alerts+$2,day_records=day_records+$3,day_packets=day_packets+$4,dropped=dropped+$5,
 capped_at=CASE WHEN $5>0 OR day_alerts+$2>=$6 OR day_records+$3>=$7 THEN COALESCE(capped_at,$8) ELSE capped_at END WHERE environment_id::text=$1`,
		t.ID, stored, kept, packets, extra, idsDayAlerts, idsDayRecords, now); err != nil {
		return err
	}
	if len(events) > 0 || len(res.Records) > 0 {
		if err = live.Publish(ctx, tx, "/firewall/ids"); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if worst != nil {
		m.raiseIDS(ctx, t, *worst, len(events))
	}
	// Suricata's flow records as this Server's traffic.
	if c.IDSFlows && !c.Traffic && s.SourceOn("netflow") {
		sample := agentprotocol.TrafficSample{State: agentprotocol.TrafficOK, Conntrack: "suricata", Flows: res.Flows, Connections: len(res.Flows), Baseline: since == nil, TookMillis: res.TookMillis}
		if err := m.applyTraffic(ctx, t, s, sample); err != nil {
			return err
		}
	}
	return nil
}

// fingerprintOnly keeps a JA3 or JA4 fingerprint (hex, letters, digits and
// underscores).
func fingerprintOnly(s string, n int) string {
	if len(s) > n {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_') {
			return ""
		}
	}
	return s
}

// DNS anomaly thresholds.
const (
	longNameLength = 100
	longLabel      = 50
	entropyLabel   = 20
	entropyBits    = 3.8
	nxBurst        = 50
)

// entropy is a string's Shannon entropy in bits a character.
func entropy(s string) float64 {
	if s == "" {
		return 0
	}
	counts := map[rune]int{}
	for _, r := range s {
		counts[r]++
	}
	var h float64
	n := float64(len([]rune(s)))
	for _, c := range counts {
		p := float64(c) / n
		h -= p * math.Log2(p)
	}
	return h
}

// dnsAnomaly says whether a name looks like tunnelling or generated: a
// long name or label, or a long first label of high entropy.
func dnsAnomaly(name string) (string, float64) {
	if name == "" {
		return "", 0
	}
	labels := strings.Split(name, ".")
	longest := 0
	for _, l := range labels {
		longest = max(longest, len(l))
	}
	if len(name) > longNameLength || longest > longLabel {
		return "long_name", float64(len(name))
	}
	if len(labels[0]) >= entropyLabel {
		if h := entropy(labels[0]); h >= entropyBits {
			return "high_entropy", math.Round(h*100) / 100
		}
	}
	return "", 0
}
