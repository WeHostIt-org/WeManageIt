// Package notify is the Notifications workspace engine (docs/NOTIFICATIONS.md):
// events from sources (WeManageIt itself, inbound webhooks, polled services)
// routed to channels and subscribers. Delivery reuses the alerts module's
// Alerters (shown as Channels) and its delivery queue.
//
// It records every alert change as a notification event, accepts events
// from inbound webhook sources (verified, rate limited and mapped by Go
// templates), and serves the event-type catalogue and the event stream.
// Routing, templates and subscribers are added on the same tables.
package notify

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/sections"
)

// InternalSource is the built-in WeManageIt source. It cannot be removed.
const InternalSource = "00000000-0000-4000-8000-00000000a1e7"

// Retention is how long events are kept unless Settings say otherwise.
const Retention = 30 * 24 * time.Hour

// ReadRight lets people without the operator role read the workspace.
const ReadRight = "notifications.read"

// Module stores notification events and serves the workspace API.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Alerts raises the alert for a source rejecting requests.
	Alerts Alerter
	// Channels queues what routes send (the alerts module).
	Channels Channels
	// Contacts reaches people's and external subscribers' contact methods
	// (package incidents owns them).
	Contacts Contacts
	// Incidents opens incidents for Escalate steps.
	Incidents Incidents
	// Flows starts Flows for Run Flow steps (package flows).
	Flows Flows
	// OnCall is who an on-call schedule puts on call now (package
	// incidents), for on-call audiences.
	OnCall func(ctx context.Context, scheduleID string) ([]string, error)
	// Concerned is who has a permission on one resource (package auth), for
	// resource audiences.
	Concerned func(ctx context.Context, kind, id string) ([]string, error)
	// ResourceName names one resource (package auth), for what a resource
	// audience follows.
	ResourceName func(ctx context.Context, kind, id string) string
	// Plugins are installed plugins' sources, providers, event types and
	// templates (plugin API 8, plugins.go).
	Plugins Plugins
	// AddOnState is a Core add-on's overall state (package addons), for
	// the Add-Ons tab.
	AddOnState func(ctx context.Context, addon string) string
	// Base is Core's public address, for sources' endpoints.
	Base   func(context.Context) string
	Now    func() time.Time
	limits limiter
	wake   chan struct{}
	pcache pluginCache
}

func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.notify.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='notify' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='notify' AND version=2)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaRouting); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='notify' AND version=3)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaAudiences); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='notify' AND version=4)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaInbox); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='notify' AND version=5)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaEscalate); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='notify' AND version=6)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaPlugins); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='notify' AND version=7)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaSettings); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='notify' AND version=8)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaSplitUsage); err != nil {
			return nil, err
		}
	}
	if err = syncCore(ctx, tx); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, wake: make(chan struct{}, 1)}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Register adds the API.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notify/overview", m.overview)
	mux.HandleFunc("GET /api/notify/add-ons", m.addOns)
	mux.HandleFunc("GET /api/notify/event-types", m.eventTypes)
	mux.HandleFunc("GET /api/notify/events", m.events)
	mux.HandleFunc("GET /api/notify/events/{id}", m.event)
	mux.HandleFunc("GET /api/notify/event-groups", m.eventGroups)
	m.registerSources(mux)
	m.registerRoutes(mux)
	m.registerTemplates(mux)
	m.registerSubscribers(mux)
	m.registerAudiences(mux)
	m.registerSettings(mux)
	m.registerSubscribersPage(mux)
}

// Start prunes events older than Retention every hour, and routes events
// and advances route runs every 2 seconds or when woken. Run it on the
// leader.
// Work routes new events and advances everything due now: runs, held
// deliveries and digests. Start calls it every few seconds.
func (m *Module) Work(ctx context.Context) error { return m.work(ctx) }

func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			if err := m.work(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Notifications: routing failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-m.wake:
			}
		}
	}()
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			if err := m.prune(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Notifications: pruning failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// prune drops what Settings no longer keep: events (with their runs),
// sent messages' rendered text, and finished delivery records of events.
// Deliveries of alerts' direct rules go with their alert, as before.
func (m *Module) prune(ctx context.Context) error {
	s, now := m.Settings(ctx), m.now()
	day := 24 * time.Hour
	_, err := m.DB.Exec(ctx, `DELETE FROM notify_events WHERE received_at < $1`, now.Add(-time.Duration(s.EventDays)*day))
	if err == nil {
		_, err = m.DB.Exec(ctx, `UPDATE alert_deliveries SET rendered=NULL WHERE rendered IS NOT NULL AND created_at < $1`, now.Add(-time.Duration(s.MessageDays)*day))
	}
	if err == nil {
		_, err = m.DB.Exec(ctx, `DELETE FROM alert_deliveries WHERE alert_id IS NULL AND event_id IS NOT NULL AND state IN ('sent','exhausted','cancelled','suppressed') AND created_at < $1`, now.Add(-time.Duration(s.DeliveryDays)*day))
	}
	if err == nil {
		_, err = m.DB.Exec(ctx, `DELETE FROM notify_seen WHERE seen_at < $1`, m.now().Add(-SeenWindow))
	}
	return err
}

// ---- events -----------------------------------------------------------------

// Subject is what an event is about.
type Subject struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId,omitempty"`
}

