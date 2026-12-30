package firewall

// FW8: investigation pages. One address (or range) gathers what every
// source saw of it, one Server gathers its firewall posture, and one
// person gathers their firewall actions from the audit log. All of it is
// read-only and filtered to the Servers the caller may read in the query;
// nothing here changes a Server. Notes are the one thing written: text
// about an address, cleaned and capped, kept 30 days whole and then only
// as the address's network.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// schemaInvestigate is FW8's tables: notes on addresses, saved hunts,
// report schedules and their runs, and hourly event counts kept longer
// than the events themselves.
const schemaInvestigate = `
CREATE TABLE fw_ip_notes(
 id uuid PRIMARY KEY, address inet NOT NULL, ip_truncated boolean NOT NULL DEFAULT false, text text NOT NULL,
 author_id text NOT NULL, author_name text NOT NULL DEFAULT '', created_at timestamptz NOT NULL,
 archived_at timestamptz, archived_by text NOT NULL DEFAULT '');
CREATE INDEX fw_ip_notes_address ON fw_ip_notes USING gist(address inet_ops);
CREATE INDEX fw_ip_notes_created ON fw_ip_notes(created_at);
CREATE TABLE fw_hunts(
 id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '', query jsonb NOT NULL,
 shared boolean NOT NULL DEFAULT false, owner_id text NOT NULL, owner_name text NOT NULL DEFAULT '', version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, archived_at timestamptz);
CREATE INDEX fw_hunts_owner ON fw_hunts(owner_id) WHERE archived_at IS NULL;
CREATE TABLE fw_report_schedules(
 id uuid PRIMARY KEY, name text NOT NULL, kind text NOT NULL CHECK(kind IN ('attacks','exposure','bans','hunt')),
 hunt_id uuid REFERENCES fw_hunts(id), cadence text NOT NULL CHECK(cadence IN ('daily','weekly','monthly')),
 enabled boolean NOT NULL DEFAULT true, owner_id text NOT NULL, owner_name text NOT NULL DEFAULT '', version integer NOT NULL DEFAULT 1,
 next_at timestamptz NOT NULL, last_at timestamptz, last_state text NOT NULL DEFAULT '', last_message text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, archived_at timestamptz);
CREATE INDEX fw_report_schedules_due ON fw_report_schedules(next_at) WHERE enabled AND archived_at IS NULL;
CREATE TABLE fw_report_runs(
 id uuid PRIMARY KEY, schedule_id uuid REFERENCES fw_report_schedules(id), kind text NOT NULL, title text NOT NULL,
 owner_id text NOT NULL, period_from timestamptz NOT NULL, period_to timestamptz NOT NULL, report jsonb NOT NULL,
 sha256 text NOT NULL, size integer NOT NULL, redacted boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL,
 environment_ids text[] NOT NULL DEFAULT '{}', all_servers boolean NOT NULL DEFAULT true);
CREATE INDEX fw_report_runs_owner ON fw_report_runs(owner_id, created_at DESC);
CREATE INDEX fw_report_runs_created ON fw_report_runs(created_at);
CREATE TABLE sec_event_hours(
 hour timestamptz NOT NULL, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 source text NOT NULL, action text NOT NULL, events bigint NOT NULL);
CREATE UNIQUE INDEX sec_event_hours_key ON sec_event_hours(hour, COALESCE(environment_id,'00000000-0000-0000-0000-000000000000'::uuid), source, action);
CREATE INDEX sec_event_hours_env ON sec_event_hours(environment_id, hour);
INSERT INTO module_migrations VALUES('firewall',10);`

// InvestigateRight lets its holder write notes on addresses, share saved
// hunts, schedule reports and look up reverse DNS. None of these change a
// Server, so the right needs no Server access; what each shows is still
// filtered to the Servers the holder may read.
const InvestigateRight = "firewall.investigate"

// Limits of investigations.
const (
	noteMaxLen = 2000
	// notesPerAddress caps the notes shown for one address.
	notesPerAddress = 50
	// rdnsPerHour caps one person's reverse DNS lookups.
	rdnsPerHour = 30
	// rdnsTimeout bounds one lookup.
	rdnsTimeout = 3 * time.Second
	// investigateRows caps each list on an investigation page.
	investigateRows = 50
)

// mayInvestigate: administrators and holders of InvestigateRight.
func (m *Module) mayInvestigate(ctx context.Context, u platform.User) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, InvestigateRight))
}

// NamedCount is a name and how many events it stands for.
type NamedCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// ServerCount is a Server and how many events it saw.
type ServerCount struct {
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	Events        int64     `json:"events"`
	LastSeen      time.Time `json:"lastSeen"`
}

// IPNote is a note on an address.
type IPNote struct {
	ID         string     `json:"id"`
	Address    string     `json:"address"`
	Truncated  bool       `json:"truncated"`
	Text       string     `json:"text"`
	AuthorID   string     `json:"authorId"`
	Author     string     `json:"author"`
	CreatedAt  time.Time  `json:"createdAt"`
	ArchivedAt *time.Time `json:"archivedAt,omitempty"`
	// Mine is whether the caller wrote it (and may archive it).
	Mine bool `json:"mine"`
}

