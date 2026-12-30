package incidents

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// QueueAlert is the alerts module's OnChange hook: it records the change
// in the alert's own transaction, and rules run later in the background,
// so a slow rule never blocks an alert. Incidents' own alert, that nobody
// could be paged for one, is left out: a rule for critical alerts would open
// an incident about it, which nobody can be paged for either, and so on.
func (m *Module) QueueAlert(ctx context.Context, tx pgx.Tx, id int64, event string) error {
	// The level is kept as it was now: by the time the signal is handled
	// the alert may have changed again.
	_, err := tx.Exec(ctx, `INSERT INTO incident_signal_queue(kind,ref,event,level) SELECT 'alert',$1,$2,level FROM alerts WHERE id=$3 AND type<>$4`, strconv.FormatInt(id, 10), event, id, alerts.IncidentUnrouted)
	if err == nil {
		m.signal()
	}
	return err
}

// queue records a signal from another source.
func (m *Module) queue(ctx context.Context, kind, ref, event string) error {
	_, err := m.DB.Exec(ctx, `INSERT INTO incident_signal_queue(kind,ref,event) VALUES($1,$2,$3)`, kind, ref, event)
	if err == nil {
		m.signal()
	}
	return err
}

// ProcessSignals handles queued signals, oldest first, sharing the work
// between Cores.
func (m *Module) ProcessSignals(ctx context.Context) error {
	for n := 0; n < 20; n++ {
		done, err := m.processOne(ctx)
		if err != nil || !done {
			return err
		}
	}
	return nil
}

