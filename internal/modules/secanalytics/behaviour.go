package secanalytics

// Behaviour detectors (SA1b): the statistical and behavioural detectors of
// internal/behave, run every hour over what Core already stores (flows,
// DNS records from the IDS add-ons and WeManageIt's own sign-ins), with
// per-host baselines learned from the days before. Findings are leads:
// they raise alerts by the setting's severity and never ban, block or
// change anything.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/behave"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

const behaviourSchema = `
CREATE TABLE sec_behaviour_findings(
 id uuid PRIMARY KEY, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 key text NOT NULL, detector text NOT NULL, severity text NOT NULL, title text NOT NULL, summary text NOT NULL,
 subject text NOT NULL DEFAULT '', peer text NOT NULL DEFAULT '', finding jsonb NOT NULL,
 first_at timestamptz NOT NULL, last_at timestamptz NOT NULL, detected_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
 seen integer NOT NULL DEFAULT 1, open boolean NOT NULL DEFAULT true, false_positive boolean NOT NULL DEFAULT false,
 note text NOT NULL DEFAULT '', closed_by text NOT NULL DEFAULT '', ip_truncated boolean NOT NULL DEFAULT false);
CREATE UNIQUE INDEX sec_behaviour_findings_key ON sec_behaviour_findings(key);
CREATE INDEX sec_behaviour_findings_updated ON sec_behaviour_findings(updated_at DESC);
CREATE INDEX sec_behaviour_findings_env ON sec_behaviour_findings(environment_id, updated_at DESC);
INSERT INTO module_migrations VALUES('secanalytics',6);`

// Bounds on what one pass reads from each table.
const (
	behaviourMaxRows  = 200000
	behaviourSettings = "secbehaviour"
	// wmiHost names WeManageIt itself as the host of its own sign-ins.
	wmiHost = "WeManageIt"
)

// DetectorSetting turns a detector on, for every Server or for the
// Servers in Groups (environment groups).
type DetectorSetting struct {
	On     bool     `json:"on"`
	Groups []string `json:"groups"`
}

// BehaviourSettings are the behaviour detectors' settings.
type BehaviourSettings struct {
	Enabled bool `json:"enabled"`
	// WindowHours is how far back each hourly pass looks (1–168).
	WindowHours int `json:"windowHours"`
	// BaselineDays is how many days before the window baselines learn
	// from (7–90); detectors that need one wait for half of it.
	BaselineDays int `json:"baselineDays"`
	// AlertSeverity is the lowest severity that raises an alert: low,
	// medium, high or none.
	AlertSeverity   string                     `json:"alertSeverity"`
	Detectors       map[string]DetectorSetting `json:"detectors"`
	ExcludeNetworks []string                   `json:"excludeNetworks"`
	ExcludeDomains  []string                   `json:"excludeDomains"`
	ExcludeServers  []string                   `json:"excludeServers"`
	ExcludeUsers    []string                   `json:"excludeUsers"`
	Version         int                        `json:"version"`
}

func defaultBehaviour() BehaviourSettings {
	s := BehaviourSettings{Enabled: true, WindowHours: 24, BaselineDays: 14, AlertSeverity: "medium", Detectors: map[string]DetectorSetting{},
		ExcludeNetworks: []string{}, ExcludeDomains: []string{}, ExcludeServers: []string{}, ExcludeUsers: []string{}}
	for _, d := range behave.Detectors {
		s.Detectors[d.Name] = DetectorSetting{On: !d.OptIn, Groups: []string{}}
	}
	return s
}

func (s *BehaviourSettings) normalize() {
	d := defaultBehaviour()
	if s.Detectors == nil {
		s.Detectors = map[string]DetectorSetting{}
	}
	for k, v := range d.Detectors {
		if _, ok := s.Detectors[k]; !ok {
			s.Detectors[k] = v
		}
	}
	for k, v := range s.Detectors {
		if v.Groups == nil {
			v.Groups = []string{}
			s.Detectors[k] = v
		}
	}
	for _, l := range []*[]string{&s.ExcludeNetworks, &s.ExcludeDomains, &s.ExcludeServers, &s.ExcludeUsers} {
		if *l == nil {
			*l = []string{}
		}
	}
}

