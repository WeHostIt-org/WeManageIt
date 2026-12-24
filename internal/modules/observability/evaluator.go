package observability

// Rule evaluation (§3.4, §6.6): on the active Core, each group runs at its
// interval; instances move through normal, pending, firing, recovering,
// nodata and error as Grafana's do, and transitions into and out of firing
// raise and resolve WeManageIt alerts (one path: alerts.Raise/Resolve).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
)

// MaintenanceActive reports whether any of the maintenance windows is in
// effect at now (the uptime module's windows, recurring ones included).
// main wires it; without it only manual and single windows are read from
// uptime_maintenance directly.
var MaintenanceActive func(ctx context.Context, windowIDs []string, now time.Time) (bool, error)

// evaluate is the rule loop of the active Core.
func (m *Module) evaluate(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var lock *pgx.Conn
	defer func() {
		if lock != nil {
			lock.Close(context.Background())
		}
	}()
	var nextTry, lastPing time.Time
	last := map[string]time.Time{}
	var mu sync.Mutex
	running := map[string]bool{}
	sem := make(chan struct{}, 4)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now()
		if lock == nil {
			if now.Before(nextTry) {
				continue
			}
			l, err := platform.LockConn(ctx, m.DB, ":wmi.observability.rules", false)
			if err != nil || l == nil {
				nextTry = now.Add(15 * time.Second)
				continue
			}
			lock, lastPing = l, now
		} else if now.Sub(lastPing) >= 30*time.Second {
			if _, err := lock.Exec(ctx, `SELECT 1`); err != nil {
				lock.Close(context.Background())
				lock = nil
				continue
			}
			lastPing = now
		}
		if !m.Current().Enabled {
			continue
		}
		rows, err := m.DB.Query(ctx, `SELECT id::text, interval_s FROM obs_rule_groups`)
		if err != nil {
			continue
		}
		type due struct {
			id       string
			interval time.Duration
		}
		var groups []due
		for rows.Next() {
			var g due
			var s int
			if rows.Scan(&g.id, &s) == nil {
				if s < 10 {
					s = 10
				}
				g.interval = time.Duration(s) * time.Second
				groups = append(groups, g)
			}
		}
		rows.Close()
		for _, g := range groups {
			if now.Sub(last[g.id]) < g.interval {
				continue
			}
			mu.Lock()
			busy := running[g.id]
			if !busy {
				running[g.id] = true
			}
			mu.Unlock()
			if busy {
				continue
			}
			last[g.id] = now
			go func(g due, now time.Time) {
				sem <- struct{}{}
				defer func() {
					<-sem
					mu.Lock()
					delete(running, g.id)
					mu.Unlock()
				}()
				c, cancel := context.WithTimeout(ctx, g.interval+30*time.Second)
				defer cancel()
				_ = m.evalGroup(c, g.id, now)
			}(g, now)
		}
	}
}

