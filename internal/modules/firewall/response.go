package firewall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/intrusion"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Active response (FW6): rules such as "an address that triggers 20
// refusals across at least 2 sources within 10 minutes is banned for 4
// hours by CrowdSec". A rule starts in Dry Run, where it only records whom
// it would have banned. Enforcing it needs its preview's digest, its name
// typed back, a recent sign-in, the Change Calendar and, by default, an
// approval; editing it needs it back in Dry Run. Each ban goes through the
// engine's own guarded path (banners.go, and Cloudflare's in cfwrite.go) as
// the person who enforced the rule, with their rights checked again each
// time; the Never Ban list, WeManageIt's and Core's own addresses and the
// management networks are never banned, the Change Calendar is asked again
// for every ban, and a rule bans at most its hourly cap. Every ban lasts
// the rule's duration and can be undone. Active Response in the settings is
// the kill switch.

// schemaResponse is FW6's active response tables.
const schemaResponse = `
CREATE TABLE fw_active_response_rules(
 id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '',
 mode text NOT NULL CHECK(mode IN ('dry_run','approval','enforce','paused')),
 spec jsonb NOT NULL, environment_ids uuid[] NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1,
 owner_id text NOT NULL DEFAULT '', owner_name text NOT NULL DEFAULT '', approval_id text NOT NULL DEFAULT '', digest text NOT NULL DEFAULT '',
 message text NOT NULL DEFAULT '', last_run_at timestamptz,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL,
 archived_at timestamptz);
CREATE UNIQUE INDEX fw_active_response_rules_name ON fw_active_response_rules(lower(name)) WHERE archived_at IS NULL;
CREATE TABLE fw_active_responses(
 id uuid PRIMARY KEY, rule_id uuid NOT NULL REFERENCES fw_active_response_rules(id), rule_name text NOT NULL,
 address inet NOT NULL, ip_truncated boolean NOT NULL DEFAULT false,
 state text NOT NULL CHECK(state IN ('dry_run','protected','held','active','partial','failed','expired','undone')),
 events bigint NOT NULL DEFAULT 0, sources text[] NOT NULL DEFAULT '{}', feeds text[] NOT NULL DEFAULT '{}',
 environment_ids uuid[] NOT NULL DEFAULT '{}', steps jsonb NOT NULL DEFAULT '[]', message text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL, finished_at timestamptz, finished_by text NOT NULL DEFAULT '');
CREATE INDEX fw_active_responses_rule ON fw_active_responses(rule_id, address);
CREATE INDEX fw_active_responses_created ON fw_active_responses(created_at DESC);
CREATE INDEX fw_active_responses_open ON fw_active_responses(expires_at) WHERE state IN ('active','partial');
INSERT INTO module_migrations VALUES('firewall',7);`

// ResponseRight lets its holder manage active response rules and undo
// their bans, for rules on Servers they may run things on (the right's
// Applies To). Cloudflare zones and CrowdSec Local API connections stay
// with administrators.
const ResponseRight = "firewall.response"

// ResponseApprovalKind is the kind of approvals enforcing a rule waits for.
const ResponseApprovalKind = "firewall_response"

// responseEvery is how often rules are evaluated.
const responseEvery = 30 * time.Second

// ResponseActions are the event actions a rule may count: refusals.
var ResponseActions = []string{"block", "ban", "denied", "auth_failed", "rate_limited", "challenge", "reject", "drop"}

// ResponseEngines are where a rule may ban.
var ResponseEngines = []string{"crowdsec", "fail2ban", "cloudflare"}

// ResponseSpec is what a rule counts and what it does.
type ResponseSpec struct {
	// Sources are the event sources counted; empty counts every one.
	Sources []string `json:"sources"`
	// Actions are the event actions counted.
	Actions []string `json:"actions"`
	// Threshold events (weighted) within WindowMinutes, from at least
	// MinSources different sources.
	Threshold     int `json:"threshold"`
	WindowMinutes int `json:"windowMinutes"`
	MinSources    int `json:"minSources"`
	// Feeds, when set, count only addresses that one of these blocking
	// threat intel feeds lists with at least MinConfidence.
	Feeds         []string `json:"feeds"`
	MinConfidence int      `json:"minConfidence"`
	// Engines ban: crowdsec on Servers and Connections, fail2ban in Jail
	// on Servers, cloudflare on Zones ("<connection>/<zone>") with
	// CloudflareMode block or managed_challenge.
	Engines        []string `json:"engines"`
	Servers        []string `json:"servers"`
	Connections    []string `json:"connections"`
	Jail           string   `json:"jail"`
	Zones          []string `json:"zones"`
	CloudflareMode string   `json:"cloudflareMode"`
	// DurationMinutes is how long a ban lasts (1 minute to 30 days).
	DurationMinutes int `json:"durationMinutes"`
	// MaxPerHour caps the bans a rule makes in an hour.
	MaxPerHour int `json:"maxPerHour"`
}

// ResponseRule is a rule as listed.
type ResponseRule struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Mode        string       `json:"mode"`
	Spec        ResponseSpec `json:"spec"`
	Text        string       `json:"text"`
	Servers     []string     `json:"servers"`
	Version     int          `json:"version"`
	OwnerName   string       `json:"ownerName"`
	ApprovalID  string       `json:"approvalId"`
	Message     string       `json:"message"`
	LastRunAt   *time.Time   `json:"lastRunAt"`
	Bans24h     int          `json:"bans24h"`
	DryRuns24h  int          `json:"dryRuns24h"`
	UpdatedBy   string       `json:"updatedBy"`
	UpdatedAt   time.Time    `json:"updatedAt"`
	Archived    bool         `json:"archived"`

	ownerID string
	envs    []string
}

// ResponseRuleInput creates or changes a rule.
type ResponseRuleInput struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Spec        ResponseSpec `json:"spec"`
	Version     int          `json:"version"`
}

// ResponseStep is what one engine did for a response.
type ResponseStep struct {
	Engine string `json:"engine"`
	// Where names the Servers, connections or zone.
	Where   string `json:"where"`
	Request string `json:"request,omitempty"`
	// RuleID is a Cloudflare rule WeManageIt created.
	RuleID string `json:"ruleId,omitempty"`
	// State is requested, approval, done, failed or removed.
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// Response is a ban a rule made, would have made (dry run), or spared.
type Response struct {
	ID         string         `json:"id"`
	RuleID     string         `json:"ruleId"`
	RuleName   string         `json:"ruleName"`
	Address    string         `json:"address"`
	Truncated  bool           `json:"truncated"`
	State      string         `json:"state"`
	Events     int64          `json:"events"`
	Sources    []string       `json:"sources"`
	Feeds      []string       `json:"feeds"`
	Steps      []ResponseStep `json:"steps"`
	Message    string         `json:"message"`
	CreatedAt  time.Time      `json:"createdAt"`
	ExpiresAt  time.Time      `json:"expiresAt"`
	FinishedAt *time.Time     `json:"finishedAt"`
	FinishedBy string         `json:"finishedBy"`
}

// mayResponse: administrators and holders of ResponseRight.
func (m *Module) mayResponse(ctx context.Context, u platform.User) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, ResponseRight))
}

func sortedUniq(list []string) []string {
	out := uniq(list)
	slices.Sort(out)
	return out
}

func subset(list, of []string) bool {
	for _, s := range list {
		if !slices.Contains(of, s) {
			return false
		}
	}
	return true
}

var zoneRefRE = func(s string) bool {
	conn, zone, ok := strings.Cut(s, "/")
	return ok && uuidLike(conn) && validZoneID(zone)
}

