package behave

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)

func window() (time.Time, time.Time) { return t0, t0.Add(24 * time.Hour) }

func findings(res Result, detector string) []Finding {
	var out []Finding
	for _, f := range res.Findings {
		if f.Detector == detector {
			out = append(out, f)
		}
	}
	return out
}

func runAll(in Input, base Baseline) Result {
	on := map[string]bool{}
	for _, d := range Detectors {
		on[d.Name] = true
	}
	from, to := window()
	return Run(in, base, Config{On: on}, from, to)
}

// beacon is a timer: every period with a few seconds of jitter.
func beacon(host, src, dst string, port int, period time.Duration, n int) []Flow {
	var out []Flow
	for i := range n {
		jitter := time.Duration((i*7)%5) * time.Second
		out = append(out, Flow{At: t0.Add(time.Duration(i)*period + jitter), Host: host, Src: src, Dst: dst, Port: port, Proto: "tcp", Conns: 1, Process: "agentx"})
	}
	return out
}

func TestBeaconingAndNormalTraffic(t *testing.T) {
	var in Input
	in.Flows = append(in.Flows, beacon("web-1", "192.0.2.10", "198.51.100.7", 443, 5*time.Minute, 60)...)
	// Normal periodic traffic: time sync, and an update check three
	// Servers make every hour to the same address.
	in.Flows = append(in.Flows, beacon("web-1", "192.0.2.10", "203.0.113.9", 123, 64*time.Second, 300)...)
	for _, h := range []string{"web-1", "web-2", "web-3"} {
		in.Flows = append(in.Flows, beacon(h, "192.0.2."+h[4:], "203.0.113.50", 443, time.Hour, 20)...)
	}
	// Irregular browsing to a CDN.
	for i := range 40 {
		in.Flows = append(in.Flows, Flow{At: t0.Add(time.Duration(i*i*13) * time.Second), Host: "web-2", Src: "192.0.2.2", Dst: "203.0.113.80", Port: 443})
	}
	// The update check's address was reached by the three Servers during
	// the baseline: shared software.
	base := Baseline{Destinations: map[string]bool{"web-1|203.0.113.50": true, "web-2|203.0.113.50": true, "web-3|203.0.113.50": true}}
	base.CountReach()
	res := runAll(in, base)
	b := findings(res, "beaconing")
	if len(b) != 1 || b[0].Peer != "198.51.100.7" || b[0].Severity != Medium || !b[0].Capped || b[0].SchemaVersion != SchemaVersion {
		t.Fatalf("beaconing: %+v", b)
	}
	if !strings.Contains(b[0].Summary, "about every 5m") || len(b[0].Evidence) != DefaultLimits.MaxEvidence || len(b[0].Hints) == 0 || b[0].Explanation == "" {
		t.Fatalf("finding detail: %+v", b[0])
	}
}

func TestHighNeedsCorroboration(t *testing.T) {
	in := Input{Flows: beacon("web-1", "192.0.2.10", "198.51.100.7", 443, 5*time.Minute, 60)}
	// Without a baseline nothing corroborates: timing alone stays medium.
	if b := findings(runAll(in, Baseline{}), "beaconing"); b[0].Severity != Medium || len(b[0].Corroborated) != 0 {
		t.Fatalf("uncorroborated: %+v", b[0])
	}
	// A learned baseline where neither the destination nor the process
	// was seen: two other kinds of evidence make it high.
	base := Baseline{Days: 14, Destinations: map[string]bool{"web-1|203.0.113.9": true}, Processes: map[string]bool{"web-1|nginx": true}}
	b := findings(runAll(in, base), "beaconing")
	if b[0].Severity != High || !slices.Equal(b[0].Corroborated, []string{KindDestination, KindProcess}) {
		t.Fatalf("corroborated: %+v", b[0])
	}
	// One other kind is not enough.
	base.Processes["web-1|agentx"] = true
	if b := findings(runAll(in, base), "beaconing"); b[0].Severity != Medium {
		t.Fatalf("one signal raised it: %+v", b[0])
	}
}

