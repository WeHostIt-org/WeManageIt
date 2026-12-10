package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// exposureFixture adds a second Server (the vantage point) and fakes for
// the agents, plugins, alerts and approvals.
type exposureFixture struct {
	*fixture
	vantage  string
	mu       sync.Mutex
	listen   map[string]agentprotocol.ExposureListen // by agent
	peers    map[string]PeerAddress
	scans    []agentprotocol.ExposureScanRequest
	scanHook func(ctx context.Context, in agentprotocol.ExposureScanRequest) (agentprotocol.ExposureScanResult, error)
	raised   map[string]alerts.Event
	resolved map[string]bool
	approval *approvals.Request
	closed   []string
	gate     error
	launched []string
	stepUps  int
}

func newExposureFixture(t *testing.T) *exposureFixture {
	f := &exposureFixture{fixture: newFixture(t), vantage: platform.ID(), listen: map[string]agentprotocol.ExposureListen{}, peers: map[string]PeerAddress{},
		raised: map[string]alerts.Event{}, resolved: map[string]bool{}}
	db := f.m.DB
	for _, q := range []string{
		`ALTER TABLE agents ADD COLUMN options text[]`,
		`INSERT INTO environments(id,name,endpoint) VALUES('` + f.vantage + `','scanner','agent://agent-2')`,
		`INSERT INTO host_management(environment_id,enabled) VALUES('` + f.vantage + `',true)`,
		`INSERT INTO agents(id,options) VALUES('agent-2','{exposure-scanner}')`,
	} {
		if _, err := db.Exec(f.ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	f.listen["agent-1"] = agentprotocol.ExposureListen{State: agentprotocol.ExposureOK,
		Sockets: []agentprotocol.ListeningSocket{
			{Proto: "tcp", Address: "0.0.0.0", Port: 22, Process: "sshd"},
			{Proto: "tcp", Address: "0.0.0.0", Port: 5432, Process: "postgres"},
			{Proto: "tcp", Address: "127.0.0.1", Port: 6379, Process: "redis-server"},
			{Proto: "tcp", Address: "::", Port: 443, Process: "traefik", Container: "edge/traefik"},
		},
		Addresses: []agentprotocol.InterfaceAddress{{Interface: "eth0", Address: "100.24.0.10"}, {Interface: "eth1", Address: "10.0.0.5"}}}
	f.listen["agent-2"] = agentprotocol.ExposureListen{State: agentprotocol.ExposureOK, Sockets: []agentprotocol.ListeningSocket{}, Addresses: []agentprotocol.InterfaceAddress{{Interface: "eth0", Address: "198.51.100.200"}, {Interface: "eth0", Address: "100.30.0.20"}}}
	f.peers["agent-1"] = PeerAddress{Address: "100.24.0.11", Seen: f.now}
	m := f.m
	m.Listen = func(_ context.Context, agent string, _ agentprotocol.ExposureListenRequest) (agentprotocol.ExposureListen, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		l, ok := f.listen[agent]
		if !ok {
			return l, errors.New("This Server's agent predates exposure reads; upgrade it")
		}
		return l, nil
	}
	m.Peers = func(context.Context, time.Duration) (map[string]PeerAddress, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		out := map[string]PeerAddress{}
		for k, v := range f.peers {
			out[k] = v
		}
		return out, nil
	}
	m.Containers = func(_ context.Context, env string) ([]map[string]any, error) {
		if env != f.env {
			return nil, nil
		}
		return []map[string]any{{"Names": []any{"/shop"}, "Labels": map[string]any{"traefik.http.routers.shop.rule": "Host(`shop.example.com`)", "traefik.http.routers.shop.tls.certresolver": "le"}}}, nil
	}
	m.Ingress = func(context.Context) (map[string]IngressRoute, error) {
		return map[string]IngressRoute{f.env + "/app": {Level: "authenticated", Detail: "app.example.com through Pangolin", Source: "pangolin"}}, nil
	}
	m.Scan = func(ctx context.Context, agent string, in agentprotocol.ExposureScanRequest) (agentprotocol.ExposureScanResult, error) {
		if agent != "agent-2" {
			t.Errorf("scanned from %s, not the vantage point", agent)
		}
		f.mu.Lock()
		f.scans = append(f.scans, in)
		hook := f.scanHook
		f.mu.Unlock()
		if hook != nil {
			return hook(ctx, in)
		}
		res := agentprotocol.ExposureScanResult{State: agentprotocol.ExposureOK, Source: "100.30.0.20", Ports: []agentprotocol.ScanPort{}, Refused: []agentprotocol.ScanRefused{}}
		for _, tg := range in.Targets {
			for _, p := range tg.Ports {
				st := agentprotocol.PortClosed
				if p == 22 || p == 3306 {
					st = agentprotocol.PortOpen
				}
				res.Ports = append(res.Ports, agentprotocol.ScanPort{Address: tg.Address, Port: p, State: st})
			}
		}
		return res, nil
	}
	m.Raise = func(_ context.Context, e alerts.Event) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.raised[e.Key] = e
		delete(f.resolved, e.Key)
		return nil
	}
	m.Resolve = func(_ context.Context, key, _ string) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.resolved[key] = true
		return nil
	}
	m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.approval = &q
		return approvals.Approval{ID: "approval-1", State: "waiting"}, nil
	}
	m.CloseApproval = func(_ context.Context, _, run string) { f.closed = append(f.closed, run) }
	m.ChangeGate = func(context.Context, platform.User, string, string, []string) error { return f.gate }
	m.StepUp = func(http.ResponseWriter, *http.Request) bool { f.mu.Lock(); f.stepUps++; f.mu.Unlock(); return true }
	launchHook = func(_ *Module, id string) { f.launched = append(f.launched, id) }
	t.Cleanup(func() { launchHook = nil })
	f.state = baseState()
	f.state.Published = []agentprotocol.PublishedPort{{Container: "app", HostIP: "0.0.0.0", HostPort: 8080, Port: 80, Proto: "tcp"}, {Container: "edge-traefik", HostIP: "0.0.0.0", HostPort: 443, Port: 443, Proto: "tcp"}}
	return f
}

