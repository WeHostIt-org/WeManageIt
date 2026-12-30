package firewall

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// Threat intel (FW6): feeds of addresses and ranges known for attacks,
// synced on a schedule, each with a confidence (0 to 100) and an action:
// alert (a match raises a Firewall Threat Intel Match alert) or block (the
// feed may also be used by active response rules, which ban). Entries not
// seen again in a successful sync expire after the feed's expiry. Matches
// are security events' and traffic records' remote addresses that a live
// entry covers. Nothing here bans anything; banning is active response's
// (response.go), through the CrowdSec, Fail2ban and Cloudflare guarded paths.

// schemaThreat is FW6's threat intel tables.
const schemaThreat = `
CREATE TABLE fw_threat_feeds(
 id uuid PRIMARY KEY, kind text NOT NULL CHECK(kind IN ('spamhaus_drop','tor_exits','abuseipdb','url','list')),
 name text NOT NULL, url text NOT NULL DEFAULT '', token text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT false, action text NOT NULL CHECK(action IN ('alert','block')),
 confidence smallint NOT NULL, sync_minutes integer NOT NULL, expiry_hours integer NOT NULL,
 state text NOT NULL DEFAULT 'unknown', message text NOT NULL DEFAULT '', entries integer NOT NULL DEFAULT 0, skipped integer NOT NULL DEFAULT 0,
 sha256 text NOT NULL DEFAULT '', synced_at timestamptz, ok_at timestamptz,
 version integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL,
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL);
CREATE UNIQUE INDEX fw_threat_feeds_name ON fw_threat_feeds(lower(name));
CREATE TABLE fw_threat_entries(
 feed_id uuid NOT NULL REFERENCES fw_threat_feeds(id) ON DELETE CASCADE, network cidr NOT NULL, note text NOT NULL DEFAULT '',
 first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL, expires_at timestamptz,
 PRIMARY KEY(feed_id, network));
CREATE INDEX fw_threat_entries_net ON fw_threat_entries USING gist(network inet_ops);
CREATE TABLE fw_threat_matches(
 feed_id uuid NOT NULL REFERENCES fw_threat_feeds(id) ON DELETE CASCADE, address inet NOT NULL, ip_truncated boolean NOT NULL DEFAULT false,
 network cidr NOT NULL, environment_ids uuid[] NOT NULL DEFAULT '{}', sources text[] NOT NULL DEFAULT '{}',
 hits bigint NOT NULL DEFAULT 0, first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL,
 PRIMARY KEY(feed_id, address));
CREATE INDEX fw_threat_matches_seen ON fw_threat_matches(last_seen);
INSERT INTO module_migrations VALUES('firewall',6);`

// Feed limits.
const (
	// feedMaxBody caps one download.
	feedMaxBody = 16 << 20
	// feedMaxEntries caps the entries kept per feed.
	feedMaxEntries = 100000
	// listMaxEntries caps the entries of a list kept in WeManageIt.
	listMaxEntries = 1000
	// feedPurpose seals feed tokens.
	feedPurpose = "firewall.feed"
	// maxFeeds caps the feeds kept, so feeds together keep at most
	// maxFeeds × feedMaxEntries entries.
	maxFeeds = 50
	// matchBatch is how many events or flow records one pass matches.
	matchBatch = 20000
)

// FeedTemplate is a feed WeManageIt knows how to read.
type FeedTemplate struct {
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	URLs        []string `json:"urls"`
	Confidence  int      `json:"confidence"`
	Action      string   `json:"action"`
	SyncMinutes int      `json:"syncMinutes"`
	ExpiryHours int      `json:"expiryHours"`
	NeedsToken  bool     `json:"needsToken"`
	// NeedsURL is set when the feed has an address of its own per account.
	NeedsURL bool `json:"needsUrl"`
	// Terms is what the provider allows, in a sentence.
	Terms string `json:"terms"`
}

// FeedCatalog are the feeds WeManageIt reads, besides any HTTPS list and
// lists kept in WeManageIt. Those with an account's own key or address are
// the account's to use under its provider's terms.
var FeedCatalog = []FeedTemplate{
	{Kind: "spamhaus_drop", Name: "Spamhaus DROP", URLs: []string{"https://www.spamhaus.org/drop/drop_v4.json", "https://www.spamhaus.org/drop/drop_v6.json"},
		Confidence: 95, Action: "block", SyncMinutes: 720, ExpiryHours: 72,
		Terms: "Free to use; Spamhaus asks for at most one download an hour."},
	{Kind: "tor_exits", Name: "Tor Exit Nodes", URLs: []string{"https://check.torproject.org/torbulkexitlist"},
		Confidence: 50, Action: "alert", SyncMinutes: 60, ExpiryHours: 24,
		Terms: "Published by the Tor Project for anyone. Tor users are not attackers as such, so it alerts by default."},
	{Kind: "abuseipdb", Name: "AbuseIPDB Blocklist", URLs: []string{"https://api.abuseipdb.com/api/v2/blacklist?confidenceMinimum=90&plaintext"},
		Confidence: 90, Action: "block", SyncMinutes: 1440, ExpiryHours: 48, NeedsToken: true,
		Terms: "Needs your own AbuseIPDB API key; the free plan allows a few downloads a day."},
	{Kind: "spamhaus_asndrop", Name: "Spamhaus ASN-DROP", URLs: []string{"https://www.spamhaus.org/drop/asndrop.json"},
		Confidence: 90, Action: "alert", SyncMinutes: 1440, ExpiryHours: 72,
		Terms: "Networks (AS numbers) Spamhaus advises not to accept traffic from. Free to use; at most one download an hour. Needs GeoIP turned on."},
	{Kind: "crowdsec_blocklist", Name: "CrowdSec Blocklist", Confidence: 90, Action: "block", SyncMinutes: 1440, ExpiryHours: 72, NeedsToken: true, NeedsURL: true,
		Terms: "Needs a Raw IP List integration in your own CrowdSec Console account, subscribed to the blocklists you want. The free plan allows one download a day."},
	{Kind: "url", Name: "Your Own Feed", Confidence: 70, Action: "alert", SyncMinutes: 360, ExpiryHours: 48,
		Terms: "Any HTTPS address serving one address or range per line, or JSON lines with a cidr or ip field."},
	{Kind: "list", Name: "Your Own List", Confidence: 80, Action: "block", SyncMinutes: 60, ExpiryHours: 720,
		Terms: "Addresses and ranges you keep in WeManageIt, each with a note and an optional end date."},
}

func feedTemplate(kind string) (FeedTemplate, bool) {
	for _, t := range FeedCatalog {
		if t.Kind == kind {
			return t, true
		}
	}
	return FeedTemplate{}, false
}

