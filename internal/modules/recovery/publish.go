package recovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Issue is one thing a dry run found.
type Issue struct {
	// Level is error (blocks publishing) or warning.
	Level   string `json:"level"`
	Stage   string `json:"stage,omitempty"`
	Step    string `json:"step,omitempty"`
	Message string `json:"message"`
}

// Validation is a dry run's result: what would stop the plan, checked
// without running anything.
type Validation struct {
	Environment string  `json:"environment"`
	Issues      []Issue `json:"issues"`
	Errors      int     `json:"errors"`
	Warnings    int     `json:"warnings"`
	Steps       int     `json:"steps"`
}

func (v *Validation) add(level, stage, step, format string, args ...any) {
	v.Issues = append(v.Issues, Issue{Level: level, Stage: stage, Step: step, Message: fmt.Sprintf(format, args...)})
	if level == "error" {
		v.Errors++
	} else {
		v.Warnings++
	}
}

// policyCopies says whether a backup policy has a copy and restore
// evidence for one service, from the facts. Without the service (none
// named, or not in the facts) nothing is known: a copy of the policy for
// another service says nothing about this one.
func policyCopies(services map[string]ServiceFacts, policy, service string) (known, copied, tested bool) {
	s, ok := services[service]
	if service == "" || !ok {
		return
	}
	for _, p := range s.Parts {
		for _, st := range p.Streams {
			if st.PermKind != "backup-policy" || st.PermID != policy {
				continue
			}
			known = true
			if len(st.Copies) > 0 {
				copied = true
			}
			if st.Evidence != "" || st.LastVerified != nil {
				tested = true
			}
		}
	}
	return
}

// dryRun checks a definition against what exists now: every reference is
// there and usable, backups have a copy, targets are known, variables have
// values in the environment, and the service map's order is kept. It runs
// nothing and costs one pass over the steps.
func dryRun(d Definition, env string, pc planContext) Validation {
	return check(d, env, pc, true)
}

// check is the dry run; suggest adds the service map's order, which does
// not depend on the environment and gives only warnings.
func check(d Definition, env string, pc planContext, suggest bool) Validation {
	v := Validation{Environment: env, Issues: []Issue{}}
	values, err := d.values(env)
	if err != nil {
		v.add("error", "", "", "Environment %s is not in the plan", env)
		return v
	}
	if !pc.fresh {
		v.add("warning", "", "", "Coverage facts are missing or old, so backups and targets could not be checked; evaluate on the Recovery page")
	}
	services := pc.rs.services
	for _, st := range d.Stages {
		if len(st.Steps) == 0 {
			v.add("warning", st.ID, "", "Stage %s has no steps", st.Name)
		}
		for _, s := range st.Steps {
			v.Steps++
			for _, ref := range refsOf(s) {
				state := pc.rs.state(ref)
				label := refLabels[ref.Kind]
				switch {
				case !state.Found:
					v.add("error", st.ID, s.ID, "%s no longer exists", label)
				case state.Level < useLevel(ref.Kind):
					v.add("warning", st.ID, s.ID, "You cannot use this %s; whoever runs the plan must be able to", strings.ToLower(label))
				case ref.Kind == "runbook" && state.Unpublished:
					v.add("error", st.ID, s.ID, "The runbook has no published version")
				}
			}
			if s.Service != "" {
				if f, ok := services[s.Service]; ok && f.State == Unknown && pc.fresh {
					v.add("warning", st.ID, s.ID, "Whether this service is backed up is unknown")
				}
			}
			if s.Target != "" && pc.fresh {
				if f, ok := services["server:"+s.Target]; ok && f.State == Unknown {
					v.add("warning", st.ID, s.ID, "The target Server's state is unknown: %s", f.Why)
				}
			}
			if s.Type == StepRestore && pc.fresh {
				known, copied, tested := policyCopies(services, s.Backup, s.Service)
				_, serviceKnown := services[s.Service]
				switch {
				case s.Service == "":
					v.add("warning", st.ID, s.ID, "The step names no service, so whether its backup has a copy is unknown")
				case !serviceKnown:
					v.add("warning", st.ID, s.ID, "The service is not in the coverage facts, so whether its backup has a copy is unknown")
				case !known:
					v.add("warning", st.ID, s.ID, "WeManageIt does not know this backup policy to protect the service")
				case !copied:
					v.add("error", st.ID, s.ID, "No copy of this backup exists yet")
				case !tested:
					v.add("warning", st.ID, s.ID, "This backup was never restore-tested")
				}
			}
			for _, name := range variablesUsed(s) {
				val, ok := values[strings.ToLower(name)]
				switch {
				case !ok:
					v.add("error", st.ID, s.ID, "Variable %s is not defined", name)
				case strings.TrimSpace(val) == "":
					where := "by default"
					if env != "" {
						where = "in " + env
					}
					v.add("error", st.ID, s.ID, "Variable %s has no value %s", name, where)
				}
			}
		}
	}
	if v.Steps == 0 {
		v.add("error", "", "", "The plan has no steps")
	}
	if suggest {
		for _, sg := range Suggest(d, visibleServices(pc)) {
			v.add("warning", "", sg.Step, "%s, but this step does not wait for it", sg.Reason)
		}
	}
	return v
}

