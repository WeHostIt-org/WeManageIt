// Package killswitches is the Kill Switches page (docs/KILL-SWITCHES.md):
// every kill switch in one place, Kill All, and a log of who used one,
// when and why.
//
// A switch keeps its own state in the module it stops (the AI policy, the
// Cloud settings, job_stops for automations and agent jobs); this package
// turns them on and off together, records it, and follows what the stopped
// executions do afterwards.
//
// The switches cover the whole installation, tenants included, so only its
// administrators use them.
package killswitches

import (
	"context"
	"encoding/csv"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const maxReason = 300

// stopWithin is how long a stopped execution has to end before the page
// says it could not be stopped.
const stopWithin = 15 * time.Second

const schemaV1 = `
CREATE TABLE kill_events(
 id uuid PRIMARY KEY, stop boolean NOT NULL, whole boolean NOT NULL DEFAULT false,
 switches text[] NOT NULL, open_switches text[] NOT NULL DEFAULT '{}',
 actor_id text NOT NULL DEFAULT '', actor text NOT NULL, at timestamptz NOT NULL DEFAULT now(),
 replies integer NOT NULL DEFAULT 0,
 reason text NOT NULL DEFAULT '', reason_by text NOT NULL DEFAULT '', reason_at timestamptz);
CREATE INDEX kill_events_at ON kill_events(at DESC);
CREATE TABLE kill_event_jobs(
 event_id uuid NOT NULL REFERENCES kill_events(id) ON DELETE CASCADE, job_id text NOT NULL,
 kind text NOT NULL, label text NOT NULL, actor text NOT NULL,
 finishes boolean NOT NULL, fixed boolean NOT NULL, why text NOT NULL, PRIMARY KEY(event_id,job_id));
INSERT INTO module_migrations VALUES('killswitches',1);`

// Switch is one kill switch.
type Switch struct {
	ID, Title, Description string
	// InAll says Kill All stops it.
	InAll bool
	// Page is the page with the feature's own settings, as a hash.
	Page string
	// Stopped reads the switch; Running counts what runs now.
	Stopped func(ctx context.Context) (bool, error)
	Running func(ctx context.Context) (int, error)
	// Set turns it on (stop) or off within the caller's transaction, and
	// Explain says why it is on, for a switch that keeps its own reason.
	Set     func(ctx context.Context, tx pgx.Tx, u platform.User, stop bool, reason string) error
	Explain func(ctx context.Context, tx pgx.Tx, u platform.User, reason string) error
	// Class is the executions StopRunning stops, for automations and jobs.
	Class string
}

// Module is the Kill Switches page.
type Module struct {
	DB   *pgxpool.Pool
	Jobs *jobs.Module
	// Switches are this edition's, in the page's order.
	Switches []Switch
	// StepUp asks for a recent sign-in, answering the request when there
	// was none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
}

// New prepares the module's tables.
func New(ctx context.Context, db *pgxpool.Pool, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.killswitches.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='killswitches' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV1); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Jobs: queue}, tx.Commit(ctx)
}

// JobSwitches are the switches for automations and agent jobs.
func JobSwitches(queue *jobs.Module) []Switch {
	of := func(class, title, description string) Switch {
		return Switch{ID: class, Title: title, Description: description, InAll: true, Class: class,
			Stopped: func(ctx context.Context) (bool, error) {
				s, err := queue.Stopped(ctx)
				return s[class], err
			},
			Running: func(ctx context.Context) (int, error) {
				n, err := queue.RunningByClass(ctx)
				return n[class], err
			},
			Set: func(ctx context.Context, tx pgx.Tx, _ platform.User, stop bool, _ string) error {
				if stop {
					return queue.BlockTx(ctx, tx, class)
				}
				return queue.ResumeTx(ctx, tx, class)
			}}
	}
	return []Switch{
		of(jobs.StopAutomations, "Automations", "Flows, Scripts, Procedures, Runbook steps, Schedules and Triggers"),
		of(jobs.StopAgentJobs, "Agent Jobs", "Deploys, updates, backups and commands on Servers"),
	}
}

