package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/idsrules"
)

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadIDS(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 10, 10, 30, 0, 0, time.UTC)
	eveDir := filepath.Join(root, filepath.FromSlash(agentprotocol.IDSSuricataLogDir))
	zeekDir := filepath.Join(root, filepath.FromSlash(agentprotocol.IDSZeekLogDir))
	cur := filepath.Join(eveDir, "eve-20261210-10.json")
	writeLines(t, cur, `{"timestamp":"2026-12-10T10:00:00.000000+0000","event_type":"stats","stats":{"detect":{"engines":[{"rules_loaded":100,"rules_failed":0}]}}}`)
	writeLines(t, filepath.Join(zeekDir, "dns.log"), `{"ts":1796896800.0,"id.orig_h":"10.0.0.5","id.resp_h":"1.1.1.1","id.resp_p":53,"query":"old.example","rcode_name":"NOERROR"}`)
	// An old rotated file, already read, and a link that must survive.
	old := filepath.Join(eveDir, "eve-20261208-09.json")
	writeLines(t, old, `{}`)
	_ = os.Chtimes(old, now.Add(-48*time.Hour), now.Add(-48*time.Hour))
	outside := filepath.Join(t.TempDir(), "keep.json")
	writeLines(t, outside, `{}`)
	_ = os.Symlink(outside, filepath.Join(eveDir, "eve-20261207-09.json"))

	h := idsSources{root: root, now: func() time.Time { return now }, local: map[netip.Addr]bool{netip.MustParseAddr("203.0.113.7"): true},
		containers: func(context.Context) ([]idsContainer, error) {
			return []idsContainer{
				{ID: "a", Name: "wmi-suricata", Image: "jasonish/suricata:8.0.8@sha256:abc", State: "running", Command: "/docker-entrypoint.sh -i eth0 --af-packet"},
				{ID: "b", Name: "web", Image: "nginx:1", State: "running"},
			}, nil
		}}
	in := agentprotocol.IDSReadRequest{Flows: true, Records: true, Packets: true}

	// The first read starts at the end and reads nothing old.
	r := readIDS(context.Background(), h, in)
	if r.State != agentprotocol.IDSOK || len(r.Alerts) != 0 || len(r.Records) != 0 {
		t.Fatalf("first read: %+v", r)
	}
	if !strings.HasPrefix(r.Cursors["suricata"], "eve|eve-20261210-10.json|") || !strings.HasPrefix(r.Cursors["zeek.dns"], "zeek|dns.log|") {
		t.Fatalf("cursors: %v", r.Cursors)
	}
	if r.Engines[0].Mode != agentprotocol.IDSModeIDS || r.Engines[0].Interface != "eth0" || r.Engines[0].State != agentprotocol.IDSRunning {
		t.Fatalf("engine: %+v", r.Engines[0])
	}
	if r.Engines[1].Engine != agentprotocol.IDSZeek || r.Engines[1].State != agentprotocol.IDSAbsent {
		t.Fatalf("zeek: %+v", r.Engines[1])
	}

	big := make([]byte, agentprotocol.MaxIDSPacketBytes+100)
	pkt := base64.StdEncoding.EncodeToString(big)
	writeLines(t, cur,
		`{"timestamp":"2026-12-10T10:01:00.000000+0000","event_type":"alert","flow_id":7,"src_ip":"198.51.100.9","src_port":4444,"dest_ip":"203.0.113.7","dest_port":22,"proto":"TCP","alert":{"gid":1,"signature_id":2001219,"rev":20,"signature":"ET SCAN Potential SSH Scan","category":"Attempted Information Leak","severity":2},"packet":"`+pkt+`","packet_info":{"linktype":1}}`,
		`{"timestamp":"2026-12-10T10:02:00.000000+0000","event_type":"flow","src_ip":"203.0.113.7","src_port":50000,"dest_ip":"93.184.216.34","dest_port":443,"proto":"TCP","flow":{"pkts_toserver":10,"pkts_toclient":12,"bytes_toserver":1000,"bytes_toclient":9000,"end":"2026-12-10T10:02:30.000000+0000"}}`,
		`{"timestamp":"2026-12-10T10:03:00.000000+0000","event_type":"dns","src_ip":"1.1.1.1","src_port":53,"dest_ip":"203.0.113.7","dest_port":5353,"proto":"UDP","dns":{"version":3,"type":"response","rcode":"NXDOMAIN","queries":[{"rrname":"Abc123.Example.","rrtype":"A"}]}}`,
		`{"timestamp":"2026-12-10T10:04:00.000000+0000","event_type":"tls","src_ip":"203.0.113.7","src_port":50001,"dest_ip":"93.184.216.34","dest_port":443,"proto":"TCP","tls":{"sni":"example.com","ja3":{"hash":"e7d705a3286e19ea42f587b344ee6865"},"ja4":"t13d1516h2_8daaf6152771_02713d6af862"}}`,
		`{"timestamp":"2026-12-10T10:05:00.000000+0000","event_type":"http","src_ip":"198.51.100.9","dest_ip":"203.0.113.7","dest_port":80,"proto":"TCP","http":{"hostname":"bad host;rm","http_method":"GET","status":404,"url":"/secret?token=x"}}`,
		`not json`,
	)
	writeLines(t, filepath.Join(zeekDir, "ssl.log"), `{"ts":1796896900.5,"id.orig_h":"10.0.0.5","id.resp_h":"93.184.216.34","id.resp_p":443,"server_name":"example.org","ja3":"<script>"}`)
	writeLines(t, filepath.Join(zeekDir, "dns.log"), `{"ts":1796896950.0,"id.orig_h":"10.0.0.5","id.resp_h":"1.1.1.1","id.resp_p":53,"query":"new.example","qtype_name":"AAAA","rcode_name":"NXDOMAIN"}`)

	in.Cursors = r.Cursors
	r = readIDS(context.Background(), h, in)
	if len(r.Alerts) != 1 {
		t.Fatalf("alerts: %+v", r.Alerts)
	}
	a := r.Alerts[0]
	if a.SID != 2001219 || a.SrcIP != "198.51.100.9" || a.DstPort != 22 || a.Proto != "tcp" || a.Severity != 2 {
		t.Fatalf("alert: %+v", a)
	}
	if len(a.Packet) != agentprotocol.MaxIDSPacketBytes || a.PacketLength != len(big) || a.LinkType != 1 {
		t.Fatalf("packet cut: %d of %d", len(a.Packet), a.PacketLength)
	}
	if len(r.Flows) != 1 || r.Flows[0].Direction != agentprotocol.FlowOut || r.Flows[0].BytesOut != 1000 || r.Flows[0].BytesIn != 9000 || r.Flows[0].Remote != "93.184.216.34" {
		t.Fatalf("flows: %+v", r.Flows)
	}
	kinds := map[string]agentprotocol.IDSRecord{}
	for _, rec := range r.Records {
		kinds[rec.Engine+"/"+rec.Kind] = rec
	}
	if d := kinds["suricata/dns"]; d.Name != "abc123.example" || d.RCode != "NXDOMAIN" || d.Client != "203.0.113.7" || d.Server != "1.1.1.1" || d.QType != "A" {
		t.Fatalf("dns v3: %+v", d)
	}
	if tl := kinds["suricata/tls"]; tl.JA3 != "e7d705a3286e19ea42f587b344ee6865" || tl.JA4 != "t13d1516h2_8daaf6152771_02713d6af862" || tl.Name != "example.com" {
		t.Fatalf("tls: %+v", tl)
	}
	if hp := kinds["suricata/http"]; hp.Name != "" || hp.Method != "GET" || hp.Status != 404 {
		t.Fatalf("http keeps only a clean host: %+v", hp)
	}
	if z := kinds["zeek/tls"]; z.JA3 != "" || z.Name != "example.org" {
		t.Fatalf("zeek ssl: %+v", z)
	}
	if z := kinds["zeek/dns"]; z.Name != "new.example" || z.QType != "AAAA" {
		t.Fatalf("zeek dns read from the cursor only: %+v", z)
	}
	if r.Unparsed != 1 || r.Engines[0].RulesLoaded != 0 && r.Engines[0].RulesLoaded != 100 {
		t.Fatalf("unparsed %d", r.Unparsed)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the old rotated file was not pruned")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("a link's target was removed")
	}

	// Without packets asked for, none are sent.
	in.Cursors, in.Packets = r.Cursors, false
	writeLines(t, cur, `{"timestamp":"2026-12-10T10:06:00.000000+0000","event_type":"alert","src_ip":"198.51.100.9","dest_ip":"203.0.113.7","proto":"TCP","alert":{"signature_id":1,"signature":"x","severity":1},"packet":"`+base64.StdEncoding.EncodeToString([]byte("abc"))+`"}`)
	r = readIDS(context.Background(), h, in)
	if len(r.Alerts) != 1 || r.Alerts[0].Packet != nil {
		t.Fatalf("packet sent unasked: %+v", r.Alerts)
	}

	// A new hourly file is followed after the current one.
	next := filepath.Join(eveDir, "eve-20261210-11.json")
	writeLines(t, next, `{"timestamp":"2026-12-10T11:00:00.000000+0000","event_type":"alert","src_ip":"198.51.100.9","dest_ip":"203.0.113.7","proto":"TCP","alert":{"signature_id":2,"signature":"y","severity":3}}`)
	in.Cursors = r.Cursors
	r = readIDS(context.Background(), h, in)
	if len(r.Alerts) != 1 || r.Alerts[0].SID != 2 || !strings.Contains(r.Cursors["suricata"], "eve-20261210-11.json") {
		t.Fatalf("rotation: %+v %v", r.Alerts, r.Cursors)
	}

	// Without a host root nothing is read.
	if r := readIDS(context.Background(), idsSources{now: time.Now}, in); r.State != agentprotocol.IDSUnavailable {
		t.Fatalf("no host root: %s", r.State)
	}
}

