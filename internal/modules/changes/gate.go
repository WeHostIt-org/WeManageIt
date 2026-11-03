package changes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Request is a change asking whether it may happen now.
type Request struct {
	Kind, Resource, Label string
	// Class is the change class (Classify of Kind when empty).
	Class string
	// Servers and Stacks are what it touches; neither known means its
	// scope is unknown, which only freezes of everything match.
	Servers, Stacks []string
	Actor           platform.User
	// Origin is manual, schedule, automation, remediation or runbook.
	Origin       string
	RunbookRunID string
}

// Fingerprint identifies a change for an approved change request: the
// same kind on the same resource.
func (q Request) Fingerprint() string {
	h := sha256.Sum256([]byte(q.Kind + "\x00" + q.Resource))
	return hex.EncodeToString(h[:])
}

// Outcomes of a decision.
const (
	Allow    = "allow"
	Warn     = "warn"
	Block    = "block"
	Approval = "approval"
	Defer    = "defer"
)

// Decision is the change calendar's answer.
type Decision struct {
	// Outcome is allow, warn (allowed, with a warning), block, approval
	// (a person may ask for an approval) or defer (an automatic change
	// waits or is skipped).
	Outcome string      `json:"outcome"`
	Class   string      `json:"class"`
	Freezes []FreezeRef `json:"freezes"`
	// Until is when the strictest freeze ends (nil when it is manual).
	Until  *time.Time `json:"until,omitempty"`
	Reason string     `json:"reason"`
	// Deferred is wait or skip, for defer.
	Deferred string `json:"deferred,omitempty"`
	// CanOverride says whether the person asking may open an override;
	// RequireIncident whether it must name an incident.
	CanOverride     bool `json:"canOverride"`
	RequireIncident bool `json:"requireIncident,omitempty"`
	// Override and Request name the override or approved change request
	// that let it through.
	Override string `json:"override,omitempty"`
	Request  string `json:"request,omitempty"`
	// Change describes the change, for a change request.
	Change *RequestInput `json:"change,omitempty"`
	// matched are every freeze that covered it (for the ledger).
	matched  []string
	decision string
	request  string
}

// Allowed reports whether the change may go ahead.
func (d Decision) Allowed() bool { return d.Outcome == Allow || d.Outcome == Warn }

// FrozenError refuses a change during a freeze.
type FrozenError struct{ Decision Decision }

func (e *FrozenError) Error() string { return e.Decision.Reason }

// Frozen lets callers recognise a freeze without importing this package,
// and Deferral says whether an automatic change waits or is skipped.
func (e *FrozenError) Frozen() bool { return true }

func (e *FrozenError) Deferral() string { return e.Decision.Deferred }

func (e *FrozenError) FrozenUntil() *time.Time { return e.Decision.Until }

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// scopeOf is what a request touches, resolved against the database: the
// Servers of its Stacks and the tags of its Servers.
type scopeOf struct {
	servers, stacks, tags []string
	unknown               bool
}

func (m *Module) resolve(ctx context.Context, q queryer, req Request) (scopeOf, error) {
	s := scopeOf{servers: slices.Clone(req.Servers), stacks: slices.Clone(req.Stacks)}
	if len(s.servers) == 0 && len(s.stacks) == 0 {
		s.unknown = true
		return s, nil
	}
	if len(s.stacks) > 0 {
		rows, err := q.Query(ctx, `SELECT environment_id::text FROM stacks WHERE id::text=ANY($1)`, s.stacks)
		if err != nil {
			return s, err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return s, err
			}
			if !slices.Contains(s.servers, id) {
				s.servers = append(s.servers, id)
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return s, err
		}
	}
	if len(s.servers) > 0 {
		rows, err := q.Query(ctx, `SELECT DISTINCT lower(unnest(tags)) FROM environments WHERE id::text=ANY($1)`, s.servers)
		if err != nil {
			return s, err
		}
		for rows.Next() {
			var t string
			if err = rows.Scan(&t); err != nil {
				rows.Close()
				return s, err
			}
			s.tags = append(s.tags, t)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return s, err
		}
	}
	return s, nil
}

func overlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if strings.EqualFold(x, y) {
				return true
			}
		}
	}
	return false
}

// covers reports whether a scope covers what a change touches.
func (sc Scope) covers(s scopeOf) bool {
	if sc.Everything {
		return true
	}
	if s.unknown {
		return false
	}
	envs := make([]string, 0, len(sc.Environments))
	for _, e := range sc.Environments {
		envs = append(envs, "env:"+strings.ToLower(e))
	}
	return overlap(sc.Servers, s.servers) || overlap(sc.Stacks, s.stacks) || overlap(sc.Tags, s.tags) || overlap(envs, s.tags)
}

func classMatch(classes []string, class string) bool {
	return len(classes) == 0 || slices.Contains(classes, class)
}

var strictness = map[string]int{"warn": 1, "approval": 2, "block": 3}

// evaluate decides a request at now without writing anything.
func (m *Module) evaluate(ctx context.Context, q queryer, req Request, now time.Time) (Decision, error) {
	if req.Class == "" {
		req.Class = Classify(req.Kind)
	}
	if req.Origin == "" {
		req.Origin = platform.OriginManual
	}
	d := Decision{Outcome: Allow, Class: req.Class, Freezes: []FreezeRef{}, decision: "allowed"}
	if req.Class == None {
		return d, nil
	}
	all, err := m.freezes(ctx, q, false)
	if err != nil {
		return d, err
	}
	sc, err := m.resolve(ctx, q, req)
	if err != nil {
		return d, err
	}
	automatic := req.Origin != platform.OriginManual && req.Origin != platform.OriginRunbook
	var hits []Freeze
	for _, f := range all {
		if !f.Enabled || !f.Schedule.On(now) || !classMatch(f.Classes, req.Class) || (f.AppliesTo == "automatic" && !automatic) || !f.Scope.covers(sc) {
			continue
		}
		hits = append(hits, f)
		d.matched = append(d.matched, f.ID)
	}
	if len(hits) == 0 {
		return d, nil
	}
	// A live override lifts the freezes it names, for its scope and classes.
	rows, err := q.Query(ctx, `SELECT id::text,number,freeze_ids::text[],scope,classes FROM change_overrides WHERE revoked_at IS NULL AND starts_at<=$1 AND ends_at>$1 ORDER BY ends_at DESC`, now)
	if err != nil {
		return d, err
	}
	lifted := map[string]string{}
	for rows.Next() {
		var id string
		var number int64
		var ids, classes []string
		var raw []byte
		if err = rows.Scan(&id, &number, &ids, &raw, &classes); err != nil {
			rows.Close()
			return d, err
		}
		var scope Scope
		_ = json.Unmarshal(raw, &scope)
		if !scope.covers(sc) || !classMatch(classes, req.Class) {
			continue
		}
		for _, f := range ids {
			if _, ok := lifted[f]; !ok {
				lifted[f] = id
			}
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return d, err
	}
	var strictest *Freeze
	overrideAllowed, requireIncident := true, false
	for i := range hits {
		f := &hits[i]
		if o, ok := lifted[f.ID]; ok {
			d.Override = o
			continue
		}
		ref := FreezeRef{ID: f.ID, Title: f.Title, Mode: f.Mode, Until: f.until(now)}
		d.Freezes = append(d.Freezes, ref)
		if strictest == nil || strictness[f.Mode] > strictness[strictest.Mode] {
			strictest = f
		}
		if f.Mode != "warn" {
			overrideAllowed = overrideAllowed && f.Override.Allowed
			requireIncident = requireIncident || f.Override.RequireIncident
		}
	}
	if strictest == nil {
		d.decision = "overridden"
		return d, nil
	}
	d.Until = strictest.until(now)
	until := "until it is turned off"
	if d.Until != nil {
		until = "until " + d.Until.In(time.UTC).Format("2 Jan 2006 15:04 MST")
	}
	what := req.Label
	if what == "" {
		what = "this change"
	}
	switch strictest.Mode {
	case "warn":
		d.Outcome, d.decision = Warn, "warned"
		d.Reason = fmt.Sprintf("Change freeze %s is on %s; %s is allowed, but take care", strictest.Title, until, what)
		return d, nil
	case "approval":
		// An approved change request lets the same change through once.
		var request string
		err := q.QueryRow(ctx, `SELECT id::text FROM change_requests WHERE state='approved' AND pass_until>$1 AND fingerprint=$2 AND (requested_by::text=$3 OR origin<>'manual') ORDER BY pass_until LIMIT 1`,
			now, req.Fingerprint(), req.Actor.ID).Scan(&request)
		if err == nil {
			d.Outcome, d.decision, d.request, d.Request = Allow, "approved", request, request
			return d, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return d, err
		}
		d.Outcome, d.decision = Approval, "blocked"
		d.Reason = fmt.Sprintf("Change freeze %s is on %s: %s needs an approval", strictest.Title, until, what)
	default:
		d.Outcome, d.decision = Block, "blocked"
		d.Reason = fmt.Sprintf("Change freeze %s is on %s: %s is blocked", strictest.Title, until, what)
	}
	d.CanOverride, d.RequireIncident = overrideAllowed, requireIncident
	if automatic {
		d.Outcome, d.Deferred, d.decision = Defer, strictest.Deferred, "deferred"
		if d.Deferred == "skip" {
			d.decision = "skipped"
			d.Reason += "; skipped"
		} else {
			d.Reason += "; it waits until the freeze ends"
		}
	}
	d.Change = &RequestInput{Kind: req.Kind, Resource: req.Resource, Label: req.Label, Class: req.Class, Servers: sc.servers, Stacks: req.Stacks, Origin: req.Origin}
	if d.Change.Stacks == nil {
		d.Change.Stacks = []string{}
	}
	if d.Change.Servers == nil {
		d.Change.Servers = []string{}
	}
	return d, nil
}

// Check decides a request without recording it (previews in the UI).
func (m *Module) Check(ctx context.Context, req Request) (Decision, error) {
	return m.evaluate(ctx, m.DB, req, m.now())
}

// Decide decides a request inside tx. An allowed change returns a record
// function that writes it to the ledger once its execution is queued (job
// may be empty for a change without one). A refused change is written to
// the ledger on its own connection, since tx is rolled back, and returns
// a *FrozenError; the refusal is also attached to the request, so the
// response explains it (423, or 409 for an approval).
func (m *Module) Decide(ctx context.Context, tx queryer, req Request) (Decision, func(job string) error, error) {
	if req.Origin == "" {
		req.Origin = platform.ChangeOrigin(ctx)
	}
	now := m.now()
	d, err := m.evaluate(ctx, tx, req, now)
	if err != nil {
		return d, nil, err
	}
	if d.Class == None {
		return d, func(string) error { return nil }, nil
	}
	if d.Allowed() {
		return d, func(job string) error {
			if d.request != "" {
				tag, err := tx.Exec(ctx, `UPDATE change_requests SET state='used',job_id=$2 WHERE id::text=$1 AND state='approved'`, d.request, nullable(job))
				if err != nil {
					return err
				}
				if tag.RowsAffected() == 0 {
					return errors.New("The approved change request was already used")
				}
			}
			if err := m.ledger(ctx, tx, req, d, job, now); err != nil {
				return err
			}
			return live.Publish(ctx, tx, "/changes")
		}, nil
	}
	m.refused(ctx, req, d, now)
	status := 423
	code := "frozen"
	if d.Outcome == Approval {
		status, code = 409, "approval-required"
	}
	platform.RefuseChange(ctx, platform.ChangeRefusal{Status: status, Body: map[string]any{"error": d.Reason, "code": code, "decision": d}})
	return d, nil, &FrozenError{Decision: d}
}

// refused records a refused change: always for people, once per freeze
// occurrence for automatic changes that wait (they are retried every tick).
func (m *Module) refused(ctx context.Context, req Request, d Decision, now time.Time) {
	ctx = context.WithoutCancel(ctx)
	if d.Outcome == Defer {
		// One row per six hours while it waits.
		since := now.Add(-6 * time.Hour)
		var seen bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM change_events WHERE kind=$1 AND resource=$2 AND decision=$3 AND at>$4 AND freeze_ids=$5::uuid[])`,
			req.Kind, req.Resource, d.decision, since, freezeIDs(d)).Scan(&seen)
		if seen {
			return
		}
		if d.Deferred != "skip" && slices.ContainsFunc(d.Freezes, func(f FreezeRef) bool { return f.Mode == "approval" }) {
			// An automatic change held for approval opens a change request
			// an approver can release.
			_, _ = m.openRequest(ctx, req, d, "", platform.User{ID: req.Actor.ID, Username: req.Actor.Username, Role: req.Actor.Role})
		}
	}
	_ = m.ledger(ctx, m.DB, req, d, "", now)
	if _, err := m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,$2,$3,$4)`, actorName(req.Actor), "change."+d.decision, req.Kind+" "+req.Resource, d.Reason); err != nil {
		return
	}
	_ = live.Publish(ctx, m.DB, "/changes")
}