// Event is one occurrence of an event type.
type Event struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	SourceID string `json:"sourceId"`
	Source   string `json:"source"`
	// AlertID is the alert this event records, for WeManageIt alerts.
	AlertID  *int64 `json:"alertId"`
	Severity string `json:"severity"`
	// Action is open, update (a level change), resolve, or event (one-time).
	Action     string            `json:"action"`
	Title      string            `json:"title"`
	Body       string            `json:"body"`
	Link       string            `json:"link"`
	Subject    Subject           `json:"subject"`
	Fields     map[string]string `json:"fields"`
	DedupKey   string            `json:"dedupKey"`
	ReceivedAt time.Time         `json:"receivedAt"`
	// Digest, on the event a Digest step's run sends, lists the events it
	// collected, newest first.
	Digest []Event `json:"-"`
}

// RecordAlert records an alert change as an event, inside the transaction
// that changed the alert. It is the alerts module's OnEvent hook.
func (m *Module) RecordAlert(ctx context.Context, tx pgx.Tx, id int64, action string) error {
	var typ, level, key, title, message, kind, rid, name string
	var env *string
	var details map[string]string
	err := tx.QueryRow(ctx, `SELECT type,level,key,title,message,resource_kind,resource_id,resource_name,environment_id::text,details FROM alerts WHERE id=$1`, id).
		Scan(&typ, &level, &key, &title, &message, &kind, &rid, &name, &env, &details)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if typ == "test" {
		return nil
	}
	subject := Subject{Kind: kind, ID: rid, Name: name}
	if env != nil {
		subject.EnvironmentID = *env
	}
	if details == nil {
		details = map[string]string{}
	}
	key = "alert:" + key
	t := AlertType(typ)
	if err = ensureType(ctx, tx, t, "plugin", level); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO notify_events(type,source_id,alert_id,severity,action,title,body,subject,fields,dedup_key,received_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		t, InternalSource, id, level, action, title, message, subject, details, key, m.now())
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE notify_sources SET last_event_at=$2 WHERE id=$1`, InternalSource, m.now())
	}
	return err
}

const eventColumns = `e.id,e.type,e.source_id::text,s.name,e.alert_id,e.severity,e.action,e.title,e.body,e.link,e.subject,e.fields,e.dedup_key,e.received_at`

func scanEvent(row pgx.Row) (Event, error) {
	var e Event
	err := row.Scan(&e.ID, &e.Type, &e.SourceID, &e.Source, &e.AlertID, &e.Severity, &e.Action, &e.Title, &e.Body, &e.Link, &e.Subject, &e.Fields, &e.DedupKey, &e.ReceivedAt)
	if e.Fields == nil {
		e.Fields = map[string]string{}
	}
	return e, err
}

// permissionKinds maps subject kinds to permission kinds, as the alerts
// module does for its list.
var permissionKinds = map[string]string{"environment": "server", "stack": "stack", "swarm": "swarm", "monitor": "uptime-monitor"}

// visible says whether reach allows reading an event: the server and
// resource it is about. Events about no resource stay visible.
func visible(e Event, reach platform.Reach) bool {
	if platform.Everything(reach) {
		return true
	}
	if e.Subject.EnvironmentID != "" && !reach("server", e.Subject.EnvironmentID) {
		return false
	}
	if kind, ok := permissionKinds[e.Subject.Kind]; ok && e.Subject.ID != "" && !reach(kind, e.Subject.ID) {
		return false
	}
	return true
}

// allowed lets operators and administrators read the workspace (others hold
// the Notifications reading right, which raises their role for these routes).
func allowed(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "admin", "operator")
}

// EventPage is a page of events, newest first.
type EventPage struct {
	Events []Event `json:"events"`
	// NextBefore continues the list (before=NextBefore); 0 ends it.
	NextBefore int64 `json:"nextBefore"`
	// Counts, by event ID, are the routes that took each event and its
	// deliveries sent.
	Counts map[string]EventCount `json:"counts"`
}

func (m *Module) events(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	q := r.URL.Query()
	limit := 50
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v > 0 && v <= 200 {
		limit = v
	}
	var before int64
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			platform.Error(w, 400, "before must be an event ID")
			return
		}
		before = n
	}
	var digest int64
	if v := q.Get("digest"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			platform.Error(w, 400, "digest must be a digest ID")
			return
		}
		digest = n
	}
	severity := q.Get("severity")
	if severity != "" && severity != "info" && severity != "warning" && severity != "critical" {
		platform.Error(w, 400, "severity must be info, warning or critical")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+eventColumns+` FROM notify_events e JOIN notify_sources s ON s.id=e.source_id
 WHERE`+eventFilter+` AND ($4=0 OR e.id<$4) AND ($7='' OR `+eventGroup+`=$7)
 AND ($6=0 OR e.id=ANY(SELECT unnest(event_ids) FROM notify_digests WHERE id=$6)) ORDER BY e.id DESC LIMIT $5`, q.Get("type"), q.Get("source"), severity, before, limit, digest, q.Get("group"))
	if err != nil {
		platform.Error(w, 500, "Could not read events")
		return
	}
	defer rows.Close()
	page := EventPage{Events: []Event{}}
	reach := platform.Reaching(r, "read")
	n := 0
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read events")
			return
		}
		n++
		page.NextBefore = e.ID
		if visible(e, reach) {
			page.Events = append(page.Events, e)
		}
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not read events")
		return
	}
	if n < limit {
		page.NextBefore = 0
	}
	if page.Counts, err = m.eventCounts(r.Context(), page.Events); err != nil {
		platform.Error(w, 500, "Could not read events")
		return
	}
	platform.JSON(w, 200, page)
}

func (m *Module) event(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		platform.Error(w, 404, "Event not found")
		return
	}
	e, err := scanEvent(m.DB.QueryRow(r.Context(), `SELECT `+eventColumns+` FROM notify_events e JOIN notify_sources s ON s.id=e.source_id WHERE e.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !visible(e, platform.Reaching(r, "read"))) {
		platform.Error(w, 404, "Event not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the event")
		return
	}
	d, err := m.detail(r.Context(), e)
	if err != nil {
		platform.Error(w, 500, "Could not read the event")
		return
	}
	platform.JSON(w, 200, d)
}

