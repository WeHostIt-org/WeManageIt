package firewall

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/idsrules"
	"wemanageit/internal/platform"
)

// fakeIDSAgent is a Server's agent with the Suricata add-on, in memory:
// no real Suricata, no real host.
type fakeIDSAgent struct {
	mu        sync.Mutex
	mode      string
	writable  bool
	digest    string
	ruleset   *idsrules.Ruleset
	pending   *agentprotocol.ManagedPending
	confirmed string
	rollback  *agentprotocol.ManagedRollback
	next      agentprotocol.IDSRead
	reads     []agentprotocol.IDSReadRequest
	applies   []agentprotocol.IDSApplyRequest
}

func (a *fakeIDSAgent) read(in agentprotocol.IDSReadRequest, now time.Time) agentprotocol.IDSRead {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reads = append(a.reads, in)
	res := a.next
	a.next = agentprotocol.IDSRead{}
	res.State, res.CheckedAt = agentprotocol.IDSOK, now
	res.Engines = []agentprotocol.IDSEngine{{Engine: agentprotocol.IDSSuricata, State: agentprotocol.IDSRunning, Mode: a.mode, Interface: "eth0", RulesLoaded: 40000}}
	res.Cursors = map[string]string{"suricata": "eve|eve-20261201-12.json|7|100"}
	res.Managed = &agentprotocol.IDSManaged{Writable: a.writable, Digest: a.digest, Ruleset: a.ruleset, Pending: a.pending, Confirmed: a.confirmed, LastRollback: a.rollback}
	return res
}

type idsFixture struct {
	*rulesFixture
	ids *fakeIDSAgent
}

func newIDSFixture(t *testing.T) *idsFixture {
	f := &idsFixture{rulesFixture: newRulesFixture(t), ids: &fakeIDSAgent{mode: agentprotocol.IDSModeIDS, writable: true, digest: idsrules.DigestAbsent}}
	m := f.m
	m.HasRight = func(_ context.Context, user, right string) bool {
		return (right == IDSRight || right == CollectRight) && (user == f.operator.ID || user == f.outsider.ID)
	}
	m.IDSRead = func(_ context.Context, agent string, in agentprotocol.IDSReadRequest) (agentprotocol.IDSRead, error) {
		return f.ids.read(in, m.now()), nil
	}
	m.IDSApply = func(_ context.Context, _ string, in agentprotocol.IDSApplyRequest) (agentprotocol.IDSApplyResult, error) {
		a := f.ids
		a.mu.Lock()
		defer a.mu.Unlock()
		a.applies = append(a.applies, in)
		if a.mode != agentprotocol.IDSModeIDS {
			return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyRefused, Message: "Suricata runs inline"}, nil
		}
		if idsrules.FilesDigest(idsrules.Render(in.Ruleset)) != in.FilesDigest {
			return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyRefused, Message: "digest"}, nil
		}
		until := m.now().Add(time.Duration(in.WindowSeconds) * time.Second)
		rs := in.Ruleset
		a.digest, a.ruleset = in.FilesDigest, &rs
		a.pending = &agentprotocol.ManagedPending{ChangeID: in.ChangeID, Until: until}
		return agentprotocol.IDSApplyResult{State: agentprotocol.ApplyApplied, Until: &until, Digest: in.FilesDigest, RulesLoaded: 40010}, nil
	}
	m.IDSConfirm = func(_ context.Context, _ string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error) {
		a := f.ids
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.pending == nil || a.pending.ChangeID != in.ChangeID {
			return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeUnknown}, nil
		}
		a.pending, a.confirmed = nil, in.ChangeID
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeConfirmed}, nil
	}
	m.IDSRollback = func(_ context.Context, _ string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error) {
		a := f.ids
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.pending == nil || a.pending.ChangeID != in.ChangeID {
			return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeUnknown}, nil
		}
		a.pending, a.digest, a.ruleset = nil, idsrules.DigestAbsent, nil
		a.rollback = &agentprotocol.ManagedRollback{ChangeID: in.ChangeID, At: m.now(), Reason: "Rolled back on request", OK: true}
		return agentprotocol.FirewallChangeResult{State: agentprotocol.ChangeRolledBack}, nil
	}
	idsChangeHook = func(_ *Module, id string) { f.launched = append(f.launched, id) }
	t.Cleanup(func() { idsChangeHook = nil })
	return f
}

