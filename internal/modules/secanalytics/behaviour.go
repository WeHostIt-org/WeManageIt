package secanalytics

// Behaviour detectors (SA1b): the statistical and behavioural detectors of
// internal/behave, run every hour over what Core already stores (flows,
// DNS records from the IDS add-ons and WeManageIt's own sign-ins), with
// per-host baselines learned from the days before. Findings are leads:
// they raise alerts by the setting's severity and never ban, block or
// change anything.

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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/publicsuffix"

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

// behaviourSchema2: when a finding was closed (false-positive verdicts
// expire) and the highest severity alerted for its current opening.
const behaviourSchema2 = `
ALTER TABLE sec_behaviour_findings ADD COLUMN closed_at timestamptz;
ALTER TABLE sec_behaviour_findings ADD COLUMN alerted_severity text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('secanalytics',7);`

// behaviourMaxRows bounds what one pass reads from each table (a variable
// for tests).
var behaviourMaxRows = 200000

const (
	behaviourSettings = "secbehaviour"
	// behaviourStatusKey keeps the last pass's state for every Core.
	behaviourStatusKey = "secbehaviour.status"
	// behaviourNewPerSubject bounds the new findings about one subject in
	// one pass; beyond it one summary alert says how many were left out.
	behaviourNewPerSubject = 10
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
	// FalsePositiveDays is how long a false-positive verdict holds (1–365):
	// after it, or sooner when the severity rises, the finding opens again.
	FalsePositiveDays int `json:"falsePositiveDays"`
	// ConfirmBroad confirms exclusions that cover the whole internet or a
	// whole public suffix; it is not kept.
	ConfirmBroad bool `json:"confirmBroad,omitempty"`
	Version      int  `json:"version"`
}

func defaultBehaviour() BehaviourSettings {
	s := BehaviourSettings{Enabled: true, WindowHours: 24, BaselineDays: 14, AlertSeverity: "medium", FalsePositiveDays: 60, Detectors: map[string]DetectorSetting{},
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
	if s.FalsePositiveDays == 0 {
		s.FalsePositiveDays = d.FalsePositiveDays
	}
}

// broadNetwork reports whether a range covers a large part of the
// internet: shorter than /8 for IPv4 (IPv4-mapped included) or /16 for
// IPv6.
func broadNetwork(p netip.Prefix) bool {
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		return p.Bits()-96 < 8
	}
	if p.Addr().Is4() {
		return p.Bits() < 8
	}
	return p.Bits() < 16
}

// broadDomain reports whether a domain is a public suffix (com, co.uk):
// excluding it leaves out every name below it.
func broadDomain(d string) bool {
	d = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), "."), "*.")
	if d == "" || !strings.Contains(d, ".") {
		return true
	}
	suffix, _ := publicsuffix.PublicSuffix(d)
	return suffix == d
}