// evalGroup evaluates every unpaused rule of a group at now.
func (m *Module) evalGroup(ctx context.Context, groupID string, now time.Time) error {
	rules, err := m.loadRules(ctx, `WHERE r.group_id::text=$1 AND NOT r.paused`, groupID)
	if err != nil {
		return err
	}
	sils, _ := m.activeSilences(ctx, now)
	for i := range rules {
		if err := m.evalRule(ctx, &rules[i], sils, now); err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// instState is one instance's state.
type instState struct {
	Labels    map[string]string
	State     string
	Value     float64
	StartedAt time.Time
	FiringAt  *time.Time
	Silenced  bool
	Raised    bool
}

// stateParams are a rule's timings.
type stateParams struct {
	For, KeepFiring time.Duration
}

func isFiring(state string) bool { return state == "firing" || state == "recovering" }

// noDataOutcome and execErrOutcome map a rule's settings to an outcome.
func noDataOutcome(s string) string {
	switch s {
	case "Alerting":
		return "alerting"
	case "OK":
		return "normal"
	case "KeepLast":
		return "keep"
	}
	return "nodata"
}

func execErrOutcome(s string) string {
	switch s {
	case "Alerting":
		return "alerting"
	case "OK":
		return "normal"
	case "KeepLast":
		return "keep"
	}
	return "error"
}

// nextState is the state machine: outcome is alerting, normal, nodata,
// error or keep (KeepLast).
func nextState(prev instState, outcome string, p stateParams, now time.Time) instState {
	next := prev
	if prev.State == "" {
		prev.State = "normal"
		next.State = "normal"
		next.StartedAt = now
	}
	set := func(state string) {
		if next.State != state {
			next.State = state
			next.StartedAt = now
		}
	}
	switch outcome {
	case "keep":
		return next
	case "alerting":
		switch prev.State {
		case "firing":
		case "recovering":
			next.State = "firing"
			if prev.FiringAt != nil {
				next.StartedAt = *prev.FiringAt
			}
		case "pending":
			if now.Sub(prev.StartedAt) >= p.For {
				set("firing")
				t := now
				next.FiringAt = &t
			}
		default:
			if p.For <= 0 {
				set("firing")
				t := now
				next.FiringAt = &t
			} else {
				set("pending")
			}
		}
	case "normal":
		switch prev.State {
		case "firing":
			if p.KeepFiring > 0 {
				set("recovering")
			} else {
				set("normal")
				next.FiringAt = nil
			}
		case "recovering":
			if now.Sub(prev.StartedAt) >= p.KeepFiring {
				set("normal")
				next.FiringAt = nil
			}
		default:
			set("normal")
		}
	case "nodata", "error":
		set(outcome)
		if !isFiring(next.State) {
			next.FiringAt = nil
		}
	}
	return next
}

// instanceLabels are an instance's labels: the series', then the rule's,
// then alertname.
func instanceLabels(series, rule map[string]string, title string) map[string]string {
	out := map[string]string{}
	for k, v := range series {
		if k != model.MetricName {
			out[k] = v
		}
	}
	for k, v := range rule {
		out[k] = v
	}
	out["alertname"] = title
	return out
}

// seriesLabelsOf undoes instanceLabels for threshold recovery.
func seriesLabelsOf(labels, rule map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range labels {
		if _, ok := rule[k]; ok || k == "alertname" {
			continue
		}
		out[k] = v
	}
	return out
}

// fingerprint identifies an instance: sha256 of its sorted labels and the
// rule's UID.
func fingerprint(labels map[string]string, ruleUID string) string {
	l := copyLabels(labels)
	l["__alert_rule_uid__"] = ruleUID
	sum := sha256.Sum256([]byte(labelKey(l)))
	return hex.EncodeToString(sum[:])
}

var tmplRe = regexp.MustCompile(`\{\{-?\s*(humanize\s+)?(?:\$labels\.([a-zA-Z_][a-zA-Z0-9_]*)|index\s+\$labels\s+"([^"]*)"|(\$value))\s*-?\}\}`)

// expandTemplate fills {{ $labels.x }}, {{ index $labels "x" }} and
// {{ $value }} (optionally humanized) in an annotation.
func expandTemplate(s string, labels map[string]string, value float64) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	return tmplRe.ReplaceAllStringFunc(s, func(t string) string {
		g := tmplRe.FindStringSubmatch(t)
		switch {
		case g[4] != "":
			if g[1] != "" {
				return humanize(value)
			}
			return formatValue(value)
		case g[2] != "":
			return labels[g[2]]
		default:
			return labels[g[3]]
		}
	})
}

func formatValue(v float64) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func humanize(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return formatValue(v)
	}
	abs := math.Abs(v)
	for _, u := range []struct {
		f float64
		s string
	}{{1e12, "T"}, {1e9, "G"}, {1e6, "M"}, {1e3, "k"}} {
		if abs >= u.f {
			return strconv.FormatFloat(v/u.f, 'g', 4, 64) + u.s
		}
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

func levelOf(severity string) string {
	switch severity {
	case "critical", "warning", "info":
		return severity
	}
	return "warning"
}

// alertEvent builds the alert raised for an instance (§3.4): labels as
// label.<name> and annotations as annotation.<name>, which Incidents'
// label matchers address exactly.
func alertEvent(rule *storedRule, fp string, labels map[string]string, value float64) Event {
	details := map[string]string{}
	for k, v := range labels {
		details["label."+k] = v
	}
	summary := ""
	for k, v := range rule.Annotations {
		x := expandTemplate(v, labels, value)
		details["annotation."+k] = x
		if k == "summary" {
			summary = x
		}
	}
	details["rule_uid"] = rule.UID
	details["rule_title"] = rule.Title
	details["generator_url"] = "#observe/rules?uid=" + rule.UID
	details["value"] = formatValue(value)
	msg := rule.Title
	if summary != "" {
		msg += ": " + summary
	}
	return Event{Key: "obs:" + fp, Type: "observability_rule", Level: levelOf(labels["severity"]), Message: msg,
		EnvironmentID: labels[model.Environment], Details: details}
}

// displayValues are the values an instance reports ($value): a threshold
// or classic condition yields 1 or 0, so its input's value is shown
// instead, by series labels.
func displayValues(qs []ruleQuery, cond string, vals map[string]evValue) map[string]float64 {
	src := cond
	for _, q := range qs {
		if q.RefID == cond && q.Expr != nil && q.Expr.Type == "threshold" {
			src = refName(q.Expr.Expression)
		}
	}
	out := map[string]float64{}
	v := vals[src]
	if v.Scalar != nil {
		out[labelKey(map[string]string{})] = *v.Scalar
	}
	for _, s := range v.Series {
		if len(s.V) > 0 {
			out[labelKey(s.Labels)] = s.V[len(s.V)-1]
		}
	}
	return out
}

// execRule runs a rule's queries with its stored scope, then its
// expressions in dependency order.
func (m *Module) execRule(ctx context.Context, qs []ruleQuery, sc ruleScope, now time.Time, loaded map[string]bool) (map[string]evValue, map[string][]model.Frame, error) {
	vals := map[string]evValue{}
	frames := map[string][]model.Frame{}
	refs := map[string][]string{}
	data := map[string]bool{}
	byRef := map[string]ruleQuery{}
	var maxFrom int64 = 600
	for _, q := range qs {
		byRef[q.RefID] = q
		if q.Expr != nil {
			refs[q.RefID] = q.Expr.refs()
			continue
		}
		data[q.RefID] = true
		if q.From > maxFrom {
			maxFrom = q.From
		}
		fs, err := m.runRuleQuery(ctx, q, sc, now)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				err = errors.New("the query took longer than 15 s")
			}
			return nil, frames, fmt.Errorf("%s: %w", q.RefID, err)
		}
		frames[q.RefID] = fs
		vals[q.RefID] = framesToValue(fs, now.Add(-time.Duration(q.To)*time.Second))
	}
	order, err := orderExpressions(refs, data)
	if err != nil {
		return nil, frames, err
	}
	ec := exprContext{From: now.Add(-time.Duration(maxFrom) * time.Second), To: now, Loaded: loaded}
	for _, ref := range order {
		v, err := byRef[ref].Expr.eval(vals, ec)
		if err != nil {
			return nil, frames, fmt.Errorf("%s: %w", ref, err)
		}
		vals[ref] = v
	}
	return vals, frames, nil
}

