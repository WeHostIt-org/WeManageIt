// Package incidents turns signals (alerts, failed executions, findings,
// inbound events, compliance findings) into incidents a person owns: with
// a severity, a state, responders and a timeline. On-call schedules and
// escalation policies decide who is paged and when, and post-incident
// reviews close the loop. See docs/design/incidents-oncall.md.
//
// Alerts stay the signal store and Alerters keep delivering them: this
// module adds ownership, paging and review on top, and reaches people
// through the alerts module's destination kinds.
package incidents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// States, in order.
var States = []string{"triggered", "acknowledged", "investigating", "mitigated", "resolved"}

// Sources an incident can come from.
var Sources = []string{"alert", "execution", "vulnerability", "event", "compliance", "manual", "agent"}

// ManageRight is the Incident management right: rules, integrations,
// schedules, policies, paging providers and asset settings across teams.
const ManageRight = "incidents.manage"

// Asset is an inventory asset as the service map describes it; Incidents
// uses its ID, owner group, stage and project for routing and visibility.
type Asset struct {
	ID, Key, Kind, Name string
	OwnerGroup          string
	Stage, Project      string
}

// Window is a maintenance window that is on now, with what it covers.
type Window struct {
	ID, Title string
	// Monitors are uptime monitor IDs; Targets name services, servers,
	// stacks and incident rules ({kind, id}).
	Monitors []string
	Targets  []Target
	// SuppressPaging silences paging for what it covers; PageAfter pages
	// for incidents still open when it ends.
	SuppressPaging, PageAfter bool
	Ends                      *time.Time
}

// Target is one thing a maintenance window covers.
type Target struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Limits counts inbound events for every Core and answers repeated
	// ones (docs/PERFORMANCE.md); nil counts on this Core alone.
	Limits *perfcache.Limiter
	// Alerts delivers pages through its destination kinds and raises the
	// incident_unrouted alert.
	Alerts *alerts.Module
	Now    func() time.Time
	// Base is the public URL people open incidents and links at.
	Base func(ctx context.Context) string
	// HasRight reports whether a person holds a right (Incident management,
	// Auditing); nil means only administrators.
	HasRight func(ctx context.Context, userID, right string) bool
	// CanRead reports whether a person may read a resource of a permission
	// kind, for checks made without their request (responders, pages).
	CanRead func(ctx context.Context, userID, kind, id string) bool
	// Windows lists the maintenance windows on at a time (uptime).
	Windows func(ctx context.Context, at time.Time) ([]Window, error)
	// Assets resolves inventory keys (server:<id>, stack:<id> …) to assets;
	// nil until the inventory ships, and asset features stay hidden.
	Assets func(ctx context.Context, keys []string) (map[string]Asset, error)
	// Impact is the inventory's impact analysis (operation down) for the
	// incident page's blast radius, as the viewer.
	Impact func(r *http.Request, assetIDs []string) (any, error)
	// Changed is told about incident events for the event trigger, plugin
	// events and live updates.
	Changed func(ctx context.Context, e Change)
	// Timeline readers from other modules, filtered as the viewer.
	Related func(r *http.Request, in RelatedQuery) ([]TimelineItem, error)
	// RunbookSuggestions are the Runbooks offered on an incident and its
	// Runbook runs (package runbooks), added to the detail read.
	RunbookSuggestions func(r *http.Request, i *Incident) any
	// RunbookLink is the best Runbook for an incident: its name and an
	// in-app address (#runbook/<id>), for notifications.
	RunbookLink func(ctx context.Context, i *Incident) (name, hash string)
	// TopChanges are the changes shortly before an incident and near what
	// it affects, in words, for its pages: what userID may read, or for a
	// channel when it is empty (package changes).
	TopChanges func(ctx context.Context, userID string, i *Incident) []string
	// SendMail sends email through the instance's mail settings, for email
	// pages when no paging provider applies.
	SendMail func(ctx context.Context, to, subject, body string) error
	// AsTenant has what is sent under ctx go out as ctx's tenant, and
	// TenantMail sends an email as it, through its own mail server when it
	// has one (docs/TENANTS.md, "Email").
	AsTenant   func(ctx context.Context) context.Context
	TenantMail func(ctx context.Context, to, subject, body string) error
	// Push sends to a person's browser (the push module) for contact
	// methods of kind webpush.
	Push func(ctx context.Context, userID, deviceID string, n alerts.Notification) error
	// Tell sends a person a note through their own notification
	// preferences: swap requests and shifts that start.
	Tell func(ctx context.Context, userID string, n Note) error
	// QuietUntil is when a person's quiet hours end, if they are on now.
	QuietUntil func(ctx context.Context, userID string, now time.Time) (time.Time, bool)
	hooks

	// Refresh tells a tenant's open pages that its incidents changed.
	Refresh func(ctx context.Context)
	// Egress are the only hosts a tenant's paging may reach; empty is any
	// public one.
	Egress func(ctx context.Context, t tenant.ID) ([]string, error)

	runs tenantRuns
	wake chan struct{}
	// shiftsAt is when this Core last looked for shifts that started.
	shiftsAt time.Time
}