func (m *Module) eventTypes(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT key,label,description,origin,coalesce(source_id::text,''),default_severity,confirmed FROM notify_event_types WHERE archived_at IS NULL ORDER BY origin,key`)
	if err != nil {
		platform.Error(w, 500, "Could not read event types")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (EventType, error) {
		var t EventType
		t.Section = sections.ForEvent(t.Key)
		return t, row.Scan(&t.Key, &t.Label, &t.Description, &t.Origin, &t.SourceID, &t.DefaultSeverity, &t.Confirmed)
	})
	if err != nil {
		platform.Error(w, 500, "Could not read event types")
		return
	}
	platform.JSON(w, 200, out)
}

// Overview is the workspace's landing summary.
type Overview struct {
	// Events24h counts events in the last 24 hours, by severity.
	Events24h  int            `json:"events24h"`
	BySeverity map[string]int `json:"bySeverity"`
	Sources    int            `json:"sources"`
	EventTypes int            `json:"eventTypes"`
	// Recent are the newest events the person may read (at most 10).
	Recent []Event `json:"recent"`
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	ctx := r.Context()
	o := Overview{BySeverity: map[string]int{"info": 0, "warning": 0, "critical": 0}, Recent: []Event{}}
	rows, err := m.DB.Query(ctx, `SELECT severity,count(*) FROM notify_events WHERE received_at >= $1 GROUP BY severity`, m.now().Add(-24*time.Hour))
	if err != nil {
		platform.Error(w, 500, "Could not read the overview")
		return
	}
	for rows.Next() {
		var s string
		var n int
		if err = rows.Scan(&s, &n); err != nil {
			break
		}
		o.BySeverity[s] = n
		o.Events24h += n
	}
	rows.Close()
	if err == nil {
		err = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM notify_sources WHERE deleted_at IS NULL),(SELECT count(*) FROM notify_event_types WHERE archived_at IS NULL)`).Scan(&o.Sources, &o.EventTypes)
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the overview")
		return
	}
	recent, err := m.DB.Query(ctx, `SELECT `+eventColumns+` FROM notify_events e JOIN notify_sources s ON s.id=e.source_id ORDER BY e.id DESC LIMIT 50`)
	if err != nil {
		platform.Error(w, 500, "Could not read the overview")
		return
	}
	defer recent.Close()
	reach := platform.Reaching(r, "read")
	for recent.Next() && len(o.Recent) < 10 {
		e, err := scanEvent(recent)
		if err != nil {
			platform.Error(w, 500, "Could not read the overview")
			return
		}
		if visible(e, reach) {
			o.Recent = append(o.Recent, e)
		}
	}
	platform.JSON(w, 200, o)
}
