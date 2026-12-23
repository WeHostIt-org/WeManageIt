package rightsizing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Register adds the routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/right-sizing", m.overview)
	mux.HandleFunc("POST /api/right-sizing/refresh", m.refresh)
	mux.HandleFunc("GET /api/right-sizing/settings", m.getSettings)
	mux.HandleFunc("PUT /api/right-sizing/settings", m.saveSettings)
	mux.HandleFunc("GET /api/right-sizing/requests", m.requests)
	mux.HandleFunc("POST /api/right-sizing/requests", m.request)
	mux.HandleFunc("POST /api/right-sizing/requests/review", m.review)
}

// Overview is every recommendation the person may see.
type Overview struct {
	WindowDays int `json:"windowDays"`
	// ComputedAt is when the recommendations were worked out, null before
	// the first time; Working is whether they are being worked out now.
	ComputedAt *time.Time `json:"computedAt"`
	Working    bool       `json:"working"`
	// Manage is whether the person may refresh and change the settings.
	Manage bool `json:"manage"`
	// Applies is whether this edition can change containers at all.
	Applies bool `json:"applies"`
	// Approval is whether applying waits for an Approval.
	Approval   bool        `json:"approval"`
	Containers []Container `json:"containers"`
	Stacks     []Stack     `json:"stacks"`
	Servers    []Server    `json:"servers"`
	// Saving is what the Servers' recommendations are expected to save a
	// month together, counting one per Server.
	Saving *Money `json:"saving"`
}

func role(r *http.Request) string {
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		return d.Role
	}
	return platform.CurrentUser(r).Role
}

