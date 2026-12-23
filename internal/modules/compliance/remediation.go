package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// PlanStep is one fix of a remediation plan.
type PlanStep struct {
	Asset    string   `json:"asset"`
	Name     string   `json:"name"`
	Findings []string `json:"findings"`
	Checks   []string `json:"checks"`
	// Kind is procedure, action, reconcile, adopt or manual; Target is the
	// Procedure or Action ID, or the reconcile action (stack:<id>, sync:<id>,
	// kube-git:<id>, fleet:<policy>) or baseline to adopt into.
	Kind   string         `json:"kind"`
	Target string         `json:"target"`
	Label  string         `json:"label"`
	Params map[string]any `json:"params,omitempty"`
	Inputs string         `json:"inputs"`
	// Result after a run.
	Status   string `json:"status,omitempty"`
	Output   string `json:"output,omitempty"`
	Verified bool   `json:"verified,omitempty"`
}

// Plan is a reviewed set of fixes.
type Plan struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Status    string          `json:"status"`
	Findings  []string        `json:"findings"`
	Steps     []PlanStep      `json:"steps"`
	Inputs    string          `json:"inputs"`
	DryRun    json.RawMessage `json:"dryRun,omitempty"`
	DryRunAt  *time.Time      `json:"dryRunAt,omitempty"`
	Approval  string          `json:"approvalId,omitempty"`
	Job       string          `json:"jobId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	CreatedBy string          `json:"createdBy"`
	CreatedAt time.Time       `json:"createdAt"`
	Stale     bool            `json:"stale"`
}

// PlanInput builds a plan from findings or a filter.
type PlanInput struct {
	Name     string   `json:"name"`
	Findings []string `json:"findings"`
	Severity string   `json:"severity"`
	Check    string   `json:"check"`
	Asset    string   `json:"asset"`
}

// PlanRun runs an approved plan now or in the next maintenance window.
type PlanRun struct {
	When string `json:"when"`
}

const planColumns = `id::text,name,status,findings::text[],steps,inputs,dry_run,dry_run_at,COALESCE(approval_id::text,''),COALESCE(job_id::text,''),result,created_by,created_at`

func scanPlan(row pgx.Row) (Plan, error) {
	var p Plan
	var steps []byte
	err := row.Scan(&p.ID, &p.Name, &p.Status, &p.Findings, &steps, &p.Inputs, &p.DryRun, &p.DryRunAt, &p.Approval, &p.Job, &p.Result, &p.CreatedBy, &p.CreatedAt)
	if err == nil {
		p.Steps = []PlanStep{}
		_ = json.Unmarshal(steps, &p.Steps)
	}
	return p, err
}

func (m *Module) loadPlan(ctx context.Context, id string) (Plan, error) {
	return scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM compliance_plans WHERE id::text=$1`, id))
}

// binding decides how a finding is fixed.
func (m *Module) binding(ctx context.Context, f Finding) (kind, target, label string) {
	if f.Source == "drift" {
		detector := strings.TrimPrefix(f.Check, "drift.")
		switch detector {
		case "stack":
			return "reconcile", f.Asset, "Redeploy the saved stack"
		case "git-stack":
			return "reconcile", f.Asset, "Deploy the Stack from Git"
		case "gitops":
			return "reconcile", f.Asset, "Apply the sync's plan"
		case "kube-git":
			return "reconcile", "kube-git:" + strings.TrimPrefix(f.Asset, "cluster:"), "Sync the cluster's Git deployments now"
		case "fleet":
			return "reconcile", "fleet:" + environmentOf(f.Asset), "Remediate the fleet deployment's drift"
		case "host":
			if b, ok := m.baselineFor(ctx, m.describe(ctx, f.Asset)); ok {
				return "adopt", "baseline:" + b.ID, "Accept the change into the baseline " + b.Name
			}
		}
		return "manual", "", "Fix by hand"
	}
	var fixRaw []byte
	_ = m.DB.QueryRow(ctx, `SELECT fix FROM compliance_checks WHERE id=$1`, f.Check).Scan(&fixRaw)
	var fix Fix
	_ = json.Unmarshal(fixRaw, &fix)
	switch {
	case fix.Action != "":
		return "action", fix.Action, "Run the Action"
	case fix.Procedure != "" && m.FindProcedure != nil:
		if id, name, ok := m.FindProcedure(ctx, fix.Procedure); ok {
			return "procedure", id, "Run the Procedure " + name
		}
		return "manual", "", "Install the starter Procedure " + fix.Procedure + " (Procedures → Compliance), or fix by hand: " + fix.Text
	}
	return "manual", "", firstNonEmpty(fix.Text, "Fix by hand")
}