func freezeIDs(d Decision) []string {
	out := []string{}
	for _, f := range d.Freezes {
		out = append(out, f.ID)
	}
	return out
}

func actorName(u platform.User) string {
	if u.Username == "" {
		return "system"
	}
	return u.Username
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func uuids(in []string) []string {
	out := []string{}
	for _, s := range in {
		if uuidPattern.MatchString(s) {
			out = append(out, s)
		}
	}
	return out
}

// ledger writes one change to the ledger.
func (m *Module) ledger(ctx context.Context, q queryer, req Request, d Decision, job string, now time.Time) error {
	ids := d.matched
	if d.decision != "allowed" && d.decision != "overridden" && d.decision != "approved" {
		ids = freezeIDs(d)
	}
	if ids == nil {
		ids = []string{}
	}
	label := req.Label
	if label == "" {
		label = req.Kind
	}
	state := ""
	if job == "" && (d.decision == "allowed" || d.decision == "warned" || d.decision == "overridden" || d.decision == "approved") {
		state = "succeeded"
	}
	_, err := q.Exec(ctx, `INSERT INTO change_events(id,at,kind,class,label,resource,servers,stacks,actor_id,actor,origin,decision,freeze_ids,override_id,request_id,job_id,runbook_run_id,state)
 VALUES($1,$2,$3,$4,$5,$6,$7::uuid[],$8::uuid[],$9,$10,$11,$12,$13::uuid[],$14,$15,$16,$17,$18)`,
		platform.ID(), now, req.Kind, d.Class, label, req.Resource, uuids(req.Servers), uuids(req.Stacks), nullable(req.Actor.ID), actorName(req.Actor), req.Origin, d.decision,
		ids, nullable(d.Override), nullable(d.request), nullable(job), nullable(req.RunbookRunID), state)
	return err
}

// JobGate is jobs.Module.Gate: every execution queued outside a
// coordinator is checked. Action runs of Actions that do not make changes
// pass.
func (m *Module) JobGate(ctx context.Context, tx pgx.Tx, c jobs.Change) (func(string) error, error) {
	class := Classify(c.Kind)
	if class == None {
		return nil, nil
	}
	if c.Kind == "action.run" {
		if id, ok := strings.CutPrefix(c.Resource, "action:"); ok && uuidPattern.MatchString(id) {
			var changes bool
			if err := tx.QueryRow(ctx, `SELECT makes_changes FROM actions WHERE id::text=$1`, id).Scan(&changes); err == nil && !changes {
				return nil, nil
			}
		}
	}
	servers, stacks := targets(c.Resource, c.Payload)
	_, record, err := m.Decide(ctx, tx, Request{Kind: c.Kind, Resource: c.Resource, Label: c.Label, Class: class, Servers: servers, Stacks: stacks, Actor: c.Actor})
	return record, err
}
