package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/automation"
	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/runbooks"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/modules/uptime"
	"wemanageit/internal/platform"
)

// changeSources are what the change calendar uses from other modules.
type changeSources struct {
	db         *pgxpool.Pool
	queue      *jobs.Module
	auth       *auth.Module
	approvals  *approvals.Module
	alerts     *alerts.Module
	incidents  *incidents.Module
	runbooks   *runbooks.Module
	schedules  *schedules.Module
	uptime     *uptime.Module
	compliance *compliance.Module
}

// wire connects the change calendar: every execution queued outside a
// coordinator, and every Runbook step that changes something, asks it
// first; change requests are approvals of kind change; the calendar reads
// planned changes and windows from the modules that own them.
func (s changeSources) wire(m *changes.Module) {
	m.Approvals, m.Raise, m.Resolve = s.approvals, s.alerts.Raise, s.alerts.Resolve
	m.CanRead, m.Permits = s.auth.CanRead, s.auth.Can
	// The iCal feed is read as its token's owner: active, and allowed to
	// read the calendar now, checked on every read.
	m.FeedUser = func(ctx context.Context, userID string) (platform.User, bool) {
		u, ok := s.auth.ActiveUser(ctx, userID)
		if !ok || !s.auth.UserCan(ctx, userID, "GET", "/api/changes/calendar", nil) {
			return platform.User{}, false
		}
		return u, true
	}
	s.queue.Gate = m.JobGate
	s.approvals.RegisterKind(changes.ApprovalKind, approvals.Kind{Resolved: m.ApprovalResolved, StepUp: true})
	m.Incident = func(ctx context.Context, ref string) (string, bool) {
		i, _, ok := s.incidents.IncidentByID(ctx, ref)
		if !ok {
			return "", false
		}
		return i.ID, true
	}
	m.IncidentEvent = func(ctx context.Context, incidentID string, u platform.User, body string) {
		tx, err := s.db.Begin(ctx)
		if err != nil {
			return
		}
		defer tx.Rollback(ctx)
		if s.incidents.RunbookEvent(ctx, tx, incidentID, "change.override", u, body, map[string]any{"link": "#change-calendar/overrides"}) == nil {
			_ = tx.Commit(ctx)
		}
	}
	s.runbooks.Changes = func(ctx context.Context, c runbooks.ChangeRequest) (runbooks.Decision, error) {
		req := changes.Request{Kind: c.Kind, Resource: "runbook-run:" + c.RunID + "/" + c.StepID, Label: c.Title, Actor: c.Actor, RunbookRunID: c.RunID}
		if c.Kind == "runbook.start" {
			req.Resource, req.Label = "runbook:"+c.RunbookID, "Start Runbook run"
		}
		switch c.SubjectKind {
		case "stack":
			req.Stacks = []string{c.SubjectID}
		case "environment", "server":
			req.Servers = []string{c.SubjectID}
		}
		allow, reason, err := m.RunbookGate(ctx, req, c.Kind == "runbook.start", c.Manual)
		return runbooks.Decision{Allow: allow, Reason: reason}, err
	}
	// Compliance plans run "in the next window" wait while the vulnerability
	// policy's windows are closed, or a freeze holds remediation there.
	s.compliance.Window = func(ctx context.Context, environmentID string) (bool, error) {
		windows, err := s.windows(ctx, `SELECT COALESCE(governance->'windows','[]') FROM vuln_settings`)
		if err != nil {
			return false, err
		}
		if open, _ := maintenance.Open(windows, time.Now()); len(windows) > 0 && !open {
			return false, nil
		}
		d, err := m.Check(ctx, changes.Request{Kind: "compliance.remediate", Class: changes.Remediation, Servers: []string{environmentID}, Origin: platform.OriginRemediation})
		return d.Allowed(), err
	}
	m.Planned = append(m.Planned, s.plannedSchedules, s.plannedRuns, s.plannedAutomations, s.plannedRunbooks)
	m.Bands = append(m.Bands, s.windowBands, s.automationBands, s.maintenanceBands)
}