// inputsDigest is what a step was built from: its findings' evidence and
// states, so a step is stale once a scan changed them.
func (m *Module) inputsDigest(ctx context.Context, findings []string) string {
	rows, err := m.DB.Query(ctx, `SELECT id::text,state,evidence::text FROM compliance_findings WHERE id::text=ANY($1) ORDER BY id`, findings)
	if err != nil {
		return ""
	}
	defer rows.Close()
	parts := []string{}
	for rows.Next() {
		var id, state, ev string
		if rows.Scan(&id, &state, &ev) == nil {
			parts = append(parts, id, state, ev)
		}
	}
	return digest(parts...)
}

// planError is why a plan cannot be built, with its response status.
type planError struct {
	status  int
	message string
}

func (e *planError) Error() string { return e.message }

// buildPlan works out a plan's name, findings and steps, saving nothing.
func (m *Module) buildPlan(ctx context.Context, in PlanInput, reach platform.Reach) (name string, ids []string, steps []PlanStep, err error) {
	findings := []Finding{}
	if len(in.Findings) > 0 {
		for _, id := range in.Findings {
			f, err := m.loadFinding(ctx, id)
			if err != nil || !visible(reach, f.Asset, f.Environment) {
				return "", nil, nil, &planError{404, "A finding was not found"}
			}
			if f.State == "open" {
				findings = append(findings, f)
			}
		}
	} else {
		page, err := m.queryFindings(ctx, findingFilter{State: "open", Severity: in.Severity, Check: in.Check, Asset: in.Asset, Limit: 500}, reach)
		if err != nil {
			return "", nil, nil, &planError{500, "Could not load findings"}
		}
		findings = page.Items
	}
	if len(findings) == 0 {
		return "", nil, nil, &planError{400, "No open findings to fix"}
	}
	// One step per asset and binding; findings sharing both are grouped.
	byStep := map[string]*PlanStep{}
	order := []string{}
	for _, f := range findings {
		kind, target, label := m.binding(ctx, f)
		key := f.Asset + "|" + kind + "|" + target
		if kind == "manual" {
			key += "|" + f.ID
		}
		st, ok := byStep[key]
		if !ok {
			st = &PlanStep{Asset: f.Asset, Name: m.describe(ctx, f.Asset).Name, Kind: kind, Target: target, Label: label, Findings: []string{}, Checks: []string{}}
			byStep[key] = st
			order = append(order, key)
		}
		st.Findings = append(st.Findings, f.ID)
		if !slices.Contains(st.Checks, f.Check) {
			st.Checks = append(st.Checks, f.Check)
		}
		ids = append(ids, f.ID)
	}
	steps = []PlanStep{}
	for _, k := range order {
		st := byStep[k]
		st.Inputs = m.inputsDigest(ctx, st.Findings)
		steps = append(steps, *st)
	}
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].Kind != "manual" && steps[j].Kind == "manual" })
	name = strings.TrimSpace(in.Name)
	if name == "" {
		name = fmt.Sprintf("Fix %d finding(s) on %d asset(s)", len(ids), len(order))
	}
	return truncate(name, 200), ids, steps, nil
}