func (s BehaviourSettings) validate() error {
	switch {
	case s.WindowHours < 1 || s.WindowHours > 168:
		return errors.New("Look back 1 to 168 hours")
	case s.BaselineDays < 7 || s.BaselineDays > 90:
		return errors.New("Learn baselines over 7 to 90 days")
	case !slices.Contains([]string{"low", "medium", "high", "none"}, s.AlertSeverity):
		return errors.New("Alert from low, medium or high findings, or none")
	}
	for k, v := range s.Detectors {
		if _, ok := behave.Lookup(k); !ok {
			return fmt.Errorf("There is no detector %q", behave.Clean(k, 40))
		}
		if len(v.Groups) > 100 || slices.ContainsFunc(v.Groups, func(g string) bool { return !uuidish(g) }) {
			return errors.New("Choose groups from the list")
		}
	}
	if _, err := behave.ParseNetworks(s.ExcludeNetworks); err != nil {
		return err
	}
	for _, d := range s.ExcludeDomains {
		if len(d) > 253 || strings.ContainsAny(d, " /\\\t\r\n") || d == "" {
			return fmt.Errorf("%q is not a domain", behave.Clean(d, 60))
		}
	}
	if len(s.ExcludeNetworks)+len(s.ExcludeDomains)+len(s.ExcludeServers)+len(s.ExcludeUsers) > 1000 {
		return errors.New("Exclude at most 1,000 values")
	}
	if slices.ContainsFunc(s.ExcludeServers, func(g string) bool { return !uuidish(g) }) {
		return errors.New("Choose Servers from the list")
	}
	for _, u := range s.ExcludeUsers {
		if u == "" || len(u) > 128 || strings.ContainsAny(u, "\r\n\t") {
			return errors.New("Usernames are one line of up to 128 characters")
		}
	}
	return nil
}

// uuidish reports whether s is a UUID in its usual form.
func uuidish(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return true
}

func readBehaviour(ctx context.Context, q querier) (BehaviourSettings, error) {
	s := defaultBehaviour()
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, behaviourSettings).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil {
		s = defaultBehaviour()
	}
	s.normalize()
	return s, nil
}

// BehaviourStatus is the last pass's state, kept in memory on the leader.
type BehaviourStatus struct {
	At        time.Time       `json:"at"`
	Duration  float64         `json:"durationSeconds"`
	Error     string          `json:"error,omitempty"`
	Detectors []behave.Status `json:"detectors"`
	Baseline  int             `json:"baselineDays"`
	Truncated bool            `json:"truncated"`
}

type behaviourState struct {
	last    BehaviourStatus
	nextRun time.Time
}

// behaviourDue runs a pass once an hour.
func (m *Module) behaviourDue(ctx context.Context) {
	m.mu.Lock()
	due := !m.now().Before(m.behaviour.nextRun)
	if due {
		m.behaviour.nextRun = m.now().Add(time.Hour)
	}
	m.mu.Unlock()
	if !due {
		return
	}
	c, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := m.BehaviourOnce(c); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "Behaviour detectors: a pass failed", "error", err)
	}
}

// groupMembers lists each environment group's Servers; an edition without
// groups has none.
func (m *Module) groupMembers(ctx context.Context) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	rows, err := m.DB.Query(ctx, `SELECT g.id::text,e.id::text FROM fleet_groups g JOIN environments e
 ON (e.id=ANY(g.environment_ids) OR (cardinality(g.match_tags)>0 AND ((g.match_mode='any' AND e.tags && g.match_tags) OR (g.match_mode='all' AND e.tags @> g.match_tags))))
 WHERE g.kind='environment'`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var g, e string
		if rows.Scan(&g, &e) == nil {
			if out[g] == nil {
				out[g] = map[string]bool{}
			}
			out[g][e] = true
		}
	}
	return out
}

// covers reports whether a detector runs for a host: WeManageIt's own
// sign-ins count as every Server's.
func covers(ds DetectorSetting, groups map[string]map[string]bool, host string) bool {
	if !ds.On {
		return false
	}
	if len(ds.Groups) == 0 || host == wmiHost || host == "" {
		return true
	}
	for _, g := range ds.Groups {
		if groups[g][host] {
			return true
		}
	}
	return false
}

