package firewall

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// IDSHost is one Server on the Intrusion Detection tab.
type IDSHost struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	// State is off (not collected), unknown, ok, not_found, unavailable or
	// error.
	State       string                    `json:"state"`
	Message     string                    `json:"message"`
	Engines     []agentprotocol.IDSEngine `json:"engines"`
	Collect     Collect                   `json:"collect"`
	CheckedAt   *time.Time                `json:"checkedAt"`
	LastAlertAt *time.Time                `json:"lastAlertAt"`
	Alerting    bool                      `json:"alerting"`
	Dropped     int64                     `json:"dropped"`
	// CappedAt is when the Server reached today's storage cap: what it
	// sends past it is counted in Dropped, not kept, until the day ends.
	CappedAt    *time.Time `json:"cappedAt"`
	StaleReason string     `json:"staleReason"`
	// Rules: the bound rule set and what the agent says about WeManageIt's
	// rule files.
	RuleSetID      string                    `json:"ruleSetId"`
	RuleSetName    string                    `json:"ruleSetName"`
	RuleSetVersion int                       `json:"ruleSetVersion"`
	AppliedVersion int                       `json:"appliedVersion"`
	Drift          string                    `json:"drift"`
	Managed        *agentprotocol.IDSManaged `json:"managed"`
	Open           *IDSChange                `json:"open"`
	MayCollect     bool                      `json:"mayCollect"`
	MayChange      bool                      `json:"mayChange"`
}

// IDSPoint is alerts in one bucket of time, by severity.
type IDSPoint struct {
	At     time.Time `json:"at"`
	High   int64     `json:"high"`
	Medium int64     `json:"medium"`
	Low    int64     `json:"low"`
}

// IDSSignature is a signature's alerts in the window.
type IDSSignature struct {
	SID       int64     `json:"sid"`
	Signature string    `json:"signature"`
	Category  string    `json:"category"`
	Severity  int       `json:"severity"`
	Alerts    int64     `json:"alerts"`
	Servers   int       `json:"servers"`
	Sources   int       `json:"sources"`
	LastAt    time.Time `json:"lastAt"`
}

// IDSFingerprint is a TLS fingerprint seen on a Server.
type IDSFingerprint struct {
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	Kind          string    `json:"kind"`
	Fingerprint   string    `json:"fingerprint"`
	FirstSeen     time.Time `json:"firstSeen"`
	LastSeen      time.Time `json:"lastSeen"`
	Seen          int64     `json:"seen"`
	SampleName    string    `json:"sampleName"`
	// New is a fingerprint first seen in the last day on a Server watched
	// for longer.
	New bool `json:"new"`
}

// DNSAnomaly is a DNS name that looks generated or tunnelled, or a burst
// of names that do not exist.
type DNSAnomaly struct {
	ID            string    `json:"id"`
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	At            time.Time `json:"at"`
	Kind          string    `json:"kind"`
	Client        string    `json:"client"`
	Name          string    `json:"name"`
	Score         float64   `json:"score"`
	Seen          int       `json:"seen"`
	Truncated     bool      `json:"truncated"`
}

// IDSTotals counts alerts in the window.
type IDSTotals struct {
	Alerts  int64 `json:"alerts"`
	High    int64 `json:"high"`
	Medium  int64 `json:"medium"`
	Low     int64 `json:"low"`
	Servers int   `json:"servers"`
	Sources int64 `json:"sources"`
}

// IDSView is the Intrusion Detection tab.
type IDSView struct {
	Hours        int              `json:"hours"`
	Start        time.Time        `json:"start"`
	End          time.Time        `json:"end"`
	Servers      []IDSHost        `json:"servers"`
	Totals       IDSTotals        `json:"totals"`
	Points       []IDSPoint       `json:"points"`
	Signatures   []IDSSignature   `json:"signatures"`
	Fingerprints []IDSFingerprint `json:"fingerprints"`
	Anomalies    []DNSAnomaly     `json:"anomalies"`
	// Changes is whether IDS rule changes are on; MayRules whether the
	// caller may manage rule sets; MayEvidence whether they may download
	// packets.
	Changes     bool   `json:"changes"`
	MayRules    bool   `json:"mayRules"`
	MayEvidence bool   `json:"mayEvidence"`
	Coverage    string `json:"coverage"`
}