func (m *Module) processOne(ctx context.Context) (bool, error) {
	ctx, p := withPending(ctx)
	defer m.fire(context.WithoutCancel(ctx), p)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var id int64
	var kind, ref, event, level string
	var attempts int
	err = tx.QueryRow(ctx, `SELECT id,kind,ref,event,level,attempts FROM incident_signal_queue WHERE next_attempt<=now() ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &kind, &ref, &event, &level, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Each signal is handled in its own savepoint, so a failing one is
	// retried later without holding up the rest.
	inner, err := tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	herr := m.handle(ctx, inner, kind, ref, event, level)
	if herr == nil {
		herr = inner.Commit(ctx)
	} else {
		_ = inner.Rollback(ctx)
	}
	if herr != nil {
		p.reset()
		slog.WarnContext(ctx, "Incidents: signal failed, retrying later", "kind", kind, "ref", ref, "event", event, "attempts", attempts, "error", herr)
		if attempts >= 7 {
			_, err = tx.Exec(ctx, `DELETE FROM incident_signal_queue WHERE id=$1`, id)
		} else {
			_, err = tx.Exec(ctx, `UPDATE incident_signal_queue SET attempts=attempts+1,last_error=$2,next_attempt=now()+make_interval(secs=>$3) WHERE id=$1`, id, herr.Error(), 15<<attempts)
		}
	} else {
		_, err = tx.Exec(ctx, `DELETE FROM incident_signal_queue WHERE id=$1`, id)
	}
	if err != nil {
		p.reset()
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		p.reset()
		return false, err
	}
	return true, nil
}

func (m *Module) handle(ctx context.Context, tx pgx.Tx, kind, ref, event, level string) error {
	switch kind {
	case "alert":
		id, _ := strconv.ParseInt(ref, 10, 64)
		s, _, err := m.alertSignal(ctx, tx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // pruned meanwhile
		}
		if err != nil {
			return err
		}
		if level != "" {
			s.Level = level
		}
		if event == "resolve" {
			return m.signalResolved(ctx, tx, "alert_id", id)
		}
		if event == "escalate" {
			var incident string
			if tx.QueryRow(ctx, `SELECT incident_id::text FROM incident_signals WHERE alert_id=$1`, id).Scan(&incident) == nil {
				return m.raiseSeverity(ctx, tx, incident, severityOf(s.Level), "Alert level rose to "+s.Level+": "+s.Title)
			}
		}
		_, err = m.observe(ctx, tx, s)
		return err
	case "event":
		return m.handleInbound(ctx, tx, ref)
	case "execution":
		s, err := m.executionSignal(ctx, tx, ref)
		if err != nil || s.Source == "" {
			return err
		}
		_, err = m.observe(ctx, tx, s)
		return err
	case "vulnerability":
		s, err := m.findingSignal(ctx, tx, ref)
		if err != nil || s.Source == "" {
			return err
		}
		_, err = m.observe(ctx, tx, s)
		return err
	}
	return nil
}

// alertResources maps an alert's resource to permission kinds.
func alertResources(envID, env, kind, id, name string) []Resource {
	out := []Resource{}
	if envID != "" {
		out = append(out, Resource{Kind: "server", ID: envID, Name: env, EnvironmentID: envID})
	}
	switch kind {
	case "stack", "swarm":
		out = append(out, Resource{Kind: kind, ID: id, Name: name, EnvironmentID: envID})
	case "monitor":
		out = append(out, Resource{Kind: "uptime-monitor", ID: id, Name: name})
	case "service":
		out = append(out, Resource{Kind: "service", ID: id, Name: name})
	case "container":
		if envID != "" {
			out[0].Name = env
		}
		out = append(out, Resource{Kind: "container", ID: id, Name: name, EnvironmentID: envID})
	}
	return out
}

func (m *Module) alertSignal(ctx context.Context, tx pgx.Tx, id int64) (Signal, bool, error) {
	s := Signal{Source: "alert", AlertID: id}
	var envID, kind, rid, name string
	var resolved *time.Time
	err := tx.QueryRow(ctx, `SELECT a.key,a.type,a.level,a.title,a.message,COALESCE(a.environment_id::text,''),COALESCE(e.name,''),a.resource_kind,a.resource_id,a.resource_name,a.details,a.tags,a.resolved_at
 FROM alerts a LEFT JOIN environments e ON e.id=a.environment_id WHERE a.id=$1`, id).
		Scan(&s.Key, &s.Type, &s.Level, &s.Title, &s.Message, &envID, &s.Environment, &kind, &rid, &name, &s.Details, &s.MonitorTags, &resolved)
	if err != nil {
		return s, false, err
	}
	if s.Details == nil {
		s.Details = map[string]string{}
	}
	s.EnvironmentID = envID
	s.Resources = alertResources(envID, s.Environment, kind, rid, name)
	m.resolveAssets(ctx, &s)
	return s, resolved != nil, nil
}

// assetKey is a resource's inventory key.
func assetKey(r Resource) string {
	switch r.Kind {
	case "server":
		return "server:" + r.ID
	case "stack":
		return "stack:" + r.ID
	case "swarm":
		return "swarm:" + r.ID
	case "uptime-monitor":
		return "uptime-monitor:" + r.ID
	case "container":
		return "container:" + r.ID
	case "backup-policy":
		return "backup-policy:" + r.ID
	case "service":
		// An SLO's service, by its inventory ID.
		return r.ID
	}
	return ""
}

// resolveAssets fills in the inventory assets of a signal's resources.
func (m *Module) resolveAssets(ctx context.Context, s *Signal) {
	if m.Assets == nil || inTenant(ctx) {
		return
	}
	keys := []string{}
	for _, r := range s.Resources {
		if k := assetKey(r); k != "" {
			keys = append(keys, k)
		}
	}
	found, err := m.Assets(ctx, keys)
	if err != nil {
		return
	}
	s.Assets = found
	for i, r := range s.Resources {
		if a, ok := found[assetKey(r)]; ok {
			s.Resources[i].AssetID = a.ID
		}
	}
}

// observe applies the rules to a signal and opens, joins, reopens or
// suppresses an incident. It returns the incident's ID, or "" when the
// signal was ignored or matched no rule.
func (m *Module) observe(ctx context.Context, tx pgx.Tx, s Signal) (string, error) {
	rules, err := m.rules(ctx, tx)
	if err != nil {
		return "", err
	}
	applied := decide(rules, s)
	if len(applied) == 0 {
		if s.Source == "compliance" || s.Source == "event" {
			// Compliance and integrations ask for an incident directly;
			// rules only route or suppress them.
			return m.openOrJoin(ctx, tx, s, Rule{Action: "incident", AutoResolve: s.Source == "event"})
		}
		return "", nil
	}
	rule := applied[len(applied)-1]
	switch rule.Action {
	case "ignore":
		return "", nil
	}
	// Earlier non-stopping rules contribute what the last one leaves empty.
	for _, r := range applied[:len(applied)-1] {
		if rule.Severity == 0 {
			rule.Severity = r.Severity
		}
		if rule.EscalationPolicyID == "" {
			rule.EscalationPolicyID = r.EscalationPolicyID
		}
		if rule.AssetID == "" {
			rule.AssetID = r.AssetID
		}
	}
	return m.openOrJoin(ctx, tx, s, rule)
}

// Request opens an incident directly (by hand, compliance, agents).
type Request struct {
	Title, Summary     string
	Severity           int
	Source             string
	DedupKey           string
	Resources          []Resource
	AssetIDs           []string
	Details            map[string]string
	EscalationPolicyID string
	WorkspaceID        string
	Actor              Actor
	Responders         []ResponderInput
}

// openOrJoin is the core of §4.3: dedup, reopen, time-window grouping,
// then a new incident.
func (m *Module) openOrJoin(ctx context.Context, tx pgx.Tx, s Signal, rule Rule) (string, error) {
	set, err := m.settings(ctx, tx)
	if err != nil {
		return "", err
	}
	key := ""
	if rule.GroupKey != "" {
		key = s.Source + ":" + render(rule.GroupKey, s)
	} else if s.Key != "" {
		key = s.Source + ":" + s.Key
	}
	how := "dedup"
	if key != "" {
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.incidents:' || $1))`, key); err != nil {
			return "", err
		}
		var id string
		err = tx.QueryRow(ctx, `SELECT id::text FROM incidents WHERE dedup_key=$1 AND state<>'resolved'`, key).Scan(&id)
		if err == nil {
			return id, m.join(ctx, tx, id, s, how)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		// Reopen: the key's incident resolved within the reopen window.
		if set.ReopenMinutes > 0 {
			err = tx.QueryRow(ctx, `SELECT id::text FROM incidents WHERE dedup_key=$1 AND state='resolved' AND merged_into IS NULL AND resolved_at>now()-make_interval(mins=>$2) ORDER BY resolved_at DESC LIMIT 1`,
				key, set.ReopenMinutes).Scan(&id)
			if err == nil {
				if err = m.reopen(ctx, tx, id, system, "Reopened: "+s.Title); err != nil {
					return "", err
				}
				return id, m.join(ctx, tx, id, s, how)
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return "", err
			}
		}
	}
	// Time window: an open incident on the same service asset, opened
	// within the window, takes the signal.
	window := set.GroupMinutes
	if rule.GroupMinutes != nil {
		window = *rule.GroupMinutes
	}
	if window > 0 {
		assets := serviceAssets(s)
		if len(assets) > 0 {
			var id string
			err = tx.QueryRow(ctx, `SELECT i.id::text FROM incidents i JOIN incident_resources r ON r.incident_id=i.id
 WHERE i.state<>'resolved' AND r.asset_id::text=ANY($1) AND i.triggered_at>now()-make_interval(mins=>$2) ORDER BY i.triggered_at DESC LIMIT 1`, assets, window).Scan(&id)
			if err == nil {
				return id, m.join(ctx, tx, id, s, "group")
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return "", err
			}
		}
	}
	severity := rule.Severity
	if severity == 0 {
		severity = s.Severity
	}
	if severity == 0 {
		severity = m.assetSeverity(ctx, tx, s)
	}
	if severity == 0 {
		severity = severityOf(s.Level)
		if s.Source == "execution" {
			severity = 3
		}
	}
	title := s.Title
	if rule.Title != "" {
		if t := render(rule.Title, s); strings.TrimSpace(t) != "" {
			title = t
		}
	}
	policy := rule.EscalationPolicyID
	if policy == "" {
		policy = m.assetPolicy(ctx, tx, s)
	}
	q := Request{Title: title, Summary: s.Message, Severity: severity, Source: s.Source, DedupKey: key, Resources: s.Resources,
		Details: s.Details, EscalationPolicyID: policy, WorkspaceID: s.Workspace, Actor: system}
	suppressed := ""
	if rule.Action == "suppress" {
		suppressed = "rule"
	}
	id, err := m.insert(ctx, tx, q, rule, suppressed, s.Integration)
	if err != nil {
		return "", err
	}
	return id, m.join(ctx, tx, id, s, "rule")
}