// Register adds the module's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/kill-switches", m.get)
	mux.HandleFunc("GET /api/kill-switches/status", m.status)
	mux.HandleFunc("GET /api/kill-switches/log", m.log)
	mux.HandleFunc("GET /api/kill-switches/log.csv", m.export)
	mux.HandleFunc("POST /api/kill-switches/stop", m.stop)
	mux.HandleFunc("POST /api/kill-switches/resume", m.resume)
	mux.HandleFunc("PUT /api/kill-switches/events/{id}/reason", m.explain)
}

// SwitchView is a switch as the page shows it.
type SwitchView struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	InAll       bool       `json:"inAll"`
	Page        string     `json:"page,omitempty"`
	Stopped     bool       `json:"stopped"`
	Running     int        `json:"running"`
	StoppedBy   string     `json:"stoppedBy,omitempty"`
	StoppedAt   *time.Time `json:"stoppedAt,omitempty"`
	Reason      string     `json:"reason,omitempty"`
}

// Work is an execution a stop met that did not simply stop.
type Work struct {
	JobID string `json:"jobId"`
	Label string `json:"label"`
	Actor string `json:"actor"`
	// State is stopping, finishing or unstopped (it did not end in time, or
	// its outcome is unknown and it may still run on its Server).
	State     string     `json:"state"`
	Why       string     `json:"why,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	// CanStop says Stop Anyway may cancel it.
	CanStop bool `json:"canStop"`
}

// Event is one use of the page.
type Event struct {
	ID string `json:"id"`
	// Stop is true when switches were turned on, false when turned back
	// off; Whole says it was Kill All.
	Stop     bool       `json:"stop"`
	Whole    bool       `json:"whole"`
	Switches []string   `json:"switches"`
	Titles   []string   `json:"titles"`
	Actor    string     `json:"actor"`
	At       time.Time  `json:"at"`
	Reason   string     `json:"reason"`
	ReasonBy string     `json:"reasonBy,omitempty"`
	ReasonAt *time.Time `json:"reasonAt,omitempty"`
}

// Current is the stop in effect, with what became of the work it met.
type Current struct {
	Event
	// Stopped counts what ended, AI replies included; Work is the rest.
	Stopped int    `json:"stopped"`
	Work    []Work `json:"work"`
}

// View is the page.
type View struct {
	Switches []SwitchView `json:"switches"`
	// AllStopped says everything Kill All stops is stopped.
	AllStopped bool     `json:"allStopped"`
	Current    *Current `json:"current"`
	Log        []Event  `json:"log"`
}

// Status is what every page's banner needs.
type Status struct {
	Stopped []string `json:"stopped"`
	Titles  []string `json:"titles"`
	All     bool     `json:"all"`
	By      string   `json:"by,omitempty"`
}

// Input names the switches to turn on or off; All is Kill All's.
type Input struct {
	All      bool     `json:"all"`
	Switches []string `json:"switches"`
	Reason   string   `json:"reason"`
}

// ReasonInput says why a switch was used.
type ReasonInput struct {
	Reason string `json:"reason"`
}

func clean(reason string) string {
	r := []rune(strings.TrimSpace(reason))
	if len(r) > maxReason {
		r = r[:maxReason]
	}
	return string(r)
}

// admin lets the installation's own administrators through: the switches
// reach every tenant.
func (m *Module) admin(w http.ResponseWriter, r *http.Request) bool {
	if tenant.Of(r.Context()) != tenant.Platform {
		platform.Error(w, 403, "Kill switches belong to the main instance")
		return false
	}
	return platform.RequireRole(w, r, "admin")
}

func (m *Module) find(id string) (Switch, bool) {
	for _, s := range m.Switches {
		if s.ID == id {
			return s, true
		}
	}
	return Switch{}, false
}

func (m *Module) titles(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if s, ok := m.find(id); ok {
			out = append(out, s.Title)
		} else {
			out = append(out, id)
		}
	}
	return out
}

const eventColumns = `id::text,stop,whole,switches,actor,at,reason,reason_by,reason_at`

func (m *Module) scan(row pgx.Row, more ...any) (Event, error) {
	var e Event
	err := row.Scan(append([]any{&e.ID, &e.Stop, &e.Whole, &e.Switches, &e.Actor, &e.At, &e.Reason, &e.ReasonBy, &e.ReasonAt}, more...)...)
	e.Titles = m.titles(e.Switches)
	return e, err
}

func (m *Module) events(ctx context.Context, limit int) ([]Event, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+eventColumns+` FROM kill_events ORDER BY at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		e, err := m.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// openEvent is a stop some of whose switches are still on.
type openEvent struct {
	Event
	open    []string
	replies int
}

// opened reads the stops in effect, newest first.
func (m *Module) opened(ctx context.Context) ([]openEvent, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+eventColumns+`,open_switches,replies FROM kill_events WHERE stop AND cardinality(open_switches)>0 ORDER BY at DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []openEvent
	for rows.Next() {
		var o openEvent
		if o.Event, err = m.scan(rows, &o.open, &o.replies); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// states reads every switch.
func (m *Module) states(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	for _, s := range m.Switches {
		on, err := s.Stopped(ctx)
		if err != nil {
			return nil, err
		}
		out[s.ID] = on
	}
	return out, nil
}

func (m *Module) allStopped(states map[string]bool) bool {
	for _, s := range m.Switches {
		if s.InAll && !states[s.ID] {
			return false
		}
	}
	return true
}

// View reads the page.
func (m *Module) View(ctx context.Context) (View, error) {
	v := View{Switches: []SwitchView{}, Log: []Event{}}
	states, err := m.states(ctx)
	if err != nil {
		return v, err
	}
	open, err := m.opened(ctx)
	if err != nil {
		return v, err
	}
	for _, s := range m.Switches {
		x := SwitchView{ID: s.ID, Title: s.Title, Description: s.Description, InAll: s.InAll, Page: s.Page, Stopped: states[s.ID]}
		if x.Running, err = s.Running(ctx); err != nil {
			return v, err
		}
		if x.Stopped {
			for _, o := range open {
				if slices.Contains(o.open, s.ID) {
					at := o.At
					x.StoppedBy, x.StoppedAt, x.Reason = o.Actor, &at, o.Reason
					break
				}
			}
		}
		v.Switches = append(v.Switches, x)
	}
	v.AllStopped = m.allStopped(states)
	// The page follows Kill All while it is on, otherwise the newest stop
	// of something Kill All covers.
	for _, whole := range []bool{true, false} {
		for _, o := range open {
			if v.Current == nil && (o.Whole || !whole) && slices.ContainsFunc(o.open, func(id string) bool { s, ok := m.find(id); return ok && s.InAll && states[id] }) {
				if v.Current, err = m.follow(ctx, o); err != nil {
					return v, err
				}
			}
		}
	}
	v.Log, err = m.events(ctx, 50)
	return v, err
}

// follow says what became of the work a stop met.
func (m *Module) follow(ctx context.Context, o openEvent) (*Current, error) {
	c := &Current{Event: o.Event, Stopped: o.replies, Work: []Work{}}
	rows, err := m.DB.Query(ctx, `SELECT k.job_id,k.label,k.actor,k.finishes,k.fixed,k.why,COALESCE(j.state,''),COALESCE(j.cancel_requested,true),COALESCE(j.interrupted,false),j.started_at,now()-$2::timestamptz>make_interval(secs=>$3)
 FROM kill_event_jobs k LEFT JOIN jobs j ON j.id::text=k.job_id WHERE k.event_id::text=$1 ORDER BY k.finishes,j.sequence`, o.ID, o.At, stopWithin.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var w Work
		var finishes, fixed, asked, interrupted, late bool
		var why, state string
		if err := rows.Scan(&w.JobID, &w.Label, &w.Actor, &finishes, &fixed, &why, &state, &asked, &interrupted, &w.StartedAt, &late); err != nil {
			return nil, err
		}
		switch {
		case state == "running" && finishes && !asked:
			w.State, w.Why, w.CanStop = "finishing", why, !fixed
		case state == "running" && !late:
			w.State = "stopping"
		case state == "running":
			w.State, w.Why = "unstopped", "It has not stopped yet, so it may still be running on its Server."
			// Asked for again when asking failed the first time.
			w.CanStop = !asked
		case interrupted:
			w.State, w.Why = "unstopped", "WeManageIt lost track of it, so it may still be running on its Server. Check the Server."
		default:
			// Ended: stopped, or done by itself.
			c.Stopped++
			continue
		}
		c.Work = append(c.Work, w)
	}
	return c, rows.Err()
}

func (m *Module) fail(w http.ResponseWriter, r *http.Request, message string, err error) {
	slog.ErrorContext(r.Context(), message, "request_id", platform.RequestID(r.Context()), "error", err)
	platform.Error(w, 500, message)
}

func (m *Module) answer(w http.ResponseWriter, r *http.Request) {
	v, err := m.View(r.Context())
	if err != nil {
		m.fail(w, r, "Could not read the kill switches", err)
		return
	}
	platform.JSON(w, 200, v)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if m.admin(w, r) {
		m.answer(w, r)
	}
}

// status is read by every page, by everyone signed in: their own work is
// refused while a switch is on.
func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	ctx := tenant.AsPlatform(r.Context())
	states, err := m.states(ctx)
	if err != nil {
		m.fail(w, r, "Could not read the kill switches", err)
		return
	}
	out := Status{Stopped: []string{}, Titles: []string{}, All: m.allStopped(states)}
	for _, s := range m.Switches {
		if s.InAll && states[s.ID] {
			out.Stopped, out.Titles = append(out.Stopped, s.ID), append(out.Titles, s.Title)
		}
	}
	// Tenants' people do not see who runs the installation.
	if len(out.Stopped) > 0 && tenant.Of(r.Context()) == tenant.Platform {
		if open, err := m.opened(ctx); err == nil {
			for _, o := range open {
				if slices.ContainsFunc(o.open, func(id string) bool { return slices.Contains(out.Stopped, id) }) {
					out.By = o.Actor
					break
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) log(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	list, err := m.events(r.Context(), 500)
	if err != nil {
		m.fail(w, r, "Could not read the log", err)
		return
	}
	platform.JSON(w, 200, list)
}

// what says what an event did, for the export.
func (e Event) what() string {
	switch {
	case e.Stop && e.Whole:
		return "Kill All Turned On"
	case e.Stop:
		return strings.Join(e.Titles, ", ") + " Stopped"
	}
	return strings.Join(e.Titles, ", ") + " Turned Back On"
}

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	list, err := m.events(r.Context(), 100000)
	if err != nil {
		m.fail(w, r, "Could not read the log", err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="kill-switches.csv"`)
	c := csv.NewWriter(w)
	_ = c.Write([]string{"When", "Who", "What", "Reason", "Reason By"})
	for _, e := range list {
		_ = c.Write([]string{e.At.UTC().Format(time.RFC3339), cell(e.Actor), cell(e.what()), cell(e.Reason), cell(e.ReasonBy)})
	}
	c.Flush()
}