// reach answers which Servers the person may read, asking once for each.
func (m *Module) reach(r *http.Request) func(id string) bool {
	if role(r) == "admin" {
		return func(string) bool { return true }
	}
	user, known := platform.CurrentUser(r).ID, map[string]bool{}
	return func(id string) bool {
		ok, done := known[id]
		if !done {
			ok = m.CanRead != nil && m.CanRead(r.Context(), user, "server", id)
			known[id] = ok
		}
		return ok
	}
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	out, err := m.read(r)
	if err != nil {
		slog.WarnContext(r.Context(), "Right-sizing: reading the recommendations failed", "error", err)
		platform.Error(w, 500, "Could not read the recommendations")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) read(r *http.Request) (Overview, error) {
	ctx := r.Context()
	set, err := m.settings(ctx)
	if err != nil {
		return Overview{}, err
	}
	admin := role(r) == "admin"
	m.mu.Lock()
	working := m.working
	m.mu.Unlock()
	out := Overview{WindowDays: set.WindowDays, Working: working, Manage: admin, Applies: m.API != nil, Approval: set.Approval.Required, Containers: []Container{}, Servers: []Server{}}
	stacks, open := map[string]string{}, map[string]string{}
	pairs := func(into map[string]string, sql string) error {
		rows, err := m.DB.Query(ctx, sql)
		if err != nil {
			return err
		}
		var k, v string
		_, err = pgx.ForEachRow(rows, []any{&k, &v}, func() error { into[k] = v; return nil })
		return err
	}
	if err := pairs(open, `SELECT server_id::text||'/'||container,id::text FROM rightsizing_requests WHERE state IN ('approval','applying')`); err != nil {
		return out, err
	}
	// An edition without Stacks has no table of them.
	var has bool
	if err := m.DB.QueryRow(ctx, `SELECT to_regclass('stacks') IS NOT NULL`).Scan(&has); err != nil {
		return out, err
	}
	if has {
		if err := pairs(stacks, `SELECT environment_id::text||'/'||name,id::text FROM stacks`); err != nil {
			return out, err
		}
	}
	mayRead := m.reach(r)
	rows, err := m.DB.Query(ctx, `SELECT server_id::text,kind,value,computed_at FROM rightsizing_items WHERE server_id IN (SELECT id FROM environments) ORDER BY server_id,kind,name`)
	if err != nil {
		return out, err
	}
	var id, kind string
	var raw []byte
	var at time.Time
	if _, err = pgx.ForEachRow(rows, []any{&id, &kind, &raw, &at}, func() error {
		if out.ComputedAt == nil {
			t := at
			out.ComputedAt = &t
		}
		if !mayRead(id) {
			return nil
		}
		if kind == "server" {
			var s Server
			if err := json.Unmarshal(raw, &s); err != nil {
				return err
			}
			if s.Combine != nil && !mayRead(s.Combine.ServerID) {
				s.Combine = nil
			}
			out.Servers = append(out.Servers, s)
			return nil
		}
		var c Container
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		c.StackID = stacks[id+"/"+c.Stack]
		c.Request = open[id+"/"+c.Name]
		c.CanApply = admin && m.API != nil && c.Stack == "" && c.actionable() && c.Request == ""
		out.Containers = append(out.Containers, c)
		return nil
	}); err != nil {
		return out, err
	}
	byName := func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
	slices.SortFunc(out.Servers, func(a, b Server) int { return byName(a.Server, b.Server) })
	slices.SortFunc(out.Containers, func(a, b Container) int {
		if d := byName(a.Server, b.Server); d != 0 {
			return d
		}
		return byName(a.Name, b.Name)
	})
	out.Stacks = stacksOf(out.Containers)
	m.price(r, &out)
	return out, nil
}

// price adds what Servers cost and what could be saved, for people who may
// see costs.
func (m *Module) price(r *http.Request, out *Overview) {
	ctx, user := r.Context(), platform.CurrentUser(r).ID
	if m.Costs == nil || (role(r) != "admin" && (m.HasRight == nil || (!m.HasRight(ctx, user, "costs.read") && !m.HasRight(ctx, user, "costs.manage")))) {
		return
	}
	costs, currency, err := m.Costs(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Right-sizing: reading costs failed", "error", err)
		return
	}
	money := func(v float64) *Money { return &Money{Amount: fmt.Sprintf("%.2f", v), Currency: currency} }
	total := 0.0
	for i := range out.Servers {
		s := &out.Servers[i]
		cost := costs[s.ServerID]
		if cost <= 0 {
			continue
		}
		s.Cost = money(cost)
		best := 0.0
		if share := s.savingShare(); share > 0 {
			best = cost * share
			s.Saving = money(best)
		}
		if s.Combine != nil {
			best = cost
			s.CombineSaving = money(cost)
		}
		total += best
	}
	if total > 0 {
		out.Saving = money(total)
	}
}

func (m *Module) refresh(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.Audit(m.DB, r, "rightsizing.refresh", "", "success")
	ctx := tenant.AsPlatform(context.WithoutCancel(r.Context()))
	m.work.Add(1)
	go func() {
		defer m.work.Done()
		if err := m.Compute(ctx); err != nil {
			slog.WarnContext(ctx, "Right-sizing: working out the recommendations failed", "error", err)
		}
	}()
	platform.JSON(w, 202, map[string]bool{"working": true})
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the right-sizing settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var s Settings
	if !platform.Decode(w, r, &s) {
		return
	}
	if err := s.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	old, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the right-sizing settings")
		return
	}
	// Turning approvals off, or letting people approve their own requests,
	// removes a check, so it needs a recent sign-in.
	if (old.Approval.Required && !s.Approval.Required || old.Approval.NoSelfApproval && !s.Approval.NoSelfApproval) && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	version := s.Version
	s.Version = version + 1
	raw, _ := json.Marshal(s)
	var tag pgconn.CommandTag
	if version == 0 {
		tag, err = m.DB.Exec(r.Context(), `INSERT INTO rightsizing_settings(value) VALUES($1) ON CONFLICT DO NOTHING`, raw)
	} else {
		tag, err = m.DB.Exec(r.Context(), `UPDATE rightsizing_settings SET value=$1,version=version+1 WHERE version=$2`, raw, version)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the right-sizing settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed the settings. Open them again.")
		return
	}
	platform.Audit(m.DB, r, "rightsizing.settings", "", "success")
	_ = live.Publish(r.Context(), m.DB, "/right-sizing")
	platform.JSON(w, 200, s)
}

