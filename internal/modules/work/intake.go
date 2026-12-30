package work

// Alert intake (WK5): a project can open an issue for alerts (including
// security detections, which are alerts of their own types) and recovery
// runs that need someone. One issue per alert key while it is open:
// repeats and escalations add a comment, a resolved alert adds one and,
// when set, moves the issue along. Everything is done through Core's API
// as the project's chosen person, with their rights now, so it has its
// own history, notifications and audit entries, marked as the intake's.
// The alert's text is hostile: it is cut, and kept as text.
//
// Intake is scoped (WK5 review): a signal reaches only projects of the
// tenant it was raised in, and only when the acting person may read that
// alert or recovery run now, as the alert list and the run page decide.
// Setting it up takes an instance administrator, since the project's
// readers then see what the acting person sees.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// AlertIntake is a project's rules for opening issues from alerts.
type AlertIntake struct {
	Enabled bool `json:"enabled"`
	// Sources are alert, recovery and case (security cases).
	Sources []string `json:"sources"`
	// MinLevel is info, warning or critical.
	MinLevel string `json:"minLevel"`
	// Types limits alerts to these types; empty is all.
	Types []string `json:"types"`
	// TypeID is the issue type to open.
	TypeID string `json:"typeId"`
	// ActorID is the person issues are opened and changed as.
	ActorID string `json:"actorId"`
	// OnCallSchedule assigns new issues to whoever is on call on it.
	OnCallSchedule string `json:"onCallSchedule"`
	// ResolveTransition, when set, is used once the alert resolves.
	ResolveTransition string   `json:"resolveTransition"`
	Labels            []string `json:"labels"`
}

// schemaV62 follows the usage alerts' split into CPU, memory and disk:
// projects that open issues for them open issues for all three.
var schemaV62 = alerts.SplitUsageTypes("work_projects", "alert_intake", "") + `INSERT INTO module_migrations VALUES('work',62);`

// Signal is an alert or recovery run change that may open an issue.
type Signal struct {
	// Source is alert, recovery or case.
	Source string
	// Key is the fingerprint: an alert's key, or recovery:<run>.
	Key string
	// Event is open, escalate, status (a case's new status) or resolve.
	Event        string
	Type, Level  string
	Title, Body  string
	AlertID      string
	ResourceName string
	Link         string
	// EnvironmentID, ResourceKind and ResourceID are what an alert is
	// about, for the acting person's read check.
	EnvironmentID, ResourceKind, ResourceID string
	// RunID is a recovery run's, for the acting person's read check.
	RunID string
	// CaseID is a security case's, for the acting person's read check;
	// Status is its status after a status event.
	CaseID, Status string
}

// AlertRef is what decides whether a person may read an alert.
type AlertRef struct {
	ID, Type, EnvironmentID, ResourceKind, ResourceID string
}

const (
	// intakePerMinute caps the issues one project opens from signals a
	// minute; past it, the acting person gets one note a minute.
	intakePerMinute = 20
	// intakeQueue bounds the signals waiting for intake.
	intakeQueue   = 256
	intakeWorkers = 2
)

var intakeLevels = map[string]int{"info": 0, "warning": 1, "critical": 2}

func checkIntake(in AlertIntake) (AlertIntake, error) {
	if in.MinLevel == "" {
		in.MinLevel = "warning"
	}
	if _, ok := intakeLevels[in.MinLevel]; !ok {
		return in, refuse(400, "minLevel is info, warning or critical")
	}
	if len(in.Sources) == 0 {
		in.Sources = []string{"alert"}
	}
	for _, s := range in.Sources {
		if s != "alert" && s != "recovery" && s != "case" {
			return in, refuse(400, "sources are alert, recovery and case")
		}
	}
	in.Types = alerts.CurrentTypes("", in.Types)
	if len(in.Types) > 50 || len(in.Labels) > 10 {
		return in, refuse(400, "At most 50 alert types and 10 labels")
	}
	for _, l := range in.Labels {
		if l == "" || strings.ContainsAny(l, " \t\n") || len(l) > 60 {
			return in, refuse(400, "A label is a word of at most 60 characters")
		}
	}
	if in.OnCallSchedule != "" && !uuidPattern.MatchString(in.OnCallSchedule) {
		return in, refuse(400, "onCallSchedule is a schedule ID")
	}
	if len(in.ResolveTransition) > 80 {
		return in, refuse(400, "resolveTransition is a transition name or ID")
	}
	if in.Enabled && (!uuidPattern.MatchString(in.TypeID) || !uuidPattern.MatchString(in.ActorID)) {
		return in, refuse(400, "Choose the issue type and the person issues are opened as")
	}
	return in, nil
}

