package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// Route sends events that match it through its steps. Routes are tried in
// priority order (lowest first); every matching route runs, unless one
// marked Stop matched before.
type Route struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Enabled     bool       `json:"enabled"`
	Priority    int        `json:"priority"`
	Stop        bool       `json:"stop"`
	Match       Match      `json:"match"`
	Steps       []Step     `json:"steps"`
	Version     int        `json:"version"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	DeletedAt   *time.Time `json:"deletedAt"`
	// Sent7d counts the deliveries its runs sent in the last 7 days, and
	// Channels and Audiences name the Channels and audiences its steps
	// send to (in lists and reads).
	Sent7d    int64                   `json:"sent7d"`
	Channels  map[string]ChannelRef   `json:"channels"`
	Audiences map[string]AudienceName `json:"audiences"`
}

// Match selects events. Empty lists select everything.
type Match struct {
	// Types are event types or globs: alert.*, gitlab.pipeline.*, *.
	Types []string `json:"types"`
	// Sources are source IDs.
	Sources []string `json:"sources"`
	// MinLevel is info (default), warning or critical.
	MinLevel string `json:"minLevel"`
	// Actions are open, update, resolve and event.
	Actions []string `json:"actions"`
	// Allow and Block list subjects: environment (the event's server),
	// stack, container, monitor, or any kind a source maps.
	Allow []Ref `json:"allow"`
	Block []Ref `json:"block"`
	// Filter is a template that must render true, over the event.
	Filter string `json:"filter"`
}

// Ref names a subject.
type Ref struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Step is one step of a route. Kind selects which settings apply:
//
//   - filter: Expression must render true to go on.
//   - delay: wait Seconds (5–86400); with CancelIfResolved, a resolution
//     of the event's deduplication key meanwhile ends the run.
//   - throttle: at most Limit sends per WindowSeconds (60–86400) for each
//     group (GroupBy, a template; default the type and subject).
//   - quiet_hours: hold during a schedule (Timezone, Days 0–6 with 0
//     Sunday, Start and End as HH:MM, End before Start crossing midnight);
//     critical events pass unless CriticalOverrides is false.
//   - digest: collect events for WindowSeconds (300, 900, 1800, 3600,
//     14400, 43200 or 86400) by group (GroupBy, as for throttle); the steps
//     after it run once with an event listing them. CriticalOverrides
//     (default true) lets critical events skip it; CancelIfResolved leaves
//     out events resolved before it goes out; PerSubscriber keeps it for
//     Channels only and gives each person their own digest. One per route.
//   - escalate: open an incident with PolicyID, or join the one open for
//     the same group (GroupBy) within JoinMinutes (default 60; 0 never);
//     Severity 1–4, or 0 for the event's level; Title a template (default
//     the event's title); ResolveWithEvent resolves it once its events
//     resolve; WaitForAck holds later steps until it is acknowledged.
//   - send: deliver to Channels (Alerter IDs) and Audiences, whose
//     subscribers are reached through their own verified contact methods
//     as their preferences say; Required sends past their minimum level
//     and mute (not past their choice of formats or an unsubscribe).
//   - run_flow: start the graph Flow FlowID at its Notification Event
//     trigger with the event as its item.
type Step struct {
	ID                string   `json:"id"`
	Kind              string   `json:"kind"`
	Expression        string   `json:"expression,omitempty"`
	Seconds           int      `json:"seconds,omitempty"`
	CancelIfResolved  bool     `json:"cancelIfResolved,omitempty"`
	Limit             int      `json:"limit,omitempty"`
	WindowSeconds     int      `json:"windowSeconds,omitempty"`
	GroupBy           string   `json:"groupBy,omitempty"`
	Timezone          string   `json:"timezone,omitempty"`
	Days              []int    `json:"days,omitempty"`
	Start             string   `json:"start,omitempty"`
	End               string   `json:"end,omitempty"`
	CriticalOverrides *bool    `json:"criticalOverrides,omitempty"`
	Channels          []string `json:"channels,omitempty"`
	Audiences         []string `json:"audiences,omitempty"`
	Required          bool     `json:"required,omitempty"`
	// Subject and Body, on a Send step, replace any template for these
	// Channels.
	Subject          string `json:"subject,omitempty"`
	Body             string `json:"body,omitempty"`
	PerSubscriber    bool   `json:"perSubscriber,omitempty"`
	PolicyID         string `json:"policyId,omitempty"`
	Severity         int    `json:"severity,omitempty"`
	Title            string `json:"title,omitempty"`
	JoinMinutes      *int   `json:"joinMinutes,omitempty"`
	ResolveWithEvent bool   `json:"resolveWithEvent,omitempty"`
	WaitForAck       bool   `json:"waitForAck,omitempty"`
	FlowID           string `json:"flowId,omitempty"`
}

// RouteInput creates or changes a route.
type RouteInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     *bool  `json:"enabled"`
	// Priority 1–10000; new routes go last when it is left out.
	Priority int    `json:"priority"`
	Stop     bool   `json:"stop"`
	Match    Match  `json:"match"`
	Steps    []Step `json:"steps"`
	Version  int    `json:"version"`
}

// RouteOrder sets priorities: the first route gets 10, the next 20, and so on.
type RouteOrder struct {
	IDs []string `json:"ids"`
}

var (
	refKind   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	stepKinds = []string{"filter", "delay", "throttle", "quiet_hours", "digest", "send", "escalate", "run_flow"}
	actions   = []string{"open", "update", "resolve", "event"}
)

// validRoute checks and normalises an input; errors say what to fix.
func validRoute(in *RouteInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	if in.Name == "" || len(in.Name) > 80 {
		return inputError("A route needs a name of up to 80 characters")
	}
	if len(in.Description) > 500 {
		return inputError("description must be under 500 characters")
	}
	if in.Priority < 0 || in.Priority > 10000 {
		return inputError("priority must be 1–10000")
	}
	m := &in.Match
	m.Types = alerts.CurrentTypes("alert.", m.Types)
	if len(m.Types) > 50 || len(m.Sources) > 50 || len(m.Allow) > 100 || len(m.Block) > 100 {
		return inputError("match lists hold at most 50 types and sources and 100 subjects")
	}
	for i, t := range m.Types {
		t = strings.ToLower(strings.TrimSpace(t))
		if _, err := path.Match(t, ""); err != nil || t == "" || len(t) > 200 || strings.ContainsAny(t, " /") {
			return inputError(fmt.Sprintf("match.types: %q is not an event type or glob such as gitlab.pipeline.*", t))
		}
		m.Types[i] = t
	}
	for _, s := range m.Sources {
		if _, err := uuid.Parse(s); err != nil {
			return inputError("match.sources holds source IDs")
		}
	}
	if m.MinLevel == "" {
		m.MinLevel = "info"
	}
	if levelRank[m.MinLevel] == 0 {
		return inputError("match.minLevel must be info, warning or critical")
	}
	for _, a := range m.Actions {
		if !slices.Contains(actions, a) {
			return inputError("match.actions holds open, update, resolve and event")
		}
	}
	for _, r := range append(slices.Clone(m.Allow), m.Block...) {
		if !refKind.MatchString(r.Kind) || r.ID == "" || len(r.ID) > 200 {
			return inputError("match.allow and match.block hold subjects as {kind, id}")
		}
	}
	if m.Types == nil {
		m.Types = []string{}
	}
	if m.Sources == nil {
		m.Sources = []string{}
	}
	if m.Actions == nil {
		m.Actions = []string{}
	}
	if m.Allow == nil {
		m.Allow = []Ref{}
	}
	if m.Block == nil {
		m.Block = []Ref{}
	}
	if m.Filter != "" {
		if _, err := compileExpr("match.filter", m.Filter); err != nil {
			return inputError(err.Error())
		}
	}
	if len(in.Steps) > 20 {
		return inputError("A route has at most 20 steps")
	}
	if in.Steps == nil {
		in.Steps = []Step{}
	}
	seen := map[string]bool{}
	digests := 0
	for i := range in.Steps {
		if in.Steps[i].Kind == "digest" {
			if digests++; digests > 1 {
				return inputError("A route has at most one Digest step")
			}
		}
		s := &in.Steps[i]
		if s.ID == "" {
			s.ID = uuid.NewString()[:8]
		}
		if seen[s.ID] || len(s.ID) > 40 {
			return inputError("Step IDs must be unique and up to 40 characters")
		}
		seen[s.ID] = true
		if err := validStep(s); err != nil {
			return inputError(fmt.Sprintf("Step %d (%s): %v", i+1, s.Kind, err))
		}
	}
	return nil
}

var levelRank = map[string]int{"info": 1, "warning": 2, "critical": 3}

func validStep(s *Step) error {
	if !slices.Contains(stepKinds, s.Kind) {
		return errors.New("kind must be filter, delay, throttle, quiet_hours, digest, send, escalate or run_flow")
	}
	keep := Step{ID: s.ID, Kind: s.Kind}
	switch s.Kind {
	case "filter":
		if strings.TrimSpace(s.Expression) == "" {
			return errors.New("expression is required")
		}
		if _, err := compileExpr("expression", s.Expression); err != nil {
			return err
		}
		keep.Expression = s.Expression
	case "delay":
		if s.Seconds < 5 || s.Seconds > 86400 {
			return errors.New("seconds must be 5–86400")
		}
		keep.Seconds, keep.CancelIfResolved = s.Seconds, s.CancelIfResolved
	case "throttle":
		if s.Limit < 1 || s.Limit > 1000 {
			return errors.New("limit must be 1–1000")
		}
		if s.WindowSeconds < 60 || s.WindowSeconds > 86400 {
			return errors.New("windowSeconds must be 60–86400")
		}
		if s.GroupBy != "" {
			if _, err := compileExpr("groupBy", s.GroupBy); err != nil {
				return err
			}
		}
		keep.Limit, keep.WindowSeconds, keep.GroupBy = s.Limit, s.WindowSeconds, s.GroupBy
	case "quiet_hours":
		if s.Timezone == "" {
			s.Timezone = "UTC"
		}
		if _, err := time.LoadLocation(s.Timezone); err != nil {
			return errors.New("timezone must be a zone name such as Europe/Amsterdam")
		}
		if !clockTime.MatchString(s.Start) || !clockTime.MatchString(s.End) || s.Start == s.End {
			return errors.New("start and end must be different times as HH:MM")
		}
		if len(s.Days) == 0 {
			s.Days = []int{0, 1, 2, 3, 4, 5, 6}
		}
		for _, d := range s.Days {
			if d < 0 || d > 6 {
				return errors.New("days are 0 (Sunday) to 6")
			}
		}
		if s.CriticalOverrides == nil {
			t := true
			s.CriticalOverrides = &t
		}
		keep.Timezone, keep.Days, keep.Start, keep.End, keep.CriticalOverrides = s.Timezone, s.Days, s.Start, s.End, s.CriticalOverrides
	case "digest":
		if !slices.Contains(digestChoices, s.WindowSeconds) {
			return errors.New("windowSeconds must be 300, 900, 1800, 3600, 14400, 43200 or 86400")
		}
		if s.GroupBy != "" {
			if _, err := compileExpr("groupBy", s.GroupBy); err != nil {
				return err
			}
		}
		if s.CriticalOverrides == nil {
			t := true
			s.CriticalOverrides = &t
		}
		keep.WindowSeconds, keep.GroupBy, keep.CriticalOverrides, keep.CancelIfResolved, keep.PerSubscriber = s.WindowSeconds, s.GroupBy, s.CriticalOverrides, s.CancelIfResolved, s.PerSubscriber
	case "escalate":
		if s.PolicyID != "" {
			if _, err := uuid.Parse(s.PolicyID); err != nil {
				return errors.New("policyId is an escalation policy's ID")
			}
		}
		if s.Severity < 0 || s.Severity > 4 {
			return errors.New("severity is 1–4, or 0 for the event's level")
		}
		if s.JoinMinutes == nil {
			j := 60
			s.JoinMinutes = &j
		}
		if *s.JoinMinutes < 0 || *s.JoinMinutes > 1440 {
			return errors.New("joinMinutes must be 0–1440")
		}
		if s.GroupBy != "" {
			if _, err := compileExpr("groupBy", s.GroupBy); err != nil {
				return err
			}
		}
		if _, err := compileLimited("title", s.Title, 500); err != nil {
			return err
		}
		keep.PolicyID, keep.Severity, keep.Title, keep.JoinMinutes, keep.GroupBy = s.PolicyID, s.Severity, s.Title, s.JoinMinutes, s.GroupBy
		keep.ResolveWithEvent, keep.WaitForAck = s.ResolveWithEvent, s.WaitForAck
	case "send":
		if len(s.Channels)+len(s.Audiences) == 0 || len(s.Channels) > 20 || len(s.Audiences) > 20 {
			return errors.New("A Send step names 1–20 Channels, 1–20 audiences, or both")
		}
		for _, c := range s.Channels {
			if _, err := uuid.Parse(c); err != nil {
				return errors.New("channels holds Channel IDs")
			}
		}
		for _, a := range s.Audiences {
			if _, err := uuid.Parse(a); err != nil {
				return errors.New("audiences holds audience IDs")
			}
		}
		if len(s.Subject) > 1000 || len(s.Body) > 20000 {
			return errors.New("subject is at most 1000 characters and body 20000")
		}
		if _, err := compileLimited("subject", s.Subject, 1000); err != nil {
			return err
		}
		if _, err := compileLimited("body", s.Body, 20000); err != nil {
			return err
		}
		keep.Channels, keep.Audiences, keep.Required, keep.Subject, keep.Body = s.Channels, s.Audiences, s.Required, s.Subject, s.Body
	case "run_flow":
		if _, err := uuid.Parse(s.FlowID); err != nil {
			return errors.New("flowId is a Flow's ID")
		}
		keep.FlowID = s.FlowID
	}
	*s = keep
	return nil
}

func (m *Module) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notify/routes", m.listRoutes)
	mux.HandleFunc("POST /api/notify/routes", m.createRoute)
	mux.HandleFunc("POST /api/notify/routes/order", m.orderRoutes)
	mux.HandleFunc("POST /api/notify/routes/simulate", m.simulate)
	mux.HandleFunc("GET /api/notify/routes/{id}", m.getRoute)
	mux.HandleFunc("PUT /api/notify/routes/{id}", m.updateRoute)
	mux.HandleFunc("DELETE /api/notify/routes/{id}", m.trashRoute)
	mux.HandleFunc("POST /api/notify/routes/{id}/restore", m.trashRoute)
	mux.HandleFunc("POST /api/notify/routes/{id}/simulate", m.simulate)
	mux.HandleFunc("POST /api/notify/runs/{id}/cancel", m.cancelRun)
}

const routeColumns = `id::text,name,description,enabled,priority,stop,match,steps,version,created_at,updated_at,deleted_at`

func scanRoute(row pgx.Row) (Route, error) {
	var r Route
	err := row.Scan(&r.ID, &r.Name, &r.Description, &r.Enabled, &r.Priority, &r.Stop, &r.Match, &r.Steps, &r.Version, &r.CreatedAt, &r.UpdatedAt, &r.DeletedAt)
	if r.Steps == nil {
		r.Steps = []Step{}
	}
	return r, err
}

// routes lists live routes in the order they are tried.
func (m *Module) routes(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, onlyEnabled bool) ([]Route, error) {
	rows, err := q.Query(ctx, `SELECT `+routeColumns+` FROM notify_routes WHERE deleted_at IS NULL AND (enabled OR NOT $1) ORDER BY priority,created_at,id`, onlyEnabled)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Route, error) { return scanRoute(row) })
}

func (m *Module) listRoutes(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	var list []Route
	var err error
	if r.URL.Query().Get("trash") == "true" {
		var rows pgx.Rows
		rows, err = m.DB.Query(r.Context(), `SELECT `+routeColumns+` FROM notify_routes WHERE deleted_at IS NOT NULL ORDER BY deleted_at DESC`)
		if err == nil {
			list, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Route, error) { return scanRoute(row) })
		}
	} else {
		list, err = m.routes(r.Context(), m.DB, false)
	}
	if err != nil {
		platform.Error(w, 500, "Could not read routes")
		return
	}
	if list == nil {
		list = []Route{}
	}
	if err := m.annotateRoutes(r.Context(), list); err != nil {
		platform.Error(w, 500, "Could not read routes")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) route(ctx context.Context, id string) (Route, error) {
	return scanRoute(m.DB.QueryRow(ctx, `SELECT `+routeColumns+` FROM notify_routes WHERE id::text=$1`, id))
}

func (m *Module) getRoute(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	rt, err := m.route(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Route not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the route")
		return
	}
	list := []Route{rt}
	if err := m.annotateRoutes(r.Context(), list); err != nil {
		platform.Error(w, 500, "Could not read the route")
		return
	}
	platform.JSON(w, 200, list[0])
}

func (m *Module) createRoute(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in RouteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validRoute(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	id := uuid.NewString()
	enabled := in.Enabled == nil || *in.Enabled
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if in.Priority == 0 {
			if err := tx.QueryRow(ctx, `SELECT least(10000,coalesce(max(priority),0)+10) FROM notify_routes WHERE deleted_at IS NULL`).Scan(&in.Priority); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO notify_routes(id,name,description,enabled,priority,stop,match,steps,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			id, in.Name, in.Description, enabled, in.Priority, in.Stop, in.Match, in.Steps, nullUUID(platform.CurrentUser(r).ID)); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "notify.route.create", id, "success", nil, in)
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "Notifications: creating a route failed", "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 500, "Could not save the route")
		return
	}
	platform.JSON(w, 201, m.annotated(ctx, id))
}

func (m *Module) updateRoute(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in RouteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	current, err := m.route(ctx, r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Route not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the route")
		return
	}
	if current.DeletedAt != nil {
		platform.Error(w, 409, "Restore the route from Trash before changing it")
		return
	}
	if in.Version == 0 {
		platform.Error(w, 400, "Current version required")
		return
	}
	if in.Priority == 0 {
		in.Priority = current.Priority
	}
	if err := validRoute(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	enabled := current.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE notify_routes SET name=$2,description=$3,enabled=$4,priority=$5,stop=$6,match=$7,steps=$8,version=version+1,updated_at=now()
 WHERE id=$1 AND version=$9 AND deleted_at IS NULL`, current.ID, in.Name, in.Description, enabled, in.Priority, in.Stop, in.Match, in.Steps, in.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return inputError("changed")
		}
		return platform.AuditTx(ctx, tx, r, "notify.route.update", current.ID, "success", current, in)
	})
	if err != nil && err.Error() == "changed" {
		platform.Error(w, 409, "The route changed since you opened it; reload it and try again")
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "Notifications: updating a route failed", "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 500, "Could not save the route")
		return
	}
	platform.JSON(w, 200, m.annotated(ctx, current.ID))
}

