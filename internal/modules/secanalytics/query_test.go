package secanalytics

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

func ev(f map[string]any) *Record {
	return &Record{Key: "k", At: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), Env: "env-1", Server: "web-1", Weight: 1, F: f}
}

// TestConditions evaluates the language over records.
func TestConditions(t *testing.T) {
	r := ev(map[string]any{"source": "pangolin", "action": "auth_failed", "srcIp": netip.MustParseAddr("203.0.113.9"), "port": int64(443),
		"path": "/Login", "userAgent": "curl/8.0", "geo": "NL", "status": int64(401)})
	cases := map[string]bool{
		`source = "pangolin"`:                                 true,
		`source = "PANGOLIN"`:                                 true,
		`source != pangolin`:                                  false,
		`action in ("denied", "auth_failed")`:                 true,
		`srcIp in (203.0.113.0/24)`:                           true,
		`srcIp = 203.0.113.9`:                                 true,
		`srcIp in (10.0.0.0/8, 192.168.0.0/16)`:               false,
		`not srcIp in (10.0.0.0/8)`:                           true,
		`port >= 400 and port < 444`:                          true,
		`status = 401`:                                        true,
		`path startswith "/log"`:                              true,
		`path endswith "IN"`:                                  true,
		`userAgent contains "CURL"`:                           true,
		`userAgent like "curl/*"`:                             true,
		`userAgent like "wget*"`:                              false,
		`userAgent matches "^curl/[0-9.]+$"`:                  true,
		`"curl"`:                                              true,
		`(geo = "NL" or geo = "DE") and not action = "allow"`: true,
		`geo = "NL" and (port = 22 or port = 80)`:             false,
		``: true,
	}
	for src, want := range cases {
		p, n, err := CompileText("events", src)
		if err != nil {
			t.Errorf("%q: %v", src, err)
			continue
		}
		if got := p(r); got != want {
			t.Errorf("%q = %v, want %v", src, got, want)
		}
		// The canonical form reads back to the same predicate.
		if n != nil {
			p2, _, err := CompileText("events", n.String())
			if err != nil || p2(r) != want {
				t.Errorf("%q round trip %q: %v", src, n.String(), err)
			}
		}
	}
}

// TestTruncatedAddress lets a truncated address match an address inside
// its network.
func TestTruncatedAddress(t *testing.T) {
	r := ev(map[string]any{"srcIp": netip.MustParsePrefix("203.0.113.0/24")})
	for src, want := range map[string]bool{`srcIp = 203.0.113.9`: true, `srcIp in (198.51.100.0/24)`: false, `srcIp != 203.0.113.9`: false} {
		p, _, err := CompileText("events", src)
		if err != nil || p(r) != want {
			t.Errorf("%q: %v %v", src, err, !want)
		}
	}
}

// TestConditionErrors refuses what does not parse, does not type check or
// passes the bounds.
func TestConditionErrors(t *testing.T) {
	for _, src := range []string{
		`nope = 1`,
		`port contains "x"`,
		`port = abc`,
		`srcIp = "not an address"`,
		`source > "a"`,
		`source =`,
		`(source = "a"`,
		`source = "a" or`,
		`source in "a"`,
		`source = "unclosed`,
		`source ! "a"`,
		`userAgent matches "("`,
		`source = 'a' ; DROP TABLE sec_events`,
		strings.Repeat("(", 40) + `source = "a"` + strings.Repeat(")", 40),
		`body contains "x"`,
		`label.job = "x"`,
		"source = \"" + strings.Repeat("a", 2000) + "\"",
		strings.Repeat(`source = "a" or `, 400) + `source = "a"`,
		`userAgent matches "` + strings.Repeat("a", 600) + `"`,
		strings.TrimSuffix(strings.Repeat(`userAgent like "a*" or `, 17), " or "),
	} {
		if _, _, err := CompileText("events", src); err == nil {
			t.Errorf("%.60q accepted", src)
		}
	}
	// Logs take labels.
	if _, _, err := CompileText("logs", `label.job = "sshd" and body contains "x"`); err != nil {
		t.Error(err)
	}
	if _, _, err := CompileText("nowhere", `a = 1`); err == nil {
		t.Error("unknown source accepted")
	}
}