// cell keeps a spreadsheet from running typed text as a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// chosen reads which switches a request names.
func (m *Module) chosen(in Input) ([]Switch, error) {
	var out []Switch
	for _, s := range m.Switches {
		if (in.All && s.InAll) || (!in.All && slices.Contains(in.Switches, s.ID)) {
			out = append(out, s)
		}
	}
	if len(out) == 0 || (!in.All && len(out) != len(in.Switches)) {
		return nil, errors.New("Choose the switches")
	}
	return out, nil
}

// stop turns switches on. It never waits for a reason or a sign-in: new
// work is blocked first, in one transaction, then what runs is stopped.
func (m *Module) stop(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	list, err := m.chosen(in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Once pressed it finishes, even when the browser goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
	defer cancel()
	u := platform.CurrentUser(r)
	states, err := m.states(ctx)
	if err != nil {
		// Unknown is not stopped: every switch is turned on.
		slog.ErrorContext(ctx, "Reading the kill switches failed; stopping anyway", "error", err)
		states = map[string]bool{}
	}
	var fresh []Switch
	replies := 0
	for _, s := range list {
		if states[s.ID] {
			continue
		}
		fresh = append(fresh, s)
		if s.Class == "" {
			if n, err := s.Running(ctx); err == nil && s.ID == "ai" {
				replies = n
			}
		}
	}
	event := ""
	if len(fresh) > 0 {
		if event, err = m.turnOn(ctx, r, u, fresh, in.All, clean(in.Reason), replies); err != nil {
			m.fail(w, r, "Could not turn the kill switch on. Nothing was stopped; try again", err)
			return
		}
	} else if open, err := m.opened(ctx); err == nil && len(open) > 0 {
		// Pressed again while it is on: whatever still runs is asked again.
		event = open[0].ID
	}
	var failed error
	for _, s := range list {
		if s.Class == "" {
			continue
		}
		met, err := m.Jobs.StopRunning(ctx, u, s.Class)
		if err != nil {
			failed = err
		}
		for _, j := range met {
			if event == "" {
				break
			}
			if _, err := m.DB.Exec(ctx, `INSERT INTO kill_event_jobs(event_id,job_id,kind,label,actor,finishes,fixed,why)
 SELECT $1::uuid,id::text,kind,label,actor,$3,$4,$5 FROM jobs WHERE id::text=$2 ON CONFLICT DO NOTHING`, event, j.ID, j.Finishes, j.Fixed, j.Why); err != nil {
				failed = err
			}
		}
	}
	if failed != nil {
		// New work is blocked already; the page shows what still runs.
		slog.ErrorContext(ctx, "A kill switch could not ask every execution to stop", "error", failed)
	}
	m.answer(w, r)
}

func ids(list []Switch) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = s.ID
	}
	return out
}

