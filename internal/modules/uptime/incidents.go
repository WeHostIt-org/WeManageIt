package uptime

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Incident is something wrong told to a status page's visitors, with a
// timeline of updates.
type Incident struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Style is Uptime Kuma's: info, warning, danger, primary, light or dark.
	Style string `json:"style"`
	// State is investigating, identified, monitoring or resolved.
	State string `json:"state"`
	// Pinned incidents show at the top of their pages while open.
	Pinned     bool             `json:"pinned"`
	PageIDs    []string         `json:"pageIds"`
	MonitorIDs []string         `json:"monitorIds"`
	StartedAt  time.Time        `json:"startedAt"`
	ResolvedAt *time.Time       `json:"resolvedAt"`
	Updates    []IncidentUpdate `json:"updates"`
	Version    int              `json:"version"`
	UpdatedAt  time.Time        `json:"updatedAt"`
}

// IncidentUpdate is one entry of an incident's timeline. Body is Markdown,
// rendered safely on status pages.
type IncidentUpdate struct {
	ID     int64     `json:"id"`
	State  string    `json:"state"`
	Body   string    `json:"body"`
	At     time.Time `json:"at"`
	Author string    `json:"author"`
}

// IncidentInput opens or changes an incident; Body adds an update with
// State.
type IncidentInput struct {
	Title      string   `json:"title"`
	Style      string   `json:"style"`
	State      string   `json:"state"`
	Pinned     *bool    `json:"pinned"`
	PageIDs    []string `json:"pageIds"`
	MonitorIDs []string `json:"monitorIds"`
	Body       string   `json:"body"`
	Version    int      `json:"version"`
}

var (
	incidentStyles = []string{"info", "warning", "danger", "primary", "light", "dark"}
	incidentStates = []string{"investigating", "identified", "monitoring", "resolved"}
)

func (in *IncidentInput) validate(creating bool) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 200 {
		return errors.New("Give the incident a title of up to 200 characters")
	}
	if in.Style == "" {
		in.Style = "warning"
	}
	if in.State == "" {
		in.State = "investigating"
	}
	if !slices.Contains(incidentStyles, in.Style) || !slices.Contains(incidentStates, in.State) {
		return errors.New("The style is info, warning, danger, primary, light or dark; the state investigating, identified, monitoring or resolved")
	}
	in.Body = strings.TrimSpace(in.Body)
	if creating && in.Body == "" {
		return errors.New("Say what is happening in the first update")
	}
	if utf8.RuneCountInString(in.Body) > 10000 {
		return errors.New("Keep updates under 10000 characters")
	}
	if in.PageIDs == nil {
		in.PageIDs = []string{}
	}
	if in.MonitorIDs == nil {
		in.MonitorIDs = []string{}
	}
	if len(in.PageIDs) > 100 || len(in.MonitorIDs) > 500 {
		return errors.New("Name up to 100 pages and 500 monitors")
	}
	for _, id := range append(slices.Clone(in.PageIDs), in.MonitorIDs...) {
		if !uuidPattern.MatchString(id) {
			return errors.New("Pages and monitors are named by their IDs")
		}
	}
	return nil
}

const incidentColumns = `id::text,title,style,state,pinned,page_ids::text[],monitor_ids::text[],started_at,resolved_at,version,updated_at`

func scanIncident(row pgx.Row) (Incident, error) {
	var i Incident
	err := row.Scan(&i.ID, &i.Title, &i.Style, &i.State, &i.Pinned, &i.PageIDs, &i.MonitorIDs, &i.StartedAt, &i.ResolvedAt, &i.Version, &i.UpdatedAt)
	if i.PageIDs == nil {
		i.PageIDs = []string{}
	}
	if i.MonitorIDs == nil {
		i.MonitorIDs = []string{}
	}
	i.Updates = []IncidentUpdate{}
	return i, err
}