// BehaviourOnce reads the window and the baseline, runs the detectors and
// records their findings.
func (m *Module) BehaviourOnce(ctx context.Context) error {
	s, err := readBehaviour(ctx, m.DB)
	if err != nil || !s.Enabled {
		return err
	}
	start := m.now()
	to := start
	from := to.Add(-time.Duration(s.WindowHours) * time.Hour)
	in, err := m.behaviourInput(ctx, from, to)
	if err != nil {
		return m.behaviourFailed(start, err)
	}
	base, err := m.behaviourBaseline(ctx, from, s.BaselineDays)
	if err != nil {
		return m.behaviourFailed(start, err)
	}
	groups := m.groupMembers(ctx)
	cfg := behave.Config{On: map[string]bool{}, BaselineDays: s.BaselineDays}
	for name, ds := range s.Detectors {
		cfg.On[name] = ds.On
	}
	cfg.Exclude.Networks, _ = behave.ParseNetworks(s.ExcludeNetworks)
	cfg.Exclude.Domains, cfg.Exclude.Hosts, cfg.Exclude.Users = s.ExcludeDomains, s.ExcludeServers, s.ExcludeUsers
	res := behave.Run(in, base, cfg, from, to)
	inserted := 0
	for _, f := range res.Findings {
		if !covers(s.Detectors[f.Detector], groups, f.Host) {
			continue
		}
		isNew, err := m.recordFinding(ctx, f)
		if err != nil {
			return m.behaviourFailed(start, err)
		}
		if isNew {
			inserted++
			if m.Raise != nil && s.AlertSeverity != "none" && sevAtLeast(f.Severity, s.AlertSeverity) {
				m.raiseBehaviour(ctx, f)
			}
		}
	}
	m.mu.Lock()
	m.behaviour.last = BehaviourStatus{At: start, Duration: m.now().Sub(start).Seconds(), Detectors: res.Detectors, Baseline: base.Days, Truncated: res.Truncated}
	m.mu.Unlock()
	return nil
}

func (m *Module) behaviourFailed(start time.Time, err error) error {
	m.mu.Lock()
	m.behaviour.last = BehaviourStatus{At: start, Error: "The pass could not read its data", Detectors: []behave.Status{}}
	m.mu.Unlock()
	return err
}

func sevAtLeast(sev, min string) bool {
	rank := map[string]int{"low": 1, "medium": 2, "high": 3}
	return rank[sev] >= rank[min]
}

