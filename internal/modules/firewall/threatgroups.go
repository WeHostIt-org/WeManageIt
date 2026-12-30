package firewall

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Threat intel about whole networks and countries: a feed may list AS
// numbers and countries beside addresses. GeoIP says which network and
// country an address belongs to, so without it these entries match
// nothing. A match keeps the group it was listed by (via).

// schemaThreatGroups adds the groups, the way a match was listed, and the
// feed kinds that came after FW6.
const schemaThreatGroups = `
ALTER TABLE fw_threat_feeds DROP CONSTRAINT IF EXISTS fw_threat_feeds_kind_check;
ALTER TABLE fw_threat_feeds ADD CONSTRAINT fw_threat_feeds_kind_check CHECK(kind IN ('spamhaus_drop','spamhaus_asndrop','tor_exits','abuseipdb','crowdsec_blocklist','url','list'));
ALTER TABLE fw_threat_matches ADD COLUMN via text NOT NULL DEFAULT '';
CREATE TABLE fw_threat_groups(
 feed_id uuid NOT NULL REFERENCES fw_threat_feeds(id) ON DELETE CASCADE, name text NOT NULL, note text NOT NULL DEFAULT '',
 first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL, expires_at timestamptz, PRIMARY KEY(feed_id, name));
CREATE INDEX fw_threat_groups_name ON fw_threat_groups(name);
INSERT INTO module_migrations VALUES('firewall',14);`

// feedGroup is a network ("AS64500") or a country ("country:NL") a feed
// lists.
type feedGroup struct{ Name, Note string }

// parseFeedGroup reads "AS64500" or "country:NL".
func parseFeedGroup(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if cc, ok := strings.CutPrefix(s, "COUNTRY:"); ok {
		if len(cc) == 2 && cc[0] >= 'A' && cc[0] <= 'Z' && cc[1] >= 'A' && cc[1] <= 'Z' {
			return "country:" + cc, true
		}
		return "", false
	}
	if num, ok := strings.CutPrefix(s, "AS"); ok {
		if n, err := strconv.ParseUint(num, 10, 32); err == nil && n > 0 {
			return "AS" + strconv.FormatUint(n, 10), true
		}
	}
	return "", false
}

// groupsOf are the names an address is listed under.
func groupsOf(country string, asn int64) []string {
	var out []string
	if asn > 0 {
		out = append(out, "AS"+strconv.FormatInt(asn, 10))
	}
	if country != "" {
		out = append(out, "country:"+country)
	}
	return out
}

// parseFeedGroups reads the AS numbers and countries of a feed's body, in
// the layouts parseFeed reads: a word per line, or JSON lines with an asn
// field (Spamhaus's ASN-DROP).
func parseFeedGroups(body []byte, limit int) (groups []feedGroup, truncated bool) {
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		word, note := line, ""
		if line[0] == '{' {
			var obj struct {
				ASN    int64  `json:"asn"`
				ASName string `json:"asname"`
			}
			if json.Unmarshal([]byte(line), &obj) != nil || obj.ASN <= 0 {
				continue
			}
			word, note = "AS"+strconv.FormatInt(obj.ASN, 10), printable(obj.ASName, 200)
		} else if i := strings.IndexAny(line, " \t;#,"); i >= 0 {
			word = line[:i]
		}
		name, ok := parseFeedGroup(word)
		if !ok || seen[name] {
			continue
		}
		if len(groups) >= limit {
			return groups, true
		}
		seen[name] = true
		groups = append(groups, feedGroup{name, note})
	}
	return groups, false
}

