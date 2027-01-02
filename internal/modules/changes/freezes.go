package changes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// FreezeInput creates or changes a freeze window; Version is required to
// change one.
type FreezeInput struct {
	Freeze
}

// defaults are a new freeze's settings before the request fills them.
// freezeBody is a freeze as the form sends it: the read-only createdAt
// and updatedAt come back, empty for a new freeze, which are not times.
// They are taken and ignored.
type freezeBody struct {
	FreezeInput
	CreatedAt any `json:"createdAt"`
	UpdatedAt any `json:"updatedAt"`
}

// decodeFreeze reads a freeze over in's values.
func decodeFreeze(w http.ResponseWriter, r *http.Request, in *FreezeInput) bool {
	body := freezeBody{FreezeInput: *in}
	if !platform.Decode(w, r, &body) {
		return false
	}
	*in = body.FreezeInput
	return true
}

func defaults() FreezeInput {
	var in FreezeInput
	in.AppliesTo, in.Mode, in.Deferred, in.Enabled = "all", "block", "wait", true
	in.Approval = ApprovalPolicy{ExpiresHours: 24, PassMinutes: 60}
	in.Override = OverridePolicy{Allowed: true, MaxMinutes: 120}
	// Restores stay possible by default, so incidents can be recovered from.
	in.Classes = []string{Deploys, Updates, Remediation, Automation, Runbooks, Other}
	return in
}

func (f *Freeze) validate() error {
	f.Title = strings.TrimSpace(f.Title)
	if f.Title == "" || utf8.RuneCountInString(f.Title) > 150 {
		return errors.New("Give the freeze a title of up to 150 characters")
	}
	if utf8.RuneCountInString(f.Description) > 4000 {
		return errors.New("Keep the description under 4000 characters")
	}
	if err := f.Schedule.Validate(); err != nil {
		return err
	}
	f.normalize()
	if !slices.Contains([]string{"all", "automatic"}, f.AppliesTo) {
		return errors.New("Applies to is all or automatic")
	}
	if !slices.Contains([]string{"block", "approval", "warn"}, f.Mode) {
		return errors.New("Mode is block, approval or warn")
	}
	if !slices.Contains([]string{"wait", "skip"}, f.Deferred) {
		return errors.New("Automatic changes wait or skip")
	}
	for _, c := range f.Classes {
		if !validClass(c) {
			return errors.New("Unknown change class " + c)
		}
	}
	s := &f.Scope
	if !s.Everything && len(s.Servers)+len(s.Stacks)+len(s.Tags)+len(s.Environments) == 0 {
		return errors.New("Choose what the freeze covers: everything, or Servers, Stacks, tags or environments")
	}
	if len(s.Servers)+len(s.Stacks)+len(s.Tags)+len(s.Environments) > 500 {
		return errors.New("A freeze names at most 500 Servers, Stacks, tags and environments")
	}
	for _, id := range append(slices.Clone(s.Servers), s.Stacks...) {
		if !uuidPattern.MatchString(id) {
			return errors.New("Servers and Stacks are named by their IDs")
		}
	}
	for i, t := range s.Tags {
		s.Tags[i] = strings.TrimSpace(t)
	}
	for i, e := range s.Environments {
		s.Environments[i] = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(e, "env:")))
	}
	a := &f.Approval
	if a.ExpiresHours <= 0 {
		a.ExpiresHours = 24
	}
	if a.ExpiresHours > 30*24 {
		return errors.New("An approval waits at most 30 days")
	}
	if a.PassMinutes <= 0 {
		a.PassMinutes = 60
	}
	if a.PassMinutes > 24*60 {
		return errors.New("An approved change may be started within at most 24 hours")
	}
	for _, r := range a.Roles {
		if !slices.Contains([]string{"admin", "operator", "user", "helpdesk"}, r) {
			return errors.New("Approver roles are admin, operator, user or helpdesk")
		}
	}
	if a.Workspace != "" && !uuidPattern.MatchString(a.Workspace) {
		return errors.New("The approval workspace is named by its ID")
	}
	o := &f.Override
	if o.MaxMinutes <= 0 {
		o.MaxMinutes = 120
	}
	if o.MaxMinutes > 7*24*60 {
		return errors.New("An override lasts at most 7 days")
	}
	return nil
}

func (m *Module) listFreezes(w http.ResponseWriter, r *http.Request) {
	list, err := m.freezes(r.Context(), m.DB, r.URL.Query().Get("archived") == "true")
	if err != nil {
		platform.Error(w, 500, "Could not load freeze windows")
		return
	}
	platform.JSON(w, 200, list)
}