// behaviourInput reads the window: flows, DNS records and WeManageIt's own
// sign-ins, each bounded. Addresses already cut to their network are left
// out: a finding about a network says nothing.
func (m *Module) behaviourInput(ctx context.Context, from, to time.Time) (behave.Input, error) {
	var in behave.Input
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,at,direction,proto,host(remote),port,process,bytes_in,bytes_out,connections
 FROM sec_flows WHERE at >= $1 AND at < $2 AND direction IN ('out','in') AND NOT ip_truncated ORDER BY at LIMIT $3`, from, to, behaviourMaxRows)
	if err != nil {
		return in, err
	}
	for rows.Next() {
		var env, dir, proto, remote, process string
		var at time.Time
		var port, conns int
		var bin, bout int64
		if err := rows.Scan(&env, &at, &dir, &proto, &remote, &port, &process, &bin, &bout, &conns); err != nil {
			rows.Close()
			return in, err
		}
		f := behave.Flow{At: at, Host: env, Proto: proto, Port: port, Process: process, Conns: conns}
		if dir == "out" {
			f.Src, f.Dst, f.BytesOut, f.BytesIn = env, remote, bout, bin
		} else {
			f.Src, f.Dst, f.BytesOut, f.BytesIn = remote, env, bin, bout
		}
		in.Flows = append(in.Flows, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return in, err
	}
	rows, err = m.DB.Query(ctx, `SELECT environment_id::text,at,COALESCE(host(client),''),name,rcode FROM sec_ids_records
 WHERE kind='dns' AND at >= $1 AND at < $2 AND NOT ip_truncated ORDER BY at LIMIT $3`, from, to, behaviourMaxRows)
	if err != nil {
		return in, err
	}
	for rows.Next() {
		var d behave.DNS
		if err := rows.Scan(&d.Host, &d.At, &d.Client, &d.Name, &d.RCode); err != nil {
			rows.Close()
			return in, err
		}
		// Filters answer blocked names with REFUSED or a null address;
		// IDS records carry REFUSED.
		d.Blocked = strings.EqualFold(d.RCode, "REFUSED")
		in.DNS = append(in.DNS, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return in, err
	}
	rows, err = m.DB.Query(ctx, `SELECT created_at,COALESCE(actor,''),COALESCE(address,''),COALESCE(outcome,'') FROM audit
 WHERE action='auth.login' AND created_at >= $1 AND created_at < $2 ORDER BY created_at LIMIT $3`, from, to, behaviourMaxRows)
	if err != nil {
		return in, err
	}
	defer rows.Close()
	for rows.Next() {
		var a behave.Auth
		var outcome string
		if err := rows.Scan(&a.At, &a.User, &a.Source, &outcome); err != nil {
			return in, err
		}
		if _, err := netip.ParseAddr(a.Source); err != nil {
			continue
		}
		a.Host, a.OK = wmiHost, strings.HasPrefix(outcome, "success")
		if !a.OK {
			// Failed sign-ins do not name the account.
			a.User = ""
		}
		in.Auth = append(in.Auth, a)
	}
	return in, rows.Err()
}

// behaviourBaseline learns from the baseline days before the window:
// daily outbound bytes per Server, destinations and processes per Server,
// and the addresses each account signed in from.
func (m *Module) behaviourBaseline(ctx context.Context, before time.Time, days int) (behave.Baseline, error) {
	b := behave.Baseline{OutBytes: map[string][]int64{}, AuthSources: map[string]map[string]bool{}, Destinations: map[string]bool{}, Processes: map[string]bool{}}
	since := before.Add(-time.Duration(days) * 24 * time.Hour)
	if err := m.DB.QueryRow(ctx, `SELECT count(DISTINCT date_trunc('day',at)) FROM sec_flows_hourly WHERE at >= $1 AND at < $2`, since, before).Scan(&b.Days); err != nil {
		return b, err
	}
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,date_trunc('day',at) d,sum(bytes_out) FROM sec_flows_hourly
 WHERE at >= $1 AND at < $2 AND direction='out' GROUP BY 1,2 ORDER BY 1,2 LIMIT $3`, since, before, behaviourMaxRows)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var env string
		var d time.Time
		var n int64
		if err := rows.Scan(&env, &d, &n); err != nil {
			rows.Close()
			return b, err
		}
		b.OutBytes[env] = append(b.OutBytes[env], n)
	}
	rows.Close()
	for env, xs := range b.OutBytes {
		for len(xs) < b.Days {
			xs = append(xs, 0)
		}
		b.OutBytes[env] = xs
	}
	rows, err = m.DB.Query(ctx, `SELECT DISTINCT environment_id::text,host(remote),process FROM sec_flows_hourly
 WHERE at >= $1 AND at < $2 AND direction='out' AND NOT ip_truncated LIMIT $3`, since, before, behave.DefaultLimits.MaxKeys)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var env, remote, process string
		if err := rows.Scan(&env, &remote, &process); err != nil {
			rows.Close()
			return b, err
		}
		b.Destinations[env+"|"+remote] = true
		if process != "" {
			b.Processes[env+"|"+process] = true
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT DISTINCT lower(actor),address FROM audit WHERE action='auth.login' AND outcome LIKE 'success%' AND created_at >= $1 AND created_at < $2
 AND actor IS NOT NULL AND address IS NOT NULL LIMIT $3`, since, before, behave.DefaultLimits.MaxKeys)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var user, addr string
		if err := rows.Scan(&user, &addr); err != nil {
			return b, err
		}
		if b.AuthSources[user] == nil {
			b.AuthSources[user] = map[string]bool{}
		}
		b.AuthSources[user][addr] = true
	}
	return b, rows.Err()
}

// recordFinding keeps a finding, once per key: a finding seen again
// updates the same row, and one marked false positive stays closed.
func (m *Module) recordFinding(ctx context.Context, f behave.Finding) (bool, error) {
	var env *string
	if uuidish(f.Host) {
		env = &f.Host
	}
	var inserted bool
	err := m.DB.QueryRow(ctx, `INSERT INTO sec_behaviour_findings(id,environment_id,key,detector,severity,title,summary,subject,peer,finding,first_at,last_at,detected_at,updated_at)
 VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$13)
 ON CONFLICT(key) DO UPDATE SET severity=EXCLUDED.severity,summary=EXCLUDED.summary,finding=EXCLUDED.finding,last_at=GREATEST(sec_behaviour_findings.last_at,EXCLUDED.last_at),
 updated_at=EXCLUDED.updated_at,seen=sec_behaviour_findings.seen+1,
 open=CASE WHEN sec_behaviour_findings.false_positive THEN false WHEN EXCLUDED.last_at > sec_behaviour_findings.last_at THEN true ELSE sec_behaviour_findings.open END
 RETURNING (xmax = 0)`, platform.ID(), env, f.Key, f.Detector, f.Severity, f.Title, f.Summary, f.Subject, f.Peer, mustJSON(f), f.From, f.To, m.now()).Scan(&inserted)
	return inserted, err
}

func (m *Module) raiseBehaviour(ctx context.Context, f behave.Finding) {
	details := map[string]string{"detector": f.Detector, "technique": f.Technique, "subject": f.Subject}
	if f.Peer != "" {
		details["peer"] = f.Peer
	}
	if f.Capped {
		details["note"] = "Timing or volume alone: medium at most unless other evidence agrees"
	}
	e := alerts.Event{Key: "behaviour:" + f.Key, Type: alerts.SecurityDetection, Level: alertLevel(f.Severity),
		Title: "Behaviour: " + f.Title, Message: behave.Clean(f.Summary+". A lead to check, not a verdict.", 500), Details: details}
	if uuidish(f.Host) {
		e.EnvironmentID, e.ResourceKind, e.ResourceID = f.Host, "environment", f.Host
	}
	if err := m.Raise(ctx, e); err != nil {
		slog.WarnContext(ctx, "Behaviour detectors: an alert could not be raised", "error", err)
	}
}

// behaviourUpkeep cuts addresses in findings past the full-address period
// and removes findings past retention.
func (m *Module) behaviourUpkeep(ctx context.Context, fullIP, keep time.Duration) error {
	now := m.now()
	if _, err := m.DB.Exec(ctx, `DELETE FROM sec_behaviour_findings WHERE updated_at < $1`, now.Add(-keep)); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `UPDATE sec_behaviour_findings SET finding=jsonb_set(finding,'{evidence}','[]'::jsonb),ip_truncated=true,
 subject=CASE WHEN subject ~ '^[0-9]{1,3}(\.[0-9]{1,3}){3}$' THEN host(network(set_masklen(subject::inet,24))) || '/24'
  WHEN subject ~ '^[0-9a-fA-F:]+$' AND subject LIKE '%:%' THEN host(network(set_masklen(subject::inet,48))) || '/48' ELSE subject END,
 peer=CASE WHEN peer ~ '^[0-9]{1,3}(\.[0-9]{1,3}){3}$' THEN host(network(set_masklen(peer::inet,24))) || '/24'
  WHEN peer ~ '^[0-9a-fA-F:]+$' AND peer LIKE '%:%' THEN host(network(set_masklen(peer::inet,48))) || '/48' ELSE peer END
 WHERE NOT ip_truncated AND last_at < $1`, now.Add(-fullIP))
	return err
}

// BehaviourFinding is a stored finding as the API shows it.
type BehaviourFinding struct {
	ID            string         `json:"id"`
	EnvironmentID string         `json:"environmentId,omitempty"`
	Server        string         `json:"server,omitempty"`
	Finding       behave.Finding `json:"finding"`
	DetectedAt    time.Time      `json:"detectedAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
	Seen          int            `json:"seen"`
	Open          bool           `json:"open"`
	FalsePositive bool           `json:"falsePositive"`
	Note          string         `json:"note"`
	ClosedBy      string         `json:"closedBy"`
	Truncated     bool           `json:"ipTruncated"`
}