func TestDNSDetectors(t *testing.T) {
	var in Input
	at := t0.Add(time.Hour)
	q := func(c, name, rcode string, blocked bool) {
		at = at.Add(10 * time.Second)
		in.DNS = append(in.DNS, DNS{At: at, Host: "dns-1", Client: c, Name: name, RCode: rcode, Blocked: blocked})
	}
	for _, n := range []string{"xk7qzv9bt2mwpl.com", "q8zr4kxvtm2pw9.net", "vb7xq2kzt9wmpr.org", "plmn8x2q7vkzrt.com"} {
		q("192.0.2.20", n, "NXDOMAIN", false)
	}
	// CDN-style random subdomains under a fixed name, from one client, and
	// ordinary names.
	for i := range 10 {
		q("192.0.2.21", fmt.Sprintf("d%02dx9k2q8z7w6v5.cdn.example.com", i), "NOERROR", false)
		q("192.0.2.21", "www.example.org", "NOERROR", false)
	}
	for i := range 30 {
		rc := "NOERROR"
		if i < 25 {
			rc = "NXDOMAIN"
		}
		q("192.0.2.22", fmt.Sprintf("host%d.corp.example", i), rc, false)
	}
	for i := range 60 {
		q("192.0.2.23", fmt.Sprintf("%040x.t.example.net", i*7919), "NOERROR", false)
	}
	for i := range 12 {
		q("192.0.2.24", fmt.Sprintf("tracker%d.example.com", i%4), "NOERROR", true)
	}
	q("192.0.2.25", "odd.zzzz", "NOERROR", false)
	res := runAll(in, Baseline{})
	if d := findings(res, "dns-dga"); len(d) != 1 || d[0].Subject != "192.0.2.20" || d[0].Count != 4 {
		t.Fatalf("dga: %+v", d)
	}
	if d := findings(res, "dns-nxdomain"); len(d) != 1 || d[0].Subject != "192.0.2.22" || d[0].Count != 25 {
		t.Fatalf("nxdomain: %+v", d)
	}
	if d := findings(res, "dns-tunnel"); len(d) != 1 || d[0].Subject != "192.0.2.23" || d[0].Peer != "example.net" {
		t.Fatalf("tunnel: %+v", d)
	}
	if d := findings(res, "dns-blocked"); len(d) != 1 || d[0].Subject != "192.0.2.24" || !strings.Contains(d[0].Summary, "12 blocked lookups of 4 names") {
		t.Fatalf("blocked: %+v", d)
	}
	if d := findings(res, "dns-rare-tld"); len(d) != 1 || d[0].Peer != ".zzzz" {
		t.Fatalf("rare tld: %+v", d)
	}
	// Exclusions drop a client's or a domain's findings.
	from, to := window()
	on := map[string]bool{"dns-tunnel": true, "dns-dga": true}
	nets, _ := ParseNetworks([]string{"192.0.2.20"})
	res = Run(in, Baseline{}, Config{On: on, Exclude: Exclusions{Networks: nets, Domains: []string{"example.net"}}}, from, to)
	if len(res.Findings) != 0 {
		t.Fatalf("exclusions: %+v", res.Findings)
	}
}