// writeGroups keeps a sync's groups.
func writeGroups(ctx context.Context, tx pgx.Tx, id string, groups []feedGroup, now, until time.Time) error {
	names, notes := make([]string, len(groups)), make([]string, len(groups))
	for i, g := range groups {
		names[i], notes[i] = g.Name, g.Note
	}
	if _, err := tx.Exec(ctx, `INSERT INTO fw_threat_groups(feed_id,name,note,first_seen,last_seen,expires_at)
 SELECT $1::uuid,n,t,$4::timestamptz,$4::timestamptz,$5::timestamptz FROM unnest($2::text[],$3::text[]) x(n,t)
 ON CONFLICT(feed_id,name) DO UPDATE SET note=EXCLUDED.note,last_seen=EXCLUDED.last_seen,expires_at=EXCLUDED.expires_at`, id, names, notes, now, until); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM fw_threat_groups WHERE feed_id::text=$1 AND expires_at < $2`, id, now)
	return err
}

// groupHits lists the enabled feeds listing an address's network or
// country.
func (m *Module) groupHits(ctx context.Context, a netip.Addr) ([]FeedHit, error) {
	cc, asn, _ := m.enrich(a)
	names := groupsOf(cc, asn)
	if len(names) == 0 {
		return nil, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT f.id::text,f.name,f.action,f.confidence,t.name,t.note,t.expires_at
 FROM fw_threat_groups t JOIN fw_threat_feeds f ON f.id=t.feed_id AND f.enabled
 WHERE t.name=ANY($1) AND (t.expires_at IS NULL OR t.expires_at>$2) ORDER BY f.confidence DESC,f.name LIMIT 50`, names, m.now())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (FeedHit, error) {
		var h FeedHit
		return h, row.Scan(&h.FeedID, &h.Feed, &h.Action, &h.Confidence, &h.Network, &h.Note, &h.ExpiresAt)
	})
}

// groupCandidate is an address seen in a batch, before GeoIP.
type groupCandidate struct {
	addr        netip.Addr
	envs        []string
	sources     []string
	hits        int64
	first, last time.Time
}

// Addresses seen in security events and in whole minutes of traffic, with
// the two arguments the matching pass read them by.
const (
	groupEvents = `SELECT host(src_ip),COALESCE(array_agg(DISTINCT environment_id::text) FILTER (WHERE environment_id IS NOT NULL),'{}'),array_agg(DISTINCT source),sum(weight),min(at),max(at)
 FROM sec_events WHERE id>$1 AND id<=$2 AND NOT ip_truncated AND src_ip IS NOT NULL AND masklen(src_ip)=CASE WHEN family(src_ip)=4 THEN 32 ELSE 128 END GROUP BY src_ip`
	groupFlows = `SELECT host(remote),array_agg(DISTINCT environment_id::text),ARRAY['traffic'],GREATEST(sum(connections),1),min(at),max(at)
 FROM sec_flows WHERE at>$1 AND at<=$2 AND NOT ip_truncated AND masklen(remote)=CASE WHEN family(remote)=4 THEN 32 ELSE 128 END GROUP BY remote`
)

// matchGroups keeps the matches of listed networks and countries among
// the addresses query reads, and returns the feeds with a match. An
// address a feed also lists by range is counted once, by its range.
func (m *Module) matchGroups(ctx context.Context, now time.Time, query string, args ...any) ([]string, error) {
	listed := map[string][]string{}
	rows, err := m.DB.Query(ctx, `SELECT t.name,t.feed_id::text FROM fw_threat_groups t JOIN fw_threat_feeds f ON f.id=t.feed_id AND f.enabled WHERE t.expires_at IS NULL OR t.expires_at>$1`, now)
	if err != nil {
		return nil, err
	}
	var name, feed string
	if _, err = pgx.ForEachRow(rows, []any{&name, &feed}, func() error {
		listed[name] = append(listed[name], feed)
		return nil
	}); err != nil || len(listed) == 0 {
		return nil, err
	}
	geo := m.geoLookup()
	if geo == nil {
		return nil, nil
	}
	if rows, err = m.DB.Query(ctx, query, args...); err != nil {
		return nil, err
	}
	seen, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c groupCandidate, err error) {
		var a string
		if err = row.Scan(&a, &c.envs, &c.sources, &c.hits, &c.first, &c.last); err == nil {
			c.addr, err = netip.ParseAddr(a)
		}
		return c, err
	})
	if err != nil {
		return nil, err
	}
	batch, hit := &pgx.Batch{}, map[string]bool{}
	for _, c := range seen {
		cc, asn, _ := geo.lookup(c.addr)
		done := map[string]bool{}
		for _, g := range groupsOf(cc, asn) {
			for _, id := range listed[g] {
				if done[id] {
					continue
				}
				done[id] = true
				batch.Queue(`INSERT INTO fw_threat_matches(feed_id,address,network,via,environment_ids,sources,hits,first_seen,last_seen)
 SELECT $1::uuid,$2::inet,$2::cidr,$3,$4::text[]::uuid[],$5::text[],$6,$7::timestamptz,$8::timestamptz
 WHERE NOT EXISTS(SELECT 1 FROM fw_threat_entries e WHERE e.feed_id=$1::uuid AND e.network >>= $2::inet AND (e.expires_at IS NULL OR e.expires_at>$9))
 ON CONFLICT(feed_id,address) DO UPDATE SET via=EXCLUDED.via,hits=fw_threat_matches.hits+EXCLUDED.hits,last_seen=GREATEST(fw_threat_matches.last_seen,EXCLUDED.last_seen),
 environment_ids=ARRAY(SELECT DISTINCT unnest(fw_threat_matches.environment_ids||EXCLUDED.environment_ids)),sources=ARRAY(SELECT DISTINCT unnest(fw_threat_matches.sources||EXCLUDED.sources))`,
					id, c.addr.String(), g, c.envs, c.sources, c.hits, c.first, c.last, now)
				hit[id] = true
			}
		}
	}
	if batch.Len() > 0 {
		if err = m.DB.SendBatch(ctx, batch).Close(); err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, len(hit))
	for id := range hit {
		out = append(out, id)
	}
	return out, nil
}