// clean checks a rule and fills defaults.
func (in *ResponseRuleInput) clean() error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	s := &in.Spec
	s.Sources, s.Actions, s.Feeds, s.Engines = sortedUniq(s.Sources), sortedUniq(s.Actions), sortedUniq(s.Feeds), sortedUniq(s.Engines)
	s.Servers, s.Connections, s.Zones = sortedUniq(s.Servers), sortedUniq(s.Connections), sortedUniq(s.Zones)
	s.Jail = strings.TrimSpace(s.Jail)
	if len(s.Actions) == 0 {
		s.Actions = []string{"auth_failed", "ban", "block", "denied", "rate_limited"}
	}
	if s.MinSources == 0 {
		s.MinSources = 1
	}
	if s.MaxPerHour == 0 {
		s.MaxPerHour = 50
	}
	if s.CloudflareMode == "" {
		s.CloudflareMode = "block"
	}
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || !nameRE.MatchString(in.Name):
		return errors.New("The name is 1 to 80 letters, digits, spaces and simple punctuation")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("The description is at most 500 characters")
	case !subset(s.Sources, Sources):
		return errors.New("Unknown event source")
	case !subset(s.Actions, ResponseActions):
		return errors.New("A rule counts refusals: block, ban, denied, auth_failed, rate_limited, challenge, reject or drop")
	case s.Threshold < 1 || s.Threshold > 100000:
		return errors.New("The threshold is 1 to 100,000 events")
	case s.WindowMinutes < 1 || s.WindowMinutes > 1440:
		return errors.New("The window is 1 to 1,440 minutes")
	case s.MinSources < 1 || s.MinSources > len(Sources):
		return fmt.Errorf("An address is seen by 1 to %d sources", len(Sources))
	case len(s.Feeds) > 20:
		return errors.New("A rule uses at most 20 feeds")
	case s.MinConfidence < 0 || s.MinConfidence > 100:
		return errors.New("The minimum confidence is 0 to 100")
	case len(s.Engines) == 0:
		return errors.New("Choose where the rule bans: CrowdSec, Fail2ban or Cloudflare")
	case !subset(s.Engines, ResponseEngines):
		return errors.New("A rule bans through CrowdSec, Fail2ban or Cloudflare")
	case len(s.Servers) > 500 || len(s.Connections) > 50 || len(s.Zones) > 50:
		return errors.New("A rule reaches at most 500 Servers, 50 connections and 50 zones")
	case s.DurationMinutes < 1 || s.DurationMinutes > 43200:
		return errors.New("A ban lasts 1 minute to 30 days")
	case s.MaxPerHour < 1 || s.MaxPerHour > 1000:
		return errors.New("A rule bans 1 to 1,000 addresses an hour")
	case s.CloudflareMode != "block" && s.CloudflareMode != "managed_challenge":
		return errors.New("Cloudflare blocks or challenges")
	}
	for _, id := range append(append(slices.Clone(s.Servers), s.Connections...), s.Feeds...) {
		if !uuidLike(id) {
			return errors.New("Unknown Server, connection or feed")
		}
	}
	for _, z := range s.Zones {
		if !zoneRefRE(z) {
			return errors.New("Unknown Cloudflare zone")
		}
	}
	has := func(e string) bool { return slices.Contains(s.Engines, e) }
	if (has("crowdsec") && len(s.Servers) == 0 && len(s.Connections) == 0) || (has("fail2ban") && len(s.Servers) == 0) {
		return errors.New("Choose the Servers (or CrowdSec connections) the rule bans on")
	}
	if has("fail2ban") && !objectNameRE.MatchString(s.Jail) {
		return errors.New("Name the Fail2ban jail to ban in")
	}
	if has("cloudflare") && len(s.Zones) == 0 {
		return errors.New("Choose the Cloudflare zones the rule blocks on")
	}
	if !has("fail2ban") {
		s.Jail = ""
	}
	if !has("cloudflare") {
		s.Zones, s.CloudflareMode = []string{}, "block"
	}
	if !has("crowdsec") {
		s.Connections = []string{}
	}
	if !has("crowdsec") && !has("fail2ban") {
		s.Servers = []string{}
	}
	in.Description = printable(in.Description, 2000)
	return nil
}

var objectNameRE = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,64}$`)

// describeSpec is a rule in words.
func describeSpec(s ResponseSpec, feeds map[string]string) string {
	src := "any source"
	if len(s.Sources) > 0 {
		src = strings.Join(s.Sources, ", ")
	}
	t := fmt.Sprintf("%d refusals (%s) from %s within %d minutes", s.Threshold, strings.Join(s.Actions, ", "), src, s.WindowMinutes)
	if s.MinSources > 1 {
		t += fmt.Sprintf(", seen by at least %d sources", s.MinSources)
	}
	if len(s.Feeds) > 0 {
		var names []string
		for _, f := range s.Feeds {
			names = append(names, firstNonEmpty(feeds[f], "a removed feed"))
		}
		t += ", listed by " + strings.Join(names, " or ")
		if s.MinConfidence > 0 {
			t += fmt.Sprintf(" with confidence %d or more", s.MinConfidence)
		}
	}
	var where []string
	for _, e := range s.Engines {
		switch e {
		case "crowdsec":
			where = append(where, "CrowdSec")
		case "fail2ban":
			where = append(where, "Fail2ban jail "+s.Jail)
		case "cloudflare":
			mode := "Cloudflare block"
			if s.CloudflareMode == "managed_challenge" {
				mode = "Cloudflare challenge"
			}
			where = append(where, mode)
		}
	}
	return t + ": ban for " + minutesText(s.DurationMinutes) + " by " + strings.Join(where, ", ")
}

func minutesText(n int) string {
	switch {
	case n%1440 == 0:
		return plural(n/1440, "day")
	case n%60 == 0:
		return plural(n/60, "hour")
	}
	return plural(n, "minute")
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// ruleDigest binds an enforcement to the rule's name, version and spec.
func ruleDigest(r ResponseRule) string {
	raw, _ := json.Marshal(struct {
		Name    string
		Version int
		Spec    ResponseSpec
	}{r.Name, r.Version, r.Spec})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

const ruleColumns = `id::text,name,description,mode,spec,environment_ids::text[],version,owner_id,owner_name,approval_id,message,last_run_at,updated_by,updated_at,archived_at IS NOT NULL`

func scanRule(row pgx.Row) (ResponseRule, error) {
	var r ResponseRule
	var spec []byte
	err := row.Scan(&r.ID, &r.Name, &r.Description, &r.Mode, &spec, &r.envs, &r.Version, &r.ownerID, &r.OwnerName, &r.ApprovalID, &r.Message, &r.LastRunAt, &r.UpdatedBy, &r.UpdatedAt, &r.Archived)
	if err == nil {
		err = json.Unmarshal(spec, &r.Spec)
	}
	for _, p := range []*[]string{&r.Spec.Sources, &r.Spec.Actions, &r.Spec.Feeds, &r.Spec.Engines, &r.Spec.Servers, &r.Spec.Connections, &r.Spec.Zones} {
		if *p == nil {
			*p = []string{}
		}
	}
	r.Servers = []string{}
	return r, err
}

// visibleRule: an administrator sees every rule; others a rule whose
// Servers they may all read (a rule on no Server, only Cloudflare zones or
// Local API connections, is for administrators).
func visibleSQL(column string) string {
	return `($1 OR (cardinality(` + column + `)>0 AND ` + column + ` <@ $2::uuid[]))`
}

func (m *Module) rules(ctx context.Context, u platform.User, id string) ([]ResponseRule, error) {
	all := u.Role == "admin"
	envs := []string{}
	if !all {
		var err error
		if envs, err = m.visibleEnvs(ctx, u); err != nil {
			return nil, err
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT `+ruleColumns+` FROM fw_active_response_rules WHERE `+visibleSQL("environment_ids")+` AND ($3='' OR id::text=$3) AND ($3<>'' OR archived_at IS NULL)
 ORDER BY lower(name)`, all, envs, id)
	if err != nil {
		return nil, err
	}
	out := []ResponseRule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	rows.Close()
	feeds := map[string]string{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM fw_threat_feeds`); err == nil {
		for rows.Next() {
			var fid, name string
			if rows.Scan(&fid, &name) == nil {
				feeds[fid] = name
			}
		}
		rows.Close()
	}
	var ids []string
	for _, r := range out {
		ids = append(ids, r.envs...)
	}
	names := m.envNames(ctx, uniq(ids))
	since := m.now().Add(-24 * time.Hour)
	for i := range out {
		r := &out[i]
		r.Text = describeSpec(r.Spec, feeds)
		for _, e := range r.envs {
			if n, ok := names[e]; ok {
				r.Servers = append(r.Servers, n)
			}
		}
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state IN ('active','partial','failed','expired','undone')),count(*) FILTER (WHERE state='dry_run')
 FROM fw_active_responses WHERE rule_id::text=$1 AND created_at>=$2`, r.ID, since).Scan(&r.Bans24h, &r.DryRuns24h)
	}
	return out, nil
}

