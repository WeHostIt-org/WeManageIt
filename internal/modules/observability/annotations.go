package observability

// Native annotations: on one dashboard (optionally one panel) or
// organization-wide, found by tags. Reads are filtered by the caller's
// environment scope when an annotation names an environment.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/query"
)

// AnnotationInput creates or changes an annotation.
type AnnotationInput struct {
	DashboardID   string   `json:"dashboardId"`
	PanelID       string   `json:"panelId"`
	Time          int64    `json:"time"`
	TimeEnd       *int64   `json:"timeEnd"`
	Tags          []string `json:"tags"`
	Text          string   `json:"text"`
	EnvironmentID string   `json:"environmentId"`
}

func checkAnnotation(in *AnnotationInput) string {
	if in.DashboardID != "" {
		if _, err := uuid.Parse(in.DashboardID); err != nil {
			return "dashboardId is not a dashboard ID"
		}
	}
	if in.EnvironmentID != "" {
		if _, err := uuid.Parse(in.EnvironmentID); err != nil {
			return "environmentId is not an environment ID"
		}
	}
	if in.Time <= 0 {
		in.Time = time.Now().UnixMilli()
	}
	if in.TimeEnd != nil && *in.TimeEnd < in.Time {
		return "timeEnd must not be before time"
	}
	if len(in.Text) > 10000 {
		return "text: at most 10000 characters"
	}
	if len(in.PanelID) > 64 {
		return "panelId: at most 64 characters"
	}
	if len(in.Tags) > 32 {
		return "At most 32 tags"
	}
	tags := []string{}
	for _, t := range in.Tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len(t) > 100 {
			return "tags: at most 100 characters each"
		}
		if !contains(tags, t) {
			tags = append(tags, t)
		}
	}
	in.Tags = tags
	if in.DashboardID == "" && len(in.Tags) == 0 {
		return "An organization-wide annotation needs at least one tag"
	}
	return ""
}

func (m *Module) listAnnotations(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	q := r.URL.Query()
	now := time.Now()
	from, err := ParseTime(q.Get("from"), now, false)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	to, err := ParseTime(q.Get("to"), now, true)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if q.Get("from") == "" {
		from = to.Add(-6 * time.Hour)
	}
	dashboard := q.Get("dashboard")
	if dashboard == "" {
		dashboard = q.Get("dashboardId")
	}
	if dashboard != "" {
		if _, err := uuid.Parse(dashboard); err != nil {
			platform.Error(w, 400, "dashboard is not a dashboard ID")
			return
		}
	}
	tags := []string{}
	for _, t := range q["tags"] {
		for _, x := range strings.Split(t, ",") {
			if x = strings.TrimSpace(x); x != "" {
				tags = append(tags, x)
			}
		}
	}
	scope, err := query.ScopeFor(r, m.DB, false)
	if err != nil {
		platform.Error(w, 500, "Scope could not be determined")
		return
	}
	// Grafana's rules: every tag must match unless matchAny=true.
	filter := AnnotationFilter{Tags: tags, MatchAny: q.Get("matchAny") == "true", PanelID: q.Get("panelId")}
	if len(filter.PanelID) > 64 {
		platform.Error(w, 400, "panelId holds up to 64 characters")
		return
	}
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			platform.Error(w, 400, "limit is a positive number")
			return
		}
		filter.Limit = n
	}
	list, err := m.annotationsFiltered(r.Context(), from.UnixMilli(), to.UnixMilli(), dashboard, filter, scope)
	if err != nil {
		platform.Error(w, 500, "Annotations could not be read")
		return
	}
	if list == nil {
		list = []Annotation{}
	}
	platform.JSON(w, 200, list)
}

// mayUseEnvironment checks the caller reaches an annotation's environment.
func (m *Module) mayUseEnvironment(r *http.Request, env string) bool {
	if env == "" {
		return true
	}
	scope, err := query.ScopeFor(r, m.DB, false)
	return err == nil && (scope.All || contains(scope.Environments, env))
}

func (m *Module) createAnnotation(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	var in AnnotationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := checkAnnotation(&in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if !m.mayUseEnvironment(r, in.EnvironmentID) {
		platform.Error(w, 403, "That environment is not available to you")
		return
	}
	by := user(r).Username
	if by == "" {
		by = user(r).ID
	}
	var a Annotation
	if err := m.DB.QueryRow(r.Context(), `INSERT INTO obs_annotations(dashboard_id, panel_id, time_ms, time_end_ms, tags, text, environment_id, created_by)
		VALUES($1::uuid,$2,$3,$4,$5,$6,$7::uuid,$8) RETURNING id`, nullable(in.DashboardID), in.PanelID, in.Time, in.TimeEnd, in.Tags, in.Text,
		nullable(in.EnvironmentID), by).Scan(&a.ID); err != nil {
		platform.Error(w, 500, "The annotation could not be saved")
		return
	}
	a.DashboardID, a.PanelID, a.Time, a.TimeEnd, a.Tags, a.Text, a.EnvironmentID, a.CreatedBy = in.DashboardID, in.PanelID, in.Time, in.TimeEnd, in.Tags, in.Text, in.EnvironmentID, by
	m.audit(r, "observability.annotation.create", "annotation:"+strconv.FormatInt(a.ID, 10), "success", map[string]any{"dashboardId": in.DashboardID, "tags": in.Tags})
	platform.JSON(w, 201, a)
}

// ownAnnotation checks the annotation exists and the caller created it or
// is an administrator.
func (m *Module) ownAnnotation(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		platform.Error(w, 404, "Annotation not found")
		return 0, false
	}
	var by, env string
	if err := m.DB.QueryRow(r.Context(), `SELECT created_by, coalesce(environment_id::text,'') FROM obs_annotations WHERE id=$1`, id).Scan(&by, &env); err != nil {
		platform.Error(w, 404, "Annotation not found")
		return 0, false
	}
	if !isAdmin(r) && by != user(r).Username && by != user(r).ID {
		platform.Error(w, 403, "Only its author or an administrator can change this annotation")
		return 0, false
	}
	if !m.mayUseEnvironment(r, env) {
		platform.Error(w, 404, "Annotation not found")
		return 0, false
	}
	return id, true
}

func (m *Module) updateAnnotation(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	id, ok := m.ownAnnotation(w, r)
	if !ok {
		return
	}
	var in AnnotationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := checkAnnotation(&in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if !m.mayUseEnvironment(r, in.EnvironmentID) {
		platform.Error(w, 403, "That environment is not available to you")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE obs_annotations SET dashboard_id=$2::uuid, panel_id=$3, time_ms=$4, time_end_ms=$5, tags=$6, text=$7,
		environment_id=$8::uuid WHERE id=$1`, id, nullable(in.DashboardID), in.PanelID, in.Time, in.TimeEnd, in.Tags, in.Text, nullable(in.EnvironmentID)); err != nil {
		platform.Error(w, 500, "The annotation could not be saved")
		return
	}
	m.audit(r, "observability.annotation.update", "annotation:"+strconv.FormatInt(id, 10), "success", nil)
	platform.JSON(w, 200, Annotation{ID: id, DashboardID: in.DashboardID, PanelID: in.PanelID, Time: in.Time, TimeEnd: in.TimeEnd, Tags: in.Tags,
		Text: in.Text, EnvironmentID: in.EnvironmentID})
}

func (m *Module) deleteAnnotation(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	id, ok := m.ownAnnotation(w, r)
	if !ok {
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM obs_annotations WHERE id=$1`, id)
	m.audit(r, "observability.annotation.delete", "annotation:"+strconv.FormatInt(id, 10), "success", nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
