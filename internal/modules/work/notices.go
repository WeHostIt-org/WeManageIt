package work

// Notifications of issue activity (WK5): each project says which events
// reach which people (with sensible defaults, not schemes), people mute
// projects they do not want to hear from, and each notice is decided per
// recipient when it is sent: never to the person who acted, never to
// someone who may not browse the project. Channels, quiet hours, digests
// and mutes are the person's own Notifications preferences for the
// work.issue.* event types (docs/NOTIFICATIONS.md#preferences).

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// NotifyEvents are the issue events a project's rules cover. Assignment
// and mentions always reach the person named.
var NotifyEvents = []string{"created", "commented", "transitioned", "resolved", "updated"}

// NotifyRoles are who a rule reaches.
var NotifyRoles = []string{"assignee", "reporter", "watchers", "lead"}

// NotifyRules maps an event to the roles it reaches.
type NotifyRules map[string][]string

// DefaultNotifyRules are a project's rules until its administrators
// change them.
func DefaultNotifyRules() NotifyRules {
	return NotifyRules{
		"created":      {},
		"commented":    {"assignee", "reporter", "watchers"},
		"transitioned": {"assignee", "reporter", "watchers"},
		"resolved":     {"assignee", "reporter", "watchers"},
		"updated":      {"watchers"},
	}
}

// ProjectNotifications is a project's rules and the caller's own mute.
type ProjectNotifications struct {
	Rules    NotifyRules `json:"rules"`
	Defaults NotifyRules `json:"defaults"`
	Muted    bool        `json:"muted"`
	CanEdit  bool        `json:"canEdit"`
}

// noticeLevel is how loud a kind of notice is: direct ones are warnings
// (by default they reach email, chat and push), activity is info.
func noticeLevel(kind string) string {
	if kind == "assigned" || kind == "mentioned" {
		return "warning"
	}
	return "info"
}

func checkNotifyRules(in NotifyRules) (NotifyRules, error) {
	out := DefaultNotifyRules()
	for ev, roles := range in {
		if !slices.Contains(NotifyEvents, ev) {
			return nil, refuse(400, "Rules cover "+strings.Join(NotifyEvents, ", "))
		}
		clean := []string{}
		for _, r := range roles {
			if !slices.Contains(NotifyRoles, r) {
				return nil, refuse(400, "A rule reaches "+strings.Join(NotifyRoles, ", "))
			}
			if !slices.Contains(clean, r) {
				clean = append(clean, r)
			}
		}
		out[ev] = clean
	}
	return out, nil
}