func (m *Module) intakeOf(ctx context.Context, q querier, projectID string) AlertIntake {
	var raw []byte
	var in AlertIntake
	if q.QueryRow(ctx, `SELECT alert_intake FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &in)
	}
	if in.Sources == nil {
		in.Sources = []string{}
	}
	if in.Types == nil {
		in.Types = []string{}
	}
	if in.Labels == nil {
		in.Labels = []string{}
	}
	if in.MinLevel == "" {
		in.MinLevel = "warning"
	}
	return in
}

func (m *Module) getIntake(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators see its alert intake")
		return
	}
	platform.JSON(w, 200, m.intakeOf(ctx, m.DB, p.ID))
}

func (m *Module) putIntake(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] || !m.viewer(r).Admin {
		platform.Error(w, 403, "Only instance administrators set up alert intake: the project's readers see what the acting person sees")
		return
	}
	var in AlertIntake
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Enabled && in.ActorID == "" {
		// Nobody chosen: the administrator turning it on.
		in.ActorID = m.viewer(r).UserID
	}
	if in, err = checkIntake(in); err != nil {
		fail(w, err, "Alert intake")
		return
	}
	if in.Enabled {
		// The person must be able to create issues here now.
		u, ok := m.principal(ctx, in.ActorID)
		if !ok || !Evaluate(m.viewerOf(ctx, u), p.LeadID, p.rules)["create"] {
			platform.Error(w, 400, "Choose a person who may create issues in this project")
			return
		}
		if _, err := m.checkType(ctx, p, in.TypeID); err != nil {
			fail(w, err, "Alert intake")
			return
		}
	}
	raw, _ := json.Marshal(in)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET alert_intake=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), p.ID, raw); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.project.intake", p.Key, "success", nil, map[string]any{"enabled": in.Enabled, "sources": in.Sources, "minLevel": in.MinLevel})
	})
	if err != nil {
		fail(w, err, "Alert intake")
		return
	}
	platform.JSON(w, 200, in)
}

// QueueIntake runs f on the bounded intake queue; a full queue drops it
// with a warning. It answers whether f was queued.
func (m *Module) QueueIntake(f func()) bool {
	m.intakeOnce.Do(func() {
		m.intakeJobs = make(chan func(), intakeQueue)
		for range intakeWorkers {
			go func() {
				for job := range m.intakeJobs {
					job()
				}
			}()
		}
	})
	select {
	case m.intakeJobs <- f:
		return true
	default:
		slog.Warn("work: the alert intake queue is full; a signal was dropped")
		return false
	}
}

// Intake opens, comments on or resolves issues for a signal, in every
// project of the context's tenant (the one the signal was raised in) that
// takes it. Call it after the signal's change committed.
func (m *Module) Intake(ctx context.Context, s Signal) {
	m.intakeMu.Lock()
	defer m.intakeMu.Unlock()
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM work_projects WHERE tenant_id=$1 AND archived_at IS NULL AND alert_intake @> '{"enabled":true}' LIMIT 100`, tenantOf(ctx))
	if err != nil {
		return
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range ids {
		in := m.intakeOf(ctx, m.DB, id)
		if !slices.Contains(in.Sources, s.Source) || (s.Source != "recovery" && intakeLevels[s.Level] < intakeLevels[in.MinLevel]) ||
			(len(in.Types) > 0 && s.Source == "alert" && !slices.Contains(in.Types, s.Type)) {
			continue
		}
		if !m.mayRead(ctx, in.ActorID, s) {
			continue
		}
		if err := m.intakeOne(ctx, id, in, s); err != nil {
			slog.Warn("work: alert intake failed", "project", id, "error", err)
		}
	}
}

// mayRead says whether the acting person may read the signal's alert or
// recovery run now.
func (m *Module) mayRead(ctx context.Context, actorID string, s Signal) bool {
	u, ok := m.principal(ctx, actorID)
	if !ok {
		return false
	}
	switch s.Source {
	case "alert":
		return m.CanReadAlert != nil && s.AlertID != "" &&
			m.CanReadAlert(ctx, u.ID, AlertRef{ID: s.AlertID, Type: s.Type, EnvironmentID: s.EnvironmentID, ResourceKind: s.ResourceKind, ResourceID: s.ResourceID})
	case "recovery":
		if !uuidPattern.MatchString(s.RunID) {
			return false
		}
		r, _ := http.NewRequestWithContext(platform.WithUser(platform.WithoutFlowRun(ctx), u), "GET", "http://core/api/recovery", nil)
		code, _, err := m.callJSON(r.Context(), r, "GET", "/api/recovery/runs/"+url.PathEscape(s.RunID), nil)
		return err == nil && code == 200
	case "case":
		// The Cases page's own visibility: Servers, assignment, sharing.
		if !uuidPattern.MatchString(s.CaseID) {
			return false
		}
		r, _ := http.NewRequestWithContext(platform.WithUser(platform.WithoutFlowRun(ctx), u), "GET", "http://core/api/cases", nil)
		code, _, err := m.callJSON(r.Context(), r, "GET", "/api/cases/"+url.PathEscape(s.CaseID), nil)
		return err == nil && code == 200
	}
	return false
}

func (m *Module) intakeOne(ctx context.Context, projectID string, in AlertIntake, s Signal) error {
	u, ok := m.principal(ctx, in.ActorID)
	if !ok {
		return fmt.Errorf("the person issues are opened as may no longer act here")
	}
	actx := platform.WithAutomation(platform.WithUser(platform.WithoutFlowRun(ctx), u), "work.intake:"+projectID)
	r, _ := http.NewRequestWithContext(actx, "POST", "http://core/api/work", nil)
	call := func(method, path string, body any, out any) error {
		code, b, err := m.callJSON(actx, r, method, path, body)
		if err != nil {
			return err
		}
		if code >= 300 {
			return fmt.Errorf("%s %s: %d %s", method, path, code, Cut(string(b), 200))
		}
		if out != nil {
			return json.Unmarshal(b, out)
		}
		return nil
	}
	var linkID int64
	var issueID *string
	var trashed bool
	_ = m.DB.QueryRow(ctx, `SELECT l.id,l.issue_id::text,COALESCE(i.deleted_at IS NOT NULL,false) FROM work_alert_links l LEFT JOIN work_issues i ON i.id=l.issue_id AND i.tenant_id=l.tenant_id
 WHERE l.tenant_id=$1 AND l.project_id::text=$2 AND l.fingerprint=$3 AND l.resolved_at IS NULL`,
		tenantOf(ctx), projectID, s.Key).Scan(&linkID, &issueID, &trashed)
	if linkID != 0 && issueID == nil {
		// Another Core claimed it and is opening the issue.
		return nil
	}
	if linkID != 0 && trashed {
		// Its issue went to the trash: a new one may open.
		_, _ = m.DB.Exec(ctx, `UPDATE work_alert_links SET resolved_at=now(),updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), linkID)
		linkID = 0
	}
	issue := ""
	if issueID != nil {
		issue = *issueID
	}
	title := Cut(strings.TrimSpace(s.Title), 200)
	switch {
	case linkID != 0 && s.Event == "resolve":
		said := "The alert resolved: "
		if s.Source == "case" {
			said = "The security case was closed: "
		}
		if err := call("POST", "/api/work/issues/"+issue+"/comments", map[string]any{"body": said + title, "visibility": "internal"}, nil); err != nil {
			return err
		}
		if in.ResolveTransition != "" {
			if err := call("POST", "/api/work/issues/"+issue+"/transition", map[string]any{"transition": in.ResolveTransition}, nil); err != nil {
				slog.Warn("work: alert intake could not move the issue along", "error", err)
			}
		}
		_, err := m.DB.Exec(ctx, `UPDATE work_alert_links SET resolved_at=now(),updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), linkID)
		return err
	case linkID != 0 && s.Event == "status":
		_, _ = m.DB.Exec(ctx, `UPDATE work_alert_links SET updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), linkID)
		return call("POST", "/api/work/issues/"+issue+"/comments", map[string]any{"body": "The security case is now " + caseStatusName(s.Status) + ": " + title, "visibility": "internal"}, nil)
	case linkID != 0 && s.Event == "severity":
		_, _ = m.DB.Exec(ctx, `UPDATE work_alert_links SET updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), linkID)
		return call("POST", "/api/work/issues/"+issue+"/comments", map[string]any{"body": "The security case's severity changed (" + s.Level + "): " + title, "visibility": "internal"}, nil)
	case s.Event == "status", s.Event == "severity":
		// Changes to a case with no open issue open nothing.
		return nil
	case linkID != 0:
		what := map[string]string{"escalate": "The alert escalated", "open": "The alert fired again"}[s.Event]
		if what == "" {
			return nil
		}
		_, _ = m.DB.Exec(ctx, `UPDATE work_alert_links SET updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), linkID)
		return call("POST", "/api/work/issues/"+issue+"/comments", map[string]any{"body": what + " (" + s.Level + "): " + title, "visibility": "internal"}, nil)
	case s.Event == "resolve":
		return nil
	}
	// A new issue, with the alert's context as plain text.
	var b strings.Builder
	fmt.Fprintf(&b, "Opened from %s %s.\n\n", map[string]string{"alert": "the alert", "recovery": "the recovery run", "case": "the security case"}[s.Source], "`"+Cut(strings.ReplaceAll(s.Key, "`", "'"), 200)+"`")
	if s.Level != "" {
		fmt.Fprintf(&b, "- Level: %s\n", s.Level)
	}
	if s.Type != "" {
		fmt.Fprintf(&b, "- Type: %s\n", Cut(s.Type, 80))
	}
	if s.ResourceName != "" {
		fmt.Fprintf(&b, "- Affects: %s\n", Cut(s.ResourceName, 200))
	}
	if body := strings.TrimSpace(s.Body); body != "" {
		b.WriteString("\n```\n" + strings.ReplaceAll(Cut(body, 4000), "```", "'''") + "\n```\n")
	}
	if s.Link != "" {
		b.WriteString("\n" + s.Link + "\n")
	}
	if err := m.allow(ctx, "intake:"+projectID, "intake", intakePerMinute); err != nil {
		m.capNote(ctx, projectID, in.ActorID)
		return nil
	}
	// Claim the link first, under its unique index: one Core opens it.
	var claim int64
	if m.DB.QueryRow(ctx, `INSERT INTO work_alert_links(tenant_id,project_id,fingerprint,source) VALUES($1,$2,$3,$4)
 ON CONFLICT (tenant_id,project_id,fingerprint) WHERE resolved_at IS NULL DO NOTHING RETURNING id`, tenantOf(ctx), projectID, s.Key, s.Source).Scan(&claim) != nil {
		return nil
	}
	release := func() {
		// Our own claim, never filled: take it back so the next signal tries.
		_, _ = m.DB.Exec(ctx, `DELETE FROM work_alert_links WHERE tenant_id=$1 AND id=$2 AND issue_id IS NULL`, tenantOf(ctx), claim)
	}
	priority := map[string]string{"critical": "highest", "warning": "high", "info": "medium"}[s.Level]
	if priority == "" {
		priority = "high"
	}
	labels := append([]string{s.Source}, in.Labels...)
	body := map[string]any{"projectId": projectID, "typeId": in.TypeID, "summary": Cut("Alert: "+title, 250), "description": b.String(), "priority": priority, "labels": labels}
	if in.OnCallSchedule != "" && m.OnCall != nil {
		if people, err := m.OnCall(ctx, in.OnCallSchedule); err == nil && len(people) > 0 {
			body["assigneeId"] = people[0]
		}
	}
	var created struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if err := call("POST", "/api/work/issues", body, &created); err != nil && body["assigneeId"] != nil {
		// Whoever is on call may not be assignable here: open it unassigned.
		delete(body, "assigneeId")
		if err := call("POST", "/api/work/issues", body, &created); err != nil {
			release()
			return err
		}
	} else if err != nil {
		release()
		return err
	}
	if s.Source == "alert" && s.AlertID != "" {
		_ = call("POST", "/api/work/issues/"+created.ID+"/refs", map[string]any{"kind": "alert", "ref": s.AlertID}, nil)
		// The Server the alert is about, as its inventory asset, when the
		// acting person may read it.
		if s.EnvironmentID != "" && len(s.EnvironmentID) <= 64 {
			var asset struct {
				ID string `json:"id"`
			}
			if call("GET", "/api/inventory/lookup?key="+url.QueryEscape("environment:"+s.EnvironmentID), nil, &asset) == nil && asset.ID != "" {
				_ = call("POST", "/api/work/issues/"+created.ID+"/refs", map[string]any{"kind": "asset", "ref": asset.ID}, nil)
			}
		}
	}
	_, err := m.DB.Exec(ctx, `UPDATE work_alert_links SET issue_id=$3,updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), claim, created.ID)
	return err
}

// capNote tells the acting person, once a minute per project, that intake
// stopped opening issues for the rest of the minute.
func (m *Module) capNote(ctx context.Context, projectID, actorID string) {
	minute := m.now().Truncate(time.Minute).Unix()
	if last, ok := m.intakeCapped.Load(projectID); ok && last.(int64) == minute {
		return
	}
	m.intakeCapped.Store(projectID, minute)
	var key string
	_ = m.DB.QueryRow(ctx, `SELECT key FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&key)
	_ = m.notify(ctx, Notice{UserID: actorID, Kind: "intake", Title: "Alert Intake Paused: " + key,
		Body: fmt.Sprintf("More than %d alerts a minute reached %s; the rest of this minute's were not opened as issues.", intakePerMinute, key), Link: "#Work%20projects"})
}

// caseStatusName is a security case status in words.
func caseStatusName(s string) string {
	switch s {
	case "new":
		return "New"
	case "investigating":
		return "Investigating"
	case "contained":
		return "Contained"
	case "closed":
		return "Closed"
	}
	return Cut(s, 40)
}