func TestSuricataMode(t *testing.T) {
	for cmd, want := range map[string]string{
		"suricata -i eth0":                         agentprotocol.IDSModeIDS,
		"suricata --af-packet=eth0":                agentprotocol.IDSModeIDS,
		"suricata -q 0":                            agentprotocol.IDSModeInline,
		"suricata --nfqueue=1":                     agentprotocol.IDSModeInline,
		"suricata --set af-packet.0.copy-mode=ips": agentprotocol.IDSModeInline,
	} {
		if got := suricataMode(cmd); got != want {
			t.Errorf("%q: %s, want %s", cmd, got, want)
		}
	}
}

func TestSampleAlertsKeepsSevere(t *testing.T) {
	var list []agentprotocol.IDSAlert
	for i := 0; i < 2000; i++ {
		sev := 3
		if i%100 == 0 {
			sev = 1
		}
		list = append(list, agentprotocol.IDSAlert{Severity: sev, SID: int64(i)})
	}
	out, dropped := sampleAlerts(list, agentprotocol.MaxIDSAlerts)
	if len(out) != agentprotocol.MaxIDSAlerts || dropped != 1500 {
		t.Fatalf("%d kept, %d dropped", len(out), dropped)
	}
	n := 0
	for _, a := range out {
		if a.Severity == 1 {
			n++
		}
	}
	if n != 20 {
		t.Fatalf("severe alerts kept: %d", n)
	}
}