func (m *Module) notifyRules(ctx context.Context, projectID string) NotifyRules {
	var raw []byte
	rules := DefaultNotifyRules()
	if m.DB.QueryRow(ctx, `SELECT notify_rules FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&raw) == nil {
		var saved NotifyRules
		if json.Unmarshal(raw, &saved) == nil {
			for k, v := range saved {
				if slices.Contains(NotifyEvents, k) {
					rules[k] = v
				}
			}
		}
	}
	return rules
}

// activity notifies the people a project's rule names for an event on an
// issue. The text names the issue and what happened, never comment text.
func (m *Module) activity(ctx context.Context, p projectRow, issueID, event, actorID, actorName string, changed ...string) {
	m.emitIssue(ctx, issueID, event, actorName, changed...)
	// Service desk requests: their SLA timers follow every change, and
	// their customers hear of status changes.
	m.slaSync(ctx, issueID)
	switch event {
	case "transitioned":
		m.tellCustomer(ctx, issueID, "status", "Status Changed", actorID)
	case "resolved":
		m.tellCustomer(ctx, issueID, "resolved", "Resolved", actorID)
	}
	roles := m.notifyRules(ctx, p.ID)[event]
	if len(roles) == 0 {
		return
	}
	var key, summary, assignee, reporter, lead, project, status string
	if m.DB.QueryRow(ctx, `SELECT i.key,i.summary,i.assignee_id,i.reporter_id,pr.lead_id,pr.name,s.name FROM work_issues i JOIN work_projects pr ON pr.id=i.project_id AND pr.tenant_id=i.tenant_id
 JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$2 AND i.deleted_at IS NULL`, tenantOf(ctx), issueID).Scan(&key, &summary, &assignee, &reporter, &lead, &project, &status) != nil {
		return
	}
	var people []string
	for _, role := range roles {
		switch role {
		case "assignee":
			people = append(people, assignee)
		case "reporter":
			people = append(people, reporter)
		case "lead":
			people = append(people, lead)
		case "watchers":
			rows, err := m.DB.Query(ctx, `SELECT user_id FROM work_watchers WHERE tenant_id=$1 AND issue_id::text=$2 LIMIT 1000`, tenantOf(ctx), issueID)
			if err == nil {
				ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
				people = append(people, ids...)
			}
		}
	}
	verb := map[string]string{"created": "created", "commented": "commented on", "transitioned": "changed the status of",
		"resolved": "resolved", "updated": "updated"}[event]
	title, body := m.noticeTexts(ctx, p.ID)[event].worded(Cut(actorName+" "+verb+" "+key, 200), Cut(summary, 500),
		map[string]string{"key": key, "summary": summary, "actor": actorName, "project": project, "status": status})
	var notices []Notice
	for _, id := range people {
		if id != "" {
			notices = append(notices, Notice{UserID: id, Kind: event, ActorID: actorID, Title: title, Body: body, Link: "#work/" + key})
		}
	}
	m.send(ctx, p, notices)
}

func (m *Module) muted(ctx context.Context, userID, projectID string) bool {
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM work_notify_mutes WHERE tenant_id=$1 AND user_id=$2 AND project_id::text=$3`, tenantOf(ctx), userID, projectID).Scan(&n)
	return n > 0
}

func (m *Module) getProjectNotifications(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	platform.JSON(w, 200, ProjectNotifications{Rules: m.notifyRules(ctx, p.ID), Defaults: DefaultNotifyRules(), Muted: m.muted(ctx, v.UserID, p.ID), CanEdit: can["administer"]})
}

func (m *Module) putProjectNotifications(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change its notifications")
		return
	}
	var in struct {
		Rules NotifyRules `json:"rules"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	rules, err := checkNotifyRules(in.Rules)
	if err != nil {
		fail(w, err, "Notifications")
		return
	}
	raw, _ := json.Marshal(rules)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET notify_rules=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), p.ID, raw); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.project.notifications", p.Key, "success", nil, rules)
	})
	if err != nil {
		fail(w, err, "Notifications")
		return
	}
	platform.JSON(w, 200, ProjectNotifications{Rules: rules, Defaults: DefaultNotifyRules(), Muted: m.muted(ctx, v.UserID, p.ID), CanEdit: true})
}

// muteProject stops (or restarts) the caller's notices from a project;
// assignment and mentions still reach them.
func (m *Module) muteProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	var in struct {
		Muted bool `json:"muted"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Muted {
		_, err = m.DB.Exec(ctx, `INSERT INTO work_notify_mutes(tenant_id,user_id,project_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, tenantOf(ctx), v.UserID, p.ID)
	} else {
		_, err = m.DB.Exec(ctx, `DELETE FROM work_notify_mutes WHERE tenant_id=$1 AND user_id=$2 AND project_id::text=$3`, tenantOf(ctx), v.UserID, p.ID)
	}
	if err != nil {
		fail(w, err, "Notifications")
		return
	}
	platform.Audit(m.DB, r, map[bool]string{true: "work.project.mute", false: "work.project.unmute"}[in.Muted], p.Key, "success")
	platform.JSON(w, 200, ProjectNotifications{Rules: m.notifyRules(ctx, p.ID), Defaults: DefaultNotifyRules(), Muted: in.Muted, CanEdit: can["administer"]})
}