// checkAccess checks the person may act on what a rule names: execute
// access to every Server, and administrators only for connections and
// zones. It is what managing, answering and owning a saved rule need; a
// feed removed since does not lock the rule (its runs and preview say so).
func (m *Module) checkAccess(ctx context.Context, u platform.User, s ResponseSpec) error {
	if u.Role != "admin" && (len(s.Connections) > 0 || len(s.Zones) > 0 || slices.Contains(s.Engines, "cloudflare")) {
		return errors.New("Only administrators may use CrowdSec connections and Cloudflare zones")
	}
	for _, env := range s.Servers {
		if !m.canExecute(ctx, u, env) {
			return errors.New("You may not run things on every Server the rule names")
		}
	}
	return nil
}

// checkTargets checks a rule being written: checkAccess, and that its
// Servers, blocking feeds and engines exist.
func (m *Module) checkTargets(ctx context.Context, u platform.User, s ResponseSpec) error {
	if err := m.checkAccess(ctx, u, s); err != nil {
		return err
	}
	if len(s.Servers) > 0 {
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM environments WHERE id::text=ANY($1)`, s.Servers).Scan(&n); err != nil || n != len(s.Servers) {
			return errors.New("Unknown Server")
		}
	}
	if len(s.Feeds) > 0 {
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_threat_feeds WHERE id::text=ANY($1) AND action='block'`, s.Feeds).Scan(&n); err != nil || n != len(s.Feeds) {
			return errors.New("A rule uses only feeds whose action is Block")
		}
	}
	for _, e := range s.Engines {
		if e != "cloudflare" && m.banner(e) == nil {
			return errors.New(engineTitle(e) + " is not part of this edition")
		}
	}
	return nil
}

func engineTitle(e string) string {
	return map[string]string{"crowdsec": "CrowdSec", "fail2ban": "Fail2ban", "cloudflare": "Cloudflare"}[e]
}

// ActiveResponseView is the Active Response tab.
type ActiveResponseView struct {
	// On is the kill switch in the settings: off, only dry runs run.
	On        bool           `json:"on"`
	Rules     []ResponseRule `json:"rules"`
	Responses []Response     `json:"responses"`
	Active    int            `json:"active"`
	Bans24h   int            `json:"bans24h"`
	Spared24h int            `json:"spared24h"`
	// Engines are those this edition bans through.
	Engines     []string  `json:"engines"`
	MayManage   bool      `json:"mayManage"`
	GeneratedAt time.Time `json:"generatedAt"`
}

func (m *Module) responses(ctx context.Context, u platform.User, rule, address string, limit int) ([]Response, error) {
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
	rows, err := m.DB.Query(ctx, `SELECT id::text,rule_id::text,rule_name,CASE WHEN ip_truncated THEN address::text ELSE host(address) END,ip_truncated,state,events,sources,feeds,steps,message,
 created_at,expires_at,finished_at,finished_by FROM fw_active_responses WHERE `+visibleSQL("environment_ids")+` AND ($3='' OR rule_id::text=$3)
 AND ($4::cidr IS NULL OR address <<= $4::cidr OR address >>= $4::cidr) ORDER BY created_at DESC LIMIT $5`, all, envs, rule, prefix, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Response{}
	for rows.Next() {
		var x Response
		var steps []byte
		if err := rows.Scan(&x.ID, &x.RuleID, &x.RuleName, &x.Address, &x.Truncated, &x.State, &x.Events, &x.Sources, &x.Feeds, &steps, &x.Message, &x.CreatedAt, &x.ExpiresAt, &x.FinishedAt, &x.FinishedBy); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(steps, &x.Steps)
		if x.Steps == nil {
			x.Steps = []ResponseStep{}
		}
		if x.Sources == nil {
			x.Sources = []string{}
		}
		if x.Feeds == nil {
			x.Feeds = []string{}
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (m *Module) responseView(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, _ := m.Settings(ctx)
	v := ActiveResponseView{On: s.ActiveResponse, Engines: []string{}, MayManage: m.mayResponse(ctx, u), GeneratedAt: m.now().UTC()}
	for _, e := range ResponseEngines {
		if e == "cloudflare" || m.banner(e) != nil {
			v.Engines = append(v.Engines, e)
		}
	}
	var err error
	if v.Rules, err = m.rules(ctx, u, ""); err != nil {
		platform.Error(w, 500, "Could not read the active response rules")
		return
	}
	if v.Responses, err = m.responses(ctx, u, r.URL.Query().Get("rule"), strings.TrimSpace(r.URL.Query().Get("q")), 200); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	since := m.now().Add(-24 * time.Hour)
	for _, x := range v.Responses {
		switch {
		case x.State == "active" || x.State == "partial":
			v.Active++
		}
		if x.CreatedAt.After(since) {
			switch x.State {
			case "active", "partial", "failed", "expired", "undone":
				v.Bans24h++
			case "protected":
				v.Spared24h++
			}
		}
	}
	platform.JSON(w, 200, v)
}

func (m *Module) createRule(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayResponse(ctx, u) {
		platform.Error(w, 403, "Active response needs the Firewall Active Response right")
		return
	}
	var in ResponseRuleInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid rule")
		return
	}
	if err := in.clean(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.checkTargets(ctx, u, in.Spec); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	id, now := platform.ID(), m.now().UTC()
	spec, _ := json.Marshal(in.Spec)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO fw_active_response_rules(id,name,description,mode,spec,environment_ids,created_by,created_at,updated_by,updated_at)
 VALUES($1::uuid,$2,$3,'dry_run',$4,$5::uuid[],$6,$7,$6,$7)`, id, in.Name, in.Description, spec, in.Spec.Servers, u.Username, now); err != nil {
		if strings.Contains(err.Error(), "fw_active_response_rules_name") {
			platform.Error(w, 409, "Another rule has this name")
			return
		}
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "firewall.response.rule.add", id, "success", nil, in); err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall/response"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	list, _ := m.rules(ctx, platform.User{Role: "admin"}, id)
	if len(list) == 1 {
		platform.JSON(w, 201, list[0])
		return
	}
	platform.JSON(w, 201, map[string]string{"id": id})
}

// ruleFor loads a rule the person may manage: visible to them, with execute
// access to its Servers (and administrators for connections and zones).
func (m *Module) ruleFor(w http.ResponseWriter, r *http.Request, id string) (ResponseRule, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayResponse(ctx, u) {
		platform.Error(w, 403, "Active response needs the Firewall Active Response right")
		return ResponseRule{}, false
	}
	list, err := m.rules(ctx, u, id)
	if err != nil || len(list) != 1 {
		platform.Error(w, 404, "There is no such rule")
		return ResponseRule{}, false
	}
	if err := m.checkAccess(ctx, u, list[0].Spec); err != nil {
		platform.Error(w, 403, err.Error())
		return ResponseRule{}, false
	}
	return list[0], true
}

func (m *Module) saveRule(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	before, ok := m.ruleFor(w, r, id)
	if !ok {
		return
	}
	var in ResponseRuleInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid rule")
		return
	}
	if err := in.clean(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.checkTargets(ctx, u, in.Spec); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if before.Archived {
		platform.Error(w, 409, "The rule is archived")
		return
	}
	if before.Mode == "enforce" || before.Mode == "approval" {
		platform.Error(w, 409, "Switch the rule to Dry Run before changing it")
		return
	}
	spec, _ := json.Marshal(in.Spec)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE fw_active_response_rules SET name=$2,description=$3,spec=$4,environment_ids=$5::uuid[],mode='dry_run',message='',version=version+1,updated_by=$6,updated_at=$7
 WHERE id::text=$1 AND version=$8 AND mode IN ('dry_run','paused') AND archived_at IS NULL`, id, in.Name, in.Description, spec, in.Spec.Servers, u.Username, m.now().UTC(), in.Version)
	if err != nil {
		if strings.Contains(err.Error(), "fw_active_response_rules_name") {
			platform.Error(w, 409, "Another rule has this name")
			return
		}
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The rule changed since you opened it; reload and try again")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "firewall.response.rule.change", id, "success", ResponseRuleInput{Name: before.Name, Description: before.Description, Spec: before.Spec, Version: before.Version}, in); err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall/response"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	list, _ := m.rules(ctx, platform.User{Role: "admin"}, id)
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
		return
	}
	w.WriteHeader(204)
}

// setMode moves a rule back to Dry Run (the approval it waited for, if
// any, is closed) or archives it.
func (m *Module) setMode(archive bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
		rule, ok := m.ruleFor(w, r, id)
		if !ok {
			return
		}
		action, q := "firewall.response.rule.dry_run", `UPDATE fw_active_response_rules SET mode='dry_run',approval_id='',owner_id='',owner_name='',message='',updated_by=$2,updated_at=$3 WHERE id::text=$1 AND archived_at IS NULL`
		if archive {
			if rule.Mode == "enforce" || rule.Mode == "approval" {
				platform.Error(w, 409, "Switch the rule to Dry Run before archiving it")
				return
			}
			action, q = "firewall.response.rule.archive", `UPDATE fw_active_response_rules SET archived_at=$3,updated_by=$2,updated_at=$3 WHERE id::text=$1 AND archived_at IS NULL AND mode IN ('dry_run','paused')`
		}
		tag, err := m.DB.Exec(ctx, q, id, u.Username, m.now().UTC())
		if err != nil || tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The rule changed; reload and try again")
			return
		}
		if rule.Mode == "approval" && rule.ApprovalID != "" && m.CloseApproval != nil {
			m.CloseApproval(ctx, ResponseApprovalKind, id)
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, action, id, "success", map[string]any{"name": rule.Name, "from": rule.Mode}))
		_ = live.Publish(ctx, m.DB, "/firewall/response")
		if m.Resolve != nil {
			_ = m.Resolve(ctx, "firewall-response:"+id, "The rule no longer enforces")
		}
		w.WriteHeader(204)
	}
}