// activeFreezes lists the freezes on now, for banners: everyone sees which
// freezes are on, but only the Servers and Stacks they may read.
func (m *Module) activeFreezes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := m.Active(ctx, m.now())
	if err != nil {
		platform.Error(w, 500, "Could not load freeze windows")
		return
	}
	u := platform.CurrentUser(r)
	if u.Role != "admin" {
		for i := range list {
			list[i].Scope.Servers = m.readable(ctx, u, "server", list[i].Scope.Servers)
			list[i].Scope.Stacks = m.readable(ctx, u, "stack", list[i].Scope.Stacks)
			list[i].Approval = ApprovalPolicy{}
		}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) readable(ctx context.Context, u platform.User, kind string, ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if m.CanRead != nil && m.CanRead(ctx, u.ID, kind, id) {
			out = append(out, id)
		}
	}
	return out
}

func (m *Module) getFreeze(w http.ResponseWriter, r *http.Request) {
	f, err := scanFreeze(m.DB.QueryRow(r.Context(), `SELECT `+freezeColumns+` FROM change_freezes WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Freeze window not found")
		return
	}
	f.timing(m.now())
	platform.JSON(w, 200, f)
}

func (m *Module) createFreeze(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	in := defaults()
	if !decodeFreeze(w, r, &in) {
		return
	}
	f := in.Freeze
	if err := f.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	f.ID = platform.ID()
	ctx := r.Context()
	err := m.write(ctx, func(tx pgx.Tx) error {
		sched, scope, appr, over := marshal(f)
		if _, err := tx.Exec(ctx, `INSERT INTO change_freezes(id,title,description,schedule,scope,classes,applies_to,mode,deferred,approval,override,enabled,created_by,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$13)`, f.ID, f.Title, f.Description, sched, scope, f.Classes, f.AppliesTo, f.Mode, f.Deferred, appr, over, f.Enabled, actorName(u)); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "change.freeze.create", f.ID, "success", nil, summary(f))
	})
	if err != nil {
		platform.Error(w, 500, "Could not save the freeze window")
		return
	}
	m.respondFreeze(w, r, f.ID, 201)
}

func (m *Module) respondFreeze(w http.ResponseWriter, r *http.Request, id string, status int) {
	f, err := scanFreeze(m.DB.QueryRow(r.Context(), `SELECT `+freezeColumns+` FROM change_freezes WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 500, "Could not load the freeze window")
		return
	}
	f.timing(m.now())
	platform.JSON(w, status, f)
}

func marshal(f Freeze) (sched, scope, appr, over []byte) {
	sched, _ = json.Marshal(f.Schedule)
	scope, _ = json.Marshal(f.Scope)
	appr, _ = json.Marshal(f.Approval)
	over, _ = json.Marshal(f.Override)
	return
}

// summary is what the audit trail keeps of a freeze.
func summary(f Freeze) map[string]any {
	return map[string]any{"title": f.Title, "mode": f.Mode, "appliesTo": f.AppliesTo, "classes": f.Classes, "scope": f.Scope, "strategy": f.Schedule.Strategy, "enabled": f.Enabled}
}

// quietRefusal answers someone who changes a quiet time as if it were theirs.
const quietRefusal = "This freeze window is a quiet time a plugin asked for; change its quiet times instead, or override it"

