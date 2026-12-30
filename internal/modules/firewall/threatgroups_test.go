package firewall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

// TestParseFeedGroups reads AS numbers and countries from plain lists and
// Spamhaus's ASN-DROP lines.
func TestParseFeedGroups(t *testing.T) {
	got, truncated := parseFeedGroups([]byte(`; comment
AS64500 ; a network
as64500
country:nl
country:NLD
AS0
ASN12
203.0.113.0/24
{"asn":64501,"rir":"ripencc","domain":"example.net","cc":"NL","asname":"EXAMPLE-AS"}
{"type":"metadata","timestamp":1,"size":2,"records":1}
`), 10)
	want := []feedGroup{{"AS64500", ""}, {"country:NL", ""}, {"AS64501", "EXAMPLE-AS"}}
	if truncated || len(got) != len(want) {
		t.Fatalf("groups %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("group %d %v, want %v", i, got[i], want[i])
		}
	}
}

// TestNetworksAndCountries lists a network from ASN-DROP and a country from
// an own list, matches events and traffic through GeoIP, shows how networks
// and countries stand, and lets a rule use a blocking list of networks.
func TestNetworksAndCountries(t *testing.T) {
	f := newFixture(t)
	m := f.m
	m.Vault = testVault(t)
	syncHook = func(*Module, string) {}
	t.Cleanup(func() { syncHook = nil })
	m.FeedFetch = func(context.Context, string, http.Header) ([]byte, error) {
		return []byte(`{"asn":64500,"asname":"BAD-AS"}` + "\n" + `{"type":"metadata"}` + "\n"), nil
	}
	add := func(in map[string]any) ThreatFeed {
		t.Helper()
		code, body := f.call("admin", "POST", "/api/firewall/threat-intel/feeds", in)
		if code != 201 {
			t.Fatalf("add %d %s", code, body)
		}
		var fd ThreatFeed
		_ = json.Unmarshal(body, &fd)
		return fd
	}
	drop := add(map[string]any{"kind": "spamhaus_asndrop", "name": "ASN-DROP", "enabled": true})
	own := add(map[string]any{"kind": "list", "name": "Own", "enabled": true, "entries": []map[string]any{{"network": "country:xx", "note": "no customers there"}, {"network": "198.51.100.0/24"}}})
	if own.Entries != 2 {
		t.Fatalf("own list %+v", own)
	}
	if err := m.syncFeed(f.ctx, drop.ID); err != nil {
		t.Fatal(err)
	}
	state := func() (fd ThreatFeed) {
		list, _ := m.feeds(f.ctx)
		for _, x := range list {
			if x.ID == drop.ID {
				fd = x
			}
		}
		return fd
	}
	if fd := state(); fd.State != "warning" || fd.Entries != 1 || fd.Skipped != 0 {
		t.Fatalf("without GeoIP %+v", fd)
	}

	s, _ := m.Settings(f.ctx)
	s.GeoIP = true
	raw, _ := json.Marshal(s)
	if _, err := m.DB.Exec(f.ctx, `INSERT INTO settings(key,value) VALUES('firewall',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw); err != nil {
		t.Fatal(err)
	}
	f.advance(3 * time.Second) // settings are kept for 2 seconds
	ip := netip.MustParseAddr
	m.geoMu.Lock()
	m.geo = &geoDB{
		country: []geoRange{{lo: ip("192.0.2.0"), hi: ip("192.0.2.255"), cc: "NL"}, {lo: ip("198.51.100.0"), hi: ip("198.51.100.255"), cc: "XX"}, {lo: ip("203.0.113.0"), hi: ip("203.0.113.255"), cc: "XX"}},
		asn:     []geoRange{{lo: ip("192.0.2.0"), hi: ip("192.0.2.255"), asn: 64500, org: "Bad Hosting"}, {lo: ip("203.0.113.0"), hi: ip("203.0.113.255"), asn: 64502, org: "Mixed"}},
	}
	m.geoMu.Unlock()
	if err := m.syncFeed(f.ctx, drop.ID); err != nil {
		t.Fatal(err)
	}
	if fd := state(); fd.State != "ok" {
		t.Fatalf("with GeoIP %+v", fd)
	}

	m.matchThreats(f.ctx)
	if _, err := m.Ingest(f.ctx, "host_fw", []Event{
		{At: f.now, Action: "block", SrcIP: "192.0.2.7", Port: 22, Proto: "tcp", EnvironmentID: f.env},
		{At: f.now, Action: "block", SrcIP: "198.51.100.8", Port: 22, Proto: "tcp", EnvironmentID: f.env},
		{At: f.now, Action: "block", SrcIP: "203.0.113.9", Port: 22, Proto: "tcp", EnvironmentID: f.env},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(f.ctx, `INSERT INTO sec_flows(environment_id,at,direction,proto,remote,port,bytes_in,bytes_out,connections) VALUES($1,$2,'out','tcp','203.0.113.10',443,100,50,2)`,
		f.env, f.now.Truncate(time.Minute)); err != nil {
		t.Fatal(err)
	}
	f.advance(2 * time.Minute)
	m.matchThreats(f.ctx)
	_, body := f.call("admin", "GET", "/api/firewall/threat-intel", nil)
	var v ThreatView
	_ = json.Unmarshal(body, &v)
	got := map[string]string{}
	for _, x := range v.Matches {
		got[x.Feed+" "+x.Address] = x.Network
	}
	for k, want := range map[string]string{
		"ASN-DROP 192.0.2.7": "AS64500",
		"Own 198.51.100.8":   "198.51.100.0/24", // its range names it, not its country
		"Own 203.0.113.9":    "country:XX",
		"Own 203.0.113.10":   "country:XX",
	} {
		if got[k] != want {
			t.Errorf("%s listed as %q, want %q (all: %v)", k, got[k], want, got)
		}
	}
	if len(got) != 4 || v.Entries != 3 {
		t.Errorf("%d matches, %d entries", len(got), v.Entries)
	}
	_, body = f.call("viewer", "GET", "/api/firewall/threat-intel/lookup?address=192.0.2.200", nil)
	var hits []FeedHit
	_ = json.Unmarshal(body, &hits)
	if len(hits) != 1 || hits[0].Network != "AS64500" || hits[0].Note != "BAD-AS" {
		t.Errorf("lookup %s", body)
	}

	_, body = f.call("admin", "GET", "/api/firewall/threat-intel/groups", nil)
	var g GroupsView
	_ = json.Unmarshal(body, &g)
	if len(g.Networks) != 2 || g.Networks[0].Name != "AS64500" || g.Networks[0].Standing != StandingListed || g.Networks[0].Label != "Bad Hosting" ||
		g.Networks[1].Standing != StandingMixed || g.Networks[1].Addresses != 2 || g.Networks[1].Bad != 1 || g.Networks[1].Bytes != 150 {
		t.Errorf("networks %s", body)
	}
	if len(g.Countries) != 2 || g.Countries[0].Name != "country:XX" || len(g.Countries[0].Feeds) != 1 || g.Countries[0].Addresses != 3 {
		t.Errorf("countries %s", body)
	}
	// Someone who may read no Server sees no address, network or country.
	m.CanRead = func(context.Context, string, string, string) bool { return false }
	_, body = f.call("viewer", "GET", "/api/firewall/threat-intel/groups", nil)
	g = GroupsView{}
	_ = json.Unmarshal(body, &g)
	if len(g.Networks)+len(g.Countries) != 0 {
		t.Errorf("a viewer without Servers saw %s", body)
	}
	m.CanRead = nil

	// Active response through a blocking list of networks.
	spec := ResponseSpec{WindowMinutes: 60, Threshold: 1, MinSources: 1, Actions: []string{"block"}, Feeds: []string{own.ID}, MinConfidence: 50}
	list, err := m.candidates(f.ctx, "00000000-0000-0000-0000-000000000000", spec, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("candidates %+v, want 198.51.100.8 and 203.0.113.9", list)
	}

	// The full address does not outlive its period in the range either.
	f.advance(31 * 24 * time.Hour)
	if err := m.pruneThreats(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	var full int
	_ = m.DB.QueryRow(f.ctx, `SELECT count(*) FROM fw_threat_matches WHERE network='192.0.2.7/32' OR NOT ip_truncated`).Scan(&full)
	if full != 0 {
		t.Errorf("%d matches keep a full address", full)
	}
}

// TestCrowdSecBlocklist sends the integration's own user name and password
// to CrowdSec's address only.
func TestCrowdSecBlocklist(t *testing.T) {
	f := newFixture(t)
	f.m.Vault = testVault(t)
	syncHook = func(*Module, string) {}
	t.Cleanup(func() { syncHook = nil })
	const address = "https://admin.api.crowdsec.net/v1/integrations/0123abcd/content"
	for _, bad := range []map[string]any{
		{"url": "https://lists.example.org/v1/integrations/0123abcd/content", "token": "user:pass"},
		{"url": address, "token": "nopassword"},
		{"url": address},
	} {
		bad["kind"], bad["name"] = "crowdsec_blocklist", "CrowdSec"
		if code, body := f.call("admin", "POST", "/api/firewall/threat-intel/feeds", bad); code != 400 {
			t.Fatalf("%v: %d %s", bad, code, body)
		}
	}
	code, body := f.call("admin", "POST", "/api/firewall/threat-intel/feeds", map[string]any{"kind": "crowdsec_blocklist", "name": "CrowdSec", "url": address, "token": "user:pass", "enabled": true})
	if code != 201 {
		t.Fatalf("add %d %s", code, body)
	}
	var fd ThreatFeed
	_ = json.Unmarshal(body, &fd)
	f.m.FeedFetch = func(_ context.Context, u string, h http.Header) ([]byte, error) {
		if u != address || h.Get("Authorization") != "Basic dXNlcjpwYXNz" {
			t.Errorf("asked %s with %v", u, h)
		}
		return []byte("203.0.113.7\n198.51.100.0/24\n"), nil
	}
	if err := f.m.syncFeed(f.ctx, fd.ID); err != nil {
		t.Fatal(err)
	}
	if hits, _ := f.m.Lookup(f.ctx, netip.MustParseAddr("198.51.100.4")); len(hits) != 1 || hits[0].Feed != "CrowdSec" || hits[0].Action != "block" {
		t.Errorf("lookup %+v", hits)
	}
}