// Candidate is an address a rule's condition holds for now.
type Candidate struct {
	Address string   `json:"address"`
	Events  int64    `json:"events"`
	Sources []string `json:"sources"`
	Servers []string `json:"servers"`
	Feeds   []string `json:"feeds"`
	// Protected is never banned; Reason says why.
	Protected bool   `json:"protected"`
	Reason    string `json:"reason,omitempty"`
	// Responded: the rule already acted on it and its ban has not ended.
	Responded bool `json:"responded"`

	envs []string
}

// RulePreview is what a rule would do now.
type RulePreview struct {
	Text       string      `json:"text"`
	Candidates []Candidate `json:"candidates"`
	// Places are where each engine would ban.
	Places   []EnginePlaces `json:"places"`
	Warnings []string       `json:"warnings"`
	// NeedsApproval, Digest and ConfirmName enforce a saved rule.
	NeedsApproval bool   `json:"needsApproval"`
	Digest        string `json:"digest"`
	ConfirmName   string `json:"confirmName"`
	On            bool   `json:"on"`
}

// EnginePlaces are where one engine would ban.
type EnginePlaces struct {
	Engine  string   `json:"engine"`
	Places  []string `json:"places"`
	Problem string   `json:"problem,omitempty"`
}

// cloudflareRanges are Cloudflare's published edge ranges
// (cloudflare.com/ips). A request proxied by Cloudflare reaches a Server
// from one of them; a proxy or log that does not restore the visitor's
// address records Cloudflare's instead, and banning it would cut off every
// visitor that edge serves. They are never banned.
var cloudflareRanges = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", "108.162.192.0/18",
		"190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14",
		"172.64.0.0/13", "131.0.72.0/22", "2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
		"2a06:98c0::/29", "2c0f:f248::/32"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// protectedRanges are never banned by a rule or a Cloudflare change: the
// Never Ban list, WeManageIt's public address, the management networks, the
// addresses of the machine Core runs on, the public addresses the Servers'
// agents report or connect from, the addresses administrators and
// operators signed in from in the last day, and Cloudflare's edge ranges.
func (m *Module) protectedRanges(ctx context.Context, s Settings) []netip.Prefix {
	var never []string
	if m.NeverBan != nil {
		never, _ = m.NeverBan(ctx)
	}
	public := ""
	if m.PublicURL != nil {
		public = m.PublicURL(ctx)
	}
	out := intrusion.Protected(ctx, never, "", public)
	for _, src := range s.ManagementSources {
		if p, err := intrusion.ParsePrefix(src); err == nil {
			out = append(out, p)
		}
	}
	out = append(out, coreAddresses()...)
	if o, err := m.owned(ctx, 24*time.Hour); err == nil {
		for addr := range o.owners {
			if p, err := intrusion.ParsePrefix(addr); err == nil {
				out = append(out, p)
			}
		}
	}
	out = append(out, m.operatorAddresses(ctx)...)
	out = append(out, cloudflareRanges...)
	return out
}

// operatorAddresses are the addresses administrators and operators used
// in the last day, so a rule never bans the people who run WeManageIt.
func (m *Module) operatorAddresses(ctx context.Context) []netip.Prefix {
	var out []netip.Prefix
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT s.address FROM sessions s JOIN users u ON u.id=s.user_id
 WHERE s.address<>'' AND s.expires_at>$1 AND s.last_seen>$2 AND u.role IN ('admin','operator') LIMIT 500`, m.now(), m.now().Add(-24*time.Hour))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if rows.Scan(&a) == nil {
			if p, err := intrusion.ParsePrefix(a); err == nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// spoofableSources record a packet's source address without a completed
// connection (a dropped SYN, a UDP packet, a single packet an IDS
// signature matched), so anyone can forge it.
var spoofableSources = []string{"host_fw", "ids", "netflow", applianceSource}

// forwardedSources name the client from forwarded headers when the proxy is
// set to trust them.
var forwardedSources = []string{"traefik", "pangolin"}

// spoofWarnings says when a rule can be made to ban an address that never
// attacked: when forgeable sources alone can meet its condition.
func spoofWarnings(s ResponseSpec) []string {
	srcs := s.Sources
	if len(srcs) == 0 {
		srcs = Sources
	}
	var out []string
	forged := 0
	for _, src := range srcs {
		if slices.Contains(spoofableSources, src) {
			forged++
		}
	}
	if forged > 0 && forged >= s.MinSources && len(s.Feeds) == 0 {
		out = append(out, "Host firewall, IDS and traffic records log packets whose source address can be forged without a connection, so this rule could be made to ban an address that never attacked you. Ask for a second source that needs a connection (CrowdSec, Fail2ban, Cloudflare or a proxy) or a threat intel feed.")
	}
	for _, src := range srcs {
		if slices.Contains(forwardedSources, src) {
			out = append(out, "Traefik and Pangolin name the client from X-Forwarded-For when they are set to trust it. Make sure they trust it only from your own load balancers or Cloudflare, or a visitor can name any address.")
			break
		}
	}
	return out
}

// eventScope is the Servers whose events a rule counts for actor: an
// administrator's every event; anyone else's only those of the rule's own
// Servers, which they may run things on.
func eventScope(actor platform.User, spec ResponseSpec) []string {
	if actor.Role == "admin" {
		return nil
	}
	return nonNil(spec.Servers)
}

// ruleActor is whom a rule runs for: its owner while it enforces, else the
// person who last changed it. Someone not found counts as not an
// administrator.
func (m *Module) ruleActor(ctx context.Context, r ResponseRule, owner platform.User) platform.User {
	if r.Mode == "enforce" {
		return owner
	}
	var id string
	if m.ActiveUser == nil || m.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1`, r.UpdatedBy).Scan(&id) != nil {
		return platform.User{}
	}
	u, ok := m.ActiveUser(ctx, id)
	if !ok {
		return platform.User{}
	}
	return u
}