// ThreatFeed is a feed as listed. The token is never returned.
type ThreatFeed struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	URL         string     `json:"url"`
	HasToken    bool       `json:"hasToken"`
	Enabled     bool       `json:"enabled"`
	Action      string     `json:"action"`
	Confidence  int        `json:"confidence"`
	SyncMinutes int        `json:"syncMinutes"`
	ExpiryHours int        `json:"expiryHours"`
	State       string     `json:"state"`
	Message     string     `json:"message"`
	Entries     int        `json:"entries"`
	Skipped     int        `json:"skipped"`
	SyncedAt    *time.Time `json:"syncedAt"`
	OKAt        *time.Time `json:"okAt"`
	Matched24h  int64      `json:"matched24h"`
	Version     int        `json:"version"`
	UpdatedBy   string     `json:"updatedBy"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

// ListEntry is an entry of a list kept in WeManageIt.
type ListEntry struct {
	Network   string     `json:"network"`
	Note      string     `json:"note"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

// ThreatFeedInput adds or changes a feed. An empty Token keeps the one
// saved; ClearToken removes it. Entries replace a list's entries.
type ThreatFeedInput struct {
	Kind        string      `json:"kind"`
	Name        string      `json:"name"`
	URL         string      `json:"url"`
	Token       string      `json:"token"`
	ClearToken  bool        `json:"clearToken"`
	Enabled     bool        `json:"enabled"`
	Action      string      `json:"action"`
	Confidence  int         `json:"confidence"`
	SyncMinutes int         `json:"syncMinutes"`
	ExpiryHours int         `json:"expiryHours"`
	Entries     []ListEntry `json:"entries"`
	Version     int         `json:"version"`
}

func (in *ThreatFeedInput) clean(creating bool) error {
	in.Name, in.URL, in.Token = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL), strings.TrimSpace(in.Token)
	t, ok := feedTemplate(in.Kind)
	if !ok {
		return errors.New("Unknown kind of feed")
	}
	if in.Action == "" {
		in.Action = t.Action
	}
	if in.Confidence == 0 {
		in.Confidence = t.Confidence
	}
	if in.SyncMinutes == 0 {
		in.SyncMinutes = t.SyncMinutes
	}
	if in.ExpiryHours == 0 {
		in.ExpiryHours = t.ExpiryHours
	}
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || !nameRE.MatchString(in.Name):
		return errors.New("The name is 1 to 80 letters, digits, spaces and simple punctuation")
	case in.Action != "alert" && in.Action != "block":
		return errors.New("A feed alerts or blocks")
	case in.Confidence < 1 || in.Confidence > 100:
		return errors.New("Confidence is 1 to 100")
	case in.SyncMinutes < 60 || in.SyncMinutes > 10080:
		return errors.New("A feed is synced every 60 to 10,080 minutes")
	case in.ExpiryHours < 1 || in.ExpiryHours > 720:
		return errors.New("Entries expire 1 to 720 hours after they were last seen")
	case len(in.Token) > 300 || strings.ContainsAny(in.Token, " \r\n\t"):
		return errors.New("The token is a single word of at most 300 characters")
	case in.Kind != "url" && !t.NeedsToken && in.Token != "":
		return errors.New("This feed takes no token")
	case t.NeedsToken && creating && in.Token == "":
		return errMissingToken(in.Kind)
	case in.Kind == "crowdsec_blocklist" && in.Token != "" && !strings.Contains(in.Token, ":"):
		return errMissingToken(in.Kind)
	case in.Kind == "crowdsec_blocklist" && !crowdsecContent.MatchString(in.URL):
		return errors.New("The address is the integration's own, such as https://admin.api.crowdsec.net/v1/integrations/YOUR-INTEGRATION-ID/content")
	case in.Kind != "list" && len(in.Entries) > 0:
		return errors.New("Only your own lists keep entries in WeManageIt")
	case len(in.Entries) > listMaxEntries:
		return fmt.Errorf("A list keeps at most %d entries", listMaxEntries)
	}
	if in.Kind == "url" || t.NeedsURL {
		if err := checkFeedURL(in.URL); err != nil {
			return err
		}
	} else {
		in.URL = ""
	}
	seen := map[string]bool{}
	for i := range in.Entries {
		e := &in.Entries[i]
		if name, ok := parseFeedGroup(e.Network); ok {
			e.Network = name
		} else {
			p, err := parseFeedEntry(e.Network)
			if err != nil {
				return errors.New("List entry " + printable(e.Network, 60) + ": " + err.Error())
			}
			e.Network = p.String()
		}
		if seen[e.Network] {
			return errors.New("List entry " + e.Network + " is listed twice")
		}
		seen[e.Network] = true
		e.Note = strings.TrimSpace(e.Note)
		if utf8.RuneCountInString(e.Note) > 200 || strings.ContainsAny(e.Note, "\r\n\t") {
			return errors.New("A note is one line of up to 200 characters")
		}
		e.Note = printable(e.Note, 400)
	}
	if in.Entries == nil {
		in.Entries = []ListEntry{}
	}
	return nil
}

// crowdsecContent is the address of a CrowdSec Console integration's list.
var crowdsecContent = regexp.MustCompile(`^https://admin\.api\.crowdsec\.net/v1/integrations/[A-Za-z0-9-]{1,64}/content$`)

func errMissingToken(kind string) error {
	if kind == "crowdsec_blocklist" {
		return errors.New("Give the integration's user name and password as name:password")
	}
	return errors.New("Give your AbuseIPDB API key")
}

// checkFeedURL accepts an HTTPS address without credentials in it. The
// download itself refuses private and metadata addresses.
func checkFeedURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(raw) > 500 || u.Fragment != "" {
		return errors.New("The feed's address is an HTTPS address without a user name or password in it")
	}
	if a, err := netip.ParseAddr(strings.Trim(u.Hostname(), "[]")); err == nil && (probe.IsPrivate(a) || probe.IsMetadata(a)) {
		return errors.New("The feed's address is private or internal")
	}
	return nil
}

// specialRanges are never kept from a feed: matching or blocking them
// would hit your own networks, not attackers.
var specialRanges = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24",
		"192.168.0.0/16", "198.18.0.0/15", "224.0.0.0/4", "240.0.0.0/4", "::/8", "fc00::/7", "fe80::/10", "ff00::/8", "64:ff9b::/96"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// parseFeedEntry reads an address or a range from a feed, refusing ranges
