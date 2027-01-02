package changes

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Planned is a change expected in the future: a Schedule occurrence, a run
// waiting for a maintenance window, a GitOps automation waiting, an open
// Runbook run.
type Planned struct {
	ID string `json:"id"`
	// Source is schedule, remediation, compliance, packages, proxmox,
	// automation or runbook.
	Source  string     `json:"source"`
	Class   string     `json:"class"`
	Kind    string     `json:"kind"`
	Label   string     `json:"label"`
	At      time.Time  `json:"at"`
	Until   *time.Time `json:"until,omitempty"`
	Servers []string   `json:"servers"`
	Stacks  []string   `json:"stacks"`
	// Automatic changes wait or skip during a freeze; people get blocked.
	Automatic bool `json:"automatic"`
	// Link is a hash route to open it.
	Link string `json:"link"`
	// Conflict says what a freeze will do to it: block, approval, warn,
	// wait or skip; empty when no freeze covers it.
	Conflict string      `json:"conflict,omitempty"`
	Freezes  []FreezeRef `json:"freezes,omitempty"`
}

// Band is a window drawn behind the calendar: maintenance and allow
// windows (package updates, Proxmox updates, remediation policy, GitOps
// automation, planned maintenance).
type Band struct {
	ID     string    `json:"id"`
	Source string    `json:"source"`
	Title  string    `json:"title"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	Link   string    `json:"link"`
}

// FreezeBand is an occurrence of a freeze in the calendar's range.
type FreezeBand struct {
	FreezeID string    `json:"freezeId"`
	Title    string    `json:"title"`
	Mode     string    `json:"mode"`
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
}

// Calendar is what the change calendar shows for a range.
type Calendar struct {
	From      time.Time       `json:"from"`
	To        time.Time       `json:"to"`
	Events    []Event         `json:"events"`
	Planned   []Planned       `json:"planned"`
	Freezes   []FreezeBand    `json:"freezes"`
	Bands     []Band          `json:"bands"`
	Requests  []ChangeRequest `json:"requests"`
	Overrides []Override      `json:"overrides"`
	// Truncated says some events or planned changes were left out.
	Truncated bool `json:"truncated"`
}

// maxRange is the longest range one calendar read covers.
const maxRange = 92 * 24 * time.Hour

const maxItems = 2000

func parseRange(r *http.Request, now time.Time) (time.Time, time.Time, error) {
	parse := func(name string, def time.Time) (time.Time, error) {
		v := r.URL.Query().Get(name)
		if v == "" {
			return def, nil
		}
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t, nil
		}
		return time.Parse("2006-01-02", v)
	}
	from, err := parse("from", now.AddDate(0, 0, -7))
	if err != nil {
		return from, from, fmt.Errorf("from is a date or an RFC 3339 time")
	}
	to, err := parse("to", from.AddDate(0, 0, 14))
	if err != nil {
		return from, to, fmt.Errorf("to is a date or an RFC 3339 time")
	}
	if !to.After(from) || to.Sub(from) > maxRange {
		return from, to, fmt.Errorf("Choose a range of up to 92 days that ends after it starts")
	}
	return from, to, nil
}

// filter is what the calendar's filters keep.
type filter struct {
	servers, stacks, classes []string
}

func filterOf(r *http.Request) filter {
	split := func(name string) []string {
		out := []string{}
		for _, v := range strings.Split(r.URL.Query().Get(name), ",") {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, strings.ToLower(v))
			}
		}
		return out
	}
	return filter{servers: split("servers"), stacks: split("stacks"), classes: split("classes")}
}

func (f filter) keeps(class string, servers, stacks []string) bool {
	if len(f.classes) > 0 && !slices.Contains(f.classes, class) {
		return false
	}
	if len(f.servers)+len(f.stacks) == 0 {
		return true
	}
	return overlap(f.servers, servers) || overlap(f.stacks, stacks)
}

// visible reports whether a person may see a change touching servers and
// stacks: administrators see everything; others what they may read (a
// change with unknown scope only to administrators and its actor).
func (m *Module) visible(ctx context.Context, u platform.User, actorID string, servers, stacks []string) bool {
	if u.Role == "admin" || (actorID != "" && actorID == u.ID) {
		return true
	}
	return m.readsAll(ctx, u, servers, stacks)
}

func (m *Module) calendar(w http.ResponseWriter, r *http.Request) {
	from, to, err := parseRange(r, m.now())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	sources := r.URL.Query().Get("sources")
	want := func(s string) bool { return sources == "" || slices.Contains(strings.Split(sources, ","), s) }
	cal, _, err := m.build(r.Context(), platform.CurrentUser(r), from, to, filterOf(r), want)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	platform.JSON(w, 200, cal)
}

// build is the calendar for [from, to) as u sees it: changes touching
// Servers or Stacks u cannot read are left out. want says which sources
// (events, planned, bands) to read. It also returns the freeze windows
// (not archived), which the iCal feed expands itself. The error's text is
// safe to show.
func (m *Module) build(ctx context.Context, u platform.User, from, to time.Time, f filter, want func(string) bool) (Calendar, []Freeze, error) {
	now := m.now()
	cal := Calendar{From: from, To: to, Events: []Event{}, Planned: []Planned{}, Freezes: []FreezeBand{}, Bands: []Band{}, Requests: []ChangeRequest{}, Overrides: []Override{}}
	if want("events") {
		events, more, err := m.ledgerRange(ctx, from, to, maxItems)
		if err != nil {
			return cal, nil, fmt.Errorf("Could not load changes")
		}
		cal.Truncated = more
		for _, e := range events {
			if f.keeps(e.Class, e.Servers, e.Stacks) && m.visible(ctx, u, e.actorID, e.Servers, e.Stacks) {
				cal.Events = append(cal.Events, e.Event)
			}
		}
	}
	freezes, err := m.freezes(ctx, m.DB, false)
	if err != nil {
		return cal, nil, fmt.Errorf("Could not load freeze windows")
	}
	for _, fr := range freezes {
		if !fr.Enabled {
			continue
		}
		for _, o := range fr.Schedule.Occurrences(from, to, 400) {
			cal.Freezes = append(cal.Freezes, FreezeBand{FreezeID: fr.ID, Title: fr.Title, Mode: fr.Mode, From: maxTime(o.From, from), To: minTime(o.To, to)})
		}
	}
	if want("planned") {
		for _, source := range m.Planned {
			list, err := source(ctx, from, to)
			if err != nil {
				slog.ErrorContext(ctx, "Change calendar: a planned-change source failed", "request_id", platform.RequestID(ctx), "error", err)
				continue
			}
			for _, p := range list {
				if len(cal.Planned) >= maxItems {
					cal.Truncated = true
					break
				}
				if p.Servers == nil {
					p.Servers = []string{}
				}
				if p.Stacks == nil {
					p.Stacks = []string{}
				}
				if !f.keeps(p.Class, p.Servers, p.Stacks) || !m.visible(ctx, u, "", p.Servers, p.Stacks) {
					continue
				}
				m.conflict(ctx, freezes, &p)
				cal.Planned = append(cal.Planned, p)
			}
		}
		slices.SortFunc(cal.Planned, func(a, b Planned) int { return a.At.Compare(b.At) })
	}
	if want("bands") {
		for _, source := range m.Bands {
			list, err := source(ctx, from, to)
			if err != nil {
				slog.ErrorContext(ctx, "Change calendar: a window source failed", "request_id", platform.RequestID(ctx), "error", err)
				continue
			}
			for _, b := range list {
				// Settings may list the same window twice.
				if !slices.ContainsFunc(cal.Bands, func(o Band) bool { return o.ID == b.ID }) {
					cal.Bands = append(cal.Bands, b)
				}
			}
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT `+requestColumns+` FROM change_requests r WHERE r.created_at<$2 AND (r.resolved_at IS NULL OR r.resolved_at>=$1) ORDER BY r.created_at LIMIT 500`, from, to)
	if err == nil {
		for rows.Next() {
			c, err := scanRequest(rows)
			if err == nil && m.visible(ctx, u, c.requesterID, c.Servers, c.Stacks) {
				cal.Requests = append(cal.Requests, c)
			}
		}
		rows.Close()
	}
	rows, err = m.DB.Query(ctx, `SELECT `+overrideColumns+` FROM change_overrides o WHERE o.starts_at<$2 AND COALESCE(o.revoked_at,o.ends_at)>$1 ORDER BY o.starts_at LIMIT 500`, from, to)
	if err == nil {
		for rows.Next() {
			if o, err := scanOverride(rows, now); err == nil {
				cal.Overrides = append(cal.Overrides, o)
			}
		}
		rows.Close()
	}
	return cal, freezes, nil
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// conflict marks a planned change that falls in a freeze, by the freezes'
// scope as far as the planned change names Servers and Stacks.
func (m *Module) conflict(ctx context.Context, freezes []Freeze, p *Planned) {
	sc, err := m.resolve(ctx, m.DB, Request{Servers: p.Servers, Stacks: p.Stacks})
	if err != nil {
		return
	}
	worst := ""
	for _, f := range freezes {
		if !f.Enabled || !f.Schedule.On(p.At) || !classMatch(f.Classes, p.Class) || (f.AppliesTo == "automatic" && !p.Automatic) || !f.Scope.covers(sc) {
			continue
		}
		p.Freezes = append(p.Freezes, FreezeRef{ID: f.ID, Title: f.Title, Mode: f.Mode, Until: f.until(p.At)})
		if strictness[f.Mode] > strictness[worst] {
			worst = f.Mode
			if p.Automatic && f.Mode != "warn" {
				p.Conflict = f.Deferred
				continue
			}
			p.Conflict = f.Mode
		}
	}
}