func (m *Module) turnOn(ctx context.Context, r *http.Request, u platform.User, list []Switch, whole bool, reason string, replies int) (string, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	for _, s := range list {
		if err := s.Set(ctx, tx, u, true, reason); err != nil {
			return "", err
		}
	}
	id, err := m.record(ctx, tx, u, ids(list), true, whole, reason, replies)
	if err != nil {
		return "", err
	}
	if err := platform.AuditTx(ctx, tx, r, "killswitch.on", strings.Join(ids(list), ","), "success", nil,
		map[string]any{"switches": ids(list), "killAll": whole, "reason": reason}); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

// record writes an event and closes the stops that turning switches back
// on ends.
func (m *Module) record(ctx context.Context, tx pgx.Tx, u platform.User, switches []string, stop, whole bool, reason string, replies int) (string, error) {
	id := platform.ID()
	open := switches
	if !stop {
		open = []string{}
		if _, err := tx.Exec(ctx, `UPDATE kill_events SET open_switches=ARRAY(SELECT x FROM unnest(open_switches) x WHERE x<>ALL($1)) WHERE stop AND open_switches && $1`, switches); err != nil {
			return "", err
		}
	}
	by, at := "", any(nil)
	if reason != "" {
		by, at = u.Username, time.Now().UTC()
	}
	_, err := tx.Exec(ctx, `INSERT INTO kill_events(id,stop,whole,switches,open_switches,actor_id,actor,replies,reason,reason_by,reason_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		id, stop, whole, switches, open, u.ID, u.Username, replies, reason, by, at)
	return id, err
}

// Record notes a switch used on its own feature's page (AI Policy, Cloud
// settings), in that change's transaction.
func (m *Module) Record(ctx context.Context, tx pgx.Tx, u platform.User, id string, stop bool, reason string) error {
	if tenant.Of(ctx) != tenant.Platform {
		// A tenant's own setting, not the installation's switch.
		return nil
	}
	_, err := m.record(ctx, tx, u, []string{id}, stop, false, clean(reason), 0)
	return err
}

// Explained notes a reason given on the feature's own page.
func (m *Module) Explained(ctx context.Context, tx pgx.Tx, u platform.User, id, reason string) error {
	if tenant.Of(ctx) != tenant.Platform {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE kill_events SET reason=$2,reason_by=$3,reason_at=now() WHERE id=(SELECT id FROM kill_events WHERE stop AND $1=ANY(open_switches) ORDER BY at DESC LIMIT 1)`, id, clean(reason), u.Username)
	return err
}

// resume turns switches off again: a reason and a recent sign-in first.
func (m *Module) resume(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	list, err := m.chosen(in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	reason := clean(in.Reason)
	if reason == "" {
		platform.Error(w, 400, "Say what happened before turning anything back on")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	states, err := m.states(ctx)
	if err != nil {
		m.fail(w, r, "Could not read the kill switches", err)
		return
	}
	list = slices.DeleteFunc(list, func(s Switch) bool { return !states[s.ID] })
	if len(list) == 0 {
		platform.Error(w, 409, "These are already on; reload the page")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		m.fail(w, r, "Could not turn the switches back on", err)
		return
	}
	defer tx.Rollback(ctx)
	// The stop itself gets the reason too when nobody gave one.
	if _, err = tx.Exec(ctx, `UPDATE kill_events SET reason=$2,reason_by=$3,reason_at=now() WHERE stop AND reason='' AND open_switches && $1`, ids(list), reason, u.Username); err != nil {
		m.fail(w, r, "Could not turn the switches back on", err)
		return
	}
	for _, s := range list {
		if err := s.Set(ctx, tx, u, false, reason); err != nil {
			m.fail(w, r, "Could not turn the switches back on", err)
			return
		}
	}
	if _, err = m.record(ctx, tx, u, ids(list), false, false, reason, 0); err == nil {
		err = platform.AuditTx(ctx, tx, r, "killswitch.off", strings.Join(ids(list), ","), "success", nil, map[string]any{"switches": ids(list), "reason": reason})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		m.fail(w, r, "Could not turn the switches back on", err)
		return
	}
	m.answer(w, r)
}

// explain gives or replaces the reason of a stop.
func (m *Module) explain(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	var in ReasonInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason := clean(in.Reason)
	if reason == "" {
		platform.Error(w, 400, "Say what happened")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		m.fail(w, r, "Could not save the reason", err)
		return
	}
	defer tx.Rollback(ctx)
	var before string
	var open []string
	err = tx.QueryRow(ctx, `SELECT reason,open_switches FROM kill_events WHERE id::text=$1 AND stop FOR UPDATE`, r.PathValue("id")).Scan(&before, &open)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Log entry not found")
		return
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE kill_events SET reason=$2,reason_by=$3,reason_at=now() WHERE id::text=$1`, r.PathValue("id"), reason, u.Username)
	}
	for _, id := range open {
		if s, ok := m.find(id); ok && s.Explain != nil && err == nil {
			err = s.Explain(ctx, tx, u, reason)
		}
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "killswitch.reason", r.PathValue("id"), "success", map[string]any{"reason": before}, map[string]any{"reason": reason})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		m.fail(w, r, "Could not save the reason", err)
		return
	}
	m.answer(w, r)
}