func planFailed(w http.ResponseWriter, err error) {
	var pe *planError
	if errors.As(err, &pe) {
		platform.Error(w, pe.status, pe.message)
		return
	}
	platform.Error(w, 500, "Could not build the plan")
}
func (m *Module) createPlan(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in PlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	name, ids, steps, err := m.buildPlan(ctx, in, reachOf(r))
	if err != nil {
		planFailed(w, err)
		return
	}
	u := platform.CurrentUser(r)
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_plans(id,name,status,findings,steps,inputs,created_by) VALUES($1,$2,'draft',$3,$4,$5,$6)`,
		id, name, ids, jsonb(steps), m.inputsDigest(ctx, ids), u.Username); err != nil {
		platform.Error(w, 500, "Could not save the plan")
		return
	}
	platform.Audit(m.DB, r, "compliance.plan.create", id, "success")
	p, _ := m.loadPlan(ctx, id)
	platform.JSON(w, 201, p)
}

func (m *Module) planVisible(reach platform.Reach, p Plan) bool {
	for _, st := range p.Steps {
		if !visible(reach, st.Asset, "") {
			return false
		}
	}
	return true
}

func (m *Module) plans(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+planColumns+` FROM compliance_plans ORDER BY created_at DESC LIMIT 500`)
	if err != nil {
		platform.Error(w, 500, "Could not load plans")
		return
	}
	defer rows.Close()
	reach := reachOf(r)
	out := []Plan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err == nil && m.planVisible(reach, p) {
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) plan(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	p, err := m.loadPlan(ctx, r.PathValue("id"))
	if err != nil || !m.planVisible(reachOf(r), p) {
		platform.Error(w, 404, "Plan not found")
		return
	}
	p.Stale = m.inputsDigest(ctx, p.Findings) != p.Inputs
	platform.JSON(w, 200, p)
}

// DryRunResult is what a dry run found per step.
type DryRunResult struct {
	At    time.Time    `json:"at"`
	Steps []DryRunStep `json:"steps"`
}

// DryRunStep is one step's dry run.
type DryRunStep struct {
	Asset  string `json:"asset"`
	Kind   string `json:"kind"`
	Would  string `json:"would"`
	Ready  bool   `json:"ready"`
	Reason string `json:"reason,omitempty"`
}

func (m *Module) dryRun(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	ctx := r.Context()
	p, err := m.loadPlan(ctx, r.PathValue("id"))
	if err != nil || !m.planVisible(reachOf(r), p) {
		platform.Error(w, 404, "Plan not found")
		return
	}
	j, err := m.enqueue(ctx, platform.CurrentUser(r), "compliance.dryrun", "compliance-plan:"+p.ID, "Dry run of a compliance plan", struct{ PlanID string }{p.ID})
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	w.Header().Set("Location", "/api/jobs/"+j.ID)
	platform.JSON(w, 202, j)
}

func (m *Module) executeDryRun(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in struct{ PlanID string }
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	p, err := m.loadPlan(ctx, in.PlanID)
	if err != nil {
		return errors.New("Plan not found")
	}
	res := DryRunResult{At: m.now(), Steps: []DryRunStep{}}
	for _, st := range p.Steps {
		d := DryRunStep{Asset: st.Asset, Kind: st.Kind, Ready: true}
		if m.inputsDigest(ctx, st.Findings) != st.Inputs {
			d.Ready, d.Reason = false, "stale: a scan changed its findings since the plan was made"
		}
		switch st.Kind {
		case "procedure", "action":
			d.Would = fmt.Sprintf("run %s %s for %s (%d finding(s))", st.Kind, st.Target, st.Name, len(st.Findings))
			if st.Kind == "procedure" && m.Procedure != nil {
				if _, err := m.Procedure(ctx, st.Target); err != nil {
					d.Ready, d.Reason = false, "the Procedure cannot run: "+err.Error()
				}
			}
		case "reconcile":
			d.Would = st.Label + " (" + st.Target + "), through its usual checks and admission"
			if m.Reconcile == nil {
				d.Ready, d.Reason = false, "reconcile actions are unavailable"
			}
		case "adopt":
			d.Would = st.Label
		default:
			d.Ready, d.Would, d.Reason = false, "nothing (a person fixes it)", st.Label
		}
		fmt.Fprintf(out, "%s: %s\n", st.Name, d.Would)
		res.Steps = append(res.Steps, d)
	}
	_, err = m.DB.Exec(ctx, `UPDATE compliance_plans SET dry_run=$2,dry_run_at=now() WHERE id::text=$1`, p.ID, jsonb(res))
	return err
}

func (m *Module) requestPlanApproval(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	ctx := r.Context()
	p, err := m.loadPlan(ctx, r.PathValue("id"))
	if err != nil || !m.planVisible(reachOf(r), p) {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if p.Status != "draft" && p.Status != "rejected" {
		platform.Error(w, 409, "Only draft or rejected plans can be sent for approval")
		return
	}
	s, _ := m.Settings(ctx)
	u := platform.CurrentUser(r)
	if m.OpenApproval == nil {
		platform.Error(w, 409, "Approvals are unavailable")
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", p.Name)
	for _, st := range p.Steps {
		fmt.Fprintf(&b, "- %s: %s (%d finding(s))\n", st.Name, st.Label, len(st.Findings))
	}
	if p.DryRunAt == nil {
		b.WriteString("\nThis plan has no dry run.\n")
	}
	a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: firstNonEmpty(s.Admission.ApprovalWorkspace, workspaces.DefaultID), Kind: "compliance", RunID: p.ID, Key: "plan-" + platform.ID()[:8],
		SourceID: p.ID, SourceName: p.Name, Title: "Approve the compliance remediation plan " + truncate(p.Name, 120), Description: truncate(b.String(), 9000), RequireAuth: true,
		DisallowSelf: s.Remediation.DisallowSelf, Roles: s.Remediation.Roles, Timeout: 7 * 24 * time.Hour, StartedBy: u})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE compliance_plans SET status='pending',approval_id=$2 WHERE id=$1`, p.ID, a.ID)
	platform.Audit(m.DB, r, "compliance.plan.request", p.ID, "success")
	platform.JSON(w, 201, a)
}