// Request is a recommendation someone asked to apply.
type Request struct {
	ID        string `json:"id"`
	ServerID  string `json:"serverId"`
	Server    string `json:"server"`
	Container string `json:"container"`
	// The limits before (0 is none, null not known) and after.
	CPUBefore    *float64   `json:"cpuBefore"`
	MemoryBefore *float64   `json:"memoryBefore"`
	CPUAfter     float64    `json:"cpuAfter"`
	MemoryAfter  float64    `json:"memoryAfter"`
	Evidence     Evidence   `json:"evidence"`
	State        string     `json:"state"` // approval, applying, applied, rejected, failed
	ApprovalID   string     `json:"approvalId"`
	ExecutionID  string     `json:"executionId"`
	Message      string     `json:"message"`
	RequestedBy  string     `json:"requestedBy"`
	CreatedAt    time.Time  `json:"createdAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
	userID       string
	// engineID is the engine's ID of the container the request was made for.
	engineID string
}

// Report adds up what applied recommendations changed.
type Report struct {
	Applied int `json:"applied"`
	// Limits taken back, limits raised, and containers that got their first
	// limits. CPU is in cores, memory in bytes.
	CPUFreed    float64   `json:"cpuFreed"`
	MemoryFreed float64   `json:"memoryFreed"`
	CPUAdded    float64   `json:"cpuAdded"`
	MemoryAdded float64   `json:"memoryAdded"`
	FirstLimits int       `json:"firstLimits"`
	Requests    []Request `json:"requests"`
}

const requestColumns = `id::text,server_id::text,server,container,cpu_before,memory_before,cpu_after,memory_after,evidence,state,approval_id,execution_id,message,requested_name,created_at,finished_at,requested_by,engine_id`

func scanRequest(row pgx.CollectableRow) (q Request, err error) {
	var raw []byte
	err = row.Scan(&q.ID, &q.ServerID, &q.Server, &q.Container, &q.CPUBefore, &q.MemoryBefore, &q.CPUAfter, &q.MemoryAfter, &raw, &q.State,
		&q.ApprovalID, &q.ExecutionID, &q.Message, &q.RequestedBy, &q.CreatedAt, &q.FinishedAt, &q.userID, &q.engineID)
	if err == nil {
		err = json.Unmarshal(raw, &q.Evidence)
	}
	return q, err
}

func (m *Module) load(ctx context.Context, where string, args ...any) ([]Request, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+requestColumns+` FROM rightsizing_requests `+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRequest)
}

func reportOf(list []Request) Report {
	out := Report{Requests: list}
	for _, q := range list {
		if q.State != "applied" {
			continue
		}
		out.Applied++
		first := false
		add := func(before *float64, after float64, freed, added *float64) {
			switch {
			case before == nil:
			case *before == 0:
				first = true
			case after < *before:
				*freed += *before - after
			default:
				*added += after - *before
			}
		}
		add(q.CPUBefore, q.CPUAfter, &out.CPUFreed, &out.CPUAdded)
		add(q.MemoryBefore, q.MemoryAfter, &out.MemoryFreed, &out.MemoryAdded)
		if first {
			out.FirstLimits++
		}
	}
	out.CPUFreed, out.CPUAdded = math.Round(out.CPUFreed*100)/100, math.Round(out.CPUAdded*100)/100
	return out
}

func (m *Module) requests(w http.ResponseWriter, r *http.Request) {
	fail := func(err error) {
		slog.WarnContext(r.Context(), "Right-sizing: reading the changes failed", "error", err)
		platform.Error(w, 500, "Could not read the changes")
	}
	if err := m.settle(r.Context()); err != nil {
		fail(err)
		return
	}
	list, err := m.load(r.Context(), `ORDER BY created_at DESC LIMIT 1000`)
	if err != nil {
		fail(err)
		return
	}
	mayRead := m.reach(r)
	list = slices.DeleteFunc(list, func(q Request) bool { return !mayRead(q.ServerID) })
	if list == nil {
		list = []Request{}
	}
	platform.JSON(w, 200, reportOf(list))
}

// RequestInput names a recommendation as the person saw it.
type RequestInput struct {
	ServerID  string  `json:"serverId"`
	Container string  `json:"container"`
	CPU       float64 `json:"cpu"`
	Memory    float64 `json:"memory"`
}

// wanted reads the request in r and the recommendation it is for. It has
// answered when ok is false.
func (m *Module) wanted(w http.ResponseWriter, r *http.Request) (q Request, set Settings, ok bool) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RequestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if m.API == nil {
		platform.Error(w, 409, "This edition does not change containers. Set the limits where the container is managed.")
		return
	}
	if !uuidText.MatchString(in.ServerID) || (m.CanExecute != nil && !m.CanExecute(ctx, u.ID, "server", in.ServerID)) {
		platform.Error(w, 404, "There is no recommendation for this container")
		return
	}
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT value FROM rightsizing_items WHERE server_id=$1 AND kind='container' AND name=$2`, in.ServerID, in.Container).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "There is no recommendation for this container")
		return
	}
	var c Container
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	set, err2 := m.settings(ctx)
	if err = errors.Join(err, err2); err != nil {
		platform.Error(w, 500, "Could not read the recommendation")
		return
	}
	switch {
	case c.Stack != "":
		platform.Error(w, 409, "This container belongs to a Stack. Set the limits in its Compose file, or the next deployment undoes them.")
		return
	case !c.actionable():
		platform.Error(w, 409, "There is nothing to apply for this container")
		return
	case in.CPU != c.CPU.target() || in.Memory != c.Memory.target():
		platform.Error(w, 409, "The recommendation changed. Review it again.")
		return
	}
	q = Request{ID: platform.ID(), ServerID: c.ServerID, Server: c.Server, Container: c.Name, CPUBefore: c.CPU.Limit, MemoryBefore: c.Memory.Limit,
		CPUAfter: in.CPU, MemoryAfter: in.Memory, Evidence: c.Evidence, State: "applying", RequestedBy: u.Username, CreatedAt: m.now(), userID: u.ID}
	if set.Approval.Required {
		q.State = "approval"
	}
	return q, set, true
}