// feedProblem says when feeds a rule names were removed, turned off or no
// longer block, so it counts fewer addresses or none.
func (m *Module) feedProblem(ctx context.Context, spec ResponseSpec) string {
	if len(spec.Feeds) == 0 {
		return ""
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_threat_feeds WHERE id::text=ANY($1) AND enabled AND action='block'`, spec.Feeds).Scan(&n); err != nil || n == len(spec.Feeds) {
		return ""
	}
	if n == 0 {
		return "Every threat intel feed the rule uses was removed, turned off or no longer blocks, so it matches nothing"
	}
	return fmt.Sprintf("%d of the rule's %d threat intel feeds were removed, turned off or no longer block", len(spec.Feeds)-n, len(spec.Feeds))
}

// candidates are the addresses a rule's condition holds for at now, from
// the events of scope's Servers (nil: every event).
func (m *Module) candidates(ctx context.Context, ruleID string, spec ResponseSpec, protected []netip.Prefix, scope []string) ([]Candidate, error) {
	now := m.now().UTC()
	feeds := spec.Feeds
	if feeds == nil {
		feeds = []string{}
	}
	all := scope == nil
	rows, err := m.DB.Query(ctx, `SELECT host(e.src_ip),sum(e.weight),array_agg(DISTINCT e.source),COALESCE(array_agg(DISTINCT e.environment_id::text) FILTER (WHERE e.environment_id IS NOT NULL),'{}'),
 ARRAY(SELECT DISTINCT f.name FROM fw_threat_entries t JOIN fw_threat_feeds f ON f.id=t.feed_id WHERE f.id::text=ANY($4) AND f.enabled AND f.action='block' AND f.confidence>=$5
  AND t.network >>= e.src_ip AND (t.expires_at IS NULL OR t.expires_at>$6)
  UNION SELECT f.name FROM fw_threat_matches x JOIN fw_threat_feeds f ON f.id=x.feed_id WHERE f.id::text=ANY($4) AND f.enabled AND f.action='block' AND f.confidence>=$5
  AND x.address=e.src_ip AND x.via<>'' AND x.last_seen>=$1),
 EXISTS(SELECT 1 FROM fw_active_responses r WHERE r.rule_id::text=$9 AND r.address=e.src_ip AND r.expires_at>$6)
 FROM sec_events e WHERE e.at>=$1 AND NOT e.ip_truncated AND e.src_ip IS NOT NULL AND masklen(e.src_ip)=CASE WHEN family(e.src_ip)=4 THEN 32 ELSE 128 END
 AND (cardinality($2::text[])=0 OR e.source=ANY($2)) AND e.action=ANY($3)
 AND ($10 OR e.environment_id::text=ANY($11))
 AND (cardinality($4::text[])=0 OR EXISTS(SELECT 1 FROM fw_threat_entries t JOIN fw_threat_feeds f ON f.id=t.feed_id WHERE f.id::text=ANY($4) AND f.enabled AND f.action='block'
  AND f.confidence>=$5 AND t.network >>= e.src_ip AND (t.expires_at IS NULL OR t.expires_at>$6))
  OR EXISTS(SELECT 1 FROM fw_threat_matches x JOIN fw_threat_feeds f ON f.id=x.feed_id WHERE f.id::text=ANY($4) AND f.enabled AND f.action='block'
  AND f.confidence>=$5 AND x.address=e.src_ip AND x.via<>'' AND x.last_seen>=$1))
 GROUP BY e.src_ip HAVING sum(e.weight)>=$7 AND count(DISTINCT e.source)>=$8 ORDER BY 2 DESC,1 LIMIT 500`,
		now.Add(-time.Duration(spec.WindowMinutes)*time.Minute), nonNil(spec.Sources), spec.Actions, feeds, spec.MinConfidence, now, spec.Threshold, spec.MinSources, ruleID,
		all, nonNil(scope))
	if err != nil {
		return nil, err
	}
	out := []Candidate{}
	var ids []string
	for rows.Next() {
		var c Candidate
		if err := rows.Scan(&c.Address, &c.Events, &c.Sources, &c.envs, &c.Feeds, &c.Responded); err != nil {
			rows.Close()
			return nil, err
		}
		if a, err := netip.ParseAddr(c.Address); err == nil && intrusion.Covers(protected, a) {
			c.Protected, c.Reason = true, "On the Never Ban list, a management network, or WeManageIt's or Core's own address"
		}
		ids = append(ids, c.envs...)
		out = append(out, c)
	}
	rows.Close()
	names := m.envNames(ctx, uniq(ids))
	for i := range out {
		out[i].Servers = []string{}
		for _, e := range out[i].envs {
			if n, ok := names[e]; ok {
				out[i].Servers = append(out[i].Servers, n)
			}
		}
		if out[i].Feeds == nil {
			out[i].Feeds = []string{}
		}
	}
	return out, nil
}

// placesOf are where each engine of a rule bans, named.
func (m *Module) placesOf(ctx context.Context, s ResponseSpec) []EnginePlaces {
	out := []EnginePlaces{}
	names := m.envNames(ctx, s.Servers)
	servers := []string{}
	for _, id := range s.Servers {
		servers = append(servers, firstNonEmpty(names[id], "a removed Server"))
	}
	for _, e := range s.Engines {
		p := EnginePlaces{Engine: e, Places: []string{}}
		switch e {
		case "crowdsec", "fail2ban":
			p.Places = append(p.Places, servers...)
			if e == "crowdsec" && len(s.Connections) > 0 {
				rows, err := m.DB.Query(ctx, `SELECT name FROM crowdsec_lapis WHERE id::text=ANY($1) ORDER BY name`, s.Connections)
				if err == nil {
					for rows.Next() {
						var n string
						if rows.Scan(&n) == nil {
							p.Places = append(p.Places, "Local API "+n)
						}
					}
					rows.Close()
				}
			}
			if e == "fail2ban" {
				for i := range p.Places {
					p.Places[i] += " (jail " + s.Jail + ")"
				}
			}
			if m.banner(e) == nil {
				p.Problem = engineTitle(e) + " is not part of this edition"
			}
		case "cloudflare":
			p.Places, p.Problem = m.zonePlaces(ctx, s.Zones)
		}
		out = append(out, p)
	}
	return out
}

// containerWarning says what a host ban does not cover.
const containerWarning = "CrowdSec's firewall bouncer and Fail2ban usually ban in the host's input chain. Ports Docker publishes are forwarded, not input, so a ban there does not stop traffic to containers unless the bouncer or the jail's action also writes the DOCKER-USER chain. Check your bouncer and jail configuration."

func (m *Module) preview(ctx context.Context, actor platform.User, ruleID string, name string, version int, spec ResponseSpec) (RulePreview, error) {
	s, err := m.Settings(ctx)
	if err != nil {
		return RulePreview{}, err
	}
	feeds := map[string]string{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM fw_threat_feeds`); err == nil {
		for rows.Next() {
			var id, n string
			if rows.Scan(&id, &n) == nil {
				feeds[id] = n
			}
		}
		rows.Close()
	}
	p := RulePreview{Text: describeSpec(spec, feeds), Warnings: []string{}, NeedsApproval: s.ResponseApproval != "never", On: s.ActiveResponse}
	if p.Candidates, err = m.candidates(ctx, firstNonEmpty(ruleID, "00000000-0000-0000-0000-000000000000"), spec, m.protectedRanges(ctx, s), eventScope(actor, spec)); err != nil {
		return p, err
	}
	p.Places = m.placesOf(ctx, spec)
	p.Warnings = append(p.Warnings, spoofWarnings(spec)...)
	if msg := m.feedProblem(ctx, spec); msg != "" {
		p.Warnings = append(p.Warnings, msg+".")
	}
	if slices.Contains(spec.Engines, "crowdsec") || slices.Contains(spec.Engines, "fail2ban") {
		p.Warnings = append(p.Warnings, containerWarning)
	}
	if slices.Contains(spec.Engines, "fail2ban") {
		p.Warnings = append(p.Warnings, "Fail2ban bans for the jail's own ban time; WeManageIt lifts the ban when the rule's duration ends.")
	}
	if spec.Threshold < 3 && len(spec.Feeds) == 0 {
		p.Warnings = append(p.Warnings, "A threshold this low bans after very few refusals; mistyped passwords and broken clients get banned too.")
	}
	if !s.ActiveResponse {
		p.Warnings = append(p.Warnings, "Active Response is off in the firewall settings: an enforced rule bans nothing until it is turned on.")
	}
	if ruleID != "" {
		p.Digest, p.ConfirmName = ruleDigest(ResponseRule{Name: name, Version: version, Spec: spec}), name
	}
	return p, nil
}