// runRuleQuery runs one data query without an http.Request: WeManageIt
// sources with the stored scope, external ones only if the editor could
// query them at save time and still can.
func (m *Module) runRuleQuery(ctx context.Context, q ruleQuery, sc ruleScope, now time.Time) ([]model.Frame, error) {
	from := now.Add(-time.Duration(q.From) * time.Second)
	to := now.Add(-time.Duration(q.To) * time.Second)
	src, ok := m.Engine.BuiltinSource(q.UID)
	if !ok {
		if strings.HasPrefix(q.UID, "wmi-") {
			return nil, errors.New("this data source cannot be used in rules")
		}
		if !contains(sc.Sources, q.UID) {
			return nil, errors.New("the data source was not checked when the rule was saved; save the rule again")
		}
		s, err := m.source(ctx, q.UID)
		if err != nil {
			if notFound(err) {
				return nil, errors.New("data source not found")
			}
			return nil, err
		}
		if !m.canQuery(ctx, platform.User{ID: sc.EditorID, Role: sc.EditorRole}, s) {
			return nil, errors.New("the data source is no longer available to the rule's last editor")
		}
		if src, err = m.open(ctx, s); err != nil {
			return nil, err
		}
	}
	var t struct {
		MaxDataPoints int   `json:"maxDataPoints"`
		IntervalMs    int64 `json:"intervalMs"`
	}
	_ = json.Unmarshal(q.Raw, &t)
	sq := sources.Query{RefID: q.RefID, Raw: q.Raw, MaxDataPoints: t.MaxDataPoints, IntervalMs: t.IntervalMs}
	dialect := query.DialectPromQL
	if k, ok := m.kindOf(ctx, q.UID); ok {
		dialect = dialectOf(k.QueryLanguage)
	}

	step := (sources.Request{From: from, To: to}).Step(sq)
	vars := query.Globals(from, to, step, 15*time.Second, "", "")
	raw, err := interpolateJSON(q.Raw, vars, dialect, from, to)
	if err != nil {
		return nil, err
	}
	sq.Raw = raw
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	frames, err := src.Query(c, sources.Request{Queries: []sources.Query{sq}, From: from, To: to, Scope: sc.Metrics, LogScope: sc.Logs, UserID: sc.EditorID})
	if err != nil {
		return nil, sources.Error(err)
	}
	return frames, nil
}