// idsCoverage says what intrusion detection covers, wherever it is shown.
const idsCoverage = "Suricata watches a copy of the traffic on the Server's network interface: it sees traffic to ports Docker publishes before Docker forwards it, but not traffic between containers on the same Docker network, and it blocks nothing. Bans stay with Fail2ban, CrowdSec and Cloudflare."

func idsStale(h IDSHost, s Settings, now time.Time) string {
	switch {
	case !h.Collect.IDS:
		return "Intrusion detection logs are not collected on this Server"
	case !s.SourceOn("ids"):
		return "Intrusion detection is turned off in the firewall settings"
	case h.CheckedAt == nil:
		return "Not read yet"
	case h.State == agentprotocol.IDSNotFound:
		return "No Suricata or Zeek add-on on this Server"
	case h.State != agentprotocol.IDSOK && h.Message != "":
		return h.Message
	case now.Sub(*h.CheckedAt) > 3*time.Duration(s.BackgroundSeconds)*time.Second:
		return "Last read " + h.CheckedAt.UTC().Format(time.RFC3339)
	}
	return ""
}

// mayIDS: administrators and holders of IDSRight. Each Server also needs
// execute access.
func (m *Module) mayIDS(ctx context.Context, u platform.User) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, IDSRight))
}

// mayEvidence: administrators and holders of EvidenceRight. Each packet
// also needs read access to its Server.
func (m *Module) mayEvidence(ctx context.Context, u platform.User) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, EvidenceRight))
}