func (m *Module) previewUnsaved(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayResponse(ctx, u) {
		platform.Error(w, 403, "Active response needs the Firewall Active Response right")
		return
	}
	var in ResponseRuleInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid rule")
		return
	}
	if err := in.clean(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.checkTargets(ctx, u, in.Spec); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	p, err := m.preview(ctx, u, "", in.Name, 0, in.Spec)
	if err != nil {
		platform.Error(w, 500, "Could not preview the rule")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) previewRule(w http.ResponseWriter, r *http.Request) {
	rule, ok := m.ruleFor(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	p, err := m.preview(r.Context(), platform.CurrentUser(r), rule.ID, rule.Name, rule.Version, rule.Spec)
	if err != nil {
		platform.Error(w, 500, "Could not preview the rule")
		return
	}
	platform.JSON(w, 200, p)
}

// EnforceInput enforces a previewed rule.
type EnforceInput struct {
	Digest      string `json:"digest"`
	ConfirmName string `json:"confirmName"`
}

// enforceRule starts enforcing a previewed rule once its digest and typed
// name match, after a recent sign-in, the Change Calendar and, unless the
// policy says never, Approvals. Whoever enforces it owns its bans.
func (m *Module) enforceRule(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	rule, ok := m.ruleFor(w, r, id)
	if !ok {
		return
	}
	var in EnforceInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request")
		return
	}
	deny := func(code int, msg string) {
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.response.rule.enforce", id, "denied", map[string]any{"name": rule.Name, "reason": msg}))
		platform.Error(w, code, msg)
	}
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall settings")
		return
	}
	switch {
	case rule.Archived:
		platform.Error(w, 409, "The rule is archived")
		return
	case rule.Mode == "enforce" || rule.Mode == "approval":
		platform.Error(w, 409, "The rule already enforces or waits for approval")
		return
	case !s.ActiveResponse:
		deny(409, "Active Response is off in the firewall settings")
		return
	case in.Digest == "" || in.Digest != ruleDigest(rule):
		platform.Error(w, 409, "The rule changed since the preview; preview it again")
		return
	case strings.TrimSpace(in.ConfirmName) != rule.Name:
		platform.Error(w, 400, "Type the rule's name to confirm")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "firewall.response.enforce", "Enforce active response rule "+rule.Name, rule.Spec.Servers); err != nil {
			deny(409, err.Error())
			return
		}
	}
	mode := "enforce"
	if s.ResponseApproval != "never" {
		mode = "approval"
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not enforce the rule")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE fw_active_response_rules SET mode=$2,owner_id=$3,owner_name=$4,digest=$5,message='',updated_by=$4,updated_at=$6
 WHERE id::text=$1 AND version=$7 AND mode IN ('dry_run','paused') AND archived_at IS NULL`, id, mode, u.ID, u.Username, in.Digest, m.now().UTC(), rule.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The rule changed since the preview; preview it again")
		return
	}
	details := map[string]any{"name": rule.Name, "version": rule.Version, "rule": describeSpec(rule.Spec, nil), "approval": mode == "approval"}
	if mode == "approval" {
		if m.OpenApproval == nil {
			platform.Error(w, 409, "Enforcing needs approval, and Approvals are not available in this edition")
			return
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ResponseApprovalKind, RunID: id, Key: "enforce", SourceID: id, SourceName: "Firewall Active Response",
			Title:       "Enforce active response rule " + rule.Name,
			Description: fmt.Sprintf("%s asks to enforce %s: %s.", u.Username, rule.Name, describeSpec(rule.Spec, nil)),
			RequireAuth: true, DisallowSelf: !s.ResponseSelfApproval, Groups: s.ResponseApprovalGroups, Roles: []string{"admin", "operator"}, Timeout: 24 * time.Hour, StartedBy: u})
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE fw_active_response_rules SET approval_id=$2 WHERE id::text=$1`, id, a.ID); err != nil {
			platform.Error(w, 500, "Could not enforce the rule")
			return
		}
		details["approvalId"] = a.ID
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "firewall.response.rule.enforce", id, "success", details)); err != nil {
		platform.Error(w, 500, "Could not enforce the rule")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall/response"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not enforce the rule")
		return
	}
	list, _ := m.rules(ctx, platform.User{Role: "admin"}, id)
	if len(list) == 1 {
		platform.JSON(w, 202, list[0])
		return
	}
	w.WriteHeader(202)
}

// ResponseApprovalPermit: only someone who may manage the rule answers.
func (m *Module) ResponseApprovalPermit(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	list, err := m.rules(ctx, platform.User{Role: "admin"}, a.RunID)
	if err != nil || len(list) != 1 {
		return false, "The rule is not found"
	}
	if !m.mayResponse(ctx, u) || m.checkAccess(ctx, u, list[0].Spec) != nil {
		return false, "Answering needs the Firewall Active Response right and execute access to the rule's Servers"
	}
	return true, ""
}