func (s BehaviourSettings) validate() error {
	switch {
	case s.WindowHours < 1 || s.WindowHours > 168:
		return errors.New("Look back 1 to 168 hours")
	case s.BaselineDays < 7 || s.BaselineDays > 90:
		return errors.New("Learn baselines over 7 to 90 days")
	case !slices.Contains([]string{"low", "medium", "high", "none"}, s.AlertSeverity):
		return errors.New("Alert from low, medium or high findings, or none")
	case s.FalsePositiveDays < 1 || s.FalsePositiveDays > 365:
		return errors.New("A false-positive verdict holds 1 to 365 days")
	}
	for k, v := range s.Detectors {
		if _, ok := behave.Lookup(k); !ok {
			return fmt.Errorf("There is no detector %q", behave.Clean(k, 40))
		}
		if len(v.Groups) > 100 || slices.ContainsFunc(v.Groups, func(g string) bool { return !uuidish(g) }) {
			return errors.New("Choose groups from the list")
		}
	}
	nets, err := behave.ParseNetworks(s.ExcludeNetworks)
	if err != nil {
		return err
	}
	for _, p := range nets {
		if broadNetwork(p) && !s.ConfirmBroad {
			return fmt.Errorf("%s covers a large part of the internet; confirm broad exclusions to keep it", p)
		}
	}
	for _, d := range s.ExcludeDomains {
		if len(d) > 253 || strings.ContainsAny(d, " /\\\t\r\n") || d == "" {
			return fmt.Errorf("%q is not a domain", behave.Clean(d, 60))
		}
		if broadDomain(d) && !s.ConfirmBroad {
			return fmt.Errorf("%q is a whole public suffix; confirm broad exclusions to keep it", behave.Clean(d, 60))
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

// BehaviourStatus is the last pass's state, kept in the database so every
// Core shows it.
type BehaviourStatus struct {
	At        time.Time       `json:"at"`
	Duration  float64         `json:"durationSeconds"`
	Error     string          `json:"error,omitempty"`
	Detectors []behave.Status `json:"detectors"`
	Baseline  int             `json:"baselineDays"`
	Truncated bool            `json:"truncated"`
	// Running says a pass is under way (since RunningSince).
	Running      bool       `json:"running"`
	RunningSince *time.Time `json:"runningSince,omitempty"`
	// LeftOut counts new findings left out this pass by the per-subject
	// limit.
	LeftOut int `json:"leftOut,omitempty"`
}

type behaviourState struct {
	nextRun time.Time
	running bool
}

// behaviourDue starts a pass once an hour, in its own goroutine, so a slow
// pass never holds back the rest of the loop; one runs at a time.
func (m *Module) behaviourDue(ctx context.Context) {
	m.mu.Lock()
	due := !m.behaviour.running && !m.now().Before(m.behaviour.nextRun)
	if due {
		m.behaviour.nextRun, m.behaviour.running = m.now().Add(time.Hour), true
	}
	m.mu.Unlock()
	if !due {
		return
	}
	go func() {
		defer func() {
			m.mu.Lock()
			m.behaviour.running = false
			m.mu.Unlock()
		}()
		c, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if err := m.BehaviourOnce(c); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Behaviour detectors: a pass failed", "error", err)
		}
	}()
}

// saveStatus keeps the pass's state for every Core.
func (m *Module) saveStatus(ctx context.Context, st BehaviourStatus) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if _, err := m.DB.Exec(c, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, behaviourStatusKey, mustJSON(st)); err != nil {
		slog.WarnContext(ctx, "Behaviour detectors: the pass's state could not be kept", "error", err)
	}
}

// readStatus reads the last pass's state; nil when there was none.
func (m *Module) readStatus(ctx context.Context) *BehaviourStatus {
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, behaviourStatusKey).Scan(&raw) != nil {
		return nil
	}
	var st BehaviourStatus
	if json.Unmarshal(raw, &st) != nil || (st.At.IsZero() && !st.Running) {
		return nil
	}
	if st.Detectors == nil {
		st.Detectors = []behave.Status{}
	}
	return &st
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
	m.saveStatus(ctx, BehaviourStatus{Running: true, RunningSince: &start, Detectors: []behave.Status{}})
	to := start
	from := to.Add(-time.Duration(s.WindowHours) * time.Hour)
	in, err := m.behaviourInput(ctx, from, to)
	if err != nil {
		return m.behaviourFailed(ctx, start, err)
	}
	base, err := m.behaviourBaseline(ctx, from, s.BaselineDays)
	if err != nil {
		return m.behaviourFailed(ctx, start, err)
	}
	groups := m.groupMembers(ctx)
	cfg := behave.Config{On: map[string]bool{}, BaselineDays: s.BaselineDays,
		// Groups are applied before the findings limit counts anything.
		Covers: func(detector, host string) bool { return covers(s.Detectors[detector], groups, host) }}
	for name, ds := range s.Detectors {
		cfg.On[name] = ds.On
	}
	cfg.Exclude.Networks, _ = behave.ParseNetworks(s.ExcludeNetworks)
	cfg.Exclude.Domains, cfg.Exclude.Hosts, cfg.Exclude.Users = s.ExcludeDomains, s.ExcludeServers, s.ExcludeUsers
	res := behave.Run(in, base, cfg, from, to)
	newBy, left := map[string]int{}, map[string]behave.Finding{}
	leftN := map[string]int{}
	for _, f := range res.Findings {
		subject := f.Subject
		if subject == "" {
			subject = f.Host
		}
		rec, err := m.recordFinding(ctx, f, s, newBy[subject] < behaviourNewPerSubject)
		if err != nil {
			return m.behaviourFailed(ctx, start, err)
		}
		switch {
		case rec.skipped:
			if _, ok := left[subject]; !ok {
				left[subject] = f
			}
			leftN[subject]++
			continue
		case rec.inserted:
			newBy[subject]++
		}
		if rec.alert && m.Raise != nil {
			m.raiseBehaviour(ctx, rec.id, f)
			_, _ = m.DB.Exec(ctx, `UPDATE sec_behaviour_findings SET alerted_severity=$2 WHERE id::text=$1`, rec.id, f.Severity)
		}
	}
	total := 0
	for subject, f := range left {
		total += leftN[subject]
		if m.Raise != nil && s.AlertSeverity != "none" {
			m.raiseLeftOut(ctx, f, leftN[subject])
		}
	}
	m.saveStatus(ctx, BehaviourStatus{At: start, Duration: m.now().Sub(start).Seconds(), Detectors: res.Detectors, Baseline: base.Days, Truncated: res.Truncated || total > 0, LeftOut: total})
	return nil
}

