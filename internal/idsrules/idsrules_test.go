package idsrules

import (
	"regexp"
	"strings"
	"testing"
)

func sample() Ruleset {
	return Ruleset{
		DisabledGroups: []string{"emerging-games", "emerging-chat", "emerging-games"},
		Disabled:       []int64{2019401, 2210000, 2019401},
		Suppress:       []Suppress{{SID: 2210000, Track: "by_src", Network: "192.0.2.7"}, {SID: 2013028, Track: "by_dst", Network: "10.1.0.0/16"}},
		Thresholds:     []Threshold{{SID: 2402000, Type: "limit", Track: "by_src", Count: 1, Seconds: 60}},
		Custom: []Custom{{SID: 1000001, Message: "Admin panel from outside", Proto: "http", Source: "$EXTERNAL_NET", SourcePort: "any", Dest: "$HOME_NET",
			DestPort: "8080", Content: `/admin"; drop;`, NoCase: true}},
	}
}

func TestRender(t *testing.T) {
	rs, err := Normalize(sample())
	if err != nil {
		t.Fatal(err)
	}
	if len(rs.DisabledGroups) != 2 || len(rs.Disabled) != 2 || rs.Custom[0].Rev != 1 || rs.Custom[0].Priority != 3 {
		t.Fatalf("not normalised: %+v", rs)
	}
	files := Render(rs)
	want := map[string][]string{
		FileDisable:   {"group:emerging-chat.rules", "group:emerging-games.rules", "1:2019401", "1:2210000"},
		FileThreshold: {"suppress gen_id 1, sig_id 2013028, track by_dst, ip 10.1.0.0/16", "suppress gen_id 1, sig_id 2210000, track by_src, ip 192.0.2.7", "threshold gen_id 1, sig_id 2402000, type limit, track by_src, count 1, seconds 60"},
		FileCustom:    {`alert http $EXTERNAL_NET any -> $HOME_NET 8080 (msg:"WeManageIt Admin panel from outside"; content:"|2F 61 64 6D 69 6E 22 3B 20 64 72 6F 70 3B|"; nocase; sid:1000001; rev:1; priority:3; metadata:wemanageit managed;)`},
	}
	for name, lines := range want {
		got := strings.Split(strings.TrimSuffix(files[name], "\n"), "\n")
		if got[0] != Header || strings.Join(got[1:], "\n") != strings.Join(lines, "\n") {
			t.Errorf("%s:\n%s", name, files[name])
		}
	}
	if Digest(rs) != FilesDigest(files) || Digest(rs) == Digest(Empty()) || FilesDigest(nil) != DigestAbsent {
		t.Fatal("digests")
	}
	// Normalising twice changes nothing.
	again, err := Normalize(rs)
	if err != nil || Digest(again) != Digest(rs) {
		t.Fatal("not idempotent")
	}
}

// Nothing typed can add an option, a rule or a line: every bad value is
// refused, and content is written as hex.
func TestNormalizeRefuses(t *testing.T) {
	base := sample().Custom[0]
	bad := []func(c *Custom){
		func(c *Custom) { c.Message = `x"; sid:1; (` },
		func(c *Custom) { c.Message = "line\nbreak" },
		func(c *Custom) { c.Message = "" },
		func(c *Custom) { c.Proto = "tcp; drop" },
		func(c *Custom) { c.Source = "any; drop" },
		func(c *Custom) { c.Dest = "$HOME_NET,1.2.3.4" },
		func(c *Custom) { c.DestPort = "80,443" },
		func(c *Custom) { c.DestPort = "70000" },
		func(c *Custom) { c.SourcePort = "200:100" },
		func(c *Custom) { c.SID = 2000001 },
		func(c *Custom) { c.Content = "\x00" },
		func(c *Custom) { c.Content = strings.Repeat("a", 65) },
		func(c *Custom) { c.Priority = 9 },
	}
	for i, f := range bad {
		c := base
		f(&c)
		if _, err := Normalize(Ruleset{Custom: []Custom{c}}); err == nil {
			t.Errorf("case %d accepted: %+v", i, c)
		}
	}
	for i, rs := range []Ruleset{
		{DisabledGroups: []string{"emerging-malware"}},
		{Disabled: []int64{0}},
		{Suppress: []Suppress{{SID: 1, Track: "by_src", Network: "10.0.0.0/8 "}, {SID: 1, Track: "by_src", Network: "any"}}},
		{Suppress: []Suppress{{SID: 1, Track: "by_rule", Network: "10.0.0.1"}}},
		{Thresholds: []Threshold{{SID: 1, Type: "limit", Track: "by_src", Count: 0, Seconds: 1}}},
		{Thresholds: []Threshold{{SID: 1, Type: "rate", Track: "by_src", Count: 1, Seconds: 1}}},
		{Thresholds: []Threshold{{SID: 1, Type: "limit", Track: "by_src", Count: 1, Seconds: 1}, {SID: 1, Type: "both", Track: "by_dst", Count: 1, Seconds: 1}}},
		{Custom: []Custom{base, base}},
	} {
		if _, err := Normalize(rs); err == nil {
			t.Errorf("ruleset %d accepted", i)
		}
	}
}