// ValidateInput asks for a dry run of one version in one environment.
type ValidateInput struct {
	Environment string `json:"environment"`
	Version     string `json:"version"`
}

func (m *Module) validatePlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	var in ValidateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not check the plan")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	d, ok := m.readVersion(w, r, pc, p, in.Version)
	if !ok {
		return
	}
	platform.JSON(w, 200, dryRun(d, in.Environment, pc))
}

// errorsIn counts the errors of a dry run in every environment.
func errorsIn(d Definition, pc planContext) int {
	n := check(d, "", pc, false).Errors
	for _, e := range d.Environments {
		n += check(d, e.Name, pc, false).Errors
	}
	return n
}

// PublishInput publishes the draft the person saw (Version).
type PublishInput struct {
	Version    int    `json:"version"`
	ChangeNote string `json:"changeNote"`
}

// publishPlan publishes the draft as the next version, or asks for an
// Approval first when the settings say so. A draft the dry run finds
// errors in is not published.
func (m *Module) publishPlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Publishing plans needs the Recovery manage right")
		return
	}
	var in PublishInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.ChangeNote = strings.TrimSpace(in.ChangeNote)
	if len(in.ChangeNote) > 1000 || secretLike(in.ChangeNote) {
		platform.Error(w, 400, "The change note is up to 1000 characters and holds no secrets")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not publish the plan")
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx, m.DB, pc.t)
	if err != nil {
		platform.Error(w, 500, "Could not publish the plan")
		return
	}
	tx, p, ok := m.lockPlan(w, r, pc, in.Version, false)
	if !ok {
		return
	}
	defer tx.Rollback(ctx)
	switch {
	case p.Pending != nil:
		platform.Error(w, 409, "A publish of this plan is waiting for approval")
		return
	case !p.Changed:
		platform.Error(w, 400, fmt.Sprintf("Nothing changed since version %d", p.PublishedVersion))
		return
	}
	// Whoever publishes must be able to use everything the plan refers to,
	// not only what they changed.
	if err := pc.rs.mayUseAll(p.Draft); err != nil {
		platform.Error(w, 403, "Publishing needs the right to use everything the plan refers to. "+err.Error())
		return
	}
	if n := errorsIn(p.Draft, pc); n > 0 {
		platform.Error(w, 400, fmt.Sprintf("The dry run finds %d problems; fix them before publishing", n))
		return
	}
	raw, hash, err := encodeDefinition(p.Draft)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if s.PublishApproval {
		if m.OpenApproval == nil {
			platform.Error(w, 503, "Approvals are not available, and the settings ask for one to publish")
			return
		}
		next := p.PublishedVersion + 1
		approval, err := m.OpenApproval(ctx, PublishRequest{PlanID: p.ID, Key: fmt.Sprintf("publish-%d-%d-%s", next, p.Version, hash[:16]),
			Title: "Publish a Recovery plan",
			Description: fmt.Sprintf("Version %d of a Recovery plan waits for approval (definition %s). Open Recovery Plans to review the change: #Recovery%%20plans?plan=%s",
				next, hash[:16], p.ID),
			Groups: s.ApprovalGroups, DisallowSelf: !s.SelfApproval, StartedBy: pc.u})
		if err != nil {
			platform.Error(w, 400, "Could not ask for approval: "+err.Error())
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE recovery_plans SET pending_definition=$3,pending_note=$4,pending_by=$5,pending_by_id=$6,pending_approval=$7,pending_hash=$9,
 version=version+1,updated_by=$5,updated_at=$8 WHERE tenant_id=$1 AND id::text=$2`, pc.t, p.ID, raw, in.ChangeNote, pc.u.Username, pc.u.ID, approval, m.now(), hash); err != nil {
			m.cancelApproval(ctx, p.ID)
			platform.Error(w, 500, "Could not publish the plan")
			return
		}
		if err := refreshMeta(ctx, tx, pc.t, p.ID); err != nil {
			m.cancelApproval(ctx, p.ID)
			platform.Error(w, 500, "Could not publish the plan")
			return
		}
		if err := platform.AuditTx(ctx, tx, r, "recovery.plan.publish.request", "recovery-plan:"+p.ID, "success", nil,
			map[string]any{"name": p.Name, "version": next, "approval": approval}); err != nil {
			m.cancelApproval(ctx, p.ID)
			platform.Error(w, 500, "Could not publish the plan")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			m.cancelApproval(ctx, p.ID)
			platform.Error(w, 500, "Could not publish the plan")
			return
		}
		m.publish(ctx)
		platform.JSON(w, 202, map[string]any{"state": "pending", "approvalId": approval})
		return
	}
	next := p.PublishedVersion + 1
	hash, sig := m.sealVersion(p.ID, next, raw)
	if _, err := tx.Exec(ctx, `INSERT INTO recovery_plan_versions(tenant_id,plan_id,version,definition,change_note,published_by,published_at,definition_hash,signature)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, pc.t, p.ID, next, raw, in.ChangeNote, pc.u.Username, m.now(), hash, sig); err != nil {
		platform.Error(w, 500, "Could not publish the plan")
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE recovery_plans SET published_version=$3,version=version+1,updated_by=$4,updated_at=$5 WHERE tenant_id=$1 AND id::text=$2`,
		pc.t, p.ID, next, pc.u.Username, m.now()); err != nil {
		platform.Error(w, 500, "Could not publish the plan")
		return
	}
	if err := refreshMeta(ctx, tx, pc.t, p.ID); err != nil {
		platform.Error(w, 500, "Could not publish the plan")
		return
	}
	if err := platform.AuditTx(ctx, tx, r, "recovery.plan.publish", "recovery-plan:"+p.ID, "success", nil, map[string]any{"name": p.Name, "version": next}); err != nil {
		platform.Error(w, 500, "Could not publish the plan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not publish the plan")
		return
	}
	m.publish(ctx)
	platform.JSON(w, 200, map[string]any{"state": "published", "version": next})
}

func (m *Module) cancelApproval(ctx context.Context, planID string) {
	if m.CancelApproval != nil {
		m.CancelApproval(context.WithoutCancel(ctx), planID)
	}
}

// withdrawPlan withdraws a publish waiting for approval.
func (m *Module) withdrawPlan(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightManage) {
		platform.Error(w, 403, "Publishing plans needs the Recovery manage right")
		return
	}
	var in VersionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not withdraw the publish")
		return
	}
	tx, p, ok := m.lockPlan(w, r, pc, in.Version, false)
	if !ok {
		return
	}
	ctx := r.Context()
	defer tx.Rollback(ctx)
	if p.Pending == nil {
		platform.Error(w, 409, "Nothing is waiting for approval")
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE recovery_plans SET pending_definition=NULL,pending_note='',pending_by='',pending_by_id='',pending_approval=NULL,pending_hash='',version=version+1,
 updated_by=$3,updated_at=$4 WHERE tenant_id=$1 AND id::text=$2`, pc.t, p.ID, pc.u.Username, m.now()); err != nil {
		platform.Error(w, 500, "Could not withdraw the publish")
		return
	}
	if err := refreshMeta(ctx, tx, pc.t, p.ID); err != nil {
		platform.Error(w, 500, "Could not withdraw the publish")
		return
	}
	if err := platform.AuditTx(ctx, tx, r, "recovery.plan.publish.withdraw", "recovery-plan:"+p.ID, "success", nil, map[string]any{"name": p.Name}); err != nil {
		platform.Error(w, 500, "Could not withdraw the publish")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not withdraw the publish")
		return
	}
	m.cancelApproval(ctx, p.ID)
	m.publish(ctx)
	platform.JSON(w, 200, map[string]any{"state": "withdrawn"})
}