// serviceAssets are the asset IDs a signal resolved to.
func serviceAssets(s Signal) []string {
	out := []string{}
	for _, r := range s.Resources {
		if r.AssetID != "" {
			out = append(out, r.AssetID)
		}
	}
	return out
}

func (m *Module) assetSeverity(ctx context.Context, tx pgx.Tx, s Signal) int {
	ids := serviceAssets(s)
	if len(ids) == 0 {
		return 0
	}
	var sev int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(min(default_severity),0) FROM incident_asset_settings WHERE asset_id::text=ANY($1)`, ids).Scan(&sev)
	return sev
}

// assetPolicy is the escalation policy of the signal's assets, services
// first, then of the owner team when it has exactly one.
func (m *Module) assetPolicy(ctx context.Context, tx pgx.Tx, s Signal) string {
	ids := serviceAssets(s)
	if len(ids) > 0 {
		var policy string
		if tx.QueryRow(ctx, `SELECT escalation_policy_id::text FROM incident_asset_settings WHERE asset_id::text=ANY($1) AND escalation_policy_id IS NOT NULL LIMIT 1`, ids).Scan(&policy) == nil {
			return policy
		}
	}
	for _, a := range s.Assets {
		if a.OwnerGroup == "" {
			continue
		}
		var policy string
		if tx.QueryRow(ctx, `SELECT min(id::text) FROM escalation_policies WHERE team_id::text=$1 HAVING count(*)=1`, a.OwnerGroup).Scan(&policy) == nil && policy != "" {
			return policy
		}
	}
	return ""
}

// insert creates an incident and its resources.
func (m *Module) insert(ctx context.Context, tx pgx.Tx, q Request, rule Rule, suppressed, integration string) (string, error) {
	id := newID()
	if q.Severity < 1 || q.Severity > 4 {
		q.Severity = 3
	}
	title := strings.TrimSpace(q.Title)
	if title == "" {
		title = "Untitled incident"
	}
	if len(title) > 200 {
		title = title[:200]
	}
	var window string
	if suppressed == "" {
		if w, ok := m.maintenance(ctx, q.Resources, rule.ID); ok {
			suppressed, window = "maintenance", w.ID
		}
	}
	var next any
	if q.EscalationPolicyID != "" && suppressed == "" {
		next = m.now()
	}
	var created any
	if q.Actor.Kind == "user" {
		created = q.Actor.ID
	}
	_, err := tx.Exec(ctx, `INSERT INTO incidents(id,title,summary,severity,urgency,source,dedup_key,rule_id,integration_id,auto_resolve,escalation_policy_id,next_escalation_at,
 suppressed,suppressed_window,workspace_id,created_by,created_by_name,triggered_at,last_signal_at,signal_count)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$18,0)`,
		id, title, q.Summary, q.Severity, urgencyOf(q.Severity), q.Source, q.DedupKey, nullID(rule.ID), nullID(integration), rule.AutoResolve, nullID(q.EscalationPolicyID), next,
		suppressed, nullID(window), nullID(q.WorkspaceID), created, q.Actor.Name, m.now())
	if err != nil {
		return "", err
	}
	if err = addResources(ctx, tx, id, q.Resources); err != nil {
		return "", err
	}
	data := map[string]any{"severity": q.Severity, "source": q.Source}
	if rule.ID != "" {
		data["rule"] = rule.Name
	}
	if _, err = addEvent(ctx, tx, id, "state", q.Actor, "", map[string]any{"to": "triggered", "severity": q.Severity, "source": q.Source, "rule": rule.Name}); err != nil {
		return "", err
	}
	switch suppressed {
	case "maintenance":
		_, err = addEvent(ctx, tx, id, "suppressed", system, "", map[string]any{"reason": "maintenance", "window": window})
	case "rule":
		_, err = addEvent(ctx, tx, id, "suppressed", system, "", map[string]any{"reason": "rule", "rule": rule.Name})
	}
	if err != nil {
		return "", err
	}
	if q.EscalationPolicyID == "" && suppressed == "" {
		_, err = addEvent(ctx, tx, id, "page", system, "", map[string]any{"note": "Not paged: no escalation policy"})
	}
	m.afterCommit(ctx, "incident.triggered", id)
	return id, err
}

func addResources(ctx context.Context, tx pgx.Tx, id string, list []Resource) error {
	for _, r := range list {
		if r.Kind == "" || r.ID == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO incident_resources(incident_id,kind,resource_id,name,environment_id,asset_id) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(incident_id,kind,resource_id) DO UPDATE SET name=EXCLUDED.name,asset_id=COALESCE(EXCLUDED.asset_id,incident_resources.asset_id)`,
			id, r.Kind, r.ID, r.Name, nullID(r.EnvironmentID), nullID(r.AssetID)); err != nil {
			return err
		}
	}
	return nil
}