// collect reads both Servers' firewalls and listening ports and evaluates.
func (f *exposureFixture) collect() {
	f.t.Helper()
	ctx := f.ctx
	for _, t := range []target{{ID: f.env, Name: "web-1", Agent: "agent-1"}, {ID: f.vantage, Name: "scanner", Agent: "agent-2"}} {
		if t.ID == f.env {
			if err := f.m.read(ctx, t); err != nil {
				f.t.Fatal(err)
			}
		}
		if err := f.m.readExposure(ctx, t); err != nil {
			f.t.Fatal(err)
		}
	}
	f.m.evaluateAll(ctx)
}

func (f *exposureFixture) findings(role string) map[string]Finding {
	f.t.Helper()
	code, body := f.call(role, "GET", "/api/firewall/exposure/findings", nil)
	if code != 200 {
		f.t.Fatalf("findings %d %s", code, body)
	}
	var list []Finding
	if err := json.Unmarshal(body, &list); err != nil || list == nil {
		f.t.Fatalf("findings %s", body)
	}
	out := map[string]Finding{}
	for _, x := range list {
		out[x.Kind+"|"+x.Key] = x
	}
	return out
}

func (f *exposureFixture) setSettings(mut func(*Settings)) {
	f.t.Helper()
	s, _ := f.m.readSettings(f.ctx, f.m.DB)
	mut(&s)
	raw, _ := json.Marshal(s)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO settings(key,value) VALUES('firewall',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw); err != nil {
		f.t.Fatal(err)
	}
	f.m.forgetSettings()
}