func (m *Module) saveFreeze(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	before, err := scanFreeze(m.DB.QueryRow(ctx, `SELECT `+freezeColumns+` FROM change_freezes WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 404, "Freeze window not found")
		return
	}
	if before.Quiet != nil {
		platform.Error(w, 409, quietRefusal)
		return
	}
	in := FreezeInput{Freeze: before}
	in.Version = 0
	if !decodeFreeze(w, r, &in) {
		return
	}
	f := in.Freeze
	if f.Version == 0 {
		platform.Error(w, 400, "The current version is required")
		return
	}
	if err := f.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	conflict := false
	err = m.write(ctx, func(tx pgx.Tx) error {
		sched, scope, appr, over := marshal(f)
		tag, err := tx.Exec(ctx, `UPDATE change_freezes SET title=$3,description=$4,schedule=$5,scope=$6,classes=$7,applies_to=$8,mode=$9,deferred=$10,approval=$11,override=$12,enabled=$13,
 updated_by=$14,updated_at=now(),version=version+1 WHERE id=$1 AND version=$2 AND archived_at IS NULL`,
			before.ID, f.Version, f.Title, f.Description, sched, scope, f.Classes, f.AppliesTo, f.Mode, f.Deferred, appr, over, f.Enabled, actorName(u))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			conflict = true
			return errors.New("conflict")
		}
		action := "change.freeze.update"
		if before.Enabled && !f.Enabled {
			action = "change.freeze.disable"
		}
		return platform.AuditTx(ctx, tx, r, action, before.ID, "success", summary(before), summary(f))
	})
	if conflict {
		platform.Error(w, 409, "Someone else changed this freeze window, or it was archived; reload it")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the freeze window")
		return
	}
	m.respondFreeze(w, r, before.ID, 200)
}

func (m *Module) archiveFreeze(w http.ResponseWriter, r *http.Request) { m.archive(w, r, true) }
func (m *Module) restoreFreeze(w http.ResponseWriter, r *http.Request) { m.archive(w, r, false) }

// archive archives or restores a freeze: freezes are never deleted, so the
// ledger keeps naming them.
func (m *Module) archive(w http.ResponseWriter, r *http.Request, archive bool) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	id := r.PathValue("id")
	if f, err := scanFreeze(m.DB.QueryRow(ctx, `SELECT `+freezeColumns+` FROM change_freezes WHERE id::text=$1`, id)); err == nil && f.Quiet != nil {
		platform.Error(w, 409, quietRefusal)
		return
	}
	action, q := "change.freeze.restore", `UPDATE change_freezes SET archived_at=NULL,archived_by='',updated_by=$2,updated_at=now(),version=version+1 WHERE id::text=$1 AND archived_at IS NOT NULL`
	if archive {
		action, q = "change.freeze.archive", `UPDATE change_freezes SET archived_at=now(),archived_by=$2,updated_by=$2,updated_at=now(),version=version+1 WHERE id::text=$1 AND archived_at IS NULL`
	}
	missing := false
	err := m.write(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, q, id, actorName(u))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			missing = true
			return errors.New("missing")
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", nil, nil)
	})
	if missing {
		platform.Error(w, 409, "The freeze window is not there, or already "+map[bool]string{true: "archived", false: "restored"}[archive])
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the freeze window")
		return
	}
	m.respondFreeze(w, r, id, 200)
}

func (m *Module) write(ctx context.Context, f func(pgx.Tx) error) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CheckInput previews whether a change may happen now: an execution kind
// (or a class) and the Stack or Server it touches.
type CheckInput struct {
	Kind     string   `json:"kind"`
	Class    string   `json:"class"`
	Resource string   `json:"resource"`
	Label    string   `json:"label"`
	Servers  []string `json:"servers"`
	Stacks   []string `json:"stacks"`
}

func (m *Module) check(w http.ResponseWriter, r *http.Request) {
	var in CheckInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Kind == "" && in.Class == "" {
		platform.Error(w, 400, "Name the change's kind or class")
		return
	}
	class := in.Class
	if class == "" || !validClass(class) {
		class = Classify(in.Kind)
	}
	if in.Kind == "" {
		in.Kind = class
	}
	u := platform.CurrentUser(r)
	d, err := m.Check(r.Context(), Request{Kind: in.Kind, Class: class, Resource: in.Resource, Label: in.Label, Servers: uuids(in.Servers), Stacks: uuids(in.Stacks), Actor: u, Origin: platform.OriginManual})
	if err != nil {
		platform.Error(w, 500, "Could not check the change calendar")
		return
	}
	d.CanOverride = d.CanOverride && m.mayOverride(r)
	platform.JSON(w, 200, d)
}

// mayOverride reports whether the person making r holds the override right
// (administrators, unless duties are separated).
func (m *Module) mayOverride(r *http.Request) bool {
	if m.Permits == nil {
		return platform.CurrentUser(r).Role == "admin"
	}
	return m.Permits(r, "POST", "/api/changes/overrides")
}

// ActionInput says whether an Action makes changes.
type ActionInput struct {
	MakesChanges bool `json:"makesChanges"`
}

// setAction marks an Action as making changes or not; Actions that do not
// run during freezes. Administrators only: a read-only Action that does
// change something would slip through every freeze.
func (m *Module) setAction(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ActionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `UPDATE actions SET makes_changes=$2 WHERE id::text=$1`, id, in.MakesChanges)
	if err != nil {
		platform.Error(w, 500, "Could not save the Action")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Action not found")
		return
	}
	outcome := "changes"
	if !in.MakesChanges {
		outcome = "read-only"
	}
	platform.Audit(m.DB, r, "change.action", id, outcome)
	platform.JSON(w, 200, in)
}