// join attaches a signal to an incident.
func (m *Module) join(ctx context.Context, tx pgx.Tx, id string, s Signal, how string) error {
	if s.AlertID != 0 {
		var existing string
		if tx.QueryRow(ctx, `SELECT incident_id::text FROM incident_signals WHERE alert_id=$1`, s.AlertID).Scan(&existing) == nil {
			return nil
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO incident_signals(incident_id,alert_id,job_id,finding_id,event_id,how,title) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id, nullInt(s.AlertID), nullID(s.JobID), nullID(s.FindingID), nullInt(s.EventID), how, s.Title); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE incidents SET signal_count=signal_count+1,last_signal_at=now(),updated_at=now() WHERE id=$1`, id); err != nil {
		return err
	}
	if err := addResources(ctx, tx, id, s.Resources); err != nil {
		return err
	}
	if how != "rule" {
		_, err := addEvent(ctx, tx, id, "signal", system, "", map[string]any{"how": how, "title": s.Title, "source": s.Source, "alertId": s.AlertID})
		return err
	}
	return nil
}

// signalResolved auto-resolves an incident when every alert attached to
// it has resolved and its rule asks for that.
func (m *Module) signalResolved(ctx context.Context, tx pgx.Tx, column string, id int64) error {
	var incident string
	var auto bool
	var state string
	err := tx.QueryRow(ctx, `SELECT i.id::text,i.auto_resolve,i.state FROM incident_signals s JOIN incidents i ON i.id=s.incident_id WHERE s.`+column+`=$1`, id).Scan(&incident, &auto, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = addEvent(ctx, tx, incident, "signal", system, "", map[string]any{"how": "resolved", "alertId": id}); err != nil {
		return err
	}
	if !auto || state == "resolved" {
		return nil
	}
	var open bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_signals s JOIN alerts a ON a.id=s.alert_id WHERE s.incident_id=$1 AND a.resolved_at IS NULL)`, incident).Scan(&open); err != nil || open {
		return err
	}
	return m.transition(ctx, tx, incident, "resolved", system, "Every alert resolved", "signals")
}