// wider than a /8 (IPv4) or /16 (IPv6) and private, loopback, link-local,
// shared and multicast ones.
func parseFeedEntry(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	var p netip.Prefix
	if strings.Contains(s, "/") {
		q, err := netip.ParsePrefix(s)
		if err != nil {
			return p, errors.New("not an address or range")
		}
		p = q.Masked()
		if p.Addr().Is4In6() {
			p = netip.PrefixFrom(p.Addr().Unmap(), max(p.Bits()-96, 0)).Masked()
		}
	} else {
		a, err := netip.ParseAddr(s)
		if err != nil || a.Zone() != "" {
			return p, errors.New("not an address or range")
		}
		a = a.Unmap()
		p = netip.PrefixFrom(a, a.BitLen())
	}
	if (p.Addr().Is4() && p.Bits() < 8) || (p.Addr().Is6() && p.Bits() < 16) {
		return p, errors.New("wider than a /8 (IPv4) or /16 (IPv6)")
	}
	for _, r := range specialRanges {
		if r.Overlaps(p) {
			return p, errors.New("a private, shared, loopback, link-local or multicast range")
		}
	}
	return p, nil
}

// parseFeed reads a feed's body: one address or range per line (the first
// word; text after ; or # is a comment), or JSON lines with a cidr or ip
// field. Lines that do not read, and ranges parseFeedEntry refuses, are
// skipped and counted. At most limit entries are kept.
func parseFeed(body []byte, limit int) (entries []netip.Prefix, skipped int, truncated bool) {
	seen := map[netip.Prefix]bool{}
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		word := line
		if line[0] == '{' {
			var obj struct {
				CIDR string `json:"cidr"`
				IP   string `json:"ip"`
			}
			if json.Unmarshal([]byte(line), &obj) != nil {
				skipped++
				continue
			}
			word = firstNonEmpty(obj.CIDR, obj.IP)
			if word == "" {
				// Spamhaus ends its JSON lines with a metadata line.
				continue
			}
		} else if i := strings.IndexAny(line, " \t;#,"); i >= 0 {
			word = line[:i]
		}
		p, err := parseFeedEntry(word)
		if err != nil {
			skipped++
			continue
		}
		if seen[p] {
			continue
		}
		if len(entries) >= limit {
			truncated = true
			break
		}
		seen[p] = true
		entries = append(entries, p)
	}
	return entries, skipped, truncated
}

// feedFetch downloads a feed. With a header (a token), redirects are
// refused, so the token reaches only the address given.
func feedFetch(ctx context.Context, u string, header http.Header) ([]byte, error) {
	dialer := netguard.Guard(&net.Dialer{Timeout: 15 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
		h, _, err := net.SplitHostPort(addr)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(h)
		if err != nil || probe.IsPrivate(ip) || probe.IsMetadata(ip) {
			return errors.New("refusing a private address")
		}
		return nil
	}})
	client := &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{Proxy: nil, DialContext: dialer.DialContext, TLSHandshakeTimeout: 15 * time.Second},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(header) > 0 || req.URL.Scheme != "https" || len(via) > 3 {
				return errors.New("redirect refused")
			}
			return nil
		}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "WeManageIt")
	for k, v := range header {
		req.Header[k] = v
	}
	res, err := client.Do(req)
	if err != nil {
		// The error names the address, never the token.
		return nil, errors.New("the feed could not be reached")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("the feed answered HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, feedMaxBody+1))
	if err != nil {
		return nil, errors.New("the feed's answer could not be read")
	}
	if len(b) > feedMaxBody {
		return nil, errors.New("the feed is larger than 16 MiB")
	}
	return b, nil
}

// feedCount counts a feed's ($1) entries, networks and countries included.
const feedCount = `((SELECT count(*) FROM fw_threat_entries WHERE feed_id::text=$1)+(SELECT count(*) FROM fw_threat_groups WHERE feed_id::text=$1))`

const feedColumns = `id::text,kind,name,url,token<>'',enabled,action,confidence,sync_minutes,expiry_hours,state,message,entries,skipped,synced_at,ok_at,version,updated_by,updated_at`

func scanFeed(row pgx.Row) (ThreatFeed, error) {
	var f ThreatFeed
	err := row.Scan(&f.ID, &f.Kind, &f.Name, &f.URL, &f.HasToken, &f.Enabled, &f.Action, &f.Confidence, &f.SyncMinutes, &f.ExpiryHours, &f.State, &f.Message,
		&f.Entries, &f.Skipped, &f.SyncedAt, &f.OKAt, &f.Version, &f.UpdatedBy, &f.UpdatedAt)
	return f, err
}

func (m *Module) feeds(ctx context.Context) ([]ThreatFeed, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+feedColumns+` FROM fw_threat_feeds ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	out := []ThreatFeed{}
	for rows.Next() {
		f, err := scanFeed(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, f)
	}
	rows.Close()
	counts := map[string]int64{}
	if rows, err := m.DB.Query(ctx, `SELECT feed_id::text,count(*) FROM fw_threat_matches WHERE last_seen>=$1 GROUP BY 1`, m.now().Add(-24*time.Hour)); err == nil {
		for rows.Next() {
			var id string
			var n int64
			if rows.Scan(&id, &n) == nil {
				counts[id] = n
			}
		}
		rows.Close()
	}
	for i := range out {
		out[i].Matched24h = counts[out[i].ID]
	}
	return out, nil
}

// ThreatMatch is an address a feed lists that was seen.
type ThreatMatch struct {
	FeedID     string    `json:"feedId"`
	Feed       string    `json:"feed"`
	Action     string    `json:"action"`
	Confidence int       `json:"confidence"`
	Address    string    `json:"address"`
	Truncated  bool      `json:"truncated"`
	Network    string    `json:"network"`
	Servers    []string  `json:"servers"`
	Sources    []string  `json:"sources"`
	Hits       int64     `json:"hits"`
	FirstSeen  time.Time `json:"firstSeen"`
	LastSeen   time.Time `json:"lastSeen"`
	Geo        string    `json:"geo"`
	ASN        int64     `json:"asn,omitempty"`
	ASOrg      string    `json:"asOrg,omitempty"`
}

// ThreatView is the Threat Intel tab.
type ThreatView struct {
	Feeds []ThreatFeed `json:"feeds"`
	// Catalog is for administrators, who add feeds.
	Catalog []FeedTemplate `json:"catalog"`
	Matches []ThreatMatch  `json:"matches"`
	// Entries counts live entries across enabled feeds.
	Entries     int64     `json:"entries"`
	Matched24h  int64     `json:"matched24h"`
	Enabled     int       `json:"enabled"`
	GeneratedAt time.Time `json:"generatedAt"`
}

// envNames names Servers by ID.
func (m *Module) envNames(ctx context.Context, ids []string) map[string]string {
	out := map[string]string{}
	if len(ids) == 0 {
		return out
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments WHERE id::text=ANY($1)`, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			out[id] = name
		}
	}
	return out
}