// IPResponse is an active response ban of the address.
type IPResponse struct {
	ID        string    `json:"id"`
	Rule      string    `json:"rule"`
	State     string    `json:"state"`
	Address   string    `json:"address"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// IPCloudflareRule is a Cloudflare access rule WeManageIt made for it.
type IPCloudflareRule struct {
	ID        string    `json:"id"`
	Zone      string    `json:"zone"`
	Mode      string    `json:"mode"`
	Value     string    `json:"value"`
	State     string    `json:"state"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// IPAlert is an intrusion detection alert involving it.
type IPAlert struct {
	ID            string    `json:"id"`
	At            time.Time `json:"at"`
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	Signature     string    `json:"signature"`
	Severity      int       `json:"severity"`
	Source        string    `json:"source"`
	Destination   string    `json:"destination"`
}

// IPFlow is traffic between a Server and it.
type IPFlow struct {
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	Ports         []int     `json:"ports"`
	BytesIn       int64     `json:"bytesIn"`
	BytesOut      int64     `json:"bytesOut"`
	Connections   int64     `json:"connections"`
	LastSeen      time.Time `json:"lastSeen"`
}

// AddressInvestigation is everything WeManageIt knows of an address or a
// range, from the Servers the caller may read.
type AddressInvestigation struct {
	Query string `json:"query"`
	// Single is true for one address (feeds and reverse DNS need one).
	Single bool   `json:"single"`
	Geo    string `json:"geo"`
	ASN    int64  `json:"asn,omitempty"`
	ASOrg  string `json:"asOrg"`
	// Names are names Servers resolved to it (from DNS answers they saw).
	Names     []string      `json:"names"`
	FirstSeen *time.Time    `json:"firstSeen"`
	LastSeen  *time.Time    `json:"lastSeen"`
	Events    int64         `json:"events"`
	BySource  []NamedCount  `json:"bySource"`
	ByAction  []NamedCount  `json:"byAction"`
	Rules     []NamedCount  `json:"rules"`
	Ports     []NamedCount  `json:"ports"`
	Servers   []ServerCount `json:"servers"`
	Recent    []Event       `json:"recent"`
	// Requests are HTTP requests from it (proxies; Cloudflare for
	// administrators).
	Requests   []Event            `json:"requests"`
	Blocks     []MergedBlock      `json:"blocks"`
	Responses  []IPResponse       `json:"responses"`
	Cloudflare []IPCloudflareRule `json:"cloudflare"`
	FeedHits   []FeedHit          `json:"feedHits"`
	Matches    []ThreatMatch      `json:"matches"`
	Alerts     []IPAlert          `json:"alerts"`
	Flows      []IPFlow           `json:"flows"`
	Notes      []IPNote           `json:"notes"`
	// Cases name the address; Detections are hits with it in 30 days.
	Cases      []LinkedCase      `json:"cases"`
	Detections []LinkedDetection `json:"detections"`
	// Protected is whether Never Ban or another guard protects it; only
	// administrators are told, so nobody can probe for protected
	// addresses.
	Protected *bool `json:"protected,omitempty"`
	// Truncated counts events kept only as the address's network (older
	// than the full-address days); they are not in these totals.
	Truncated   int64     `json:"truncated"`
	FullIPDays  int       `json:"fullIpDays"`
	CanNote     bool      `json:"canNote"`
	CanRDNS     bool      `json:"canReverseDns"`
	CanBlock    bool      `json:"canBlock"`
	GeneratedAt time.Time `json:"generatedAt"`
}

// scope is who sees what: the Servers a person may read, and whether
// events without a Server (Cloudflare) are theirs to see.
type scope struct {
	envs []string
	all  bool
}

func (m *Module) scopeOf(ctx context.Context, u platform.User) (scope, error) {
	if u.Role == "admin" || m.CanRead == nil {
		envs, err := m.visibleEnvs(ctx, u)
		return scope{envs: envs, all: true}, err
	}
	envs, err := m.visibleEnvs(ctx, u)
	return scope{envs: envs}, err
}

func (m *Module) investigateAddress(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	q := strings.TrimSpace(r.URL.Query().Get("address"))
	p, err := parseQuery(q)
	if err != nil || q == "" {
		platform.Error(w, 400, "Give an IPv4 or IPv6 address or a range")
		return
	}
	if p.Bits() < minPrefix(p) {
		platform.Error(w, 400, "Give a range of at most a /16 (IPv4) or a /32 (IPv6)")
		return
	}
	v, err := m.investigate(ctx, u, p)
	if err != nil {
		platform.Error(w, 500, "Investigating the address failed")
		return
	}
	platform.JSON(w, 200, v)
}

// minPrefix keeps ranges small enough to answer quickly.
func minPrefix(p netip.Prefix) int {
	if p.Addr().Is4() {
		return 16
	}
	return 32
}

// investigate gathers the address page.
func (m *Module) investigate(ctx context.Context, u platform.User, p netip.Prefix) (AddressInvestigation, error) {
	s, err := m.Settings(ctx)
	if err != nil {
		return AddressInvestigation{}, err
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return AddressInvestigation{}, err
	}
	admin := u.Role == "admin"
	single := p.IsSingleIP()
	v := AddressInvestigation{Query: displayPrefix(p), Single: single, FullIPDays: s.FullIPDays, GeneratedAt: m.now().UTC(),
		Names: []string{}, BySource: []NamedCount{}, ByAction: []NamedCount{}, Rules: []NamedCount{}, Ports: []NamedCount{}, Servers: []ServerCount{},
		Recent: []Event{}, Requests: []Event{}, Blocks: []MergedBlock{}, Responses: []IPResponse{}, Cloudflare: []IPCloudflareRule{},
		FeedHits: []FeedHit{}, Matches: []ThreatMatch{}, Alerts: []IPAlert{}, Flows: []IPFlow{}, Notes: []IPNote{}}
	v.Geo, v.ASN, v.ASOrg = m.enrich(p.Addr())
	cidr := p.String()
	// Totals of whole addresses; truncated rows are counted apart, since a
	// /24 cannot say which of its addresses was seen.
	where := `(s.environment_id = ANY($1::uuid[]) OR ($2 AND s.environment_id IS NULL)) AND s.src_ip <<= $3::cidr`
	if err := m.DB.QueryRow(ctx, `SELECT min(s.at),max(s.at),COALESCE(sum(s.weight),0) FROM sec_events s WHERE `+where+` AND NOT s.ip_truncated`,
		sc.envs, sc.all, cidr).Scan(&v.FirstSeen, &v.LastSeen, &v.Events); err != nil {
		return v, err
	}
	if tp, err := TruncatedPrefix(p.Addr().String()); err == nil && (p.Bits() >= tp.Bits()) {
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(s.weight),0) FROM sec_events s WHERE (s.environment_id::text = ANY($1) OR ($2 AND s.environment_id IS NULL)) AND s.ip_truncated AND s.src_ip = $3::inet`,
			sc.envs, sc.all, tp.String()).Scan(&v.Truncated)
	}
	group := func(col string, limit int) []NamedCount {
		out := []NamedCount{}
		rows, err := m.DB.Query(ctx, `SELECT `+col+`,sum(s.weight) FROM sec_events s WHERE `+where+` AND NOT s.ip_truncated GROUP BY 1 HAVING `+col+` <> '' ORDER BY 2 DESC,1 LIMIT `+strconv.Itoa(limit), sc.envs, sc.all, cidr)
		if err != nil {
			return out
		}
		defer rows.Close()
		for rows.Next() {
			var c NamedCount
			if rows.Scan(&c.Name, &c.Count) == nil {
				out = append(out, c)
			}
		}
		return out
	}
	v.BySource = group("s.source", 20)
	v.ByAction = group("s.action", 20)
	v.Rules = group("s.rule", 20)
	v.Ports = group("COALESCE(s.port::text,'')", 20)
	rows, err := m.DB.Query(ctx, `SELECT s.environment_id::text,e.name,sum(s.weight),max(s.at) FROM sec_events s JOIN environments e ON e.id=s.environment_id
 WHERE `+where+` AND NOT s.ip_truncated GROUP BY 1,2 ORDER BY 3 DESC LIMIT 100`, sc.envs, sc.all, cidr)
	if err == nil {
		for rows.Next() {
			var c ServerCount
			if rows.Scan(&c.EnvironmentID, &c.Server, &c.Events, &c.LastSeen) == nil {
				v.Servers = append(v.Servers, c)
			}
		}
		rows.Close()
	}
	if v.Recent, err = m.queryEvents(ctx, eventFilter{Envs: sc.envs, All: sc.all, Prefix: &p, Limit: investigateRows}); err != nil {
		return v, err
	}
	httpSources := []string{"pangolin", "traefik"}
	if sc.all {
		httpSources = append(httpSources, "cloudflare")
	}
	if v.Requests, err = m.queryEvents(ctx, eventFilter{Envs: sc.envs, All: sc.all, Prefix: &p, Sources: httpSources, Limit: investigateRows}); err != nil {
		return v, err
	}
	// Names from DNS answers the caller's Servers saw.
	rows, err = m.DB.Query(ctx, `SELECT DISTINCT name FROM sec_dns_names WHERE environment_id::text=ANY($1) AND address <<= $2::cidr ORDER BY name LIMIT 20`, sc.envs, cidr)
	if err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				v.Names = append(v.Names, n)
			}
		}
		rows.Close()
	}
	// Blocks now, from every source, on readable Servers.
	all, _ := m.collectBlocks(ctx)
	visible := m.visibleTo(ctx, u)
	kept := []Block{}
	for _, b := range all {
		if visible(b.EnvironmentID) && covered(normalizeAddress(b.Address), p) {
			kept = append(kept, b)
		}
	}
	v.Blocks = mergeBlocks(kept)
	// Active response bans shown when the caller may read every Server
	// they reach, as the Active Response tab does.
	rows, err = m.DB.Query(ctx, `SELECT id::text,rule_name,state,CASE WHEN ip_truncated THEN address::text ELSE host(address) END,created_at,expires_at FROM fw_active_responses
 WHERE (address <<= $1::cidr OR address >>= $1::cidr) AND ($2 OR (cardinality(environment_ids)>0 AND environment_ids <@ $3::uuid[])) ORDER BY created_at DESC LIMIT 50`, cidr, admin, sc.envs)
	if err == nil {
		for rows.Next() {
			var x IPResponse
			if rows.Scan(&x.ID, &x.Rule, &x.State, &x.Address, &x.CreatedAt, &x.ExpiresAt) == nil {
				v.Responses = append(v.Responses, x)
			}
		}
		rows.Close()
	}
	if admin {
		rows, err = m.DB.Query(ctx, `SELECT id::text,zone_name,mode,value,state,expires_at FROM fw_cloudflare_rules
 WHERE kind='access_rule' AND (CASE WHEN value ~ '^[0-9A-Fa-f:.]+(/[0-9]{1,3})?$' THEN value::inet <<= $1::cidr OR value::inet >>= $1::cidr ELSE false END) ORDER BY created_at DESC LIMIT 50`, cidr)
		if err == nil {
			for rows.Next() {
				var x IPCloudflareRule
				if rows.Scan(&x.ID, &x.Zone, &x.Mode, &x.Value, &x.State, &x.ExpiresAt) == nil {
					v.Cloudflare = append(v.Cloudflare, x)
				}
			}
			rows.Close()
		}
		protected := false
		for _, r := range m.protectedRanges(ctx, s) {
			if r.Overlaps(p) {
				protected = true
				break
			}
		}
		v.Protected = &protected
	}
	if single {
		if hits, err := m.Lookup(ctx, p.Addr()); err == nil {
			v.FeedHits = hits
		}
	}
	l := m.linked(ctx, u, LinkedQuery{Address: p, Since: m.now().AddDate(0, 0, -30), Until: m.now().Add(time.Minute), Limit: investigateRows})
	v.Cases, v.Detections = l.Cases, l.Detections
	if matches, err := m.threatMatches(ctx, u, "", cidr, investigateRows); err == nil {
		v.Matches = matches
	}
	rows, err = m.DB.Query(ctx, `SELECT a.id::text,a.at,a.environment_id::text,e.name,a.signature,a.severity,COALESCE(host(a.src_ip),''),COALESCE(host(a.dst_ip),'')
 FROM sec_ids_alerts a JOIN environments e ON e.id=a.environment_id
 WHERE a.environment_id::text=ANY($1) AND NOT a.ip_truncated AND (a.src_ip <<= $2::cidr OR a.dst_ip <<= $2::cidr) ORDER BY a.at DESC LIMIT 50`, sc.envs, cidr)
	if err == nil {
		for rows.Next() {
			var x IPAlert
			if rows.Scan(&x.ID, &x.At, &x.EnvironmentID, &x.Server, &x.Signature, &x.Severity, &x.Source, &x.Destination) == nil {
				v.Alerts = append(v.Alerts, x)
			}
		}
		rows.Close()
	}
	rows, err = m.DB.Query(ctx, `SELECT f.environment_id::text,e.name,array_agg(DISTINCT f.port) FILTER (WHERE f.port>0),sum(f.bytes_in),sum(f.bytes_out),sum(f.connections),max(f.at)
 FROM sec_flows_hourly f JOIN environments e ON e.id=f.environment_id
 WHERE f.environment_id=ANY($1::uuid[]) AND NOT f.ip_truncated AND f.remote <<= $2::cidr GROUP BY 1,2 ORDER BY sum(f.bytes_in)+sum(f.bytes_out) DESC LIMIT 50`, sc.envs, cidr)
	if err == nil {
		for rows.Next() {
			var x IPFlow
			var ports []int32
			if rows.Scan(&x.EnvironmentID, &x.Server, &ports, &x.BytesIn, &x.BytesOut, &x.Connections, &x.LastSeen) == nil {
				x.Ports = []int{}
				for i, pt := range ports {
					if i == 20 {
						break
					}
					x.Ports = append(x.Ports, int(pt))
				}
				v.Flows = append(v.Flows, x)
			}
		}
		rows.Close()
	}
	sort.Slice(v.Flows, func(i, j int) bool {
		return v.Flows[i].BytesIn+v.Flows[i].BytesOut > v.Flows[j].BytesIn+v.Flows[j].BytesOut
	})
	v.CanNote = m.mayInvestigate(ctx, u)
	v.CanRDNS = v.CanNote && s.ReverseDNS && single && rdnsPublic(p.Addr())
	v.CanBlock = admin
	if v.CanNote {
		v.Notes, _ = m.notesFor(ctx, u, p)
	}
	return v, nil
}

// displayPrefix shows one address without /32 or /128.
func displayPrefix(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// notesFor lists notes on addresses inside p (and on the network a
// truncated note keeps), newest first.
func (m *Module) notesFor(ctx context.Context, u platform.User, p netip.Prefix) ([]IPNote, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,CASE WHEN ip_truncated THEN address::text ELSE host(address) END,ip_truncated,text,author_id,author_name,created_at,archived_at
 FROM fw_ip_notes WHERE archived_at IS NULL AND (address <<= $1::cidr OR address >>= $1::cidr) ORDER BY created_at DESC LIMIT $2`, p.String(), notesPerAddress)
	if err != nil {
		return []IPNote{}, err
	}
	defer rows.Close()
	out := []IPNote{}
	for rows.Next() {
		var n IPNote
		if rows.Scan(&n.ID, &n.Address, &n.Truncated, &n.Text, &n.AuthorID, &n.Author, &n.CreatedAt, &n.ArchivedAt) == nil {
			n.Mine = n.AuthorID == u.ID
			out = append(out, n)
		}
	}
	return out, rows.Err()
}