// current finds the request's container and fails when it is no longer what
// the recommendation was made for.
func (m *Module) current(ctx context.Context, u platform.User, q *Request) (err error) {
	if q.engineID, err = m.engineID(ctx, u, q); err != nil {
		return err
	}
	return m.unchanged(ctx, u, q)
}

// review answers with what asking for the same would do. It only reads.
func (m *Module) review(w http.ResponseWriter, r *http.Request) {
	q, set, ok := m.wanted(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	out := platform.Review{Action: "Replace Container", Approval: &platform.ReviewApproval{State: "none", Detail: "The settings ask for no Approval"}}
	out.Runs = "An execution is queued now and replaces the container"
	if set.Approval.Required {
		out.Action = "Request Change"
		out.Approval = &platform.ReviewApproval{State: "required", Detail: "Someone who may act on the Server approves it first"}
		if set.Approval.NoSelfApproval {
			out.Approval.Detail += ", and not the person who asks"
		}
		out.Runs = "An Approval opens now. Nothing changes until it is approved"
	}
	out.Fact("Server", q.Server)
	out.Fact("Container", q.Container)
	out.Fact("Evidence", fmt.Sprintf("%s to %s, %s confidence", q.Evidence.From.Format("2 January 2006"), q.Evidence.To.Format("2 January 2006"), q.Evidence.Confidence))
	if err := m.current(ctx, platform.CurrentUser(r), &q); err != nil {
		out.Check("Still as recommended for", platform.CheckUnmet, err.Error())
	} else {
		out.Check("Still as recommended for", platform.CheckMet, "The same limits as in the recommendation, and in no Stack")
	}
	var waiting bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM rightsizing_requests WHERE server_id=$1 AND container=$2 AND state IN ('approval','applying'))`, q.ServerID, q.Container).Scan(&waiting); err != nil {
		platform.Error(w, 500, "Could not read the requests")
		return
	}
	if waiting {
		out.Check("No other change waiting", platform.CheckUnmet, "A change of this container's limits is already waiting")
	} else {
		out.Check("No other change waiting", platform.CheckMet, "")
	}
	out.Change(platform.ReviewChange{Name: q.Container, Kind: "Container", Effect: "replace", Detail: "The current container is kept, stopped, as a backup", Where: q.Server})
	out.Change(platform.ReviewChange{Name: "CPU limit", Kind: "Limit", Effect: "change", Detail: "From " + limitText(q.CPUBefore, coresText) + " to " + coresText(q.CPUAfter), Where: q.Container})
	out.Change(platform.ReviewChange{Name: "Memory limit", Kind: "Limit", Effect: "change", Detail: "From " + limitText(q.MemoryBefore, sizeText) + " to " + sizeText(q.MemoryAfter), Where: q.Container})
	out.Uses("Permission", "Administrator", q.Server)
	out.Effect("The container stops while it is replaced, then the new one starts")
	out.Effect("Volumes are kept. If the replacement fails, the current container is restored")
	platform.SendReview(w, out)
}

func (m *Module) request(w http.ResponseWriter, r *http.Request) {
	q, set, ok := m.wanted(w, r)
	if !ok || m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	err := m.current(ctx, u, &q)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	evidence, _ := json.Marshal(q.Evidence)
	_, err = m.DB.Exec(ctx, `INSERT INTO rightsizing_requests(id,server_id,server,container,cpu_before,memory_before,cpu_after,memory_after,evidence,state,requested_by,requested_name,created_at,engine_id)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, q.ID, q.ServerID, q.Server, q.Container, q.CPUBefore, q.MemoryBefore, q.CPUAfter, q.MemoryAfter, evidence, q.State, u.ID, u.Username, q.CreatedAt, q.engineID)
	var clash *pgconn.PgError
	if errors.As(err, &clash) && clash.Code == "23505" {
		platform.Error(w, 409, "A change of this container's limits is already waiting")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the request")
		return
	}
	platform.Audit(m.DB, r, "rightsizing.request", q.Server+"/"+q.Container, "success")
	if set.Approval.Required {
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: q.ID, Key: "request", SourceID: q.ID, SourceName: "Right-Sizing",
			Title:        fmt.Sprintf("New limits for %s on %s", q.Container, q.Server),
			Description:  q.describe(),
			DisallowSelf: set.Approval.NoSelfApproval, Groups: set.Approval.Groups, Roles: []string{"admin"},
			Timeout: time.Duration(set.Approval.ExpiresHours) * time.Hour, StartedBy: u, StepUp: true})
		if err != nil {
			m.finish(ctx, q.ID, "failed", "The Approval could not be opened: "+err.Error())
			platform.Error(w, 400, err.Error())
			return
		}
		q.ApprovalID = a.ID
		if _, err = m.DB.Exec(ctx, `UPDATE rightsizing_requests SET approval_id=$2 WHERE id=$1`, q.ID, a.ID); err != nil {
			slog.WarnContext(ctx, "Right-sizing: saving the approval's ID failed", "error", err)
		}
	} else if err := m.apply(ctx, &q, u); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	_ = live.Publish(ctx, m.DB, "/right-sizing")
	platform.JSON(w, 201, q)
}