// DetectorView is a detector's description with its setting and its state
// in the last pass.
type DetectorView struct {
	behave.Detector
	Setting DetectorSetting `json:"setting"`
	State   string          `json:"state"`
	Events  int             `json:"events"`
	// Source says where Core reads it from, or that it runs offline only.
	Source string `json:"source"`
}

// coreSources are where Core reads each kind of evidence.
var coreSources = map[string]string{
	behave.KindFlow:   "Flows collected by the agents (Firewall Management)",
	behave.KindDNS:    "DNS records from the IDS add-ons (Zeek or Suricata)",
	behave.KindAuth:   "WeManageIt's own sign-ins",
	behave.KindTLS:    "Offline only: wmi security hunt over Zeek ssl and x509 logs",
	behave.KindCloud:  "Offline only: wmi security hunt over CloudTrail JSON",
	behave.KindSyslog: "Offline only: wmi security hunt over syslog or journal files",
}

// BehaviourView is the Behaviour tab.
type BehaviourView struct {
	Findings  []BehaviourFinding `json:"findings"`
	Detectors []DetectorView     `json:"detectors"`
	LastRun   *BehaviourStatus   `json:"lastRun"`
	Settings  BehaviourSettings  `json:"settings"`
	Warmup    int                `json:"warmupDays"`
	CanManage bool               `json:"canManage"`
	CanAdmin  bool               `json:"canAdmin"`
}

