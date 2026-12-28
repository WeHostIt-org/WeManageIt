package work

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Limits of the transition action queue.
const (
	// maxQueued is how many webhooks and Flows may wait per tenant; past
	// it, a transition's actions are skipped with a note.
	maxQueued = 1000
	// actionsPerMinute is how many actions a tenant runs a minute.
	actionsPerMinute = 60
	// maxFlowChain is how many Flows may lead to a change before its own
	// Flow action no longer starts.
	maxFlowChain = 3
	// moveBatch is how many issues move in one statement.
	moveBatch = 500
)

// maxMoves is how many issues one workflow change may move (a variable
// for tests).
var maxMoves = 10000

// transitionHash fingerprints a transition as it was defined, so an
// approved change happens only if the transition is still the same.
func transitionHash(t Transition) string {
	raw, _ := json.Marshal(t)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// principal is a person as a request of theirs would act in the context's
// tenant: active and not expired (an active elevation counts), a member of
// the tenant, with the instance role their tenant role maps to. False when
// they may not act there now.
func (m *Module) principal(ctx context.Context, userID string) (platform.User, bool) {
	var u platform.User
	if !uuidPattern.MatchString(userID) {
		return u, false
	}
	ok := false
	if m.ActiveUser != nil {
		u, ok = m.ActiveUser(ctx, userID)
	} else {
		ok = m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&u.ID, &u.Username, &u.Role) == nil
	}
	if !ok {
		return platform.User{}, false
	}
	t := tenant.Of(ctx)
	if t == tenant.Platform {
		// Platform staff: no tenant membership, or one in the platform.
		var staff bool
		err := m.DB.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM tenant_members WHERE user_id::text=$1)
 OR EXISTS(SELECT 1 FROM tenant_members WHERE user_id::text=$1 AND tenant_id=1 AND removed_at IS NULL)`, userID).Scan(&staff)
		return u, err == nil && staff
	}
	var role string
	if err := m.DB.QueryRow(ctx, `SELECT role FROM tenant_members WHERE tenant_id=$1 AND user_id::text=$2 AND removed_at IS NULL`, int64(t), userID).Scan(&role); err != nil {
		return platform.User{}, false
	}
	u.Role = tenancy.InstanceRole(role)
	return u, true
}

// chainOf is the Flows that led to a call: Flows' own chain, and the
// Flow whose run made the call.
func (m *Module) chainOf(ctx context.Context) []string {
	chain := []string{}
	if m.FlowChain != nil {
		chain = append(chain, m.FlowChain(ctx)...)
	}
	if id, ok := platform.FlowRun(ctx); ok && !slices.Contains(chain, id) {
		chain = append(chain, id)
	}
	if len(chain) > 20 {
		chain = chain[len(chain)-20:]
	}
	if ctx.Value(relatedKey{}) != nil {
		chain = append(chain, relatedMark)
	}
	return chain
}

// pendingRef is a waiting change found from its approval.
type pendingRef struct {
	id, issueID string
	groups      []string
}

// pendingFor finds the pending change of an approval (keyed by the
// change's ID), in its tenant.
func (m *Module) pendingFor(ctx context.Context, a approvals.Approval) (context.Context, pendingRef, error) {
	var t int64
	var p pendingRef
	if a.Kind != "" && a.Kind != ApprovalKind {
		return ctx, p, errNotFound
	}
	if err := m.DB.QueryRow(ctx, `SELECT tenant_id,id::text,issue_id::text,approver_groups FROM work_pending_transitions WHERE approval_id=$1 AND id::text=$2`,
		a.ID, a.RunID).Scan(&t, &p.id, &p.issueID, &p.groups); err != nil {
		return ctx, p, err
	}
	return tenant.With(ctx, tenant.ID(t)), p, nil
}

// sameTenant refuses an approval read from another tenant than its own.
func sameTenant(asked, own context.Context) bool {
	t, ok := tenant.From(asked)
	return !ok || t == tenant.Of(own)
}

// ApprovalHidden keeps a Work approval from everyone who may not browse
// its issue now, and from other tenants: the approval list never shows
// that the issue exists to them.
func (m *Module) ApprovalHidden(ctx context.Context, a approvals.Approval, u platform.User) bool {
	pctx, p, err := m.pendingFor(ctx, a)
	if err != nil || !sameTenant(ctx, pctx) {
		return true
	}
	pu, ok := m.principal(pctx, u.ID)
	if !ok {
		return true
	}
	_, _, _, err = m.issue(pctx, m.viewerOf(pctx, pu), p.issueID)
	return err != nil
}

// PermitApproval lets someone approve only when they act in the issue's
// tenant, may browse the issue's project, and are in the transition's
// approver groups if it names any.
func (m *Module) PermitApproval(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	pctx, p, err := m.pendingFor(ctx, a)
	if err != nil || !sameTenant(ctx, pctx) {
		return false, "This request is gone"
	}
	pu, ok := m.principal(pctx, u.ID)
	if !ok {
		return false, "You may not see this issue"
	}
	v := m.viewerOf(pctx, pu)
	if _, _, _, err := m.issue(pctx, v, p.issueID); err != nil {
		return false, "You may not see this issue"
	}
	if len(p.groups) > 0 && !slices.ContainsFunc(p.groups, func(g string) bool { return v.Groups[g] }) {
		return false, "Only members of the transition's approver groups may respond"
	}
	return true, ""
}

// endStates maps how an approval ended to how its change ends, with the
// note it leaves. Approved changes happen instead.
var endStates = map[string][2]string{
	"rejected":  {"rejected", "The approver turned it down"},
	"expired":   {"expired", "No one approved it in time"},
	"cancelled": {"cancelled", "The approval was withdrawn"},
}

func endOf(state string) (string, string) {
	if e, ok := endStates[state]; ok {
		return e[0], e[1]
	}
	return "cancelled", "The approval is gone"
}

// closePending ends a change that is in state from, with a fixed note in
// its history.
func (m *Module) closePending(ctx context.Context, id, from, state, message, by string) {
	_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var issueID string
		if err := tx.QueryRow(ctx, `UPDATE work_pending_transitions SET state=$4,message=$5,decided_by=$6,decided_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state=$3 RETURNING issue_id::text`,
			tenantOf(ctx), id, from, state, message, Cut(by, 200)).Scan(&issueID); err != nil {
			return err
		}
		return historyTx(ctx, tx, issueID, Viewer{Name: Cut(by, 200)}, "approval", "", state+": "+message)
	})
}

// ApprovalResolved makes an approved change happen, as the person who
// asked with their rights now, only if nothing it was bound to changed;
// a refused, expired or withdrawn one is closed.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	pctx, p, err := m.pendingFor(ctx, a)
	if err != nil {
		return
	}
	switch a.State {
	case "waiting":
		return
	case "approved":
		m.applyApproved(pctx, p.id, a.Responder)
	default:
		state, message := endOf(a.State)
		m.closePending(pctx, p.id, "waiting", state, message, a.Responder)
	}
}

// applyApproved claims a waiting change (one caller wins) and makes it.
func (m *Module) applyApproved(ctx context.Context, id, responder string) {
	var issueID, wf, trID, hash, from, to, by string
	var version int
	var revision int64
	var raw []byte
	var chain []string
	if err := m.DB.QueryRow(ctx, `UPDATE work_pending_transitions SET state='applying',claimed_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='waiting'
 RETURNING issue_id::text,workflow_id::text,workflow_version,transition,transition_hash,from_status::text,to_status::text,issue_revision,requested_by,input,chain`,
		tenantOf(ctx), id).Scan(&issueID, &wf, &version, &trID, &hash, &from, &to, &revision, &by, &raw, &chain); err != nil {
		return
	}
	failed := func(message string) { m.closePending(ctx, id, "applying", "failed", message, responder) }
	u, ok := m.principal(ctx, by)
	if !ok {
		failed("The person who asked may no longer act here")
		return
	}
	rc := platform.WithUser(ctx, u)
	if m.WithFlowChain != nil && len(chain) > 0 {
		rc = m.WithFlowChain(rc, chain)
	}
	r, _ := http.NewRequestWithContext(rc, "POST", "http://core/api/approvals", nil)
	v := m.viewerOf(rc, u)
	x, p, can, err := m.issue(rc, v, issueID)
	if err != nil || writable(x, p) != nil || !can["transition"] {
		failed("The person who asked may no longer change this issue's status")
		return
	}
	s, err := readState(rc, m.DB, x.id)
	if err != nil {
		failed("The issue could not be read")
		return
	}
	var published int
	_ = m.DB.QueryRow(rc, `SELECT published FROM work_workflows WHERE tenant_id=$1 AND id::text=$2`, tenantOf(rc), s.workflowID).Scan(&published)
	if s.workflowID != wf || published != version || x.statusID != from || int64(x.revision) != revision {
		failed("The issue or its workflow changed while it waited; ask again")
		return
	}
	def, err := projectDefinition(rc, m.DB, p.ID, wf)
	if err != nil {
		failed("The workflow could not be read")
		return
	}
	var tr *Transition
	for _, t := range usable(normalized(def), x.statusID, s, v, can, p.LeadID) {
		if t.ID == trID && t.To == to && transitionHash(t) == hash {
			tr = &t
			break
		}
	}
	if tr == nil {
		failed("The transition changed or is no longer available; ask again")
		return
	}
	var in TransitionInput
	_ = json.Unmarshal(raw, &in)
	in.Revision = int(revision)
	values, _, err := m.fieldValues(rc, r, p, x.typeID, can, in.Fields, false)
	if err != nil {
		failed("The values given with the request are no longer accepted; ask again")
		return
	}
	after, err := m.apply(rc, r, v, can, x, p, *tr, in, values, responder, chain)
	if err != nil {
		failed("A check of the transition refused it; ask again")
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE work_pending_transitions SET state='applied',decided_by=$3,decided_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='applying'`, tenantOf(ctx), id, Cut(responder, 200))
	m.runAfter(rc, x, p, after)
}