// muted reports whether one of the rule's maintenance windows is on.
// Without the uptime module's tables the rule is never muted.
func (m *Module) muted(ctx context.Context, ids []string, now time.Time) bool {
	if len(ids) == 0 {
		return false
	}
	if MaintenanceActive != nil {
		if on, err := MaintenanceActive(ctx, ids, now); err == nil {
			return on
		}
	}
	var on bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_maintenance WHERE id::text = ANY($1) AND active
		AND (strategy='manual' OR (strategy='single' AND starts <= $2 AND (ends IS NULL OR ends > $2))))`, ids, now).Scan(&on)
	return err == nil && on
}

type instUpdate struct {
	fp      string
	prev    instState
	next    instState
	outcome string
	seen    bool
}

// evalRule evaluates one rule at now and applies the result.
func (m *Module) evalRule(ctx context.Context, rule *storedRule, sils []silenceMatcher, now time.Time) error {
	started := time.Now()
	if rule.Kind == "record" {
		err := m.evalRecording(ctx, rule, now)
		m.finishEval(ctx, rule, started, now, err, false)
		return err
	}
	prior, err := m.loadStates(ctx, rule.id)
	if err != nil {
		return err
	}
	loaded := map[string]bool{}
	for _, p := range prior {
		if isFiring(p.State) {
			loaded[labelKey(seriesLabelsOf(p.Labels, rule.Labels))] = true
		}
	}
	vals, _, evalErr := m.execRule(ctx, rule.queries, rule.scope, now, loaded)
	updates := map[string]*instUpdate{}
	ruleLevel := func(outcome string) {
		if len(prior) == 0 {
			labels := instanceLabels(nil, rule.Labels, rule.Title)
			fp := fingerprint(labels, rule.UID)
			updates[fp] = &instUpdate{fp: fp, prev: instState{Labels: labels}, outcome: outcome, seen: true}
			updates[fp].prev.Value = math.NaN()
			return
		}
		for fp, p := range prior {
			updates[fp] = &instUpdate{fp: fp, prev: p, outcome: outcome, seen: true}
		}
	}
	values := map[string]float64{}
	if evalErr != nil {
		ruleLevel(execErrOutcome(rule.ExecErrState))
	} else {
		presence := rule.ConditionMode == "presence"
		insts := conditionInstances(vals[rule.Condition], presence)
		shown := displayValues(rule.queries, rule.Condition, vals)
		if len(insts) == 0 && !presence {
			ruleLevel(noDataOutcome(rule.NoDataState))
		} else {
			for _, ci := range insts {
				if v, ok := shown[labelKey(ci.Labels)]; ok {
					ci.Value = v
				}
				labels := instanceLabels(ci.Labels, rule.Labels, rule.Title)
				fp := fingerprint(labels, rule.UID)
				p, ok := prior[fp]
				if !ok {
					p = instState{Labels: labels}
				}
				p.Labels = labels
				oc := "normal"
				if ci.Firing {
					oc = "alerting"
				}
				updates[fp] = &instUpdate{fp: fp, prev: p, outcome: oc, seen: true}
				values[fp] = ci.Value
			}
			for fp, p := range prior {
				if _, ok := updates[fp]; !ok {
					updates[fp] = &instUpdate{fp: fp, prev: p, outcome: "normal"}
				}
			}
		}
	}
	params := stateParams{For: time.Duration(rule.For) * time.Second, KeepFiring: time.Duration(rule.KeepFiringFor) * time.Second}
	isMuted := m.muted(ctx, rule.MuteWindows, now)
	for fp, u := range updates {
		u.next = nextState(u.prev, u.outcome, params, now)
		if v, ok := values[fp]; ok {
			u.next.Value = v
		} else if u.outcome != "keep" && u.outcome != "normal" {
			u.next.Value = math.NaN()
		}
		silenced := isMuted || silencedBy(sils, u.next.Labels, rule.Group.FolderID)
		// Notification policies choose the Alerters; when every policy that
		// takes the instance is muted by its time intervals, it waits as
		// under a silence (notifypolicy.go).
		var route []string
		if isFiring(u.next.State) && !u.next.Raised && !silenced {
			var held bool
			route, held = m.routeAlert(ctx, u.next.Labels, now)
			silenced = held
		}
		u.next.Silenced = silenced
		switch {
		case isFiring(u.next.State) && !u.next.Raised && !silenced:
			if m.Raise != nil {
				ev := alertEvent(rule, fp, u.next.Labels, u.next.Value)
				ev.Route = route
				if rule.SLOID != "" {
					m.sloEvent(ctx, rule.SLOID, &ev)
				}
				if err := m.Raise(ctx, ev); err == nil {
					u.next.Raised = true
				}
			}
		case !isFiring(u.next.State) && u.next.Raised:
			// Resolve what was raised, even when a silence now matches:
			// an alert must not stay open after its instance recovered.
			if m.Resolve != nil {
				if err := m.Resolve(ctx, "obs:"+fp, "Resolved: "+rule.Title); err == nil {
					u.next.Raised = false
				}
			} else {
				u.next.Raised = false
			}
		}
	}
	changed, err := m.saveStates(ctx, rule.id, updates, now)
	if err != nil {
		return err
	}
	m.finishEval(ctx, rule, started, now, evalErr, changed)
	return evalErr
}

// finishEval records an evaluation. When an instance's state changed
// (changed) or the rule's error did, open views are told, throttled: rule
// lists show the counts, the rule its instances and history, an SLO its
// burn.
func (m *Module) finishEval(ctx context.Context, rule *storedRule, started, now time.Time, err error, changed bool) {
	msg := ""
	if err != nil {
		msg = err.Error()
		if len(msg) > 1000 {
			msg = msg[:1000]
		}
	}
	_, _ = m.DB.Exec(ctx, `UPDATE obs_rules SET last_eval=$2, last_error=$3, last_duration_ms=$4 WHERE id::text=$1`,
		rule.id, now, msg, int(time.Since(started).Milliseconds()))
	if changed || msg != rule.LastError {
		rule.LastError = msg
		m.publishSoon("/observe/rules/" + rule.UID)
		if rule.SLOID != "" {
			m.publishSoon("/observe/slos/" + rule.SLOID)
		}
	}
}

func (m *Module) loadStates(ctx context.Context, ruleID string) (map[string]instState, error) {
	rows, err := m.DB.Query(ctx, `SELECT fingerprint, labels, state, value, started_at, firing_at, silenced, raised FROM obs_rule_state WHERE rule_id::text=$1`, ruleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]instState{}
	for rows.Next() {
		var fp string
		var s instState
		var labels []byte
		var v *float64
		if err := rows.Scan(&fp, &labels, &s.State, &v, &s.StartedAt, &s.FiringAt, &s.Silenced, &s.Raised); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(labels, &s.Labels)
		s.Value = math.NaN()
		if v != nil {
			s.Value = *v
		}
		out[fp] = s
	}
	return out, rows.Err()
}

func dbValue(v float64) any {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return v
}

// saveStates writes instances and history in one transaction. Normal
// instances that are gone from the results are dropped. changed reports
// whether any instance appeared, went, or changed state or silencing.
func (m *Module) saveStates(ctx context.Context, ruleID string, updates map[string]*instUpdate, now time.Time) (changed bool, err error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	for fp, u := range updates {
		labels, _ := json.Marshal(u.next.Labels)
		prevState := u.prev.State
		if prevState == "" {
			prevState = "normal"
		}
		if prevState != u.next.State || u.prev.Silenced != u.next.Silenced {
			changed = true
		}
		if prevState != u.next.State {
			if _, err := tx.Exec(ctx, `INSERT INTO obs_rule_history(rule_id, fingerprint, labels, from_state, to_state, value, at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
				ruleID, fp, labels, prevState, u.next.State, dbValue(u.next.Value), now); err != nil {
				return false, err
			}
		}
		if u.next.State == "normal" && !u.seen && !u.next.Raised {
			changed = changed || u.prev.State != ""
			if _, err := tx.Exec(ctx, `DELETE FROM obs_rule_state WHERE rule_id=$1 AND fingerprint=$2`, ruleID, fp); err != nil {
				return false, err
			}
			continue
		}
		started := u.next.StartedAt
		if started.IsZero() {
			started = now
		}
		if _, err := tx.Exec(ctx, `INSERT INTO obs_rule_state(rule_id, fingerprint, state, labels, value, started_at, firing_at, last_eval, silenced, raised)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(rule_id, fingerprint) DO UPDATE SET state=$3, labels=$4, value=$5, started_at=$6, firing_at=$7,
			last_eval=$8, silenced=$9, raised=$10`, ruleID, fp, u.next.State, labels, dbValue(u.next.Value), started, u.next.FiringAt, now,
			u.next.Silenced, u.next.Raised); err != nil {
			return false, err
		}
		changed = changed || u.prev.State == ""
	}
	return changed, tx.Commit(ctx)
}