// fakeIDS is Suricata and its files in memory.
type fakeIDS struct {
	mu        sync.Mutex
	files     map[string]string
	rules     []byte
	running   bool
	mode      string
	loaded    int
	failUpd   bool
	reloads   int
	updates   []bool
	writeFail bool
}

func (f *fakeIDS) ReadFiles() (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.files == nil {
		return nil, nil
	}
	out := map[string]string{}
	for k, v := range f.files {
		out[k] = v
	}
	return out, nil
}

func (f *fakeIDS) WriteFiles(files map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeFail {
		return errors.New("disk full")
	}
	f.files = files
	return nil
}

func (f *fakeIDS) ReadRules() ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rules, f.rules != nil, nil
}

func (f *fakeIDS) WriteRules(b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rules = append([]byte(nil), b...)
	return nil
}

func (f *fakeIDS) Update(_ context.Context, sources bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, sources)
	if f.failUpd {
		return errors.New("rule parse error")
	}
	f.rules = []byte("merged " + f.files[idsrules.FileDisable])
	return nil
}

func (f *fakeIDS) Reload(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reloads++
	return nil
}

func (f *fakeIDS) Health(context.Context) (agentprotocol.IDSEngine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := agentprotocol.IDSEngine{Engine: agentprotocol.IDSSuricata, State: agentprotocol.IDSStopped, Mode: f.mode, RulesLoaded: f.loaded}
	if f.running {
		h.State = agentprotocol.IDSRunning
	}
	return h, nil
}

