package incidents

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Review is a post-incident review: Markdown sections, a state and the
// public status page incident it links.
type Review struct {
	IncidentID           string            `json:"incidentId"`
	State                string            `json:"state"`
	OwnerID              string            `json:"ownerId,omitempty"`
	Owner                string            `json:"owner,omitempty"`
	DueAt                *time.Time        `json:"dueAt"`
	Sections             map[string]string `json:"sections"`
	StatusPageIncidentID string            `json:"statusPageIncidentId,omitempty"`
	PublishedAt          *time.Time        `json:"publishedAt"`
	PublishedBy          string            `json:"publishedBy,omitempty"`
	Version              int               `json:"version"`
	UpdatedAt            time.Time         `json:"updatedAt"`
	// Pinned are the incident's pinned timeline entries, to seed it.
	Pinned []Event `json:"pinned"`
}

// ReviewSections are the review's parts, all Markdown.
var ReviewSections = []string{"summary", "impact", "rootCause", "trigger", "resolution", "wentWell", "wentBadly", "lucky"}

// ActionItem is a follow-up from a review.
type ActionItem struct {
	ID          string     `json:"id"`
	IncidentID  string     `json:"incidentId"`
	Number      int64      `json:"number,omitempty"`
	Title       string     `json:"title"`
	OwnerID     string     `json:"ownerId,omitempty"`
	Owner       string     `json:"owner,omitempty"`
	DueOn       string     `json:"dueOn,omitempty"`
	State       string     `json:"state"`
	ExternalURL string     `json:"externalUrl"`
	Priority    string     `json:"priority"`
	CreatedAt   time.Time  `json:"createdAt"`
	DoneAt      *time.Time `json:"doneAt"`
	Version     int        `json:"version"`
}

func (m *Module) registerReviews(private *http.ServeMux) {
	private.HandleFunc("GET /api/incidents/{id}/review", m.getReview)
	private.HandleFunc("PUT /api/incidents/{id}/review", m.putReview)
	private.HandleFunc("POST /api/incidents/{id}/review/publish", m.reviewState("published"))
	private.HandleFunc("POST /api/incidents/{id}/review/reopen", m.reviewState("draft"))
	private.HandleFunc("GET /api/incidents/{id}/action-items", m.listItems)
	private.HandleFunc("POST /api/incidents/{id}/action-items", m.saveItem)
	private.HandleFunc("PATCH /api/incidents/{id}/action-items/{item}", m.saveItem)
	private.HandleFunc("DELETE /api/incidents/{id}/action-items/{item}", m.deleteItem)
	private.HandleFunc("GET /api/action-items", m.allItems)
	private.HandleFunc("POST /api/incidents/{id}/status-page", m.statusPage)
	private.HandleFunc("GET /api/incidents/reports", m.reports)
}

