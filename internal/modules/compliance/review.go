package compliance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/platform"
)

// Review endpoints say what a bulk or remediation action would affect.
// They read the same data the action would and change nothing.

// names describes assets once each: a finding's asset and its Server.
type names struct {
	m    *Module
	ctx  context.Context
	seen map[string]AssetInfo
}

func (m *Module) namesFor(ctx context.Context) *names {
	return &names{m: m, ctx: ctx, seen: map[string]AssetInfo{}}
}

func (n *names) asset(key string) AssetInfo {
	a, ok := n.seen[key]
	if !ok {
		a = n.m.describe(n.ctx, key)
		n.seen[key] = a
	}
	return a
}

// server names the Server an asset is on, or "" for the Server itself.
func (n *names) server(key string) string {
	env := environmentOf(key)
	if env == "" || key == ServerKey(env) || key == ClusterKey(env) {
		return ""
	}
	return n.asset(ServerKey(env)).Name
}

var assetWords = map[string]string{"server": "Server", "container": "Container", "stack": "Stack", "k8s-cluster": "Cluster", "k8s-object": "Workload", "endpoint": "Endpoint"}

func assetWord(kind string) string {
	if w := assetWords[kind]; w != "" {
		return w
	}
	return "Resource"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (m *Module) reviewPlan(w http.ResponseWriter, r *http.Request) {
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
	out := platform.Review{Action: "Create Plan"}
	out.Fact("Plan", name)
	out.Fact("Findings", fmt.Sprint(len(ids)))
	if skipped := len(in.Findings) - len(ids); len(in.Findings) > 0 && skipped > 0 {
		out.Check("Findings are open", platform.CheckWarning, plural(skipped, "selected finding is", "selected findings are")+" not open and left out")
	}
	m.reviewSteps(ctx, &out, steps)
	out.Uses("Permission", "Operator", "Compliance")
	out.Effect("A draft plan is saved. Nothing is fixed until it is approved and run")
	out.Approval = &platform.ReviewApproval{State: "required", Detail: "Before the plan can run"}
	platform.SendReview(w, out)
}

// reviewSteps lists what a plan's steps do to which resources.
func (m *Module) reviewSteps(ctx context.Context, out *platform.Review, steps []PlanStep) {
	n := m.namesFor(ctx)
	manual := 0
	for _, st := range steps {
		effect := "change"
		if st.Kind == "manual" {
			effect = "skip"
			manual++
		}
		out.Change(platform.ReviewChange{Name: st.Name, Kind: assetWord(kindOf(st.Asset)), Effect: effect,
			Detail: st.Label + " (" + plural(len(st.Findings), "finding", "findings") + ")", Where: n.server(st.Asset)})
	}
	switch {
	case manual == len(steps):
		out.Check("Automatic fixes", platform.CheckWarning, "Every step is fixed by hand; running the plan changes nothing")
	case manual > 0:
		out.Check("Automatic fixes", platform.CheckWarning, plural(manual, "step is", "steps are")+" fixed by hand")
	default:
		out.Check("Automatic fixes", platform.CheckMet, "")
	}
}

// planReview reviews what an existing plan does next: action is approval
// or run.
func (m *Module) planReview(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	action := r.URL.Query().Get("action")
	if action != "approval" && action != "run" {
		platform.Error(w, 400, "action is approval or run")
		return
	}
	if action == "run" && !admin(w, r) {
		return
	}
	ctx := r.Context()
	p, err := m.loadPlan(ctx, r.PathValue("id"))
	if err != nil || !m.planVisible(reachOf(r), p) {
		platform.Error(w, 404, "Plan not found")
		return
	}
	out := platform.Review{Action: "Request Approval"}
	out.Fact("Plan", p.Name)
	out.Fact("Findings", fmt.Sprint(len(p.Findings)))
	m.reviewSteps(ctx, &out, p.Steps)
	stale := 0
	for _, st := range p.Steps {
		if m.inputsDigest(ctx, st.Findings) != st.Inputs {
			stale++
		}
	}
	if stale > 0 {
		out.Check("Findings unchanged since the plan was made", platform.CheckWarning, plural(stale, "step is", "steps are")+" out of date and skipped when the plan runs")
	} else {
		out.Check("Findings unchanged since the plan was made", platform.CheckMet, "")
	}
	m.reviewDryRun(&out, p)
	out.Approval = planApproval(p)
	if action == "approval" {
		if p.Status != "draft" && p.Status != "rejected" {
			out.Check("Plan can be sent for approval", platform.CheckUnmet, "Only draft or rejected plans can be sent for approval")
		}
		if m.OpenApproval == nil {
			out.Check("Approvals available", platform.CheckUnmet, "Approvals are unavailable")
		}
		s, _ := m.Settings(ctx)
		out.Notifies = append(out.Notifies, approvers(s.Remediation.Roles))
		out.Uses("Permission", "Operator", "Compliance")
		out.Effect("Nothing is fixed until the plan is approved and run")
		if s.Remediation.DisallowSelf {
			out.Effect("Someone else must approve it")
		}
		platform.SendReview(w, out)
		return
	}
	out.Action = "Run Plan"
	if p.Status != "approved" {
		out.Check("Plan is approved", platform.CheckUnmet, "Only approved plans run")
	} else {
		out.Check("Plan is approved", platform.CheckMet, "")
	}
	kinds := map[string]bool{}
	for _, st := range p.Steps {
		kinds[st.Kind] = true
	}
	if kinds["procedure"] || kinds["action"] {
		out.Uses("Runs as", "Administrator", "The Procedures and Actions the plan names")
		out.Effect("Procedures and Actions run on the listed resources and may restart services")
	}
	if kinds["reconcile"] {
		out.Effect("Stacks and syncs are deployed again, which can recreate their containers")
	}
	if kinds["adopt"] {
		out.Effect("Changes on the host are accepted into its baseline")
	}
	out.Uses("Permission", "Compliance remediation", "Runs approved plans")
	out.Effect("Each fixed resource is scanned again to verify the fix")
	out.Runs = "An execution is queued now and runs the steps in order"
	platform.SendReview(w, out)
}

func (m *Module) reviewDryRun(out *platform.Review, p Plan) {
	var d DryRunResult
	if p.DryRunAt == nil || json.Unmarshal(p.DryRun, &d) != nil {
		out.Check("Dry run", platform.CheckWarning, "This plan has no dry run")
		return
	}
	ev := &platform.ReviewEvidence{At: p.DryRunAt}
	blocked := 0
	for i, st := range d.Steps {
		name := st.Asset
		if i < len(p.Steps) {
			name = p.Steps[i].Name
		}
		detail := st.Would
		if st.Reason != "" {
			detail += ": " + st.Reason
		}
		if !st.Ready && st.Kind != "manual" {
			blocked++
		}
		ev.Lines = append(ev.Lines, platform.ReviewLine{Name: name, Ready: st.Ready, Detail: detail})
	}
	out.Evidence = ev
	if blocked > 0 {
		out.Check("Dry run", platform.CheckWarning, plural(blocked, "step was", "steps were")+" not ready")
	} else {
		out.Check("Dry run", platform.CheckMet, "")
	}
}

func planApproval(p Plan) *platform.ReviewApproval {
	switch p.Status {
	case "pending":
		return &platform.ReviewApproval{State: "pending", Detail: "Waiting for an approver"}
	case "approved", "running", "done", "failed":
		return &platform.ReviewApproval{State: "approved"}
	case "rejected":
		return &platform.ReviewApproval{State: "rejected", Detail: "An approver rejected the last request"}
	}
	return &platform.ReviewApproval{State: "required", Detail: "Not requested yet"}
}

// approvers names who an approval request reaches.
func approvers(roles []string) platform.ReviewRecipient {
	detail := "Anyone in the approval workspace who may answer it"
	if len(roles) > 0 {
		detail = "Roles: " + strings.Join(roles, ", ")
	}
	return platform.ReviewRecipient{Name: "Approvers", Kind: "Approvals", Reach: "private", Detail: detail}
}

// reviewFindings lists the findings a waiver covers or reopens.
func (m *Module) reviewFindings(ctx context.Context, out *platform.Review, list []Finding, reach platform.Reach, effect string) {
	n := m.namesFor(ctx)
	assets := map[string]bool{}
	for _, f := range list {
		if !visible(reach, f.Asset, f.Environment) {
			out.Hidden++
			continue
		}
		assets[f.Asset] = true
		out.Change(platform.ReviewChange{Name: firstNonEmpty(f.Title, f.Check), Kind: "Finding", Effect: "change",
			Detail: effect + ". Severity: " + f.Severity, Where: n.asset(f.Asset).Name})
	}
	out.Fact("Resources", fmt.Sprint(len(assets)))
}

func (m *Module) findingsWhere(ctx context.Context, where string, args []any, keep func(Finding) bool) ([]Finding, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+findingColumns+` FROM compliance_findings WHERE `+where+` ORDER BY asset,check_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := []Finding{}
	for rows.Next() {
		f, err := scanFinding(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, f)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return slices.DeleteFunc(all, func(f Finding) bool { return !keep(f) }), nil
}

// coveredBy lists the open findings a waiver would cover.
func (m *Module) coveredBy(ctx context.Context, wv Waiver) ([]Finding, error) {
	n := m.namesFor(ctx)
	return m.findingsWhere(ctx, `state='open'`, nil, func(f Finding) bool { return wv.covers(f.Check, n.asset(f.Asset), f.Key) })
}

func (m *Module) reviewWaiver(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in WaiverInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load compliance settings")
		return
	}
	u, reach := platform.CurrentUser(r), reachOf(r)
	if in.Owner == "" {
		in.Owner = u.ID
	}
	severity, err := m.validateWaiver(ctx, &in, s, reach)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Kind == "admission" && u.Role != "admin" {
		platform.Error(w, 403, "Admission waivers are for administrators")
		return
	}
	list, err := m.coveredBy(ctx, Waiver{Scope: in.Scope, Kind: in.Kind})
	if err != nil {
		platform.Error(w, 500, "Could not load findings")
		return
	}
	out := platform.Review{Action: "Request Waiver"}
	var owner string
	_ = m.DB.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`, in.Owner).Scan(&owner)
	out.Fact("Highest severity", severity)
	out.Fact("Owner", owner)
	out.Fact("Expires", in.ExpiresAt.UTC().Format("2006-01-02"))
	m.reviewFindings(ctx, &out, list, reach, "Waived until it expires")
	out.Uses("Permission", "Operator", "Compliance")
	if slices.Contains(s.Waivers.ApprovalFor, severity) && in.Kind != "admission" {
		out.Approval = &platform.ReviewApproval{State: "required", Detail: "A " + severity + " waiver waits for an approval; the findings stay open until then"}
		if m.OpenApproval != nil {
			out.Notifies = append(out.Notifies, approvers(s.Waivers.Roles))
		}
	} else {
		out.Approval = &platform.ReviewApproval{State: "none", Detail: "It applies at once"}
		out.Effect("The findings leave the open list and stop counting against the score")
	}
	out.Effect("They open again when the waiver expires or is revoked")
	platform.SendReview(w, out)
}