func newIDSManager(t *testing.T, eng *fakeIDS, clk *fakeClock, dir string) *idsManager {
	t.Helper()
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "ids")
	}
	return &idsManager{files: &fwManager{dir: dir}, eng: eng, now: clk.now, after: clk.after,
		writable: func() (bool, string) { return true, "" }, reach: func(context.Context) error { return nil }}
}

func idsRequest(t *testing.T, id string, rs idsrules.Ruleset, prev string) agentprotocol.IDSApplyRequest {
	t.Helper()
	n, err := idsrules.Normalize(rs)
	if err != nil {
		t.Fatal(err)
	}
	return agentprotocol.IDSApplyRequest{ChangeID: id, Ruleset: n, FilesDigest: idsrules.FilesDigest(idsrules.Render(n)), PreviousDigest: prev, WindowSeconds: 120}
}

func TestIDSApplyConfirmRollback(t *testing.T) {
	ctx := context.Background()
	clk := &fakeClock{t: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)}
	eng := &fakeIDS{running: true, mode: agentprotocol.IDSModeIDS, loaded: 40000, rules: []byte("original")}
	m := newIDSManager(t, eng, clk, "")
	rs := idsrules.Ruleset{DisabledGroups: []string{"emerging-voip"}, Disabled: []int64{2010935}}

	// Refused when the digest differs from the preview.
	bad := idsRequest(t, "c1", rs, idsrules.DigestAbsent)
	bad.FilesDigest = "0000"
	if r := m.apply(ctx, bad); r.State != agentprotocol.ApplyRefused {
		t.Fatalf("digest mismatch: %+v", r)
	}
	// Refused inline: a rule could drop traffic.
	eng.mode = agentprotocol.IDSModeInline
	if r := m.apply(ctx, idsRequest(t, "c1", rs, idsrules.DigestAbsent)); r.State != agentprotocol.ApplyRefused || !strings.Contains(r.Message, "inline") {
		t.Fatalf("inline: %+v", r)
	}
	eng.mode = agentprotocol.IDSModeIDS
	// Refused when the files changed since the preview.
	if r := m.apply(ctx, idsRequest(t, "c1", rs, "abcd")); r.State != agentprotocol.ApplyRefused {
		t.Fatalf("stale preview: %+v", r)
	}

	// Applied, then rolled back when nobody confirms.
	r := m.apply(ctx, idsRequest(t, "c1", rs, idsrules.DigestAbsent))
	if r.State != agentprotocol.ApplyApplied || eng.files == nil || eng.reloads != 1 {
		t.Fatalf("apply: %+v", r)
	}
	if st := m.state(ctx); st.Pending == nil || st.Ruleset == nil {
		t.Fatalf("state while pending: %+v", st)
	}
	if r := m.apply(ctx, idsRequest(t, "c2", rs, idsrules.DigestAbsent)); r.State != agentprotocol.ApplyBusy {
		t.Fatalf("second change: %+v", r)
	}
	clk.advance(121 * time.Second)
	if eng.files != nil || string(eng.rules) != "original" {
		t.Fatalf("not rolled back: %v %q", eng.files, eng.rules)
	}
	if s := m.settled("c1"); s.State != agentprotocol.ChangeRolledBack {
		t.Fatalf("settled: %+v", s)
	}
	if c := m.confirm(ctx, "c1"); c.State != agentprotocol.ChangeRolledBack {
		t.Fatalf("late confirm: %+v", c)
	}

	// Applied and confirmed; Core sees the digest and the rule set.
	r = m.apply(ctx, idsRequest(t, "c3", rs, idsrules.DigestAbsent))
	if r.State != agentprotocol.ApplyApplied {
		t.Fatalf("apply c3: %+v", r)
	}
	// Confirmation needs a new connection to Core.
	m.reach = func(context.Context) error { return errors.New("timeout") }
	if c := m.confirm(ctx, "c3"); c.State != agentprotocol.ChangeFailed {
		t.Fatalf("confirm without Core: %+v", c)
	}
	m.reach = func(context.Context) error { return nil }
	if c := m.confirm(ctx, "c3"); c.State != agentprotocol.ChangeConfirmed {
		t.Fatalf("confirm: %+v", c)
	}
	clk.advance(time.Hour)
	if eng.files == nil {
		t.Fatal("a confirmed change was rolled back")
	}
	st := m.state(ctx)
	if st.Digest != r.Digest || st.Ruleset == nil || st.Pending != nil {
		t.Fatalf("state: %+v", st)
	}

	// A file edited outside WeManageIt reads as foreign.
	eng.files[idsrules.FileCustom] += "alert ip any any -> any any (sid:1;)\n"
	if st := m.state(ctx); st.Digest != idsrules.DigestForeign {
		t.Fatalf("foreign: %s", st.Digest)
	}
}