// NoteInput is a note to add.
type NoteInput struct {
	Address string `json:"address"`
	Text    string `json:"text"`
}

// ipLiteral finds addresses written in a note's text, to keep them only
// as networks once the note is older than the full-address days.
var ipLiteral = regexp.MustCompile(`(?i)\b(?:\d{1,3}\.){3}\d{1,3}\b|\b[0-9a-f]{0,4}(?::[0-9a-f]{0,4}){2,7}\b`)

// cleanNote masks what looks like a credential (people paste log lines),
// drops control and direction characters and caps the length.
func cleanNote(s string) string {
	if len(s) > 4*noteMaxLen {
		s = s[:4*noteMaxLen]
	}
	return strings.TrimSpace(printable(search.RedactText(s), noteMaxLen))
}

func (m *Module) addNote(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayInvestigate(ctx, u) {
		platform.Error(w, 403, "Needs the Firewall Investigations right")
		return
	}
	var in NoteInput
	if err := decodeLimited(w, r, &in, 16<<10); err != nil {
		platform.Error(w, 400, "Invalid note")
		return
	}
	a, err := netip.ParseAddr(strings.TrimSpace(in.Address))
	if err != nil {
		platform.Error(w, 400, "Give one IPv4 or IPv6 address")
		return
	}
	text := cleanNote(in.Text)
	if text == "" {
		platform.Error(w, 400, "Write the note")
		return
	}
	n := IPNote{ID: platform.ID(), Address: a.Unmap().String(), Text: text, AuthorID: u.ID, Author: u.Username, CreatedAt: m.now().UTC(), Mine: true}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Saving the note failed")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO fw_ip_notes(id,address,text,author_id,author_name,created_at) VALUES($1,$2::inet,$3,$4,$5,$6)`,
		n.ID, n.Address, n.Text, n.AuthorID, n.Author, n.CreatedAt); err != nil {
		platform.Error(w, 500, "Saving the note failed")
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "firewall.note.add", n.ID, "success", map[string]any{"address": n.Address, "length": len(n.Text)})); err != nil {
		platform.Error(w, 500, "Saving the note failed")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Saving the note failed")
		return
	}
	live.Publish(ctx, m.DB, "/firewall/investigate")
	platform.JSON(w, 201, n)
}