// ResponseApprovalResolved enforces an approved rule, or returns a rejected
// one to Dry Run.
func (m *Module) ResponseApprovalResolved(ctx context.Context, a approvals.Approval) {
	mode, msg := "enforce", ""
	if a.State != "approved" {
		mode, msg = "dry_run", a.Failure()
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_active_response_rules SET mode=$2,message=$3,approval_id='' WHERE id::text=$1 AND mode='approval'`, a.RunID, mode, clip(msg, 300))
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, Action: "firewall.response.rule." + map[bool]string{true: "approved", false: "rejected"}[mode == "enforce"],
		Resource: a.RunID, Outcome: "success", Details: map[string]any{"approval": a.ID, "state": a.State}})
	_ = live.Publish(ctx, m.DB, "/firewall/response")
}

// UndoInput confirms undoing a response by naming its address.
type UndoInput struct {
	Confirm string `json:"confirm"`
}

// undoResponse lifts a ban a rule made, through each engine's own path as
// the person undoing it.
func (m *Module) undoResponse(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayResponse(ctx, u) {
		platform.Error(w, 403, "Active response needs the Firewall Active Response right")
		return
	}
	var in UndoInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request")
		return
	}
	x, rule, err := m.loadResponse(ctx, u, id)
	if err != nil {
		platform.Error(w, 404, "There is no such response")
		return
	}
	if x.State != "active" && x.State != "partial" {
		platform.Error(w, 409, "Only a ban in force can be undone")
		return
	}
	if strings.TrimSpace(in.Confirm) != x.Address {
		platform.Error(w, 400, "Confirm by typing the address")
		return
	}
	if err := m.checkAccess(ctx, u, rule.Spec); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	steps := m.lift(ctx, u, x, rule.Spec, "undone")
	m.finishResponse(ctx, x, steps, "undone", u.Username)
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.response.undo", x.Address, "success", map[string]any{"response": id, "rule": rule.Name, "steps": steps}))
	x.State, x.Steps, x.FinishedBy = "undone", steps, u.Username
	platform.JSON(w, 200, x)
}

func (m *Module) loadResponse(ctx context.Context, u platform.User, id string) (Response, ResponseRule, error) {
	list, err := m.responses(ctx, u, "", "", 1000)
	if err != nil {
		return Response{}, ResponseRule{}, err
	}
	for _, x := range list {
		if x.ID == id {
			rules, err := m.rules(ctx, platform.User{Role: "admin"}, x.RuleID)
			if err != nil || len(rules) != 1 {
				return x, ResponseRule{}, errors.New("rule gone")
			}
			return x, rules[0], nil
		}
	}
	return Response{}, ResponseRule{}, errors.New("not found")
}

// lift undoes a response's bans: CrowdSec decisions are removed, Fail2ban
// bans lifted and Cloudflare rules WeManageIt made removed. why is undone
// or expired; an expired CrowdSec decision has ended by itself.
func (m *Module) lift(ctx context.Context, u platform.User, x Response, spec ResponseSpec, why string) []ResponseStep {
	out := make([]ResponseStep, 0, len(x.Steps))
	for _, st := range x.Steps {
		if st.State == "failed" || st.State == "removed" {
			out = append(out, st)
			continue
		}
		switch st.Engine {
		case "crowdsec":
			if why == "expired" {
				st.State, st.Message = "removed", "The decision ended with its duration"
				break
			}
			fallthrough
		case "fail2ban":
			b := m.banner(st.Engine)
			if b == nil {
				st.State, st.Message = "failed", engineTitle(st.Engine)+" is not part of this edition"
				break
			}
			o := BanOrder{Address: x.Address, Servers: spec.Servers, Jail: spec.Jail}
			if st.Engine == "crowdsec" {
				o.Connections = spec.Connections
			}
			rc, err := b.Unban(ctx, u, o)
			switch {
			case err != nil && why == "expired":
				st.State, st.Message = "failed", "Could not lift it ("+clip(err.Error(), 200)+"); it ends with the jail's own ban time"
			case err != nil:
				st.State, st.Message = "failed", clip(err.Error(), 300)
			default:
				st.State, st.Request, st.Message = "removed", rc.Request, "Lifted ("+rc.State+")"
			}
		case "cloudflare":
			if err := m.removeCloudflareRule(ctx, st.RuleID, u.Username, why); err != nil {
				st.State, st.Message = "failed", clip(err.Error(), 300)
			} else {
				st.State, st.Message = "removed", ""
			}
		}
		out = append(out, st)
	}
	return out
}

func (m *Module) finishResponse(ctx context.Context, x Response, steps []ResponseStep, state, by string) {
	raw, _ := json.Marshal(steps)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_active_responses SET state=$2,steps=$3,finished_at=$4,finished_by=$5 WHERE id::text=$1`, x.ID, state, raw, m.now().UTC(), by)
	_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall/response")
}

// ownerOf is the person who enforced a rule, if they still may.
func (m *Module) ownerOf(ctx context.Context, r ResponseRule) (platform.User, string) {
	if m.ActiveUser == nil {
		return platform.User{}, "WeManageIt cannot check who enforced the rule"
	}
	u, ok := m.ActiveUser(ctx, r.ownerID)
	if !ok {
		return u, "The person who enforced the rule is no longer active"
	}
	if !m.mayResponse(ctx, u) {
		return u, "The person who enforced the rule no longer has the Firewall Active Response right"
	}
	if err := m.checkAccess(ctx, u, r.Spec); err != nil {
		return u, "The person who enforced the rule: " + err.Error()
	}
	return u, ""
}