func (m *Module) registerBehaviour(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/detections/behaviour", m.behaviourOverview)
	mux.HandleFunc("GET /api/detections/behaviour/settings", m.getBehaviourSettings)
	mux.HandleFunc("PUT /api/detections/behaviour/settings", m.saveBehaviourSettings)
	mux.HandleFunc("GET /api/detections/behaviour/{id}", m.getBehaviour)
	mux.HandleFunc("GET /api/detections/behaviour/{id}/export", m.exportBehaviour)
	mux.HandleFunc("POST /api/detections/behaviour/{id}/close", m.closeBehaviour)
	mux.HandleFunc("GET /api/hunt/flow-replay", m.flowReplay)
}

const behaviourColumns = `f.id::text,COALESCE(f.environment_id::text,''),COALESCE(e.name,''),f.finding,f.detected_at,f.updated_at,f.seen,f.open,f.false_positive,f.note,f.closed_by,f.ip_truncated`

func scanBehaviour(row pgx.Row) (BehaviourFinding, error) {
	var b BehaviourFinding
	var raw []byte
	err := row.Scan(&b.ID, &b.EnvironmentID, &b.Server, &raw, &b.DetectedAt, &b.UpdatedAt, &b.Seen, &b.Open, &b.FalsePositive, &b.Note, &b.ClosedBy, &b.Truncated)
	if err == nil {
		err = json.Unmarshal(raw, &b.Finding)
	}
	return b, err
}

func (m *Module) behaviourOverview(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read behaviour findings")
		return
	}
	q := r.URL.Query()
	status, detector, severity := q.Get("status"), q.Get("detector"), q.Get("severity")
	if status == "" {
		status = "open"
	}
	if !slices.Contains([]string{"open", "closed", "false_positive", "all"}, status) || (severity != "" && !slices.Contains([]string{"low", "medium", "high"}, severity)) {
		platform.Error(w, 400, "status is open, closed, false_positive or all; severity low, medium or high")
		return
	}
	if _, ok := behave.Lookup(detector); detector != "" && !ok {
		platform.Error(w, 400, "Unknown detector")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := m.DB.Query(ctx, `SELECT `+behaviourColumns+` FROM sec_behaviour_findings f LEFT JOIN environments e ON e.id=f.environment_id
 WHERE (f.environment_id::text = ANY($1) OR ($2 AND f.environment_id IS NULL))
 AND ($3='all' OR ($3='open' AND f.open) OR ($3='closed' AND NOT f.open AND NOT f.false_positive) OR ($3='false_positive' AND f.false_positive))
 AND ($4='' OR f.detector=$4) AND ($5='' OR f.severity=$5) AND ($6='' OR f.environment_id::text=$6)
 ORDER BY CASE f.severity WHEN 'high' THEN 3 WHEN 'medium' THEN 2 ELSE 1 END DESC, f.updated_at DESC LIMIT $7`,
		sc.Envs, sc.All, status, detector, severity, q.Get("server"), limit)
	if err != nil {
		platform.Error(w, 500, "Could not read behaviour findings")
		return
	}
	defer rows.Close()
	out := BehaviourView{Findings: []BehaviourFinding{}, CanManage: m.canManage(ctx, u), CanAdmin: realAdmin(ctx, u)}
	for rows.Next() {
		b, err := scanBehaviour(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read behaviour findings")
			return
		}
		// The list leaves evidence out; a finding's own page has it.
		b.Finding.Evidence = nil
		out.Findings = append(out.Findings, b)
	}
	s, err := readBehaviour(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the behaviour settings")
		return
	}
	out.Settings, out.Warmup = s, behave.WarmupDays(s.BaselineDays)
	if !out.CanAdmin {
		out.Settings.ExcludeNetworks, out.Settings.ExcludeUsers = []string{}, []string{}
	}
	m.mu.Lock()
	last := m.behaviour.last
	m.mu.Unlock()
	states := map[string]behave.Status{}
	if !last.At.IsZero() {
		out.LastRun = &last
		for _, st := range last.Detectors {
			states[st.Detector] = st
		}
	}
	for _, d := range behave.Detectors {
		v := DetectorView{Detector: d, Setting: s.Detectors[d.Name], State: "unknown", Source: coreSources[d.Kind]}
		if st, ok := states[d.Name]; ok {
			v.State, v.Events = st.State, st.Events
		}
		out.Detectors = append(out.Detectors, v)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) behaviourInScope(w http.ResponseWriter, r *http.Request) (BehaviourFinding, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read the finding")
		return BehaviourFinding{}, false
	}
	b, err := scanBehaviour(m.DB.QueryRow(ctx, `SELECT `+behaviourColumns+` FROM sec_behaviour_findings f LEFT JOIN environments e ON e.id=f.environment_id
 WHERE f.id::text=$1 AND (f.environment_id::text = ANY($2) OR ($3 AND f.environment_id IS NULL))`, r.PathValue("id"), sc.Envs, sc.All))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "No such finding")
		return b, false
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the finding")
		return b, false
	}
	return b, true
}

