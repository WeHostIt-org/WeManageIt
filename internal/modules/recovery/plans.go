package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretscan"
)

// Item is what one person may do with something a plan refers to.
type Item struct {
	Name string
	// Level is 0 nothing, 1 see, 2 use (run an Action, use a Credential).
	Level int
	// Unpublished marks a Runbook with no published version.
	Unpublished bool
}

// CatalogEntry is something a step may refer to.
type CatalogEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind,omitempty"`
}

// Catalog is what one person may put in a step: only what they may use.
type Catalog struct {
	Services    []CatalogEntry `json:"services"`
	Servers     []CatalogEntry `json:"servers"`
	Policies    []CatalogEntry `json:"policies"`
	Actions     []CatalogEntry `json:"actions"`
	Procedures  []CatalogEntry `json:"procedures"`
	Flows       []CatalogEntry `json:"flows"`
	Runbooks    []CatalogEntry `json:"runbooks"`
	Credentials []CatalogEntry `json:"credentials"`
	StepTypes   []string       `json:"stepTypes"`
}

// RunbookSource is a Runbook's published steps, for importing.
type RunbookSource struct {
	Name  string
	Steps []RunbookStep
}

// RunbookStep is one Runbook step.
type RunbookStep struct {
	Kind, Title, Section, Body, Item string
	Arguments                        map[string]any
}

// PublishRequest opens the Approval to publish a plan.
type PublishRequest struct {
	PlanID, Key, Title, Description string
	Groups                          []string
	DisallowSelf                    bool
	StartedBy                       platform.User
}

// refLabels name each kind of reference in messages.
var refLabels = map[string]string{"service": "Service", "server": "Server", "action": "Action", "procedure": "Procedure", "flow": "Flow",
	"runbook": "Runbook", "backup-policy": "Backup policy", "credential": "Credential"}

// useLevel is the level a person needs to put a reference in a step.
func useLevel(kind string) int {
	switch kind {
	case "action", "procedure", "flow", "credential":
		return 2
	}
	return 1
}

// realUser is the request's person with their own role: a right that
// raised the request to an administrator's does not count.
func realUser(r *http.Request) platform.User {
	u := platform.CurrentUser(r)
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		u.Role = d.Role
	}
	return u
}

// refState is what one person may know about one reference.
type refState struct {
	Found       bool
	Level       int
	Name        string
	Unpublished bool
	Facts       *ServiceFacts
}

// resolver answers what one person may know about a plan's references,
// each looked up once per request.
type resolver struct {
	m        *Module
	ctx      context.Context
	u        platform.User
	see      Seer
	services map[string]ServiceFacts
	cache    map[string]refState
}

func (m *Module) resolverFor(ctx context.Context, u platform.User, see Seer, f Facts) *resolver {
	byKey := make(map[string]ServiceFacts, len(f.Services))
	for _, s := range f.Services {
		byKey[s.Key] = s
	}
	return &resolver{m: m, ctx: ctx, u: u, see: see, services: byKey, cache: map[string]refState{}}
}

func (rs *resolver) state(ref Ref) refState {
	if st, ok := rs.cache[ref.key()]; ok {
		return st
	}
	var st refState
	switch ref.Kind {
	case "service":
		if s, ok := rs.services[ref.ID]; ok {
			st.Found = true
			if rs.see.Service(s) {
				st.Level, st.Name, st.Facts = 2, s.Name, &s
			}
		}
	default:
		if rs.m.Items != nil {
			if it, ok := rs.m.Items(rs.ctx, rs.u, ref.Kind, ref.ID); ok {
				st = refState{Found: true, Level: it.Level, Unpublished: it.Unpublished}
				if it.Level >= 1 {
					st.Name = it.Name
				}
			}
		}
	}
	rs.cache[ref.key()] = st
	return st
}