// threatMatches lists matches the person may see, newest first: an
// administrator every match; others those seen only on Servers they may
// read (a match from Cloudflare, which has no Server, is for administrators).
func (m *Module) threatMatches(ctx context.Context, u platform.User, feed, address string, limit int) ([]ThreatMatch, error) {
	all := u.Role == "admin"
	envs := []string{}
	if !all {
		var err error
		if envs, err = m.visibleEnvs(ctx, u); err != nil {
			return nil, err
		}
	}
	var prefix *string
	if address != "" {
		p, err := parseQuery(address)
		if err != nil {
			return nil, errors.New("Search for an address or a range")
		}
		s := p.String()
		prefix = &s
	}
	rows, err := m.DB.Query(ctx, `SELECT x.feed_id::text,f.name,f.action,f.confidence,CASE WHEN x.ip_truncated THEN x.address::text ELSE host(x.address) END,x.ip_truncated,x.network::text,
 x.via,x.environment_ids::text[],x.sources,x.hits,x.first_seen,x.last_seen
 FROM fw_threat_matches x JOIN fw_threat_feeds f ON f.id=x.feed_id
 WHERE ($1 OR (cardinality(x.environment_ids)>0 AND x.environment_ids <@ $2::uuid[])) AND ($3='' OR x.feed_id::text=$3)
 AND ($4::cidr IS NULL OR x.address <<= $4::cidr OR x.address >>= $4::cidr)
 ORDER BY x.last_seen DESC LIMIT $5`, all, envs, feed, prefix, limit)
	if err != nil {
		return nil, err
	}
	out := []ThreatMatch{}
	var ids []string
	for rows.Next() {
		var x ThreatMatch
		var envIDs []string
		var via string
		if err := rows.Scan(&x.FeedID, &x.Feed, &x.Action, &x.Confidence, &x.Address, &x.Truncated, &x.Network, &via, &envIDs, &x.Sources, &x.Hits, &x.FirstSeen, &x.LastSeen); err != nil {
			rows.Close()
			return nil, err
		}
		if via != "" {
			x.Network = via
		}
		x.Servers = envIDs
		ids = append(ids, envIDs...)
		out = append(out, x)
	}
	rows.Close()
	names := m.envNames(ctx, uniq(ids))
	for i := range out {
		list := []string{}
		for _, id := range out[i].Servers {
			if n, ok := names[id]; ok {
				list = append(list, n)
			}
		}
		out[i].Servers = list
		if out[i].Sources == nil {
			out[i].Sources = []string{}
		}
		if a, err := netip.ParseAddr(out[i].Address); err == nil {
			out[i].Geo, out[i].ASN, out[i].ASOrg = m.enrich(a)
		}
	}
	return out, nil
}

// enrich looks an address up in GeoIP, when it is loaded.
func (m *Module) enrich(a netip.Addr) (string, int64, string) {
	m.geoMu.RLock()
	defer m.geoMu.RUnlock()
	if m.geo == nil {
		return "", 0, ""
	}
	return m.geo.lookup(a)
}

func (m *Module) threatView(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	v := ThreatView{Catalog: []FeedTemplate{}, GeneratedAt: m.now().UTC()}
	var err error
	if v.Feeds, err = m.feeds(ctx); err != nil {
		platform.Error(w, 500, "Could not read the threat intel feeds")
		return
	}
	if u.Role == "admin" {
		v.Catalog = FeedCatalog
	} else {
		// A feed's own address may carry a key in its query.
		for i := range v.Feeds {
			v.Feeds[i].URL = ""
		}
	}
	if v.Matches, err = m.threatMatches(ctx, u, r.URL.Query().Get("feed"), strings.TrimSpace(r.URL.Query().Get("q")), 200); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	for _, f := range v.Feeds {
		if f.Enabled {
			v.Enabled++
			v.Matched24h += f.Matched24h
		}
	}
	_ = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM fw_threat_entries t JOIN fw_threat_feeds f ON f.id=t.feed_id AND f.enabled WHERE t.expires_at IS NULL OR t.expires_at>$1)
 +(SELECT count(*) FROM fw_threat_groups t JOIN fw_threat_feeds f ON f.id=t.feed_id AND f.enabled WHERE t.expires_at IS NULL OR t.expires_at>$1)`, m.now()).Scan(&v.Entries)
	platform.JSON(w, 200, v)
}

// FeedListing is a feed's entries, for lists kept in WeManageIt and for
// looking into a downloaded feed.
type FeedListing struct {
	Feed    ThreatFeed  `json:"feed"`
	Entries []ListEntry `json:"entries"`
	More    bool        `json:"more"`
}

func (m *Module) feedEntries(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	f, err := scanFeed(m.DB.QueryRow(ctx, `SELECT `+feedColumns+` FROM fw_threat_feeds WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 404, "There is no such feed")
		return
	}
	if platform.CurrentUser(r).Role != "admin" {
		f.URL = ""
	}
	out := FeedListing{Feed: f, Entries: []ListEntry{}}
	var prefix *string
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		p, err := parseQuery(q)
		if err != nil {
			platform.Error(w, 400, "Search for an address or a range")
			return
		}
		s := p.String()
		prefix = &s
	}
	rows, err := m.DB.Query(ctx, `(SELECT network::text,note,expires_at FROM fw_threat_entries WHERE feed_id::text=$1
 AND ($2::cidr IS NULL OR network >>= $2::cidr OR network <<= $2::cidr) ORDER BY network LIMIT 1001)
 UNION ALL (SELECT name,note,expires_at FROM fw_threat_groups WHERE feed_id::text=$1 AND $2::cidr IS NULL ORDER BY name LIMIT 1001)`, id, prefix)
	if err != nil {
		platform.Error(w, 500, "Could not read the feed")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var e ListEntry
		if rows.Scan(&e.Network, &e.Note, &e.ExpiresAt) == nil {
			if len(out.Entries) == 1000 {
				out.More = true
				break
			}
			out.Entries = append(out.Entries, e)
		}
	}
	platform.JSON(w, 200, out)
}

// FeedHit is a feed listing an address.
type FeedHit struct {
	FeedID     string     `json:"feedId"`
	Feed       string     `json:"feed"`
	Action     string     `json:"action"`
	Confidence int        `json:"confidence"`
	Network    string     `json:"network"`
	Note       string     `json:"note"`
	ExpiresAt  *time.Time `json:"expiresAt"`
}