func limitText(v *float64, show func(float64) string) string {
	switch {
	case v == nil:
		return "an unknown limit"
	case *v == 0:
		return "no limit"
	}
	return show(*v)
}

func coresText(v float64) string { return trimNumber(v) + " CPUs" }
func sizeText(v float64) string  { return fmt.Sprintf("%.0f MiB", v/mib) }

func (q Request) describe() string {
	return fmt.Sprintf("%s asks to change the CPU limit from %s to %s and the memory limit from %s to %s, from readings of %s to %s (%s confidence). The container is replaced, so it stops for a moment.",
		q.RequestedBy, limitText(q.CPUBefore, coresText), coresText(q.CPUAfter), limitText(q.MemoryBefore, sizeText), sizeText(q.MemoryAfter),
		q.Evidence.From.Format("2 January 2006"), q.Evidence.To.Format("2 January 2006"), q.Evidence.Confidence)
}

func (m *Module) finish(ctx context.Context, id, state, message string) {
	if _, err := m.DB.Exec(ctx, `UPDATE rightsizing_requests SET state=$2,message=$3,finished_at=$4 WHERE id::text=$1 AND finished_at IS NULL`, id, state, message, m.now()); err != nil {
		slog.WarnContext(ctx, "Right-sizing: saving a request's outcome failed", "error", err)
	}
	_ = live.Publish(ctx, m.DB, "/right-sizing")
}

