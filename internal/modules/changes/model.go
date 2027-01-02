// Package changes is the change calendar: freeze windows that block
// changes or require an approval, emergency overrides, change requests,
// and a durable ledger of changes, past and refused (docs/CHANGE-CALENDAR.md).
package changes

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE change_freezes(id uuid PRIMARY KEY,title text NOT NULL,description text NOT NULL DEFAULT '',workspace_id uuid,
 schedule jsonb NOT NULL,scope jsonb NOT NULL,classes text[] NOT NULL DEFAULT '{}',
 applies_to text NOT NULL DEFAULT 'all' CHECK(applies_to IN ('all','automatic')),
 mode text NOT NULL CHECK(mode IN ('block','approval','warn')),deferred text NOT NULL DEFAULT 'wait' CHECK(deferred IN ('wait','skip')),
 approval jsonb NOT NULL DEFAULT '{}',override jsonb NOT NULL DEFAULT '{}',enabled boolean NOT NULL DEFAULT true,
 archived_at timestamptz,archived_by text NOT NULL DEFAULT '',created_by text NOT NULL,updated_by text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE change_overrides(id uuid PRIMARY KEY,number bigint GENERATED ALWAYS AS IDENTITY UNIQUE,freeze_ids uuid[] NOT NULL,
 scope jsonb NOT NULL,classes text[] NOT NULL DEFAULT '{}',reason text NOT NULL,incident_id uuid,
 actor_id uuid NOT NULL,actor text NOT NULL,starts_at timestamptz NOT NULL DEFAULT now(),ends_at timestamptz NOT NULL,
 revoked_at timestamptz,revoked_by text NOT NULL DEFAULT '');
CREATE INDEX change_overrides_live ON change_overrides(ends_at) WHERE revoked_at IS NULL;
CREATE TABLE change_requests(id uuid PRIMARY KEY,number bigint GENERATED ALWAYS AS IDENTITY UNIQUE,freeze_ids uuid[] NOT NULL,approval_id uuid,
 kind text NOT NULL,resource text NOT NULL,label text NOT NULL,class text NOT NULL,
 servers uuid[] NOT NULL DEFAULT '{}',stacks uuid[] NOT NULL DEFAULT '{}',fingerprint text NOT NULL,origin text NOT NULL,
 requested_by uuid NOT NULL,requested_by_name text NOT NULL,reason text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'waiting' CHECK(state IN ('waiting','approved','rejected','expired','used','cancelled')),
 responder text NOT NULL DEFAULT '',pass_until timestamptz,job_id uuid,created_at timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz);
CREATE INDEX change_requests_open ON change_requests(fingerprint) WHERE state IN ('waiting','approved');
CREATE TABLE change_events(id uuid PRIMARY KEY,at timestamptz NOT NULL DEFAULT now(),kind text NOT NULL,class text NOT NULL,label text NOT NULL,
 resource text NOT NULL DEFAULT '',servers uuid[] NOT NULL DEFAULT '{}',stacks uuid[] NOT NULL DEFAULT '{}',
 actor_id uuid,actor text NOT NULL,origin text NOT NULL,
 decision text NOT NULL CHECK(decision IN ('allowed','warned','blocked','approved','overridden','deferred','skipped')),
 freeze_ids uuid[] NOT NULL DEFAULT '{}',override_id uuid,request_id uuid,job_id uuid,runbook_run_id uuid,
 state text NOT NULL DEFAULT '',finished_at timestamptz);
CREATE INDEX change_events_at ON change_events(at DESC);
CREATE INDEX change_events_job ON change_events(job_id) WHERE job_id IS NOT NULL;
CREATE INDEX change_events_open ON change_events(job_id) WHERE state IN ('','pending','running');
INSERT INTO module_migrations VALUES('changes',1);`

// numbering numbers requests and overrides from sequences, as incidents
// are, instead of identity columns, which database backups refuse.
const numbering = `CREATE SEQUENCE change_request_number;
SELECT setval('change_request_number',COALESCE(max(number),0)+1,false) FROM change_requests;
ALTER TABLE change_requests ALTER COLUMN number DROP IDENTITY,ALTER COLUMN number SET DEFAULT nextval('change_request_number');
CREATE SEQUENCE change_override_number;
SELECT setval('change_override_number',COALESCE(max(number),0)+1,false) FROM change_overrides;
ALTER TABLE change_overrides ALTER COLUMN number DROP IDENTITY,ALTER COLUMN number SET DEFAULT nextval('change_override_number');
INSERT INTO module_migrations VALUES('changes',2);`

// Change classes: what a freeze can be limited to.
const (
	Deploys     = "deploys"
	Updates     = "updates"
	Remediation = "remediation"
	Restores    = "restores"
	Automation  = "automation"
	Runbooks    = "runbooks"
	Other       = "other"
)

// Classes lists the change classes, in the order the UI shows them.
var Classes = []string{Deploys, Updates, Remediation, Restores, Automation, Runbooks, Other}

// Scope is what a freeze or an override covers. Environments are Server
// tags of the form env:<name> (production, staging …).
type Scope struct {
	Everything   bool     `json:"everything"`
	Servers      []string `json:"servers"`
	Stacks       []string `json:"stacks"`
	Tags         []string `json:"tags"`
	Environments []string `json:"environments"`
}

// ApprovalPolicy is who approves changes a freeze holds for approval.
type ApprovalPolicy struct {
	// Workspace holds the approval (its groups); the default workspace
	// when empty.
	Workspace string   `json:"workspace"`
	Groups    []string `json:"groups"`
	// Roles are the Core roles that may approve (any when empty).
	Roles []string `json:"roles"`
	// AllowSelf lets the requester approve their own change.
	AllowSelf    bool `json:"allowSelf"`
	ExpiresHours int  `json:"expiresHours"`
	// PassMinutes is how long an approved change may be started.
	PassMinutes int `json:"passMinutes"`
}

// OverridePolicy says whether and for how long emergency overrides may
// lift a freeze.
type OverridePolicy struct {
	Allowed         bool `json:"allowed"`
	MaxMinutes      int  `json:"maxMinutes"`
	RequireIncident bool `json:"requireIncident"`
}

// Freeze is a freeze window.
type Freeze struct {
	ID          string               `json:"id"`
	Title       string               `json:"title"`
	Description string               `json:"description"`
	Schedule    maintenance.Schedule `json:"schedule"`
	Scope       Scope                `json:"scope"`
	// Classes limits the freeze to some kinds of change; empty is all.
	Classes []string `json:"classes"`
	// AppliesTo is all, or automatic (Schedules, GitOps automation,
	// remediation and update windows, auto-updates): people may still act.
	AppliesTo string `json:"appliesTo"`
	// Mode is block, approval or warn.
	Mode string `json:"mode"`
	// Deferred is what automatic changes do while it is on: wait until it
	// ends, or skip.
	Deferred   string         `json:"deferred"`
	Approval   ApprovalPolicy `json:"approval"`
	Override   OverridePolicy `json:"override"`
	Enabled    bool           `json:"enabled"`
	ArchivedAt *time.Time     `json:"archivedAt,omitempty"`
	ArchivedBy string         `json:"archivedBy,omitempty"`
	CreatedBy  string         `json:"createdBy"`
	UpdatedBy  string         `json:"updatedBy"`
	Version    int            `json:"version"`
	CreatedAt  time.Time      `json:"createdAt"`
	UpdatedAt  time.Time      `json:"updatedAt"`
	// Quiet names the plugin connection that asked for it; people change its
	// quiet times instead (quiet.go).
	Quiet *QuietRef `json:"quiet,omitempty"`
	// On says whether it is on now; Current is the occurrence on now and
	// Next the next one (nil for a manual freeze).
	On      bool                    `json:"on"`
	Current *maintenance.Occurrence `json:"current,omitempty"`
	Next    *maintenance.Occurrence `json:"next,omitempty"`
}

// QuietRef is the plugin connection a quiet time comes from.
type QuietRef struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

// FreezeRef names a freeze in a decision.
type FreezeRef struct {
	ID    string     `json:"id"`
	Title string     `json:"title"`
	Mode  string     `json:"mode"`
	Until *time.Time `json:"until,omitempty"`
}

// Override is an emergency exemption from freezes.
type Override struct {
	ID         string     `json:"id"`
	Number     int64      `json:"number"`
	FreezeIDs  []string   `json:"freezeIds"`
	Freezes    []string   `json:"freezes"`
	Scope      Scope      `json:"scope"`
	Classes    []string   `json:"classes"`
	Reason     string     `json:"reason"`
	IncidentID string     `json:"incidentId,omitempty"`
	Actor      string     `json:"actor"`
	StartsAt   time.Time  `json:"startsAt"`
	EndsAt     time.Time  `json:"endsAt"`
	RevokedAt  *time.Time `json:"revokedAt,omitempty"`
	RevokedBy  string     `json:"revokedBy,omitempty"`
	Active     bool       `json:"active"`
	// Changes counts the changes made under it.
	Changes int `json:"changes"`
	actorID string
}

// ChangeRequest is a change held for approval during a freeze.
type ChangeRequest struct {
	ID          string     `json:"id"`
	Number      int64      `json:"number"`
	FreezeIDs   []string   `json:"freezeIds"`
	Freezes     []string   `json:"freezes"`
	ApprovalID  string     `json:"approvalId,omitempty"`
	Kind        string     `json:"kind"`
	Resource    string     `json:"resource"`
	Label       string     `json:"label"`
	Class       string     `json:"class"`
	Servers     []string   `json:"servers"`
	Stacks      []string   `json:"stacks"`
	Origin      string     `json:"origin"`
	RequestedBy string     `json:"requestedBy"`
	Reason      string     `json:"reason"`
	State       string     `json:"state"`
	Responder   string     `json:"responder,omitempty"`
	PassUntil   *time.Time `json:"passUntil,omitempty"`
	JobID       string     `json:"jobId,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	ResolvedAt  *time.Time `json:"resolvedAt,omitempty"`
	requesterID string
}