// openReview creates a draft review for SEV1–2 incidents when they
// resolve, owned by the commander, due in five business days.
func (m *Module) openReview(ctx context.Context, tx pgx.Tx, id string) error {
	var severity int
	var merged bool
	if err := tx.QueryRow(ctx, `SELECT severity,merged_into IS NOT NULL FROM incidents WHERE id::text=$1`, id).Scan(&severity, &merged); err != nil || severity > 2 || merged {
		return err
	}
	due := m.now()
	for added := 0; added < 5; {
		due = due.AddDate(0, 0, 1)
		if d := due.Weekday(); d != time.Saturday && d != time.Sunday {
			added++
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO incident_reviews(incident_id,owner_id,due_at) VALUES($1::uuid,(SELECT user_id FROM incident_responders WHERE incident_id=$1::uuid AND role='commander'),$2) ON CONFLICT DO NOTHING`, id, due)
	return err
}

func (m *Module) loadReview(ctx context.Context, id string) (Review, error) {
	var rv Review
	err := m.DB.QueryRow(ctx, `SELECT r.incident_id::text,r.state,COALESCE(r.owner_id::text,''),COALESCE(o.username,''),r.due_at,r.sections,COALESCE(r.status_page_incident_id::text,''),r.published_at,COALESCE(p.username,''),r.version,r.updated_at
 FROM incident_reviews r LEFT JOIN users o ON o.id=r.owner_id LEFT JOIN users p ON p.id=r.published_by WHERE r.incident_id::text=$1`, id).
		Scan(&rv.IncidentID, &rv.State, &rv.OwnerID, &rv.Owner, &rv.DueAt, &rv.Sections, &rv.StatusPageIncidentID, &rv.PublishedAt, &rv.PublishedBy, &rv.Version, &rv.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return rv, errNotFound
	}
	if rv.Sections == nil {
		rv.Sections = map[string]string{}
	}
	rv.Pinned = []Event{}
	rows, err2 := m.DB.Query(ctx, `SELECT `+eventColumns+` FROM incident_events WHERE incident_id::text=$1 AND pinned AND NOT deleted ORDER BY at`, id)
	if err2 == nil {
		for rows.Next() {
			if e, err := scanEvent(rows); err == nil {
				rv.Pinned = append(rv.Pinned, e)
			}
		}
		rows.Close()
	}
	return rv, err
}

func (m *Module) getReview(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.load(w, r)
	if !ok {
		return
	}
	rv, err := m.loadReview(r.Context(), i.ID)
	if err != nil {
		if errors.Is(err, errNotFound) {
			platform.Error(w, 404, "No review yet")
			return
		}
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, rv)
}

func (m *Module) putReview(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.loadFor(w, r, "review")
	if !ok {
		return
	}
	var in Review
	if !platform.Decode(w, r, &in) {
		return
	}
	for k, v := range in.Sections {
		if !slices.Contains(ReviewSections, k) || len(v) > 50000 {
			platform.Error(w, 400, "Sections are summary, impact, rootCause, trigger, resolution, wentWell, wentBadly and lucky, each at most 50,000 characters")
			return
		}
	}
	ctx := r.Context()
	if !m.memberKnown(ctx, in.OwnerID) {
		platform.Error(w, 400, "Unknown owner")
		return
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var state string
		var version int
		err := tx.QueryRow(ctx, `SELECT state,version FROM incident_reviews WHERE incident_id::text=$1 FOR UPDATE`, i.ID).Scan(&state, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			if in.Version != 0 {
				return httpError{409, "The review changed since you loaded it"}
			}
			_, err = tx.Exec(ctx, `INSERT INTO incident_reviews(incident_id,owner_id,sections) VALUES($1,NULLIF($2,'')::uuid,$3)`, i.ID, in.OwnerID, in.Sections)
		} else if err == nil {
			if state == "published" {
				return httpError{409, "A published review is read-only; reopen it first"}
			}
			if version != in.Version {
				return httpError{409, "The review changed since you loaded it"}
			}
			reviewState := "draft"
			if in.State == "in_review" {
				reviewState = "in_review"
			}
			_, err = tx.Exec(ctx, `UPDATE incident_reviews SET sections=$2,owner_id=NULLIF($3,'')::uuid,state=$4,due_at=COALESCE($5,due_at),version=version+1,updated_at=now() WHERE incident_id::text=$1`,
				i.ID, in.Sections, in.OwnerID, reviewState, in.DueAt)
		}
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.review.save", i.ID, "success", nil, map[string]any{"state": in.State})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	rv, _ := m.loadReview(ctx, i.ID)
	platform.JSON(w, 200, rv)
}

func (m *Module) reviewState(to string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		i, v, ok := m.loadFor(w, r, "review")
		if !ok {
			return
		}
		ctx := r.Context()
		rv, err := m.loadReview(ctx, i.ID)
		if err != nil {
			platform.Error(w, 404, "No review yet")
			return
		}
		if !(v.manager || v.admin() || rv.OwnerID == v.user.ID || i.Commander == v.user.Username) {
			platform.Error(w, 403, "The commander, the review's owner or Incident management publishes it")
			return
		}
		err = m.tx(ctx, func(tx pgx.Tx) error {
			var e error
			if to == "published" {
				_, e = tx.Exec(ctx, `UPDATE incident_reviews SET state='published',published_at=now(),published_by=$2,version=version+1,updated_at=now() WHERE incident_id::text=$1`, i.ID, v.user.ID)
				if e == nil {
					m.afterCommit(ctx, "incident.review.published", i.ID)
				}
			} else {
				_, e = tx.Exec(ctx, `UPDATE incident_reviews SET state='draft',version=version+1,updated_at=now() WHERE incident_id::text=$1`, i.ID)
			}
			if e != nil {
				return e
			}
			if _, e = addEvent(ctx, tx, i.ID, "review", actorOf(v.user), "", map[string]any{"state": to}); e != nil {
				return e
			}
			return platform.AuditTx(ctx, tx, r, "incident.review."+map[string]string{"published": "publish", "draft": "reopen"}[to], i.ID, "success", nil, nil)
		})
		if err != nil {
			m.writeErr(w, err)
			return
		}
		rv, _ = m.loadReview(ctx, i.ID)
		platform.JSON(w, 200, rv)
	}
}

const itemColumns = `a.id::text,a.incident_id::text,i.number,a.title,COALESCE(a.owner_id::text,''),COALESCE(u.username,''),COALESCE(to_char(a.due_on,'YYYY-MM-DD'),''),a.state,a.external_url,a.priority,a.created_at,a.done_at,a.version`

func scanItem(row interface{ Scan(...any) error }) (ActionItem, error) {
	var a ActionItem
	err := row.Scan(&a.ID, &a.IncidentID, &a.Number, &a.Title, &a.OwnerID, &a.Owner, &a.DueOn, &a.State, &a.ExternalURL, &a.Priority, &a.CreatedAt, &a.DoneAt, &a.Version)
	return a, err
}

func (m *Module) items(ctx context.Context, where string, args ...any) []ActionItem {
	out := []ActionItem{}
	rows, err := m.DB.Query(ctx, `SELECT `+itemColumns+` FROM incident_action_items a JOIN incidents i ON i.id=a.incident_id LEFT JOIN users u ON u.id=a.owner_id WHERE `+where+` ORDER BY a.state='open' DESC,a.due_on NULLS LAST,a.created_at`, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		if a, err := scanItem(rows); err == nil {
			out = append(out, a)
		}
	}
	return out
}

func (m *Module) listItems(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.load(w, r)
	if !ok {
		return
	}
	platform.JSON(w, 200, m.items(r.Context(), `a.incident_id::text=$1`, i.ID))
}

// actionItemsFor are a person's open items on incidents they may read.
func (m *Module) actionItemsFor(ctx context.Context, r *http.Request, userID string) []ActionItem {
	return m.visibleItems(r, m.items(ctx, `a.owner_id::text=$1 AND a.state='open'`, userID))
}

func (m *Module) visibleItems(r *http.Request, list []ActionItem) []ActionItem {
	ids := []string{}
	for _, a := range list {
		ids = append(ids, a.IncidentID)
	}
	visible := m.Visible(r, uniq(ids))
	out := []ActionItem{}
	for _, a := range list {
		if visible[a.IncidentID] {
			out = append(out, a)
		}
	}
	return out
}

func (m *Module) allItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	owner := q.Get("owner")
	if owner == "me" {
		owner = platform.CurrentUser(r).ID
	}
	state := q.Get("state")
	if state == "" {
		state = "open"
	}
	if !slices.Contains([]string{"open", "done", "wontfix", "all"}, state) {
		platform.Error(w, 400, "state must be open, done, wontfix or all")
		return
	}
	list := m.items(r.Context(), `($1='' OR a.owner_id::text=$1) AND ($2='all' OR a.state=$2)`, owner, state)
	if len(list) > 500 {
		list = list[:500]
	}
	platform.JSON(w, 200, m.visibleItems(r, list))
}

// ActionItemInput adds or changes an action item.
type ActionItemInput struct {
	Title       *string `json:"title"`
	OwnerID     *string `json:"ownerId"`
	DueOn       *string `json:"dueOn"`
	State       *string `json:"state"`
	ExternalURL *string `json:"externalUrl"`
	Priority    *string `json:"priority"`
	Version     int     `json:"version"`
}

func (m *Module) saveItem(w http.ResponseWriter, r *http.Request) {
	i, v, ok := m.loadFor(w, r, "review")
	if !ok {
		return
	}
	var in ActionItemInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("item")
	cur := ActionItem{State: "open", Priority: "normal"}
	if id != "" {
		list := m.items(ctx, `a.id::text=$1 AND a.incident_id::text=$2`, id, i.ID)
		if len(list) == 0 {
			platform.Error(w, 404, "Action item not found")
			return
		}
		cur = list[0]
		if cur.Version != in.Version {
			platform.Error(w, 409, "The action item changed since you loaded it")
			return
		}
	}
	if in.Title != nil {
		cur.Title = strings.TrimSpace(*in.Title)
	}
	if in.OwnerID != nil {
		cur.OwnerID = *in.OwnerID
	}
	if in.DueOn != nil {
		cur.DueOn = *in.DueOn
	}
	if in.State != nil {
		cur.State = *in.State
	}
	if in.ExternalURL != nil {
		cur.ExternalURL = strings.TrimSpace(*in.ExternalURL)
	}
	if in.Priority != nil {
		cur.Priority = *in.Priority
	}
	if cur.Title == "" || len(cur.Title) > 200 || !slices.Contains([]string{"open", "done", "wontfix"}, cur.State) || !slices.Contains([]string{"high", "normal", "low"}, cur.Priority) {
		platform.Error(w, 400, "An action item needs a title of up to 200 characters; state open, done or wontfix; priority high, normal or low")
		return
	}
	if cur.DueOn != "" {
		if _, err := time.Parse("2006-01-02", cur.DueOn); err != nil {
			platform.Error(w, 400, "dueOn is a date, YYYY-MM-DD")
			return
		}
	}
	if cur.ExternalURL != "" {
		if u, err := url.Parse(cur.ExternalURL); err != nil || u.Scheme != "https" || u.Host == "" {
			platform.Error(w, 400, "externalUrl must be an https:// address")
			return
		}
	}
	if !m.memberKnown(ctx, cur.OwnerID) {
		platform.Error(w, 400, "Unknown owner")
		return
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var err error
		if id == "" {
			id = newID()
			_, err = tx.Exec(ctx, `INSERT INTO incident_action_items(id,incident_id,title,owner_id,due_on,state,external_url,priority,created_by) VALUES($1,$2,$3,NULLIF($4,'')::uuid,NULLIF($5,'')::date,$6,$7,$8,$9)`,
				id, i.ID, cur.Title, cur.OwnerID, cur.DueOn, cur.State, cur.ExternalURL, cur.Priority, v.user.ID)
			if err == nil {
				m.afterCommit(ctx, "incident.action_item.created", i.ID)
			}
		} else {
			_, err = tx.Exec(ctx, `UPDATE incident_action_items SET title=$2,owner_id=NULLIF($3,'')::uuid,due_on=NULLIF($4,'')::date,state=$5,external_url=$6,priority=$7,
 done_at=CASE WHEN $5='open' THEN NULL ELSE COALESCE(done_at,now()) END,version=version+1 WHERE id::text=$1`, id, cur.Title, cur.OwnerID, cur.DueOn, cur.State, cur.ExternalURL, cur.Priority)
		}
		if err != nil {
			return httpError{400, "Unknown owner"}
		}
		return platform.AuditTx(ctx, tx, r, "incident.action_item.save", i.ID, "success", nil, cur)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	list := m.items(ctx, `a.id::text=$1`, id)
	status := 200
	if r.PathValue("item") == "" {
		status = 201
	}
	if len(list) == 1 {
		platform.JSON(w, status, list[0])
		return
	}
	platform.JSON(w, status, map[string]string{"id": id})
}

func (m *Module) deleteItem(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.loadFor(w, r, "review")
	if !ok {
		return
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM incident_action_items WHERE id::text=$1 AND incident_id::text=$2`, r.PathValue("item"), i.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{404, "Action item not found"}
		}
		return platform.AuditTx(r.Context(), tx, r, "incident.action_item.delete", i.ID, "success", map[string]any{"item": r.PathValue("item")}, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// StatusPageLink links or creates a public status page incident. The
// public text is what is sent here, never the internal title or notes.
type StatusPageLink struct {
	UptimeIncidentID string   `json:"uptimeIncidentId"`
	Title            string   `json:"title"`
	Body             string   `json:"body"`
	State            string   `json:"state"`
	PageIDs          []string `json:"pageIds"`
	MonitorIDs       []string `json:"monitorIds"`
}

func (m *Module) statusPage(w http.ResponseWriter, r *http.Request) {
	i, v, ok := m.loadFor(w, r, "statuspage")
	if !ok {
		return
	}
	var in StatusPageLink
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	write := platform.Reaching(r, "write")
	for _, p := range in.PageIDs {
		if !write("status-page", p) {
			platform.Error(w, 403, "You do not have write access to every status page this names")
			return
		}
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		id := in.UptimeIncidentID
		if id == "" {
			in.Title = strings.TrimSpace(in.Title)
			if in.Title == "" || len(in.Title) > 200 || strings.TrimSpace(in.Body) == "" || len(in.Body) > 20000 {
				return httpError{400, "A status page incident needs a public title (up to 200 characters) and a first update"}
			}
			if in.State == "" {
				in.State = "investigating"
			}
			if !slices.Contains([]string{"investigating", "identified", "monitoring", "resolved"}, in.State) {
				return httpError{400, "state must be investigating, identified, monitoring or resolved"}
			}
			id = newID()
			if in.PageIDs == nil {
				in.PageIDs = []string{}
			}
			if in.MonitorIDs == nil {
				in.MonitorIDs = []string{}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO uptime_incidents(id,title,state,page_ids,monitor_ids,created_by) VALUES($1,$2,$3,$4::uuid[],$5::uuid[],$6)`, id, in.Title, in.State, in.PageIDs, in.MonitorIDs, v.user.ID); err != nil {
				return httpError{400, "Unknown status page or monitor"}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO uptime_incident_updates(incident_id,state,body,author) VALUES($1,$2,$3,$4)`, id, in.State, in.Body, v.user.Username); err != nil {
				return err
			}
		} else {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_incidents WHERE id::text=$1)`, id).Scan(&exists); err != nil || !exists {
				return httpError{404, "Status page incident not found"}
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO incident_reviews(incident_id,status_page_incident_id) VALUES($1,$2) ON CONFLICT(incident_id) DO UPDATE SET status_page_incident_id=$2,version=incident_reviews.version+1,updated_at=now()`, i.ID, id); err != nil {
			return err
		}
		if _, err := addEvent(ctx, tx, i.ID, "status_page", actorOf(v.user), "", map[string]any{"uptimeIncidentId": id}); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.status_page", i.ID, "success", nil, map[string]any{"uptimeIncidentId": id})
	})
	m.respond(w, r, nil, i.ID, err)
}

// IncidentReport is MTTA and MTTR (§4.9) over a period, grouped.
type IncidentReport struct {
	From   time.Time     `json:"from"`
	To     time.Time     `json:"to"`
	Total  ReportGroup   `json:"total"`
	Groups []ReportGroup `json:"groups"`
	// People are pages per person, with those outside office hours.
	People []PersonLoad `json:"people"`
	// OfficeHours says what counted as office hours, such as
	// "08:00–20:00 Europe/London, Monday to Friday".
	OfficeHours string `json:"officeHours"`
}

// ReportGroup is one group's figures, in seconds.
type ReportGroup struct {
	Key               string  `json:"key"`
	Count             int     `json:"count"`
	MTTA              float64 `json:"mtta"`
	MedianTTA         float64 `json:"medianTta"`
	P90TTA            float64 `json:"p90Tta"`
	MTTR              float64 `json:"mttr"`
	MedianTTR         float64 `json:"medianTtr"`
	P90TTR            float64 `json:"p90Ttr"`
	MTTM              float64 `json:"mttm"`
	AckWithin5Minutes float64 `json:"ackWithin5Minutes"`
	// Acknowledged and Resolved are how many incidents the times come
	// from: with none, the times are 0 and mean nothing.
	Acknowledged int `json:"acknowledged"`
	Resolved     int `json:"resolved"`
}

// PersonLoad is a person's on-call load.
type PersonLoad struct {
	Username string `json:"username"`
	// Pages are messages; Incidents the incidents they were about.
	Pages     int `json:"pages"`
	Incidents int `json:"incidents"`
	OffHours  int `json:"offHours"`
	// OffHoursIncidents woke them outside office hours.
	OffHoursIncidents int `json:"offHoursIncidents"`
	// Acknowledged incidents, and the median seconds from the first page
	// to acknowledging (0 without any).
	Acknowledged int     `json:"acknowledged"`
	MedianTTA    float64 `json:"medianTta"`
	// Failed pages never got through.
	Failed int `json:"failed"`
}

// loads sums up pages per person, most paged first.
func loads(pages []pagedRow, s Settings) []PersonLoad {
	type person struct {
		PersonLoad
		first, acked map[string]time.Time
		off          map[string]bool
	}
	people := map[string]*person{}
	for _, p := range pages {
		x := people[p.user]
		if x == nil {
			x = &person{PersonLoad: PersonLoad{Username: p.user}, first: map[string]time.Time{}, acked: map[string]time.Time{}, off: map[string]bool{}}
			people[p.user] = x
		}
		x.Pages++
		if p.failed {
			x.Failed++
		}
		if s.offHours(p.at) {
			x.OffHours++
			x.off[p.incident] = true
		}
		if at, ok := x.first[p.incident]; !ok || p.at.Before(at) {
			x.first[p.incident] = p.at
		}
		if p.acknowledged != nil {
			x.acked[p.incident] = *p.acknowledged
		}
	}
	out := make([]PersonLoad, 0, len(people))
	for _, x := range people {
		x.Incidents, x.OffHoursIncidents, x.Acknowledged = len(x.first), len(x.off), len(x.acked)
		took := []float64{}
		for incident, at := range x.acked {
			took = append(took, max(at.Sub(x.first[incident]).Seconds(), 0))
		}
		_, x.MedianTTA, _ = stats(took)
		out = append(out, x.PersonLoad)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Pages != out[b].Pages {
			return out[a].Pages > out[b].Pages
		}
		return out[a].Username < out[b].Username
	})
	return out
}