// ApprovalPermit lets only people who may act on the Server answer.
func (m *Module) ApprovalPermit(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	list, err := m.load(ctx, `WHERE id::text=$1`, a.RunID)
	if err != nil || len(list) == 0 {
		return false, "The request is not found"
	}
	if m.CanExecute != nil && !m.CanExecute(ctx, u.ID, "server", list[0].ServerID) {
		return false, "Answering needs execute access to the Server"
	}
	return true, ""
}

// ApprovalResolved applies an approved request as the person who asked, or
// closes one that was not approved.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	to := "applying"
	if a.State != "approved" {
		to = "approval"
	}
	// Only the first answer finds the request waiting.
	tag, err := m.DB.Exec(ctx, `UPDATE rightsizing_requests SET state=$2 WHERE id::text=$1 AND state='approval'`, a.RunID, to)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	list, err := m.load(ctx, `WHERE id::text=$1`, a.RunID)
	if err != nil || len(list) == 0 {
		return
	}
	q := list[0]
	if a.State != "approved" {
		m.finish(ctx, q.ID, "rejected", a.Failure())
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, Action: "rightsizing.rejected", Resource: q.Server + "/" + q.Container, Outcome: "success",
			Details: map[string]any{"approval": a.ID, "state": a.State}})
		return
	}
	// Nothing of the person who answered goes along.
	ctx, stop := context.WithTimeout(tenant.AsPlatform(context.Background()), 2*time.Minute)
	defer stop()
	u, ok := platform.User{}, false
	if m.ActiveUser != nil {
		u, ok = m.ActiveUser(ctx, q.userID)
	}
	if !ok {
		m.finish(ctx, q.ID, "failed", "The person who asked can no longer sign in")
		return
	}
	_ = m.apply(ctx, &q, u)
}

func (q *Request) path() string { return "/api/environments/" + q.ServerID + "/containers" }

// engineID is the ID of the container that has the request's name now:
// metrics know a container by its name, the engine's routes by its ID.
func (m *Module) engineID(ctx context.Context, u platform.User, q *Request) (string, error) {
	var running []struct {
		ID    string `json:"Id"`
		Names []string
	}
	if err := m.call(ctx, u, "GET", q.path(), nil, &running); err != nil {
		return "", err
	}
	for _, c := range running {
		if slices.Contains(c.Names, "/"+q.Container) {
			return c.ID, nil
		}
	}
	return "", errors.New("The container is not on the Server any more")
}

// unchanged fails when the request's container is no longer what the
// recommendation was made for: in no Stack, with the limits it had.
func (m *Module) unchanged(ctx context.Context, u platform.User, q *Request) error {
	var now struct {
		CPU     float64 `json:"cpuLimit"`
		Memory  float64 `json:"memoryLimit"`
		Project string  `json:"project"`
	}
	if err := m.call(ctx, u, "GET", q.path()+"/"+url.PathEscape(q.engineID)+"/summary", nil, &now); err != nil {
		return err
	}
	// Metrics round, and an unknown limit cannot be compared.
	same := func(before *float64, now, by float64) bool { return before != nil && math.Abs(*before-now) <= by }
	switch {
	case now.Project != "":
		return errors.New("The container belongs to a Stack now. Set the limits in its Compose file.")
	case !same(q.CPUBefore, now.CPU, .011) || !same(q.MemoryBefore, now.Memory, mib):
		return errors.New("The container's limits are not the ones the recommendation was made for. Refresh the recommendations and review it again.")
	}
	return nil
}