// Standings of a network or country, from what your own Servers saw and
// the feeds that are on.
const (
	StandingListed  = "listed"  // a feed lists the whole network or country
	StandingPoor    = "poor"    // most of its addresses were refused or are listed
	StandingMixed   = "mixed"   // some were
	StandingNothing = "nothing" // none were
)

// GroupReputation is a network or a country among the addresses seen.
type GroupReputation struct {
	// Name is "AS64500" or "country:NL"; Label the network's owner.
	Name  string `json:"name"`
	Label string `json:"label"`
	// Addresses were seen, Bad of them refused by a firewall, banned, or
	// listed by a feed.
	Addresses int   `json:"addresses"`
	Bad       int   `json:"bad"`
	Refused   int64 `json:"refused"`
	Bytes     int64 `json:"bytes"`
	// Feeds list the group itself.
	Feeds    []string `json:"feeds"`
	Standing string   `json:"standing"`
}

// GroupsView is the networks and countries of the last hours.
type GroupsView struct {
	Hours     int               `json:"hours"`
	GeoIP     bool              `json:"geoip"`
	Networks  []GroupReputation `json:"networks"`
	Countries []GroupReputation `json:"countries"`
	// Partial is set when only the busiest addresses were counted.
	Partial     bool      `json:"partial"`
	GeneratedAt time.Time `json:"generatedAt"`
}

const (
	groupAddresses = 50000 // addresses counted at most
	groupRows      = 50    // networks and countries listed at most
)

func standing(feeds, addresses, bad int) string {
	switch {
	case feeds > 0:
		return StandingListed
	case bad >= 3 && bad*2 >= addresses:
		return StandingPoor
	case bad > 0:
		return StandingMixed
	}
	return StandingNothing
}