// Note is a personal note about on-call.
type Note struct {
	// Type is its event type: oncall.shift.started or oncall.swap.
	Type, Title, Body, Link string
}

// Change is an incident event other modules hear about.
type Change struct {
	Event    string    `json:"event"` // incident.triggered, incident.acknowledged …
	ID       string    `json:"id"`
	Number   int64     `json:"number"`
	Title    string    `json:"title"`
	Severity int       `json:"severity"`
	State    string    `json:"state"`
	URL      string    `json:"url"`
	At       time.Time `json:"at"`
}

// Settings are the instance's incident settings.
type Settings struct {
	GroupMinutes         int  `json:"groupMinutes"`
	ReopenMinutes        int  `json:"reopenMinutes"`
	LinkHours            int  `json:"linkHours"`
	RetentionDays        int  `json:"retentionDays"`
	TimelineAuditDetails bool `json:"timelineAuditDetails"`
	// PrivateHosts are hosts on private addresses people may page through
	// (a private ntfy server), which the SSRF guard otherwise refuses.
	PrivateHosts []string `json:"privateHosts"`
	// PushConfirmSeconds is how long a push page may go unconfirmed by the
	// device before the person's next method is used; 0 does not wait for
	// a confirmation.
	PushConfirmSeconds int `json:"pushConfirmSeconds"`
	// HoldLowUrgency keeps low-urgency pages until a person's quiet hours
	// end.
	HoldLowUrgency bool `json:"holdLowUrgency"`
	// OfficeStart and OfficeEnd (HH:MM in OfficeTimezone) are what reports
	// count as office hours; OfficeWeekends counts Saturday and Sunday too.
	OfficeStart    string    `json:"officeStart"`
	OfficeEnd      string    `json:"officeEnd"`
	OfficeTimezone string    `json:"officeTimezone"`
	OfficeWeekends bool      `json:"officeWeekends"`
	Version        int       `json:"version"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// New migrates the module's tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.incidents.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='incidents' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if applied {
			continue
		}
		if _, err = tx.Exec(ctx, sql); err != nil {
			return nil, fmt.Errorf("incidents migration %d: %w", i+1, err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('incidents',$1)`, i+1); err != nil {
			return nil, err
		}
	}
	var keyed bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('incident_settings_tenant') IS NOT NULL`).Scan(&keyed); err != nil {
		return nil, err
	}
	if !keyed {
		for _, t := range []string{"incident_settings", "incident_rules", "oncall_schedules", "escalation_policies", "incident_integrations", "incidents", "incident_paging_providers"} {
			if err = tenancy.Own(ctx, tx, t); err != nil {
				return nil, err
			}
		}
		if _, err = tx.Exec(ctx, tenantKeys); err != nil {
			return nil, fmt.Errorf("incidents tenant keys: %w", err)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, wake: make(chan struct{}, 1)}, nil
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) base(ctx context.Context) string {
	if m.Base == nil {
		return ""
	}
	return strings.TrimRight(m.Base(ctx), "/")
}

// signal wakes the background loop.
func (m *Module) signal() {
	if m.wake == nil {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// URL is an incident's address in the app.
func (m *Module) URL(ctx context.Context, number int64) string {
	return fmt.Sprintf("%s/#incident/%d", m.base(ctx), number)
}

func (m *Module) settings(ctx context.Context, q querier) (Settings, error) {
	var s Settings
	err := q.QueryRow(ctx, `SELECT group_minutes,reopen_minutes,link_hours,retention_days,timeline_audit_details,private_hosts,push_confirm_seconds,hold_low_urgency,office_start,office_end,office_timezone,office_weekends,version,updated_at FROM incident_settings WHERE tenant_id=$1`, int64(tenant.Of(ctx))).
		Scan(&s.GroupMinutes, &s.ReopenMinutes, &s.LinkHours, &s.RetentionDays, &s.TimelineAuditDetails, &s.PrivateHosts,
			&s.PushConfirmSeconds, &s.HoldLowUrgency, &s.OfficeStart, &s.OfficeEnd, &s.OfficeTimezone, &s.OfficeWeekends, &s.Version, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) && inTenant(ctx) {
		// A tenant that saved none has the defaults.
		s = Settings{GroupMinutes: 5, ReopenMinutes: 30, LinkHours: 24, RetentionDays: 730, PushConfirmSeconds: 60,
			OfficeStart: "08:00", OfficeEnd: "20:00", OfficeTimezone: "UTC", OfficeWeekends: true}
		err = nil
	}
	if s.PrivateHosts == nil {
		s.PrivateHosts = []string{}
	}
	return s, err
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

var (
	errNotFound = errors.New("incident not found")
	errChanged  = errors.New("the incident changed since you loaded it; reload and try again")
)

// severityOf maps an alert level or event severity to an incident
// severity: SEV1 is never automatic.
func severityOf(level string) int {
	switch strings.ToLower(level) {
	case "critical":
		return 2
	case "error", "warning":
		return 3
	}
	return 4
}

// urgencyOf is high for SEV1–2 and low for SEV3–4.
func urgencyOf(severity int) string {
	if severity <= 2 {
		return "high"
	}
	return "low"
}

func stateIndex(s string) int {
	for i, x := range States {
		if x == s {
			return i
		}
	}
	return -1
}