// apply replaces the container with one that has the new limits, through
// Core's API as the person who asked: their permissions, the Change
// Calendar, Git locks and the audit trail all apply as in the app. An
// Approval may take days, so what the request rests on is checked again.
func (m *Module) apply(ctx context.Context, q *Request, u platform.User) error {
	fail := func(err error) error {
		q.State, q.Message = "failed", err.Error()
		m.finish(ctx, q.ID, q.State, q.Message)
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, Action: "rightsizing.apply", Resource: q.Server + "/" + q.Container, Outcome: "failure",
			Details: map[string]any{"request": q.ID}})
		return err
	}
	if u.Role != "admin" {
		return fail(errors.New("The person who asked is not an administrator any more"))
	}
	id, err := m.engineID(ctx, u, q)
	if err != nil {
		return fail(err)
	}
	if id != q.engineID {
		return fail(errors.New("Another container has this name now. Refresh the recommendations and review it again."))
	}
	path := q.path() + "/" + url.PathEscape(id)
	// The editor's form goes back as it came, with other options.
	var definition struct {
		Input    map[string]json.RawMessage `json:"input"`
		Revision string                     `json:"revision"`
	}
	if err := m.call(ctx, u, "GET", path+"/definition", nil, &definition); err != nil {
		return fail(err)
	}
	// After reading the definition, whose revision refuses later changes.
	if err := m.unchanged(ctx, u, q); err != nil {
		return fail(err)
	}
	var args []string
	if raw, ok := definition.Input["args"]; ok {
		if err := json.Unmarshal(raw, &args); err != nil {
			return fail(errors.New("The container's options could not be read"))
		}
	}
	body := map[string]any{"revision": definition.Revision, "confirm": true}
	for k, v := range definition.Input {
		body[k] = v
	}
	body["args"] = limitArgs(args, q.CPUAfter, q.MemoryAfter)
	var job struct {
		ID string `json:"id"`
	}
	if err := m.call(ctx, u, "POST", path+"/replace", body, &job); err != nil {
		return fail(err)
	}
	q.State, q.ExecutionID = "applying", job.ID
	if _, err := m.DB.Exec(ctx, `UPDATE rightsizing_requests SET execution_id=$2 WHERE id::text=$1`, q.ID, job.ID); err != nil {
		return err
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, Action: "rightsizing.apply", Resource: q.Server + "/" + q.Container, Outcome: "success",
		Details: map[string]any{"request": q.ID, "execution": job.ID, "cpus": q.CPUAfter, "memoryBytes": q.MemoryAfter}})
	_ = live.Publish(ctx, m.DB, "/right-sizing")
	return nil
}

// settle ends the requests whose execution ended.
func (m *Module) settle(ctx context.Context) error {
	list, err := m.load(ctx, `WHERE state='applying' AND execution_id<>''`)
	if err != nil {
		return err
	}
	for _, q := range list {
		var state string
		err := m.DB.QueryRow(ctx, `SELECT state FROM jobs WHERE id::text=$1`, q.ExecutionID).Scan(&state)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			m.finish(ctx, q.ID, "failed", "Its execution is gone")
		case err != nil:
			return err
		case state == "succeeded":
			m.finish(ctx, q.ID, "applied", "")
		case state == "failed" || state == "cancelled":
			m.finish(ctx, q.ID, "failed", "The execution "+strings.Replace(state, "cancelled", "was cancelled", 1)+". The container runs as before when it could be put back.")
		}
	}
	return nil
}

// answer keeps a response of Core's API.
type answer struct {
	head   http.Header
	status int
	body   bytes.Buffer
}

func (a *answer) Header() http.Header { return a.head }
func (a *answer) WriteHeader(code int) {
	if a.status == 0 {
		a.status = code
	}
}
func (a *answer) Write(b []byte) (int, error) {
	a.WriteHeader(200)
	return a.body.Write(b)
}

// call asks Core's API as a person; what Core refuses is an error with its
// own words.
func (m *Module) call(ctx context.Context, u platform.User, method, path string, in, out any) error {
	if m.API == nil {
		return errors.New("This edition does not change containers")
	}
	ctx = platform.WithAutomation(platform.WithUser(platform.WithoutFlowRun(tenant.With(tenant.AsPlatform(ctx), tenant.Platform)), u), "right-sizing")
	var body io.Reader = http.NoBody
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://core"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-WMI-Tenant", tenant.Platform.String())
	res := &answer{head: http.Header{}}
	m.API.ServeHTTP(res, req)
	if res.status > 299 || res.status == 0 {
		var e platform.ErrorBody
		_ = json.Unmarshal(res.body.Bytes(), &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("WeManageIt answered %d", res.status)
		}
		return errors.New(e.Error)
	}
	return json.Unmarshal(res.body.Bytes(), out)
}
