package resources

import (
	"net/http"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/sections"
)

// Summary counts what needs attention across the workspace. Execution,
// automation, schedule and certificate counts are for administrators.
type Summary struct {
	Environments struct {
		Total      int `json:"total"`
		Docker     int `json:"docker"`
		Kubernetes int `json:"kubernetes"`
	} `json:"environments"`
	Servers struct {
		Total   int `json:"total"`
		Online  int `json:"online"`
		Offline int `json:"offline"`
		Asleep  int `json:"asleep"`
		Revoked int `json:"revoked"`
	} `json:"servers"`
	Alerts struct {
		Open     int `json:"open"`
		Critical int `json:"critical"`
	} `json:"alerts"`
	// ImageUpdates counts images with a newer registry digest (images) used
	// by containers (containers), as of the last check.
	ImageUpdates struct {
		Images     int `json:"images"`
		Containers int `json:"containers"`
	} `json:"imageUpdates"`
	Executions *Executions `json:"executions,omitempty"`
	Automation *Automation `json:"automation,omitempty"`
	Schedules  *Schedules  `json:"schedules,omitempty"`
	// Certificates counts server certificates expiring within 14 days.
	Certificates *Certificates `json:"certificates,omitempty"`
	// Backups counts enabled backup policies, those needing attention (a
	// last run that did not succeed, no success for 2 days, never run), and
	// those whose last run failed.
	Backups     *Backups  `json:"backups,omitempty"`
	GeneratedAt time.Time `json:"generatedAt"`
}

// summary returns workspace status counts for the dashboard. Finished executions,
// and failed or blocked schedule runs, cover the last 24 hours.
func (m *Module) summary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var s Summary
	s.GeneratedAt = time.Now().UTC()
	fail := func() { platform.Error(w, 500, "Could not load the summary") }
	if m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE kind<>'kubernetes'),count(*) FILTER (WHERE kind='kubernetes') FROM environments`).
		Scan(&s.Environments.Total, &s.Environments.Docker, &s.Environments.Kubernetes) != nil {
		fail()
		return
	}
	// Online uses the agents page's window: a minute, or twice the check-in
	// interval plus a minute for asynchronous servers.
	rows, err := m.DB.Query(ctx, `SELECT id::text,revoked,last_seen>now()-CASE WHEN mode='async' THEN make_interval(secs=>checkin_seconds*2+60) ELSE interval '60 seconds' END,mode FROM agents`)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var id, mode string
		var revoked, online bool
		if rows.Scan(&id, &revoked, &online, &mode) != nil {
			rows.Close()
			fail()
			return
		}
		s.Servers.Total++
		switch {
		case revoked:
			s.Servers.Revoked++
		case !online:
			s.Servers.Offline++
		default:
			s.Servers.Online++
			if mode == "async" && m.Asleep != nil && m.Asleep(ctx, id) {
				s.Servers.Asleep++
			}
		}
	}
	rows.Close()
	// The person's sections: alerts and counts about a section they hid are
	// left out, except critical alerts, as notifications are.
	view, _ := sections.ForUser(ctx, m.DB, platform.CurrentUser(r).ID)
	// Open alerts, and usage thresholds crossed before alerts mirrored them,
	// by type and level so hidden sections can be left out.
	rows, err = m.DB.Query(ctx, `SELECT type,level,count(*) FROM (SELECT type,level FROM alerts WHERE resolved_at IS NULL UNION ALL
 SELECT 'server_usage_'||resource,level FROM monitoring_alerts m WHERE resolved_at IS NULL AND NOT EXISTS(SELECT 1 FROM alerts a WHERE a.key='usage:'||m.environment_id||':'||m.resource AND a.resolved_at IS NULL)) o GROUP BY 1,2`)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var typ, level string
		var n int
		if rows.Scan(&typ, &level, &n) != nil {
			rows.Close()
			fail()
			return
		}
		s.countAlerts(view, typ, level, n)
	}
	rows.Close()
	if m.DB.QueryRow(ctx, `SELECT count(*),COALESCE(sum(cardinality(outdated)),0) FROM image_update_status WHERE state='available'`).Scan(&s.ImageUpdates.Images, &s.ImageUpdates.Containers) != nil {
		fail()
		return
	}
	if platform.CurrentUser(r).Role != "admin" {
		s.hide(view)
		platform.JSON(w, 200, s)
		return
	}
	s.Executions, s.Automation, s.Schedules, s.Certificates = &Executions{}, &Automation{}, &Schedules{}, &Certificates{}
	err = m.DB.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM jobs WHERE state='running'),
 (SELECT count(*) FROM jobs WHERE state='pending'),
 (SELECT count(*) FROM jobs WHERE state='failed' AND finished_at>now()-interval '24 hours'),
 (SELECT count(*) FROM jobs WHERE state='succeeded' AND finished_at>now()-interval '24 hours'),
 (SELECT count(*) FROM gitops_automations),
 (SELECT count(*) FROM gitops_automations a LEFT JOIN jobs j ON j.id=a.last_job_id WHERE a.enabled AND (a.status='error' OR j.state='failed')),
 (SELECT count(*) FROM gitops_automations WHERE enabled AND pending AND status='waiting'),
 (SELECT count(*) FROM schedules WHERE enabled AND tenant_id=1),
 (SELECT count(*) FROM schedule_occurrences WHERE outcome IN ('failed','blocked') AND recorded_at>now()-interval '24 hours'),
 (SELECT count(*) FROM agents a WHERE NOT a.revoked AND (SELECT max(expires_at) FROM agent_certificates WHERE agent_id=a.id)<now()+interval '14 days')`).
		Scan(&s.Executions.Running, &s.Executions.Queued, &s.Executions.Failed, &s.Executions.Succeeded,
			&s.Automation.Total, &s.Automation.Failing, &s.Automation.Waiting, &s.Schedules.Enabled, &s.Schedules.Failed, &s.Certificates.Expiring)
	if err != nil {
		fail()
		return
	}
	if m.Backups != nil {
		s.Backups = &Backups{}
		if s.Backups.Policies, s.Backups.Attention, s.Backups.Failing, err = m.Backups(ctx); err != nil {
			fail()
			return
		}
	}
	s.hide(view)
	platform.JSON(w, 200, s)
}

