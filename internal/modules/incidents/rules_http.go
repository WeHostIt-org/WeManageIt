package incidents

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

func (m *Module) listRules(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	list, err := m.rules(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load incident rules")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveRule(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	var in Rule
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if inTenant(r.Context()) && (in.Source != "event" || in.AssetID != "") {
		platform.Error(w, 400, "Rules in a tenant are about events from its integrations")
		return
	}
	id := r.PathValue("id")
	ctx := r.Context()
	conditions := in.Conditions
	var before *Rule
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var err error
		if id == "" {
			id = newID()
			_, err = tx.Exec(ctx, `INSERT INTO incident_rules(id,name,position,enabled,source,conditions,action,severity,asset_id,escalation_policy_id,group_key,group_minutes,title,auto_resolve,stop,created_by)
 VALUES($1,$2,(SELECT COALESCE(max(position),0)+1 FROM incident_rules),$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
				id, in.Name, in.Enabled, in.Source, conditions, in.Action, nullSeverity(in.Severity), nullID(in.AssetID), nullID(in.EscalationPolicyID), in.GroupKey, in.GroupMinutes,
				in.Title, in.AutoResolve, in.Stop, platform.CurrentUser(r).ID)
		} else {
			old, e := scanRule(tx.QueryRow(ctx, `SELECT `+ruleColumns+` FROM incident_rules WHERE id::text=$1 FOR UPDATE`, id))
			if e != nil {
				return httpError{404, "Rule not found"}
			}
			before = &old
			if old.Version != in.Version {
				return httpError{409, "The rule changed since you loaded it"}
			}
			_, err = tx.Exec(ctx, `UPDATE incident_rules SET name=$2,enabled=$3,source=$4,conditions=$5,action=$6,severity=$7,asset_id=$8,escalation_policy_id=$9,group_key=$10,
 group_minutes=$11,title=$12,auto_resolve=$13,stop=$14,version=version+1,updated_at=now() WHERE id::text=$1`,
				id, in.Name, in.Enabled, in.Source, conditions, in.Action, nullSeverity(in.Severity), nullID(in.AssetID), nullID(in.EscalationPolicyID), in.GroupKey, in.GroupMinutes,
				in.Title, in.AutoResolve, in.Stop)
		}
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return httpError{409, "A rule with that name exists"}
			}
			return err
		}
		action := "incident.rule.update"
		if before == nil {
			action = "incident.rule.create"
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", before, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	out, err := scanRule(m.DB.QueryRow(ctx, `SELECT `+ruleColumns+` FROM incident_rules WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 500, "Could not read the rule")
		return
	}
	status := 200
	if before == nil {
		status = 201
	}
	platform.JSON(w, status, out)
}

func nullSeverity(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func (m *Module) deleteRule(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		old, err := scanRule(tx.QueryRow(r.Context(), `SELECT `+ruleColumns+` FROM incident_rules WHERE id::text=$1 FOR UPDATE`, r.PathValue("id")))
		if err != nil {
			return httpError{404, "Rule not found"}
		}
		if in.Version != 0 && in.Version != old.Version {
			return httpError{409, "The rule changed since you loaded it"}
		}
		if _, err = tx.Exec(r.Context(), `DELETE FROM incident_rules WHERE id=$1`, old.ID); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "incident.rule.delete", old.ID, "success", old, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// IDList is a list of IDs, such as rules in their new order.
type IDList struct {
	IDs []string `json:"ids"`
}

func (m *Module) reorderRules(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	var in IDList
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM incident_rules`).Scan(&count); err != nil {
			return err
		}
		if count != len(in.IDs) {
			return httpError{400, "Send every rule's ID, in the new order"}
		}
		for n, id := range in.IDs {
			tag, err := tx.Exec(ctx, `UPDATE incident_rules SET position=$2 WHERE id::text=$1`, id, n+1)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return httpError{400, "Unknown rule " + id}
			}
		}
		return platform.AuditTx(ctx, tx, r, "incident.rule.reorder", "", "success", nil, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	list, _ := m.rules(ctx, m.DB)
	platform.JSON(w, 200, list)
}

// RuleTest asks which rule a recent alert or a sample signal matches.
type RuleTest struct {
	AlertID int64             `json:"alertId"`
	Source  string            `json:"source"`
	Type    string            `json:"type"`
	Level   string            `json:"level"`
	Title   string            `json:"title"`
	Details map[string]string `json:"details"`
}

// RuleTestResult is what the rules would do; nothing is changed.
type RuleTestResult struct {
	Matched    *Rule  `json:"matched"`
	Action     string `json:"action"`
	Severity   int    `json:"severity"`
	Title      string `json:"title"`
	DedupKey   string `json:"dedupKey"`
	JoinNumber int64  `json:"joinNumber,omitempty"`
	PolicyID   string `json:"escalationPolicyId,omitempty"`
}

func (m *Module) testRules(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	var in RuleTest
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var s Signal
	if in.AlertID != 0 {
		tx, err := m.DB.Begin(ctx)
		if err != nil {
			platform.Error(w, 500, "Could not test the rules")
			return
		}
		s, _, err = m.alertSignal(ctx, tx, in.AlertID)
		_ = tx.Rollback(ctx)
		if err != nil {
			platform.Error(w, 404, "Alert not found")
			return
		}
	} else {
		if in.Source == "" {
			in.Source = "alert"
		}
		s = Signal{Source: in.Source, Type: in.Type, Level: in.Level, Title: in.Title, Details: in.Details, Key: "test"}
		if s.Details == nil {
			s.Details = map[string]string{}
		}
	}
	rules, err := m.rules(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load incident rules")
		return
	}
	out := RuleTestResult{Action: "none"}
	applied := decide(rules, s)
	if len(applied) > 0 {
		rule := applied[len(applied)-1]
		out.Matched, out.Action, out.Severity, out.PolicyID = &rule, rule.Action, rule.Severity, rule.EscalationPolicyID
		if out.Severity == 0 {
			out.Severity = severityOf(s.Level)
		}
		out.Title = s.Title
		if rule.Title != "" {
			out.Title = render(rule.Title, s)
		}
		out.DedupKey = s.Source + ":" + s.Key
		if rule.GroupKey != "" {
			out.DedupKey = s.Source + ":" + render(rule.GroupKey, s)
		}
		_ = m.DB.QueryRow(ctx, `SELECT number FROM incidents WHERE dedup_key=$1 AND state<>'resolved'`, out.DedupKey).Scan(&out.JoinNumber)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	s, err := m.settings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load incident settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.GroupMinutes < 0 || in.GroupMinutes > 1440 || in.ReopenMinutes < 0 || in.ReopenMinutes > 1440 || in.LinkHours < 1 || in.LinkHours > 168 || in.RetentionDays < 90 || in.RetentionDays > 3650 {
		platform.Error(w, 400, "groupMinutes and reopenMinutes are 0–1440, linkHours 1–168 and retentionDays 90–3650")
		return
	}
	if in.PushConfirmSeconds < 0 || in.PushConfirmSeconds > 900 || (in.PushConfirmSeconds > 0 && in.PushConfirmSeconds < 15) {
		platform.Error(w, 400, "pushConfirmSeconds is 15–900, or 0 to not wait for a confirmation")
		return
	}
	if err := in.checkOffice(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.PrivateHosts == nil {
		in.PrivateHosts = []string{}
	}
	if inTenant(r.Context()) && len(in.PrivateHosts) > 0 {
		platform.Error(w, 400, "Pages from a tenant go to public addresses only")
		return
	}
	if in.PrivateHosts == nil {
		in.PrivateHosts = []string{}
	}
	if len(in.PrivateHosts) > 20 {
		platform.Error(w, 400, "At most 20 private hosts")
		return
	}
	for i, h := range in.PrivateHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" || len(h) > 253 || strings.ContainsAny(h, "/:@ ") {
			platform.Error(w, 400, "privateHosts are host names or addresses, without ports or paths")
			return
		}
		in.PrivateHosts[i] = h
	}
	ctx := r.Context()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		before, err := m.settings(ctx, tx)
		if err != nil {
			return err
		}
		if before.Version != in.Version {
			return httpError{409, "The settings changed since you loaded them"}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO incident_settings(id,group_minutes,reopen_minutes,link_hours,retention_days,timeline_audit_details,private_hosts,push_confirm_seconds,hold_low_urgency,
 office_start,office_end,office_timezone,office_weekends,version,tenant_id) VALUES(1,$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,1,$13)
 ON CONFLICT(tenant_id) DO UPDATE SET group_minutes=$1,reopen_minutes=$2,link_hours=$3,retention_days=$4,timeline_audit_details=$5,private_hosts=$6,push_confirm_seconds=$7,hold_low_urgency=$8,
 office_start=$9,office_end=$10,office_timezone=$11,office_weekends=$12,version=incident_settings.version+1,updated_at=now()`,
			in.GroupMinutes, in.ReopenMinutes, in.LinkHours, in.RetentionDays, in.TimelineAuditDetails, in.PrivateHosts,
			in.PushConfirmSeconds, in.HoldLowUrgency, in.OfficeStart, in.OfficeEnd, in.OfficeTimezone, in.OfficeWeekends, int64(tenant.Of(ctx))); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.settings", "", "success", before, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	s, _ := m.settings(ctx, m.DB)
	platform.JSON(w, 200, s)
}

var _ = strconv.Itoa