// Event is one change in the ledger.
type Event struct {
	ID           string     `json:"id"`
	At           time.Time  `json:"at"`
	Kind         string     `json:"kind"`
	Class        string     `json:"class"`
	Label        string     `json:"label"`
	Servers      []string   `json:"servers"`
	Stacks       []string   `json:"stacks"`
	Actor        string     `json:"actor"`
	Origin       string     `json:"origin"`
	Decision     string     `json:"decision"`
	FreezeIDs    []string   `json:"freezeIds"`
	OverrideID   string     `json:"overrideId,omitempty"`
	RequestID    string     `json:"requestId,omitempty"`
	JobID        string     `json:"jobId,omitempty"`
	RunbookRunID string     `json:"runbookRunId,omitempty"`
	State        string     `json:"state"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
}

// Module is the change calendar.
type Module struct {
	DB *pgxpool.Pool
	// Approvals opens change approvals (kind change).
	Approvals *approvals.Module
	// Raise and Resolve reach the alerts module (overrides, freezes that
	// start); nil sends nothing.
	Raise   func(ctx context.Context, e alerts.Event) error
	Resolve func(ctx context.Context, key, message string) error
	// CanRead reports whether a person may read a Server or Stack.
	CanRead func(ctx context.Context, userID, kind, id string) bool
	// Permits reports whether the person making r may call an API
	// operation (auth.Can); used to say whether they may override.
	Permits func(r *http.Request, method, path string) bool
	// Incident finds an incident by ID or number; IncidentEvent adds an
	// entry to its timeline. Overrides may name an incident.
	Incident      IncidentLookup
	IncidentEvent func(ctx context.Context, incidentID string, u platform.User, body string)
	// Planned adds planned changes in [from, to) to the calendar
	// (Schedules, runs waiting for a window, waiting automations, Runbook
	// runs); each source is one function.
	Planned []func(ctx context.Context, from, to time.Time) ([]Planned, error)
	// Bands adds windows to the calendar (maintenance and allow windows).
	Bands []func(ctx context.Context, from, to time.Time) ([]Band, error)
	// FeedUser is the owner of an iCal feed token as they are now, when
	// they are active and may read the change calendar; false otherwise.
	FeedUser func(ctx context.Context, userID string) (platform.User, bool)
	// Base is WeManageIt's public address, for feed addresses and links.
	Base func(ctx context.Context) string
	// Map is the inventory's service map, for the change timeline; nil
	// relates changes to an object by the object alone.
	Map Map
	// SourceReads counts the timeline's source queries.
	SourceReads atomic.Int64
	// feedLimits limits reads of each feed token.
	feedLimits feedLimiter
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// QuietSources lists the plugin connections that say when Servers are to
	// be left alone, and QuietTimes asks one (quiet.go).
	QuietSources func(ctx context.Context) ([]QuietSource, error)
	QuietTimes   func(ctx context.Context, plugin, connection string) (json.RawMessage, error)
	// Interval is how often the freeze ticker runs.
	Interval time.Duration
	// active is the set of freezes on at the last tick, to publish and
	// alert when it changes.
	active map[string]bool
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// New migrates the change calendar's tables.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.changes.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='changes' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='changes' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, numbering); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='changes' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, icalSchema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='changes' AND version=4)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, quietSchema); err != nil {
			return nil, err
		}
	}
	// Actions say whether they make changes (on by default); read-only
	// Actions run during freezes.
	if _, err = tx.Exec(ctx, `ALTER TABLE actions ADD COLUMN IF NOT EXISTS makes_changes boolean NOT NULL DEFAULT true`); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	if _, err = db.Exec(ctx, auditIndex); err != nil {
		slog.WarnContext(ctx, "Change timeline: the audit index was not built; Core tries again on its next start", "error", err)
	}
	return &Module{DB: db, Interval: time.Minute, active: map[string]bool{}}, nil
}

// Register adds the API.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/changes/freezes", m.listFreezes)
	mux.HandleFunc("POST /api/changes/freezes", m.createFreeze)
	mux.HandleFunc("GET /api/changes/freezes/active", m.activeFreezes)
	mux.HandleFunc("GET /api/changes/freezes/{id}", m.getFreeze)
	mux.HandleFunc("PUT /api/changes/freezes/{id}", m.saveFreeze)
	mux.HandleFunc("POST /api/changes/freezes/{id}/archive", m.archiveFreeze)
	mux.HandleFunc("POST /api/changes/freezes/{id}/restore", m.restoreFreeze)
	mux.HandleFunc("GET /api/changes/quiet", m.quiet)
	mux.HandleFunc("PUT /api/changes/quiet", m.saveQuiet)
	mux.HandleFunc("POST /api/changes/check", m.check)
	mux.HandleFunc("GET /api/changes/calendar", m.calendar)
	mux.HandleFunc("GET /api/changes/events", m.events)
	mux.HandleFunc("GET /api/changes/timeline", m.timeline)
	mux.HandleFunc("GET /api/changes/related", m.relatedChanges)
	mux.HandleFunc("GET /api/changes/timeline/settings", m.getTimelineSettings)
	mux.HandleFunc("PUT /api/changes/timeline/settings", m.saveTimelineSettings)
	mux.HandleFunc("GET /api/changes/requests", m.listRequests)
	mux.HandleFunc("POST /api/changes/requests", m.createRequest)
	mux.HandleFunc("POST /api/changes/requests/{id}/cancel", m.cancelRequest)
	mux.HandleFunc("GET /api/changes/overrides", m.listOverrides)
	mux.HandleFunc("POST /api/changes/overrides", m.createOverride)
	mux.HandleFunc("POST /api/changes/overrides/{id}/revoke", m.revokeOverride)
	mux.HandleFunc("PUT /api/changes/actions/{id}", m.setAction)
	mux.HandleFunc("GET /api/changes/ical-token", m.myToken)
	mux.HandleFunc("POST /api/changes/ical-token", m.createToken)
	mux.HandleFunc("POST /api/changes/ical-token/revoke", m.revokeMyToken)
	mux.HandleFunc("GET /api/changes/ical-tokens", m.listTokens)
	mux.HandleFunc("POST /api/changes/ical-tokens/{id}/revoke", m.revokeToken)
}

const freezeColumns = `id::text,title,description,schedule,scope,classes,applies_to,mode,deferred,approval,override,enabled,archived_at,archived_by,created_by,updated_by,version,created_at,updated_at,quiet_plugin,quiet_connection`

func scanFreeze(row pgx.Row) (Freeze, error) {
	var f Freeze
	var sched, scope, appr, over []byte
	var quiet QuietRef
	err := row.Scan(&f.ID, &f.Title, &f.Description, &sched, &scope, &f.Classes, &f.AppliesTo, &f.Mode, &f.Deferred, &appr, &over, &f.Enabled,
		&f.ArchivedAt, &f.ArchivedBy, &f.CreatedBy, &f.UpdatedBy, &f.Version, &f.CreatedAt, &f.UpdatedAt, &quiet.Plugin, &quiet.Connection)
	if err != nil {
		return f, err
	}
	if quiet.Plugin != "" {
		f.Quiet = &quiet
	}
	_ = json.Unmarshal(sched, &f.Schedule)
	_ = json.Unmarshal(scope, &f.Scope)
	_ = json.Unmarshal(appr, &f.Approval)
	_ = json.Unmarshal(over, &f.Override)
	f.normalize()
	return f, nil
}

// normalize fills empty lists, so JSON has [] rather than null.
func (f *Freeze) normalize() {
	for _, l := range []*[]string{&f.Classes, &f.Scope.Servers, &f.Scope.Stacks, &f.Scope.Tags, &f.Scope.Environments, &f.Approval.Groups, &f.Approval.Roles} {
		if *l == nil {
			*l = []string{}
		}
	}
	if f.Schedule.Weekdays == nil {
		f.Schedule.Weekdays = []int{}
	}
	if f.Schedule.DaysOfMonth == nil {
		f.Schedule.DaysOfMonth = []int{}
	}
}

// timing fills On, Current and Next for now.
func (f *Freeze) timing(now time.Time) {
	f.On = f.Enabled && f.ArchivedAt == nil && f.Schedule.On(now)
	f.Current, f.Next = nil, nil
	if !f.Enabled || f.ArchivedAt != nil {
		return
	}
	from, to, ok := f.Schedule.Span(now)
	if !ok {
		return
	}
	manual := f.Schedule.Strategy == "manual"
	if f.On && !manual {
		f.Current = &maintenance.Occurrence{From: from, To: to}
		if a, b, ok := f.Schedule.Span(to); ok && a.After(from) {
			f.Next = &maintenance.Occurrence{From: a, To: b}
		}
	} else if !f.On {
		f.Next = &maintenance.Occurrence{From: from, To: to}
	}
}

// until is when the occurrence on now ends; nil for a manual freeze.
func (f Freeze) until(now time.Time) *time.Time {
	if f.Schedule.Strategy == "manual" {
		return nil
	}
	if _, to, ok := f.Schedule.Span(now); ok {
		return &to
	}
	return nil
}

// freezes lists freezes; archived ones only when asked.
func (m *Module) freezes(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, archived bool) ([]Freeze, error) {
	rows, err := q.Query(ctx, `SELECT `+freezeColumns+` FROM change_freezes WHERE (archived_at IS NOT NULL)=$1 ORDER BY lower(title)`, archived)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Freeze{}
	now := m.now()
	for rows.Next() {
		f, err := scanFreeze(rows)
		if err != nil {
			return nil, err
		}
		f.timing(now)
		out = append(out, f)
	}
	return out, rows.Err()
}

// Active lists the freezes on at t.
func (m *Module) Active(ctx context.Context, t time.Time) ([]Freeze, error) {
	all, err := m.freezes(ctx, m.DB, false)
	out := []Freeze{}
	for _, f := range all {
		if f.Enabled && f.Schedule.On(t) {
			f.timing(t)
			out = append(out, f)
		}
	}
	return out, err
}
