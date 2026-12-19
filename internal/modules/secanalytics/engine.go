package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

var errNoLogs = errors.New("This edition keeps no Observe logs, so rules over logs do not run")

// Limits of one engine run.
const (
	// runRead is the most records one run reads from a source; a backlog
	// is read over the next runs, never skipped (id sources).
	runRead = 50000
	// learnRead is the most records a new value rule reads to learn its
	// baseline.
	learnRead = 200000
	// overlap is how far back time sources are read again, for records
	// that arrive late.
	overlap = 2 * time.Minute
)

// EngineState is how the last run went.
type EngineState struct {
	LastRunAt *time.Time          `json:"lastRunAt,omitempty"`
	TookMs    int64               `json:"tookMs"`
	Rules     int                 `json:"rules"`
	Sources   []SourceAvailablity `json:"sources"`
}

// SourceAvailablity says whether a source is read here.
type SourceAvailablity struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Records   int    `json:"records"`
	Note      string `json:"note,omitempty"`
}

// sourceState is what the engine keeps of a source between runs: recent
// records for threshold windows, and where it stopped reading.
type sourceState struct {
	sig      string
	recs     []*Record
	lastKeys map[string]bool
	// cursor and prev are the highest IDs read in the last two runs (id
	// sources): each run reads after prev again, so a record committed
	// late by a slower writer is still seen.
	cursor, prev int64
	readTo       time.Time
	started      bool
}

// ruleRun is an enabled rule ready to run.
type ruleRun struct {
	Rule
	c   *compiled
	sup []compiledSuppression
	// casesCapped is set when a hit opened no Case because the rule had
	// opened maxRuleCasesPerDay in the last day.
	casesCapped bool
}

type compiledSuppression struct {
	id string
	p  pred
}

// loadRuns reads the enabled rules and compiles them with their active
// suppressions.
func (m *Module) loadRuns(ctx context.Context) ([]*ruleRun, error) {
	rules, err := m.readRules(ctx, scope{Envs: []string{}, All: true}, "")
	if err != nil {
		return nil, err
	}
	sups, err := m.suppressions(ctx, "", true)
	if err != nil {
		return nil, err
	}
	by := map[string][]Suppression{}
	for _, s := range sups {
		by[s.RuleID] = append(by[s.RuleID], s)
	}
	var out []*ruleRun
	for _, r := range rules {
		if r.Status != "enabled" {
			continue
		}
		c, err := compile(r.Definition)
		if err != nil {
			m.noteRule(ctx, r.ID, 0, "The rule does not compile: "+err.Error(), nil)
			continue
		}
		run := &ruleRun{Rule: r, c: c}
		for _, s := range by[r.ID] {
			p, _, err := CompileText(r.Definition.Source, s.Condition)
			if err == nil {
				run.sup = append(run.sup, compiledSuppression{s.ID, p})
			}
		}
		out = append(out, run)
	}
	return out, nil
}

func (m *Module) noteRule(ctx context.Context, id string, took int64, problem string, hitAt *time.Time) {
	_, _ = m.DB.Exec(ctx, `UPDATE sec_rules SET last_run_at=$2,last_took_ms=$3,last_error=$4,last_hit_at=COALESCE($5,last_hit_at) WHERE id::text=$1`,
		id, m.now(), took, clip(problem, 500), hitAt)
}

// RunOnce runs every enabled rule once.
func (m *Module) RunOnce(ctx context.Context) error {
	m.running.Lock()
	defer m.running.Unlock()
	start := time.Now()
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	runs, err := m.loadRuns(ctx)
	if err != nil {
		return err
	}
	now := m.now()
	bySource := map[string][]*ruleRun{}
	for _, r := range runs {
		bySource[r.c.def.Source] = append(bySource[r.c.def.Source], r)
	}
	var avail []SourceAvailablity
	for _, source := range Sources {
		list := bySource[source]
		a := SourceAvailablity{Name: source, Available: m.available(source)}
		if !a.Available {
			a.Note = errNoLogs.Error()
		}
		if len(list) == 0 {
			avail = append(avail, a)
			continue
		}
		if !a.Available {
			for _, r := range list {
				m.noteRule(ctx, r.ID, 0, errNoLogs.Error(), nil)
			}
			avail = append(avail, a)
			continue
		}
		fresh, window, err := m.advance(ctx, source, list, now)
		if err != nil {
			for _, r := range list {
				m.noteRule(ctx, r.ID, 0, "Reading "+source+" failed: "+err.Error(), nil)
			}
			a.Note = err.Error()
			avail = append(avail, a)
			continue
		}
		a.Records = len(fresh)
		avail = append(avail, a)
		for _, r := range list {
			t0 := time.Now()
			var last *time.Time
			n, problem := m.runRule(ctx, s, r, fresh, window, now)
			if n > 0 {
				last = &now
			}
			m.noteRule(ctx, r.ID, time.Since(t0).Milliseconds(), problem, last)
		}
	}
	took := time.Since(start).Milliseconds()
	m.mu.Lock()
	m.engine = EngineState{LastRunAt: &now, TookMs: took, Rules: len(runs), Sources: avail}
	m.mu.Unlock()
	return nil
}

