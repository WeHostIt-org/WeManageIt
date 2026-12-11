package firewall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/intrusion"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/crowdsec"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Cloudflare changes (FW6). WeManageIt may add an IP access rule (block or
// managed challenge) to a zone, turn on Under Attack mode, and push
// CrowdSec's bans to zones as access rules; nothing else in a zone is ever
// changed. Every change is previewed (a digest the request must repeat),
// confirmed by typing what it names, needs an administrator, a recent
// sign-in, the Change Calendar and, unless the policy says never, an
// approval. Every rule and Under Attack period WeManageIt makes has an end
// date: when it passes, WeManageIt removes the rule or restores the zone's
// previous security level. Rules carry a note naming the WeManageIt rule
// they belong to, and WeManageIt removes only rules it made whose note is
// unchanged: one edited or removed in Cloudflare is left alone. Cloudflare
// Changes in the settings, and Allow Changes per connection, are kill
// switches (off by default); removing what WeManageIt made goes on when
// they are off, since it only allows more.

// schemaCloudflareWrite is FW6's Cloudflare change tables.
const schemaCloudflareWrite = `
ALTER TABLE fw_cloudflare ADD COLUMN writes boolean NOT NULL DEFAULT false, ADD COLUMN sync jsonb NOT NULL DEFAULT '{}';
CREATE TABLE fw_cloudflare_rules(
 id uuid PRIMARY KEY, connection_id uuid NOT NULL REFERENCES fw_cloudflare(id) ON DELETE CASCADE, zone_id text NOT NULL, zone_name text NOT NULL DEFAULT '',
 kind text NOT NULL CHECK(kind IN ('access_rule','security_level')), cf_id text NOT NULL DEFAULT '', mode text NOT NULL DEFAULT '',
 value text NOT NULL DEFAULT '', ip_truncated boolean NOT NULL DEFAULT false, previous text NOT NULL DEFAULT '',
 source text NOT NULL CHECK(source IN ('manual','response','crowdsec_sync')), ref text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('active','removed','changed','failed')), message text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL, removed_at timestamptz, removed_by text NOT NULL DEFAULT '');
CREATE INDEX fw_cloudflare_rules_open ON fw_cloudflare_rules(expires_at) WHERE state='active';
CREATE UNIQUE INDEX fw_cloudflare_rules_one ON fw_cloudflare_rules(connection_id, zone_id, kind, value) WHERE state='active';
CREATE TABLE fw_cloudflare_actions(
 id uuid PRIMARY KEY, kind text NOT NULL CHECK(kind IN ('block','unblock','under_attack','restore','sync_on','sync_off')),
 connection_id uuid NOT NULL REFERENCES fw_cloudflare(id) ON DELETE CASCADE, zones jsonb NOT NULL DEFAULT '[]', value text NOT NULL DEFAULT '',
 ip_truncated boolean NOT NULL DEFAULT false, mode text NOT NULL DEFAULT '', hours integer NOT NULL DEFAULT 0, params jsonb NOT NULL DEFAULT '{}', digest text NOT NULL,
 state text NOT NULL CHECK(state IN ('approval','queued','running','done','partial','failed','rejected')), approval_id text NOT NULL DEFAULT '',
 message text NOT NULL DEFAULT '', results jsonb NOT NULL DEFAULT '[]', requested_by text NOT NULL DEFAULT '', requested_by_name text NOT NULL DEFAULT '',
 answered_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, finished_at timestamptz);
CREATE INDEX fw_cloudflare_actions_created ON fw_cloudflare_actions(created_at DESC);
INSERT INTO module_migrations VALUES('firewall',8);`

// CloudflareApprovalKind is the kind of approvals Cloudflare changes wait
// for.
const CloudflareApprovalKind = "firewall_cloudflare"

// Limits of Cloudflare changes.
const (
	cfMaxRuleHours = 720
	cfMaxSync      = 1000
	// cfSyncBatch is the most access rules one sync pass adds or removes
	// per zone, to stay within Cloudflare's rate limit.
	cfSyncBatch = 50
	cfSyncEvery = time.Minute
	// cfTag starts the note on every access rule WeManageIt makes.
	cfTag = "WeManageIt "
)

// CloudflareSync pushes CrowdSec's bans to a connection's zones.
type CloudflareSync struct {
	Enabled bool     `json:"enabled"`
	Zones   []string `json:"zones"`
	Mode    string   `json:"mode"`
	Max     int      `json:"max"`
	By      string   `json:"by,omitempty"`
	// Pushed and Message are the last pass's result.
	Pushed  int        `json:"pushed"`
	Message string     `json:"message,omitempty"`
	At      *time.Time `json:"at,omitempty"`
}

// CloudflareRule is an access rule or Under Attack period WeManageIt made.
type CloudflareRule struct {
	ID         string     `json:"id"`
	Connection string     `json:"connection"`
	ZoneID     string     `json:"zoneId"`
	Zone       string     `json:"zone"`
	Kind       string     `json:"kind"`
	Mode       string     `json:"mode"`
	Value      string     `json:"value"`
	Previous   string     `json:"previous"`
	Source     string     `json:"source"`
	State      string     `json:"state"`
	Message    string     `json:"message"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	RemovedAt  *time.Time `json:"removedAt"`
	RemovedBy  string     `json:"removedBy"`
}

// CloudflareActionInput previews or requests a Cloudflare change: block
// (Value on Zones, Mode block or managed_challenge, for Hours), unblock
// (Rules WeManageIt made), under_attack (Zones, for Hours), restore (Zones'
// previous security level), sync_on (CrowdSec's bans to Zones, Mode, at
// most Max) or sync_off.
type CloudflareActionInput struct {
	Kind       string   `json:"kind"`
	Connection string   `json:"connection"`
	Zones      []string `json:"zones"`
	Value      string   `json:"value"`
	Mode       string   `json:"mode"`
	Hours      int      `json:"hours"`
	Rules      []string `json:"rules"`
	Max        int      `json:"max"`
	Note       string   `json:"note"`
	Digest     string   `json:"digest"`
	Confirm    string   `json:"confirm"`
}

// ZoneBrief is a zone a change touches.
type ZoneBrief struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	SecurityLevel string `json:"securityLevel"`
}

// CloudflareActionPreview is what a Cloudflare change would do.
type CloudflareActionPreview struct {
	Kind           string           `json:"kind"`
	Connection     string           `json:"connection"`
	ConnectionName string           `json:"connectionName"`
	Zones          []ZoneBrief      `json:"zones"`
	Value          string           `json:"value"`
	Mode           string           `json:"mode"`
	Hours          int              `json:"hours"`
	ExpiresAt      *time.Time       `json:"expiresAt"`
	Lines          []string         `json:"lines"`
	Rules          []CloudflareRule `json:"rules"`
	SyncCount      int              `json:"syncCount"`
	// Restricts is a change that blocks more; it needs Cloudflare Changes
	// on and, by policy, an approval.
	Restricts     bool     `json:"restricts"`
	NeedsApproval bool     `json:"needsApproval"`
	Warnings      []string `json:"warnings"`
	Digest        string   `json:"digest"`
	// Confirm is what to type back.
	Confirm string `json:"confirm"`
}

// CloudflareAction is a requested Cloudflare change.
type CloudflareAction struct {
	ID              string         `json:"id"`
	Kind            string         `json:"kind"`
	Connection      string         `json:"connection"`
	Zones           []ZoneBrief    `json:"zones"`
	Value           string         `json:"value"`
	Mode            string         `json:"mode"`
	Hours           int            `json:"hours"`
	State           string         `json:"state"`
	ApprovalID      string         `json:"approvalId"`
	Message         string         `json:"message"`
	Results         []ActionResult `json:"results"`
	RequestedByName string         `json:"requestedByName"`
	AnsweredBy      string         `json:"answeredBy"`
	CreatedAt       time.Time      `json:"createdAt"`
	FinishedAt      *time.Time     `json:"finishedAt"`
}

// ActionResult is a change's outcome in one zone.
type ActionResult struct {
	Zone    string `json:"zone"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

var restricting = map[string]bool{"block": true, "under_attack": true, "sync_on": true}

// cfTarget is the access rule target for an address or range: Cloudflare
// takes single addresses, IPv4 /16 and /24, and IPv6 /32, /48 and /64.
func cfTarget(value string) (target, norm string, err error) {
	p, err := intrusion.ParsePrefix(value)
	if err != nil {
		return "", "", errors.New("Give an address or a range")
	}
	switch {
	case p.IsSingleIP() && p.Addr().Is4():
		return "ip", p.Addr().String(), nil
	case p.IsSingleIP():
		return "ip6", p.Addr().String(), nil
	case p.Addr().Is4() && (p.Bits() == 16 || p.Bits() == 24), p.Addr().Is6() && (p.Bits() == 32 || p.Bits() == 48 || p.Bits() == 64):
		return "ip_range", p.String(), nil
	}
	return "", "", errors.New("Cloudflare takes single addresses and IPv4 /16 and /24 or IPv6 /32, /48 and /64 ranges")
}

// cfWriteError describes a refused change without the token.
func cfWriteError(err error) error {
	var ce cfError
	if errors.As(err, &ce) && (ce.Status == 401 || ce.Status == 403) {
		return fmt.Errorf("Cloudflare refused the change (%d); the token needs Firewall Services Edit for access rules and Zone Settings Edit for the security level", ce.Status)
	}
	return err
}

// cfAccessRule is an access rule as Cloudflare answers it.
type cfAccessRule struct {
	ID    string `json:"id"`
	Notes string `json:"notes"`
	Mode  string `json:"mode"`
}

func (m *Module) cfAddRule(ctx context.Context, token, zone, mode, value, notes string) (string, error) {
	target, norm, err := cfTarget(value)
	if err != nil {
		return "", err
	}
	var out cfAccessRule
	err = m.cfCall(ctx, token, "POST", "/zones/"+url.PathEscape(zone)+"/firewall/access_rules/rules",
		map[string]any{"mode": mode, "configuration": map[string]string{"target": target, "value": norm}, "notes": notes}, &out)
	if err != nil {
		return "", cfWriteError(err)
	}
	if out.ID == "" || len(out.ID) > 64 {
		return "", errors.New("Cloudflare did not say which rule it made")
	}
	return out.ID, nil
}

func (m *Module) cfSetLevel(ctx context.Context, token, zone, level string) error {
	return cfWriteError(m.cfCall(ctx, token, "PATCH", "/zones/"+url.PathEscape(zone)+"/settings/security_level", map[string]string{"value": level}, nil))
}

func (m *Module) cfLevel(ctx context.Context, token, zone string) (string, error) {
	var level struct {
		Value string `json:"value"`
	}
	err := m.cfCall(ctx, token, "GET", "/zones/"+url.PathEscape(zone)+"/settings/security_level", nil, &level)
	return clip(level.Value, 40), err
}

// cfNotes is the note on a rule WeManageIt makes: it names the rule, so
// only a rule with this note unchanged is removed.
func cfNotes(id string, until time.Time, why string) string {
	return clip(cfTag+id+" until "+until.UTC().Format(time.RFC3339)+"; "+why, 500)
}

// zonePlaces names zones ("<connection>/<zone>") and says what stops a
// change on them.
func (m *Module) zonePlaces(ctx context.Context, refs []string) ([]string, string) {
	out := []string{}
	problem := ""
	s, _ := m.Settings(ctx)
	if !s.CloudflareWrites {
		problem = "Cloudflare Changes are off in the firewall settings"
	}
	for _, ref := range refs {
		conn, zone, _ := strings.Cut(ref, "/")
		var name, cname string
		var writes bool
		if err := m.DB.QueryRow(ctx, `SELECT z.name,c.name,c.writes FROM fw_cloudflare_zones z JOIN fw_cloudflare c ON c.id=z.connection_id WHERE z.connection_id::text=$1 AND z.zone_id=$2`,
			conn, zone).Scan(&name, &cname, &writes); err != nil {
			out = append(out, "a zone no longer read")
			problem = firstNonEmpty(problem, "A zone is no longer read by its connection")
			continue
		}
		out = append(out, name+" ("+cname+")")
		if !writes {
			problem = firstNonEmpty(problem, "Connection "+cname+" does not allow changes")
		}
	}
	return out, problem
}

// cfConnFor opens a connection that allows changes.
func (m *Module) cfConnFor(ctx context.Context, id string, removing bool) (cfConn, error) {
	var writes bool
	if err := m.DB.QueryRow(ctx, `SELECT writes FROM fw_cloudflare WHERE id::text=$1`, id).Scan(&writes); err != nil {
		return cfConn{}, errors.New("There is no such Cloudflare connection")
	}
	if !writes && !removing {
		return cfConn{}, errors.New("This Cloudflare connection does not allow changes")
	}
	return m.openCloudflare(ctx, id)
}

// addAccessRule adds one access rule WeManageIt owns, with its end date.
func (m *Module) addAccessRule(ctx context.Context, c cfConn, zone, zoneName, mode, value, source, ref, by, why string, until time.Time) (string, error) {
	_, norm, err := cfTarget(value)
	if err != nil {
		return "", err
	}
	id := platform.ID()
	now := m.now().UTC()
	// The row is kept first, so a rule Cloudflare makes is never unknown.
	if _, err := m.DB.Exec(ctx, `INSERT INTO fw_cloudflare_rules(id,connection_id,zone_id,zone_name,kind,mode,value,source,ref,state,created_by,created_at,expires_at)
 VALUES($1::uuid,$2::uuid,$3,$4,'access_rule',$5,$6,$7,$8,'active',$9,$10,$11)`, id, c.ID, zone, zoneName, mode, norm, source, ref, by, now, until); err != nil {
		if strings.Contains(err.Error(), "fw_cloudflare_rules_one") {
			return "", errors.New("WeManageIt already has a rule for " + norm + " on " + zoneName)
		}
		return "", err
	}
	cfID, err := m.cfAddRule(ctx, c.Token, zone, mode, norm, cfNotes(id, until, why))
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE fw_cloudflare_rules SET state='failed',message=$2,removed_at=$3 WHERE id::text=$1`, id, clip(err.Error(), 300), now)
		return "", err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE fw_cloudflare_rules SET cf_id=$2 WHERE id::text=$1`, id, cfID)
	return id, nil
}

// removeCloudflareRule removes an access rule WeManageIt made, or restores
// a zone's previous security level, unless it was changed in Cloudflare.
func (m *Module) removeCloudflareRule(ctx context.Context, id, by, why string) error {
	var conn, zone, kind, cfID, previous, state string
	if err := m.DB.QueryRow(ctx, `SELECT connection_id::text,zone_id,kind,cf_id,previous,state FROM fw_cloudflare_rules WHERE id::text=$1`, id).
		Scan(&conn, &zone, &kind, &cfID, &previous, &state); err != nil {
		return errors.New("WeManageIt has no such Cloudflare rule")
	}
	if state != "active" {
		return nil
	}
	finish := func(state, msg string) error {
		_, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_cloudflare_rules SET state=$2,message=$3,removed_at=$4,removed_by=$5 WHERE id::text=$1 AND state='active'`,
			id, state, clip(msg, 300), m.now().UTC(), by)
		_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall")
		return err
	}
	c, err := m.cfConnFor(ctx, conn, true)
	if err != nil {
		return err
	}
	if kind == "security_level" {
		level, err := m.cfLevel(ctx, c.Token, zone)
		if err != nil {
			return cfWriteError(err)
		}
		if level != "under_attack" {
			return finish("changed", "The security level was changed in Cloudflare to "+level+"; it is left as it is")
		}
		if err := m.cfSetLevel(ctx, c.Token, zone, firstNonEmpty(previous, "medium")); err != nil {
			return err
		}
		_, _ = m.DB.Exec(ctx, `UPDATE fw_cloudflare_zones SET security_level=$3 WHERE connection_id::text=$1 AND zone_id=$2`, conn, zone, firstNonEmpty(previous, "medium"))
		return finish("removed", "Restored to "+firstNonEmpty(previous, "medium")+" ("+why+")")
	}
	path := "/zones/" + url.PathEscape(zone) + "/firewall/access_rules/rules/" + url.PathEscape(cfID)
	var cur cfAccessRule
	if err := m.cfCall(ctx, c.Token, "GET", path, nil, &cur); err != nil {
		var ce cfError
		if errors.As(err, &ce) && ce.Status == 404 {
			return finish("removed", "Already gone from Cloudflare")
		}
		return cfWriteError(err)
	}
	if !strings.HasPrefix(cur.Notes, cfTag+id) {
		return finish("changed", "The rule's note was changed in Cloudflare, so WeManageIt left it alone")
	}
	if err := m.cfCall(ctx, c.Token, "DELETE", path, nil, nil); err != nil {
		return cfWriteError(err)
	}
	return finish("removed", why)
}

func (m *Module) cloudflareRules(ctx context.Context, connection string, active bool, limit int) ([]CloudflareRule, error) {
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,c.name,r.zone_id,r.zone_name,r.kind,r.mode,r.value,r.previous,r.source,r.state,r.message,r.created_by,r.created_at,r.expires_at,r.removed_at,r.removed_by
 FROM fw_cloudflare_rules r JOIN fw_cloudflare c ON c.id=r.connection_id WHERE ($1='' OR r.connection_id::text=$1) AND (NOT $2 OR r.state='active')
 ORDER BY (r.state='active') DESC,r.created_at DESC LIMIT $3`, connection, active, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CloudflareRule{}
	for rows.Next() {
		var x CloudflareRule
		if err := rows.Scan(&x.ID, &x.Connection, &x.ZoneID, &x.Zone, &x.Kind, &x.Mode, &x.Value, &x.Previous, &x.Source, &x.State, &x.Message, &x.CreatedBy, &x.CreatedAt, &x.ExpiresAt, &x.RemovedAt, &x.RemovedBy); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (m *Module) cloudflareActions(ctx context.Context, limit int) ([]CloudflareAction, error) {
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.kind,c.name,a.zones,a.value,a.mode,a.hours,a.state,a.approval_id,a.message,a.results,a.requested_by_name,a.answered_by,a.created_at,a.finished_at
 FROM fw_cloudflare_actions a JOIN fw_cloudflare c ON c.id=a.connection_id ORDER BY a.created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CloudflareAction{}
	for rows.Next() {
		var x CloudflareAction
		var zones, results []byte
		if err := rows.Scan(&x.ID, &x.Kind, &x.Connection, &zones, &x.Value, &x.Mode, &x.Hours, &x.State, &x.ApprovalID, &x.Message, &results, &x.RequestedByName, &x.AnsweredBy, &x.CreatedAt, &x.FinishedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(zones, &x.Zones)
		_ = json.Unmarshal(results, &x.Results)
		if x.Zones == nil {
			x.Zones = []ZoneBrief{}
		}
		if x.Results == nil {
			x.Results = []ActionResult{}
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// prepareCloudflare checks a Cloudflare change and works out its preview.
func (m *Module) prepareCloudflare(ctx context.Context, r *http.Request, in CloudflareActionInput) (CloudflareActionPreview, error) {
	p := CloudflareActionPreview{Kind: in.Kind, Connection: in.Connection, Zones: []ZoneBrief{}, Lines: []string{}, Rules: []CloudflareRule{}, Warnings: []string{}}
	if _, ok := map[string]bool{"block": true, "unblock": true, "under_attack": true, "restore": true, "sync_on": true, "sync_off": true}[in.Kind]; !ok {
		return p, refuse(400, "Unknown Cloudflare change")
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return p, err
	}
	p.Restricts = restricting[in.Kind]
	var writes bool
	var syncRaw []byte
	if err := m.DB.QueryRow(ctx, `SELECT name,writes,sync FROM fw_cloudflare WHERE id::text=$1`, in.Connection).Scan(&p.ConnectionName, &writes, &syncRaw); err != nil {
		return p, refuse(404, "There is no such Cloudflare connection")
	}
	if p.Restricts {
		if !s.CloudflareWrites {
			return p, refuse(409, "Cloudflare Changes are off in the firewall settings")
		}
		if !writes {
			return p, refuse(409, "This connection does not allow changes; turn on Allow Changes for it first")
		}
	}
	in.Zones = sortedUniq(in.Zones)
	if len(in.Zones) > cloudflareMaxZones {
		return p, refuse(400, "A change reaches at most 50 zones")
	}
	for _, z := range in.Zones {
		var b ZoneBrief
		if err := m.DB.QueryRow(ctx, `SELECT zone_id,name,security_level FROM fw_cloudflare_zones WHERE connection_id::text=$1 AND zone_id=$2`, in.Connection, z).Scan(&b.ID, &b.Name, &b.SecurityLevel); err != nil {
			return p, refuse(400, "A zone is not read by this connection")
		}
		p.Zones = append(p.Zones, b)
	}
	needZones := in.Kind != "unblock" && in.Kind != "sync_off"
	if needZones && len(p.Zones) == 0 {
		return p, refuse(400, "Choose the zones")
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > 200 || strings.ContainsAny(note, "\r\n\t") {
		return p, refuse(400, "The note is one line of up to 200 characters")
	}
	now := m.now().UTC()
	zoneNames := func() string {
		var n []string
		for _, z := range p.Zones {
			n = append(n, z.Name)
		}
		return strings.Join(n, ", ")
	}
	switch in.Kind {
	case "block":
		_, norm, err := cfTarget(in.Value)
		if err != nil {
			return p, refuse(400, err.Error())
		}
		pr, _ := intrusion.ParsePrefix(norm)
		protected := m.protectedRanges(ctx, s)
		if client := platform.ClientAddress(r); client != "" {
			if cp, err := intrusion.ParsePrefix(client); err == nil {
				protected = append(protected, cp)
			}
		}
		if intrusion.Overlaps(protected, pr) {
			return p, refuse(400, "This address is protected: it is on the Never Ban list, a management network, yours, or WeManageIt's or Core's own")
		}
		if in.Mode == "" {
			in.Mode = "block"
		}
		if in.Mode != "block" && in.Mode != "managed_challenge" {
			return p, refuse(400, "Cloudflare blocks or challenges")
		}
		if in.Hours == 0 {
			in.Hours = 24
		}
		if in.Hours < 1 || in.Hours > cfMaxRuleHours {
			return p, refuse(400, "A rule lasts 1 to 720 hours")
		}
		until := now.Add(time.Duration(in.Hours) * time.Hour)
		p.Value, p.Mode, p.Hours, p.ExpiresAt, p.Confirm = norm, in.Mode, in.Hours, &until, norm
		verb := "Block"
		if in.Mode == "managed_challenge" {
			verb = "Challenge"
		}
		for _, z := range p.Zones {
			p.Lines = append(p.Lines, fmt.Sprintf("%s %s on %s until %s", verb, norm, z.Name, until.Format("2006-01-02 15:04 MST")))
		}
	case "unblock":
		in.Rules = sortedUniq(in.Rules)
		if len(in.Rules) == 0 || len(in.Rules) > 200 {
			return p, refuse(400, "Choose 1 to 200 rules WeManageIt made")
		}
		all, err := m.cloudflareRules(ctx, in.Connection, true, 5000)
		if err != nil {
			return p, err
		}
		for _, x := range all {
			if slices.Contains(in.Rules, x.ID) {
				p.Rules = append(p.Rules, x)
				p.Lines = append(p.Lines, "Remove WeManageIt's "+ruleWords(x)+" on "+x.Zone)
			}
		}
		if len(p.Rules) != len(in.Rules) {
			return p, refuse(400, "A rule is not active or not WeManageIt's")
		}
		p.Confirm = "remove"
	case "under_attack":
		if in.Hours == 0 {
			in.Hours = min(4, s.UnderAttackHours)
		}
		if in.Hours < 1 || in.Hours > s.UnderAttackHours {
			return p, refuse(400, fmt.Sprintf("Under Attack mode lasts 1 to %d hours (a setting)", s.UnderAttackHours))
		}
		until := now.Add(time.Duration(in.Hours) * time.Hour)
		p.Hours, p.ExpiresAt, p.Confirm = in.Hours, &until, p.Zones[0].Name
		for _, z := range p.Zones {
			if z.SecurityLevel == "under_attack" {
				p.Warnings = append(p.Warnings, z.Name+" is already in Under Attack mode; WeManageIt leaves it and will not restore it.")
				continue
			}
			p.Lines = append(p.Lines, fmt.Sprintf("Turn on Under Attack mode on %s until %s, then restore %s", z.Name, until.Format("2006-01-02 15:04 MST"), firstNonEmpty(z.SecurityLevel, "its level")))
		}
		p.Warnings = append(p.Warnings, "Under Attack mode shows every visitor a check before your site; API clients and monitors that cannot pass it fail meanwhile.")
	case "restore":
		for _, z := range p.Zones {
			var prev string
			if err := m.DB.QueryRow(ctx, `SELECT previous FROM fw_cloudflare_rules WHERE connection_id::text=$1 AND zone_id=$2 AND kind='security_level' AND state='active'`, in.Connection, z.ID).Scan(&prev); err != nil {
				return p, refuse(400, z.Name+" is not in an Under Attack period WeManageIt started")
			}
			p.Lines = append(p.Lines, "Restore "+z.Name+" to "+firstNonEmpty(prev, "medium"))
		}
		p.Confirm = p.Zones[0].Name
	case "sync_on":
		if in.Mode == "" {
			in.Mode = "block"
		}
		if in.Mode != "block" && in.Mode != "managed_challenge" {
			return p, refuse(400, "Cloudflare blocks or challenges")
		}
		if in.Max == 0 {
			in.Max = 200
		}
		if in.Max < 1 || in.Max > cfMaxSync {
			return p, refuse(400, "Push 1 to 1,000 bans")
		}
		desired, skipped := m.syncDesired(ctx, s, in.Max)
		p.Mode, p.SyncCount, p.Confirm = in.Mode, len(desired), p.ConnectionName
		p.Lines = append(p.Lines, fmt.Sprintf("Push CrowdSec's bans to %s as %s rules: %d now, at most %d, each removed when its decision ends", zoneNames(), map[string]string{"block": "block", "managed_challenge": "challenge"}[in.Mode], len(desired), in.Max))
		if skipped > 0 {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%d bans are left out: protected addresses, ranges Cloudflare does not take, or past the limit.", skipped))
		}
		if m.crowdsec == nil {
			p.Warnings = append(p.Warnings, "CrowdSec is not part of this edition, so nothing would be pushed.")
		}
		p.Warnings = append(p.Warnings, "CrowdSec also offers its own Cloudflare bouncer, which uses Cloudflare Workers; use one or the other on a zone.")
	case "sync_off":
		var sync CloudflareSync
		_ = json.Unmarshal(syncRaw, &sync)
		var n int
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_cloudflare_rules WHERE connection_id::text=$1 AND source='crowdsec_sync' AND state='active'`, in.Connection).Scan(&n)
		p.Lines = append(p.Lines, fmt.Sprintf("Stop pushing CrowdSec's bans and remove the %d rules pushed", n))
		p.Confirm = p.ConnectionName
	}
	p.NeedsApproval = p.Restricts && s.CloudflareApproval != "never"
	raw, _ := json.Marshal([]any{in.Kind, in.Connection, in.Zones, p.Value, p.Mode, p.Hours, in.Rules, in.Max, note})
	sum := sha256.Sum256(raw)
	p.Digest = hex.EncodeToString(sum[:16])
	return p, nil
}

func ruleWords(x CloudflareRule) string {
	if x.Kind == "security_level" {
		return "Under Attack mode"
	}
	if x.Mode == "managed_challenge" {
		return "challenge of " + x.Value
	}
	return "block of " + x.Value
}

func cfActionBody(w http.ResponseWriter, r *http.Request) (CloudflareActionInput, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return CloudflareActionInput{}, false
	}
	var in CloudflareActionInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || len(in.Zones) > 200 || len(in.Rules) > 500 {
		platform.Error(w, 400, "Invalid request")
		return in, false
	}
	return in, true
}

func (m *Module) previewCloudflare(w http.ResponseWriter, r *http.Request) {
	in, ok := cfActionBody(w, r)
	if !ok {
		return
	}
	p, err := m.prepareCloudflare(r.Context(), r, in)
	if err != nil {
		writeChangeError(w, err)
		return
	}
	platform.JSON(w, 200, p)
}

// requestCloudflare starts a previewed Cloudflare change.
func (m *Module) requestCloudflare(w http.ResponseWriter, r *http.Request) {
	in, ok := cfActionBody(w, r)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	deny := func(code int, msg string) {
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.cloudflare."+in.Kind, in.Connection, "denied", map[string]any{"reason": msg, "value": in.Value}))
		platform.Error(w, code, msg)
	}
	p, err := m.prepareCloudflare(ctx, r, in)
	if err != nil {
		var ce changeError
		if errors.As(err, &ce) && (ce.code == 409 || ce.code == 400) {
			deny(ce.code, ce.msg)
			return
		}
		writeChangeError(w, err)
		return
	}
	if in.Digest == "" || in.Digest != p.Digest {
		platform.Error(w, 409, "Something changed since the preview; preview it again")
		return
	}
	if strings.TrimSpace(in.Confirm) != p.Confirm {
		platform.Error(w, 400, "Type "+p.Confirm+" to confirm")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "firewall.cloudflare.change", "Cloudflare: "+strings.Join(p.Lines, "; "), nil); err != nil {
			deny(409, err.Error())
			return
		}
	}
	s, _ := m.Settings(ctx)
	id := platform.ID()
	state := "queued"
	if p.NeedsApproval {
		state = "approval"
	}
	zones, _ := json.Marshal(p.Zones)
	params, _ := json.Marshal(map[string]any{"rules": in.Rules, "max": in.Max, "note": strings.TrimSpace(in.Note), "lines": p.Lines})
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO fw_cloudflare_actions(id,kind,connection_id,zones,value,mode,hours,params,digest,state,requested_by,requested_by_name,created_at)
 VALUES($1::uuid,$2,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, id, in.Kind, in.Connection, zones, p.Value, p.Mode, p.Hours, params, p.Digest, state, u.ID, u.Username, m.now().UTC()); err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	details := map[string]any{"change": id, "connection": p.ConnectionName, "lines": p.Lines, "approval": p.NeedsApproval}
	if p.NeedsApproval {
		if m.OpenApproval == nil {
			platform.Error(w, 409, "This change needs approval, and Approvals are not available in this edition")
			return
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: CloudflareApprovalKind, RunID: id, Key: "change", SourceID: id, SourceName: "Firewall Cloudflare",
			Title: "Cloudflare change on " + p.ConnectionName, Description: u.Username + " asks to: " + strings.Join(p.Lines, "; ") + ".",
			RequireAuth: true, DisallowSelf: !s.CloudflareSelfApproval, Groups: s.CloudflareApprovalGroups, Roles: []string{"admin"}, Timeout: 24 * time.Hour, StartedBy: u})
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE fw_cloudflare_actions SET approval_id=$2 WHERE id::text=$1`, id, a.ID); err != nil {
			platform.Error(w, 500, "Could not start the change")
			return
		}
		details["approvalId"] = a.ID
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "firewall.cloudflare."+in.Kind, in.Connection, "success", details)); err != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not start the change")
		return
	}
	if state == "queued" {
		m.launchCloudflare(id)
	}
	list, _ := m.cloudflareActions(ctx, 50)
	for _, a := range list {
		if a.ID == id {
			platform.JSON(w, 202, a)
			return
		}
	}
	w.WriteHeader(202)
}

// CloudflareApprovalPermit: only administrators answer, as only they make
// Cloudflare changes.
func (m *Module) CloudflareApprovalPermit(_ context.Context, _ approvals.Approval, u platform.User) (bool, string) {
	if u.Role != "admin" {
		return false, "Only administrators answer Cloudflare changes"
	}
	return true, ""
}

// CloudflareApprovalResolved runs an approved change, or closes a rejected
// one.
func (m *Module) CloudflareApprovalResolved(ctx context.Context, a approvals.Approval) {
	if a.State != "approved" {
		tag, err := m.DB.Exec(ctx, `UPDATE fw_cloudflare_actions SET state='rejected',message=$2,answered_by=$3,finished_at=$4 WHERE id::text=$1 AND state='approval'`, a.RunID, a.Failure(), a.Responder, m.now().UTC())
		if err == nil && tag.RowsAffected() > 0 {
			_ = live.Publish(ctx, m.DB, "/firewall")
		}
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_cloudflare_actions SET state='queued',answered_by=$2 WHERE id::text=$1 AND state='approval'`, a.RunID, a.Responder)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	m.launchCloudflare(a.RunID)
}

// cfHook replaces running a change in the background in tests.
var cfHook func(m *Module, id string)

func (m *Module) launchCloudflare(id string) {
	if cfHook != nil {
		cfHook(m, id)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := m.runCloudflare(ctx, id); err != nil {
			slog.WarnContext(ctx, "Firewall: Cloudflare change failed", "change", id, "error", err)
		}
	}()
}

// runCloudflare makes a queued change, zone by zone, and audits each.
func (m *Module) runCloudflare(ctx context.Context, id string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE fw_cloudflare_actions SET state='running' WHERE id::text=$1 AND state='queued'`, id)
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("The change is not waiting to run")
	}
	var kind, conn, value, mode, actor, actorID string
	var hours int
	var zonesRaw, paramsRaw []byte
	if err := m.DB.QueryRow(ctx, `SELECT kind,connection_id::text,zones,value,mode,hours,params,requested_by_name,requested_by FROM fw_cloudflare_actions WHERE id::text=$1`, id).
		Scan(&kind, &conn, &zonesRaw, &value, &mode, &hours, &paramsRaw, &actor, &actorID); err != nil {
		return err
	}
	var zones []ZoneBrief
	_ = json.Unmarshal(zonesRaw, &zones)
	var params struct {
		Rules []string `json:"rules"`
		Max   int      `json:"max"`
		Note  string   `json:"note"`
	}
	_ = json.Unmarshal(paramsRaw, &params)
	results := []ActionResult{}
	finish := func(msg string) error {
		failed := 0
		for _, r := range results {
			if !r.OK {
				failed++
			}
		}
		state := "done"
		switch {
		case len(results) > 0 && failed == len(results):
			state = "failed"
		case failed > 0:
			state = "partial"
		}
		raw, _ := json.Marshal(results)
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_cloudflare_actions SET state=$2,results=$3,message=$4,finished_at=$5 WHERE id::text=$1`, id, state, raw, clip(msg, 300), m.now().UTC())
		_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall")
		if failed > 0 {
			return fmt.Errorf("%d of %d failed", failed, len(results))
		}
		return nil
	}
	audit := func(zone, outcome, msg string) {
		_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: actor, ActorID: actorID, Action: "firewall.cloudflare." + kind + ".run", Resource: conn, Outcome: outcome, Category: "execution",
			Details: map[string]any{"change": id, "zone": zone, "value": value, "message": msg}})
	}
	s, _ := m.Settings(ctx)
	if restricting[kind] && !s.CloudflareWrites {
		// The kill switch went off while it waited.
		results = append(results, ActionResult{Zone: "", OK: false, Message: "Cloudflare Changes were turned off"})
		audit("", "failure", "Cloudflare Changes were turned off")
		return finish("Cloudflare Changes were turned off")
	}
	c, err := m.cfConnFor(ctx, conn, !restricting[kind])
	if err != nil {
		results = append(results, ActionResult{OK: false, Message: err.Error()})
		audit("", "failure", err.Error())
		return finish(err.Error())
	}
	until := m.now().UTC().Add(time.Duration(hours) * time.Hour)
	why := firstNonEmpty(params.Note, "asked by "+actor)
	switch kind {
	case "block":
		// The protected addresses are checked again: the Never Ban list or the
		// management networks may have changed while the change waited.
		if p, err := intrusion.ParsePrefix(value); err != nil || intrusion.Overlaps(m.protectedRanges(ctx, s), p) {
			results = append(results, ActionResult{OK: false, Message: "This address is protected now"})
			audit("", "denied", "This address is protected now")
			return finish("This address is protected now")
		}
		for _, z := range zones {
			_, err := m.addAccessRule(ctx, c, z.ID, z.Name, mode, value, "manual", id, actor, why, until)
			results = append(results, result(z.Name, err))
			audit(z.Name, outcome(err), errText(err))
		}
	case "unblock":
		for _, rid := range params.Rules {
			err := m.removeCloudflareRule(ctx, rid, actor, "removed by "+actor)
			results = append(results, result(rid, err))
			audit(rid, outcome(err), errText(err))
		}
	case "under_attack":
		for _, z := range zones {
			err := m.underAttack(ctx, c, z, actor, id, until)
			results = append(results, result(z.Name, err))
			audit(z.Name, outcome(err), errText(err))
		}
	case "restore":
		for _, z := range zones {
			var rid string
			err := m.DB.QueryRow(ctx, `SELECT id::text FROM fw_cloudflare_rules WHERE connection_id::text=$1 AND zone_id=$2 AND kind='security_level' AND state='active'`, conn, z.ID).Scan(&rid)
			if err == nil {
				err = m.removeCloudflareRule(ctx, rid, actor, "restored by "+actor)
			} else {
				err = errors.New("No Under Attack period WeManageIt started")
			}
			results = append(results, result(z.Name, err))
			audit(z.Name, outcome(err), errText(err))
		}
	case "sync_on":
		var ids []string
		for _, z := range zones {
			ids = append(ids, z.ID)
		}
		sync := CloudflareSync{Enabled: true, Zones: ids, Mode: mode, Max: params.Max, By: actor}
		raw, _ := json.Marshal(sync)
		_, err := m.DB.Exec(ctx, `UPDATE fw_cloudflare SET sync=$2 WHERE id::text=$1`, conn, raw)
		results = append(results, result(c.Name, err))
		audit(c.Name, outcome(err), errText(err))
	case "sync_off":
		_, err := m.DB.Exec(ctx, `UPDATE fw_cloudflare SET sync=jsonb_set(sync,'{enabled}','false') WHERE id::text=$1`, conn)
		results = append(results, result(c.Name, err))
		audit(c.Name, outcome(err), errText(err))
		rows, qerr := m.DB.Query(ctx, `SELECT id::text FROM fw_cloudflare_rules WHERE connection_id::text=$1 AND source='crowdsec_sync' AND state='active'`, conn)
		if qerr == nil {
			var rids []string
			for rows.Next() {
				var rid string
				if rows.Scan(&rid) == nil {
					rids = append(rids, rid)
				}
			}
			rows.Close()
			for _, rid := range rids {
				if err := m.removeCloudflareRule(ctx, rid, actor, "CrowdSec push turned off"); err != nil {
					results = append(results, result(rid, err))
				}
			}
		}
	}
	return finish("")
}

func result(where string, err error) ActionResult {
	if err != nil {
		return ActionResult{Zone: where, OK: false, Message: clip(err.Error(), 300)}
	}
	return ActionResult{Zone: where, OK: true}
}

func outcome(err error) string {
	if err != nil {
		return "failure"
	}
	return "success"
}

func errText(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}

// underAttack turns on Under Attack mode on a zone and keeps the level to
// restore. A zone already in it is left alone and never restored.
func (m *Module) underAttack(ctx context.Context, c cfConn, z ZoneBrief, by, ref string, until time.Time) error {
	level, err := m.cfLevel(ctx, c.Token, z.ID)
	if err != nil {
		return cfWriteError(err)
	}
	if level == "under_attack" {
		return errors.New("Already in Under Attack mode; left as it is")
	}
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO fw_cloudflare_rules(id,connection_id,zone_id,zone_name,kind,previous,source,ref,state,created_by,created_at,expires_at)
 VALUES($1::uuid,$2::uuid,$3,$4,'security_level',$5,'manual',$6,'active',$7,$8,$9)`, id, c.ID, z.ID, z.Name, level, ref, by, m.now().UTC(), until); err != nil {
		if strings.Contains(err.Error(), "fw_cloudflare_rules_one") {
			return errors.New("WeManageIt already put this zone in Under Attack mode")
		}
		return err
	}
	if err := m.cfSetLevel(ctx, c.Token, z.ID, "under_attack"); err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE fw_cloudflare_rules SET state='failed',message=$2,removed_at=$3 WHERE id::text=$1`, id, clip(err.Error(), 300), m.now().UTC())
		return err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE fw_cloudflare_zones SET security_level='under_attack' WHERE connection_id::text=$1 AND zone_id=$2`, c.ID, z.ID)
	return nil
}

// expireCloudflare removes rules and ends Under Attack periods whose end
// date passed. It runs whatever the kill switches say: it only allows more.
func (m *Module) expireCloudflare(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,value,zone_name FROM fw_cloudflare_rules WHERE state='active' AND expires_at<=$1 ORDER BY expires_at LIMIT 50`, m.now())
	if err != nil {
		return
	}
	type due struct{ id, value, zone string }
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.id, &d.value, &d.zone) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		err := m.removeCloudflareRule(ctx, d.id, "WeManageIt", "its end date passed")
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "WeManageIt", Action: "firewall.cloudflare.expire", Resource: d.id, Outcome: outcome(err), Category: "execution",
			Details: map[string]any{"zone": d.zone, "value": d.value, "message": errText(err)}})
	}
}

// SetCrowdSec lets Cloudflare receive CrowdSec's bans; Core calls it only
// in editions that run the CrowdSec module.
func (m *Module) SetCrowdSec(svc crowdsec.DecisionService) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.crowdsec = &crowdsecSource{svc}
}

// syncWant is a CrowdSec ban to push.
type syncWant struct {
	Value string
	Until time.Time
}

// syncNarrow says whether a CrowdSec ban is narrow enough to push without a
// person looking at it: an address, an IPv4 /24 or an IPv6 /48 or /64.
// Wider ranges (IPv4 /16, IPv6 /32), which any machine registered with the
// Local API could send, are left for Block Address.
func syncNarrow(p netip.Prefix) bool {
	return (p.Addr().Is4() && p.Bits() >= 24) || (p.Addr().Is6() && p.Bits() >= 48)
}

// syncDesired are CrowdSec's active bans Cloudflare takes, newest first,
// leaving out protected addresses; skipped counts what is left out.
func (m *Module) syncDesired(ctx context.Context, s Settings, limit int) ([]syncWant, int) {
	m.mu.Lock()
	cs := m.crowdsec
	m.mu.Unlock()
	if cs == nil {
		return nil, 0
	}
	list, err := cs.active(ctx)
	if err != nil {
		return nil, 0
	}
	protected := m.protectedRanges(ctx, s)
	now := m.now().UTC()
	seen := map[string]bool{}
	var out []syncWant
	skipped := 0
	for _, d := range list {
		if t := strings.ToLower(d.Type); t != "" && t != "ban" {
			continue
		}
		_, norm, err := cfTarget(d.Value)
		if err != nil {
			skipped++
			continue
		}
		p, _ := intrusion.ParsePrefix(norm)
		if intrusion.Overlaps(protected, p) || !syncNarrow(p) {
			skipped++
			continue
		}
		if seen[norm] {
			continue
		}
		if len(out) >= limit {
			skipped++
			continue
		}
		seen[norm] = true
		until := now.Add(24 * time.Hour)
		if d.Until != nil && d.Until.After(now) {
			until = *d.Until
		}
		if until.After(now.Add(30 * 24 * time.Hour)) {
			until = now.Add(30 * 24 * time.Hour)
		}
		out = append(out, syncWant{Value: norm, Until: until})
	}
	return out, skipped
}

// syncCloudflare pushes CrowdSec's bans to the zones of connections that
// ask for it: adds what is missing and removes what CrowdSec no longer
// bans, at most cfSyncBatch of each per zone and pass. Off while
// Cloudflare Changes or the connection's Allow Changes is off.
func (m *Module) syncCloudflare(ctx context.Context, force bool) {
	if !force && m.now().Sub(m.cfSyncAt) < cfSyncEvery {
		return
	}
	m.cfSyncAt = m.now()
	s, err := m.Settings(ctx)
	if err != nil || !s.CloudflareWrites {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,sync FROM fw_cloudflare WHERE writes AND (sync->>'enabled')::boolean`)
	if err != nil {
		return
	}
	type conn struct {
		id   string
		sync CloudflareSync
	}
	var list []conn
	for rows.Next() {
		var c conn
		var raw []byte
		if rows.Scan(&c.id, &raw) == nil && json.Unmarshal(raw, &c.sync) == nil {
			list = append(list, c)
		}
	}
	rows.Close()
	for _, cn := range list {
		desired, _ := m.syncDesired(ctx, s, cn.sync.Max)
		want := map[string]syncWant{}
		for _, d := range desired {
			want[d.Value] = d
		}
		c, err := m.cfConnFor(ctx, cn.id, false)
		msg, pushed := "", 0
		if err == nil {
			for _, zone := range cn.sync.Zones {
				var zoneName string
				if m.DB.QueryRow(ctx, `SELECT name FROM fw_cloudflare_zones WHERE connection_id::text=$1 AND zone_id=$2`, cn.id, zone).Scan(&zoneName) != nil {
					msg = "A zone is no longer read"
					continue
				}
				have := map[string]string{}
				if rr, err := m.DB.Query(ctx, `SELECT id::text,value FROM fw_cloudflare_rules WHERE connection_id::text=$1 AND zone_id=$2 AND source='crowdsec_sync' AND state='active'`, cn.id, zone); err == nil {
					for rr.Next() {
						var id, v string
						if rr.Scan(&id, &v) == nil {
							have[v] = id
						}
					}
					rr.Close()
				}
				// A ban Cloudflare refused (a rule of the zone's own for the same
				// address, say) is not asked for again for an hour, so it neither
				// repeats every pass nor holds up the bans after it.
				refused := map[string]bool{}
				if rr, err := m.DB.Query(ctx, `SELECT DISTINCT value FROM fw_cloudflare_rules WHERE connection_id::text=$1 AND zone_id=$2 AND source='crowdsec_sync' AND state='failed' AND created_at>$3
 AND message NOT LIKE '%rate limit%' AND message NOT LIKE '%could not be reached%'`,
					cn.id, zone, m.now().Add(-time.Hour)); err == nil {
					for rr.Next() {
						var v string
						if rr.Scan(&v) == nil {
							refused[v] = true
						}
					}
					rr.Close()
				}
				removed := 0
				for v, id := range have {
					if _, ok := want[v]; ok {
						_, _ = m.DB.Exec(ctx, `UPDATE fw_cloudflare_rules SET expires_at=$2 WHERE id::text=$1`, id, want[v].Until)
						pushed++
						continue
					}
					if removed >= cfSyncBatch {
						continue
					}
					if err := m.removeCloudflareRule(ctx, id, "WeManageIt", "CrowdSec no longer bans it"); err != nil {
						msg = err.Error()
					}
					removed++
				}
				added := 0
				for _, d := range desired {
					if _, ok := have[d.Value]; ok || refused[d.Value] || added >= cfSyncBatch {
						continue
					}
					if _, err := m.addAccessRule(ctx, c, zone, zoneName, cn.sync.Mode, d.Value, "crowdsec_sync", "", "WeManageIt", "CrowdSec ban", d.Until); err != nil {
						msg = err.Error()
						if strings.Contains(msg, "Cloudflare") {
							break
						}
						continue
					}
					added++
					pushed++
				}
			}
		} else {
			msg = err.Error()
		}
		now := m.now().UTC()
		cn.sync.Pushed, cn.sync.Message, cn.sync.At = pushed, clip(msg, 300), &now
		raw, _ := json.Marshal(cn.sync)
		_, _ = m.DB.Exec(ctx, `UPDATE fw_cloudflare SET sync=$2 WHERE id::text=$1 AND (sync->>'enabled')::boolean`, cn.id, raw)
	}
	if len(list) > 0 {
		_ = live.Publish(ctx, m.DB, "/firewall")
	}
}

// pruneCloudflareRules truncates the addresses of rules removed more than
// the full-address period ago and removes records older than the event
// period.
func (m *Module) pruneCloudflareRules(ctx context.Context, s Settings) error {
	now := m.now().UTC()
	old := now.AddDate(0, 0, -s.FullIPDays)
	rows, err := m.DB.Query(ctx, `SELECT id::text,value FROM fw_cloudflare_rules WHERE state<>'active' AND NOT ip_truncated AND value<>'' AND created_at<$1 LIMIT 5000`, old)
	if err != nil {
		return err
	}
	type row struct{ id, value string }
	var list []row
	for rows.Next() {
		var x row
		if rows.Scan(&x.id, &x.value) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	batch := &pgx.Batch{}
	for _, x := range list {
		batch.Queue(`UPDATE fw_cloudflare_rules SET value=$2,ip_truncated=true WHERE id::text=$1`, x.id, intrusion.Truncate(x.value))
	}
	if batch.Len() > 0 {
		if err := m.DB.SendBatch(ctx, batch).Close(); err != nil {
			return err
		}
	}
	if _, err := m.DB.Exec(ctx, `UPDATE fw_cloudflare_actions SET value=CASE WHEN value='' THEN '' ELSE value END,ip_truncated=true WHERE NOT ip_truncated AND created_at<$1 AND state NOT IN ('approval','queued','running')`, old); err != nil {
		return err
	}
	var actions []row
	if rows, err := m.DB.Query(ctx, `SELECT id::text,value FROM fw_cloudflare_actions WHERE ip_truncated AND value<>'' AND value NOT LIKE '%/%' LIMIT 5000`); err == nil {
		for rows.Next() {
			var x row
			if rows.Scan(&x.id, &x.value) == nil {
				actions = append(actions, x)
			}
		}
		rows.Close()
	}
	for _, x := range actions {
		_, _ = m.DB.Exec(ctx, `UPDATE fw_cloudflare_actions SET value=$2 WHERE id::text=$1`, x.id, intrusion.Truncate(x.value))
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM fw_cloudflare_rules WHERE state<>'active' AND created_at<$1`, now.AddDate(0, 0, -s.EventDays)); err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM fw_cloudflare_actions WHERE created_at<$1 AND state NOT IN ('approval','queued','running')`, now.AddDate(0, 0, -s.EventDays))
	return err
}

// stopCloudflare is the kill switch: changes waiting for approval or to run
// are refused. Rules already made stay until their end date.
func (m *Module) stopCloudflare(ctx context.Context, by, connection string) {
	rows, err := m.DB.Query(ctx, `UPDATE fw_cloudflare_actions SET state='rejected',message='Cloudflare changes were turned off',finished_at=$1
 WHERE state IN ('approval','queued') AND kind IN ('block','under_attack','sync_on') AND ($2='' OR connection_id::text=$2) RETURNING id::text,approval_id`, m.now().UTC(), connection)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id, a string
		if rows.Scan(&id, &a) == nil && a != "" {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if m.CloseApproval != nil {
			m.CloseApproval(ctx, CloudflareApprovalKind, id)
		}
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: by, Action: "firewall.cloudflare.stop", Resource: firstNonEmpty(connection, "firewall"), Outcome: "success", Details: map[string]any{"cancelled": len(ids)}})
	_ = live.Publish(ctx, m.DB, "/firewall")
}

// cloudflareBan is active response's ban on Cloudflare: an access rule on
// each zone of the rule, as its owner, ending with the ban.
func (m *Module) cloudflareBan(ctx context.Context, owner platform.User, r ResponseRule, address string, until time.Time) []ResponseStep {
	out := []ResponseStep{}
	s, _ := m.Settings(ctx)
	for _, ref := range r.Spec.Zones {
		conn, zone, _ := strings.Cut(ref, "/")
		st := ResponseStep{Engine: "cloudflare", Where: zone}
		var zoneName string
		_ = m.DB.QueryRow(ctx, `SELECT name FROM fw_cloudflare_zones WHERE connection_id::text=$1 AND zone_id=$2`, conn, zone).Scan(&zoneName)
		st.Where = firstNonEmpty(zoneName, zone)
		switch {
		case owner.Role != "admin":
			st.State, st.Message = "failed", "Only administrators' rules change Cloudflare"
		case !s.CloudflareWrites:
			st.State, st.Message = "failed", "Cloudflare Changes are off in the firewall settings"
		default:
			c, err := m.cfConnFor(ctx, conn, false)
			if err == nil {
				var id string
				id, err = m.addAccessRule(ctx, c, zone, zoneName, r.Spec.CloudflareMode, address, "response", r.ID, owner.Username, "active response "+r.Name, until)
				st.RuleID = id
			}
			if err != nil {
				st.State, st.Message = "failed", clip(err.Error(), 300)
			} else {
				st.State = "done"
			}
		}
		out = append(out, st)
	}
	return out
}

// CloudflareChanges are the rules WeManageIt made in Cloudflare and the
// changes asked for, for the Cloudflare tab.
type CloudflareChanges struct {
	On      bool               `json:"on"`
	Rules   []CloudflareRule   `json:"rules"`
	Actions []CloudflareAction `json:"actions"`
	// UnderAttackHours is the longest Under Attack period.
	UnderAttackHours int       `json:"underAttackHours"`
	GeneratedAt      time.Time `json:"generatedAt"`
}

func (m *Module) cloudflareChanges(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	s, _ := m.Settings(ctx)
	v := CloudflareChanges{On: s.CloudflareWrites, UnderAttackHours: s.UnderAttackHours, GeneratedAt: m.now().UTC()}
	var err error
	if v.Rules, err = m.cloudflareRules(ctx, "", false, 500); err != nil {
		platform.Error(w, 500, "Could not read the Cloudflare changes")
		return
	}
	if v.Actions, err = m.cloudflareActions(ctx, 100); err != nil {
		platform.Error(w, 500, "Could not read the Cloudflare changes")
		return
	}
	platform.JSON(w, 200, v)
}

// WritesInput turns Allow Changes on or off for a connection; turning it
// on is confirmed by typing the connection's name.
type WritesInput struct {
	Writes  bool   `json:"writes"`
	Confirm string `json:"confirm"`
}

func (m *Module) setCloudflareWrites(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var in WritesInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request")
		return
	}
	var name string
	var before bool
	if err := m.DB.QueryRow(ctx, `SELECT name,writes FROM fw_cloudflare WHERE id::text=$1`, id).Scan(&name, &before); err != nil {
		platform.Error(w, 404, "There is no such Cloudflare connection")
		return
	}
	if in.Writes {
		if strings.TrimSpace(in.Confirm) != name {
			platform.Error(w, 400, "Type "+name+" to confirm")
			return
		}
		if m.StepUp != nil && !m.StepUp(w, r) {
			return
		}
	}
	q := `UPDATE fw_cloudflare SET writes=$2 WHERE id::text=$1`
	if !in.Writes {
		q = `UPDATE fw_cloudflare SET writes=false,sync=jsonb_set(sync,'{enabled}','false') WHERE id::text=$1`
	}
	var err error
	if in.Writes {
		_, err = m.DB.Exec(ctx, q, id, true)
	} else {
		_, err = m.DB.Exec(ctx, q, id)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if !in.Writes {
		// Changes waiting on this connection that block more are refused.
		m.stopCloudflare(context.WithoutCancel(ctx), platform.CurrentUser(r).Username, id)
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.cloudflare.writes", id, "success", map[string]any{"name": name, "from": before, "to": in.Writes}))
	_ = live.Publish(ctx, m.DB, "/firewall")
	w.WriteHeader(204)
}