func TestScanningAuthCloudSyslogTLS(t *testing.T) {
	var in Input
	for p := 1; p <= 30; p++ {
		in.Flows = append(in.Flows, Flow{At: t0.Add(time.Duration(p) * time.Second), Host: "web-1", Src: "198.51.100.99", Dst: "192.0.2.10", Port: p})
	}
	for i := range 6 {
		in.Auth = append(in.Auth, Auth{At: t0.Add(time.Duration(i) * time.Minute), Host: "web-1", User: "deploy", Source: "198.51.100.5"})
	}
	in.Auth = append(in.Auth, Auth{At: t0.Add(7 * time.Minute), Host: "web-1", User: "deploy", Source: "198.51.100.5", OK: true})
	for i, u := range []string{"admin", "root", "deploy", "backup", "git", "www"} {
		in.Auth = append(in.Auth, Auth{At: t0.Add(time.Duration(i) * time.Second), Host: "web-2", User: u, Source: "198.51.100.6"})
	}
	in.Cloud = append(in.Cloud, Cloud{At: t0, Account: "123456789012", Actor: "root", Root: true, Action: "CreateAccessKey"},
		Cloud{At: t0, Account: "123456789012", Actor: "arn:example:user/ops", Action: "ConsoleLogin", MFA: "no"},
		Cloud{At: t0, Account: "123456789012", Actor: "arn:example:user/ci", Action: "StopLogging"})
	for i := range 3 {
		in.Syslog = append(in.Syslog, Syslog{At: t0.Add(time.Duration(i) * time.Minute), Host: "web-1", Program: "kernel", Message: "nginx[812]: segfault at 0 ip 0000 sp 0000 error 4"})
	}
	in.Certs = append(in.Certs, Cert{At: t0, Host: "zeek", Server: "198.51.100.40", Name: "login.example.com", Subject: "CN=login", Issuer: "CN=login",
		NotBefore: t0.Add(-time.Hour), NotAfter: t0.Add(24 * time.Hour)})
	res := runAll(in, Baseline{})
	if s := findings(res, "scanning"); len(s) != 1 || s[0].Subject != "198.51.100.99" || s[0].Severity != Medium {
		t.Fatalf("scanning: %+v", s)
	}
	if a := findings(res, "auth-fail-success"); len(a) != 1 || a[0].Peer != "deploy" || len(a[0].Evidence) != 7 {
		t.Fatalf("fail then success: %+v", a)
	}
	if a := findings(res, "auth-spray"); len(a) != 1 || a[0].Subject != "198.51.100.6" {
		t.Fatalf("spray: %+v", a)
	}
	c := findings(res, "cloud-audit")
	if len(c) != 3 || c[0].Severity != High || c[0].Subject != "root" {
		t.Fatalf("cloud: %+v", c)
	}
	if s := findings(res, "syslog-crash"); len(s) != 1 || s[0].Peer != "nginx" {
		t.Fatalf("crash: %+v", s)
	}
	if s := findings(res, "tls-odd-cert"); len(s) != 1 || !strings.Contains(s[0].Summary, "self-signed, valid for under 3 days") {
		t.Fatalf("tls: %+v", s)
	}
	// No timing or volume finding is high without corroboration.
	for _, f := range res.Findings {
		if d, _ := Lookup(f.Detector); d.Volume && (f.Severity == High || !f.Capped) {
			t.Fatalf("cap not enforced: %+v", f)
		}
	}
}

func TestExfiltrationBaselineAndWarmup(t *testing.T) {
	in := Input{Flows: []Flow{{At: t0.Add(time.Hour), Host: "db-1", Dst: "198.51.100.200", Port: 443, BytesOut: 600 << 20}}}
	usual := []int64{}
	for i := range 14 {
		usual = append(usual, int64(10+i%3)<<20)
	}
	res := runAll(in, Baseline{Days: 14, OutBytes: map[string][]int64{"db-1": usual}})
	if e := findings(res, "exfiltration"); len(e) != 1 || e[0].Severity != Medium || !e[0].Capped {
		t.Fatalf("exfiltration: %+v", e)
	}
	// While the baseline is being learned the detector says so and finds
	// nothing.
	res = runAll(in, Baseline{Days: 2, OutBytes: map[string][]int64{"db-1": usual[:2]}})
	if len(findings(res, "exfiltration")) != 0 || stateOf(res, "exfiltration") != "warming" || stateOf(res, "auth-new-source") != "no_data" {
		t.Fatalf("warm-up: %+v", res.Detectors)
	}
	// Default config runs only the default detectors.
	from, to := window()
	res = Run(in, Baseline{}, Config{}, from, to)
	if stateOf(res, "dns-rare-tld") != "off" || stateOf(res, "syslog-privilege") != "off" || stateOf(res, "beaconing") == "off" {
		t.Fatalf("defaults: %+v", res.Detectors)
	}
}

func stateOf(res Result, name string) string {
	for _, d := range res.Detectors {
		if d.Detector == name {
			return d.State
		}
	}
	return ""
}