// advance reads what is new in a source since the last run and returns
// it, with the records of the widest threshold window kept in memory.
func (m *Module) advance(ctx context.Context, source string, list []*ruleRun, now time.Time) (fresh, window []*Record, err error) {
	var pushes [][]pushdown
	horizon := time.Duration(0)
	for _, r := range list {
		pushes = append(pushes, r.c.push)
		if r.c.def.Kind == "threshold" && r.c.window > horizon {
			horizon = r.c.window
		}
	}
	push := mergePushdowns(pushes)
	sig := fmt.Sprint(push)
	m.mu.Lock()
	st := m.state[source]
	if st == nil || st.sig != sig {
		// A different pre-filter means the kept records answer another
		// question: start again.
		st = &sourceState{sig: sig, lastKeys: map[string]bool{}}
		m.state[source] = st
	}
	m.mu.Unlock()
	q := read{scope: scope{Envs: m.allEnvs(ctx), All: true}, Push: push, Limit: runRead}
	idSource := source == "events" || source == "audit" || source == "fim"
	first := !st.started
	switch {
	case first:
		// The first run starts at the widest window (or a minute back).
		back := horizon
		if back < time.Minute {
			back = time.Minute
		}
		q.From = now.Add(-back)
	case idSource:
		q.AfterID = st.prev
	default:
		q.From = st.readTo.Add(-overlap)
		q.To = now
	}
	f, err := m.fetch(ctx, source, q)
	if err != nil {
		return nil, nil, err
	}
	keys := make(map[string]bool, len(f.recs))
	for _, r := range f.recs {
		keys[r.Key] = true
		if !st.lastKeys[r.Key] {
			fresh = append(fresh, r)
		}
	}
	st.started = true
	st.lastKeys = keys
	if idSource {
		if f.maxID > st.cursor {
			st.prev, st.cursor = st.cursor, f.maxID
		} else {
			st.prev = st.cursor
		}
		if first {
			st.prev = st.cursor
		}
	} else if f.more && !f.last.IsZero() {
		st.readTo = f.last
	} else {
		st.readTo = now
	}
	// Records kept for threshold windows.
	cut := now.Add(-horizon)
	kept := st.recs[:0]
	for _, r := range st.recs {
		if !r.At.Before(cut) {
			kept = append(kept, r)
		}
	}
	if horizon > 0 {
		for _, r := range fresh {
			if !r.At.Before(cut) {
				kept = append(kept, r)
			}
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].At.Before(kept[j].At) })
	st.recs = kept
	return fresh, st.recs, nil
}