// TestIDSReadViewAndEvidence reads alerts, records and packets from the
// agent, keeps them as alerts, security events, fingerprints and DNS
// anomalies, raises an alert, serves packets only with the evidence right,
// and shows nothing of Servers a person may not read.
func TestIDSReadViewAndEvidence(t *testing.T) {
	f := newIDSFixture(t)
	now := f.m.now()
	// Packets are kept only when the Server's collection asks.
	if code, body := f.call("admin", "PUT", "/api/environments/"+f.env+"/firewall/collect", Collect{ProxyLog: true, IDS: true, IDSPackets: true, IDSFlows: true}); code != 200 {
		t.Fatalf("collect %d %s", code, body)
	}
	if code, _ := f.call("admin", "PUT", "/api/environments/"+f.env+"/firewall/collect", Collect{ProxyLog: true, IDS: true, Traffic: true, IDSFlows: true, Version: 1}); code != 400 {
		t.Fatal("two traffic sources were accepted")
	}
	packet := bytes.Repeat([]byte{0x45}, 60)
	var records []agentprotocol.IDSRecord
	for i := 0; i < 60; i++ {
		records = append(records, agentprotocol.IDSRecord{At: now.Add(-time.Minute), Engine: "suricata", Kind: "dns", Client: "10.0.0.5", Server: "1.1.1.1", Port: 53, Name: "x" + strings.Repeat("a", i%3) + ".example", RCode: "NXDOMAIN"})
	}
	records = append(records,
		agentprotocol.IDSRecord{At: now.Add(-time.Minute), Engine: "suricata", Kind: "dns", Client: "10.0.0.5", Server: "1.1.1.1", Port: 53, Name: "q8zk3m1xw9vb7tyr2pl5nd4c.example.net", RCode: "NOERROR"},
		agentprotocol.IDSRecord{At: now.Add(-time.Minute), Engine: "zeek", Kind: "tls", Client: "10.0.0.5", Server: "93.184.216.34", Port: 443, Name: "example.com", JA3: "e7d705a3286e19ea42f587b344ee6865", JA4: "t13d1516h2_8daaf6152771_02713d6af862"},
	)
	f.ids.next = agentprotocol.IDSRead{
		Alerts: []agentprotocol.IDSAlert{
			{At: now.Add(-2 * time.Minute), Engine: "suricata", GID: 1, SID: 2001219, Rev: 20, Signature: "ET SCAN Potential SSH Scan", Category: "Attempted Information Leak", Severity: 1,
				SrcIP: "198.51.100.9", SrcPort: 4444, DstIP: "203.0.113.7", DstPort: 22, Proto: "tcp", Packet: packet, PacketLength: 1500, LinkType: 1},
			{At: now.Add(-time.Minute), Engine: "suricata", GID: 1, SID: 2010935, Signature: "ET POLICY Suspicious inbound to MSSQL port 1433", Severity: 2, SrcIP: "198.51.100.10", DstIP: "203.0.113.7", DstPort: 1433, Proto: "tcp"},
		},
		Records: records,
		Flows:   []agentprotocol.TrafficFlow{{Minute: now.Add(-time.Minute).Truncate(time.Minute), Direction: agentprotocol.FlowOut, Proto: "tcp", Remote: "93.184.216.34", Port: 443, BytesOut: 1000, BytesIn: 9000, Connections: 1}},
	}
	f.m.readIDSDue(f.ctx)
	if len(f.ids.reads) != 1 || !f.ids.reads[0].Packets || !f.ids.reads[0].Flows {
		t.Fatalf("reads %+v", f.ids.reads)
	}
	// Not read again before the background interval.
	f.m.readIDSDue(f.ctx)
	if len(f.ids.reads) != 1 {
		t.Fatal("read again before it was due")
	}
	if e, ok := f.raised["firewall-ids:"+f.env]; !ok || e.Level != "critical" || !strings.Contains(e.Message, "blocks nothing") {
		t.Fatalf("alert %+v", f.raised)
	}
	var events int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_events WHERE source='ids' AND action='alert'`).Scan(&events)
	var flows int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_flows WHERE environment_id::text=$1`, f.env).Scan(&flows)
	var conntrack string
	f.m.DB.QueryRow(f.ctx, `SELECT conntrack FROM fw_traffic_hosts WHERE environment_id::text=$1`, f.env).Scan(&conntrack)
	if events != 2 || flows != 1 || conntrack != "suricata" {
		t.Fatalf("events %d flows %d conntrack %q", events, flows, conntrack)
	}

	code, body := f.as(f.viewer, "GET", "/api/firewall/ids?hours=24", nil)
	var v IDSView
	json.Unmarshal(body, &v)
	if code != 200 || v.Totals.Alerts != 2 || v.Totals.High != 1 || len(v.Signatures) != 2 || len(v.Servers) != 1 || v.Servers[0].State != "ok" || v.MayEvidence {
		t.Fatalf("view %d %s", code, body)
	}
	if !strings.Contains(v.Coverage, "between containers") {
		t.Fatalf("coverage %q", v.Coverage)
	}
	kinds := map[string]bool{}
	for _, a := range v.Anomalies {
		kinds[a.Kind] = true
	}
	if !kinds["high_entropy"] || !kinds["nxdomain_burst"] || len(v.Fingerprints) != 2 {
		t.Fatalf("anomalies %+v fingerprints %+v", v.Anomalies, v.Fingerprints)
	}
	code, body = f.as(f.viewer, "GET", "/api/firewall/ids/alerts?hours=24&severity=1", nil)
	var alerts []IDSAlertRecord
	json.Unmarshal(body, &alerts)
	if code != 200 || len(alerts) != 1 || !alerts[0].HasPacket || alerts[0].SrcIP != "198.51.100.9" {
		t.Fatalf("alerts %d %s", code, body)
	}
	packetURL := "/api/firewall/ids/alerts/" + alerts[0].ID + "/packet"
	// Without the evidence right, no packet, and the refusal is audited.
	if code, _ := f.as(f.viewer, "GET", packetURL, nil); code != 403 {
		t.Fatalf("packet without the right: %d", code)
	}
	f.m.HasRight = func(_ context.Context, user, right string) bool { return right == EvidenceRight && user == f.viewer.ID }
	code, body = f.as(f.viewer, "GET", packetURL, nil)
	if code != 200 || len(body) != 24+16+60 || binary.LittleEndian.Uint32(body) != 0xa1b2c3d4 || binary.LittleEndian.Uint32(body[24+12:]) != 1500 {
		t.Fatalf("pcap %d %d bytes", code, len(body))
	}
	var audits int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='firewall.ids.packet.download'`).Scan(&audits)
	if audits != 2 {
		t.Fatalf("packet audits %d", audits)
	}
	// Someone who may not read the Server sees nothing of it.
	code, body = f.as(f.outsider, "GET", "/api/firewall/ids?hours=24", nil)
	json.Unmarshal(body, &v)
	if code != 200 || v.Totals.Alerts != 0 || len(v.Servers) != 0 || len(v.Signatures) != 0 || len(v.Anomalies) != 0 || len(v.Fingerprints) != 0 {
		t.Fatalf("outsider view %s", body)
	}
	if code, _ := f.as(f.outsider, "GET", "/api/firewall/ids/alerts/"+alerts[0].ID, nil); code != 404 {
		t.Fatalf("outsider alert %d", code)
	}
	if code, body := f.as(f.outsider, "GET", "/api/firewall/ids/alerts?hours=24", nil); code != 200 || string(body) != "[]\n" && string(body) != "[]" {
		t.Fatalf("outsider alerts %s", body)
	}
	// After an hour without an alert, the alert is resolved.
	f.advance(61 * time.Minute)
	f.m.resolveIDS(f.ctx)
	if !f.resolved["firewall-ids:"+f.env] {
		t.Fatal("not resolved")
	}
	// Retention: packets go after PacketDays, addresses are truncated after
	// FullIPDays.
	f.advance(8 * 24 * time.Hour)
	s, _ := f.m.Settings(f.ctx)
	if err := f.m.pruneIDS(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	var packets int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_ids_packets`).Scan(&packets)
	if packets != 0 {
		t.Fatal("packet kept past PacketDays")
	}
	f.advance(30 * 24 * time.Hour)
	if _, err := f.m.truncateIDS(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	var whole int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_ids_alerts WHERE NOT ip_truncated`).Scan(&whole)
	if whole != 0 {
		t.Fatal("whole addresses kept past FullIPDays")
	}
	// Nor in what is derived from them: an anomaly's reference.
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_dns_anomalies WHERE ref LIKE '%10.0.0.5%' OR NOT ip_truncated`).Scan(&whole)
	if whole != 0 {
		t.Fatal("a whole address kept in a DNS anomaly's reference")
	}
}