// visible reports whether the person may see everything a definition
// refers to. A plan that refers to anything they may not see is not shown
// to them at all, so its titles cannot name what is hidden. What no longer
// exists hides nothing.
func (rs *resolver) visible(d Definition) bool {
	if rs.see.Admin {
		return true
	}
	for _, ref := range d.refs() {
		if st := rs.state(ref); st.Found && st.Level < 1 {
			return false
		}
	}
	return true
}

// mayUse checks the references of every step the person added or changed:
// each must exist and be theirs to use. An unchanged step keeps what it
// refers to, so moving a reference into another step, importing or copying
// a plan never gains a right. The error reads the same whether something
// is missing or hidden.
func (rs *resolver) mayUse(before, after Definition) error {
	old := map[string]Step{}
	for _, p := range before.steps() {
		old[p.Step.ID] = p.Step
	}
	for _, p := range after.steps() {
		if o, ok := old[p.Step.ID]; ok && reflect.DeepEqual(o, p.Step) {
			continue
		}
		for _, ref := range refsOf(p.Step) {
			if st := rs.state(ref); !st.Found || st.Level < useLevel(ref.Kind) {
				return planErr("Step %s: %s not found", p.Step.Title, refLabels[ref.Kind])
			}
		}
	}
	return nil
}

// RefView is what a page shows about one reference.
type RefView struct {
	Name    string `json:"name"`
	Missing bool   `json:"missing,omitempty"`
	Usable  bool   `json:"usable"`
}

func (rs *resolver) views(defs ...Definition) map[string]RefView {
	out := map[string]RefView{}
	for _, d := range defs {
		for _, ref := range d.refs() {
			st := rs.state(ref)
			out[ref.key()] = RefView{Name: st.Name, Missing: !st.Found, Usable: st.Found && st.Level >= useLevel(ref.Kind)}
		}
	}
	return out
}

// Pending is a publish waiting for its Approval.
type Pending struct {
	Definition Definition `json:"definition"`
	Note       string     `json:"note"`
	By         string     `json:"by"`
	ApprovalID string     `json:"approvalId"`
}

// Plan is one recovery plan.
type Plan struct {
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	Description      string             `json:"description"`
	Draft            Definition         `json:"draft"`
	PublishedVersion int                `json:"publishedVersion"`
	Pending          *Pending           `json:"pending"`
	Archived         bool               `json:"archived"`
	ArchivedAt       *time.Time         `json:"archivedAt"`
	ArchivedBy       string             `json:"archivedBy"`
	Version          int                `json:"version"`
	CreatedBy        string             `json:"createdBy"`
	CreatedAt        time.Time          `json:"createdAt"`
	UpdatedBy        string             `json:"updatedBy"`
	UpdatedAt        time.Time          `json:"updatedAt"`
	Refs             map[string]RefView `json:"refs"`
	Changed          bool               `json:"changed"`
	CanEdit          bool               `json:"canEdit"`
	// CanManage says the person may archive and restore it.
	CanManage   bool `json:"canManage"`
	pendingByID string
	published   *Definition
}