// trashRoute moves a route to Trash (DELETE) or restores it. Runs waiting
// in a route moved to Trash are cancelled when they resume.
func (m *Module) trashRoute(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	ctx := r.Context()
	del := r.Method == "DELETE"
	action, query := "notify.route.restore", `UPDATE notify_routes SET deleted_at=NULL,enabled=false,version=version+1,updated_at=now() WHERE id::text=$1 AND deleted_at IS NOT NULL RETURNING name`
	if del {
		action, query = "notify.route.delete", `UPDATE notify_routes SET deleted_at=now(),version=version+1,updated_at=now() WHERE id::text=$1 AND deleted_at IS NULL RETURNING name`
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, query, r.PathValue("id")).Scan(&name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, r.PathValue("id"), "success", nil, map[string]string{"name": name})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Route not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not change the route")
		return
	}
	platform.JSON(w, 200, m.annotated(ctx, r.PathValue("id")))
}

func (m *Module) orderRoutes(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in RouteOrder
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > 1000 {
		platform.Error(w, 400, "ids lists the routes in their new order")
		return
	}
	ctx := r.Context()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		for i, id := range in.IDs {
			tag, err := tx.Exec(ctx, `UPDATE notify_routes SET priority=$2,version=version+1,updated_at=now() WHERE id::text=$1 AND deleted_at IS NULL`, id, min(10000, (i+1)*10))
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return inputError("Unknown route " + id)
			}
		}
		return platform.AuditTx(ctx, tx, r, "notify.route.order", "", "success", nil, in)
	})
	var ie inputError
	if errors.As(err, &ie) {
		platform.Error(w, 400, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not order the routes")
		return
	}
	list, _ := m.routes(ctx, m.DB, false)
	if list == nil {
		list = []Route{}
	}
	if err := m.annotateRoutes(ctx, list); err != nil {
		slog.ErrorContext(r.Context(), "Notifications: route counts failed", "error", err, "request_id", platform.RequestID(r.Context()))
	}
	platform.JSON(w, 200, list)
}