// runResponses evaluates every rule in Dry Run or enforcing: dry runs
// record whom they would ban; enforcing rules ban, when Active Response is
// on, and lift bans whose duration ended.
func (m *Module) runResponses(ctx context.Context, force bool) {
	if !force && m.now().Sub(m.responseAt) < responseEvery {
		return
	}
	m.responseAt = m.now()
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	m.expireResponses(ctx)
	m.refreshSteps(ctx)
	rows, err := m.DB.Query(ctx, `SELECT `+ruleColumns+` FROM fw_active_response_rules WHERE archived_at IS NULL AND mode IN ('dry_run','enforce') ORDER BY name`)
	if err != nil {
		return
	}
	var list []ResponseRule
	for rows.Next() {
		if r, err := scanRule(rows); err == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	protected := m.protectedRanges(ctx, s)
	for _, r := range list {
		if ctx.Err() != nil {
			return
		}
		if r.Mode == "enforce" && !s.ActiveResponse {
			continue
		}
		m.runRule(ctx, r, protected)
	}
}

func (m *Module) runRule(ctx context.Context, r ResponseRule, protected []netip.Prefix) {
	now := m.now().UTC()
	note := func(msg string) {
		_, _ = m.DB.Exec(ctx, `UPDATE fw_active_response_rules SET last_run_at=$2,message=$3 WHERE id::text=$1`, r.ID, now, clip(msg, 300))
	}
	enforce := r.Mode == "enforce"
	var owner platform.User
	if enforce {
		var why string
		if owner, why = m.ownerOf(ctx, r); why != "" {
			_, _ = m.DB.Exec(ctx, `UPDATE fw_active_response_rules SET mode='paused',message=$2,last_run_at=$3 WHERE id::text=$1 AND mode='enforce'`, r.ID, why, now)
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "WeManageIt", Action: "firewall.response.rule.pause", Resource: r.ID, Outcome: "success", Details: map[string]any{"name": r.Name, "reason": why}})
			m.raiseResponse(ctx, r, "Active response rule "+r.Name+" paused", why)
			_ = live.Publish(ctx, m.DB, "/firewall/response")
			return
		}
	}
	actor := m.ruleActor(ctx, r, owner)
	list, err := m.candidates(ctx, r.ID, r.Spec, protected, eventScope(actor, r.Spec))
	if err != nil {
		note("Could not read the events: " + clip(err.Error(), 200))
		return
	}
	made, msg := 0, ""
	if problem := m.feedProblem(ctx, r.Spec); problem != "" {
		// A rule never outlives its feeds silently.
		msg = problem
		if enforce {
			m.raiseResponse(ctx, r, "Active response rule "+r.Name+" lost a feed", problem)
		}
	}
	var used int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_active_responses WHERE rule_id::text=$1 AND created_at>=$2 AND state IN ('active','partial','failed','held')`, r.ID, now.Add(-time.Hour)).Scan(&used)
	for _, c := range list {
		if c.Responded {
			continue
		}
		state := "dry_run"
		if c.Protected {
			state = "protected"
		} else if enforce {
			if used >= r.Spec.MaxPerHour {
				msg = fmt.Sprintf("Reached its cap of %d bans an hour; the rest wait", r.Spec.MaxPerHour)
				m.raiseResponse(ctx, r, "Active response rule "+r.Name+" reached its cap", msg)
				break
			}
			state = "active"
		}
		m.respond(ctx, r, owner, c, state)
		made++
		if state == "active" {
			used++
		}
	}
	if msg == "" && made > 0 {
		msg = "Acted on " + addressCount(made)
		if !enforce {
			msg = "Would have banned " + addressCount(made)
		}
	}
	if msg != "" || r.LastRunAt == nil || now.Sub(*r.LastRunAt) > 5*time.Minute {
		note(msg)
	}
	if made > 0 {
		_ = live.Publish(ctx, m.DB, "/firewall/response")
	}
}

// respond records a response, and with state active bans through each
// engine as the rule's owner.
func (m *Module) respond(ctx context.Context, r ResponseRule, owner platform.User, c Candidate, state string) {
	now := m.now().UTC()
	x := Response{ID: platform.ID(), Address: c.Address, State: state, Steps: []ResponseStep{}}
	expires := now.Add(time.Duration(r.Spec.DurationMinutes) * time.Minute)
	if state == "active" && m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, owner, "firewall.response.ban", "Active response "+r.Name+" bans "+c.Address, r.Spec.Servers); err != nil {
			x.State, x.Message = "held", clip(err.Error(), 300)
		}
	}
	if x.State == "active" {
		reason := "WeManageIt active response: " + r.Name
		failed := 0
		for _, e := range r.Spec.Engines {
			var steps []ResponseStep
			switch e {
			case "crowdsec", "fail2ban":
				st := ResponseStep{Engine: e, Where: clip(strings.Join(m.placesOf(ctx, ResponseSpec{Engines: []string{e}, Servers: r.Spec.Servers, Connections: r.Spec.Connections, Jail: r.Spec.Jail})[0].Places, ", "), 300)}
				b := m.banner(e)
				if b == nil {
					st.State, st.Message = "failed", engineTitle(e)+" is not part of this edition"
				} else if rc, err := b.Ban(ctx, owner, BanOrder{Address: c.Address, Servers: r.Spec.Servers, Connections: r.Spec.Connections, Jail: r.Spec.Jail,
					Duration: time.Duration(r.Spec.DurationMinutes) * time.Minute, Reason: reason}); err != nil {
					st.State, st.Message = "failed", clip(err.Error(), 300)
				} else {
					st.Request, st.State = rc.Request, stepState(rc.State)
				}
				steps = []ResponseStep{st}
			case "cloudflare":
				steps = m.cloudflareBan(ctx, owner, r, c.Address, expires)
			}
			for _, st := range steps {
				if st.State == "failed" {
					failed++
				}
			}
			x.Steps = append(x.Steps, steps...)
		}
		switch {
		case failed == len(x.Steps):
			x.State = "failed"
		case failed > 0:
			x.State = "partial"
		}
		if failed > 0 {
			m.raiseResponse(ctx, r, "Active response rule "+r.Name+" could not ban everywhere", fmt.Sprintf("%d of %d bans of %s failed", failed, len(x.Steps), c.Address))
		}
	}
	steps, _ := json.Marshal(x.Steps)
	// A response is shown to who may read the rule's Servers and the
	// Servers whose events made it, as matches are.
	envs := sortedUniq(append(slices.Clone(r.Spec.Servers), c.envs...))
	if _, err := m.DB.Exec(ctx, `INSERT INTO fw_active_responses(id,rule_id,rule_name,address,state,events,sources,feeds,environment_ids,steps,message,created_at,expires_at)
 VALUES($1::uuid,$2::uuid,$3,$4::inet,$5,$6,$7,$8,$9::uuid[],$10,$11,$12,$13)`, x.ID, r.ID, r.Name, c.Address, x.State, c.Events, c.Sources, c.Feeds, envs, steps, x.Message, now, expires); err != nil {
		slog.WarnContext(ctx, "Firewall: recording an active response failed", "rule", r.ID, "error", err)
		return
	}
	if x.State != "dry_run" {
		actor, actorID := owner.Username, owner.ID
		if actor == "" {
			actor = "WeManageIt"
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, ActorID: actorID, Action: "firewall.response." + x.State, Resource: c.Address, Outcome: "success", Category: "execution",
			Details: map[string]any{"response": x.ID, "rule": r.Name, "events": c.Events, "sources": c.Sources, "feeds": c.Feeds, "steps": x.Steps, "message": x.Message}})
	}
}

func stepState(requestState string) string {
	switch requestState {
	case "approval":
		return "approval"
	case "done":
		return "done"
	case "failed", "rejected":
		return "failed"
	}
	return "requested"
}

// refreshSteps follows the CrowdSec and Fail2ban requests of recent
// responses to their outcome.
func (m *Module) refreshSteps(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,steps FROM fw_active_responses WHERE state IN ('active','partial') AND created_at>=$1
 AND steps::text ~ '"state":"(requested|approval)"' LIMIT 200`, m.now().Add(-24*time.Hour))
	if err != nil {
		return
	}
	type row struct {
		id    string
		steps []ResponseStep
	}
	var list []row
	for rows.Next() {
		var x row
		var raw []byte
		if rows.Scan(&x.id, &raw) == nil && json.Unmarshal(raw, &x.steps) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		changed, failed := false, 0
		for i := range x.steps {
			st := &x.steps[i]
			if (st.State == "requested" || st.State == "approval") && st.Request != "" {
				if b := m.banner(st.Engine); b != nil {
					if s := b.State(ctx, st.Request); s != "" {
						next := stepState(s)
						if s == "partial" {
							next, st.Message = "done", "Done on some places only"
						}
						if next != st.State {
							st.State, changed = next, true
						}
					}
				}
			}
			if st.State == "failed" {
				failed++
			}
		}
		if !changed {
			continue
		}
		state := "active"
		switch {
		case failed == len(x.steps):
			state = "failed"
		case failed > 0:
			state = "partial"
		}
		raw, _ := json.Marshal(x.steps)
		_, _ = m.DB.Exec(ctx, `UPDATE fw_active_responses SET steps=$2,state=$3 WHERE id::text=$1 AND state IN ('active','partial')`, x.id, raw, state)
		_ = live.Publish(ctx, m.DB, "/firewall/response")
	}
}

// expireResponses lifts bans whose duration ended: Fail2ban bans and
// Cloudflare rules (CrowdSec decisions end by themselves), as the rule's
// owner, or WeManageIt when the owner is gone (lifting only allows more).
func (m *Module) expireResponses(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_active_responses WHERE state IN ('active','partial') AND expires_at<=$1 ORDER BY expires_at LIMIT 100`, m.now())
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
	admin := platform.User{Role: "admin"}
	for _, id := range ids {
		x, rule, err := m.loadResponse(ctx, admin, id)
		if err != nil {
			continue
		}
		owner, why := m.ownerOf(ctx, rule)
		if why != "" {
			owner = platform.User{ID: "", Username: "WeManageIt", Role: "admin"}
		}
		steps := m.lift(ctx, owner, x, rule.Spec, "expired")
		m.finishResponse(ctx, x, steps, "expired", "WeManageIt")
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "WeManageIt", Action: "firewall.response.expire", Resource: x.Address, Outcome: "success", Category: "execution",
			Details: map[string]any{"response": x.ID, "rule": rule.Name, "steps": steps}})
	}
}

func (m *Module) raiseResponse(ctx context.Context, r ResponseRule, title, msg string) {
	if m.Raise == nil {
		return
	}
	_ = m.Raise(ctx, alerts.Event{Key: "firewall-response:" + r.ID, Type: alerts.FirewallResponse, Level: "warning", ResourceKind: "firewall", ResourceID: r.ID, ResourceName: r.Name,
		Title: title, Message: msg, Details: map[string]string{"rule": r.Name}})
}

// pruneResponses truncates the addresses of finished responses after the
// full-address period and removes responses older than the event period.
func (m *Module) pruneResponses(ctx context.Context, s Settings) error {
	now := m.now().UTC()
	if _, err := m.DB.Exec(ctx, `UPDATE fw_active_responses SET address=network(set_masklen(address,CASE WHEN family(address)=4 THEN 24 ELSE 48 END))::inet,ip_truncated=true
 WHERE NOT ip_truncated AND state NOT IN ('active','partial') AND created_at < $1`, now.AddDate(0, 0, -s.FullIPDays)); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `DELETE FROM fw_active_responses WHERE created_at < $1 AND state NOT IN ('active','partial')`, now.AddDate(0, 0, -s.EventDays))
	return err
}

// coreAddresses are the addresses of the machine Core runs on.
func coreAddresses() []netip.Prefix {
	var out []netip.Prefix
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok && !ip.Unmap().IsLoopback() && !ip.Unmap().IsLinkLocalUnicast() {
				out = append(out, netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()))
			}
		}
	}
	return out
}

// addressCount reads as 1 address or n addresses.
func addressCount(n int) string {
	if n == 1 {
		return "1 address"
	}
	return fmt.Sprintf("%d addresses", n)
}