func (m *Module) planResolved(ctx context.Context, id string, approved bool, actor string) {
	status := "rejected"
	if approved {
		status = "approved"
	}
	_, _ = m.DB.Exec(ctx, `UPDATE compliance_plans SET status=$2 WHERE id::text=$1 AND status='pending'`, id, status)
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, Action: "compliance.plan." + map[bool]string{true: "approve", false: "reject"}[approved], Resource: id, Outcome: "success"})
}

func (m *Module) runPlan(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in PlanRun
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.When == "" {
		in.When = "now"
	}
	if in.When != "now" && in.When != "window" {
		platform.Error(w, 400, "when is now or window")
		return
	}
	ctx := r.Context()
	p, err := m.loadPlan(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if p.Status != "approved" {
		platform.Error(w, 409, "Only approved plans run")
		return
	}
	u := platform.CurrentUser(r)
	j, err := m.Jobs.Enqueue(ctx, u, "compliance.remediate", "compliance-plan:"+p.ID, "Compliance remediation: "+truncate(p.Name, 80), struct {
		PlanID, When string
	}{p.ID, in.When})
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE compliance_plans SET status='running',job_id=$2 WHERE id=$1`, p.ID, j.ID)
	platform.Audit(m.DB, r, "compliance.plan.run", p.ID, "success")
	w.Header().Set("Location", "/api/jobs/"+j.ID)
	platform.JSON(w, 202, j)
}

// executeRemediation runs an approved plan's steps and verifies each by a
// targeted rescan.
func (m *Module) executeRemediation(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in struct{ PlanID, When string }
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	p, err := m.loadPlan(ctx, in.PlanID)
	if err != nil {
		return errors.New("Plan not found")
	}
	if p.Status != "running" && p.Status != "approved" {
		return fmt.Errorf("The plan is %s", p.Status)
	}
	jobID := jobs.Current(ctx)
	failed, done := 0, 0
	for i := range p.Steps {
		st := &p.Steps[i]
		if st.Kind == "manual" {
			st.Status = "manual"
			continue
		}
		if m.inputsDigest(ctx, st.Findings) != st.Inputs {
			st.Status, st.Output = "stale", "skipped: a scan changed its findings since the plan was made"
			fmt.Fprintf(out, "%s: %s\n", st.Name, st.Output)
			continue
		}
		if in.When == "window" && m.Window != nil {
			if open, err := m.Window(ctx, environmentOf(st.Asset)); err == nil && !open {
				st.Status, st.Output = "waiting", "outside its maintenance window"
				continue
			}
		}
		fmt.Fprintf(out, "%s: %s.\n", st.Name, st.Label)
		err := m.runStep(ctx, *st, out)
		if err != nil {
			st.Status, st.Output = "failed", err.Error()
			failed++
			continue
		}
		st.Status = "done"
		done++
		// Verify by rescanning only the affected checks (or detectors).
		st.Verified = m.verifyStep(ctx, *st, jobID, out)
		for _, fid := range st.Findings {
			_ = event(ctx, m.DB, fid, "remediated", "plan "+p.ID, map[string]any{"plan": p.ID, "verified": st.Verified})
		}
		if !st.Verified {
			st.Output = "Still failing after the fix"
			failed++
		}
	}
	status := "done"
	if failed > 0 {
		status = "failed"
	}
	if slices.ContainsFunc(p.Steps, func(s PlanStep) bool { return s.Status == "waiting" }) {
		status = "approved"
	}
	_, _ = m.DB.Exec(ctx, `UPDATE compliance_plans SET status=$2,steps=$3,result=$4 WHERE id=$1`, p.ID, status, jsonb(p.Steps), jsonb(map[string]any{"done": done, "failed": failed, "at": m.now()}))
	if failed > 0 {
		return fmt.Errorf("%d step(s) failed or still fail", failed)
	}
	return nil
}

func (m *Module) runStep(ctx context.Context, st PlanStep, out io.Writer) error {
	switch st.Kind {
	case "procedure", "action":
		var prep jobs.Prepared
		var err error
		if st.Kind == "procedure" {
			if m.Procedure == nil {
				return errors.New("Procedures are unavailable")
			}
			prep, err = m.Procedure(ctx, st.Target)
		} else {
			if m.Action == nil {
				return errors.New("Actions are unavailable")
			}
			prep, err = m.Action(ctx, st.Target, map[string]any{"asset": st.Asset, "findings": st.Findings, "checks": st.Checks})
		}
		if err != nil {
			return err
		}
		u, err := m.actor(ctx)
		if err != nil {
			return errors.New("No active administrator to run the step")
		}
		j, err := m.Jobs.Enqueue(ctx, u, prep.Kind, prep.Resource, prep.Label, prep.Payload)
		if err != nil {
			return err
		}
		for deadline := time.Now().Add(30 * time.Minute); time.Now().Before(deadline); {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
			got, err := m.Jobs.Get(ctx, j.ID)
			if err != nil {
				return err
			}
			switch got.State {
			case "succeeded":
				return nil
			case "failed", "cancelled":
				return fmt.Errorf("the %s %s", st.Kind, got.State)
			}
		}
		return errors.New("the step did not finish within 30 minutes")
	case "reconcile":
		if m.Reconcile == nil {
			return errors.New("Reconcile actions are unavailable")
		}
		return m.Reconcile(ctx, "reconcile", st.Target, out)
	case "adopt":
		id := strings.TrimPrefix(st.Target, "baseline:")
		rows, err := m.DB.Query(ctx, `SELECT d.id::text,d.key,d.kind,d.actual FROM compliance_drift d JOIN compliance_findings f ON f.asset=d.asset AND f.key=d.key AND f.check_id='drift.host'
 WHERE f.id::text=ANY($1) AND d.detector='host'`, st.Findings)
		if err != nil {
			return err
		}
		type item struct{ id, key, kind, actual string }
		items := []item{}
		for rows.Next() {
			var it item
			if rows.Scan(&it.id, &it.key, &it.kind, &it.actual) == nil {
				items = append(items, it)
			}
		}
		rows.Close()
		b, err := scanBaseline(m.DB.QueryRow(ctx, `SELECT `+baselineColumns+` FROM compliance_baselines WHERE id::text=$1`, id))
		if err != nil {
			return errors.New("The baseline is gone")
		}
		for _, it := range items {
			section, name, _ := strings.Cut(it.key, " ")
			list := slices.DeleteFunc(b.Snapshot[section], func(e string) bool { return entryName(e) == name })
			if it.kind != "missing" {
				list = append(list, it.actual)
			}
			sort.Strings(list)
			b.Snapshot[section] = list
		}
		_, err = m.DB.Exec(ctx, `UPDATE compliance_baselines SET snapshot=$2,version=version+1,approved_at=now() WHERE id=$1`, b.ID, jsonb(b.Snapshot))
		return err
	}
	return errors.New("This step is fixed by hand")
}

// verifyStep rescans what a step fixed and reports whether its findings
// are resolved.
func (m *Module) verifyStep(ctx context.Context, st PlanStep, jobID string, out io.Writer) bool {
	drift := false
	for _, c := range st.Checks {
		if strings.HasPrefix(c, "drift.") {
			drift = true
		}
	}
	if drift {
		detector := ""
		for _, c := range st.Checks {
			detector = strings.TrimPrefix(c, "drift.")
		}
		_ = m.checkDrift(ctx, DriftRequest{Asset: st.Asset, Detector: detector}, jobID, out)
		if detector == "host" {
			_ = m.scanAsset(ctx, st.Asset, nil, []string{"none"}, jobID, out)
		}
	} else {
		_ = m.scanAsset(ctx, st.Asset, nil, st.Checks, jobID, out)
	}
	var open int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM compliance_findings WHERE id::text=ANY($1) AND state='open'`, st.Findings).Scan(&open)
	return open == 0
}

func (m *Module) removePlan(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM compliance_plans WHERE id::text=$1 AND status<>'running'`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Plan not found, or running")
		return
	}
	platform.Audit(m.DB, r, "compliance.plan.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