// PermitApproval decides whether a person may answer the Approval to
// publish a plan, after the Approvals checks (members, groups, the author
// when self-approval is off): an administrator or a holder of the
// Recovery approval right, who may see everything the plan refers to, and
// never its author when the settings forbid self-approval.
func (m *Module) PermitApproval(ctx context.Context, planID string, u platform.User) (bool, string) {
	t := int64(tenant.Of(ctx))
	p, err := loadPlan(ctx, m.DB, t, planID, false)
	if err != nil || p.Pending == nil {
		return false, "This plan no longer waits for approval"
	}
	s, err := m.settings(ctx, m.DB, t)
	if err != nil {
		return false, "Could not check the Recovery settings"
	}
	if !s.SelfApproval && u.ID != "" && (u.ID == p.pendingByID || u.ID == p.draftByID) {
		return false, "You asked to publish this plan or last changed it; someone else must approve it"
	}
	if d, ok := platform.DelegationFrom(ctx); ok {
		u.Role = d.Role
	}
	if u.Role != "admin" && (m.HasRight == nil || !m.HasRight(ctx, u.ID, RightApprove)) {
		return false, "Approving Recovery plans needs the Recovery approval right"
	}
	see := Seer{Admin: u.Role == "admin", Service: func(ServiceFacts) bool { return u.Role == "admin" }, Protector: func(string, string) bool { return u.Role == "admin" }}
	if m.Viewer != nil {
		see = m.Viewer(ctx, u)
	}
	f, collected, err := m.loadFacts(ctx, t)
	if err != nil {
		return false, "Could not check the plan"
	}
	rs := m.resolverFor(ctx, u, see, f)
	if !rs.visiblePlan(p) || !rs.visible(p.Pending.Definition) {
		return false, "This plan refers to things you cannot see"
	}
	// What the plan refers to must still be there, and the dry run must
	// still pass now, as the approver sees it.
	for _, ref := range p.Pending.Definition.refs() {
		if !rs.state(ref).Found {
			return false, "Something this plan refers to no longer exists"
		}
	}
	fresh := collected && m.now().Sub(f.CollectedAt) <= s.rules().StaleAfter
	pc := planContext{t: t, u: u, see: see, facts: f, fresh: fresh, rs: rs}
	if n := errorsIn(p.Pending.Definition, pc); n > 0 {
		return false, fmt.Sprintf("The dry run now finds %d problems in the waiting version", n)
	}
	return true, ""
}