// TestPushdowns finds only top-level equality on pre-filter columns and
// keeps values lower-cased.
func TestPushdowns(t *testing.T) {
	n, _ := Parse(`source = "Pangolin" and action in ("a", "B") and (geo = "NL" or port = 1) and rule = "x"`)
	p := pushdowns("events", n)
	if len(p) != 2 || p[0].Column != "source" || p[0].Values[0] != "pangolin" || p[1].Column != "action" || strings.Join(p[1].Values, ",") != "a,b" {
		t.Fatalf("pushdowns %+v", p)
	}
	n, _ = Parse(`source = "a" or action = "b"`)
	if len(pushdowns("events", n)) != 0 {
		t.Fatal("or pushed down")
	}
	m := mergePushdowns([][]pushdown{{{"source", []string{"a"}}, {"action", []string{"x"}}}, {{"source", []string{"b"}}}})
	if len(m) != 1 || m[0].Column != "source" || strings.Join(m[0].Values, ",") != "a,b" {
		t.Fatalf("merged %+v", m)
	}
	if mergePushdowns([][]pushdown{{{"source", []string{"a"}}}, nil}) != nil {
		t.Fatal("a rule without a pre-filter keeps every record")
	}
}

// FuzzParse never panics and never accepts text it cannot write back.
func FuzzParse(f *testing.F) {
	for _, s := range []string{`source = "a"`, `not (a in (1,2)) or "kw"`, `srcIp in (10.0.0.0/8)`, `a matches "(?i)x"`, `((`, `"\"`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := Parse(s)
		if err != nil || n == nil || len(n.String()) > maxQueryBytes {
			// Escapes can make the written form longer than the limit;
			// whoever stores it checks the length again.
			return
		}
		if _, err := Parse(n.String()); err != nil {
			t.Fatalf("%q wrote %q which does not parse: %v", s, n.String(), err)
		}
		_, _ = Compile("events", n)
	})
}

func at(min int) time.Time { return time.Date(2026, 12, 1, 12, min, 0, 0, time.UTC) }

func rec(env string, min int, f map[string]any) *Record {
	return &Record{Key: env + at(min).String(), At: at(min), Env: env, Server: env, Weight: 1, F: f}
}

