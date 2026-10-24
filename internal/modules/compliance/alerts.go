package compliance

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// syncAlert raises, updates or resolves an asset's compliance alert from
// its open findings. One alert per asset groups its qualifying findings;
// the Incidents design turns compliance alerts into incidents through its
// rules (incidents-oncall.md §4.1), so compliance never opens incidents.
func (m *Module) syncAlert(ctx context.Context, asset string) {
	if m.Raise == nil || m.Resolve == nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	key := "compliance:" + asset
	if !s.Alerts.Enabled {
		_ = m.Resolve(ctx, key, "Compliance alerts are off")
		return
	}
	info := m.describe(ctx, asset)
	qualifies := (len(s.Alerts.Stages) == 0 && len(s.Alerts.Tags) == 0) || anyFold(s.Alerts.Stages, info.Stage) || hasTag(info, s.Alerts.Tags)
	type open struct{ check, title, severity, source string }
	list := []open{}
	if qualifies {
		rows, err := m.DB.Query(ctx, `SELECT check_id,title,severity,source FROM compliance_findings WHERE asset=$1 AND state='open' ORDER BY first_seen`, asset)
		if err != nil {
			return
		}
		for rows.Next() {
			var o open
			if rows.Scan(&o.check, &o.title, &o.severity, &o.source) == nil && severityRank[o.severity] >= severityRank[s.Alerts.MinSeverity] {
				list = append(list, o)
			}
		}
		rows.Close()
	}
	if len(list) == 0 {
		_ = m.Resolve(ctx, key, "No open compliance findings at or above "+s.Alerts.MinSeverity)
		_, _ = m.DB.Exec(ctx, `UPDATE compliance_findings SET alert_key='' WHERE asset=$1 AND alert_key<>''`, asset)
		return
	}
	worst := list[0].severity
	sources, checks := []string{}, []string{}
	lines := []string{}
	for _, o := range list {
		if severityRank[o.severity] > severityRank[worst] {
			worst = o.severity
		}
		if !slices.Contains(sources, o.source) {
			sources = append(sources, o.source)
		}
		checks = append(checks, o.check)
		if len(lines) < 10 {
			lines = append(lines, "- "+o.title+" ("+o.severity+")")
		}
	}
	level := "warning"
	if worst == "critical" {
		level = "critical"
	}
	title := fmt.Sprintf("%d %s compliance finding(s) on %s", len(list), worst, info.Name)
	details := map[string]string{"severity": worst, "source": strings.Join(sources, ","), "check": strings.Join(checks, ","), "asset": asset,
		"project": info.Project, "stage": info.Stage}
	kind, id := alertResource(asset)
	if err := m.Raise(ctx, key, level, info.Environment, kind, id, info.Name, title, strings.Join(lines, "\n"), details); err == nil {
		_, _ = m.DB.Exec(ctx, `UPDATE compliance_findings SET alert_key=$2 WHERE asset=$1 AND state='open'`, asset, key)
	}
}

// alertResource maps an asset key to the alert's resource kind and ID
// (environment, stack or container, as alerts list them).
func alertResource(asset string) (string, string) {
	kind, rest, _ := strings.Cut(asset, ":")
	switch kind {
	case "server", "cluster":
		return "environment", rest
	case "stack":
		return "stack", rest
	case "container":
		return "container", rest
	}
	return "", ""
}

// alertBlocked raises an alert for a blocked admission (settings
// alerts.onBlocked).
func (m *Module) alertBlocked(ctx context.Context, envID, subject, message string) {
	if m.AlertEvent == nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil || !s.Alerts.OnBlocked {
		return
	}
	_ = m.AlertEvent(ctx, "compliance-admission:"+envID+":"+subject, "warning", envID, "A change was blocked by a compliance policy: "+subject, message,
		map[string]string{"source": "admission", "subject": subject})
}