func TestBroad(t *testing.T) {
	prev, _ := Normalize(Ruleset{})
	next, _ := Normalize(Ruleset{DisabledGroups: []string{"emerging-info"}, Suppress: []Suppress{{SID: 5, Track: "by_src", Network: "198.51.100.0/23"}, {SID: 6, Track: "by_src", Network: "198.51.100.9"}}})
	why := Broad(&prev, next)
	if len(why) != 2 || !strings.Contains(why[0], "emerging-info") || !strings.Contains(why[1], "198.51.100.0/23") {
		t.Fatalf("broad: %v", why)
	}
	if len(Broad(&next, next)) != 0 {
		t.Fatal("an unchanged ruleset is not broad")
	}
	var many []int64
	for i := int64(1); i <= 51; i++ {
		many = append(many, i)
	}
	big, _ := Normalize(Ruleset{Disabled: many})
	if len(Broad(nil, big)) != 1 {
		t.Fatal("51 signatures off is broad")
	}
}

// lineRE is every line a rendered file may hold.
var lineRE = regexp.MustCompile(`^(# Written by WeManageIt\..*|group:emerging-[a-z_]+\.rules|1:[0-9]+|suppress gen_id 1, sig_id [0-9]+, track by_(src|dst|either), ip [0-9a-f.:/]+|threshold gen_id 1, sig_id [0-9]+, type (limit|threshold|both), track by_(src|dst|rule|both), count [0-9]+, seconds [0-9]+|alert (tcp|udp|icmp|ip|http|tls|dns|ssh) [^ ;"()]+ [^ ;"()]+ -> [^ ;"()]+ [^ ;"()]+ \(msg:"WeManageIt [A-Za-z0-9 .,:_()/+-]+"; (content:"\|[0-9A-F ]+\|"; (nocase; )?)?sid:[0-9]+; rev:[0-9]+; priority:[1-4]; metadata:wemanageit managed;\))$`)

func FuzzRender(f *testing.F) {
	f.Add("Admin panel", "tcp", "any", "80", "abc", "192.0.2.0/24", int64(1000001))
	f.Add(`x"; drop`, "http", "$HOME_NET", "1:2", "\"|;", "::1", int64(1500000))
	f.Fuzz(func(t *testing.T, msg, proto, src, port, content, network string, sid int64) {
		rs, err := Normalize(Ruleset{
			Suppress: []Suppress{{SID: 7, Track: "by_src", Network: network}},
			Custom:   []Custom{{SID: sid, Message: msg, Proto: proto, Source: src, SourcePort: port, Dest: "any", DestPort: port, Content: content}},
		})
		if err != nil {
			return
		}
		for name, body := range Render(rs) {
			for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
				if !lineRE.MatchString(line) {
					t.Fatalf("%s: line outside the grammar: %q", name, line)
				}
			}
		}
	})
}