func (m *Module) archiveNote(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayInvestigate(ctx, u) {
		platform.Error(w, 403, "Needs the Firewall Investigations right")
		return
	}
	id := r.PathValue("id")
	if !uuidLike(id) {
		platform.Error(w, 404, "Note not found")
		return
	}
	var author string
	if err := m.DB.QueryRow(ctx, `SELECT author_id FROM fw_ip_notes WHERE id=$1 AND archived_at IS NULL`, id).Scan(&author); err != nil {
		platform.Error(w, 404, "Note not found")
		return
	}
	if author != u.ID && u.Role != "admin" {
		platform.Error(w, 403, "Only its author or an administrator may archive a note")
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE fw_ip_notes SET archived_at=$2,archived_by=$3 WHERE id=$1`, id, m.now().UTC(), u.Username); err != nil {
		platform.Error(w, 500, "Archiving the note failed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.note.archive", id, "success", nil))
	live.Publish(ctx, m.DB, "/firewall/investigate")
	w.WriteHeader(204)
}

// truncateNotes keeps notes older than FullIPDays only with their
// address's network, and redacts addresses written in their text the same
// way.
func (m *Module) truncateNotes(ctx context.Context, s Settings) error {
	cut := m.now().Add(-time.Duration(s.FullIPDays) * 24 * time.Hour)
	rows, err := m.DB.Query(ctx, `SELECT id::text,text FROM fw_ip_notes WHERE NOT ip_truncated AND created_at < $1 LIMIT 5000`, cut)
	if err != nil {
		return err
	}
	type note struct{ id, text string }
	var list []note
	for rows.Next() {
		var n note
		if rows.Scan(&n.id, &n.text) == nil {
			list = append(list, n)
		}
	}
	rows.Close()
	for _, n := range list {
		if _, err := m.DB.Exec(ctx, `UPDATE fw_ip_notes SET address=network(set_masklen(address, CASE WHEN family(address)=4 THEN 24 ELSE 48 END))::inet,ip_truncated=true,text=$2 WHERE id=$1`,
			n.id, redactAddresses(n.text)); err != nil {
			return err
		}
	}
	return nil
}

// redactAddresses replaces each address in a text with its network; one
// already written as a network keeps that
// network when it is wider.
func redactAddresses(s string) string {
	var b strings.Builder
	last := 0
	for _, loc := range ipLiteral.FindAllStringIndex(s, -1) {
		lit := s[loc[0]:loc[1]]
		a, err := netip.ParseAddr(lit)
		if err != nil {
			continue
		}
		p, err := TruncatedPrefix(a.String())
		if err != nil {
			continue
		}
		end := loc[1]
		// A network written after it: keep it when it is no narrower than
		// the truncated one.
		if end < len(s) && s[end] == '/' {
			j := end + 1
			for j < len(s) && j-end <= 3 && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			if bits, err := strconv.Atoi(s[end+1 : j]); err == nil {
				end = j
				if bits < p.Bits() {
					if q, err := a.Prefix(bits); err == nil {
						p = q
					}
				}
			}
		}
		b.WriteString(s[last:loc[0]])
		b.WriteString(p.String())
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// ReverseDNS is the answer to a reverse DNS lookup.
type ReverseDNS struct {
	Address string   `json:"address"`
	Names   []string `json:"names"`
	Error   string   `json:"error,omitempty"`
}

// reverseDNS asks Core's resolver for an address's PTR names, when the
// settings allow it, for holders of the right, at most rdnsPerHour a
// person. The question reaches the address's DNS servers, so it is never
// asked by itself.
func (m *Module) reverseDNS(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayInvestigate(ctx, u) {
		platform.Error(w, 403, "Needs the Firewall Investigations right")
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Reading the settings failed")
		return
	}
	if !s.ReverseDNS {
		platform.Error(w, 409, "Reverse DNS lookups are off in the firewall settings")
		return
	}
	var in struct {
		Address string `json:"address"`
	}
	if err := decodeLimited(w, r, &in, 1<<10); err != nil {
		platform.Error(w, 400, "Give one IPv4 or IPv6 address")
		return
	}
	a, err := netip.ParseAddr(strings.TrimSpace(in.Address))
	if err != nil {
		platform.Error(w, 400, "Give one IPv4 or IPv6 address")
		return
	}
	if !rdnsPublic(a) {
		// Core's resolver may answer private zones; their names stay inside.
		platform.Error(w, 400, "Reverse DNS is looked up for public addresses only")
		return
	}
	if !m.rdnsAllowed(u.ID) {
		platform.Error(w, 429, "Too many reverse DNS lookups; try again within the hour")
		return
	}
	lookup := m.LookupAddr
	if lookup == nil {
		lookup = net.DefaultResolver.LookupAddr
	}
	lctx, cancel := context.WithTimeout(ctx, rdnsTimeout)
	defer cancel()
	out := ReverseDNS{Address: a.Unmap().String(), Names: []string{}}
	// A lookup someone asks for reads nothing it changes, so it may be
	// answered from the cache like a page (docs/PERFORMANCE.md).
	var names []string
	raw, err := m.Perf.Remember(perfcache.Page(lctx), perfcache.DNS, "reverse-dns", []string{out.Address}, func(ctx context.Context) ([]byte, error) {
		found, err := lookup(ctx, out.Address)
		if err != nil {
			return nil, err
		}
		return json.Marshal(found)
	})
	if err == nil {
		err = json.Unmarshal(raw, &names)
	}
	if err != nil {
		out.Error = "No reverse DNS name was found"
	}
	for _, n := range names {
		if c := cleanName(n); c != "" && len(out.Names) < 10 {
			out.Names = append(out.Names, c)
		}
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.reverse_dns", out.Address, "success", map[string]any{"names": len(out.Names)}))
	platform.JSON(w, 200, out)
}

// rdnsRefused are ranges whose reverse zones are private, local or embed
// another address (6to4, NAT64): asking for them could only reveal names
// from Core's own network.
var rdnsRefused = func() []netip.Prefix {
	out := append([]netip.Prefix{}, specialRanges...)
	for _, s := range []string{"255.255.255.255/32", "2002::/16", "64:ff9b:1::/48", "fec0::/10", "2001::/32"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// rdnsPublic is whether an address may be looked up: a public unicast one.
func rdnsPublic(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.Zone() != "" || a.IsUnspecified() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsMulticast() || !a.IsGlobalUnicast() {
		return false
	}
	for _, p := range rdnsRefused {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// rdnsAllRatePerHour caps everyone's lookups together, so many holders
// of the right cannot make Core a lookup service.
const rdnsAllRatePerHour = 300

// rdnsAllowed counts a person's lookups, and everyone's, over the last
// hour.
func (m *Module) rdnsAllowed(user string) bool {
	m.rdnsMu.Lock()
	defer m.rdnsMu.Unlock()
	if m.rdnsUsed == nil {
		m.rdnsUsed = map[string][]time.Time{}
	}
	now := m.now()
	total := 0
	for who, list := range m.rdnsUsed {
		kept := list[:0]
		for _, t := range list {
			if now.Sub(t) < time.Hour {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(m.rdnsUsed, who)
			continue
		}
		m.rdnsUsed[who] = kept
		total += len(kept)
	}
	if len(m.rdnsUsed[user]) >= rdnsPerHour || total >= rdnsAllRatePerHour {
		return false
	}
	m.rdnsUsed[user] = append(m.rdnsUsed[user], now)
	return true
}

// Attacker is an address that sent the most blocked or banned events.
type Attacker struct {
	Address   string    `json:"address"`
	Truncated bool      `json:"truncated"`
	Events    int64     `json:"events"`
	Servers   int       `json:"servers"`
	Sources   []string  `json:"sources"`
	LastSeen  time.Time `json:"lastSeen"`
	Geo       string    `json:"geo"`
	ASN       int64     `json:"asn,omitempty"`
	ASOrg     string    `json:"asOrg"`
}

// topAttackers ranks addresses by blocked and banned events over hours,
// on the caller's Servers.
func (m *Module) topAttackers(ctx context.Context, sc scope, hours, limit int) ([]Attacker, error) {
	rows, err := m.DB.Query(ctx, `SELECT CASE WHEN x.ip_truncated THEN x.src_ip::text ELSE host(x.src_ip) END,x.ip_truncated,sum(x.n)::bigint,count(DISTINCT x.environment_id),array_agg(DISTINCT x.source),max(x.at)
 FROM (SELECT s.src_ip,s.ip_truncated,s.environment_id,s.source,sum(s.weight) n,max(s.at) at FROM sec_events s WHERE (s.environment_id = ANY($1::uuid[]) OR ($2 AND s.environment_id IS NULL)) AND s.at >= $3 AND s.src_ip IS NOT NULL AND s.action IN ('block','ban','denied','rate_limited','challenge') GROUP BY 1,2,3,4) x
 GROUP BY x.src_ip,x.ip_truncated ORDER BY 3 DESC,x.src_ip LIMIT $4`, sc.envs, sc.all, m.now().Add(-time.Duration(hours)*time.Hour), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attacker{}
	for rows.Next() {
		var a Attacker
		if err := rows.Scan(&a.Address, &a.Truncated, &a.Events, &a.Servers, &a.Sources, &a.LastSeen); err != nil {
			return nil, err
		}
		if p, err := parseQuery(a.Address); err == nil {
			a.Geo, a.ASN, a.ASOrg = m.enrich(p.Addr())
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (m *Module) attackers(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	hours := 24
	if h := r.URL.Query().Get("hours"); h != "" {
		hours, _ = strconv.Atoi(h)
	}
	if hours != 1 && hours != 24 && hours != 168 {
		platform.Error(w, 400, "hours is 1, 24 or 168")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Reading the attackers failed")
		return
	}
	list, err := m.topAttackers(ctx, sc, hours, limit)
	if err != nil {
		platform.Error(w, 500, "Reading the attackers failed")
		return
	}
	platform.JSON(w, 200, list)
}

// HostInvestigation is one Server's firewall posture.
type HostInvestigation struct {
	EnvironmentID string `json:"environmentId"`
	Server        string `json:"server"`
	// State, Controlling and Rules come from the last firewall read.
	State       string        `json:"state"`
	Controlling string        `json:"controlling"`
	Rules       int           `json:"rules"`
	CheckedAt   *time.Time    `json:"checkedAt"`
	RuleSet     string        `json:"ruleSet"`
	Drift       string        `json:"drift"`
	Findings    []HostFinding `json:"findings"`
	Events24h   int64         `json:"events24h"`
	Blocked24h  int64         `json:"blocked24h"`
	BySource    []NamedCount  `json:"bySource"`
	Attackers   []Attacker    `json:"attackers"`
	Blocks      int           `json:"blocks"`
	Alerts24h   int64         `json:"alerts24h"`
	Signatures  []NamedCount  `json:"signatures"`
	Flows24h    struct {
		BytesIn     int64 `json:"bytesIn"`
		BytesOut    int64 `json:"bytesOut"`
		Connections int64 `json:"connections"`
		Remotes     int64 `json:"remotes"`
	} `json:"flows24h"`
	Responses int64        `json:"responses"`
	Changes   []HostChange `json:"changes"`
	// Cases are tied to the Server; Detections and FileChanges (File
	// Integrity) are from the last 7 days.
	Cases       []LinkedCase       `json:"cases"`
	Detections  []LinkedDetection  `json:"detections"`
	FileChanges []LinkedFileChange `json:"fileChanges"`
	// Posture is null when the firewall was never read.
	Posture     *ServerPosture `json:"posture"`
	GeneratedAt time.Time      `json:"generatedAt"`
}

// HostFinding is an open exposure finding.
type HostFinding struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Status   string `json:"status"`
}

// HostChange is a recent firewall or intrusion detection rule change.
type HostChange struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	State     string    `json:"state"`
	RuleSet   string    `json:"ruleSet"`
	By        string    `json:"by"`
	CreatedAt time.Time `json:"createdAt"`
}

func (m *Module) investigateHost(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	id := r.PathValue("id")
	if !uuidLike(id) || !m.visibleTo(ctx, u)(id) {
		platform.Error(w, 404, "Server not found")
		return
	}
	v := HostInvestigation{EnvironmentID: id, Findings: []HostFinding{}, BySource: []NamedCount{}, Attackers: []Attacker{}, Signatures: []NamedCount{}, Changes: []HostChange{}, GeneratedAt: m.now().UTC()}
	if err := m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id=$1`, id).Scan(&v.Server); err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	_ = m.DB.QueryRow(ctx, `SELECT state,controlling,jsonb_array_length(rules),checked_at FROM fw_hosts WHERE environment_id=$1`, id).Scan(&v.State, &v.Controlling, &v.Rules, &v.CheckedAt)
	_ = m.DB.QueryRow(ctx, `SELECT r.name,b.drift FROM fw_ruleset_servers b JOIN fw_rulesets r ON r.id=b.ruleset_id WHERE b.environment_id=$1`, id).Scan(&v.RuleSet, &v.Drift)
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,severity,title,status FROM sec_exposure_findings WHERE environment_id=$1 AND status IN ('open','acknowledged')
 ORDER BY CASE severity WHEN 'high' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END,last_seen DESC LIMIT 50`, id)
	if err == nil {
		for rows.Next() {
			var f HostFinding
			if rows.Scan(&f.ID, &f.Kind, &f.Severity, &f.Title, &f.Status) == nil {
				v.Findings = append(v.Findings, f)
			}
		}
		rows.Close()
	}
	since := m.now().Add(-24 * time.Hour)
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(weight),0),COALESCE(sum(weight) FILTER (WHERE action IN ('block','ban','denied','rate_limited','challenge')),0) FROM sec_events WHERE environment_id=$1 AND at>=$2`, id, since).Scan(&v.Events24h, &v.Blocked24h)
	rows, err = m.DB.Query(ctx, `SELECT source,sum(weight) FROM sec_events WHERE environment_id=$1 AND at>=$2 GROUP BY 1 ORDER BY 2 DESC`, id, since)
	if err == nil {
		for rows.Next() {
			var c NamedCount
			if rows.Scan(&c.Name, &c.Count) == nil {
				v.BySource = append(v.BySource, c)
			}
		}
		rows.Close()
	}
	if list, err := m.topAttackers(ctx, scope{envs: []string{id}}, 24, 10); err == nil {
		v.Attackers = list
	}
	all, _ := m.collectBlocks(ctx)
	for _, b := range all {
		if b.EnvironmentID == id {
			v.Blocks++
		}
	}
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM sec_ids_alerts WHERE environment_id=$1 AND at>=$2`, id, since).Scan(&v.Alerts24h)
	rows, err = m.DB.Query(ctx, `SELECT signature,count(*) FROM sec_ids_alerts WHERE environment_id=$1 AND at>=$2 GROUP BY 1 ORDER BY 2 DESC,1 LIMIT 10`, id, since)
	if err == nil {
		for rows.Next() {
			var c NamedCount
			if rows.Scan(&c.Name, &c.Count) == nil {
				v.Signatures = append(v.Signatures, c)
			}
		}
		rows.Close()
	}
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(bytes_in),0),COALESCE(sum(bytes_out),0),COALESCE(sum(connections),0),count(DISTINCT remote) FROM sec_flows_hourly WHERE environment_id=$1 AND at>=$2`,
		id, since).Scan(&v.Flows24h.BytesIn, &v.Flows24h.BytesOut, &v.Flows24h.Connections, &v.Flows24h.Remotes)
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_active_responses WHERE $1::uuid = ANY(environment_ids) AND state IN ('active','partial')`, id).Scan(&v.Responses)
	rows, err = m.DB.Query(ctx, `SELECT id::text,'firewall',state,ruleset_name,requested_by_name,created_at FROM fw_rule_applications WHERE environment_id=$1
 UNION ALL SELECT id::text,'ids',state,ruleset_name,requested_by_name,created_at FROM fw_ids_changes WHERE environment_id=$1 ORDER BY 6 DESC LIMIT 10`, id)
	if err == nil {
		for rows.Next() {
			var c HostChange
			if rows.Scan(&c.ID, &c.Kind, &c.State, &c.RuleSet, &c.By, &c.CreatedAt) == nil {
				v.Changes = append(v.Changes, c)
			}
		}
		rows.Close()
	}
	l := m.linked(ctx, u, LinkedQuery{EnvironmentID: id, Since: m.now().AddDate(0, 0, -7), Until: m.now().Add(time.Minute), Limit: investigateRows})
	v.Cases, v.Detections, v.FileChanges = l.Cases, l.Detections, l.FileChanges
	if p, err := m.posture(ctx, []string{id}); err == nil && len(p.Servers) == 1 {
		v.Posture = &p.Servers[0]
	}
	platform.JSON(w, 200, v)
}

// PersonAction is one firewall action from the audit log.
type PersonAction struct {
	At       time.Time `json:"at"`
	Action   string    `json:"action"`
	Resource string    `json:"resource"`
	Outcome  string    `json:"outcome"`
}

// PersonInvestigation is a person's firewall actions.
type PersonInvestigation struct {
	User     string         `json:"user"`
	ByAction []NamedCount   `json:"byAction"`
	Actions  []PersonAction `json:"actions"`
}

// investigatePerson lists one person's firewall, CrowdSec and Fail2ban
// actions from the audit log: for administrators, who may read the audit
// log anyway.
func (m *Module) investigatePerson(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	who := strings.TrimSpace(r.URL.Query().Get("user"))
	if who == "" || len(who) > 200 {
		platform.Error(w, 400, "Give a person's name or ID")
		return
	}
	since := m.now().Add(-30 * 24 * time.Hour)
	match := `(actor_id=$1 OR actor=$1) AND created_at>=$2 AND (action LIKE 'firewall.%' OR action LIKE 'crowdsec.%' OR action LIKE 'fail2ban.%')`
	v := PersonInvestigation{User: who, ByAction: []NamedCount{}, Actions: []PersonAction{}}
	rows, err := m.DB.Query(ctx, `SELECT action,count(*) FROM audit WHERE `+match+` GROUP BY 1 ORDER BY 2 DESC,1 LIMIT 50`, who, since)
	if err != nil {
		platform.Error(w, 500, "Reading the audit log failed")
		return
	}
	for rows.Next() {
		var c NamedCount
		if rows.Scan(&c.Name, &c.Count) == nil {
			v.ByAction = append(v.ByAction, c)
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT created_at,action,resource,outcome FROM audit WHERE `+match+` ORDER BY id DESC LIMIT 200`, who, since)
	if err != nil {
		platform.Error(w, 500, "Reading the audit log failed")
		return
	}
	for rows.Next() {
		var a PersonAction
		if rows.Scan(&a.At, &a.Action, &a.Resource, &a.Outcome) == nil {
			v.Actions = append(v.Actions, a)
		}
	}
	rows.Close()
	platform.JSON(w, 200, v)
}

// decodeLimited reads a JSON body of at most limit bytes.
func decodeLimited(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
}