// idsServers lists the Servers a person may read with their IDS state.
func (m *Module) idsServers(ctx context.Context, u platform.User, s Settings, now time.Time) ([]IDSHost, error) {
	all, envs := m.idsScope(ctx, u)
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,COALESCE(h.state,'unknown'),COALESCE(h.message,''),COALESCE(h.engines,'[]'),h.checked_at,h.last_alert_at,COALESCE(h.alerting,false),
 COALESCE(h.dropped,0),CASE WHEN h.day=$3 THEN h.capped_at END,COALESCE(b.ruleset_id::text,''),COALESCE(r.name,''),COALESCE(r.version,0),COALESCE(b.applied_version,0),COALESCE(b.applied_digest,''),COALESCE(r.digest,'')
 FROM (`+eligible+`) t(id,name,agent) LEFT JOIN fw_ids_hosts h ON h.environment_id::text=t.id
 LEFT JOIN fw_ids_servers b ON b.environment_id::text=t.id LEFT JOIN fw_ids_rulesets r ON r.id=b.ruleset_id
 WHERE `+envFilter("t.id", 1)+` ORDER BY t.name`, all, envs, now.Truncate(24*time.Hour))
	if err != nil {
		return nil, err
	}
	out := []IDSHost{}
	type extra struct{ applied, declared string }
	var ex []extra
	for rows.Next() {
		var h IDSHost
		var engines []byte
		var e extra
		if rows.Scan(&h.EnvironmentID, &h.Name, &h.State, &h.Message, &engines, &h.CheckedAt, &h.LastAlertAt, &h.Alerting, &h.Dropped, &h.CappedAt, &h.RuleSetID, &h.RuleSetName,
			&h.RuleSetVersion, &h.AppliedVersion, &e.applied, &e.declared) != nil {
			continue
		}
		_ = json.Unmarshal(engines, &h.Engines)
		if h.Engines == nil {
			h.Engines = []agentprotocol.IDSEngine{}
		}
		out = append(out, h)
		ex = append(ex, e)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	mayCollect, mayRules := m.mayCollect(ctx, u), m.mayIDS(ctx, u)
	for i := range out {
		h := &out[i]
		h.Collect, _ = m.readCollect(ctx, m.DB, h.EnvironmentID)
		if !h.Collect.IDS {
			h.State = "off"
		}
		h.StaleReason = idsStale(*h, s, now)
		h.Managed, _ = m.idsManagedOf(ctx, h.EnvironmentID)
		h.Open = m.openIDSChange(ctx, h.EnvironmentID)
		h.Drift = idsDrift(h.RuleSetID != "", ex[i].declared, ex[i].applied, h.Managed, h.Open != nil)
		h.MayCollect = mayCollect
		h.MayChange = s.IDSChanges && mayRules && m.canExecute(ctx, u, h.EnvironmentID)
	}
	return out, nil
}

func (m *Module) idsView(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall settings")
		return
	}
	now := m.now().UTC()
	hours, start, end := trafficWindow(r, now)
	server := r.URL.Query().Get("server")
	if server != "" && !uuidLike(server) {
		platform.Error(w, 400, "Unknown Server")
		return
	}
	v := IDSView{Hours: hours, Start: start, End: end, Points: []IDSPoint{}, Signatures: []IDSSignature{}, Fingerprints: []IDSFingerprint{}, Anomalies: []DNSAnomaly{},
		Changes: s.IDSChanges, MayRules: m.mayIDS(ctx, u), MayEvidence: m.mayEvidence(ctx, u), Coverage: idsCoverage}
	v.Servers, err = m.idsServers(ctx, u, s, now)
	if err != nil {
		platform.Error(w, 500, "Could not list Servers")
		return
	}
	all, envs := m.idsScope(ctx, u)
	if server != "" {
		if !all && !contains(envs, server) {
			platform.Error(w, 403, "You may not read this Server")
			return
		}
		all, envs = false, []string{server}
	}
	where := `at >= $1 AND at < $2 AND ` + envFilter("environment_id", 3)
	args := []any{start, end, all, envs}
	_ = m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE severity=1),count(*) FILTER (WHERE severity=2),count(*) FILTER (WHERE severity>=3),
 count(DISTINCT environment_id),count(DISTINCT src_ip) FROM sec_ids_alerts WHERE `+where, args...).
		Scan(&v.Totals.Alerts, &v.Totals.High, &v.Totals.Medium, &v.Totals.Low, &v.Totals.Servers, &v.Totals.Sources)
	unit := "minute"
	step := time.Minute
	if hours > 1 {
		unit, step = "hour", time.Hour
	}
	if rows, err := m.DB.Query(ctx, `SELECT date_trunc('`+unit+`',at),count(*) FILTER (WHERE severity=1),count(*) FILTER (WHERE severity=2),count(*) FILTER (WHERE severity>=3)
 FROM sec_ids_alerts WHERE `+where+` GROUP BY 1 ORDER BY 1`, args...); err == nil {
		byAt := map[time.Time]IDSPoint{}
		for rows.Next() {
			var p IDSPoint
			if rows.Scan(&p.At, &p.High, &p.Medium, &p.Low) == nil {
				byAt[p.At.UTC()] = p
			}
		}
		rows.Close()
		for t := start.Truncate(step); t.Before(end); t = t.Add(step) {
			p, ok := byAt[t]
			if !ok {
				p = IDSPoint{At: t}
			}
			v.Points = append(v.Points, p)
		}
	}
	if rows, err := m.DB.Query(ctx, `SELECT sid,max(signature),max(category),min(severity),count(*),count(DISTINCT environment_id),count(DISTINCT src_ip),max(at)
 FROM sec_ids_alerts WHERE `+where+` GROUP BY sid ORDER BY count(*) DESC, sid LIMIT 20`, args...); err == nil {
		for rows.Next() {
			var g IDSSignature
			if rows.Scan(&g.SID, &g.Signature, &g.Category, &g.Severity, &g.Alerts, &g.Servers, &g.Sources, &g.LastAt) == nil {
				v.Signatures = append(v.Signatures, g)
			}
		}
		rows.Close()
	}
	if rows, err := m.DB.Query(ctx, `SELECT f.environment_id::text,e.name,f.kind,f.fingerprint,f.first_seen,f.last_seen,f.seen,f.sample_name,
 (f.first_seen > $5::timestamptz - interval '1 day' AND COALESCE(h.since < f.first_seen - interval '1 day',false))
 FROM sec_tls_fingerprints f JOIN environments e ON e.id=f.environment_id LEFT JOIN fw_ids_hosts h ON h.environment_id=f.environment_id
 WHERE f.last_seen >= $1 AND f.first_seen < $2 AND `+envFilter("f.environment_id", 3)+` ORDER BY 9 DESC, f.seen DESC LIMIT 50`, start, end, all, envs, now); err == nil {
		for rows.Next() {
			var f IDSFingerprint
			if rows.Scan(&f.EnvironmentID, &f.Server, &f.Kind, &f.Fingerprint, &f.FirstSeen, &f.LastSeen, &f.Seen, &f.SampleName, &f.New) == nil {
				v.Fingerprints = append(v.Fingerprints, f)
			}
		}
		rows.Close()
	}
	if rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.environment_id::text,e.name,a.at,a.kind,`+addrText("a.client")+`,a.name,a.score,a.seen,a.ip_truncated
 FROM sec_dns_anomalies a JOIN environments e ON e.id=a.environment_id WHERE a.at >= $1 AND a.at < $2 AND `+envFilter("a.environment_id", 3)+`
 ORDER BY a.at DESC LIMIT 50`, args...); err == nil {
		for rows.Next() {
			var d DNSAnomaly
			if rows.Scan(&d.ID, &d.EnvironmentID, &d.Server, &d.At, &d.Kind, &d.Client, &d.Name, &d.Score, &d.Seen, &d.Truncated) == nil {
				v.Anomalies = append(v.Anomalies, d)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, v)
}

// addrText shows a truncated address as its network, a whole one as an
// address.
func addrText(col string) string {
	return `COALESCE(CASE WHEN masklen(` + col + `) < CASE WHEN family(` + col + `)=4 THEN 32 ELSE 128 END THEN ` + col + `::text ELSE host(` + col + `) END,'')`
}

// IDSAlertRecord is an alert as listed.
type IDSAlertRecord struct {
	ID            string    `json:"id"`
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	At            time.Time `json:"at"`
	Engine        string    `json:"engine"`
	GID           int64     `json:"gid"`
	SID           int64     `json:"sid"`
	Rev           int64     `json:"rev"`
	Signature     string    `json:"signature"`
	Category      string    `json:"category"`
	Severity      int       `json:"severity"`
	Action        string    `json:"action"`
	SrcIP         string    `json:"srcIp"`
	SrcPort       int       `json:"srcPort"`
	DstIP         string    `json:"dstIp"`
	DstPort       int       `json:"dstPort"`
	Proto         string    `json:"proto"`
	AppProto      string    `json:"appProto"`
	CommunityID   string    `json:"communityId"`
	Name          string    `json:"name"`
	JA3           string    `json:"ja3"`
	JA4           string    `json:"ja4"`
	Truncated     bool      `json:"truncated"`
	HasPacket     bool      `json:"hasPacket"`
	Geo           string    `json:"geo"`
	ASN           int64     `json:"asn"`
	ASOrg         string    `json:"asOrg"`
}

const idsAlertColumns = `a.id::text,a.environment_id::text,e.name,a.at,a.engine,a.gid,a.sid,a.rev,a.signature,a.category,a.severity,a.action,` + `COALESCE(CASE WHEN a.ip_truncated THEN a.src_ip::text ELSE host(a.src_ip) END,''),COALESCE(a.src_port,0),
 COALESCE(CASE WHEN a.ip_truncated THEN a.dst_ip::text ELSE host(a.dst_ip) END,''),COALESCE(a.dst_port,0),a.proto,a.app_proto,a.community_id,a.name,a.ja3,a.ja4,a.ip_truncated,a.has_packet,a.geo,COALESCE(a.asn,0),a.as_org`

func scanIDSAlert(row pgx.Row) (IDSAlertRecord, error) {
	var a IDSAlertRecord
	err := row.Scan(&a.ID, &a.EnvironmentID, &a.Server, &a.At, &a.Engine, &a.GID, &a.SID, &a.Rev, &a.Signature, &a.Category, &a.Severity, &a.Action, &a.SrcIP, &a.SrcPort,
		&a.DstIP, &a.DstPort, &a.Proto, &a.AppProto, &a.CommunityID, &a.Name, &a.JA3, &a.JA4, &a.Truncated, &a.HasPacket, &a.Geo, &a.ASN, &a.ASOrg)
	return a, err
}

// idsAlerts lists alerts on Servers the caller may read, newest first:
// filtered by Server, severity, signature and an address or text.
func (m *Module) idsAlerts(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	now := m.now().UTC()
	_, start, end := trafficWindow(r, now)
	q := r.URL.Query()
	server, text := q.Get("server"), strings.TrimSpace(q.Get("q"))
	severity, _ := strconv.Atoi(q.Get("severity"))
	sid, _ := strconv.ParseInt(q.Get("sid"), 10, 64)
	if (server != "" && !uuidLike(server)) || len(text) > 200 || severity < 0 || severity > 4 {
		platform.Error(w, 400, "Invalid filter")
		return
	}
	all, envs := m.idsScope(ctx, u)
	rows, err := m.DB.Query(ctx, `SELECT `+idsAlertColumns+` FROM sec_ids_alerts a JOIN environments e ON e.id=a.environment_id
 WHERE a.at >= $1 AND a.at < $2 AND `+envFilter("a.environment_id", 3)+` AND ($5='' OR a.environment_id::text=$5) AND ($6=0 OR a.severity=$6) AND ($7=0 OR a.sid=$7)
 AND ($8='' OR a.signature ILIKE '%'||$8||'%' OR host(a.src_ip)=$8 OR host(a.dst_ip)=$8 OR a.name=lower($8))
 ORDER BY a.at DESC LIMIT 200`, start, end, all, envs, server, severity, sid, text)
	if err != nil {
		platform.Error(w, 500, "Could not list alerts")
		return
	}
	defer rows.Close()
	out := []IDSAlertRecord{}
	for rows.Next() {
		if a, err := scanIDSAlert(rows); err == nil {
			out = append(out, a)
		}
	}
	platform.JSON(w, 200, out)
}

// IDSRecordRow is a DNS, TLS or HTTP record.
type IDSRecordRow struct {
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	At            time.Time `json:"at"`
	Engine        string    `json:"engine"`
	Kind          string    `json:"kind"`
	Client        string    `json:"client"`
	ServerAddr    string    `json:"serverAddress"`
	Port          int       `json:"port"`
	Name          string    `json:"name"`
	RCode         string    `json:"rcode"`
	QType         string    `json:"qtype"`
	JA3           string    `json:"ja3"`
	JA3S          string    `json:"ja3s"`
	JA4           string    `json:"ja4"`
	Method        string    `json:"method"`
	Status        int       `json:"status"`
	UserAgent     string    `json:"userAgent"`
}

// IDSAlertDetail is an alert with the records of its connection.
type IDSAlertDetail struct {
	IDSAlertRecord
	PacketLength int            `json:"packetLength"`
	Records      []IDSRecordRow `json:"records"`
	MayEvidence  bool           `json:"mayEvidence"`
}

// alertFor reads an alert on a Server the caller may read.
func (m *Module) alertFor(w http.ResponseWriter, r *http.Request) (IDSAlertRecord, bool) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !uuidLike(id) {
		platform.Error(w, 404, "Alert not found")
		return IDSAlertRecord{}, false
	}
	all, envs := m.idsScope(ctx, u)
	a, err := scanIDSAlert(m.DB.QueryRow(ctx, `SELECT `+idsAlertColumns+` FROM sec_ids_alerts a JOIN environments e ON e.id=a.environment_id
 WHERE a.id::text=$1 AND `+envFilter("a.environment_id", 2), id, all, envs))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Alert not found")
		return a, false
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the alert")
		return a, false
	}
	return a, true
}

func (m *Module) idsAlert(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	a, ok := m.alertFor(w, r)
	if !ok {
		return
	}
	d := IDSAlertDetail{IDSAlertRecord: a, Records: []IDSRecordRow{}, MayEvidence: m.mayEvidence(ctx, u)}
	_ = m.DB.QueryRow(ctx, `SELECT length FROM sec_ids_packets WHERE alert_id::text=$1`, a.ID).Scan(&d.PacketLength)
	// The connection's records: the same addresses within a minute.
	if !a.Truncated {
		rows, err := m.DB.Query(ctx, `SELECT r.environment_id::text,e.name,r.at,r.engine,r.kind,`+addrText("r.client")+`,`+addrText("r.server")+`,COALESCE(r.port,0),r.name,r.rcode,r.qtype,
 r.ja3,r.ja3s,r.ja4,r.method,COALESCE(r.status,0),r.user_agent FROM sec_ids_records r JOIN environments e ON e.id=r.environment_id
 WHERE r.environment_id::text=$1 AND r.at BETWEEN $2::timestamptz - interval '1 minute' AND $2::timestamptz + interval '1 minute'
 AND ((host(r.client)=$3 AND host(r.server)=$4) OR (host(r.client)=$4 AND host(r.server)=$3)) ORDER BY r.at LIMIT 20`, a.EnvironmentID, a.At, a.SrcIP, a.DstIP)
		if err == nil {
			for rows.Next() {
				var x IDSRecordRow
				if rows.Scan(&x.EnvironmentID, &x.Server, &x.At, &x.Engine, &x.Kind, &x.Client, &x.ServerAddr, &x.Port, &x.Name, &x.RCode, &x.QType, &x.JA3, &x.JA3S, &x.JA4,
					&x.Method, &x.Status, &x.UserAgent) == nil {
					d.Records = append(d.Records, x)
				}
			}
			rows.Close()
		}
	}
	platform.JSON(w, 200, d)
}

// pcap builds a capture file of one packet (libpcap format, microsecond
// timestamps, little-endian).
func pcap(at time.Time, linkType, length int, data []byte) []byte {
	var b bytes.Buffer
	le := binary.LittleEndian
	hdr := make([]byte, 24)
	le.PutUint32(hdr[0:], 0xa1b2c3d4)
	le.PutUint16(hdr[4:], 2)
	le.PutUint16(hdr[6:], 4)
	le.PutUint32(hdr[16:], 65535)
	le.PutUint32(hdr[20:], uint32(linkType))
	b.Write(hdr)
	rec := make([]byte, 16)
	le.PutUint32(rec[0:], uint32(at.Unix()))
	le.PutUint32(rec[4:], uint32(at.Nanosecond()/1000))
	le.PutUint32(rec[8:], uint32(len(data)))
	le.PutUint32(rec[12:], uint32(max(length, len(data))))
	b.Write(rec)
	b.Write(data)
	return b.Bytes()
}

// idsPacket downloads the packet that raised an alert as a pcap file: with
// the evidence right and read access to its Server, audited.
func (m *Module) idsPacket(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayEvidence(ctx, u) {
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.ids.packet.download", r.PathValue("id"), "denied", map[string]any{"reason": "no evidence right"}))
		platform.Error(w, 403, "Downloading packets needs the Intrusion Detection Evidence right")
		return
	}
	a, ok := m.alertFor(w, r)
	if !ok {
		return
	}
	var link, length int
	var data []byte
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT link_type,length,data,at FROM sec_ids_packets WHERE alert_id::text=$1`, a.ID).Scan(&link, &length, &data, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "No packet was kept for this alert")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the packet")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.ids.packet.download", a.ID, "success", map[string]any{"server": a.Server, "sid": a.SID, "bytes": len(data)}))
	w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
	w.Header().Set("Content-Disposition", `attachment; filename="alert-`+a.ID[:8]+`.pcap"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(pcap(at, link, length, data))
}

// idsRecords lists DNS, TLS or HTTP records on Servers the caller may read.
func (m *Module) idsRecords(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	now := m.now().UTC()
	_, start, end := trafficWindow(r, now)
	q := r.URL.Query()
	kind, server, text := q.Get("kind"), q.Get("server"), strings.TrimSpace(q.Get("q"))
	if (kind != "" && kind != agentprotocol.IDSRecordDNS && kind != agentprotocol.IDSRecordTLS && kind != agentprotocol.IDSRecordHTTP) || (server != "" && !uuidLike(server)) || len(text) > 200 {
		platform.Error(w, 400, "Invalid filter")
		return
	}
	all, envs := m.idsScope(ctx, u)
	rows, err := m.DB.Query(ctx, `SELECT r.environment_id::text,e.name,r.at,r.engine,r.kind,`+addrText("r.client")+`,`+addrText("r.server")+`,COALESCE(r.port,0),r.name,r.rcode,r.qtype,
 r.ja3,r.ja3s,r.ja4,r.method,COALESCE(r.status,0),r.user_agent FROM sec_ids_records r JOIN environments e ON e.id=r.environment_id
 WHERE r.at >= $1 AND r.at < $2 AND `+envFilter("r.environment_id", 3)+` AND ($5='' OR r.kind=$5) AND ($6='' OR r.environment_id::text=$6)
 AND ($7='' OR r.name ILIKE '%'||$7||'%' OR r.ja3=$7 OR r.ja4=$7 OR host(r.client)=$7 OR host(r.server)=$7) ORDER BY r.at DESC LIMIT 200`, start, end, all, envs, kind, server, text)
	if err != nil {
		platform.Error(w, 500, "Could not list records")
		return
	}
	defer rows.Close()
	out := []IDSRecordRow{}
	for rows.Next() {
		var x IDSRecordRow
		if rows.Scan(&x.EnvironmentID, &x.Server, &x.At, &x.Engine, &x.Kind, &x.Client, &x.ServerAddr, &x.Port, &x.Name, &x.RCode, &x.QType, &x.JA3, &x.JA3S, &x.JA4,
			&x.Method, &x.Status, &x.UserAgent) == nil {
			out = append(out, x)
		}
	}
	platform.JSON(w, 200, out)
}

// refreshIDS reads a Server's IDS logs now, for someone watching it.
func (m *Module) refreshIDS(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !uuidLike(env) || !m.visibleTo(ctx, u)(env) {
		platform.Error(w, 404, "Server not found")
		return
	}
	t, err := m.targetOf(ctx, env)
	if err != nil {
		platform.Error(w, 400, errNoServer.Error())
		return
	}
	s, _ := m.Settings(ctx)
	if !s.Live {
		platform.Error(w, 409, "Live reads are turned off in the firewall settings")
		return
	}
	var checked *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT checked_at FROM fw_ids_hosts WHERE environment_id::text=$1`, env).Scan(&checked)
	if m.IDSRead != nil && (checked == nil || m.now().Sub(*checked) >= LiveMax) {
		_ = m.readIDS(ctx, t)
	}
	list, err := m.idsServers(ctx, u, s, m.now().UTC())
	if err != nil {
		platform.Error(w, 500, "Could not read the Server")
		return
	}
	for _, h := range list {
		if h.EnvironmentID == env {
			platform.JSON(w, 200, h)
			return
		}
	}
	platform.Error(w, 404, "Server not found")
}