// windows reads a jsonb list of weekly maintenance windows.
func (s changeSources) windows(ctx context.Context, query string) ([]maintenance.Window, error) {
	var raw []byte
	if err := s.db.QueryRow(ctx, query).Scan(&raw); err != nil {
		return nil, err
	}
	var out []maintenance.Window
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

func (s changeSources) plannedSchedules(ctx context.Context, from, to time.Time) ([]changes.Planned, error) {
	if from.Before(time.Now()) {
		from = time.Now().Add(-time.Minute)
	}
	list, err := s.schedules.Upcoming(ctx, from, to, 1000)
	out := []changes.Planned{}
	for _, u := range list {
		if u.ReadOnly {
			continue
		}
		out = append(out, changes.Planned{ID: "schedule:" + u.ScheduleID + ":" + u.At.Format(time.RFC3339), Source: "schedule", Class: changes.Automation,
			Kind: u.TargetKind + ".run", Label: fmt.Sprintf("Schedule %s · %s", u.Name, u.TargetName), At: u.At, Automatic: true, Link: "#schedules/" + u.ScheduleID})
	}
	return out, err
}

// plannedRuns are remediation and package update runs waiting for their
// maintenance window.
func (s changeSources) plannedRuns(ctx context.Context, from, to time.Time) ([]changes.Planned, error) {
	out := []changes.Planned{}
	rows, err := s.db.Query(ctx, `SELECT r.id::text,p.name,r.scheduled_for FROM vuln_runs r JOIN vuln_plans p ON p.id=r.plan_id WHERE r.status='scheduled' AND r.scheduled_for>=$1 AND r.scheduled_for<$2`, from, to)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id, name string
		var at time.Time
		if rows.Scan(&id, &name, &at) == nil {
			out = append(out, changes.Planned{ID: "remediation:" + id, Source: "remediation", Class: changes.Remediation, Kind: "vulnerability.remediate",
				Label: "Remediation " + name, At: at, Automatic: true, Link: "#vulnerabilities/remediation"})
		}
	}
	rows.Close()
	rows, err = s.db.Query(ctx, `SELECT r.id::text,e.id::text,e.name,r.scheduled_for FROM host_package_runs r JOIN environments e ON e.id=r.environment_id WHERE r.status='scheduled' AND r.scheduled_for>=$1 AND r.scheduled_for<$2`, from, to)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id, env, name string
		var at time.Time
		if rows.Scan(&id, &env, &name, &at) == nil {
			out = append(out, changes.Planned{ID: "packages:" + id, Source: "packages", Class: changes.Updates, Kind: "host.packages",
				Label: "Package updates · " + name, At: at, Servers: []string{env}, Automatic: true, Link: "#environment/" + env + "/updates"})
		}
	}
	rows.Close()
	return out, rows.Err()
}