// settle closes a waiting change whose approval ended without an answer
// (expired, withdrawn or gone). apply also makes approved ones happen
// (the sweeper); reads leave those to it.
func (m *Module) settle(ctx context.Context, id, approvalID string, apply bool) {
	if m.ApprovalByID == nil {
		return
	}
	a, err := m.ApprovalByID(ctx, approvalID)
	state := a.State
	if err != nil {
		state = "gone"
	}
	switch state {
	case "waiting":
	case "approved":
		if apply {
			m.applyApproved(ctx, id, a.Responder)
		}
	default:
		end, message := endOf(state)
		m.closePending(ctx, id, "waiting", end, message, a.Responder)
	}
}

// settleIssue settles an issue's waiting change before it is read.
func (m *Module) settleIssue(ctx context.Context, issueID string) {
	var id, approvalID string
	if m.DB.QueryRow(ctx, `SELECT id::text,approval_id FROM work_pending_transitions WHERE tenant_id=$1 AND issue_id::text=$2 AND state='waiting'`,
		tenantOf(ctx), issueID).Scan(&id, &approvalID) == nil {
		m.settle(ctx, id, approvalID, false)
	}
}

// Start runs the sweeper while this Core leads: changes whose approval
// ended, and the transition action queue.
func (m *Module) Start(ctx context.Context) {
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			m.Sweep(ctx)
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-m.wake:
			}
		}
	}()
	// Subscriptions run apart, so a slow query never holds up approvals
	// and actions.
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			m.SweepSubscriptions(ctx)
			m.SweepDue(ctx)
			m.SweepDrafts(ctx)
			m.SweepSLA(ctx)
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