// PlanSummary is a plan in the list.
type PlanSummary struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description"`
	PublishedVersion int       `json:"publishedVersion"`
	Pending          bool      `json:"pending"`
	Changed          bool      `json:"changed"`
	Archived         bool      `json:"archived"`
	Stages           int       `json:"stages"`
	Steps            int       `json:"steps"`
	Version          int       `json:"version"`
	UpdatedBy        string    `json:"updatedBy"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

const planColumns = `p.id::text,p.name,p.description,p.draft,p.published_version,p.pending_definition,p.pending_note,p.pending_by,p.pending_by_id,
 COALESCE(p.pending_approval::text,''),p.archived_at,p.archived_by,p.version,p.created_by,p.created_at,p.updated_by,p.updated_at,
 (SELECT v.definition FROM recovery_plan_versions v WHERE v.tenant_id=p.tenant_id AND v.plan_id=p.id AND v.version=p.published_version)`

func scanPlan(row pgx.Row) (Plan, error) {
	var p Plan
	var draft, pending, published []byte
	var approval, note, by string
	err := row.Scan(&p.ID, &p.Name, &p.Description, &draft, &p.PublishedVersion, &pending, &note, &by, &p.pendingByID, &approval,
		&p.ArchivedAt, &p.ArchivedBy, &p.Version, &p.CreatedBy, &p.CreatedAt, &p.UpdatedBy, &p.UpdatedAt, &published)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(draft, &p.Draft); err != nil {
		return p, err
	}
	_ = normalize(&p.Draft)
	if approval != "" && pending != nil {
		p.Pending = &Pending{ApprovalID: approval, Note: note, By: by}
		if err := json.Unmarshal(pending, &p.Pending.Definition); err != nil {
			return p, err
		}
		_ = normalize(&p.Pending.Definition)
	}
	if published != nil {
		var d Definition
		if err := json.Unmarshal(published, &d); err == nil {
			_ = normalize(&d)
			p.published = &d
		}
	}
	p.Archived = p.ArchivedAt != nil
	p.Changed = p.published == nil || !reflect.DeepEqual(*p.published, p.Draft)
	return p, nil
}

// loadPlan reads a plan of the tenant; FOR UPDATE inside a transaction.
func loadPlan(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, t int64, id string, lock bool) (Plan, error) {
	sql := `SELECT ` + planColumns + ` FROM recovery_plans p WHERE p.tenant_id=$1 AND p.id::text=$2`
	if lock {
		sql += ` FOR UPDATE OF p`
	}
	return scanPlan(q.QueryRow(ctx, sql, t, id))
}

// planContext is what a plan request needs: the person, what they may
// see and the facts.
type planContext struct {
	t     int64
	u     platform.User
	see   Seer
	facts Facts
	fresh bool
	rs    *resolver
}

func (m *Module) planContext(r *http.Request) (planContext, error) {
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	f, ok, err := m.loadFacts(ctx, t)
	if err != nil {
		return planContext{}, err
	}
	fresh := ok
	if ok {
		if s, err := m.settings(ctx, m.DB, t); err == nil {
			fresh = m.now().Sub(f.CollectedAt) <= s.rules().StaleAfter
		}
	}
	u := realUser(r)
	see := m.seer(r)
	return planContext{t: t, u: u, see: see, facts: f, fresh: fresh, rs: m.resolverFor(ctx, u, see, f)}, nil
}

const planNotFound = "Plan not found"

// shown fills what a page needs to show a plan the person may see.
func (m *Module) shown(r *http.Request, pc planContext, p *Plan) {
	defs := []Definition{p.Draft}
	if p.Pending != nil {
		defs = append(defs, p.Pending.Definition)
	}
	p.Refs = pc.rs.views(defs...)
	p.CanManage = m.may(r, RightManage)
	p.CanEdit = !p.Archived && p.CanManage
}

// settle applies an Approval answered or expired while nobody was told
// (Resolved is called when one is answered; an expiry is found here).
func (m *Module) settle(ctx context.Context, t int64, p *Plan) {
	if p.Pending == nil || m.ApprovalState == nil {
		return
	}
	state, responder, err := m.ApprovalState(ctx, p.Pending.ApprovalID)
	if err != nil || state == "waiting" {
		return
	}
	m.Resolved(tenant.With(ctx, tenant.ID(t)), p.ID, p.Pending.ApprovalID, state, responder)
	if fresh, err := loadPlan(ctx, m.DB, t, p.ID, false); err == nil {
		*p = fresh
	}
}

func (m *Module) listPlans(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the plans")
		return
	}
	archived := r.URL.Query().Get("archived") == "true"
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+planColumns+` FROM recovery_plans p WHERE p.tenant_id=$1 AND (p.archived_at IS NOT NULL)=$2 ORDER BY lower(p.name),p.id LIMIT 1000`,
		pc.t, archived)
	if err != nil {
		platform.Error(w, 500, "Could not load the plans")
		return
	}
	plans := []Plan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load the plans")
			return
		}
		plans = append(plans, p)
	}
	rows.Close()
	out := []PlanSummary{}
	for _, p := range plans {
		if p.Pending != nil {
			m.settle(ctx, pc.t, &p)
		}
		if !pc.rs.visible(p.Draft) {
			continue
		}
		steps := 0
		for _, st := range p.Draft.Stages {
			steps += len(st.Steps)
		}
		out = append(out, PlanSummary{ID: p.ID, Name: p.Name, Description: p.Description, PublishedVersion: p.PublishedVersion, Pending: p.Pending != nil,
			Changed: p.Changed, Archived: p.Archived, Stages: len(p.Draft.Stages), Steps: steps, Version: p.Version, UpdatedBy: p.UpdatedBy, UpdatedAt: p.UpdatedAt})
	}
	platform.JSON(w, 200, map[string]any{"plans": out, "canManage": m.may(r, RightManage)})
}

// readPlan loads a plan the person may see, or answers not found.
func (m *Module) readPlan(w http.ResponseWriter, r *http.Request, pc planContext) (Plan, bool) {
	p, err := loadPlan(r.Context(), m.DB, pc.t, r.PathValue("id"), false)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, planNotFound)
		return p, false
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the plan")
		return p, false
	}
	m.settle(r.Context(), pc.t, &p)
	if !pc.rs.visible(p.Draft) || (p.Pending != nil && !pc.rs.visible(p.Pending.Definition)) {
		platform.Error(w, 404, planNotFound)
		return p, false
	}
	return p, true
}

func (m *Module) getPlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the plan")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	m.shown(r, pc, &p)
	platform.JSON(w, 200, p)
}

// PlanInput creates a plan: from a definition, or drafted from services.
type PlanInput struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Definition  *Definition `json:"definition"`
	Services    []string    `json:"services"`
}

func checkNames(name, description string) error {
	switch {
	case strings.TrimSpace(name) == "" || len(strings.TrimSpace(name)) > 120:
		return planErr("A plan needs a name of up to 120 characters")
	case len(description) > 2000:
		return planErr("The description is up to 2000 characters")
	case secretLike(description):
		return planErr("The description holds what looks like a secret")
	}
	return nil
}

func (m *Module) createPlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Creating plans needs the Recovery manage right")
		return
	}
	var in PlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not create the plan")
		return
	}
	var d Definition
	switch {
	case in.Definition != nil && len(in.Services) > 0:
		platform.Error(w, 400, "Send a definition or services, not both")
		return
	case in.Definition != nil:
		d = *in.Definition
	case len(in.Services) > 0:
		if len(in.Services) > maxSteps {
			platform.Error(w, 400, fmt.Sprintf("Pick up to %d services", maxSteps))
			return
		}
		list := []ServiceFacts{}
		seen := map[string]bool{}
		for _, key := range in.Services {
			st := pc.rs.state(Ref{"service", key})
			if !st.Found || st.Level < 1 {
				platform.Error(w, 404, "Service not found")
				return
			}
			if !seen[key] {
				seen[key] = true
				list = append(list, *st.Facts)
			}
		}
		d = FromServices(list, func(id string) bool {
			st := pc.rs.state(Ref{"backup-policy", id})
			return st.Found && st.Level >= useLevel("backup-policy")
		})
	default:
		d = Definition{Stages: []Stage{{ID: "stage-1", Name: "Stage 1"}}}
	}
	m.insertPlan(w, r, pc, in.Name, in.Description, d, "recovery.plan.create", nil)
}

// insertPlan stores a new plan after checking its shape and that the
// person may use everything it refers to.
func (m *Module) insertPlan(w http.ResponseWriter, r *http.Request, pc planContext, name, description string, d Definition, action string, extra map[string]any) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if err := checkNames(name, description); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := normalize(&d); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := pc.rs.mayUse(Definition{}, d); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(d)
	ctx := r.Context()
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not create the plan")
		return
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO recovery_plans(id,tenant_id,name,description,draft,created_by,updated_by,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$6,$7,$7)`,
		id, pc.t, name, description, raw, pc.u.Username, m.now()); err != nil {
		platform.Error(w, 500, "Could not create the plan")
		return
	}
	after := map[string]any{"id": id, "name": name, "stages": len(d.Stages), "steps": len(d.steps())}
	for k, v := range extra {
		after[k] = v
	}
	if err := platform.AuditTx(ctx, tx, r, action, "recovery-plan:"+id, "success", nil, after); err != nil {
		platform.Error(w, 500, "Could not create the plan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not create the plan")
		return
	}
	m.publish(ctx)
	p, err := loadPlan(ctx, m.DB, pc.t, id, false)
	if err != nil {
		platform.Error(w, 500, "Could not load the plan")
		return
	}
	m.shown(r, pc, &p)
	platform.JSON(w, 201, p)
}