// waiverReview reviews a decision on a waiver: approve, reject or revoke.
func (m *Module) waiverReview(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	action := r.URL.Query().Get("action")
	if !slices.Contains([]string{"approve", "reject", "revoke"}, action) {
		platform.Error(w, 400, "action is approve, reject or revoke")
		return
	}
	if action != "revoke" && !admin(w, r) {
		return
	}
	ctx, reach := r.Context(), reachOf(r)
	wv, err := m.loadWaiver(ctx, r.PathValue("id"))
	if err != nil || !waiverVisible(reach, wv) {
		platform.Error(w, 404, "Waiver not found")
		return
	}
	u := platform.CurrentUser(r)
	s, _ := m.Settings(ctx)
	out := platform.Review{Action: map[string]string{"approve": "Approve Waiver", "reject": "Reject Waiver", "revoke": "Revoke Waiver"}[action]}
	out.Fact("Reason", wv.Reason)
	out.Fact("Severity", wv.Severity)
	out.Fact("Owner", wv.OwnerName)
	out.Fact("Requested by", wv.CreatedBy)
	out.Fact("Expires", wv.ExpiresAt.UTC().Format("2006-01-02"))
	var list []Finding
	effect := "Waived until it expires"
	switch action {
	case "revoke":
		effect = "Opened again"
		list, err = m.findingsWhere(ctx, `waiver_id::text=$1 AND state='waived'`, []any{wv.ID}, func(Finding) bool { return true })
		own := wv.Owner == u.ID || wv.CreatedBy == u.Username
		if u.Role != "admin" && !(own && (wv.Status == "pending" || wv.Owner == u.ID)) {
			out.Check("You may revoke it", platform.CheckUnmet, "Administrators and the owner revoke waivers; you may withdraw your own pending requests")
		}
		if wv.Status != "active" && wv.Status != "pending" {
			out.Check("Waiver is active", platform.CheckUnmet, "This waiver is "+wv.Status)
		}
		out.Effect("The findings open again and may raise alerts")
	default:
		if wv.Status != "pending" {
			out.Check("Waiver is pending", platform.CheckUnmet, "Only pending waivers can be decided")
		}
		if s.Waivers.DisallowSelf && wv.CreatedBy == u.Username {
			out.Check("Requested by someone else", platform.CheckUnmet, "You requested this waiver; someone else must approve it")
		}
		out.Uses("Permission", "Compliance approval", "Waivers")
		if action == "reject" {
			out.Effect("The findings stay open")
			break
		}
		list, err = m.coveredBy(ctx, wv)
		out.Effect("The findings leave the open list and stop counting against the score")
	}
	if err != nil {
		platform.Error(w, 500, "Could not load findings")
		return
	}
	if action != "reject" {
		m.reviewFindings(ctx, &out, list, reach, effect)
	}
	platform.SendReview(w, out)
}