// Sweep settles waiting changes, fails changes and actions stuck after a
// restart, and runs queued actions.
func (m *Module) Sweep(ctx context.Context) {
	type row struct {
		t                   int64
		id, approval, state string
	}
	rows, err := m.DB.Query(ctx, `SELECT tenant_id,id::text,approval_id,state FROM work_pending_transitions
 WHERE state='waiting' OR (state='applying' AND claimed_at<now()-interval '10 minutes') ORDER BY created_at LIMIT 500`)
	if err != nil {
		slog.Warn("work: reading waiting changes failed", "error", err)
		return
	}
	var list []row
	for rows.Next() {
		var x row
		if rows.Scan(&x.t, &x.id, &x.approval, &x.state) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		c := tenant.With(ctx, tenant.ID(x.t))
		if x.state == "applying" {
			m.closePending(c, x.id, "applying", "failed", "It could not be finished; ask again", "WeManageIt")
			continue
		}
		m.settle(c, x.id, x.approval, true)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE work_actions SET state='failed',message='It stopped before it finished' WHERE state='running' AND done_at<now()-interval '10 minutes'`); err != nil {
		slog.Warn("work: failing stuck actions failed", "error", err)
	}
	m.sweepImports(ctx)
	m.RunActions(ctx)
}

// queueAction puts a webhook or Flow of a transition in the queue, in
// the transition's transaction; a full queue skips it with a note.
func queueAction(ctx context.Context, tx pgx.Tx, x issueRef, v Viewer, a Step, after *afterCommit) error {
	t := tenantOf(ctx)
	var queued int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_actions WHERE tenant_id=$1 AND state='queued'`, t).Scan(&queued); err != nil {
		return err
	}
	if queued >= maxQueued {
		return historyTx(ctx, tx, x.id, v, "automation", "", a.Type+" skipped: too many actions are waiting")
	}
	step, _ := json.Marshal(a)
	event, _ := json.Marshal(after.event)
	_, err := tx.Exec(ctx, `INSERT INTO work_actions(tenant_id,issue_id,actor_id,actor_name,kind,step,event,chain) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		t, x.id, v.UserID, v.Name, a.Type, step, event, after.chain)
	after.queued = true
	return err
}

// RunActions runs queued webhooks and Flows, oldest first, at most
// actionsPerMinute a minute per tenant. It answers how many ran.
func (m *Module) RunActions(ctx context.Context) int {
	type job struct {
		id, t                      int64
		issueID, actor, name, kind string
		step, event                []byte
		chain                      []string
	}
	rows, err := m.DB.Query(ctx, `SELECT id,tenant_id,issue_id::text,actor_id,actor_name,kind,step,event,chain FROM work_actions WHERE state='queued' AND (next_at IS NULL OR next_at<=now()) ORDER BY id LIMIT 200`)
	if err != nil {
		slog.Warn("work: reading queued actions failed", "error", err)
		return 0
	}
	var jobs []job
	for rows.Next() {
		var j job
		if rows.Scan(&j.id, &j.t, &j.issueID, &j.actor, &j.name, &j.kind, &j.step, &j.event, &j.chain) == nil {
			jobs = append(jobs, j)
		}
	}
	rows.Close()
	ran := 0
	for _, j := range jobs {
		if ctx.Err() != nil {
			break
		}
		c := tenant.With(ctx, tenant.ID(j.t))
		var recent int
		if m.DB.QueryRow(c, `SELECT count(*) FROM work_actions WHERE tenant_id=$1 AND done_at>now()-interval '1 minute'`, j.t).Scan(&recent) != nil || recent >= actionsPerMinute {
			continue
		}
		tag, err := m.DB.Exec(c, `UPDATE work_actions SET state='running',done_at=now() WHERE tenant_id=$1 AND id=$2 AND state='queued'`, j.t, j.id)
		if err != nil || tag.RowsAffected() == 0 {
			continue
		}
		if j.kind == "hook" {
			// Outbound webhooks retry with back-off before they fail.
			state, message := m.deliverOutbound(c, j.id, j.step, j.event)
			if state == "failed" {
				_, _ = m.DB.Exec(c, `UPDATE work_actions SET state=CASE WHEN attempts<$3 THEN 'queued' ELSE 'failed' END,attempts=attempts+1,
 next_at=now()+make_interval(mins=>(2<<LEAST(attempts,10))::int),message=$4,done_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id, hookRetries, message)
			} else {
				_, _ = m.DB.Exec(c, `UPDATE work_actions SET state=$3,message=$4,done_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id, state, message)
			}
			ran++
			continue
		}
		var step Step
		var event map[string]any
		_ = json.Unmarshal(j.step, &step)
		_ = json.Unmarshal(j.event, &event)
		var state, message string
		if j.kind == "update_related" {
			state, message = m.updateRelated(c, j.actor, j.issueID, step)
		} else {
			// Flows know Flows only: the mark of a related change is ours.
			chain := slices.DeleteFunc(j.chain, func(s string) bool { return s == relatedMark })
			state, message = m.runAction(c, j.actor, j.kind, step, event, chain)
		}
		_, _ = m.DB.Exec(c, `UPDATE work_actions SET state=$3,message=$4,done_at=now() WHERE tenant_id=$1 AND id=$2`, j.t, j.id, state, message)
		if state != "done" {
			_ = pgx.BeginFunc(c, m.DB, func(tx pgx.Tx) error {
				return historyTx(c, tx, j.issueID, Viewer{UserID: j.actor, Name: j.name}, "automation", "", message)
			})
		}
		ran++
	}
	return ran
}

// runAction runs one action as the person who used the transition, with
// no more rights than they have now. It answers done, failed or skipped,
// with a fixed note.
func (m *Module) runAction(ctx context.Context, actor, kind string, step Step, event map[string]any, chain []string) (string, string) {
	u, ok := m.principal(ctx, actor)
	if !ok {
		return "skipped", kind + " skipped: the person who used the transition may no longer act here"
	}
	ctx = platform.WithUser(platform.WithoutFlowRun(ctx), u)
	switch kind {
	case "webhook":
		if err := postWebhook(ctx, step.URL, event); err != nil {
			slog.Warn("work: transition webhook failed", "error", err)
			return "failed", "webhook failed: " + err.Error()
		}
		return "done", ""
	case "flow":
		if slices.Contains(chain, step.FlowID) {
			return "skipped", "flow skipped: this Flow led to the change, so it does not start again"
		}
		if len(chain) >= maxFlowChain {
			return "skipped", "flow skipped: too many Flows led to this change"
		}
		if m.WithFlowChain != nil {
			ctx = m.WithFlowChain(ctx, chain)
		}
		r, _ := http.NewRequestWithContext(ctx, "POST", "http://core/api/work", nil)
		return m.runFlow(ctx, r, step.FlowID, event)
	}
	return "skipped", "unknown action skipped"
}

// shownMissing is the fields a transition needs, without naming custom
// fields the person may not see: each reads as "unavailable".
func shownMissing(list []string, fields []Field, can Can) []string {
	out := []string{}
	for _, f := range list {
		if id, ok := strings.CutPrefix(f, "cf:"); ok {
			i := slices.IndexFunc(fields, func(x Field) bool { return x.ID == id })
			if i < 0 || !fields[i].visible(can) {
				f = "unavailable"
			}
		}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// missingText names missing fields for a message: custom fields by name
// when the person may see them, others as not available.
func missingText(list []string, fields []Field, can Can) string {
	names := []string{}
	for _, f := range shownMissing(list, fields, can) {
		switch {
		case f == "unavailable":
			f = "a field that is not available to you"
		case strings.HasPrefix(f, "cf:"):
			id := strings.TrimPrefix(f, "cf:")
			if i := slices.IndexFunc(fields, func(x Field) bool { return x.ID == id }); i >= 0 {
				f = fields[i].Name
			}
		}
		names = append(names, f)
	}
	return strings.Join(names, ", ")
}

// moveBatchTx moves issues to a status outside a transition (their
// workflow changed), with history and the status log, moveBatch at a time.
func moveBatchTx(ctx context.Context, tx pgx.Tx, t int64, v Viewer, ids []string, to string) error {
	var toName, toCategory string
	if err := tx.QueryRow(ctx, `SELECT name,category FROM work_statuses WHERE tenant_id=$1 AND id::text=$2`, t, to).Scan(&toName, &toCategory); err != nil {
		return err
	}
	for start := 0; start < len(ids); start += moveBatch {
		batch := ids[start:min(start+moveBatch, len(ids))]
		if _, err := tx.Exec(ctx, `WITH moved AS (
 SELECT i.id,i.project_id,i.status_id,COALESCE(f.name,'') from_name,COALESCE(f.category,'') from_category,i.sprint_id,COALESCE(i.story_points,0) points,COALESCE(i.original_estimate,0) minutes,CASE i.size WHEN 'xs' THEN 1 WHEN 's' THEN 2 WHEN 'm' THEN 3 WHEN 'l' THEN 5 WHEN 'xl' THEN 8 WHEN 'xxl' THEN 13 ELSE 0 END tshirt FROM work_issues i LEFT JOIN work_statuses f ON f.tenant_id=i.tenant_id AND f.id=i.status_id
 WHERE i.tenant_id=$1 AND i.id::text=ANY($2) FOR UPDATE OF i),
 changed AS (UPDATE work_issues SET status_id=$3::uuid,resolution=CASE WHEN $4='done' THEN CASE WHEN resolution='' THEN 'done' ELSE resolution END ELSE '' END,
 resolved_at=CASE WHEN $4='done' THEN COALESCE(resolved_at,now()) ELSE NULL END,revision=revision+1,updated_at=now()
 WHERE tenant_id=$1 AND id IN (SELECT id FROM moved) RETURNING id),
 logged AS (INSERT INTO work_status_log(tenant_id,issue_id,project_id,from_status,to_status) SELECT $1,m.id,m.project_id,m.status_id,$3::uuid FROM moved m),
 sprinted AS (INSERT INTO work_sprint_events(tenant_id,sprint_id,issue_id,kind,points,minutes,tshirt) SELECT $1,m.sprint_id,m.id,CASE WHEN $4='done' THEN 'done' ELSE 'reopened' END,m.points,m.minutes,m.tshirt
 FROM moved m JOIN work_sprints sp ON sp.tenant_id=$1 AND sp.id=m.sprint_id AND sp.state='active' WHERE (m.from_category='done')<>($4='done'))
INSERT INTO work_history(tenant_id,issue_id,field,from_value,to_value,actor_id,actor_name) SELECT $1,m.id,'status',m.from_name,$5,$6,$7 FROM moved m`,
			t, batch, to, toCategory, toName, v.UserID, v.Name); err != nil {
			return err
		}
	}
	return nil
}

// moveAwayTx moves a workflow's issues out of statuses it does not have:
// to the status mapped for theirs, or its first status. More than
// maxMoves issues are refused.
func moveAwayTx(ctx context.Context, tx pgx.Tx, t int64, v Viewer, where string, args []any, def Definition, statusMap map[string]string, limit bool) (int, error) {
	args = append([]any{t, def.Statuses}, args...)
	tail := ` ORDER BY id`
	if limit {
		tail += ` LIMIT ` + strconv.Itoa(maxMoves+1)
	}
	rows, err := tx.Query(ctx, `SELECT id::text,status_id::text FROM work_issues WHERE tenant_id=$1 AND NOT (status_id::text=ANY($2)) AND `+where+tail, args...)
	if err != nil {
		return 0, err
	}
	byTarget := map[string][]string{}
	n := 0
	for rows.Next() {
		var id, from string
		if err := rows.Scan(&id, &from); err != nil {
			rows.Close()
			return 0, err
		}
		to := def.Initial
		if s, ok := statusMap[from]; ok {
			to = s
		}
		byTarget[to] = append(byTarget[to], id)
		n++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if limit && n > maxMoves {
		return 0, refuse(409, "This would move more than "+strconv.Itoa(maxMoves)+" issues at once; keep more of their statuses in the workflow")
	}
	for to, ids := range byTarget {
		if err := moveBatchTx(ctx, tx, t, v, ids, to); err != nil {
			return 0, err
		}
	}
	return n, nil
}