// Lookup lists the enabled feeds whose live entries hold an address, or
// its network or country.
func (m *Module) Lookup(ctx context.Context, a netip.Addr) ([]FeedHit, error) {
	rows, err := m.DB.Query(ctx, `SELECT f.id::text,f.name,f.action,f.confidence,t.network::text,t.note,t.expires_at
 FROM fw_threat_entries t JOIN fw_threat_feeds f ON f.id=t.feed_id AND f.enabled
 WHERE t.network >>= $1::inet AND (t.expires_at IS NULL OR t.expires_at>$2) ORDER BY f.confidence DESC,f.name LIMIT 50`, a.Unmap().String(), m.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FeedHit{}
	for rows.Next() {
		var h FeedHit
		if rows.Scan(&h.FeedID, &h.Feed, &h.Action, &h.Confidence, &h.Network, &h.Note, &h.ExpiresAt) == nil {
			out = append(out, h)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	groups, err := m.groupHits(ctx, a)
	return append(out, groups...), err
}

func (m *Module) lookupAddress(w http.ResponseWriter, r *http.Request) {
	a, err := netip.ParseAddr(strings.TrimSpace(r.URL.Query().Get("address")))
	if err != nil || a.Zone() != "" {
		platform.Error(w, 400, "Give one IPv4 or IPv6 address")
		return
	}
	list, err := m.Lookup(r.Context(), a)
	if err != nil {
		platform.Error(w, 500, "Could not look the address up")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) createFeed(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ThreatFeedInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid feed")
		return
	}
	if err := in.clean(true); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Token != "" && m.Vault == nil {
		platform.Error(w, 500, "Secrets cannot be sealed")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	id, now := platform.ID(), m.now().UTC()
	token := ""
	if in.Token != "" {
		token = m.Vault.SealFor(feedPurpose, id, in.Token)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the feed")
		return
	}
	defer tx.Rollback(ctx)
	var count int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM fw_threat_feeds`).Scan(&count); err != nil || count >= maxFeeds {
		platform.Error(w, 409, fmt.Sprintf("WeManageIt keeps at most %d feeds; remove one first", maxFeeds))
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO fw_threat_feeds(id,kind,name,url,token,enabled,action,confidence,sync_minutes,expiry_hours,created_by,created_at,updated_by,updated_at)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$11,$12)`, id, in.Kind, in.Name, in.URL, token, in.Enabled, in.Action, in.Confidence, in.SyncMinutes, in.ExpiryHours, u.Username, now); err != nil {
		if strings.Contains(err.Error(), "fw_threat_feeds_name") {
			platform.Error(w, 409, "Another feed has this name")
			return
		}
		platform.Error(w, 500, "Could not save the feed")
		return
	}
	if in.Kind == "list" {
		if err = m.writeList(ctx, tx, id, in.Entries, now); err != nil {
			platform.Error(w, 500, "Could not save the feed")
			return
		}
	}
	// The audit keeps the feed without its token.
	if err = platform.AuditTx(ctx, tx, r, "firewall.feed.add", id, "success", nil, feedAudit(in)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the feed")
		return
	}
	_ = live.Publish(ctx, m.DB, "/firewall/threat")
	if in.Enabled && in.Kind != "list" {
		m.syncLater(id)
	}
	f, _ := scanFeed(m.DB.QueryRow(ctx, `SELECT `+feedColumns+` FROM fw_threat_feeds WHERE id::text=$1`, id))
	platform.JSON(w, 201, f)
}

// feedAudit is a feed for the audit trail: never its token.
func feedAudit(in ThreatFeedInput) map[string]any {
	return map[string]any{"kind": in.Kind, "name": in.Name, "url": redactURL(in.URL), "enabled": in.Enabled, "action": in.Action, "confidence": in.Confidence,
		"syncMinutes": in.SyncMinutes, "expiryHours": in.ExpiryHours, "entries": len(in.Entries), "tokenChanged": in.Token != "" || in.ClearToken}
}

// redactURL drops an address's query, which may carry a key.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return ""
	}
	if u.RawQuery != "" {
		u.RawQuery = "…"
	}
	return u.String()
}

// writeList replaces a list's entries.
func (m *Module) writeList(ctx context.Context, tx pgx.Tx, id string, entries []ListEntry, now time.Time) error {
	if _, err := tx.Exec(ctx, `DELETE FROM fw_threat_entries WHERE feed_id::text=$1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM fw_threat_groups WHERE feed_id::text=$1`, id); err != nil {
		return err
	}
	for _, e := range entries {
		if name, ok := parseFeedGroup(e.Network); ok {
			if _, err := tx.Exec(ctx, `INSERT INTO fw_threat_groups(feed_id,name,note,first_seen,last_seen,expires_at) VALUES($1::uuid,$2,$3,$4,$4,$5)`,
				id, name, e.Note, now, e.ExpiresAt); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO fw_threat_entries(feed_id,network,note,first_seen,last_seen,expires_at) VALUES($1::uuid,$2::cidr,$3,$4,$4,$5)`,
			id, e.Network, e.Note, now, e.ExpiresAt); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE fw_threat_feeds SET entries=$2,state='ok',message='',synced_at=$3,ok_at=$3 WHERE id::text=$1`, id, len(entries), now)
	return err
}

func (m *Module) saveFeed(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ThreatFeedInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid feed")
		return
	}
	ctx, id, u := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the feed")
		return
	}
	defer tx.Rollback(ctx)
	before, err := scanFeed(tx.QueryRow(ctx, `SELECT `+feedColumns+` FROM fw_threat_feeds WHERE id::text=$1 FOR UPDATE`, id))
	if err != nil {
		platform.Error(w, 404, "There is no such feed")
		return
	}
	in.Kind = before.Kind
	if err := in.clean(false); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The feed changed since you opened it; reload and try again")
		return
	}
	if t, _ := feedTemplate(before.Kind); t.NeedsToken && in.Token == "" && (!before.HasToken || in.ClearToken) {
		platform.Error(w, 400, errMissingToken(before.Kind).Error())
		return
	}
	now := m.now().UTC()
	_, err = tx.Exec(ctx, `UPDATE fw_threat_feeds SET name=$2,url=$3,enabled=$4,action=$5,confidence=$6,sync_minutes=$7,expiry_hours=$8,version=version+1,updated_by=$9,updated_at=$10 WHERE id::text=$1`,
		id, in.Name, in.URL, in.Enabled, in.Action, in.Confidence, in.SyncMinutes, in.ExpiryHours, u.Username, now)
	if err == nil && (in.Token != "" || in.ClearToken) {
		token := ""
		if in.Token != "" {
			if m.Vault == nil {
				platform.Error(w, 500, "Secrets cannot be sealed")
				return
			}
			token = m.Vault.SealFor(feedPurpose, id, in.Token)
		}
		_, err = tx.Exec(ctx, `UPDATE fw_threat_feeds SET token=$2 WHERE id::text=$1`, id, token)
	}
	if err == nil && before.Kind == "list" {
		err = m.writeList(ctx, tx, id, in.Entries, now)
	}
	if err != nil {
		if strings.Contains(err.Error(), "fw_threat_feeds_name") {
			platform.Error(w, 409, "Another feed has this name")
			return
		}
		platform.Error(w, 500, "Could not save the feed")
		return
	}
	prev := map[string]any{"name": before.Name, "url": redactURL(before.URL), "enabled": before.Enabled, "action": before.Action, "confidence": before.Confidence,
		"syncMinutes": before.SyncMinutes, "expiryHours": before.ExpiryHours, "entries": before.Entries}
	if err = platform.AuditTx(ctx, tx, r, "firewall.feed.change", id, "success", prev, feedAudit(in)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the feed")
		return
	}
	_ = live.Publish(ctx, m.DB, "/firewall/threat")
	if in.Enabled && !before.Enabled && before.Kind != "list" {
		m.syncLater(id)
	}
	f, _ := scanFeed(m.DB.QueryRow(ctx, `SELECT `+feedColumns+` FROM fw_threat_feeds WHERE id::text=$1`, id))
	platform.JSON(w, 200, f)
}