func TestHostileInputIsBounded(t *testing.T) {
	var in Input
	evil := "\x1b[31m<script>alert(1)</script>\u202e" + strings.Repeat("a", 10000)
	for i := range 5000 {
		in.Flows = append(in.Flows, Flow{At: t0.Add(time.Duration(i) * time.Second), Host: "h", Src: "198.51.100.1", Dst: fmt.Sprintf("10.%d.%d.%d", i/65536, i/256%256, i%256), Port: i % 65536})
		in.DNS = append(in.DNS, DNS{At: t0, Client: evil, Name: evil, RCode: "NXDOMAIN"})
	}
	from, to := window()
	res := Run(in, Baseline{}, Config{On: map[string]bool{"scanning": true, "beaconing": true, "dns-nxdomain": true}, Limits: Limits{MaxKeys: 100, MaxPerKey: 50}}, from, to)
	if !res.Truncated {
		t.Fatal("bounds not reported")
	}
	for _, f := range res.Findings {
		if len(f.Subject) > 255 || strings.ContainsAny(f.Subject+f.Summary, "\x1b\u202e") {
			t.Fatalf("unclean: %q", f.Subject)
		}
	}
	if c := Clean("a\x00b\nc\u200bd"+strings.Repeat("é", 300), 20); strings.ContainsAny(c, "\x00\n\u200b") || len(c) > 20 {
		t.Fatalf("clean: %q", c)
	}
	var html bytes.Buffer
	_ = WriteHTML(&html, Result{Findings: []Finding{{Subject: "<script>", Title: "x"}}}, nil)
	if strings.Contains(html.String(), "<script>") {
		t.Fatal("HTML not escaped")
	}
}

func TestExportSchemaIsStable(t *testing.T) {
	if strings.Join(CSVHeader, ",") != "schema_version,detector,title,technique,severity,capped,corroborated,score,host,subject,peer,from,to,count,summary" {
		t.Fatal("CSV columns changed: add new ones at the end and raise SchemaVersion only for meaning changes")
	}
	res := runAll(Input{Flows: beacon("web-1", "192.0.2.10", "198.51.100.7", 443, 5*time.Minute, 60)}, Baseline{})
	var buf bytes.Buffer
	if err := WriteJSON(&buf, res); err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	_ = json.Unmarshal(buf.Bytes(), &raw)
	f := raw["findings"].([]any)[0].(map[string]any)
	for _, k := range []string{"schema_version", "key", "detector", "title", "technique", "kind", "severity", "capped", "corroborated", "score", "host", "subject", "summary", "explanation", "hints", "cannotSee", "from", "to", "count", "evidence"} {
		if _, ok := f[k]; !ok {
			t.Fatalf("finding JSON lacks %s", k)
		}
	}
	buf.Reset()
	_ = WriteCSV(&buf, []Finding{{Detector: "x", Summary: "=HYPERLINK(1)"}})
	if !strings.Contains(buf.String(), "'=HYPERLINK") {
		t.Fatal("formula not neutralised")
	}
}

