package work

// Alert intake (WK5): a project can open an issue for alerts (including
// security detections, which are alerts of their own types) and recovery
// runs that need someone. One issue per alert key while it is open:
// repeats and escalations add a comment, a resolved alert adds one and,
// when set, moves the issue along. Everything is done through Core's API
// as the project's chosen person, with their rights now, so it has its
// own history, notifications and audit entries. The alert's text is
// hostile: it is cut, and kept as text.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// AlertIntake is a project's rules for opening issues from alerts.
type AlertIntake struct {
	Enabled bool `json:"enabled"`
	// Sources are alert and recovery.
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

// Signal is an alert or recovery run change that may open an issue.
type Signal struct {
	// Source is alert or recovery.
	Source string
	// Key is the fingerprint: an alert's key, or recovery:<run>.
	Key string
	// Event is open, escalate or resolve.
	Event        string
	Type, Level  string
	Title, Body  string
	AlertID      string
	ResourceName string
	Link         string
}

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
		if s != "alert" && s != "recovery" {
			return in, refuse(400, "sources are alert and recovery")
		}
	}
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
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change its alert intake")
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

// Intake opens, comments on or resolves issues for a signal, in every
// project of the context's tenant that takes it. Call it after the
// signal's change committed.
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
		if !slices.Contains(in.Sources, s.Source) || (s.Source == "alert" && intakeLevels[s.Level] < intakeLevels[in.MinLevel]) ||
			(len(in.Types) > 0 && s.Source == "alert" && !slices.Contains(in.Types, s.Type)) {
			continue
		}
		if err := m.intakeOne(ctx, id, in, s); err != nil {
			slog.Warn("work: alert intake failed", "project", id, "error", err)
		}
	}
}

func (m *Module) intakeOne(ctx context.Context, projectID string, in AlertIntake, s Signal) error {
	u, ok := m.principal(ctx, in.ActorID)
	if !ok {
		return fmt.Errorf("the person issues are opened as may no longer act here")
	}
	actx := platform.WithUser(platform.WithoutFlowRun(ctx), u)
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
	var issueID string
	_ = m.DB.QueryRow(ctx, `SELECT id,issue_id::text FROM work_alert_links WHERE tenant_id=$1 AND project_id::text=$2 AND fingerprint=$3 AND resolved_at IS NULL`,
		tenantOf(ctx), projectID, s.Key).Scan(&linkID, &issueID)
	title := Cut(strings.TrimSpace(s.Title), 200)
	switch {
	case linkID != 0 && s.Event == "resolve":
		if err := call("POST", "/api/work/issues/"+issueID+"/comments", map[string]any{"body": "The alert resolved: " + title, "visibility": "internal"}, nil); err != nil {
			return err
		}
		if in.ResolveTransition != "" {
			if err := call("POST", "/api/work/issues/"+issueID+"/transition", map[string]any{"transition": in.ResolveTransition}, nil); err != nil {
				slog.Warn("work: alert intake could not move the issue along", "error", err)
			}
		}
		_, err := m.DB.Exec(ctx, `UPDATE work_alert_links SET resolved_at=now(),updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), linkID)
		return err
	case linkID != 0:
		what := map[string]string{"escalate": "The alert escalated", "open": "The alert fired again"}[s.Event]
		if what == "" {
			return nil
		}
		_, _ = m.DB.Exec(ctx, `UPDATE work_alert_links SET updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), linkID)
		return call("POST", "/api/work/issues/"+issueID+"/comments", map[string]any{"body": what + " (" + s.Level + "): " + title, "visibility": "internal"}, nil)
	case s.Event == "resolve":
		return nil
	}
	// A new issue, with the alert's context as plain text.
	var b strings.Builder
	fmt.Fprintf(&b, "Opened from %s %s.\n\n", map[string]string{"alert": "the alert", "recovery": "the recovery run"}[s.Source], "`"+Cut(strings.ReplaceAll(s.Key, "`", "'"), 200)+"`")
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
			return err
		}
	} else if err != nil {
		return err
	}
	if s.Source == "alert" && s.AlertID != "" {
		_ = call("POST", "/api/work/issues/"+created.ID+"/refs", map[string]any{"kind": "alert", "ref": s.AlertID}, nil)
	}
	_, err := m.DB.Exec(ctx, `INSERT INTO work_alert_links(tenant_id,project_id,fingerprint,issue_id,source) VALUES($1,$2,$3,$4,$5)`,
		tenantOf(ctx), projectID, s.Key, created.ID, s.Source)
	return err
}

// recoveryLink is where a recovery run opens.
func recoveryLink(runID string) string { return "#Recovery%20runs?run=" + url.QueryEscape(runID) }