// raiseSeverity raises an incident's severity (lower number), never
// lowers it.
func (m *Module) raiseSeverity(ctx context.Context, tx pgx.Tx, id string, severity int, why string) error {
	tag, err := tx.Exec(ctx, `UPDATE incidents SET severity=$2,urgency=$3,version=version+1,updated_at=now() WHERE id=$1 AND severity>$2 AND state<>'resolved'`, id, severity, urgencyOf(severity))
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	_, err = addEvent(ctx, tx, id, "severity", system, why, map[string]any{"to": severity})
	return err
}

// maintenance reports a window that suppresses paging for these
// resources or this rule.
func (m *Module) maintenance(ctx context.Context, resources []Resource, rule string) (Window, bool) {
	if m.Windows == nil || inTenant(ctx) {
		return Window{}, false
	}
	list, err := m.Windows(ctx, m.now())
	if err != nil {
		return Window{}, false
	}
	for _, w := range list {
		if !w.SuppressPaging {
			continue
		}
		for _, t := range w.Targets {
			if t.Kind == "incident_rule" && t.ID == rule && rule != "" {
				return w, true
			}
			for _, r := range resources {
				if (t.Kind == r.Kind && t.ID == r.ID) || (t.Kind == "service" && t.ID == r.AssetID && r.AssetID != "") || (t.Kind == "server" && t.ID == r.EnvironmentID) {
					return w, true
				}
			}
		}
		for _, id := range w.Monitors {
			for _, r := range resources {
				if r.Kind == "uptime-monitor" && r.ID == id {
					return w, true
				}
			}
		}
	}
	return Window{}, false
}

func nullID(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

func newID() string { return platform.ID() }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

var _ = fmt.Sprintf
