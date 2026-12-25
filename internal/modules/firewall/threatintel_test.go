package firewall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// TestParseFeed reads plain lists, Spamhaus's JSON lines and comments, and
// skips private, too wide and unreadable entries.
func TestParseFeed(t *testing.T) {
	body := `# comment
; another
203.0.113.0/24 ; SBL1
198.51.100.7
198.51.100.7
2001:db8:1::/48 # doc range is kept as a feed entry
{"cidr":"192.0.2.0/24","sblid":"SBL2","rir":"arin"}
{"type":"metadata","timestamp":1}
10.0.0.0/8
0.0.0.0/0
1.0.0.0/4
garbage
::ffff:203.0.114.9
`
	got, skipped, truncated := parseFeed([]byte(body), 100)
	want := []string{"203.0.113.0/24", "198.51.100.7/32", "2001:db8:1::/48", "192.0.2.0/24", "203.0.114.9/32"}
	if len(got) != len(want) || truncated {
		t.Fatalf("entries %v truncated %v", got, truncated)
	}
	for i, w := range want {
		if got[i].String() != w {
			t.Errorf("entry %d %s, want %s", i, got[i], w)
		}
	}
	if skipped != 4 {
		t.Errorf("skipped %d, want 4 (private, any, too wide, garbage)", skipped)
	}
	if got, _, truncated := parseFeed([]byte(body), 2); len(got) != 2 || !truncated {
		t.Fatalf("limit: %v %v", got, truncated)
	}
	for _, bad := range []string{"http://example.com/list", "https://user:pw@example.com/list", "https://10.0.0.1/list", "https://169.254.169.254/latest", "ftp://x"} {
		if checkFeedURL(bad) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if checkFeedURL("https://lists.example.org/drop.txt?key=1") != nil {
		t.Error("an HTTPS feed refused")
	}
}

// TestThreatFeedsAndMatches adds feeds, keeps tokens sealed and out of the
// audit trail and the API, syncs them through a fake download, matches
// events, alerts for alerting feeds, shows matches only to who may read the
// Servers, expires entries and truncates old matches.
func TestThreatFeedsAndMatches(t *testing.T) {
	f := newFixture(t)
	m := f.m
	m.Vault = testVault(t)
	syncHook = func(*Module, string) {}
	t.Cleanup(func() { syncHook = nil })
	const secret = "abuse-key-0123456789"
	var asked []http.Header
	m.FeedFetch = func(_ context.Context, u string, h http.Header) ([]byte, error) {
		asked = append(asked, h.Clone())
		switch {
		case strings.Contains(u, "abuseipdb"):
			return []byte("203.0.113.77\n198.51.100.9\n10.1.2.3\n"), nil
		case strings.Contains(u, "torproject"):
			return nil, errors.New("the feed answered HTTP 503")
		}
		return []byte("192.0.2.0/24\n"), nil
	}
	raised := map[string]alerts.Event{}
	m.Raise = func(_ context.Context, e alerts.Event) error { raised[e.Key] = e; return nil }
	m.Resolve = func(_ context.Context, key, _ string) error { delete(raised, key); return nil }

	if code, _ := f.call("operator", "POST", "/api/firewall/threat-intel/feeds", map[string]any{"kind": "list", "name": "Mine"}); code != 403 {
		t.Fatalf("operator added a feed: %d", code)
	}
	code, body := f.call("admin", "POST", "/api/firewall/threat-intel/feeds", map[string]any{"kind": "abuseipdb", "name": "Abuse", "token": secret, "enabled": true, "action": "alert"})
	if code != 201 {
		t.Fatalf("add %d %s", code, body)
	}
	var abuse ThreatFeed
	json.Unmarshal(body, &abuse)
	if strings.Contains(string(body), secret) || !abuse.HasToken {
		t.Fatalf("token returned or not kept: %s", body)
	}
	if code, body := f.call("admin", "POST", "/api/firewall/threat-intel/feeds", map[string]any{"kind": "url", "name": "Mirror", "url": "http://insecure.example/list"}); code != 400 {
		t.Fatalf("plain HTTP feed %d %s", code, body)
	}
	code, body = f.call("admin", "POST", "/api/firewall/threat-intel/feeds", map[string]any{"kind": "list", "name": "Mine", "enabled": true,
		"entries": []map[string]any{{"network": "203.0.113.0/24", "note": "scanner"}, {"network": "192.168.1.0/24"}}})
	if code != 400 {
		t.Fatalf("private list entry %d %s", code, body)
	}
	code, body = f.call("admin", "POST", "/api/firewall/threat-intel/feeds", map[string]any{"kind": "list", "name": "Mine", "enabled": true,
		"entries": []map[string]any{{"network": "203.0.113.0/24", "note": "scanner"}}})
	if code != 201 {
		t.Fatalf("list %d %s", code, body)
	}
	var mine ThreatFeed
	json.Unmarshal(body, &mine)
	if mine.Entries != 1 || mine.Action != "block" {
		t.Fatalf("list %+v", mine)
	}
	code, body = f.call("admin", "POST", "/api/firewall/threat-intel/feeds", map[string]any{"kind": "tor_exits", "name": "Tor", "enabled": true})
	if code != 201 {
		t.Fatalf("tor %d %s", code, body)
	}
	var tor ThreatFeed
	json.Unmarshal(body, &tor)

	if err := m.syncFeed(f.ctx, abuse.ID); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0].Get("Key") != secret {
		t.Fatalf("the key was not sent as AbuseIPDB asks: %v", asked)
	}
	if err := m.syncFeed(f.ctx, tor.ID); !errors.Is(err, errFeedFailed) {
		t.Fatalf("failed download: %v", err)
	}
	feeds, _ := m.feeds(f.ctx)
	for _, fd := range feeds {
		switch fd.ID {
		case abuse.ID:
			if fd.State != "ok" || fd.Entries != 2 || fd.Skipped != 1 {
				t.Fatalf("abuse feed %+v", fd)
			}
		case tor.ID:
			if fd.State != "error" || !strings.Contains(fd.Message, "503") {
				t.Fatalf("tor feed %+v", fd)
			}
		}
	}
	var audits int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE details::text LIKE '%'||$1||'%'`, secret).Scan(&audits)
	if audits != 0 {
		t.Fatal("the token reached the audit trail")
	}

	// Matching starts from now; events after it match.
	m.matchThreats(f.ctx)
	other := platform.ID()
	if _, err := m.DB.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'db-1','agent://agent-2')`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Ingest(f.ctx, "host_fw", []Event{
		{At: f.now, Action: "block", SrcIP: "203.0.113.77", Port: 22, Proto: "tcp", EnvironmentID: f.env},
		{At: f.now, Action: "block", SrcIP: "203.0.113.5", Port: 22, Proto: "tcp", EnvironmentID: other},
		{At: f.now, Action: "block", SrcIP: "198.18.0.1", Port: 22, Proto: "tcp", EnvironmentID: f.env},
	}); err != nil {
		t.Fatal(err)
	}
	m.matchThreats(f.ctx)
	var n int
	m.DB.QueryRow(f.ctx, `SELECT count(*) FROM fw_threat_matches`).Scan(&n)
	if n != 3 {
		t.Fatalf("%d matches, want 3 (203.0.113.77 on two feeds, 203.0.113.5 on the list)", n)
	}
	if _, ok := raised["firewall-threat:"+abuse.ID]; !ok {
		t.Fatalf("no alert for the alerting feed: %v", raised)
	}
	if _, ok := raised["firewall-threat:"+mine.ID]; ok {
		t.Fatal("a blocking feed raised a match alert")
	}
	// A viewer who may read only web-1 sees its matches, not db-1's.
	m.CanRead = func(_ context.Context, _, _, id string) bool { return id == f.env }
	code, body = f.call("viewer", "GET", "/api/firewall/threat-intel", nil)
	var v ThreatView
	json.Unmarshal(body, &v)
	if code != 200 || len(v.Matches) != 2 || len(v.Catalog) != 0 {
		t.Fatalf("viewer view %d %s", code, body)
	}
	for _, x := range v.Matches {
		if x.Address != "203.0.113.77" || len(x.Servers) != 1 || x.Servers[0] != "web-1" {
			t.Fatalf("viewer saw %+v", x)
		}
	}
	for _, fd := range v.Feeds {
		if fd.URL != "" {
			t.Fatal("a viewer saw a feed's address")
		}
	}
	code, body = f.call("viewer", "GET", "/api/firewall/threat-intel/lookup?address=203.0.113.5", nil)
	var hits []FeedHit
	json.Unmarshal(body, &hits)
	if code != 200 || len(hits) != 1 || hits[0].Feed != "Mine" || hits[0].Network != "203.0.113.0/24" {
		t.Fatalf("lookup %d %s", code, body)
	}

	// Without a match for an hour the alert resolves; entries not seen again
	// expire.
	f.advance(2 * time.Hour)
	m.resolveThreats(f.ctx)
	if len(raised) != 0 {
		t.Fatalf("alerts left open: %v", raised)
	}
	f.advance(48 * time.Hour)
	if err := m.syncFeed(f.ctx, tor.ID); !errors.Is(err, errFeedFailed) {
		t.Fatal(err)
	}
	m.DB.QueryRow(f.ctx, `SELECT count(*) FROM fw_threat_entries WHERE feed_id::text=$1 AND expires_at>$2`, abuse.ID, m.now()).Scan(&n)
	if n != 0 {
		t.Fatalf("%d abuse entries still live after their expiry", n)
	}
	// After the full-address period matches are kept as networks.
	f.advance(31 * 24 * time.Hour)
	s, _ := m.Settings(f.ctx)
	if err := m.pruneThreats(f.ctx, s); err != nil {
		t.Fatal(err)
	}
	var full int
	m.DB.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE NOT ip_truncated) FROM fw_threat_matches`).Scan(&full)
	m.DB.QueryRow(f.ctx, `SELECT count(*) FROM fw_threat_matches WHERE address='203.0.113.0/24'::inet`).Scan(&n)
	if full != 0 || n != 2 {
		t.Fatalf("truncation: %d full, %d truncated rows", full, n)
	}

	// Removing a feed is audited and takes its entries.
	if code, _ := f.call("admin", "DELETE", "/api/firewall/threat-intel/feeds/"+mine.ID, nil); code != 204 {
		t.Fatalf("remove %d", code)
	}
	m.DB.QueryRow(f.ctx, `SELECT count(*) FROM fw_threat_entries WHERE feed_id::text=$1`, mine.ID).Scan(&n)
	if n != 0 {
		t.Fatal("entries kept after removal")
	}
}

// TestThreatFeedsDue picks enabled feeds whose interval has passed, longest
// ago first, and syncs each once per interval, also when it fails.
func TestThreatFeedsDue(t *testing.T) {
	f := newFixture(t)
	m := f.m
	add := func(name string, enabled bool, minutes int, ago time.Duration) string {
		t.Helper()
		id := platform.ID()
		var synced *time.Time
		if ago > 0 {
			at := m.now().Add(-ago)
			synced = &at
		}
		if _, err := m.DB.Exec(f.ctx, `INSERT INTO fw_threat_feeds(id,kind,name,url,enabled,action,confidence,sync_minutes,expiry_hours,synced_at,created_at,updated_at)
 VALUES($1,'url',$2,'https://lists.example.org/'||$2,$3,'alert',70,$4,24,$5,$6,$6)`, id, name, enabled, minutes, synced, m.now()); err != nil {
			t.Fatal(err)
		}
		return id
	}
	due := add("due", true, 60, 61*time.Minute)
	never := add("never", true, 60, 0)
	failing := add("failing", true, 60, 3*time.Hour)
	add("fresh", true, 60, 59*time.Minute)
	add("daily", true, 1440, 23*time.Hour) // each feed's own interval counts
	add("off", false, 60, 48*time.Hour)
	add("off-never", false, 60, 0)

	ids, err := m.feedsDue(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, []string{never, failing, due}) {
		t.Fatalf("due %v, want never %s, failing %s, due %s", ids, never, failing, due)
	}

	asked := map[string]int{}
	m.FeedFetch = func(_ context.Context, u string, _ http.Header) ([]byte, error) {
		name := u[strings.LastIndex(u, "/")+1:]
		asked[name]++
		if name == "failing" {
			return nil, errors.New("the feed answered HTTP 503")
		}
		return []byte("192.0.2.0/24\n"), nil
	}
	want := map[string]int{"due": 1, "never": 1, "failing": 1}
	m.syncFeedsDue(f.ctx)
	if !maps.Equal(asked, want) {
		t.Fatalf("synced %v, want %v", asked, want)
	}
	// The next round, seconds later, asks nobody again.
	f.advance(10 * time.Second)
	m.syncFeedsDue(f.ctx)
	if !maps.Equal(asked, want) {
		t.Fatalf("synced again too early: %v", asked)
	}
	// After their interval they are due once more; the daily one still waits.
	f.advance(55 * time.Minute)
	m.syncFeedsDue(f.ctx)
	if asked["fresh"] != 1 || asked["due"] != 1 || asked["daily"] != 0 {
		t.Fatalf("fresh alone was due: %v", asked)
	}
	f.advance(10 * time.Minute)
	m.syncFeedsDue(f.ctx)
	if asked["due"] != 2 || asked["never"] != 2 || asked["failing"] != 2 || asked["fresh"] != 1 || asked["daily"] != 1 || asked["off"]+asked["off-never"] != 0 {
		t.Fatalf("an hour later: %v", asked)
	}
}

func testVault(t *testing.T) *platform.Vault {
	t.Helper()
	v, err := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return v
}