func TestIDSApplyFailureRestores(t *testing.T) {
	ctx := context.Background()
	clk := &fakeClock{t: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)}
	eng := &fakeIDS{running: true, mode: agentprotocol.IDSModeIDS, loaded: 10, rules: []byte("original"), failUpd: true}
	m := newIDSManager(t, eng, clk, "")
	r := m.apply(ctx, idsRequest(t, "c1", idsrules.Ruleset{Disabled: []int64{1}}, idsrules.DigestAbsent))
	if r.State != agentprotocol.ApplyFailed || eng.files != nil || string(eng.rules) != "original" {
		t.Fatalf("failure: %+v %v %q", r, eng.files, eng.rules)
	}
	// Without -ids-manage nothing is changed.
	m.writable = func() (bool, string) { return false, "Restart the agent with -ids-manage" }
	if r := m.apply(ctx, idsRequest(t, "c2", idsrules.Ruleset{}, idsrules.DigestAbsent)); r.State != agentprotocol.ApplyUnavailable {
		t.Fatalf("unavailable: %+v", r)
	}
}

func TestIDSRecoverAfterRestart(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "ids")
	clk := &fakeClock{t: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)}
	eng := &fakeIDS{running: true, mode: agentprotocol.IDSModeIDS, loaded: 10, rules: []byte("original")}
	m := newIDSManager(t, eng, clk, dir)
	if r := m.apply(ctx, idsRequest(t, "c1", idsrules.Ruleset{Disabled: []int64{1}}, idsrules.DigestAbsent)); r.State != agentprotocol.ApplyApplied {
		t.Fatalf("apply: %+v", r)
	}
	// The agent restarts after the window ended: the change is undone at start.
	clk2 := &fakeClock{t: clk.t.Add(10 * time.Minute)}
	m2 := newIDSManager(t, eng, clk2, dir)
	m2.recover(ctx)
	if eng.files != nil || string(eng.rules) != "original" {
		t.Fatal("not restored at start")
	}
	// A damaged pending file is not trusted: WeManageIt's files are removed.
	if r := m2.apply(ctx, idsRequest(t, "c2", idsrules.Ruleset{Disabled: []int64{1}}, idsrules.DigestAbsent)); r.State != agentprotocol.ApplyApplied {
		t.Fatalf("apply c2: %+v", r)
	}
	b, _ := os.ReadFile(filepath.Join(dir, fwPendingFile))
	_ = os.WriteFile(filepath.Join(dir, fwPendingFile), []byte(strings.Replace(string(b), `"window":120`, `"window":3600`, 1)), 0o600)
	m3 := newIDSManager(t, eng, clk2, dir)
	m3.recover(ctx)
	if eng.files != nil {
		t.Fatal("a damaged pending file was trusted")
	}
}