// reviewAssignment reviews scheduling a benchmark on selected assets.
func (m *Module) reviewAssignment(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in AssignmentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	b, err := m.validAssignment(ctx, &in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	out := platform.Review{Action: "Assign Benchmark"}
	out.Fact("Benchmark", b.Name)
	out.Fact("Checks", fmt.Sprint(len(b.Checks)))
	out.Fact("Schedule", in.Schedule)
	if in.Selector.empty() {
		out.Fact("Applies to", "Every "+strings.ToLower(assetWord(b.Asset))+", including ones added later")
	} else {
		out.Fact("Applies to", "The selected resources")
	}
	if err = m.reviewTargets(ctx, &out, b, in.Selector); err != nil {
		platform.Error(w, 500, "Could not list the resources")
		return
	}
	all, err := m.loadAssignments(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load assignments")
		return
	}
	first := true
	for _, a := range all {
		if a.Benchmark == b.ID {
			out.Check("Not assigned already", platform.CheckWarning, "This benchmark is assigned already; both assignments run")
		}
		if x, err := m.benchmark(ctx, a.Benchmark); err == nil && x.Asset == b.Asset {
			first = false
		}
	}
	if defaults := defaultBenchmarks[b.Asset]; first && len(defaults) > 0 && !slices.Equal(defaults, []string{b.ID}) {
		out.Effect("Once a benchmark is assigned, the default benchmarks no longer run on their own: " + strings.Join(defaults, ", "))
	}
	out.Uses("Permission", "Administrator", "Compliance")
	platform.SendReview(w, out)
}

// reviewTargets lists the assets a benchmark covers. Scans only read them.
func (m *Module) reviewTargets(ctx context.Context, out *platform.Review, b Benchmark, sel Selector) error {
	keys, err := m.assetsOfKind(ctx, b.Asset)
	if err != nil {
		return err
	}
	n := m.namesFor(ctx)
	for _, k := range keys {
		a := n.asset(k)
		if !sel.matches(a) {
			continue
		}
		detail := ""
		if b.Asset == "container" {
			detail = "Its containers"
		}
		out.Change(platform.ReviewChange{Name: a.Name, Kind: assetWord(a.Kind), Effect: "scan", Detail: detail, Where: n.server(k)})
	}
	if out.Total == 0 {
		out.Check("Resources to scan", platform.CheckWarning, "Nothing matches yet")
	} else {
		out.Check("Resources to scan", platform.CheckMet, "")
	}
	out.Effect("Scans only read; they change nothing on the resources")
	if privilegedSource(b.Source) {
		out.Check("Runs with full access", platform.CheckWarning, "This benchmark's tool runs as root or in a privileged pod")
	}
	return nil
}

// reviewScan reviews scanning one assignment or asset now.
func (m *Module) reviewScan(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in ScanRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, reach := r.Context(), reachOf(r)
	out := platform.Review{Action: "Scan Now"}
	switch {
	case in.Asset != "":
		if !validKey(in.Asset) || !visible(reach, in.Asset, "") {
			platform.Error(w, 404, "Asset not found")
			return
		}
		n := m.namesFor(ctx)
		a := n.asset(in.Asset)
		benches, _, err := m.benchmarksFor(ctx, a, in.Benchmarks)
		if err != nil {
			platform.Error(w, 500, "Could not load benchmarks")
			return
		}
		list := []string{}
		for _, b := range benches {
			list = append(list, b.Name)
		}
		out.Fact("Benchmarks", strings.Join(list, ", "))
		out.Change(platform.ReviewChange{Name: a.Name, Kind: assetWord(a.Kind), Effect: "scan", Where: n.server(in.Asset)})
		out.Effect("Scans only read; they change nothing on the resources")
		if env := environmentOf(in.Asset); env != "" && a.Kind != "k8s-cluster" {
			if _, err := m.agentOf(ctx, env); err != nil {
				out.Check("Server agent", platform.CheckUnmet, err.Error())
			} else {
				out.Check("Server agent", platform.CheckMet, "")
			}
		}
	case in.Assignment != "":
		if !platform.Everything(reach) {
			platform.Error(w, 403, "Scanning a whole assignment covers servers you may not see; scan your servers one by one")
			return
		}
		as, err := m.loadAssignment(ctx, in.Assignment)
		if err != nil {
			platform.Error(w, 404, "Assignment not found")
			return
		}
		b, err := m.benchmark(ctx, as.Benchmark)
		if err != nil {
			platform.Error(w, 404, "Benchmark not found")
			return
		}
		if privilegedSource(b.Source) && platform.CurrentUser(r).Role != "admin" {
			platform.Error(w, 403, "Tool scans (Lynis, OpenSCAP, kube-bench) are for administrators")
			return
		}
		out.Fact("Benchmark", b.Name)
		out.Fact("Checks", fmt.Sprint(len(b.Checks)))
		if err = m.reviewTargets(ctx, &out, b, as.Selector); err != nil {
			platform.Error(w, 500, "Could not list the resources")
			return
		}
	default:
		platform.Error(w, 400, "Name an asset or an assignment")
		return
	}
	s, _ := m.Settings(ctx)
	if s.Alerts.Enabled {
		out.Effect("New failures of " + firstNonEmpty(s.Alerts.MinSeverity, "any") + " severity or higher raise alerts")
	}
	out.Uses("Permission", "Operator", "Compliance")
	out.Runs = "An execution is queued now and scans the listed resources"
	platform.SendReview(w, out)
}