// PlanUpdate changes a plan's draft. Version is the plan's version.
type PlanUpdate struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Definition  Definition `json:"definition"`
	Version     int        `json:"version"`
}

// lockPlan opens a transaction on a plan the person may see and change:
// not archived (unless allowArchived) and at the version they sent.
func (m *Module) lockPlan(w http.ResponseWriter, r *http.Request, pc planContext, version int, allowArchived bool) (pgx.Tx, Plan, bool) {
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the plan")
		return nil, Plan{}, false
	}
	p, err := loadPlan(ctx, tx, pc.t, r.PathValue("id"), true)
	fail := func(code int, msg string) (pgx.Tx, Plan, bool) {
		tx.Rollback(ctx)
		platform.Error(w, code, msg)
		return nil, Plan{}, false
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fail(404, planNotFound)
	case err != nil:
		return fail(500, "Could not change the plan")
	case !pc.rs.visible(p.Draft) || (p.Pending != nil && !pc.rs.visible(p.Pending.Definition)):
		return fail(404, planNotFound)
	case p.Version != version:
		return fail(409, "Someone else changed the plan; reload and try again")
	case p.Archived && !allowArchived:
		return fail(409, "Restore the plan before changing it")
	}
	return tx, p, true
}

func (m *Module) updatePlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Changing plans needs the Recovery manage right")
		return
	}
	var in PlanUpdate
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if err := checkNames(in.Name, in.Description); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := normalize(&in.Definition); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not change the plan")
		return
	}
	tx, p, ok := m.lockPlan(w, r, pc, in.Version, false)
	if !ok {
		return
	}
	ctx := r.Context()
	defer tx.Rollback(ctx)
	if err := pc.rs.mayUse(p.Draft, in.Definition); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(in.Definition)
	if _, err := tx.Exec(ctx, `UPDATE recovery_plans SET name=$3,description=$4,draft=$5,version=version+1,updated_by=$6,updated_at=$7 WHERE tenant_id=$1 AND id::text=$2`,
		pc.t, p.ID, in.Name, in.Description, raw, pc.u.Username, m.now()); err != nil {
		platform.Error(w, 500, "Could not change the plan")
		return
	}
	changes := Diff(p.Draft, in.Definition)
	if err := platform.AuditTx(ctx, tx, r, "recovery.plan.update", "recovery-plan:"+p.ID, "success",
		map[string]any{"name": p.Name, "version": p.Version}, map[string]any{"name": in.Name, "version": p.Version + 1, "changes": changes}); err != nil {
		platform.Error(w, 500, "Could not change the plan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not change the plan")
		return
	}
	m.publish(ctx)
	out, err := loadPlan(ctx, m.DB, pc.t, p.ID, false)
	if err != nil {
		platform.Error(w, 500, "Could not load the plan")
		return
	}
	m.shown(r, pc, &out)
	platform.JSON(w, 200, out)
}