// plannedAutomations are GitOps automations waiting for a window or a
// freeze, shown now (they apply when allowed).
func (s changeSources) plannedAutomations(ctx context.Context, from, to time.Time) ([]changes.Planned, error) {
	out := []changes.Planned{}
	now := time.Now()
	if now.Before(from) || !now.Before(to) {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT a.id::text,a.target_kind,a.target_id::text,COALESCE(st.name,g.name,sy.name,''),a.message FROM gitops_automations a
 LEFT JOIN stacks st ON a.target_kind='stack' AND st.id=a.target_id LEFT JOIN git_repositories g ON a.target_kind='repository' AND g.id=a.target_id
 LEFT JOIN gitops_syncs sy ON a.target_kind='sync' AND sy.id=a.target_id WHERE a.enabled AND a.pending AND a.status='waiting'`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, kind, target, name, message string
		if rows.Scan(&id, &kind, &target, &name, &message) != nil {
			continue
		}
		p := changes.Planned{ID: "automation:" + id, Source: "automation", Class: changes.Deploys, Kind: "gitops.apply", Label: "GitOps automation · " + name + ": " + message,
			At: now, Automatic: true, Link: "#gitops/automation"}
		if kind == "stack" {
			p.Kind, p.Stacks = "compose.deploy", []string{target}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// plannedRunbooks are Runbook runs still open: spans from their start.
func (s changeSources) plannedRunbooks(ctx context.Context, from, to time.Time) ([]changes.Planned, error) {
	out := []changes.Planned{}
	rows, err := s.db.Query(ctx, `SELECT r.id::text,r.number,r.title,r.subject_kind,r.subject_id,r.started_at FROM runbook_runs r WHERE r.state='running' AND NOT r.test AND r.started_at<$2`, from, to)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	now := time.Now()
	for rows.Next() {
		var id, title, kind, subject string
		var number int64
		var at time.Time
		if rows.Scan(&id, &number, &title, &kind, &subject, &at) != nil {
			continue
		}
		p := changes.Planned{ID: "runbook:" + id, Source: "runbook", Class: changes.Runbooks, Kind: "runbook.run", Label: fmt.Sprintf("RUN-%d %s", number, title),
			At: at, Until: &now, Link: fmt.Sprintf("#runbook-run/%d", number)}
		switch kind {
		case "stack":
			p.Stacks = []string{subject}
		case "environment", "server":
			p.Servers = []string{subject}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// weekly turns a weekly maintenance window into a schedule.
func weekly(w maintenance.Window) maintenance.Schedule {
	return maintenance.Schedule{Strategy: "recurring-weekday", Active: true, Timezone: w.Timezone, Weekdays: w.Days, StartTime: w.Start, EndTime: w.End}
}

func bandsOf(source, title, link string, s maintenance.Schedule, from, to time.Time) []changes.Band {
	out := []changes.Band{}
	for _, o := range s.Occurrences(from, to, 200) {
		// Windows may share a title; one starting at the same time is the same band.
		out = append(out, changes.Band{ID: fmt.Sprintf("%s:%s:%d", source, title, o.From.Unix()), Source: source, Title: title, From: o.From, To: o.To, Link: link})
	}
	return out
}

// windowBands are the allow windows of package updates, Proxmox updates
// and the vulnerability remediation policy.
func (s changeSources) windowBands(ctx context.Context, from, to time.Time) ([]changes.Band, error) {
	out := []changes.Band{}
	for _, src := range []struct{ source, query, link string }{
		{"packages", `SELECT windows FROM host_package_settings`, "#hosts/updates"},
		{"proxmox", `SELECT windows FROM proxmox_update_settings`, "#proxmox"},
		{"remediation", `SELECT COALESCE(governance->'windows','[]') FROM vuln_settings`, "#vulnerabilities/policy"},
	} {
		windows, err := s.windows(ctx, src.query)
		if err != nil {
			continue
		}
		for _, w := range windows {
			out = append(out, bandsOf(src.source, w.Name, src.link, weekly(w), from, to)...)
		}
	}
	return out, nil
}

var dayNumbers = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}

// automationBands are GitOps automations' change windows.
func (s changeSources) automationBands(ctx context.Context, from, to time.Time) ([]changes.Band, error) {
	out := []changes.Band{}
	rows, err := s.db.Query(ctx, `SELECT a.windows,a.timezone,COALESCE(st.name,g.name,sy.name,'') FROM gitops_automations a
 LEFT JOIN stacks st ON a.target_kind='stack' AND st.id=a.target_id LEFT JOIN git_repositories g ON a.target_kind='repository' AND g.id=a.target_id
 LEFT JOIN gitops_syncs sy ON a.target_kind='sync' AND sy.id=a.target_id WHERE a.enabled AND a.auto_apply AND a.windows<>'[]'::jsonb LIMIT 50`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var zone, name string
		if rows.Scan(&raw, &zone, &name) != nil {
			continue
		}
		var windows []automation.Window
		_ = json.Unmarshal(raw, &windows)
		for _, w := range windows {
			days := []int{}
			for _, d := range w.Days {
				if n, ok := dayNumbers[strings.ToLower(d)]; ok && !slices.Contains(days, n) {
					days = append(days, n)
				}
			}
			s := maintenance.Schedule{Strategy: "recurring-weekday", Active: true, Timezone: zone, Weekdays: days, StartTime: w.Start, EndTime: w.End}
			out = append(out, bandsOf("automation", "GitOps automation · "+name, "#gitops/automation", s, from, to)...)
		}
	}
	return out, rows.Err()
}

// maintenanceBands are uptime's planned maintenance windows.
func (s changeSources) maintenanceBands(ctx context.Context, from, to time.Time) ([]changes.Band, error) {
	out := []changes.Band{}
	list, err := s.uptime.Windows(ctx)
	for _, w := range list {
		out = append(out, bandsOf("maintenance", w.Title, "#status/maintenance", w.Schedule(), from, to)...)
	}
	return out, err
}
