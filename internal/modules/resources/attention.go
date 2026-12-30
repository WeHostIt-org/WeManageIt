package resources

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"
	"wemanageit/internal/modules/alerts"

	"wemanageit/internal/platform"
	"wemanageit/internal/sections"
)

// AttentionItem is one thing the dashboard asks someone to look at, with
// where to handle it. Reason says why it ranks where it does.
type AttentionItem struct {
	Source        string    `json:"source"`
	ID            string    `json:"id"`
	Level         string    `json:"level"`
	Title         string    `json:"title"`
	Detail        string    `json:"detail"`
	Reason        string    `json:"reason"`
	Page          string    `json:"page"`
	EnvironmentID string    `json:"environmentId,omitempty"`
	ResourceKind  string    `json:"resourceKind,omitempty"`
	ResourceID    string    `json:"resourceId,omitempty"`
	ResourceName  string    `json:"resourceName,omitempty"`
	At            time.Time `json:"at"`
	// section is the sidebar section the item is about when its page does
	// not say: the alert type's, for alerts.
	section string
	// alertType and userID are an alert's type and the person an identity
	// alert is about, for scopedAlerts.
	alertType, userID string
}

// Section is the sidebar section an item is about ("" for none).
func (i AttentionItem) Section() string {
	if i.section != "" {
		return i.section
	}
	return sections.ForPage(i.Page)
}

// shownItems leaves out the items about sections the person hid (or an
// administrator hid for them), except critical ones, as notifications do.
func shownItems(e sections.Effective, items []AttentionItem) []AttentionItem {
	if !e.Hides() {
		return items
	}
	out := []AttentionItem{}
	for _, i := range items {
		if e.Shows(i.Section(), i.Level) {
			out = append(out, i)
		}
	}
	return out
}

// Attention is the dashboard's attention queue. Unavailable names sources
// that could not be read, so a partial queue is never mistaken for a
// complete one.
type Attention struct {
	Items       []AttentionItem `json:"items"`
	Unavailable []string        `json:"unavailable"`
	GeneratedAt time.Time       `json:"generatedAt"`
}

// WaitingApproval is an approval the user may answer.
type WaitingApproval struct {
	ID          string
	Title       string
	Source      string
	WorkspaceID string
	Created     time.Time
	Expires     time.Time
}

// VulnerabilityCounts are the actionable open findings a user may see.
type VulnerabilityCounts struct {
	P1, P2, Exploited, Overdue int
}

// alertPages is where each alert type is handled.
var alertPages = map[string]string{
	"server_usage_cpu":    "Monitoring",
	"server_usage_memory": "Monitoring",
	"server_usage_disk":   "Monitoring",
	"server_unreachable":  "Servers",
	"container_state":     "Containers",
	"stack_state":         "Compose stacks",
	"backup_run":          "Backups",
	"backup_maintenance":  "Backups",
}

// attention gathers open warning and critical alerts, approvals waiting for
// the caller, actionable vulnerabilities and, for administrators, failed
// executions and expiring server certificates. Critical items come first,
// then warnings; newer first within a level. Image updates and other
// informational alerts stay on their own pages.
func (m *Module) attention(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	out := Attention{Items: []AttentionItem{}, Unavailable: []string{}, GeneratedAt: time.Now().UTC()}
	add := func(source string, err error) bool {
		if err != nil {
			out.Unavailable = append(out.Unavailable, source)
			return false
		}
		return true
	}
	items, err := m.openAlerts(ctx)
	if add("alerts", err) {
		out.Items = append(out.Items, scopedAlerts(items, platform.Reaching(r, "read"), u)...)
	}
	if m.Approvals != nil {
		list, err := m.Approvals(ctx, u)
		if add("approvals", err) {
			for _, a := range list {
				out.Items = append(out.Items, AttentionItem{Source: "approval", ID: a.ID, Level: "warning", Title: a.Title,
					Detail: a.Source, Reason: "Waiting for your answer · expires " + a.Expires.UTC().Format(time.RFC3339),
					Page: "Approvals", ResourceKind: "approval", ResourceID: a.ID, At: a.Created})
			}
		}
	}
	if m.Vulnerabilities != nil {
		c, err := m.Vulnerabilities(ctx, u)
		if add("vulnerabilities", err) && c.P1+c.Exploited+c.Overdue > 0 {
			level := "warning"
			if c.Exploited > 0 || c.P1 > 0 {
				level = "critical"
			}
			out.Items = append(out.Items, AttentionItem{Source: "vulnerabilities", ID: "vulnerabilities", Level: level,
				Title:  fmt.Sprintf("%d actionable vulnerabilit%s", c.P1+c.P2, map[bool]string{true: "y", false: "ies"}[c.P1+c.P2 == 1]),
				Detail: fmt.Sprintf("P1 %d · P2 %d · known exploited %d · overdue %d", c.P1, c.P2, c.Exploited, c.Overdue),
				Reason: "Priority from severity, exploitation and exposure", Page: "Vulnerabilities", At: out.GeneratedAt})
		}
	}
	if u.Role == "admin" {
		var failed int
		var last *time.Time
		err := m.DB.QueryRow(ctx, `SELECT count(*),max(finished_at) FROM jobs WHERE state='failed' AND finished_at>now()-interval '24 hours'`).Scan(&failed, &last)
		if add("executions", err) && failed > 0 {
			out.Items = append(out.Items, AttentionItem{Source: "executions", ID: "executions", Level: "warning",
				Title:  fmt.Sprintf("%d failed execution%s in 24 hours", failed, map[bool]string{true: "", false: "s"}[failed == 1]),
				Detail: "Jobs, deployments, backups and automations", Reason: "Failed work", Page: "Executions", At: *last})
		}
		var expiring int
		err = m.DB.QueryRow(ctx, `SELECT count(*) FROM agents a WHERE NOT a.revoked AND (SELECT max(expires_at) FROM agent_certificates WHERE agent_id=a.id)<now()+interval '14 days'`).Scan(&expiring)
		if add("certificates", err) && expiring > 0 {
			out.Items = append(out.Items, AttentionItem{Source: "certificates", ID: "certificates", Level: "warning",
				Title:  fmt.Sprintf("%d server certificate%s expire within 14 days", expiring, map[bool]string{true: "", false: "s"}[expiring == 1]),
				Detail: "Agents renew automatically while they are online", Reason: "Expiring credentials", Page: "Servers", At: out.GeneratedAt})
		}
		if m.CoreCertificate != nil {
			if t := m.CoreCertificate(); t != nil && t.Before(out.GeneratedAt.Add(14*24*time.Hour)) {
				out.Items = append(out.Items, AttentionItem{Source: "certificates", ID: "core-certificate", Level: "warning",
					Title:  "Core's HTTPS certificate expires " + t.UTC().Format(time.DateOnly),
					Detail: "Replace or regenerate it in Settings", Reason: "Expiring credentials", Page: "Settings", At: out.GeneratedAt})
			}
		}
		if m.Unencrypted != nil {
			if n := m.Unencrypted(ctx); n > 0 {
				out.Items = append(out.Items, AttentionItem{Source: "encryption", ID: "encryption", Level: "warning",
					Title:  fmt.Sprintf("%d connection%s not encrypted", n, map[bool]string{true: " is", false: "s are"}[n == 1]),
					Detail: "Settings → Encryption names each one and how to fix it", Reason: "Plain-text traffic", Page: "Settings", At: out.GeneratedAt})
			}
		}
	}
	if e, err := sections.ForUser(ctx, m.DB, u.ID); err == nil {
		out.Items = shownItems(e, out.Items)
	}
	rank := map[string]int{"critical": 0, "warning": 1}
	sort.SliceStable(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if rank[a.Level] != rank[b.Level] {
			return rank[a.Level] < rank[b.Level]
		}
		return a.At.After(b.At)
	})
	platform.JSON(w, 200, out)
}