// VersionInput names the plan version an action was decided on.
type VersionInput struct {
	Version int `json:"version"`
}

func (m *Module) archivePlan(w http.ResponseWriter, r *http.Request) { m.setArchived(w, r, true) }
func (m *Module) restorePlan(w http.ResponseWriter, r *http.Request) { m.setArchived(w, r, false) }

// setArchived archives or restores a plan. Archiving withdraws a publish
// waiting for approval. Nothing is ever deleted.
func (m *Module) setArchived(w http.ResponseWriter, r *http.Request, archive bool) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Archiving plans needs the Recovery manage right")
		return
	}
	var in VersionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not change the plan")
		return
	}
	tx, p, ok := m.lockPlan(w, r, pc, in.Version, true)
	if !ok {
		return
	}
	ctx := r.Context()
	defer tx.Rollback(ctx)
	if p.Archived == archive {
		platform.Error(w, 409, map[bool]string{true: "The plan is already archived", false: "The plan is not archived"}[archive])
		return
	}
	action := "recovery.plan.restore"
	sql := `UPDATE recovery_plans SET archived_at=NULL,archived_by='',version=version+1,updated_by=$3,updated_at=$4 WHERE tenant_id=$1 AND id::text=$2`
	if archive {
		action = "recovery.plan.archive"
		sql = `UPDATE recovery_plans SET archived_at=$4,archived_by=$3,pending_definition=NULL,pending_note='',pending_by='',pending_by_id='',pending_approval=NULL,
 version=version+1,updated_by=$3,updated_at=$4 WHERE tenant_id=$1 AND id::text=$2`
	}
	if _, err := tx.Exec(ctx, sql, pc.t, p.ID, pc.u.Username, m.now()); err != nil {
		platform.Error(w, 500, "Could not change the plan")
		return
	}
	if err := platform.AuditTx(ctx, tx, r, action, "recovery-plan:"+p.ID, "success", nil, map[string]any{"name": p.Name}); err != nil {
		platform.Error(w, 500, "Could not change the plan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not change the plan")
		return
	}
	if archive && p.Pending != nil && m.CancelApproval != nil {
		m.CancelApproval(ctx, p.ID)
	}
	m.publish(ctx)
	platform.JSON(w, 200, map[string]any{"archived": archive})
}