func (m *Module) allEnvs(ctx context.Context) []string {
	out := []string{}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// unsuppressed drops records an active suppression matches, counting them
// on the suppression.
func (m *Module) unsuppressed(ctx context.Context, r *ruleRun, recs []*Record, count bool) []*Record {
	if len(r.sup) == 0 {
		return recs
	}
	hits := map[string]int{}
	out := make([]*Record, 0, len(recs))
	for _, rec := range recs {
		dropped := false
		for _, s := range r.sup {
			if s.p(rec) {
				if count && r.c.where(rec) {
					hits[s.id]++
				}
				dropped = true
				break
			}
		}
		if !dropped {
			out = append(out, rec)
		}
	}
	for id, n := range hits {
		_, _ = m.DB.Exec(ctx, `UPDATE sec_suppressions SET hits=hits+$2 WHERE id::text=$1`, id, n)
	}
	return out
}

// runRule evaluates one rule and records its hits; it returns how many and
// any problem.
func (m *Module) runRule(ctx context.Context, s Settings, r *ruleRun, fresh, window []*Record, now time.Time) (int, string) {
	var hits []*hit
	switch r.c.def.Kind {
	case "match":
		hits = r.c.evalMatch(m.unsuppressed(ctx, r, fresh, true))
	case "threshold":
		// Suppressed records are counted once, when they are new.
		m.unsuppressed(ctx, r, fresh, true)
		hits = r.c.evalThreshold(m.unsuppressed(ctx, r, window, false), now.Add(-r.c.window), now.Add(time.Nanosecond))
	case "new_value":
		learned, err := m.learn(ctx, r, now)
		if err != nil {
			return 0, "Learning its baseline failed: " + err.Error()
		}
		recs := m.unsuppressed(ctx, r, fresh, true)
		known, err := m.knownKeys(ctx, r, recs)
		if err != nil {
			return 0, err.Error()
		}
		hits = r.c.evalNewValue(recs, func(k string) bool {
			if known[k] {
				return true
			}
			known[k] = true
			return false
		})
		if err := m.remember(ctx, r, recs, now); err != nil {
			return 0, err.Error()
		}
		if !learned {
			// Values of the run that learnt the baseline are the baseline.
			return 0, ""
		}
	}
	problem := ""
	if len(hits) > s.MaxHitsPerRun {
		problem = fmt.Sprintf("%d hits in one run; the first %d were kept", len(hits), s.MaxHitsPerRun)
		hits = hits[:s.MaxHitsPerRun]
	}
	n := 0
	for _, h := range hits {
		if err := m.recordHit(ctx, r, h, now); err != nil {
			return n, "Recording a hit failed: " + err.Error()
		}
		n++
	}
	if r.casesCapped {
		problem = strings.TrimSpace(problem + fmt.Sprintf(" The rule opened %d Cases in the last day; new hits open none until fewer were opened.", maxRuleCasesPerDay))
	}
	m.closeStale(ctx, r, now)
	return n, problem
}

// learn fills a new value rule's baseline from the source's history the
// first time it runs; it reports whether the baseline was already there.
func (m *Module) learn(ctx context.Context, r *ruleRun, now time.Time) (bool, error) {
	var learnedAt *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT learned_at FROM sec_rules WHERE id::text=$1`, r.ID).Scan(&learnedAt); err != nil {
		return false, err
	}
	if learnedAt != nil {
		return true, nil
	}
	q := read{scope: scope{Envs: m.allEnvs(ctx), All: true}, From: now.Add(-time.Duration(r.c.def.BaselineDays) * 24 * time.Hour), To: now, Push: r.c.push, Limit: learnRead}
	if r.c.def.Source == "flows" {
		q.Hourly = true
	}
	f, err := m.fetch(ctx, r.c.def.Source, q)
	if err != nil {
		return false, err
	}
	if err := m.remember(ctx, r, m.unsuppressed(ctx, r, f.recs, false), now); err != nil {
		return false, err
	}
	_, err = m.DB.Exec(ctx, `UPDATE sec_rules SET learned_at=$2 WHERE id::text=$1`, r.ID, now)
	return false, err
}

// knownKeys are the remembered keys among records' keys.
func (m *Module) knownKeys(ctx context.Context, r *ruleRun, recs []*Record) (map[string]bool, error) {
	var keys []string
	for _, rec := range recs {
		if r.c.where(rec) {
			if k, ok := r.c.newKeyOf(rec); ok {
				keys = append(keys, k)
			}
		}
	}
	known := map[string]bool{}
	if len(keys) == 0 {
		return known, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT key FROM sec_rule_seen WHERE rule_id::text=$1 AND key = ANY($2)`, r.ID, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			known[k] = true
		}
	}
	return known, rows.Err()
}

// remember keeps the keys of matching records as seen.
func (m *Module) remember(ctx context.Context, r *ruleRun, recs []*Record, now time.Time) error {
	seen := map[string]time.Time{}
	for _, rec := range recs {
		if !r.c.where(rec) {
			continue
		}
		if k, ok := r.c.newKeyOf(rec); ok {
			if t, has := seen[k]; !has || rec.At.Before(t) {
				seen[k] = rec.At
			}
		}
	}
	keys := make([]string, 0, len(seen))
	firsts := make([]time.Time, 0, len(seen))
	for k, t := range seen {
		keys = append(keys, k)
		firsts = append(firsts, t)
	}
	for i := 0; i < len(keys); i += 5000 {
		j := min(i+5000, len(keys))
		if _, err := m.DB.Exec(ctx, `INSERT INTO sec_rule_seen(rule_id,key,first_seen,last_seen)
 SELECT $1::uuid, k, f, $4 FROM unnest($2::text[], $3::timestamptz[]) AS t(k, f)
 ON CONFLICT (rule_id,key) DO UPDATE SET last_seen=EXCLUDED.last_seen`, r.ID, keys[i:j], firsts[i:j], now); err != nil {
			return err
		}
	}
	return nil
}