// TestRuleKinds evaluates match, threshold and new value rules.
func TestRuleKinds(t *testing.T) {
	recs := []*Record{
		rec("a", 0, map[string]any{"body": "sshd: Failed password for root from 203.0.113.5 port 22", "bodyIp": netip.MustParseAddr("203.0.113.5")}),
		rec("a", 1, map[string]any{"body": "sshd: Failed password for root from 203.0.113.5 port 22", "bodyIp": netip.MustParseAddr("203.0.113.5")}),
		rec("a", 2, map[string]any{"body": "sshd: Failed password for root from 203.0.113.5 port 22", "bodyIp": netip.MustParseAddr("203.0.113.5")}),
		rec("a", 3, map[string]any{"body": "sshd: Accepted password for root from 203.0.113.5 port 22", "bodyIp": netip.MustParseAddr("203.0.113.5")}),
		rec("b", 3, map[string]any{"body": "sshd: Failed password for root from 203.0.113.5 port 22", "bodyIp": netip.MustParseAddr("203.0.113.5")}),
		rec("a", 4, map[string]any{"body": "sshd: Failed password for bob from 198.51.100.7 port 22", "bodyIp": netip.MustParseAddr("198.51.100.7")}),
	}
	match, err := compile(Definition{Source: "logs", Where: `body contains "failed password"`, GroupBy: []string{"bodyIp"}})
	if err != nil {
		t.Fatal(err)
	}
	hits := match.evalMatch(recs)
	// a/203.0.113.5, b/203.0.113.5 (another Server), a/198.51.100.7
	if len(hits) != 3 || hits[0].Count != 3 || hits[0].Group["bodyIp"] != "203.0.113.5" || hits[1].Env != "b" {
		t.Fatalf("match hits %+v", hits)
	}
	after, err := compile(Definition{Source: "logs", Kind: "threshold", Where: `body contains "sshd"`, GroupBy: []string{"bodyIp"}, WindowMinutes: 15,
		Thresholds: []Threshold{{Where: `body contains "Failed password"`, Min: 3}, {Where: `body contains "Accepted"`, Min: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	hits = after.evalThreshold(recs, at(0), at(15))
	if len(hits) != 1 || hits[0].Env != "a" || hits[0].Count != 4 || hits[0].First != at(0) || hits[0].Last != at(3) {
		t.Fatalf("threshold hits %+v", hits)
	}
	// Outside the window the failures do not count.
	if hits = after.evalThreshold(recs, at(1), at(15)); len(hits) != 0 {
		t.Fatalf("window ignored: %+v", hits)
	}
	distinct, _ := compile(Definition{Source: "logs", Kind: "threshold", Where: `body contains "Failed"`, WindowMinutes: 15, Thresholds: []Threshold{{Min: 2, Distinct: "bodyIp"}}})
	if hits = distinct.evalThreshold(recs, at(0), at(15)); len(hits) != 1 || hits[0].Env != "a" {
		t.Fatalf("distinct hits %+v", hits)
	}
	nv, err := compile(Definition{Source: "logs", Kind: "new_value", Where: `body contains "Accepted"`, NewFields: []string{"bodyIp"}})
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	seen := func(k string) bool { s := known[k]; known[k] = true; return s }
	if hits = nv.evalNewValue(recs, seen); len(hits) != 1 || hits[0].Group["bodyIp"] != "203.0.113.5" {
		t.Fatalf("new value %+v", hits)
	}
	if hits = nv.evalNewValue(recs, seen); len(hits) != 0 {
		t.Fatal("a known value is new again")
	}
}

// TestDefinitionErrors refuses definitions out of bounds.
func TestDefinitionErrors(t *testing.T) {
	for name, d := range map[string]Definition{
		"source":       {Source: "x"},
		"kind":         {Source: "events", Kind: "x"},
		"window":       {Source: "events", WindowMinutes: 5000},
		"group field":  {Source: "events", GroupBy: []string{"nope"}},
		"group count":  {Source: "events", GroupBy: []string{"geo", "host", "path", "method", "rule"}},
		"no threshold": {Source: "events", Kind: "threshold"},
		"min":          {Source: "events", Kind: "threshold", Thresholds: []Threshold{{Min: 0}}},
		"distinct":     {Source: "events", Kind: "threshold", Thresholds: []Threshold{{Min: 1, Distinct: "nope"}}},
		"new fields":   {Source: "events", Kind: "new_value"},
		"baseline":     {Source: "events", Kind: "new_value", NewFields: []string{"geo"}, BaselineDays: 200},
		"condition":    {Source: "events", Where: `x = 1`},
	} {
		if _, err := compile(d); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// TestSimulate runs a threshold rule in consecutive windows.
func TestSimulate(t *testing.T) {
	var recs []*Record
	for i := 0; i < 30; i++ {
		recs = append(recs, rec("a", i, map[string]any{"source": "pangolin", "action": "auth_failed", "srcIp": netip.MustParseAddr("203.0.113.5")}))
	}
	c, _ := compile(Definition{Source: "events", Kind: "threshold", Where: `action = "auth_failed"`, GroupBy: []string{"srcIp"}, WindowMinutes: 10, Thresholds: []Threshold{{Min: 10}}})
	hits := simulate(c, recs, at(0), at(30))
	if len(hits) != 3 {
		t.Fatalf("%d windows hit, want 3", len(hits))
	}
	nv, _ := compile(Definition{Source: "events", Kind: "new_value", NewFields: []string{"srcIp"}})
	recs = append(recs, rec("a", 50, map[string]any{"srcIp": netip.MustParseAddr("198.51.100.1")}))
	if hits := simulate(nv, recs, at(0), at(60)); len(hits) != 1 || hits[0].Group["srcIp"] != "198.51.100.1" {
		t.Fatalf("new values %+v", hits)
	}
}

// TestMasking truncates addresses in samples and free text.
func TestMasking(t *testing.T) {
	s := map[string]string{"srcIp": "203.0.113.77", "body": "from 198.51.100.9 port 22 and 2001:db8:1:2::5", "path": "/x"}
	maskSample("events", s)
	if s["srcIp"] != "203.0.113.0/24" {
		t.Fatalf("srcIp %q", s["srcIp"])
	}
	maskSample("logs", s)
	if !strings.Contains(s["body"], "198.51.100.0/24") || !strings.Contains(s["body"], "2001:db8:1::/48") || strings.Contains(s["body"], "198.51.100.9") {
		t.Fatalf("body %q", s["body"])
	}
	if a := firstAddress("Failed password for root from 203.0.113.5 port 22"); a.String() != "203.0.113.5" {
		t.Fatalf("first address %v", a)
	}
}

// TestMitre reads ATT&CK techniques from tags.
func TestMitre(t *testing.T) {
	got := Mitre([]string{"attack.credential_access", "attack.t1110", "attack.T1548.003", "cve.2024.1"})
	if strings.Join(got, ",") != "T1110,T1548.003" {
		t.Fatalf("mitre %v", got)
	}
}

// TestStarterCompiles keeps every starter rule valid.
func TestStarterCompiles(t *testing.T) {
	keys := map[string]bool{}
	for _, s := range Starter {
		in := s.in
		in.normalize()
		if err := in.validate(); err != nil {
			t.Errorf("%s: %v", s.key, err)
		}
		if keys[s.key] {
			t.Errorf("%s twice", s.key)
		}
		keys[s.key] = true
	}
}