// ledgerEvent is an event with who made it, for access checks.
type ledgerEvent struct {
	Event
	actorID string
}

const eventColumns = `e.id::text,e.at,e.kind,e.class,e.label,e.servers::text[],e.stacks::text[],e.actor,e.origin,e.decision,e.freeze_ids::text[],COALESCE(e.override_id::text,''),
 COALESCE(e.request_id::text,''),COALESCE(e.job_id::text,''),COALESCE(e.runbook_run_id::text,''),COALESCE(NULLIF(e.state,''),j.state,''),COALESCE(e.finished_at,j.finished_at),COALESCE(e.actor_id::text,'')`

func (m *Module) ledgerRange(ctx context.Context, from, to time.Time, limit int) ([]ledgerEvent, bool, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+eventColumns+` FROM change_events e LEFT JOIN jobs j ON j.id=e.job_id WHERE e.at>=$1 AND e.at<$2 ORDER BY e.at DESC LIMIT $3`, from, to, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []ledgerEvent{}
	for rows.Next() {
		var e ledgerEvent
		if err = rows.Scan(&e.ID, &e.At, &e.Kind, &e.Class, &e.Label, &e.Servers, &e.Stacks, &e.Actor, &e.Origin, &e.Decision, &e.FreezeIDs, &e.OverrideID,
			&e.RequestID, &e.JobID, &e.RunbookRunID, &e.State, &e.FinishedAt, &e.actorID); err != nil {
			return nil, false, err
		}
		out = append(out, e)
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, rows.Err()
}

// events lists the ledger, newest first, a page at a time (before is the
// at of the last event of the previous page).
func (m *Module) events(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	to := m.now().Add(time.Minute)
	if b := r.URL.Query().Get("before"); b != "" {
		t, err := time.Parse(time.RFC3339Nano, b)
		if err != nil {
			platform.Error(w, 400, "before is an RFC 3339 time")
			return
		}
		to = t
	}
	list, _, err := m.ledgerRange(ctx, time.Time{}, to, limit*4)
	if err != nil {
		platform.Error(w, 500, "Could not load changes")
		return
	}
	f := filterOf(r)
	decision := r.URL.Query().Get("decision")
	out := []Event{}
	for _, e := range list {
		if len(out) == limit {
			break
		}
		if (decision == "" || e.Decision == decision) && f.keeps(e.Class, e.Servers, e.Stacks) && m.visible(ctx, u, e.actorID, e.Servers, e.Stacks) {
			out = append(out, e.Event)
		}
	}
	platform.JSON(w, 200, out)
}

// Start runs the ticker until ctx ends: it copies finished executions'
// states into the ledger, publishes and alerts when the set of freezes on
// changes, and closes the alerts of overrides that ended. Run it on the
// leader only.
func (m *Module) Start(ctx context.Context) {
	interval := m.Interval
	if interval <= 0 {
		interval = time.Minute
	}
	// Services that are slow to answer hold up nothing else.
	var quiet sync.WaitGroup
	quiet.Add(1)
	go func() {
		defer quiet.Done()
		m.followQuiet(ctx, interval)
	}()
	defer quiet.Wait()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := m.Tick(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Change calendar tick failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// followQuiet keeps the quiet times up to date until ctx ends.
func (m *Module) followQuiet(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := m.SyncQuiet(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Quiet times could not be brought up to date", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick is one round of the ticker.
func (m *Module) Tick(ctx context.Context) error {
	if _, err := m.DB.Exec(ctx, `UPDATE change_events e SET state=j.state,finished_at=j.finished_at FROM jobs j
 WHERE e.job_id=j.id AND e.state IN ('','pending','running') AND j.state IN ('succeeded','failed','cancelled')`); err != nil {
		return err
	}
	now := m.now()
	active, err := m.Active(ctx, now)
	if err != nil {
		return err
	}
	on := map[string]bool{}
	changed := false
	for _, f := range active {
		on[f.ID] = true
		if !m.active[f.ID] {
			changed = true
			if m.Raise != nil {
				until := "until it is turned off"
				if u := f.until(now); u != nil {
					until = "until " + u.UTC().Format("2 Jan 2006 15:04 MST")
				}
				_ = m.Raise(ctx, alerts.Event{Key: "change-freeze:" + f.ID, Type: AlertType, Level: "info", ResourceKind: "freeze", ResourceID: f.ID, ResourceName: f.Title,
					Title: "Change freeze started: " + f.Title, Message: fmt.Sprintf("Change freeze %s is on %s (%s).", f.Title, until, modeText(f.Mode))})
			}
		}
	}
	for id := range m.active {
		if !on[id] {
			changed = true
			if m.Resolve != nil {
				_ = m.Resolve(ctx, "change-freeze:"+id, "The change freeze ended")
			}
		}
	}
	m.active = on
	if m.Resolve != nil {
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM change_overrides WHERE ends_at<=$1 AND ends_at>$1-interval '1 day' AND revoked_at IS NULL`, now)
		if err == nil {
			ids := []string{}
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					ids = append(ids, id)
				}
			}
			rows.Close()
			for _, id := range ids {
				_ = m.Resolve(ctx, "change-override:"+id, "The override ended")
			}
		}
	}
	if changed {
		return live.Publish(ctx, m.DB, "/changes/freezes")
	}
	return nil
}

func modeText(mode string) string {
	switch mode {
	case "approval":
		return "changes need an approval"
	case "warn":
		return "changes are allowed with a warning"
	}
	return "changes are blocked"
}
