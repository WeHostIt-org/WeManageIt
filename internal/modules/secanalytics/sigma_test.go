package secanalytics

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sigmaFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "sigma", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSigmaConversion converts the fixtures into the rules they mean.
func TestSigmaConversion(t *testing.T) {
	res, err := ConvertSigma(sigmaFixture(t, "linux_ssh_keywords.yml"))
	if err != nil {
		t.Fatal(err)
	}
	r := res.Rule
	if r.Definition.Source != "logs" || r.Definition.Kind != "match" || r.Severity != "medium" || r.Origin != "sigma" || r.SigmaID == "" || r.Author != "WeManageIt tests" {
		t.Fatalf("rule %+v", r)
	}
	if r.Definition.Where != `"unexpected internal error" or "unknown or unsupported key type" or "Corrupted MAC on input"` {
		t.Fatalf("where %s", r.Definition.Where)
	}
	if !strings.Contains(r.Description, "False positives: Clients with broken key exchange") || strings.Join(Mitre(r.Tags), ",") != "T1190" || r.OriginText == "" {
		t.Fatalf("attribution %+v", r)
	}
	p, _, _ := CompileText("logs", r.Definition.Where)
	if !p(ev(map[string]any{"body": "sshd[42]: Corrupted MAC on input."})) || p(ev(map[string]any{"body": "sshd[42]: Accepted publickey"})) {
		t.Fatal("keywords")
	}

	res, err = ConvertSigma(sigmaFixture(t, "firewall_scan_count.yml"))
	if err != nil {
		t.Fatal(err)
	}
	d := res.Rule.Definition
	if d.Source != "events" || d.Kind != "threshold" || d.WindowMinutes != 5 || len(d.Thresholds) != 1 || d.Thresholds[0].Min != 21 || d.Thresholds[0].Distinct != "port" || strings.Join(d.GroupBy, ",") != "srcIp" {
		t.Fatalf("definition %+v", d)
	}
	if d.Where != `action = "block" and not (srcIp in (10.0.0.0/8) or srcIp in (192.168.0.0/16))` {
		t.Fatalf("where %s", d.Where)
	}
	c, err := compile(d)
	if err != nil {
		t.Fatal(err)
	}
	var recs []*Record
	for port := 1; port <= 25; port++ {
		recs = append(recs, rec("a", 1, map[string]any{"action": "block", "srcIp": netip.MustParseAddr("203.0.113.8"), "port": int64(port)}))
		recs = append(recs, rec("a", 1, map[string]any{"action": "block", "srcIp": netip.MustParseAddr("10.1.2.3"), "port": int64(port)}))
	}
	if hits := c.evalThreshold(recs, at(0), at(5)); len(hits) != 1 || hits[0].Group["srcIp"] != "203.0.113.8" {
		t.Fatalf("scan hits %+v", hits)
	}

	res, err = ConvertSigma(sigmaFixture(t, "web_path_traversal.yml"))
	if err != nil {
		t.Fatal(err)
	}
	d = res.Rule.Definition
	if d.Source != "events" || !strings.HasPrefix(d.Where, `source in ("traefik", "pangolin", "cloudflare") and `) || len(res.Warnings) == 0 {
		t.Fatalf("web %s %v", d.Where, res.Warnings)
	}
	p, _, err = CompileText("events", d.Where)
	if err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]bool{"/static/../../etc/shadow": true, "/x/etc/passwd": true, "/etc/hosts": false, "/index.html": false} {
		r := ev(map[string]any{"source": "traefik", "path": f, "status": int64(403)})
		if p(r) != want {
			t.Errorf("path %s: %v", f, !want)
		}
	}
	if !p(ev(map[string]any{"source": "pangolin", "path": "/", "userAgent": "Mozilla Nikto/2.5", "status": int64(200)})) {
		t.Error("nikto wildcard")
	}
	if !p(ev(map[string]any{"source": "pangolin", "path": "/", "userAgent": "sqlmap/1.7", "status": int64(200)})) {
		t.Error("sqlmap startswith")
	}
	if p(ev(map[string]any{"source": "traefik", "path": "/../x", "status": int64(404)})) {
		t.Error("filter")
	}
	if p(ev(map[string]any{"source": "host_fw", "path": "/../x"})) {
		t.Error("web rules read the proxies only")
	}

	res, err = ConvertSigma(sigmaFixture(t, "wemanageit_audit.yml"))
	if err != nil {
		t.Fatal(err)
	}
	d = res.Rule.Definition
	if d.Source != "audit" || d.Kind != "threshold" || d.Thresholds[0].Min != 5 || strings.Join(d.GroupBy, ",") != "actor" || d.WindowMinutes != 10 {
		t.Fatalf("audit %+v", d)
	}
}

// TestSigmaRefusals refuses what the sources cannot answer, with a reason.
func TestSigmaRefusals(t *testing.T) {
	if _, err := ConvertSigma(sigmaFixture(t, "process_creation.yml")); err == nil || !strings.Contains(err.Error(), "process") {
		t.Fatalf("process creation: %v", err)
	}
	for name, src := range map[string]string{
		"modifier":    "title: x\nlogsource: {category: firewall}\ndetection:\n  s:\n    src_ip|base64: abc\n  condition: s\n",
		"field":       "title: x\nlogsource: {category: firewall}\ndetection:\n  s:\n    CommandLine: abc\n  condition: s\n",
		"identifier":  "title: x\nlogsource: {category: firewall}\ndetection:\n  s:\n    action: block\n  condition: other\n",
		"aggregation": "title: x\nlogsource: {category: firewall}\ndetection:\n  s:\n    action: block\n  condition: s | sum(port) > 3\n",
		"correlation": "title: x\ncorrelation: {type: event_count}\ndetection: {s: {action: block}, condition: s}\n",
		"no title":    "logsource: {category: firewall}\ndetection:\n  s:\n    action: block\n  condition: s\n",
		"yaml":        "title: [unclosed\n",
		"windows":     "title: x\nlogsource: {product: windows}\ndetection:\n  s: [a]\n  condition: s\n",
		"regex":       "title: x\nlogsource: {category: firewall}\ndetection:\n  s:\n    rule|re: '(?<=x)'\n  condition: s\n",
		"timeframe":   "title: x\nlogsource: {category: firewall}\ndetection:\n  s:\n    action: block\n  timeframe: 3w\n  condition: s | count() > 3\n",
	} {
		if _, err := ConvertSigma(src); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := ConvertSigma(strings.Repeat("#", maxSigmaBytes+1)); err == nil {
		t.Error("oversized rule accepted")
	}
}

// FuzzSigma never panics on any input.
func FuzzSigma(f *testing.F) {
	f.Add("title: x\nlogsource: {category: firewall}\ndetection:\n  s:\n    action: block\n  condition: s\n")
	f.Add("title: x\ndetection:\n  k: [a, b]\n  condition: 1 of them | count() by x > 2\n")
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = ConvertSigma(s)
	})
}