func (m *Module) behaviourFailed(ctx context.Context, start time.Time, err error) error {
	m.saveStatus(ctx, BehaviourStatus{At: start, Error: "The pass could not read its data", Detectors: []behave.Status{}})
	return err
}

func sevAtLeast(sev, min string) bool {
	rank := map[string]int{"low": 1, "medium": 2, "high": 3}
	return rank[sev] >= rank[min]
}

func sevRank(s string) int { return map[string]int{"low": 1, "medium": 2, "high": 3}[s] }

// behaviourInput reads the window: flows, DNS records and WeManageIt's own
// sign-ins, each bounded and newest first, so a flood early in the window
// cannot push out what came after it. Addresses already cut to their
// network are left out: a finding about a network says nothing.
func (m *Module) behaviourInput(ctx context.Context, from, to time.Time) (behave.Input, error) {
	var in behave.Input
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,at,direction,proto,host(remote),port,process,bytes_in,bytes_out,connections
 FROM sec_flows WHERE at >= $1 AND at < $2 AND direction IN ('out','in') AND NOT ip_truncated ORDER BY at DESC LIMIT $3`, from, to, behaviourMaxRows)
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
 WHERE kind='dns' AND at >= $1 AND at < $2 AND NOT ip_truncated ORDER BY at DESC LIMIT $3`, from, to, behaviourMaxRows)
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
 WHERE action='auth.login' AND created_at >= $1 AND created_at < $2 ORDER BY created_at DESC LIMIT $3`, from, to, behaviourMaxRows)
	if err != nil {
		return in, err
	}
	defer rows.Close()
	auth := 0
	for rows.Next() {
		var a behave.Auth
		var outcome string
		if err := rows.Scan(&a.At, &a.User, &a.Source, &outcome); err != nil {
			return in, err
		}
		auth++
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
	in.Truncated = len(in.Flows) >= behaviourMaxRows || len(in.DNS) >= behaviourMaxRows || auth >= behaviourMaxRows
	return in, rows.Err()
}

// behaviourBaseline learns from the baseline days before the window:
// daily outbound bytes per Server, destinations and processes per Server,
// and the addresses each account signed in from. A read that hits its
// limit makes the baseline partial: it then never corroborates.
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
	n := 0
	for rows.Next() {
		var env string
		var d time.Time
		var x int64
		if err := rows.Scan(&env, &d, &x); err != nil {
			rows.Close()
			return b, err
		}
		n++
		b.OutBytes[env] = append(b.OutBytes[env], x)
	}
	rows.Close()
	b.Partial = n >= behaviourMaxRows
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
	n = 0
	for rows.Next() {
		var env, remote, process string
		if err := rows.Scan(&env, &remote, &process); err != nil {
			rows.Close()
			return b, err
		}
		n++
		b.Destinations[env+"|"+remote] = true
		if process != "" {
			b.Processes[env+"|"+process] = true
		}
	}
	rows.Close()
	b.Partial = b.Partial || n >= behave.DefaultLimits.MaxKeys
	b.CountReach()
	rows, err = m.DB.Query(ctx, `SELECT DISTINCT lower(actor),address FROM audit WHERE action='auth.login' AND outcome LIKE 'success%' AND created_at >= $1 AND created_at < $2
 AND actor IS NOT NULL AND address IS NOT NULL LIMIT $3`, since, before, behave.DefaultLimits.MaxKeys)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	n = 0
	for rows.Next() {
		var user, addr string
		if err := rows.Scan(&user, &addr); err != nil {
			return b, err
		}
		n++
		if b.AuthSources[user] == nil {
			b.AuthSources[user] = map[string]bool{}
		}
		b.AuthSources[user][addr] = true
	}
	b.Partial = b.Partial || n >= behave.DefaultLimits.MaxKeys
	return b, rows.Err()
}

// recorded is what keeping a finding did.
type recorded struct {
	id       string
	inserted bool
	// skipped: a new finding left out by the per-subject limit.
	skipped bool
	// alert: the finding should raise an alert now.
	alert bool
}

// recordFinding keeps a finding, once per key and tenant. A finding seen
// again updates its row; a reviewed finding seen again later opens again;
// a false-positive verdict holds for FalsePositiveDays unless the severity
// rises. It alerts when the finding first reaches the alert severity in
// its current opening (new, risen past the threshold, or opened again).
// allowNew false leaves a new key out (the per-subject limit).
func (m *Module) recordFinding(ctx context.Context, f behave.Finding, s BehaviourSettings, allowNew bool) (recorded, error) {
	var out recorded
	var env *string
	if uuidish(f.Host) {
		env = &f.Host
	}
	now := m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	var oldSev, alerted string
	var open, fp bool
	var closedAt *time.Time
	var lastAt time.Time
	err = tx.QueryRow(ctx, `SELECT id::text,severity,open,false_positive,closed_at,last_at,alerted_severity FROM sec_behaviour_findings WHERE key=$1 FOR UPDATE`, f.Key).
		Scan(&out.id, &oldSev, &open, &fp, &closedAt, &lastAt, &alerted)
	threshold := s.AlertSeverity != "none" && sevAtLeast(f.Severity, s.AlertSeverity)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if !allowNew {
			out.skipped = true
			return out, nil
		}
		out.id = platform.ID()
		tag, err := tx.Exec(ctx, `INSERT INTO sec_behaviour_findings(id,environment_id,key,detector,severity,title,summary,subject,peer,finding,first_at,last_at,detected_at,updated_at)
 VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$13) ON CONFLICT DO NOTHING`, out.id, env, f.Key, f.Detector, f.Severity, f.Title, f.Summary, f.Subject, f.Peer, mustJSON(f), f.From, f.To, now)
		if err != nil {
			return out, err
		}
		out.inserted = tag.RowsAffected() == 1
		out.alert = out.inserted && threshold
	case err != nil:
		return out, err
	default:
		newer := f.To.After(lastAt)
		rose := sevRank(f.Severity) > sevRank(oldSev)
		reopened := false
		switch {
		case fp:
			// A false-positive verdict expires, and gives way at once to a
			// higher severity.
			expired := closedAt == nil || now.Sub(*closedAt) >= time.Duration(s.FalsePositiveDays)*24*time.Hour
			if newer && (expired || rose) {
				open, fp, reopened = true, false, true
			}
		case !open && newer:
			open, reopened = true, true
		}
		if reopened {
			alerted = ""
		}
		out.alert = open && threshold && (alerted == "" || sevRank(f.Severity) > sevRank(alerted))
		closedBy := any(nil)
		if reopened {
			closedBy = ""
		}
		// ip_truncated goes back to false: the row holds full addresses
		// again and is cut again when its time comes.
		_, err = tx.Exec(ctx, `UPDATE sec_behaviour_findings SET severity=$2,summary=$3,subject=$4,peer=$5,finding=$6,last_at=GREATEST(last_at,$7),updated_at=$8,seen=seen+1,
 open=$9,false_positive=$10,closed_by=COALESCE($11,closed_by),closed_at=CASE WHEN $12 THEN NULL ELSE closed_at END,alerted_severity=$13,ip_truncated=false WHERE id::text=$1`,
			out.id, f.Severity, f.Summary, f.Subject, f.Peer, mustJSON(f), f.To, now, open, fp, closedBy, reopened, alerted)
		if err != nil {
			return out, err
		}
	}
	return out, tx.Commit(ctx)
}

// alertType is the alert type of a finding: sign-in findings name
// accounts and addresses, so only administrators see them (as identity
// alerts that concern no one person).
func alertType(f behave.Finding) string {
	if f.Kind == behave.KindAuth {
		return alerts.Identity
	}
	return alerts.SecurityDetection
}

// raiseBehaviour raises a finding's alert, keyed by the finding's ID so
// that no address is ever part of an alert's key.
func (m *Module) raiseBehaviour(ctx context.Context, id string, f behave.Finding) {
	details := map[string]string{"detector": f.Detector, "technique": f.Technique, "finding": id}
	if f.Kind != behave.KindAuth {
		details["subject"] = f.Subject
		if f.Peer != "" {
			details["peer"] = f.Peer
		}
	}
	if f.Capped {
		details["note"] = "Timing or volume alone: medium at most unless other evidence agrees"
	}
	msg := f.Summary + ". A lead to check, not a verdict."
	if f.Kind == behave.KindAuth {
		msg = "A sign-in pattern to check; open the finding in Detections, Behaviour. A lead, not a verdict."
	}
	e := alerts.Event{Key: "behaviour:" + id, Type: alertType(f), Level: alertLevel(f.Severity),
		Title: "Behaviour: " + f.Title, Message: behave.Clean(msg, 500), Details: details}
	if uuidish(f.Host) {
		e.EnvironmentID, e.ResourceKind, e.ResourceID = f.Host, "environment", f.Host
	}
	if err := m.Raise(ctx, e); err != nil {
		slog.WarnContext(ctx, "Behaviour detectors: an alert could not be raised", "error", err)
	}
}

// raiseLeftOut raises one alert for a subject whose new findings passed
// the per-subject limit, keyed by a hash of the subject.
func (m *Module) raiseLeftOut(ctx context.Context, f behave.Finding, n int) {
	subject := f.Subject
	if subject == "" {
		subject = f.Host
	}
	sum := sha256.Sum256([]byte(subject))
	msg := fmt.Sprintf("%d more new findings about %s were left out this hour: one subject makes at most %d new findings a pass", n, subject, behaviourNewPerSubject)
	if f.Kind == behave.KindAuth {
		msg = fmt.Sprintf("%d more new sign-in findings about one source were left out this hour", n)
	}
	e := alerts.Event{Key: "behaviour:many:" + hex.EncodeToString(sum[:8]), Type: alertType(f), Level: "warning",
		Title: "Behaviour: many findings about one subject", Message: behave.Clean(msg, 500), Details: map[string]string{"count": strconv.Itoa(n)}}
	if err := m.Raise(ctx, e); err != nil {
		slog.WarnContext(ctx, "Behaviour detectors: an alert could not be raised", "error", err)
	}
}

// truncAddr cuts an address to its network: /24 for IPv4 (IPv4-mapped
// included), /48 for IPv6. Anything else is returned as it is.
func truncAddr(s string) string {
	a, err := netip.ParseAddr(s)
	if err != nil {
		if ap, err := netip.ParseAddrPort(s); err == nil {
			a = ap.Addr()
		} else {
			return s
		}
	}
	a = a.Unmap().WithZone("")
	bits := 48
	if a.Is4() {
		bits = 24
	}
	p, _ := a.Prefix(bits)
	return p.String()
}

// truncText cuts every address written in a text to its network.
func truncText(s string) string {
	words := strings.Split(s, " ")
	for i, w := range words {
		core := strings.TrimLeft(w, "([")
		lead := w[:len(w)-len(core)]
		trimmed := strings.TrimRight(core, ",.;)]")
		// A trailing dot of an IPv4 address belongs to the sentence.
		if t := truncAddr(trimmed); t != trimmed {
			words[i] = lead + t + core[len(trimmed):]
		}
	}
	return strings.Join(words, " ")
}

// truncFinding cuts the addresses in a finding: host, subject, peer and
// summary are cut to their networks, the evidence rows dropped and the key
// rebuilt from what is left.
func truncFinding(f *behave.Finding) {
	f.Host, f.Subject, f.Peer = truncAddr(f.Host), truncAddr(f.Subject), truncAddr(f.Peer)
	f.Summary = truncText(f.Summary)
	f.Evidence = []behave.Evidence{}
	f.Key = f.Detector + "|" + f.Host + "|" + f.Subject + "|" + f.Peer
	if f.Detail != "" {
		f.Key += "|" + f.Detail
	}
}

// behaviourUpkeep removes closed findings past retention (open ones stay,
// as detection hits do) and cuts addresses in findings past the
// full-address period, in Go, so every value is checked and a bad one
// never stops the rest. Each step runs whatever the other did.
func (m *Module) behaviourUpkeep(ctx context.Context, fullIP, keep time.Duration) error {
	now := m.now()
	var errs []error
	if _, err := m.DB.Exec(ctx, `DELETE FROM sec_behaviour_findings WHERE updated_at < $1 AND NOT open`, now.Add(-keep)); err != nil {
		errs = append(errs, err)
	}
	cutoff := now.Add(-fullIP)
	for range 200 {
		rows, err := m.DB.Query(ctx, `SELECT id::text,finding FROM sec_behaviour_findings WHERE NOT ip_truncated AND last_at < $1 ORDER BY id LIMIT 500`, cutoff)
		if err != nil {
			errs = append(errs, err)
			break
		}
		type row struct {
			id  string
			raw []byte
		}
		var batch []row
		for rows.Next() {
			var r row
			if rows.Scan(&r.id, &r.raw) == nil {
				batch = append(batch, r)
			}
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		for _, r := range batch {
			var f behave.Finding
			if json.Unmarshal(r.raw, &f) != nil {
				// A finding that cannot be read keeps nothing but its row.
				f = behave.Finding{Detector: "unknown", Corroborated: []string{}}
			}
			truncFinding(&f)
			key := f.Key
			_, err := m.DB.Exec(ctx, `UPDATE sec_behaviour_findings SET finding=$2,subject=$3,peer=$4,summary=$5,key=$6,ip_truncated=true WHERE id::text=$1`,
				r.id, mustJSON(f), f.Subject, f.Peer, f.Summary, key)
			if err != nil {
				// Another finding already has the cut key: keep both apart.
				f.Key = key + "|" + r.id[:8]
				_, err = m.DB.Exec(ctx, `UPDATE sec_behaviour_findings SET finding=$2,subject=$3,peer=$4,summary=$5,key=$6,ip_truncated=true WHERE id::text=$1`,
					r.id, mustJSON(f), f.Subject, f.Peer, f.Summary, f.Key)
			}
			if err != nil {
				errs = append(errs, err)
				// Mark it so one bad row cannot hold back the rest.
				_, _ = m.DB.Exec(ctx, `UPDATE sec_behaviour_findings SET finding='{}'::jsonb,subject='',peer='',summary='',ip_truncated=true WHERE id::text=$1`, r.id)
			}
		}
	}
	return errors.Join(errs...)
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
	if err != nil {
		return b, err
	}
	if json.Unmarshal(raw, &b.Finding) != nil {
		b.Finding = behave.Finding{Corroborated: []string{}, Hints: []string{}}
	}
	if b.Truncated {
		// Cut again on the way out: nothing past the full-address period
		// leaves with a full address, whatever the row holds.
		truncFinding(&b.Finding)
	}
	return b, nil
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
		// Exclusions and groups say what is not watched: administrators only.
		out.Settings.ExcludeNetworks, out.Settings.ExcludeUsers, out.Settings.ExcludeDomains, out.Settings.ExcludeServers = []string{}, []string{}, []string{}, []string{}
		hidden := map[string]DetectorSetting{}
		for k, v := range s.Detectors {
			hidden[k] = DetectorSetting{On: v.On, Groups: []string{}}
		}
		out.Settings.Detectors = hidden
	}
	states := map[string]behave.Status{}
	if last := m.readStatus(ctx); last != nil {
		out.LastRun = last
		for _, st := range last.Detectors {
			states[st.Detector] = st
		}
	}
	for _, d := range behave.Detectors {
		v := DetectorView{Detector: d, Setting: out.Settings.Detectors[d.Name], State: "unknown", Source: coreSources[d.Kind]}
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
	if format != "" && format != "json" && format != "csv" {
		platform.Error(w, 400, "format is json or csv")
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "detections.behaviour.export", b.ID, "success", map[string]any{"detector": b.Finding.Detector, "format": format}))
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
	if _, err := m.DB.Exec(r.Context(), `UPDATE sec_behaviour_findings SET open=$2,false_positive=$3,note=$4,closed_by=$5,
 closed_at=CASE WHEN $2 THEN NULL ELSE $6::timestamptz END,alerted_severity=CASE WHEN $2 THEN '' ELSE alerted_severity END WHERE id::text=$1`,
		b.ID, in.Open, in.FalsePositive, in.Note, closedBy, m.now()); err != nil {
		platform.Error(w, 500, "Could not save the finding")
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "detections.behaviour.review", b.ID, "success",
		map[string]any{"detector": b.Finding.Detector, "open": in.Open, "falsePositive": in.FalsePositive}))
	if !in.Open && m.Resolve != nil {
		_ = m.Resolve(r.Context(), "behaviour:"+b.ID, "Reviewed by "+u.Username)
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
	in.ConfirmBroad = false
	c := r.Context()
	if err := m.checkGroups(c, in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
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

// checkGroups refuses group IDs that are not environment groups.
func (m *Module) checkGroups(ctx context.Context, s BehaviourSettings) error {
	want := map[string]bool{}
	for _, d := range s.Detectors {
		for _, g := range d.Groups {
			want[strings.ToLower(g)] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	ids := make([]string, 0, len(want))
	for g := range want {
		ids = append(ids, g)
	}
	var found int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM fleet_groups WHERE kind='environment' AND id::text=ANY($1)`, ids).Scan(&found); err != nil || found != len(ids) {
		return errors.New("Choose groups from the list")
	}
	return nil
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
	// A replay is a hunt: the same slots and time limit.
	release, err := m.huntSlot(u.ID)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, huntTime)
	defer cancel()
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
		if ctx.Err() != nil {
			platform.Error(w, 504, "The replay took longer than 20 seconds; replay a shorter window")
			return
		}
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