// removeFeed removes a feed, its entries and its matches. Active response
// rules naming it stop using it (they are told on their next run).
func (m *Module) removeFeed(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the feed")
		return
	}
	defer tx.Rollback(ctx)
	var name string
	if err = tx.QueryRow(ctx, `DELETE FROM fw_threat_feeds WHERE id::text=$1 RETURNING name`, id).Scan(&name); err != nil {
		platform.Error(w, 404, "There is no such feed")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "firewall.feed.remove", id, "success", map[string]string{"name": name}, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the feed")
		return
	}
	_ = live.Publish(ctx, m.DB, "/firewall/threat")
	if m.Resolve != nil {
		_ = m.Resolve(ctx, "firewall-threat:"+id, "The feed was removed")
	}
	w.WriteHeader(204)
}

func (m *Module) syncFeedNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	if err := m.syncFeed(ctx, id); err != nil && !errors.Is(err, errFeedFailed) {
		platform.Error(w, 404, "There is no such feed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.feed.sync", id, "success", nil))
	f, err := scanFeed(m.DB.QueryRow(ctx, `SELECT `+feedColumns+` FROM fw_threat_feeds WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 404, "There is no such feed")
		return
	}
	platform.JSON(w, 200, f)
}

// syncHook replaces a background sync in tests.
var syncHook func(m *Module, id string)

func (m *Module) syncLater(id string) {
	if syncHook != nil {
		syncHook(m, id)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		_ = m.syncFeed(ctx, id)
	}()
}

// errFeedFailed is a sync that ran and failed; the feed records why.
var errFeedFailed = errors.New("feed sync failed")

// syncFeed downloads a feed and keeps its entries. A list kept in
// WeManageIt only drops its expired entries.
func (m *Module) syncFeed(ctx context.Context, id string) error {
	done := make(chan struct{})
	if running, busy := m.reading.LoadOrStore("feed:"+id, done); busy {
		if ch, ok := running.(chan struct{}); ok {
			select {
			case <-ch:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	defer func() {
		m.reading.Delete("feed:" + id)
		close(done)
	}()
	var kind, rawURL, sealed string
	var expiry int
	if err := m.DB.QueryRow(ctx, `SELECT kind,url,token,expiry_hours FROM fw_threat_feeds WHERE id::text=$1`, id).Scan(&kind, &rawURL, &sealed, &expiry); err != nil {
		return err
	}
	now := m.now().UTC()
	fail := func(msg string) error {
		_, _ = m.DB.Exec(ctx, `UPDATE fw_threat_feeds SET state='error',message=$2,synced_at=$3 WHERE id::text=$1`, id, clip(msg, 300), now)
		// Entries not seen again expire as usual.
		_, _ = m.DB.Exec(ctx, `DELETE FROM fw_threat_entries WHERE feed_id::text=$1 AND expires_at < $2`, id, now)
		_, _ = m.DB.Exec(ctx, `DELETE FROM fw_threat_groups WHERE feed_id::text=$1 AND expires_at < $2`, id, now)
		_ = live.Publish(ctx, m.DB, "/firewall/threat")
		return errFeedFailed
	}
	if kind == "list" {
		tag, _ := m.DB.Exec(ctx, `DELETE FROM fw_threat_entries WHERE feed_id::text=$1 AND expires_at < $2`, id, now)
		groups, _ := m.DB.Exec(ctx, `DELETE FROM fw_threat_groups WHERE feed_id::text=$1 AND expires_at < $2`, id, now)
		_, err := m.DB.Exec(ctx, `UPDATE fw_threat_feeds SET state='ok',message='',synced_at=$2,ok_at=$2,entries=`+feedCount+` WHERE id::text=$1`, id, now)
		if tag.RowsAffected()+groups.RowsAffected() > 0 {
			_ = live.Publish(ctx, m.DB, "/firewall/threat")
		}
		return err
	}
	urls := []string{rawURL}
	if t, ok := feedTemplate(kind); ok && len(t.URLs) > 0 {
		urls = t.URLs
	}
	header := http.Header{}
	if sealed != "" {
		if m.Vault == nil {
			return fail("Secrets cannot be opened")
		}
		token, _, err := m.Vault.OpenFor(feedPurpose, id, sealed)
		if err != nil {
			return fail("The feed's token could not be opened; save it again")
		}
		switch kind {
		case "abuseipdb":
			header.Set("Key", token)
			header.Set("Accept", "text/plain")
		case "crowdsec_blocklist":
			header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(token)))
		default:
			header.Set("Authorization", "Bearer "+token)
		}
	}
	if t, _ := feedTemplate(kind); t.NeedsToken && sealed == "" {
		return fail(errMissingToken(kind).Error())
	}
	fetch := m.FeedFetch
	if fetch == nil {
		fetch = feedFetch
	}
	var entries []netip.Prefix
	var groups []feedGroup
	skipped, truncated := 0, false
	sum := sha256.New()
	for _, u := range urls {
		body, err := fetch(ctx, u, header)
		if err != nil {
			// Everyone signed in sees the message: your own feed's address,
			// which only administrators see, is left out of it.
			where := "the feed"
			if kind != "url" && kind != "crowdsec_blocklist" {
				where = redactURL(u)
			}
			return fail("Could not download " + where + ": " + err.Error())
		}
		sum.Write(body)
		list, sk, tr := parseFeed(body, feedMaxEntries-len(entries))
		gr, gtr := parseFeedGroups(body, feedMaxEntries-len(groups))
		groups = append(groups, gr...)
		// parseFeed counts the lines naming a network or country as skipped.
		entries, skipped, truncated = append(entries, list...), max(skipped+sk-len(gr), 0), truncated || tr || gtr
	}
	if len(entries)+len(groups) == 0 {
		return fail("The feed held no address WeManageIt reads")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `CREATE TEMP TABLE fw_feed_load(network cidr NOT NULL) ON COMMIT DROP`); err != nil {
		return err
	}
	if _, err = tx.CopyFrom(ctx, pgx.Identifier{"fw_feed_load"}, []string{"network"}, pgx.CopyFromSlice(len(entries), func(i int) ([]any, error) { return []any{entries[i]}, nil })); err != nil {
		return err
	}
	until := now.Add(time.Duration(expiry) * time.Hour)
	if _, err = tx.Exec(ctx, `INSERT INTO fw_threat_entries(feed_id,network,first_seen,last_seen,expires_at) SELECT DISTINCT $1::uuid,network,$2::timestamptz,$2::timestamptz,$3::timestamptz FROM fw_feed_load
 ON CONFLICT(feed_id,network) DO UPDATE SET last_seen=EXCLUDED.last_seen,expires_at=EXCLUDED.expires_at`, id, now, until); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM fw_threat_entries WHERE feed_id::text=$1 AND expires_at < $2`, id, now); err != nil {
		return err
	}
	if err = writeGroups(ctx, tx, id, groups, now, until); err != nil {
		return err
	}
	state, msg := "ok", ""
	if len(groups) > 0 && m.geoLookup() == nil {
		state, msg = "warning", "Turn GeoIP on in the firewall settings: networks and countries match nothing without it"
	}
	if truncated {
		state, msg = "warning", fmt.Sprintf("Only the first %d entries are kept", feedMaxEntries)
	}
	if _, err = tx.Exec(ctx, `UPDATE fw_threat_feeds SET state=$2,message=$3,entries=`+feedCount+`,skipped=$4,sha256=$5,synced_at=$6,ok_at=$6 WHERE id::text=$1`,
		id, state, msg, skipped, hex.EncodeToString(sum.Sum(nil)), now); err != nil {
		return err
	}
	if err = live.Publish(ctx, tx, "/firewall/threat"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// feedsDue lists enabled feeds never synced or not synced for their
// interval, longest ago first. A failed sync counts as one, so a feed that
// cannot be downloaded waits for its interval too. The cast matters: without
// it PostgreSQL takes $1 for an interval and refuses the query.
func (m *Module) feedsDue(ctx context.Context) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_threat_feeds WHERE enabled AND (synced_at IS NULL OR synced_at < $1::timestamptz - make_interval(mins => sync_minutes))
 ORDER BY synced_at NULLS FIRST LIMIT 5`, m.now())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// syncFeedsDue syncs the feeds that are due, one at a time.
func (m *Module) syncFeedsDue(ctx context.Context) {
	ids, err := m.feedsDue(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "Firewall: reading the threat feeds due for a sync failed", "error", err)
		}
		return
	}
	for _, id := range ids {
		if err := m.syncFeed(ctx, id); err != nil && !errors.Is(err, errFeedFailed) && ctx.Err() == nil {
			slog.WarnContext(ctx, "Firewall: syncing a threat feed failed", "feed", id, "error", err)
		}
	}
}

// threatCursor is how far matching has read: the last security event ID
// and the last whole minute of traffic records.
type threatCursor struct {
	Event int64     `json:"event"`
	Flow  time.Time `json:"flow"`
}

func (m *Module) readCursor(ctx context.Context) (threatCursor, bool) {
	var c threatCursor
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='firewall.threat_cursor'`).Scan(&raw); err != nil {
		return c, false
	}
	return c, json.Unmarshal(raw, &c) == nil
}