// TestIDSRuleChanges: off by default; the right and execute access; a
// preview with a digest and the names typed back; refused when Suricata
// runs inline; applied by the agent and confirmed; rolled back on request;
// the kill switch cancels what waits.
func TestIDSRuleChanges(t *testing.T) {
	f := newIDSFixture(t)
	rs := idsrules.Ruleset{DisabledGroups: []string{"emerging-voip"}, Disabled: []int64{2010935},
		Custom: []idsrules.Custom{{SID: 1000001, Message: "Admin panel probe", Proto: "http", Source: "any", SourcePort: "any", Dest: "$HOME_NET", DestPort: "any", Content: "/wp-admin"}}}
	code, body := f.as(f.operator, "POST", "/api/firewall/ids/rulesets", IDSRuleSetInput{Name: "Web Servers", Ruleset: rs, Servers: []string{f.env}})
	var set IDSRuleSet
	json.Unmarshal(body, &set)
	if code != 201 || set.Version != 1 || len(set.Servers) != 1 {
		t.Fatalf("create %d %s", code, body)
	}
	// Injection through the custom rule is refused by the typed model.
	bad := rs
	bad.Custom = []idsrules.Custom{{SID: 1000002, Message: `x"; sid:1; drop`, Proto: "tcp", Source: "any", SourcePort: "any", Dest: "any", DestPort: "any"}}
	if code, _ := f.as(f.operator, "POST", "/api/firewall/ids/rulesets", IDSRuleSetInput{Name: "Bad", Ruleset: bad}); code != 400 {
		t.Fatalf("injection %d", code)
	}
	// Without execute access to a Server, it cannot be bound.
	if code, _ := f.as(f.outsider, "POST", "/api/firewall/ids/rulesets", IDSRuleSetInput{Name: "Other", Ruleset: rs, Servers: []string{f.env}}); code != 403 {
		t.Fatalf("outsider bind %d", code)
	}
	preview := "/api/environments/" + f.env + "/firewall/ids/changes/preview"
	request := "/api/environments/" + f.env + "/firewall/ids/changes"
	if code, _ := f.as(f.operator, "POST", preview, IDSChangeInput{}); code != 409 {
		t.Fatalf("off by default %d", code)
	}
	f.setSettings(func(s *Settings) { s.IDSChanges = true; s.IDSApproval = "never" })
	if code, _ := f.as(f.viewer, "POST", preview, IDSChangeInput{}); code != 403 {
		t.Fatalf("viewer %d", code)
	}
	// Inline Suricata is refused: a rule could drop traffic.
	f.ids.mode = agentprotocol.IDSModeInline
	if code, body := f.as(f.operator, "POST", preview, IDSChangeInput{}); code != 409 || !strings.Contains(string(body), "inline") {
		t.Fatalf("inline %d %s", code, body)
	}
	f.ids.mode = agentprotocol.IDSModeIDS
	code, body = f.as(f.operator, "POST", preview, IDSChangeInput{ConfirmMode: "manual"})
	var p IDSChangePreview
	json.Unmarshal(body, &p)
	if code != 200 || p.Digest == "" || !p.Broad || p.Added == 0 || p.ConfirmRuleSet != "Web Servers" {
		t.Fatalf("preview %d %s", code, body)
	}
	if code, _ := f.as(f.operator, "POST", request, IDSChangeInput{ConfirmMode: "manual", Digest: p.Digest, ConfirmServer: p.ConfirmServer, ConfirmRuleSet: "wrong"}); code != 400 {
		t.Fatalf("names %d", code)
	}
	if code, _ := f.as(f.operator, "POST", request, IDSChangeInput{ConfirmMode: "manual", Digest: "0", ConfirmServer: p.ConfirmServer, ConfirmRuleSet: p.ConfirmRuleSet}); code != 409 {
		t.Fatalf("digest %d", code)
	}
	code, body = f.as(f.operator, "POST", request, IDSChangeInput{ConfirmMode: "manual", Digest: p.Digest, ConfirmServer: p.ConfirmServer, ConfirmRuleSet: p.ConfirmRuleSet})
	var c IDSChange
	json.Unmarshal(body, &c)
	if code != 202 || c.State != "queued" || len(f.launched) != 1 || f.stepUps == 0 {
		t.Fatalf("request %d %s", code, body)
	}
	if err := f.m.runIDSChange(f.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.ids.applies) != 1 || f.ids.applies[0].FilesDigest != idsrules.Digest(set.Ruleset) {
		t.Fatalf("applies %+v", f.ids.applies)
	}
	code, body = f.as(f.operator, "POST", "/api/firewall/ids/changes/"+c.ID+"/keep", nil)
	json.Unmarshal(body, &c)
	if code != 200 || c.State != "confirmed" || c.RulesLoaded != 40010 {
		t.Fatalf("keep %d %s", code, body)
	}
	var audits int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'firewall.ids.change.%'`).Scan(&audits)
	if audits < 3 {
		t.Fatalf("audits %d", audits)
	}
	// A second change, rolled back by hand.
	rs.Disabled = append(rs.Disabled, 2013028)
	if code, body := f.as(f.operator, "PUT", "/api/firewall/ids/rulesets/"+set.ID, IDSRuleSetInput{Name: "Web Servers", Ruleset: rs, Servers: []string{f.env}, Version: 1}); code != 200 {
		t.Fatalf("update %d %s", code, body)
	}
	f.advance(time.Minute)
	_, body = f.as(f.operator, "POST", preview, IDSChangeInput{ConfirmMode: "manual"})
	json.Unmarshal(body, &p)
	_, body = f.as(f.operator, "POST", request, IDSChangeInput{ConfirmMode: "manual", Digest: p.Digest, ConfirmServer: p.ConfirmServer, ConfirmRuleSet: p.ConfirmRuleSet})
	json.Unmarshal(body, &c)
	if err := f.m.runIDSChange(f.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	// Outsiders may not roll it back (they cannot run things on the Server).
	if code, _ := f.as(f.outsider, "POST", "/api/firewall/ids/changes/"+c.ID+"/rollback", nil); code != 404 && code != 403 {
		t.Fatalf("outsider rollback %d", code)
	}
	code, body = f.as(f.operator, "POST", "/api/firewall/ids/changes/"+c.ID+"/rollback", nil)
	json.Unmarshal(body, &c)
	if code != 200 || c.State != "rolled_back" || f.ids.digest != idsrules.DigestAbsent {
		t.Fatalf("rollback %d %s", code, body)
	}
	// The kill switch cancels a change waiting to run.
	f.advance(time.Minute)
	_, body = f.as(f.operator, "POST", preview, IDSChangeInput{})
	json.Unmarshal(body, &p)
	_, body = f.as(f.operator, "POST", request, IDSChangeInput{Digest: p.Digest, ConfirmServer: p.ConfirmServer, ConfirmRuleSet: p.ConfirmRuleSet})
	json.Unmarshal(body, &c)
	f.m.stopAllIDSChanges(f.ctx, "admin")
	var state string
	f.m.DB.QueryRow(f.ctx, `SELECT state FROM fw_ids_changes WHERE id::text=$1`, c.ID).Scan(&state)
	if state != "cancelled" {
		t.Fatalf("kill switch left %q", state)
	}
	// Lists show only changes on readable Servers.
	if code, body := f.as(f.outsider, "GET", "/api/firewall/ids/changes", nil); code != 200 || strings.Contains(string(body), c.ID) {
		t.Fatalf("outsider list %s", body)
	}
	_ = platform.ID
}

// TestIDSHostileSensorCapped: whatever an agent sends, one read keeps at
// most the agent's own caps, a Server at most its daily caps (shown as
// capped, the rest counted as dropped), values are stored as clean text,
// and a packet is served as an inert attachment.
func TestIDSHostileSensorCapped(t *testing.T) {
	f := newIDSFixture(t)
	now := f.m.now()
	if code, body := f.call("admin", "PUT", "/api/environments/"+f.env+"/firewall/collect", Collect{ProxyLog: true, IDS: true, IDSPackets: true}); code != 200 {
		t.Fatalf("collect %d %s", code, body)
	}
	var alerts []agentprotocol.IDSAlert
	for i := 0; i < agentprotocol.MaxIDSAlerts+200; i++ {
		alerts = append(alerts, agentprotocol.IDSAlert{At: now.Add(-time.Minute), Engine: "evil\x00engine", SID: int64(1000 + i), Signature: "x\x1b[31m\u202eevil", Severity: 2,
			Action: "allowed\n", SrcIP: "198.51.100.9", DstIP: "203.0.113.7", Proto: "TCP\x00", Packet: []byte{1, 2, 3}, PacketLength: 3, LinkType: 1})
	}
	var records []agentprotocol.IDSRecord
	for i := 0; i < agentprotocol.MaxIDSRecords+300; i++ {
		records = append(records, agentprotocol.IDSRecord{At: now.Add(-time.Minute), Engine: "x\x00", Kind: "http", Client: "10.0.0.5", Server: "93.184.216.34", Port: 80, Name: "example.com", Method: "GET", UserAgent: "ua\x07"})
	}
	f.ids.next = agentprotocol.IDSRead{Alerts: alerts, Records: records}
	f.m.readIDSDue(f.ctx)
	var nAlerts, nRecords, nPackets int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_ids_alerts`).Scan(&nAlerts)
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_ids_records`).Scan(&nRecords)
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_ids_packets`).Scan(&nPackets)
	if nAlerts != agentprotocol.MaxIDSAlerts || nRecords != agentprotocol.MaxIDSRecords || nPackets != agentprotocol.MaxIDSPackets {
		t.Fatalf("one read kept %d alerts, %d records, %d packets", nAlerts, nRecords, nPackets)
	}
	var bad int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_ids_alerts WHERE engine<>'suricata' OR action ~ '[[:cntrl:]]' OR signature ~ '[[:cntrl:]]' OR proto<>'tcp'`).Scan(&bad)
	if bad != 0 {
		t.Fatalf("%d alerts stored with hostile text", bad)
	}
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_ids_records WHERE engine<>'suricata' OR user_agent ~ '[[:cntrl:]]'`).Scan(&bad)
	if bad != 0 {
		t.Fatalf("%d records stored with hostile text", bad)
	}

	// Near the day's cap: only what fits is kept, the Server shows capped.
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE fw_ids_hosts SET day_alerts=$2 WHERE environment_id::text=$1`, f.env, idsDayAlerts-10); err != nil {
		t.Fatal(err)
	}
	f.advance(2 * time.Minute)
	f.ids.next = agentprotocol.IDSRead{Alerts: alerts[:100]}
	if err := f.m.readIDS(f.ctx, target{ID: f.env, Name: "web", Agent: "a"}); err != nil {
		t.Fatal(err)
	}
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_ids_alerts`).Scan(&nAlerts)
	if nAlerts != agentprotocol.MaxIDSAlerts+10 {
		t.Fatalf("over the day's cap: %d alerts", nAlerts)
	}
	code, body := f.call("admin", "GET", "/api/firewall/ids?hours=24", nil)
	var v IDSView
	json.Unmarshal(body, &v)
	if code != 200 || len(v.Servers) != 1 || v.Servers[0].CappedAt == nil || v.Servers[0].Dropped < 90 {
		t.Fatalf("capped state not shown: %d %s", code, body)
	}
	// A new day clears it.
	f.advance(24 * time.Hour)
	_, body = f.call("admin", "GET", "/api/firewall/ids?hours=24", nil)
	json.Unmarshal(body, &v)
	if v.Servers[0].CappedAt != nil {
		t.Fatal("still capped the next day")
	}

	// The packet is an inert attachment.
	var id string
	f.m.DB.QueryRow(f.ctx, `SELECT alert_id::text FROM sec_ids_packets LIMIT 1`).Scan(&id)
	req := httptest.NewRequest("GET", "/api/firewall/ids/alerts/"+id+"/packet", nil)
	req = req.WithContext(platform.WithUser(f.ctx, platform.User{ID: platform.ID(), Username: "root", Role: "admin"}))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	h := w.Header()
	if w.Code != 200 || h.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") || h.Get("Content-Type") != "application/vnd.tcpdump.pcap" {
		t.Fatalf("packet %d %v", w.Code, h)
	}
}