// evalRecording writes a recording rule's result as metric record.metric,
// under the environment and tenant of each result series.
func (m *Module) evalRecording(ctx context.Context, rule *storedRule, now time.Time) error {
	if rule.Record == nil {
		return errors.New("the recording rule has no output")
	}
	vals, _, err := m.execRule(ctx, rule.queries, rule.scope, now, nil)
	if err != nil {
		return err
	}
	type senderKey struct{ env, tenant string }
	batches := map[senderKey][]model.Series{}
	add := func(ls map[string]string, v float64) {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return
		}
		out := map[string]string{}
		for k, x := range ls {
			out[k] = x
		}
		for k, x := range rule.Labels {
			out[k] = x
		}
		out[model.MetricName] = rule.Record.Metric
		key := senderKey{out[model.Environment], out[model.Tenant]}
		batches[key] = append(batches[key], model.Series{Labels: model.FromMap(out), Samples: []model.Sample{{T: now.UnixMilli(), V: v}}})
	}
	v := vals[rule.Record.From]
	if v.Scalar != nil {
		add(nil, *v.Scalar)
	}
	for _, s := range v.Series {
		for i := len(s.V) - 1; i >= 0; i-- {
			if !math.IsNaN(s.V[i]) {
				add(s.Labels, s.V[i])
				break
			}
		}
	}
	for k, ss := range batches {
		if err := m.write(ctx, ingest.Sender{Source: "recording", Environment: k.env, Tenant: k.tenant}, ingest.Batch{Series: ss}); err != nil {
			return err
		}
	}
	return nil
}