func (m *Module) getBehaviour(w http.ResponseWriter, r *http.Request) {
	if b, ok := m.behaviourInScope(w, r); ok {
		platform.JSON(w, 200, b)
	}
}

// exportBehaviour exports a finding with its evidence: JSON (the finding
// with schema_version) or CSV (one row a field of each evidence row).
func (m *Module) exportBehaviour(w http.ResponseWriter, r *http.Request) {
	b, ok := m.behaviourInScope(w, r)
	if !ok {
		return
	}
	format := r.URL.Query().Get("format")
	name := "finding-" + b.ID
	switch format {
	case "", "json":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
		_ = behave.WriteJSON(w, behave.Result{SchemaVersion: behave.SchemaVersion, From: b.Finding.From, To: b.Finding.To, Findings: []behave.Finding{b.Finding}, Detectors: []behave.Status{}})
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		_ = behave.WriteEvidenceCSV(w, b.Finding)
	default:
		platform.Error(w, 400, "format is json or csv")
	}
}

// closeBehaviour closes a finding as reviewed or as a false positive
// (Detection Rules right or administrators), or opens it again; audited.
func (m *Module) closeBehaviour(w http.ResponseWriter, r *http.Request) {
	u, ok := m.requireManage(w, r)
	if !ok {
		return
	}
	var in struct {
		Open          bool   `json:"open"`
		FalsePositive bool   `json:"falsePositive"`
		Note          string `json:"note"`
	}
	if !decode(w, r, 4<<10, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 500 {
		platform.Error(w, 400, "Keep the note under 500 characters")
		return
	}
	b, ok := m.behaviourInScope(w, r)
	if !ok {
		return
	}
	closedBy := u.Username
	if in.Open {
		in.FalsePositive, closedBy = false, ""
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE sec_behaviour_findings SET open=$2,false_positive=$3,note=$4,closed_by=$5 WHERE id::text=$1`,
		b.ID, in.Open, in.FalsePositive, in.Note, closedBy); err != nil {
		platform.Error(w, 500, "Could not save the finding")
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "detections.behaviour.review", b.ID, "success",
		map[string]any{"detector": b.Finding.Detector, "open": in.Open, "falsePositive": in.FalsePositive}))
	if !in.Open && m.Resolve != nil {
		_ = m.Resolve(r.Context(), "behaviour:"+b.Finding.Key, "Reviewed by "+u.Username)
	}
	b.Open, b.FalsePositive, b.Note, b.ClosedBy = in.Open, in.FalsePositive, in.Note, closedBy
	platform.JSON(w, 200, b)
}

func (m *Module) getBehaviourSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := readBehaviour(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the behaviour settings")
		return
	}
	platform.JSON(w, 200, s)
}

// saveBehaviourSettings changes the detectors, window, baseline, alerting
// and exclusions: administrators in their own right only, audited.
func (m *Module) saveBehaviourSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !realAdmin(r.Context(), platform.CurrentUser(r)) {
		platform.Error(w, 403, "Only an administrator can change the behaviour settings")
		return
	}
	var in BehaviourSettings
	if !decode(w, r, 128<<10, &in) {
		return
	}
	in.normalize()
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c := r.Context()
	tx, err := m.DB.Begin(c)
	if err != nil {
		platform.Error(w, 500, "Could not save the behaviour settings")
		return
	}
	defer tx.Rollback(c)
	if _, err = tx.Exec(c, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secbehaviour.settings'))`); err != nil {
		platform.Error(w, 500, "Could not save the behaviour settings")
		return
	}
	before, err := readBehaviour(c, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the behaviour settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The behaviour settings changed since you opened them; reload and try again")
		return
	}
	in.Version++
	if _, err = tx.Exec(c, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, behaviourSettings, mustJSON(in)); err != nil {
		platform.Error(w, 500, "Could not save the behaviour settings")
		return
	}
	if err = platform.AuditTx(c, tx, r, "detections.behaviour.settings", "secbehaviour", "success", before, in); err != nil || tx.Commit(c) != nil {
		platform.Error(w, 500, "Could not save the behaviour settings")
		return
	}
	m.mu.Lock()
	m.behaviour.nextRun = time.Time{}
	m.mu.Unlock()
	platform.JSON(w, 200, in)
}

// ReplayPeer is one peer's traffic in one slot of a flow replay.
type ReplayPeer struct {
	Peer      string `json:"peer"`
	Port      int    `json:"port"`
	Direction string `json:"direction"`
	Process   string `json:"process,omitempty"`
	Conns     int64  `json:"connections"`
	BytesIn   int64  `json:"bytesIn"`
	BytesOut  int64  `json:"bytesOut"`
}

// ReplaySlot is one time slot.
type ReplaySlot struct {
	At    time.Time    `json:"at"`
	Peers []ReplayPeer `json:"peers"`
}

// FlowReplay is who a Server talked to over time, compressed into slots.
type FlowReplay struct {
	Server    string       `json:"server"`
	From      time.Time    `json:"from"`
	To        time.Time    `json:"to"`
	SlotMins  int          `json:"slotMinutes"`
	Slots     []ReplaySlot `json:"slots"`
	Truncated bool         `json:"truncated"`
}

// flowReplay is the read-only flow replay of one Server: per slot, the
// peers it talked to (at most 25 a slot, busiest first), optionally only
// one peer. The window is at most 7 days; slots grow with it.
func (m *Module) flowReplay(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	q := r.URL.Query()
	env := q.Get("server")
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read flows")
		return
	}
	if !slices.Contains(sc.Envs, env) {
		platform.Error(w, 404, "No such Server")
		return
	}
	to, from := m.now(), m.now().Add(-6*time.Hour)
	if v := q.Get("to"); v != "" {
		if to, err = time.Parse(time.RFC3339, v); err != nil {
			platform.Error(w, 400, "to is a time such as 2026-12-18T10:00:00Z")
			return
		}
	}
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(time.RFC3339, v); err != nil {
			platform.Error(w, 400, "from is a time such as 2026-12-18T10:00:00Z")
			return
		}
	} else {
		from = to.Add(-6 * time.Hour)
	}
	if !from.Before(to) || to.Sub(from) > 7*24*time.Hour {
		platform.Error(w, 400, "Choose a window of up to 7 days")
		return
	}
	var peer *string
	if v := q.Get("peer"); v != "" {
		a, err := netip.ParseAddr(v)
		if err != nil {
			platform.Error(w, 400, "peer is an address")
			return
		}
		s := a.String()
		peer = &s
	}
	slot := max(1, int(to.Sub(from).Minutes()/96))
	for _, s := range []int{1, 5, 15, 30, 60, 180, 360} {
		if s >= slot {
			slot = s
			break
		}
	}
	table := "sec_flows"
	if to.Sub(from) > 24*time.Hour {
		table = "sec_flows_hourly"
		slot = max(slot, 60)
	}
	rows, err := m.DB.Query(ctx, `SELECT slot,peer,port,direction,process,c,bi,bo FROM (
 SELECT to_timestamp(floor(extract(epoch FROM at)/($4*60))*($4*60)) slot,host(remote) peer,port,direction,process,
  sum(connections)::bigint c,sum(bytes_in)::bigint bi,sum(bytes_out)::bigint bo,
  row_number() OVER (PARTITION BY to_timestamp(floor(extract(epoch FROM at)/($4*60))*($4*60)) ORDER BY sum(bytes_in+bytes_out) DESC, sum(connections) DESC) rn
 FROM `+table+` WHERE environment_id::text=$1 AND at >= $2 AND at < $3 AND ($5::text IS NULL OR host(remote)=$5)
 GROUP BY 1,2,3,4,5) x WHERE rn <= 25 ORDER BY slot, rn LIMIT 20000`, env, from, to, slot, peer)
	if err != nil {
		platform.Error(w, 500, "Could not read flows")
		return
	}
	defer rows.Close()
	out := FlowReplay{Server: env, From: from, To: to, SlotMins: slot, Slots: []ReplaySlot{}}
	n := 0
	for rows.Next() {
		var at time.Time
		var p ReplayPeer
		if err := rows.Scan(&at, &p.Peer, &p.Port, &p.Direction, &p.Process, &p.Conns, &p.BytesIn, &p.BytesOut); err != nil {
			platform.Error(w, 500, "Could not read flows")
			return
		}
		n++
		if len(out.Slots) == 0 || !out.Slots[len(out.Slots)-1].At.Equal(at) {
			out.Slots = append(out.Slots, ReplaySlot{At: at.UTC(), Peers: []ReplayPeer{}})
		}
		s := &out.Slots[len(out.Slots)-1]
		s.Peers = append(s.Peers, p)
	}
	out.Truncated = n >= 20000
	platform.JSON(w, 200, out)
}