// Incidents lists incidents, newest first, with their updates. pageID
// limits them to one page; since drops those resolved before it.
func (m *Module) Incidents(ctx context.Context, pageID string, since time.Time, limit int) ([]Incident, error) {
	q := `SELECT ` + incidentColumns + ` FROM uptime_incidents WHERE ($1='' OR $1::uuid=ANY(page_ids)) AND (resolved_at IS NULL OR resolved_at>=$2)
 ORDER BY resolved_at IS NOT NULL,started_at DESC LIMIT $3`
	rows, err := m.DB.Query(ctx, q, pageID, since, limit)
	if err != nil {
		return nil, err
	}
	out := []Incident{}
	index := map[string]int{}
	ids := []string{}
	for rows.Next() {
		i, err := scanIncident(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		index[i.ID] = len(out)
		ids = append(ids, i.ID)
		out = append(out, i)
	}
	rows.Close()
	if len(ids) == 0 {
		return out, rows.Err()
	}
	urows, err := m.DB.Query(ctx, `SELECT incident_id::text,id,state,body,at,author FROM uptime_incident_updates WHERE incident_id::text=ANY($1) ORDER BY at DESC,id DESC`, ids)
	if err != nil {
		return nil, err
	}
	defer urows.Close()
	for urows.Next() {
		var iid string
		var u IncidentUpdate
		if err := urows.Scan(&iid, &u.ID, &u.State, &u.Body, &u.At, &u.Author); err != nil {
			return nil, err
		}
		out[index[iid]].Updates = append(out[index[iid]].Updates, u)
	}
	return out, urows.Err()
}

func (m *Module) incidents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := q.Get("page")
	if page != "" && !uuidPattern.MatchString(page) {
		platform.Error(w, 400, "page is a status page's ID")
		return
	}
	days, _ := strconv.Atoi(q.Get("days"))
	if days <= 0 || days > 3650 {
		days = 90
	}
	list, err := m.Incidents(r.Context(), page, m.now().AddDate(0, 0, -days), 200)
	if err != nil {
		platform.Error(w, 500, "Could not load incidents")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) oneIncident(ctx context.Context, id string) (Incident, error) {
	i, err := scanIncident(m.DB.QueryRow(ctx, `SELECT `+incidentColumns+` FROM uptime_incidents WHERE id::text=$1`, id))
	if err != nil {
		return i, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id,state,body,at,author FROM uptime_incident_updates WHERE incident_id=$1 ORDER BY at DESC,id DESC`, i.ID)
	if err != nil {
		return i, err
	}
	defer rows.Close()
	for rows.Next() {
		var u IncidentUpdate
		if err := rows.Scan(&u.ID, &u.State, &u.Body, &u.At, &u.Author); err != nil {
			return i, err
		}
		i.Updates = append(i.Updates, u)
	}
	return i, rows.Err()
}

// saveIncident opens an incident (POST) or changes one (PUT); a body adds
// an update, and the resolved state closes it.
func (m *Module) saveIncident(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	var in IncidentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	creating := id == ""
	if err := in.validate(creating); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the incident")
		return
	}
	defer tx.Rollback(ctx)
	pinned := in.Pinned == nil || *in.Pinned
	u := platform.CurrentUser(r)
	if creating {
		if unreached(w, r, in.MonitorIDs, in.PageIDs) {
			return
		}
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO uptime_incidents(id,title,style,state,pinned,page_ids,monitor_ids,resolved_at,created_by)
 VALUES($1,$2,$3,$4,$5,$6::uuid[],$7::uuid[],CASE WHEN $4='resolved' THEN now() END,NULLIF($8,'')::uuid)`,
			id, in.Title, in.Style, in.State, pinned, in.PageIDs, in.MonitorIDs, u.ID)
	} else {
		var prev string
		var pages, monitors []string
		if !uuidPattern.MatchString(id) || tx.QueryRow(ctx, `SELECT state,page_ids::text[],monitor_ids::text[] FROM uptime_incidents WHERE id=$1 AND version=$2 FOR UPDATE`, id, in.Version).Scan(&prev, &pages, &monitors) != nil {
			platform.Error(w, 409, "This incident changed or was deleted since you opened it; reload and try again")
			return
		}
		// The pages and monitors it had and will have must all be the
		// person's.
		if unreached(w, r, append(monitors, in.MonitorIDs...), append(pages, in.PageIDs...)) {
			return
		}
		_, err = tx.Exec(ctx, `UPDATE uptime_incidents SET title=$2,style=$3,state=$4,pinned=$5,page_ids=$6::uuid[],monitor_ids=$7::uuid[],
 resolved_at=CASE WHEN $4='resolved' THEN COALESCE(resolved_at,now()) END,version=version+1,updated_at=now() WHERE id=$1`,
			id, in.Title, in.Style, in.State, pinned, in.PageIDs, in.MonitorIDs)
		if err == nil && in.Body == "" && prev != in.State {
			in.Body = "Marked " + in.State + "."
		}
	}
	if err == nil && in.Body != "" {
		_, err = tx.Exec(ctx, `INSERT INTO uptime_incident_updates(incident_id,state,body,author) VALUES($1,$2,$3,$4)`, id, in.State, in.Body, u.Username)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "uptime.incident.save", "uptime-incident:"+id, "success", nil, in)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the incident")
		return
	}
	for _, p := range in.PageIDs {
		m.pageChanged(p)
	}
	i, err := m.oneIncident(ctx, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the incident")
		return
	}
	platform.JSON(w, 200, i)
}

func (m *Module) removeIncident(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	id := r.PathValue("id")
	var pages, monitors []string
	if err := m.DB.QueryRow(r.Context(), `SELECT page_ids::text[],monitor_ids::text[] FROM uptime_incidents WHERE id::text=$1`, id).Scan(&pages, &monitors); err != nil {
		platform.Error(w, 404, "Incident not found")
		return
	}
	if unreached(w, r, monitors, pages) {
		return
	}
	if err := m.DB.QueryRow(r.Context(), `DELETE FROM uptime_incidents WHERE id::text=$1 RETURNING page_ids::text[]`, id).Scan(&pages); err != nil {
		platform.Error(w, 404, "Incident not found")
		return
	}
	platform.Audit(m.DB, r, "uptime.incident.delete", "uptime-incident:"+id, "success")
	for _, p := range pages {
		m.pageChanged(p)
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