// VersionInfo is one published version.
type VersionInfo struct {
	Version     int       `json:"version"`
	ChangeNote  string    `json:"changeNote"`
	PublishedBy string    `json:"publishedBy"`
	ApprovedBy  string    `json:"approvedBy"`
	PublishedAt time.Time `json:"publishedAt"`
}

func (m *Module) listVersions(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the versions")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT version,change_note,published_by,approved_by,published_at FROM recovery_plan_versions
 WHERE tenant_id=$1 AND plan_id::text=$2 ORDER BY version DESC LIMIT 500`, pc.t, p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the versions")
		return
	}
	defer rows.Close()
	out := []VersionInfo{}
	for rows.Next() {
		var v VersionInfo
		if err := rows.Scan(&v.Version, &v.ChangeNote, &v.PublishedBy, &v.ApprovedBy, &v.PublishedAt); err != nil {
			platform.Error(w, 500, "Could not load the versions")
			return
		}
		out = append(out, v)
	}
	platform.JSON(w, 200, map[string]any{"versions": out})
}

// definitionOf reads one version of a plan: draft, pending or a published
// number. ok is false when there is no such version.
func (m *Module) definitionOf(ctx context.Context, t int64, p Plan, which string) (Definition, bool, error) {
	switch which {
	case "", "draft":
		return p.Draft, true, nil
	case "pending":
		if p.Pending == nil {
			return Definition{}, false, nil
		}
		return p.Pending.Definition, true, nil
	}
	n, err := strconv.Atoi(which)
	if err != nil || n < 1 {
		return Definition{}, false, nil
	}
	var raw []byte
	err = m.DB.QueryRow(ctx, `SELECT definition FROM recovery_plan_versions WHERE tenant_id=$1 AND plan_id::text=$2 AND version=$3`, t, p.ID, n).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Definition{}, false, nil
	}
	if err != nil {
		return Definition{}, false, err
	}
	var d Definition
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, false, err
	}
	_ = normalize(&d)
	return d, true, nil
}

// readVersion reads one version the person may see all of.
func (m *Module) readVersion(w http.ResponseWriter, r *http.Request, pc planContext, p Plan, which string) (Definition, bool) {
	d, ok, err := m.definitionOf(r.Context(), pc.t, p, which)
	if err != nil {
		platform.Error(w, 500, "Could not load the version")
		return d, false
	}
	if !ok || !pc.rs.visible(d) {
		platform.Error(w, 404, "Version not found")
		return d, false
	}
	return d, true
}

func (m *Module) getVersion(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the version")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	d, ok := m.readVersion(w, r, pc, p, r.PathValue("version"))
	if !ok {
		return
	}
	platform.JSON(w, 200, map[string]any{"definition": d, "refs": pc.rs.views(d)})
}

func (m *Module) diffPlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not compare the versions")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	q := r.URL.Query()
	var from Definition
	if f := q.Get("from"); f != "" && f != "0" {
		if from, ok = m.readVersion(w, r, pc, p, f); !ok {
			return
		}
	}
	to, ok := m.readVersion(w, r, pc, p, q.Get("to"))
	if !ok {
		return
	}
	platform.JSON(w, 200, map[string]any{"changes": Diff(from, to)})
}

func (m *Module) exportPlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not export the plan")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	d, ok := m.readVersion(w, r, pc, p, r.URL.Query().Get("version"))
	if !ok {
		return
	}
	raw, err := ExportYAML(p.Name, p.Description, d)
	if err != nil {
		platform.Error(w, 500, "Could not export the plan")
		return
	}
	platform.Audit(m.DB, r, "recovery.plan.export", "recovery-plan:"+p.ID, "success")
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="recovery-plan.yaml"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(200)
	_, _ = w.Write(raw)
}

// ImportInput is a plan as YAML; Name, when set, replaces the file's.
type ImportInput struct {
	YAML string `json:"yaml"`
	Name string `json:"name"`
}

func (m *Module) importPlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Importing plans needs the Recovery manage right")
		return
	}
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	f, err := ImportYAML([]byte(in.YAML))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if strings.TrimSpace(in.Name) != "" {
		f.Name = in.Name
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not import the plan")
		return
	}
	m.insertPlan(w, r, pc, f.Name, f.Description, Definition{Variables: f.Variables, Environments: f.Environments, Stages: f.Stages},
		"recovery.plan.import", map[string]any{"from": "yaml"})
}

// RunbookImport makes a plan from a Runbook's published steps.
type RunbookImport struct {
	Runbook string `json:"runbook"`
	Name    string `json:"name"`
}

func (m *Module) importRunbook(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Importing plans needs the Recovery manage right")
		return
	}
	var in RunbookImport
	if !platform.Decode(w, r, &in) {
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not import the runbook")
		return
	}
	if m.Runbook == nil || !uuidLike.MatchString(in.Runbook) {
		platform.Error(w, 404, "Runbook not found")
		return
	}
	src, ok, err := m.Runbook(r.Context(), pc.u, in.Runbook)
	if err != nil {
		platform.Error(w, 500, "Could not import the runbook")
		return
	}
	if !ok {
		platform.Error(w, 404, "Runbook not found")
		return
	}
	d, masked := fromRunbook(src, func(kind, id string) bool {
		st := pc.rs.state(Ref{kind, id})
		return st.Found && st.Level >= useLevel(kind)
	})
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = src.Name
	}
	m.insertPlan(w, r, pc, name, "", d, "recovery.plan.import", map[string]any{"from": "runbook", "runbook": in.Runbook, "masked": masked})
}

// fromRunbook turns a Runbook's steps into a plan: a stage per section,
// Action, Procedure and Flow steps kept where the person may run them,
// every other step a manual step with the Runbook's text. What looks like
// a secret is masked; masked counts how many.
func fromRunbook(src RunbookSource, usable func(kind, id string) bool) (Definition, int) {
	d := Definition{Variables: []Variable{}, Environments: []Environment{}, Stages: []Stage{}}
	masked := 0
	mask := func(s string) string {
		out, n := secretscan.MaskWith(s, func(m secretscan.Match, _ string) string { return "[masked " + secretscan.Label(m.Kind) + "]" })
		masked += n
		return out
	}
	n := 0
	for _, rs := range src.Steps {
		if len(d.Stages) == 0 || (rs.Section != "" && len(d.Stages) < maxStages) {
			name := strings.TrimSpace(rs.Section)
			if name == "" {
				name = "Steps"
			}
			if len(name) > 120 {
				name = name[:120]
			}
			d.Stages = append(d.Stages, Stage{ID: fmt.Sprintf("stage-%d", len(d.Stages)+1), Name: name, Steps: []Step{}})
		}
		if n >= maxSteps {
			break
		}
		n++
		title := strings.TrimSpace(mask(rs.Title))
		if title == "" {
			title = fmt.Sprintf("Step %d", n)
		}
		if len(title) > 200 {
			title = title[:200]
		}
		s := Step{ID: fmt.Sprintf("step-%d", n), Title: title}
		kind := map[string]string{"action": StepAction, "procedure": StepProcedure, "flow": StepFlow}[rs.Kind]
		if kind != "" && rs.Item != "" && uuidLike.MatchString(rs.Item) && usable(kind, rs.Item) {
			s.Type, s.Item = kind, rs.Item
			for k, v := range rs.Arguments {
				if len(s.Arguments) >= maxArguments || k == "" || len(k) > 100 {
					continue
				}
				text := mask(fmt.Sprint(v))
				if len(text) > 2000 {
					text = text[:2000]
				}
				if s.Arguments == nil {
					s.Arguments = map[string]string{}
				}
				s.Arguments[k] = text
			}
		} else {
			body := strings.TrimSpace(mask(rs.Body))
			if body == "" {
				body = title
			}
			if kind != "" {
				body += "\n\nThe runbook runs a " + kind + " here that you cannot run; pick it again or do this step by hand."
			}
			if len(body) > 10000 {
				body = body[:10000]
			}
			s.Type, s.Instructions = StepManual, body
		}
		last := &d.Stages[len(d.Stages)-1]
		last.Steps = append(last.Steps, s)
	}
	return d, masked
}

func (m *Module) suggestions(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the suggestions")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	platform.JSON(w, 200, map[string]any{"suggestions": Suggest(p.Draft, visibleServices(pc))})
}

// visibleServices are the services the person may see, by key.
func visibleServices(pc planContext) map[string]ServiceFacts {
	out := map[string]ServiceFacts{}
	for k, s := range pc.rs.services {
		if pc.see.Service(s) {
			out[k] = s
		}
	}
	return out
}

func (m *Module) catalog(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Changing plans needs the Recovery manage right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the catalog")
		return
	}
	c := Catalog{}
	if m.Catalog != nil {
		if c, err = m.Catalog(r.Context(), pc.u); err != nil {
			platform.Error(w, 500, "Could not load the catalog")
			return
		}
	}
	c.Services = []CatalogEntry{}
	for _, s := range pc.facts.Services {
		if pc.see.Service(s) {
			c.Services = append(c.Services, CatalogEntry{ID: s.Key, Name: s.Name, Kind: s.Kind})
		}
	}
	for _, l := range []*[]CatalogEntry{&c.Servers, &c.Policies, &c.Actions, &c.Procedures, &c.Flows, &c.Runbooks, &c.Credentials} {
		if *l == nil {
			*l = []CatalogEntry{}
		}
	}
	if c.StepTypes == nil {
		c.StepTypes = StepTypes
	}
	platform.JSON(w, 200, c)
}