func TestReadPathFormats(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var conn strings.Builder
	conn.WriteString("#separator \\x09\n#path\tconn\n#fields\tts\tuid\tid.orig_h\tid.orig_p\tid.resp_h\tid.resp_p\tproto\torig_bytes\tresp_bytes\n")
	for i := range 60 {
		fmt.Fprintf(&conn, "%d.5\tC%d\t192.0.2.10\t5000%d\t198.51.100.7\t443\ttcp\t300\t1200\n", t0.Unix()+int64(i*300), i, i%10)
	}
	write("conn.log", conn.String())
	write("dns.log", "#separator \\x09\n#path\tdns\n#fields\tts\tid.orig_h\tquery\trcode_name\n"+fmt.Sprintf("%d\t192.0.2.20\texample.com\tNOERROR\n", t0.Unix()))
	write("pihole.log", "Dec 17 10:00:01 dns-1 dnsmasq[12]: query[A] ads.example.com from 192.0.2.30\nDec 17 10:00:01 dns-1 dnsmasq[12]: gravity blocked ads.example.com is 0.0.0.0\n"+
		"Dec 17 10:00:02 dns-1 dnsmasq[12]: query[A] nope.example.com from 192.0.2.30\nDec 17 10:00:02 dns-1 dnsmasq[12]: reply nope.example.com is NXDOMAIN\n")
	write("auth.log", "Dec 17 11:00:00 web-1 sshd[99]: Failed password for invalid user admin from 198.51.100.5 port 4000 ssh2\n"+
		"Dec 17 11:00:05 web-1 sshd[99]: Accepted publickey for deploy from 198.51.100.6 port 4001 ssh2\n"+strings.Repeat("x", MaxLine+10)+"\nDec 17 11:00:06 web-1 cron[1]: ok\n")
	write("journal.json", `{"__REALTIME_TIMESTAMP":"`+fmt.Sprint(t0.UnixMicro())+`","_HOSTNAME":"web-2","SYSLOG_IDENTIFIER":"sshd","MESSAGE":"Failed password for root from 198.51.100.9 port 1 ssh2"}`+"\n")
	write("trail.json", `{"Records":[{"eventTime":"2026-12-18T01:00:00Z","eventName":"ConsoleLogin","sourceIPAddress":"198.51.100.3","recipientAccountId":"123456789012","userIdentity":{"type":"Root","arn":"arn:example:root"},"additionalEventData":{"MFAUsed":"No"}}]}`)
	write("notes.txt", "nothing to see\n")
	in, sources, full, err := ReadPath(dir, t0.Add(time.Hour))
	if err != nil || full {
		t.Fatal(err, full)
	}
	formats := map[string]string{}
	for _, s := range sources {
		formats[filepath.Base(s.Path)] = s.Format
	}
	if formats["conn.log"] != "zeek" || formats["pihole.log"] != "dnsmasq" || formats["auth.log"] != "syslog" || formats["journal.json"] != "journal" || formats["trail.json"] != "cloudtrail" || formats["notes.txt"] != "unknown" {
		t.Fatalf("formats: %v", formats)
	}
	if len(in.Flows) != 60 || in.Flows[0].Port != 443 || in.Flows[0].BytesOut != 300 {
		t.Fatalf("flows: %d %+v", len(in.Flows), in.Flows[0])
	}
	if len(in.DNS) != 3 || !in.DNS[1].Blocked || in.DNS[2].RCode != "NXDOMAIN" || in.DNS[1].At.Year() != 2026 {
		t.Fatalf("dns: %+v", in.DNS)
	}
	if len(in.Auth) != 3 || in.Auth[0].User != "admin" || in.Auth[0].OK || !in.Auth[1].OK || in.Auth[2].Host != "web-2" {
		t.Fatalf("auth: %+v", in.Auth)
	}
	if len(in.Cloud) != 1 || !in.Cloud[0].Root || in.Cloud[0].MFA != "no" {
		t.Fatalf("cloud: %+v", in.Cloud)
	}
	// The same detectors run over what was read.
	lo, hi := Span(in)
	w, base := Split(in, lo, hi.Add(time.Nanosecond))
	res := Run(w, base, Config{}, lo, hi)
	if len(findings(res, "beaconing")) != 1 || len(findings(res, "cloud-audit")) != 1 {
		t.Fatalf("offline findings: %+v", res.Findings)
	}
}

func TestSplitBuildsBaseline(t *testing.T) {
	var in Input
	for d := range 10 {
		in.Flows = append(in.Flows, Flow{At: t0.AddDate(0, 0, -10+d), Host: "db-1", Dst: "203.0.113.5", BytesOut: 10 << 20, Process: "pg"})
		in.Auth = append(in.Auth, Auth{At: t0.AddDate(0, 0, -10+d), User: "Deploy", Source: "192.0.2.7", OK: true})
	}
	in.Flows = append(in.Flows, Flow{At: t0.Add(time.Hour), Host: "db-1", Dst: "198.51.100.9", BytesOut: 900 << 20})
	w, b := Split(in, t0, t0.AddDate(1, 0, 0))
	if b.Days != 10 || len(b.OutBytes["db-1"]) != 10 || !b.Destinations["db-1|203.0.113.5"] || !b.AuthSources["deploy"]["192.0.2.7"] || len(w.Flows) != 1 {
		t.Fatalf("baseline: %+v", b)
	}
	res := Run(w, b, Config{BaselineDays: 14}, t0, t0.Add(24*time.Hour))
	if len(findings(res, "exfiltration")) != 1 {
		t.Fatalf("exfiltration after split: %+v", res)
	}
}