func (m *Module) writeCursor(ctx context.Context, c threatCursor) {
	raw, _ := json.Marshal(c)
	_, _ = m.DB.Exec(ctx, `INSERT INTO settings(key,value) VALUES('firewall.threat_cursor',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw)
}

// matchThreats matches new security events and whole minutes of traffic
// against live entries of enabled feeds, keeps the matches, and raises an
// alert per alerting feed with new matches. Matching starts from now when
// it first runs.
func (m *Module) matchThreats(ctx context.Context) {
	var enabled bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fw_threat_feeds WHERE enabled)`).Scan(&enabled) != nil {
		return
	}
	now := m.now().UTC()
	cur, ok := m.readCursor(ctx)
	if !ok {
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(max(id),0) FROM sec_events`).Scan(&cur.Event)
		cur.Flow = now.Truncate(time.Minute).Add(-time.Minute)
		m.writeCursor(ctx, cur)
		return
	}
	if !enabled {
		// Nothing to match: keep up so turning a feed on starts from now.
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(max(id),$1) FROM sec_events`, cur.Event).Scan(&cur.Event)
		cur.Flow = now.Truncate(time.Minute).Add(-time.Minute)
		m.writeCursor(ctx, cur)
		return
	}
	hit := map[string]bool{}
	group := func(query string, args ...any) {
		ids, err := m.matchGroups(ctx, now, query, args...)
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Firewall: matching networks and countries against threat feeds failed", "error", err)
		}
		for _, id := range ids {
			hit[id] = true
		}
	}
	var upto int64
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE(max(id),$1) FROM (SELECT id FROM sec_events WHERE id>$1 ORDER BY id LIMIT $2) x`, cur.Event, matchBatch).Scan(&upto); err != nil {
		return
	}
	if upto > cur.Event {
		rows, err := m.DB.Query(ctx, `WITH ev AS (SELECT src_ip,environment_id,source,weight,at FROM sec_events WHERE id>$1 AND id<=$2 AND NOT ip_truncated AND src_ip IS NOT NULL
 AND masklen(src_ip)=CASE WHEN family(src_ip)=4 THEN 32 ELSE 128 END),
 mt AS (SELECT t.feed_id,ev.src_ip addr,(array_agg(t.network ORDER BY masklen(t.network) DESC))[1] net,
 COALESCE(array_agg(DISTINCT ev.environment_id) FILTER (WHERE ev.environment_id IS NOT NULL),'{}') envs,array_agg(DISTINCT ev.source) srcs,sum(ev.weight) hits,min(ev.at) first,max(ev.at) last
 FROM ev JOIN fw_threat_entries t ON t.network >>= ev.src_ip AND (t.expires_at IS NULL OR t.expires_at>$3) JOIN fw_threat_feeds f ON f.id=t.feed_id AND f.enabled
 GROUP BY t.feed_id,ev.src_ip)
 INSERT INTO fw_threat_matches(feed_id,address,network,environment_ids,sources,hits,first_seen,last_seen) SELECT feed_id,addr,net,envs,srcs,hits,first,last FROM mt
 ON CONFLICT(feed_id,address) DO UPDATE SET hits=fw_threat_matches.hits+EXCLUDED.hits,last_seen=GREATEST(fw_threat_matches.last_seen,EXCLUDED.last_seen),
 environment_ids=ARRAY(SELECT DISTINCT unnest(fw_threat_matches.environment_ids||EXCLUDED.environment_ids)),sources=ARRAY(SELECT DISTINCT unnest(fw_threat_matches.sources||EXCLUDED.sources))
 RETURNING feed_id::text`, cur.Event, upto, now)
		if err != nil {
			if ctx.Err() == nil {
				slog.WarnContext(ctx, "Firewall: matching events against threat feeds failed", "error", err)
			}
			return
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				hit[id] = true
			}
		}
		rows.Close()
		group(groupEvents, cur.Event, upto)
		cur.Event = upto
	}
	// Traffic: whole minutes only, as a minute's records grow while it runs.
	end := now.Truncate(time.Minute).Add(-time.Minute)
	if end.After(cur.Flow) {
		rows, err := m.DB.Query(ctx, `WITH fl AS (SELECT remote,environment_id,connections,at FROM sec_flows WHERE at>$1 AND at<=$2 AND NOT ip_truncated
 AND masklen(remote)=CASE WHEN family(remote)=4 THEN 32 ELSE 128 END),
 mt AS (SELECT t.feed_id,fl.remote addr,(array_agg(t.network ORDER BY masklen(t.network) DESC))[1] net,array_agg(DISTINCT fl.environment_id) envs,
 GREATEST(sum(fl.connections),1) hits,min(fl.at) first,max(fl.at) last
 FROM fl JOIN fw_threat_entries t ON t.network >>= fl.remote AND (t.expires_at IS NULL OR t.expires_at>$3) JOIN fw_threat_feeds f ON f.id=t.feed_id AND f.enabled
 GROUP BY t.feed_id,fl.remote)
 INSERT INTO fw_threat_matches(feed_id,address,network,environment_ids,sources,hits,first_seen,last_seen) SELECT feed_id,addr,net,envs,'{traffic}',hits,first,last FROM mt
 ON CONFLICT(feed_id,address) DO UPDATE SET hits=fw_threat_matches.hits+EXCLUDED.hits,last_seen=GREATEST(fw_threat_matches.last_seen,EXCLUDED.last_seen),
 environment_ids=ARRAY(SELECT DISTINCT unnest(fw_threat_matches.environment_ids||EXCLUDED.environment_ids)),sources=ARRAY(SELECT DISTINCT unnest(fw_threat_matches.sources||EXCLUDED.sources))
 RETURNING feed_id::text`, cur.Flow, end, now)
		if err == nil {
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					hit[id] = true
				}
			}
			rows.Close()
			group(groupFlows, cur.Flow, end)
			cur.Flow = end
		}
	}
	m.writeCursor(ctx, cur)
	if len(hit) == 0 {
		return
	}
	_ = live.Publish(ctx, m.DB, "/firewall/threat")
	for id := range hit {
		m.raiseThreat(ctx, id)
	}
}

// raiseThreat raises a feed's match alert when the feed alerts: a warning
// with the addresses it matched in the last hour.
func (m *Module) raiseThreat(ctx context.Context, id string) {
	if m.Raise == nil {
		return
	}
	var name, action string
	var n int64
	if m.DB.QueryRow(ctx, `SELECT f.name,f.action,(SELECT count(*) FROM fw_threat_matches x WHERE x.feed_id=f.id AND x.last_seen>=$2) FROM fw_threat_feeds f WHERE f.id::text=$1`,
		id, m.now().Add(-time.Hour)).Scan(&name, &action, &n) != nil || action != "alert" || n == 0 {
		return
	}
	what := "1 address"
	if n != 1 {
		what = fmt.Sprintf("%d addresses", n)
	}
	_ = m.Raise(ctx, alerts.Event{Key: "firewall-threat:" + id, Type: alerts.FirewallThreatMatch, Level: "warning", ResourceKind: "firewall", ResourceID: id, ResourceName: name,
		Title: "Threat intel match: " + name, Message: what + " listed by " + name + " seen in the last hour", Details: map[string]string{"feed": name, "addresses": fmt.Sprint(n)}})
}

// resolveThreats resolves the alerts of feeds without a match for an hour.
func (m *Module) resolveThreats(ctx context.Context) {
	if m.Resolve == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT f.id::text FROM fw_threat_feeds f WHERE f.action='alert' AND NOT EXISTS(SELECT 1 FROM fw_threat_matches x WHERE x.feed_id=f.id AND x.last_seen>=$1)`, m.now().Add(-time.Hour))
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		_ = m.Resolve(ctx, "firewall-threat:"+id, "No match for an hour")
	}
}