// alertKinds maps alert resource kinds to permission kinds, as the alerts
// list does.
var alertKinds = map[string]string{"environment": "server", "stack": "stack", "swarm": "swarm", "monitor": "uptime-monitor"}

// scopedAlerts keeps the alerts the person may read, by the rule of GET
// /api/alerts: the server an alert names, and the stack, swarm or monitor it
// is about. An alert's title, message and resource name can name its
// server, so an alert about a stack on a server the person cannot read is
// left out even when they may read the stack. Alerts about no resource
// (Core itself) stay.
// Like that list, account security and quota alerts are for administrators
// (an identity alert also for the person it names), and alerts about the
// kinds only administrators see (alerts.AdminOnlyKinds: Proxmox, backup
// servers, network paths) stay for administrators only.
func scopedAlerts(items []AttentionItem, reach platform.Reach, u platform.User) []AttentionItem {
	if u.Role != "admin" {
		kept := []AttentionItem{}
		for _, i := range items {
			switch {
			case alerts.AdminOnlyKinds[i.ResourceKind], i.alertType == alerts.TenantQuota,
				i.alertType == alerts.Identity && (i.userID == "" || i.userID != u.ID):
				continue
			}
			kept = append(kept, i)
		}
		items = kept
	}
	if platform.Everything(reach) {
		return items
	}
	out := []AttentionItem{}
	for _, i := range items {
		if i.EnvironmentID != "" && !reach("server", i.EnvironmentID) {
			continue
		}
		if kind, ok := alertKinds[i.ResourceKind]; ok && i.ResourceID != "" && !reach(kind, i.ResourceID) {
			continue
		}
		out = append(out, i)
	}
	return out
}

// openAlerts lists open warning and critical alerts, including usage
// thresholds crossed before alerts mirrored them, as the summary counts.
func (m *Module) openAlerts(ctx context.Context) ([]AttentionItem, error) {
	rows, err := m.DB.Query(ctx, `SELECT 'alert:'||a.id,a.type,a.level,a.title,a.message,COALESCE(a.environment_id::text,''),a.resource_kind,a.resource_id,a.resource_name,a.started_at,COALESCE(a.details->>'userId','')
 FROM alerts a WHERE a.resolved_at IS NULL AND a.level IN ('warning','critical')
 UNION ALL
 SELECT 'usage:'||m.id,'server_usage_'||m.resource,m.level,initcap(m.resource)||' above '||m.threshold||'% on '||e.name,'',m.environment_id::text,'environment',m.environment_id::text,e.name,m.started_at,''
 FROM monitoring_alerts m JOIN environments e ON e.id=m.environment_id
 WHERE m.resolved_at IS NULL AND NOT EXISTS(SELECT 1 FROM alerts a WHERE a.key='usage:'||m.environment_id||':'||m.resource AND a.resolved_at IS NULL)
 ORDER BY 10 DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AttentionItem{}
	for rows.Next() {
		var i AttentionItem
		var kind string
		if err := rows.Scan(&i.ID, &kind, &i.Level, &i.Title, &i.Detail, &i.EnvironmentID, &i.ResourceKind, &i.ResourceID, &i.ResourceName, &i.At, &i.userID); err != nil {
			return nil, err
		}
		i.Source, i.Page, i.section, i.alertType = "alert", alertPages[kind], sections.ForEvent("alert."+kind), kind
		if i.Page == "" {
			i.Page = "Alerts"
		}
		i.Reason = map[string]string{"critical": "Critical alert", "warning": "Warning"}[i.Level]
		out = append(out, i)
	}
	return out, rows.Err()
}