// Resolved applies an answered Approval: approved publishes the definition
// that asked for it as the next version; anything else drops the request.
// An Approval that no longer matches the plan's request changes nothing.
func (m *Module) Resolved(ctx context.Context, planID, approvalID, state, responder string) {
	ctx = context.WithoutCancel(ctx)
	t := int64(tenant.Of(ctx))
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	p, err := loadPlan(ctx, tx, t, planID, true)
	if err != nil || p.Pending == nil || p.Pending.ApprovalID != approvalID {
		return
	}
	entry := platform.AuditEntry{Actor: responder, Resource: "recovery-plan:" + p.ID, Outcome: "success"}
	raw, _ := json.Marshal(p.Pending.Definition)
	// What is published is exactly what was asked for: a waiting
	// definition that no longer matches its hash is dropped, not published.
	if state == "approved" && hashOf(raw) != p.pendingHash {
		state = "changed"
	}
	if state == "approved" {
		next := p.PublishedVersion + 1
		hash, sig := m.sealVersion(p.ID, next, raw)
		if _, err := tx.Exec(ctx, `INSERT INTO recovery_plan_versions(tenant_id,plan_id,version,definition,change_note,published_by,approved_by,published_at,definition_hash,signature)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, t, p.ID, next, raw, p.Pending.Note, p.Pending.By, responder, m.now(), hash, sig); err != nil {
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE recovery_plans SET published_version=$3,pending_definition=NULL,pending_note='',pending_by='',pending_by_id='',pending_approval=NULL,pending_hash='',
 version=version+1,updated_at=$4 WHERE tenant_id=$1 AND id::text=$2`, t, p.ID, next, m.now()); err != nil {
			return
		}
		entry.Action, entry.Details = "recovery.plan.publish", map[string]any{"name": p.Name, "version": next, "approvedBy": responder}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE recovery_plans SET pending_definition=NULL,pending_note='',pending_by='',pending_by_id='',pending_approval=NULL,pending_hash='',
 version=version+1,updated_at=$3 WHERE tenant_id=$1 AND id::text=$2`, t, p.ID, m.now()); err != nil {
			return
		}
		entry.Action, entry.Details = "recovery.plan.publish.end", map[string]any{"name": p.Name, "state": state}
	}
	if err := refreshMeta(ctx, tx, t, p.ID); err != nil {
		return
	}
	if err := platform.WriteAudit(ctx, tx, entry); err != nil {
		return
	}
	if tx.Commit(ctx) == nil {
		m.publish(ctx)
	}
}

// approvalGroupsValid trims and checks the groups that approve publishing.
func approvalGroupsValid(groups []string) ([]string, error) {
	out := []string{}
	for _, g := range groups {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if len(g) > 100 {
			return nil, planErr("A group name is up to 100 characters")
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	if len(out) > 20 {
		return nil, planErr("Pick up to 20 groups")
	}
	return out, nil
}