// recordHit adds a hit to the rule's open detection of the group, or opens
// one and raises its alert.
func (m *Module) recordHit(ctx context.Context, r *ruleRun, h *hit, now time.Time) error {
	samples := make([]map[string]string, 0, len(h.Samples))
	for _, s := range h.Samples {
		samples = append(samples, sampleOf(s))
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id int64
	var count int
	var old []byte
	err = tx.QueryRow(ctx, `SELECT id,count,samples FROM sec_detections WHERE rule_id::text=$1 AND group_key=$2 AND open ORDER BY id DESC LIMIT 1 FOR UPDATE`, r.ID, h.Key).Scan(&id, &count, &old)
	switch {
	case err == nil:
		var prev []map[string]string
		_ = json.Unmarshal(old, &prev)
		merged := append(samples, prev...)
		sortSamples(merged)
		if len(merged) > maxSamples {
			merged = merged[:maxSamples]
		}
		if r.c.def.Kind == "threshold" {
			count = max(count, h.Count)
		} else {
			count += h.Count
		}
		raw, _ := json.Marshal(merged)
		if _, err = tx.Exec(ctx, `UPDATE sec_detections SET count=$2,samples=$3,last_at=GREATEST(last_at,$4),first_at=LEAST(first_at,$5),updated_at=$6 WHERE id=$1`,
			id, count, raw, h.Last, h.First, now); err != nil {
			return err
		}
		return tx.Commit(ctx)
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	group, _ := json.Marshal(h.Group)
	raw, _ := json.Marshal(samples)
	var env any
	if h.Env != "" {
		env = h.Env
	}
	key := ""
	if r.Alert && m.Raise != nil {
		key = "security_detection:" + r.ID + ":" + h.Key
	}
	if err = tx.QueryRow(ctx, `INSERT INTO sec_detections(rule_id,rule_version,source,severity,environment_id,group_key,group_values,first_at,last_at,detected_at,updated_at,count,samples,alert_key)
 VALUES($1::uuid,$2,$3,$4,$5::uuid,$6,$7,$8,$9,$10,$10,$11,$12,$13) RETURNING id`,
		r.ID, r.Version, r.c.def.Source, r.Severity, env, h.Key, group, h.First, h.Last, now, h.Count, raw, key).Scan(&id); err != nil {
		return err
	}
	// The rule may open a Case for the hit, or add it to its open one.
	if err = m.caseFromHit(ctx, tx, r, h, id, copySamples(samples), now); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	m.caseChanged(ctx, h.opened, "open")
	if key != "" {
		details := map[string]string{"rule": r.Name, "severity": r.Severity, "count": strconv.Itoa(h.Count), "detection": strconv.FormatInt(id, 10)}
		var parts []string
		for k, v := range h.Group {
			details[k] = v
			parts = append(parts, k+" "+v)
		}
		sort.Strings(parts)
		msg := fmt.Sprintf("%s matched %d time(s)", r.Name, h.Count)
		if h.Server != "" {
			msg += " on " + h.Server
			details["server"] = h.Server
		}
		if len(parts) > 0 {
			msg += " (" + strings.Join(parts, ", ") + ")"
		}
		if techniques := Mitre(r.Tags); len(techniques) > 0 {
			details["mitre"] = strings.Join(techniques, ", ")
		}
		e := alerts.Event{Key: key, Type: alerts.SecurityDetection, Level: alertLevel(r.Severity), EnvironmentID: h.Env, Title: "Detection: " + r.Name, Message: msg, Details: details}
		if h.Env != "" {
			e.ResourceKind, e.ResourceID, e.ResourceName = "environment", h.Env, h.Server
		}
		if err := m.Raise(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// alertLevel maps a severity to an alert level.
func alertLevel(sev string) string {
	switch sev {
	case "high", "critical":
		return "critical"
	case "medium":
		return "warning"
	}
	return "info"
}

// closeStale closes a rule's detections with no new match for its window
// and resolves their alerts.
func (m *Module) closeStale(ctx context.Context, r *ruleRun, now time.Time) {
	rows, err := m.DB.Query(ctx, `UPDATE sec_detections SET open=false WHERE rule_id::text=$1 AND open AND updated_at < $2 RETURNING alert_key`, r.ID, now.Add(-r.c.window))
	if err != nil {
		return
	}
	var keys []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil && k != "" {
			keys = append(keys, k)
		}
	}
	rows.Close()
	if m.Resolve == nil {
		return
	}
	for _, k := range keys {
		_ = m.Resolve(ctx, k, "No new match for "+r.c.window.String())
	}
}

// closeRule closes every open detection of a rule (disabled or changed).
func (m *Module) closeRule(ctx context.Context, tx pgx.Tx, id, why string) ([]string, error) {
	rows, err := tx.Query(ctx, `UPDATE sec_detections SET open=false WHERE rule_id::text=$1 AND open RETURNING alert_key`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil && k != "" {
			keys = append(keys, k)
		}
	}
	_ = why
	return keys, rows.Err()
}

func (m *Module) resolveAll(ctx context.Context, keys []string, why string) {
	if m.Resolve == nil {
		return
	}
	for _, k := range keys {
		_ = m.Resolve(context.WithoutCancel(ctx), k, why)
	}
}

// actor is who changed something, for records.
func actor(u platform.User) string {
	if u.Username != "" {
		return u.Username
	}
	return u.ID
}