// TestExposureFindings: what listens on every address of a Server with a
// public address and is not expected, and what Docker publishes past the
// proxy, become findings with alerts; declaring a port resolves it;
// acknowledging holds it until its end date, when it opens again.
func TestExposureFindings(t *testing.T) {
	f := newExposureFixture(t)
	f.collect()
	got := f.findings("admin")
	for _, k := range []string{"unexpected_port|tcp/22", "unexpected_port|tcp/5432", "outside_proxy|tcp/8080"} {
		if got[k].Status != StatusOpen {
			t.Errorf("%s: %+v", k, got[k])
		}
	}
	if x := got["outside_proxy|tcp/8080"]; x.Severity != "high" || !strings.Contains(x.Detail, "Pangolin") {
		t.Errorf("a container with a proxy route published past it is high: %+v", x)
	}
	for _, k := range []string{"unexpected_port|tcp/6379", "unexpected_port|tcp/443", "outside_proxy|tcp/443"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s: loopback and the proxy's own entry are not findings", k)
		}
	}
	if len(f.raised) != 3 {
		t.Fatalf("alerts %v", f.raised)
	}
	// The map: ports in words, and the verified addresses.
	code, body := f.call("viewer", "GET", "/api/firewall/exposure", nil)
	var v ExposureView
	if code != 200 || json.Unmarshal(body, &v) != nil || len(v.Servers) != 2 || v.Open != 3 {
		t.Fatalf("view %d %s", code, body)
	}
	web := v.Servers[1]
	if web.Name != "web-1" {
		web = v.Servers[0]
	}
	if len(web.Addresses) != 2 || web.Addresses[0].Address != "100.24.0.10" || web.Addresses[1].Proofs[0] != "connection" {
		t.Fatalf("addresses (the private 10.0.0.5 is never one) %+v", web.Addresses)
	}
	statuses := map[int]string{}
	for _, p := range web.Ports {
		statuses[p.Port] = p.Status
	}
	if statuses[22] != "observed" || statuses[443] != "both" || statuses[80] != "declared" {
		t.Fatalf("statuses %v", statuses)
	}

	// Declaring port 22 resolves its finding; viewers may not.
	if code, _ := f.call("viewer", "PUT", "/api/environments/"+f.env+"/firewall/expected", Expected{Ports: []ExpectedPort{{Proto: "tcp", Port: 22}}}); code != 403 {
		t.Fatalf("viewer declared %d", code)
	}
	if code, body := f.call("admin", "PUT", "/api/environments/"+f.env+"/firewall/expected", Expected{Ports: []ExpectedPort{{Proto: "tcp", Port: 22, Note: "SSH"}, {Proto: "tcp", Port: 70000}}}); code != 400 {
		t.Fatalf("bad port %d %s", code, body)
	}
	if code, body := f.call("admin", "PUT", "/api/environments/"+f.env+"/firewall/expected", Expected{Ports: []ExpectedPort{{Proto: "tcp", Port: 22, Note: "SSH"}}}); code != 200 {
		t.Fatalf("declare %d %s", code, body)
	}
	got = f.findings("admin")
	if x := got["unexpected_port|tcp/22"]; x.Status != StatusResolved || !f.resolved["firewall-exposure:"+x.ID] {
		t.Fatalf("declared port %+v", x)
	}

	// Acknowledge until tomorrow; suppress needs an end date.
	pg := got["unexpected_port|tcp/5432"]
	until := f.now.Add(24 * time.Hour)
	if code, _ := f.call("admin", "PUT", "/api/firewall/exposure/findings/"+pg.ID, FindingInput{Status: StatusSuppressed, Version: pg.Version}); code != 400 {
		t.Fatal("suppressed without an end date")
	}
	far := f.now.Add(400 * 24 * time.Hour)
	if code, _ := f.call("admin", "PUT", "/api/firewall/exposure/findings/"+pg.ID, FindingInput{Status: StatusSuppressed, Until: &far, Version: pg.Version}); code != 400 {
		t.Fatal("suppressed for more than a year")
	}
	if code, _ := f.call("viewer", "PUT", "/api/firewall/exposure/findings/"+pg.ID, FindingInput{Status: StatusAcknowledged, Version: pg.Version}); code != 403 {
		t.Fatal("viewer acknowledged")
	}
	if code, _ := f.call("admin", "PUT", "/api/firewall/exposure/findings/"+pg.ID, FindingInput{Status: StatusAcknowledged, OwnerID: platform.ID(), Version: pg.Version}); code != 400 {
		t.Fatal("owner who is not a person")
	}
	code, body = f.call("admin", "PUT", "/api/firewall/exposure/findings/"+pg.ID, FindingInput{Status: StatusAcknowledged, Until: &until, Note: "Migrating", Version: pg.Version})
	if code != 200 || !f.resolved["firewall-exposure:"+pg.ID] {
		t.Fatalf("acknowledge %d %s", code, body)
	}
	if code, _ := f.call("admin", "PUT", "/api/firewall/exposure/findings/"+pg.ID, FindingInput{Status: StatusOpen, Version: pg.Version}); code != 409 {
		t.Fatal("stale version accepted")
	}
	// Still seen: it keeps its status. Past its end date it opens again.
	f.collect()
	if x := f.findings("admin")["unexpected_port|tcp/5432"]; x.Status != StatusAcknowledged || x.Note != "Migrating" {
		t.Fatalf("held %+v", x)
	}
	f.advance(25 * time.Hour)
	f.m.reopenExpired(f.ctx)
	if x := f.findings("admin")["unexpected_port|tcp/5432"]; x.Status != StatusOpen || f.resolved["firewall-exposure:"+pg.ID] {
		t.Fatalf("expired hold %+v", x)
	}
	var audits int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('firewall.exposure.finding','firewall.exposure.expected')`).Scan(&audits)
	if audits < 3 {
		t.Fatalf("audits %d", audits)
	}

	// Viewer rights are in the query: a person who may read no Server sees
	// an empty list, not null.
	f.m.CanRead = func(context.Context, string, string, string) bool { return false }
	if got := f.findings("viewer"); len(got) != 0 {
		t.Fatalf("hidden findings %v", got)
	}
	if code, body := f.call("viewer", "GET", "/api/firewall/exposure/scans", nil); code != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("scans %d %s", code, body)
	}
}

// TestDNSOriginAndCertificate: a DNS-only record pointing at a Server that
// proxied records hide reveals the origin; a certificate the scan read
// close to expiry is a finding.
func TestDNSOriginAndCertificate(t *testing.T) {
	f := newExposureFixture(t)
	db := f.m.DB
	conn := platform.ID()
	for _, q := range []string{
		`INSERT INTO fw_cloudflare(id,name,token) VALUES('` + conn + `','cf','sealed')`,
		`INSERT INTO fw_cloudflare_zones(connection_id,zone_id,name) VALUES('` + conn + `','z1','example.com')`,
		`INSERT INTO fw_cloudflare_dns VALUES('` + conn + `','z1','r1','shop.example.com','A','100.24.0.10',true,now())`,
		`INSERT INTO fw_cloudflare_dns VALUES('` + conn + `','z1','r2','origin.example.com','A','100.24.0.10',false,now())`,
		`INSERT INTO fw_cloudflare_dns VALUES('` + conn + `','z1','r3','elsewhere.example.com','A','8.8.8.8',false,now())`,
	} {
		if _, err := db.Exec(f.ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	scan := platform.ID()
	tls, _ := json.Marshal(agentprotocol.ScanTLS{Name: "shop.example.com", NotAfter: f.now.Add(5 * 24 * time.Hour)})
	if _, err := db.Exec(f.ctx, `INSERT INTO fw_scans(id,state,vantage_name,created_at) VALUES($1,'done','scanner',$2)`, scan, f.now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(f.ctx, `INSERT INTO fw_scan_results VALUES($1,$2,'100.24.0.10',443,'open','',$3,$4)`, scan, f.env, tls, f.now); err != nil {
		t.Fatal(err)
	}
	f.collect()
	got := f.findings("admin")
	if x := got["dns_origin|origin.example.com"]; x.Status != StatusOpen || x.Severity != "high" {
		t.Fatalf("origin %+v", got)
	}
	if _, ok := got["dns_origin|shop.example.com"]; ok {
		t.Fatal("a proxied record is not a finding")
	}
	if x := got["cert_expiring|100.24.0.10:443"]; x.Status != StatusOpen || x.Severity != "medium" {
		t.Fatalf("certificate %+v", got)
	}
	// The scan found 443 open and 22 was not scanned: 22 stays a
	// listening finding (medium); the record pointing elsewhere is an
	// administrator's only.
	code, body := f.call("viewer", "GET", "/api/firewall/exposure", nil)
	var v ExposureView
	if code != 200 || json.Unmarshal(body, &v) != nil {
		t.Fatal(code)
	}
	for _, r := range v.Records {
		if r.Name == "elsewhere.example.com" {
			t.Fatal("viewers see records pointing at no Server of theirs")
		}
	}
	// Making origin proxied resolves it on the next evaluation.
	db.Exec(f.ctx, `UPDATE fw_cloudflare_dns SET proxied=true WHERE record_id='r2'`)
	f.m.evaluateAll(f.ctx)
	if x := f.findings("admin")["dns_origin|origin.example.com"]; x.Status != StatusResolved {
		t.Fatalf("resolved %+v", x)
	}
}

// TestScanTargetsOnlyVerifiedAddresses: scans are off by default; a plan
// holds only public addresses Core verified as the Server's own (never a
// private one, never something typed, never the vantage point); starting
// needs the preview's digest and every address confirmed; an address
// proven only by an interface waits for approval; ownership is checked
// again when the scan runs; a name whose DNS answer changes cannot redirect
// the scan; and every step is audited.
func TestScanTargetsOnlyVerifiedAddresses(t *testing.T) {
	f := newExposureFixture(t)
	db := f.m.DB
	conn := platform.ID()
	db.Exec(f.ctx, `INSERT INTO fw_cloudflare(id,name,token) VALUES($1,'cf','sealed')`, conn)
	db.Exec(f.ctx, `INSERT INTO fw_cloudflare_zones(connection_id,zone_id,name) VALUES($1,'z1','example.com')`, conn)
	db.Exec(f.ctx, `INSERT INTO fw_cloudflare_dns VALUES($1,'z1','r1','www.example.com','A','100.24.0.10',true,now())`, conn)
	f.collect()
	in := ScanInput{EnvironmentIDs: []string{f.env}, Profile: "custom", Ports: []int{22, 3306}, TLS: true}

	// Off by default.
	if code, _ := f.call("admin", "POST", "/api/firewall/exposure/scans/preview", in); code != 409 {
		t.Fatalf("scans are off by default: %d", code)
	}
	f.setSettings(func(s *Settings) { s.ExposureScans, s.ScanVantage = true, f.vantage })
	if code, _ := f.call("operator", "POST", "/api/firewall/exposure/scans/preview", in); code != 403 {
		t.Fatal("scanned without the right")
	}
	// A typed address, the vantage point itself and an unknown ID are
	// refused, never planned.
	typed := in
	typed.EnvironmentIDs = []string{f.env, "100.24.0.99", f.vantage}
	code, body := f.call("admin", "POST", "/api/firewall/exposure/scans/preview", typed)
	var p ScanPlan
	if code != 200 || json.Unmarshal(body, &p) != nil {
		t.Fatalf("preview %d %s", code, body)
	}
	addrs := []string{}
	for _, tg := range p.Targets {
		addrs = append(addrs, tg.Address)
		if tg.EnvironmentID != f.env {
			t.Fatalf("target %+v", tg)
		}
	}
	if strings.Join(addrs, ",") != "100.24.0.10,100.24.0.11" || len(p.Refused) != 2 || p.PortCount != 4 {
		t.Fatalf("plan %+v", p)
	}
	if !p.NeedsApproval || p.Broad {
		t.Fatalf("100.24.0.10 is proven only by its interface, so the scan waits for approval: %+v", p)
	}
	if names := p.Targets[0].Names; strings.Join(names, ",") != "www.example.com,shop.example.com" {
		t.Fatalf("TLS names %v", names)
	}
	if len(p.Notes) == 0 || !strings.Contains(strings.Join(p.Notes, " "), "interface") {
		t.Fatalf("notes %v", p.Notes)
	}

	// The digest and the confirmation.
	start := in
	start.Digest, start.Confirm = "wrong", addrs
	if code, _ := f.call("admin", "POST", "/api/firewall/exposure/scans", start); code != 409 {
		t.Fatal("started with a stale digest")
	}
	code, body = f.call("admin", "POST", "/api/firewall/exposure/scans/preview", in)
	json.Unmarshal(body, &p)
	start.Digest, start.Confirm = p.Digest, []string{"100.24.0.10"}
	if code, _ := f.call("admin", "POST", "/api/firewall/exposure/scans", start); code != 400 {
		t.Fatal("started with a target left unconfirmed")
	}
	start.Confirm = []string{"100.24.0.10", "100.24.0.11", "100.24.0.99"}
	if code, _ := f.call("admin", "POST", "/api/firewall/exposure/scans", start); code != 400 {
		t.Fatal("started with an extra address")
	}
	// The change calendar.
	f.gate = errors.New("A change freeze is on")
	start.Confirm = addrs
	if code, _ := f.call("admin", "POST", "/api/firewall/exposure/scans", start); code != 409 {
		t.Fatal("started during a freeze")
	}
	f.gate = nil
	code, body = f.call("admin", "POST", "/api/firewall/exposure/scans", start)
	var run ScanRun
	if code != 202 || json.Unmarshal(body, &run) != nil || run.State != "approval" || f.approval == nil || !f.approval.DisallowSelf || f.stepUps == 0 {
		t.Fatalf("start %d %s", code, body)
	}
	if !strings.Contains(f.approval.Description, "100.24.0.10 (web-1)") {
		t.Fatalf("the approval names the targets: %s", f.approval.Description)
	}
	if code, _ := f.call("admin", "POST", "/api/firewall/exposure/scans", start); code != 409 {
		t.Fatal("two scans at once")
	}

	// Between approval and the run: the interface address goes away, and
	// the name's DNS answer changes to another address. Neither redirects
	// the scan.
	f.mu.Lock()
	l := f.listen["agent-1"]
	l.Addresses = []agentprotocol.InterfaceAddress{{Interface: "eth1", Address: "10.0.0.5"}}
	f.listen["agent-1"] = l
	f.mu.Unlock()
	db.Exec(f.ctx, `UPDATE fw_cloudflare_dns SET content='100.24.0.99' WHERE record_id='r1'`)
	f.m.ApprovalResolved(f.ctx, approvals.Approval{ID: "approval-1", RunID: run.ID, State: "approved", Responder: "lee"})
	if len(f.launched) != 1 {
		t.Fatal("approved scan not launched")
	}
	if err := f.m.runScan(f.ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.scans) != 1 || len(f.scans[0].Targets) != 1 || f.scans[0].Targets[0].Address != "100.24.0.11" {
		t.Fatalf("scanned %+v: only the address still verified", f.scans)
	}
	for _, tg := range f.scans[0].Targets {
		for _, n := range tg.Names {
			if n == "100.24.0.99" {
				t.Fatal("a name's answer became a target")
			}
		}
	}
	code, body = f.call("viewer", "GET", "/api/firewall/exposure/scans/"+run.ID, nil)
	json.Unmarshal(body, &run)
	if code != 200 || run.State != "done" || run.Open != 2 || len(run.Results) != 2 || run.Source != "100.30.0.20" {
		t.Fatalf("scan %d %s", code, body)
	}
	// What the scan found open and is not expected is a high finding.
	if x := f.findings("admin")["unexpected_port|tcp/3306"]; x.Status != StatusOpen || x.Severity != "high" {
		t.Fatalf("scan finding %+v", x)
	}
	var actions []string
	rows, _ := db.Query(f.ctx, `SELECT action FROM audit WHERE action LIKE 'firewall.exposure.scan%' ORDER BY id`)
	for rows.Next() {
		var a string
		rows.Scan(&a)
		actions = append(actions, a)
	}
	rows.Close()
	want := "firewall.exposure.scan.request,firewall.exposure.scan.request,firewall.exposure.scan.approved,firewall.exposure.scan.start,firewall.exposure.scan.refused,firewall.exposure.scan.chunk,firewall.exposure.scan.finish"
	if strings.Join(actions, ",") != want {
		t.Fatalf("audit %v", actions)
	}
}

// TestScanKillSwitch: turning scans off stops a running scan, through the
// table, within the agent's lease.
func TestScanKillSwitch(t *testing.T) {
	f := newExposureFixture(t)
	f.collect()
	f.setSettings(func(s *Settings) { s.ExposureScans, s.ScanVantage, s.ScanApproval = true, f.vantage, "never" })
	// Only the address on the interface the agent also connects from:
	// proven both ways, no approval.
	f.mu.Lock()
	l := f.listen["agent-1"]
	l.Addresses = []agentprotocol.InterfaceAddress{{Interface: "eth0", Address: "100.24.0.11"}}
	f.listen["agent-1"] = l
	f.mu.Unlock()
	f.collect()
	in := ScanInput{EnvironmentIDs: []string{f.env}, Profile: "common"}
	_, body := f.call("admin", "POST", "/api/firewall/exposure/scans/preview", in)
	var p ScanPlan
	json.Unmarshal(body, &p)
	in.Digest, in.Confirm = p.Digest, []string{"100.24.0.11"}
	code, body := f.call("admin", "POST", "/api/firewall/exposure/scans", in)
	var run ScanRun
	if code != 202 || json.Unmarshal(body, &run) != nil || run.State != "queued" || len(f.launched) != 1 {
		t.Fatalf("start %d %s", code, body)
	}
	started := make(chan struct{})
	f.scanHook = func(ctx context.Context, _ agentprotocol.ExposureScanRequest) (agentprotocol.ExposureScanResult, error) {
		close(started)
		<-ctx.Done()
		return agentprotocol.ExposureScanResult{}, ctx.Err()
	}
	done := make(chan error, 1)
	go func() { done <- f.m.runScan(f.ctx, run.ID) }()
	<-started
	// The kill switch, as saving the settings does it.
	f.setSettings(func(s *Settings) { s.ExposureScans = false })
	f.m.stopAllScans(f.ctx, "kim")
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the scan kept running after the kill switch")
	}
	_, body = f.call("admin", "GET", "/api/firewall/exposure/scans/"+run.ID, nil)
	json.Unmarshal(body, &run)
	if run.State != "stopped" {
		t.Fatalf("state %s", run.State)
	}
	if code, _ := f.call("admin", "POST", "/api/firewall/exposure/scans/preview", in); code != 409 {
		t.Fatal("scans still accepted after the kill switch")
	}
}

func TestRoutersAndRecords(t *testing.T) {
	rs := routersOf([]map[string]any{{"Names": []any{"/shop"}, "Labels": map[string]any{
		"traefik.http.routers.shop.rule":     "Host(`shop.example.com`) || Host(`www.shop.example.com`, `x.example.com`)",
		"traefik.http.routers.shop.tls":      "true",
		"traefik.http.routers.api.rule":      "PathPrefix(`/api`)",
		"traefik.http.services.shop.loadbal": "x",
	}}, {"Names": []any{"/off"}, "Labels": map[string]any{"traefik.enable": "false", "traefik.http.routers.off.rule": "Host(`off.example.com`)"}}})
	if len(rs) != 2 || rs[1].Name != "shop" || strings.Join(rs[1].Hosts, ",") != "shop.example.com,www.shop.example.com,x.example.com" || !rs[1].TLS || len(rs[0].Hosts) != 0 {
		t.Fatalf("routers %+v", rs)
	}
	for in, ok := range map[cfRecord]bool{
		{ID: "1", Name: "a.example.com", Type: "A", Content: "100.24.0.10"}:     true,
		{ID: "2", Name: "a.example.com", Type: "A", Content: "2600:1f18::1"}:    false,
		{ID: "3", Name: "a.example.com", Type: "AAAA", Content: "2600:1f18::1"}: true,
		{ID: "4", Name: "a.example.com", Type: "CNAME", Content: "b.example"}:   false,
		{ID: "", Name: "a.example.com", Type: "A", Content: "100.24.0.10"}:      false,
		{ID: "6", Name: "a.example.com", Type: "A", Content: "not an address"}:  false,
	} {
		if _, got := cleanRecord(in); got != ok {
			t.Errorf("%+v: %v", in, got)
		}
	}
}

func FuzzHostsOfRule(f *testing.F) {
	f.Add("Host(`a.example.com`) && PathPrefix(`/x`)")
	f.Add("Host(\"a\", 'b')")
	f.Fuzz(func(t *testing.T, rule string) {
		hosts := hostsOfRule(rule)
		if len(hosts) > 20 {
			t.Fatalf("%d hosts", len(hosts))
		}
		for _, h := range hosts {
			if h == "" || len(h) > 253 {
				t.Fatalf("host %q", h)
			}
		}
	})
}

func TestExposureSettings(t *testing.T) {
	s := defaultSettings()
	if s.ExposureScans || s.ScanApproval != "broad" || s.ScanSelfApproval {
		t.Fatal("scans must be off, broad scans approved, and not by whoever started them, by default")
	}
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	for _, mut := range []func(*Settings){
		func(s *Settings) { s.ExposureScans = true },
		func(s *Settings) { s.ScanRate = 21 },
		func(s *Settings) { s.ScanConcurrency = 9 },
		func(s *Settings) { s.ScanApproval = "sometimes" },
		func(s *Settings) { s.ScanVantage = "100.24.0.10" },
		func(s *Settings) { s.CertDays = 91 },
	} {
		c := defaultSettings()
		mut(&c)
		if c.validate() == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}