// countAlerts adds n open alerts of a type and level, unless the person
// hid the type's section and the level is not critical.
func (s *Summary) countAlerts(e sections.Effective, typ, level string, n int) {
	if e.Silenced("alert."+typ, level) {
		return
	}
	s.Alerts.Open += n
	if level == sections.Critical {
		s.Alerts.Critical += n
	}
}

// hide clears the counts about sections the person does not see: zero for
// the counts every summary has, absent for the administrators' ones.
func (s *Summary) hide(e sections.Effective) {
	if !e.Hides() {
		return
	}
	if !e.Visible("infrastructure/environments") {
		s.Environments.Total, s.Environments.Docker, s.Environments.Kubernetes = 0, 0, 0
	}
	if !e.Visible("infrastructure/servers") {
		s.Servers.Total, s.Servers.Online, s.Servers.Offline, s.Servers.Asleep, s.Servers.Revoked = 0, 0, 0, 0, 0
		s.Certificates = nil
	}
	if !e.Visible("infrastructure/image-updates") {
		s.ImageUpdates.Images, s.ImageUpdates.Containers = 0, 0
	}
	if !e.Visible("automation/executions") {
		s.Executions = nil
	}
	if !e.Visible("automation/gitops-automation") {
		s.Automation = nil
	}
	if !e.Visible("automation/schedules") {
		s.Schedules = nil
	}
	if !e.Visible("backup-recovery/backups") {
		s.Backups = nil
	}
}

type Executions struct {
	Running   int `json:"running"`
	Queued    int `json:"queued"`
	Failed    int `json:"failed"`
	Succeeded int `json:"succeeded"`
}

type Automation struct {
	Total   int `json:"total"`
	Failing int `json:"failing"`
	Waiting int `json:"waiting"`
}

type Schedules struct {
	Enabled int `json:"enabled"`
	Failed  int `json:"failed"`
}

// Certificates counts server certificates expiring within 14 days.
type Certificates struct {
	Expiring int `json:"expiring"`
}

type Backups struct {
	Policies  int `json:"policies"`
	Attention int `json:"attention"`
	Failing   int `json:"failing"`
}