// pruneThreats truncates matches older than the full-address period to
// their /24 or /48, merging them, and removes matches older than the event
// period and list entries long expired.
func (m *Module) pruneThreats(ctx context.Context, s Settings) error {
	now := m.now().UTC()
	if _, err := m.DB.Exec(ctx, `WITH old AS (DELETE FROM fw_threat_matches WHERE NOT ip_truncated AND last_seen < $1 RETURNING *),
 tr AS (SELECT feed_id,network(set_masklen(address,CASE WHEN family(address)=4 THEN 24 ELSE 48 END))::inet net24,CASE WHEN via='' THEN network ELSE network(set_masklen(address,CASE WHEN family(address)=4 THEN 24 ELSE 48 END)) END network,via,environment_ids,sources,hits,first_seen,last_seen FROM old),
 envs AS (SELECT feed_id,net24,array_agg(DISTINCT e) envs FROM tr,unnest(tr.environment_ids) e GROUP BY 1,2),
 srcs AS (SELECT feed_id,net24,array_agg(DISTINCT s) srcs FROM tr,unnest(tr.sources) s GROUP BY 1,2),
 agg AS (SELECT feed_id,net24,min(network)::cidr net,max(via) via,sum(hits) hits,min(first_seen) f,max(last_seen) l FROM tr GROUP BY 1,2)
 INSERT INTO fw_threat_matches(feed_id,address,ip_truncated,network,via,environment_ids,sources,hits,first_seen,last_seen)
 SELECT a.feed_id,a.net24,true,a.net,a.via,COALESCE(e.envs,'{}'),COALESCE(s.srcs,'{}'),a.hits,a.f,a.l FROM agg a LEFT JOIN envs e USING(feed_id,net24) LEFT JOIN srcs s USING(feed_id,net24)
 ON CONFLICT(feed_id,address) DO UPDATE SET hits=fw_threat_matches.hits+EXCLUDED.hits,last_seen=GREATEST(fw_threat_matches.last_seen,EXCLUDED.last_seen),
 first_seen=LEAST(fw_threat_matches.first_seen,EXCLUDED.first_seen),
 environment_ids=ARRAY(SELECT DISTINCT unnest(fw_threat_matches.environment_ids||EXCLUDED.environment_ids)),sources=ARRAY(SELECT DISTINCT unnest(fw_threat_matches.sources||EXCLUDED.sources))`,
		now.AddDate(0, 0, -s.FullIPDays)); err != nil {
		return err
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM fw_threat_matches WHERE last_seen < $1`, now.AddDate(0, 0, -s.EventDays)); err != nil {
		return err
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM fw_threat_entries WHERE expires_at < $1`, now.Add(-24*time.Hour)); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `DELETE FROM fw_threat_groups WHERE expires_at < $1`, now.Add(-24*time.Hour))
	return err
}