// groupReputation gathers the addresses a person may see by network and
// country: worst standing first, then the most bad addresses.
func (m *Module) groupReputation(ctx context.Context, sc scope, hours int) (GroupsView, error) {
	now := m.now().UTC()
	v := GroupsView{Hours: hours, Networks: []GroupReputation{}, Countries: []GroupReputation{}, GeneratedAt: now}
	geo := m.geoLookup()
	if geo == nil {
		return v, nil
	}
	v.GeoIP = true
	since := now.Add(-time.Duration(hours) * time.Hour)
	table := "sec_flows"
	if hours > 24 {
		table = "sec_flows_hourly"
	}
	rows, err := m.DB.Query(ctx, `WITH ev AS (SELECT src_ip addr,sum(weight) FILTER (WHERE action IN ('block','ban','denied','rate_limited','challenge')) refused,0::bigint bytes FROM sec_events
  WHERE at>=$1 AND src_ip IS NOT NULL AND (environment_id::text=ANY($2) OR ($3 AND environment_id IS NULL)) GROUP BY src_ip),
 fl AS (SELECT remote addr,0::bigint refused,sum(bytes_in+bytes_out) bytes FROM `+table+` WHERE at>=$1 AND environment_id::text=ANY($2) AND direction IN ('in','out') GROUP BY remote),
 seen AS (SELECT addr,COALESCE(sum(refused),0) refused,sum(bytes) bytes FROM (SELECT * FROM ev UNION ALL SELECT * FROM fl) x GROUP BY addr)
 SELECT host(s.addr),s.refused::bigint,s.bytes::bigint,EXISTS(SELECT 1 FROM fw_threat_entries t JOIN fw_threat_feeds f ON f.id=t.feed_id AND f.enabled WHERE t.network >>= s.addr AND (t.expires_at IS NULL OR t.expires_at>$4))
 FROM seen s ORDER BY s.refused DESC,s.bytes DESC LIMIT $5`, since, sc.envs, sc.all, now, groupAddresses+1)
	if err != nil {
		return v, err
	}
	by := map[string]*GroupReputation{}
	var addr string
	var refused, bytes int64
	var listed bool
	n := 0
	if _, err = pgx.ForEachRow(rows, []any{&addr, &refused, &bytes, &listed}, func() error {
		if n++; n > groupAddresses {
			v.Partial = true
			return nil
		}
		a, err := netip.ParseAddr(addr)
		if err != nil {
			return nil
		}
		cc, asn, org := geo.lookup(a)
		for _, name := range groupsOf(cc, asn) {
			g := by[name]
			if g == nil {
				g = &GroupReputation{Name: name, Feeds: []string{}}
				if strings.HasPrefix(name, "AS") {
					g.Label = org
				}
				by[name] = g
			}
			g.Addresses++
			g.Refused += refused
			g.Bytes += bytes
			if refused > 0 || listed {
				g.Bad++
			}
		}
		return nil
	}); err != nil {
		return v, err
	}
	names := make([]string, 0, len(by))
	for name := range by {
		names = append(names, name)
	}
	if rows, err = m.DB.Query(ctx, `SELECT t.name,f.name FROM fw_threat_groups t JOIN fw_threat_feeds f ON f.id=t.feed_id AND f.enabled
 WHERE t.name=ANY($1) AND (t.expires_at IS NULL OR t.expires_at>$2) ORDER BY f.confidence DESC,f.name`, names, now); err != nil {
		return v, err
	}
	var name, feed string
	if _, err = pgx.ForEachRow(rows, []any{&name, &feed}, func() error {
		by[name].Feeds = append(by[name].Feeds, feed)
		return nil
	}); err != nil {
		return v, err
	}
	for name, g := range by {
		g.Standing = standing(len(g.Feeds), g.Addresses, g.Bad)
		if strings.HasPrefix(name, "AS") {
			v.Networks = append(v.Networks, *g)
		} else {
			v.Countries = append(v.Countries, *g)
		}
	}
	v.Networks, v.Countries = worstFirst(v.Networks), worstFirst(v.Countries)
	return v, nil
}

func worstFirst(list []GroupReputation) []GroupReputation {
	rank := map[string]int{StandingListed: 0, StandingPoor: 1, StandingMixed: 2, StandingNothing: 3}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		switch {
		case rank[a.Standing] != rank[b.Standing]:
			return rank[a.Standing] < rank[b.Standing]
		case a.Bad != b.Bad:
			return a.Bad > b.Bad
		case a.Bytes != b.Bytes:
			return a.Bytes > b.Bytes
		}
		return a.Name < b.Name
	})
	return list[:min(len(list), groupRows)]
}

func (m *Module) threatGroups(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	hours, err := queryHours(r)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	sc, err := m.scopeOf(ctx, platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not read the networks and countries")
		return
	}
	v, err := m.groupReputation(ctx, sc, hours)
	if err != nil {
		platform.Error(w, 500, "Could not read the networks and countries")
		return
	}
	platform.JSON(w, 200, v)
}

// queryHours reads ?hours= (24, or up to 7 days).
func queryHours(r *http.Request) (int, error) {
	q := r.URL.Query().Get("hours")
	if q == "" {
		return 24, nil
	}
	n, err := strconv.Atoi(q)
	if err != nil || n < 1 || n > 168 {
		return 0, errors.New("Choose 1 to 168 hours")
	}
	return n, nil
}