// pagedRow is one page of the report.
type pagedRow struct {
	user, incident string
	at             time.Time
	acknowledged   *time.Time
	failed         bool
}

func stats(values []float64) (mean, median, p90 float64) {
	if len(values) == 0 {
		return 0, 0, 0
	}
	sort.Float64s(values)
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values)), values[len(values)/2], values[int(float64(len(values)-1)*0.9)]
}

func (m *Module) reports(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	to, from := m.now(), m.now().AddDate(0, 0, -30)
	var err error
	if s := q.Get("from"); s != "" {
		if from, err = time.Parse(time.RFC3339, s); err != nil {
			platform.Error(w, 400, "from must be RFC 3339")
			return
		}
	}
	if s := q.Get("to"); s != "" {
		if to, err = time.Parse(time.RFC3339, s); err != nil {
			platform.Error(w, 400, "to must be RFC 3339")
			return
		}
	}
	if !to.After(from) || to.Sub(from) > 400*24*time.Hour {
		platform.Error(w, 400, "to must be after from, at most 400 days later")
		return
	}
	groupBy := q.Get("groupBy")
	if groupBy == "" {
		groupBy = "severity"
	}
	if !slices.Contains([]string{"severity", "source", "team", "week", "asset"}, groupBy) {
		platform.Error(w, 400, "groupBy is severity, source, team, week or asset")
		return
	}
	ctx := r.Context()
	// Merged incidents, incidents suppressed for their whole life and
	// retroactive records (opened already resolved) are left out.
	rows, err := m.DB.Query(ctx, `SELECT `+incidentColumns+`,COALESCE((SELECT g.name FROM escalation_policies p JOIN iam_groups g ON g.id=p.team_id WHERE p.id=i.escalation_policy_id),'')
 FROM incidents i WHERE i.triggered_at>=$1 AND i.triggered_at<$2 AND i.merged_into IS NULL AND NOT (i.suppressed<>'' AND i.acknowledged_at IS NULL AND i.state='resolved')
 AND NOT (i.source='manual' AND i.resolved_at IS NOT NULL AND i.resolved_at<=i.triggered_at) ORDER BY i.number LIMIT 20000`, from, to)
	if err != nil {
		platform.Error(w, 500, "Could not load incidents")
		return
	}
	list := []*Incident{}
	teams := map[string]string{}
	for rows.Next() {
		var i Incident
		var team string
		err := rows.Scan(&i.ID, &i.Number, &i.Title, &i.Summary, &i.Severity, &i.Urgency, &i.State, &i.Source, &i.DedupKey, &i.RuleID, &i.IntegrationID,
			&i.EscalationPolicyID, &i.EscalationStep, &i.EscalationRound, &i.NextEscalationAt, &i.Suppressed, &i.WorkspaceID, &i.SignalCount, &i.LastSignalAt,
			&i.TriggeredAt, &i.AcknowledgedAt, &i.MitigatedAt, &i.ResolvedAt, &i.AcknowledgedBy, &i.ResolvedBy, &i.ResolveReason, &i.MergedInto, &i.CreatedBy, &i.Version, &i.UpdatedAt, &i.MadeIn, &team)
		if err == nil {
			i.Resources, i.Responders = []Resource{}, []Responder{}
			teams[i.ID] = team
			list = append(list, &i)
		}
	}
	rows.Close()
	_ = m.attach(ctx, m.DB, list)
	list = m.filter(r, m.viewerOf(r), list)
	type acc struct{ tta, ttr, ttm []float64 }
	groups := map[string]*acc{}
	total := &acc{}
	add := func(a *acc, i *Incident) {
		if i.AcknowledgedAt != nil {
			a.tta = append(a.tta, i.AcknowledgedAt.Sub(i.TriggeredAt).Seconds())
		}
		if i.ResolvedAt != nil {
			a.ttr = append(a.ttr, i.ResolvedAt.Sub(i.TriggeredAt).Seconds())
			end := *i.ResolvedAt
			if i.MitigatedAt != nil {
				end = *i.MitigatedAt
			}
			a.ttm = append(a.ttm, end.Sub(i.TriggeredAt).Seconds())
		}
	}
	counts := map[string]int{}
	for _, i := range list {
		key := ""
		switch groupBy {
		case "severity":
			key = "SEV" + itoa(int64(i.Severity))
		case "source":
			key = i.Source
		case "team":
			key = teams[i.ID]
		case "week":
			y, wk := i.TriggeredAt.ISOWeek()
			key = itoa(int64(y)) + "-W" + itoa(int64(wk))
		case "asset":
			for _, res := range i.Resources {
				if res.AssetID != "" {
					key = res.Name
					break
				}
			}
		}
		if groups[key] == nil {
			groups[key] = &acc{}
		}
		add(groups[key], i)
		add(total, i)
		counts[key]++
	}
	summarize := func(key string, a *acc, n int) ReportGroup {
		g := ReportGroup{Key: key, Count: n, Acknowledged: len(a.tta), Resolved: len(a.ttr)}
		g.MTTA, g.MedianTTA, g.P90TTA = stats(a.tta)
		g.MTTR, g.MedianTTR, g.P90TTR = stats(a.ttr)
		g.MTTM, _, _ = stats(a.ttm)
		fast := 0
		for _, v := range a.tta {
			if v <= 300 {
				fast++
			}
		}
		if len(a.tta) > 0 {
			g.AckWithin5Minutes = float64(fast) / float64(len(a.tta))
		}
		return g
	}
	out := IncidentReport{From: from, To: to, Total: summarize("total", total, len(list)), Groups: []ReportGroup{}, People: []PersonLoad{}}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out.Groups = append(out.Groups, summarize(k, groups[k], counts[k]))
	}
	ids := []string{}
	for _, i := range list {
		ids = append(ids, i.ID)
	}
	set, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load incident settings")
		return
	}
	out.OfficeHours = set.OfficeStart + "–" + set.OfficeEnd + " " + set.OfficeTimezone + map[bool]string{true: "", false: ", Monday to Friday"}[set.OfficeWeekends]
	// Pages dropped before they went out, because someone took the
	// incident first, disturbed nobody.
	prows, err := m.DB.Query(ctx, `SELECT u.username,p.incident_id::text,COALESCE(p.sent_at,p.next_attempt),p.acknowledged_at,p.state='exhausted'
 FROM incident_pages p JOIN users u ON u.id=p.user_id WHERE p.incident_id::text=ANY($1) AND p.event IN ('trigger','escalate') AND p.state NOT IN ('cancelled','scheduled')`, ids)
	if err == nil {
		list, err := pgx.CollectRows(prows, func(row pgx.CollectableRow) (pagedRow, error) {
			var p pagedRow
			err := row.Scan(&p.user, &p.incident, &p.at, &p.acknowledged, &p.failed)
			return p, err
		})
		if err == nil {
			out.People = loads(list, set)
		}
	}
	platform.JSON(w, 200, out)
}
