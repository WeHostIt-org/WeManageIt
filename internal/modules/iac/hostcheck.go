package iac

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// A Check On Hosts is an Ansible check that connects to the hosts with the
// environment's login, for an environment without a Check Login (or when a
// person wants the real login's view). A check is not read-only: it
// connects, gathers facts and runs tasks marked to run in check mode, so it
// is asked for by a person with the apply right and goes through the same
// Approvals and Change Calendar as a playbook run. Webhooks, schedules and
// Flows never ask for one.

// checkOnHosts asks for a Check On Hosts
// (POST /api/iac/environments/{id}/check-on-hosts).
func (m *Module) checkOnHosts(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, errAIApply.Error())
		return
	}
	if _, flow := platform.FlowRun(ctx); flow {
		platform.Error(w, 403, "A Flow never asks for a Check On Hosts")
		return
	}
	e, p, err := m.environment(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return
	}
	if p.Tool != "ansible" {
		platform.Error(w, 400, "Only an Ansible environment is checked on its hosts")
		return
	}
	var in struct {
		Commit string `json:"commit"`
		Limit  string `json:"limit"`
		Tags   string `json:"tags"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	if in.Limit, in.Tags, err = checkRunLimits(in.Limit, in.Tags); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.Commit = strings.ToLower(strings.TrimSpace(in.Commit))
	if in.Commit != "" && (!fullSHA(in.Commit) || m.onBranch(ctx, p, in.Commit) != nil) {
		platform.Error(w, 400, "A Check On Hosts runs a commit of the project's branch: give a full SHA on it, or leave it empty for the newest")
		return
	}
	u, err := m.mayApply(ctx, caller(ctx).ID, p, e)
	if err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if _, err = m.certLifetime(e); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.ApprovalOpen == nil {
		platform.Error(w, 400, "Approvals are unavailable, so nothing is checked on the hosts")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	id := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO iac_runs(id,project_id,environment_id,trigger,commit,untrusted,started_by,started_by_id,tenant_id,limit_hosts,run_tags,host_access,
 state,approvals_needed,approval_groups,approval_safe) VALUES($1,$2,$3,'manual',$4,false,$5,$6,$7,$8,$9,'login','waiting',$10,$11,$12)`,
		id, p.ID, e.ID, in.Commit, u.Username, u.ID, tenantArg(ctx), in.Limit, in.Tags, e.Approvals, e.ApproverGroups, e.Safe); err != nil {
		platform.Error(w, 500, "Could not ask for the check")
		return
	}
	run, err := m.run(ctx, id)
	if err == nil {
		err = m.openCheckApproval(ctx, run, p, e, u, 1)
	}
	if err != nil {
		m.endApply(ctx, id, "failed", "Could not open the Approval: "+err.Error())
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "iac.check_on_hosts.request", "iac-run:"+id, "success")
	run, _ = m.run(ctx, id)
	platform.JSON(w, 202, run)
}

// openCheckApproval opens the step-th Approval of a Check On Hosts.
func (m *Module) openCheckApproval(ctx context.Context, run Run, p Project, e Environment, starter platform.User, step int) error {
	policy, err := m.policyOf(ctx, m.DB, run.ID, e)
	if err != nil {
		return err
	}
	ws := p.WorkspaceID
	if ws == "" {
		ws = workspaces.DefaultID
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s asks to check the playbook `%s` of **%s** on the hosts of **%s**, as `%s`", starter.Username, p.Playbook, p.Name, e.Name, e.SSHLogin)
	if run.Commit != "" {
		fmt.Fprintf(&b, " at commit `%s`", run.Commit[:min(12, len(run.Commit))])
	}
	b.WriteString(".\n\n")
	if run.Limit != "" || run.Tags != "" {
		fmt.Fprintf(&b, "Limited to hosts `%s` and tags `%s`. ", run.Limit, run.Tags)
	}
	b.WriteString("**A check is not read-only:** it connects to the hosts, gathers facts and runs tasks the playbook marks to run in check mode, and lookups and delegated tasks run too. Approving runs this check once.")
	if policy.needed > 1 {
		fmt.Fprintf(&b, "\n\nApproval %d of %d: each comes from a different person.", step, policy.needed)
	}
	return m.openApprovalRequest(ctx, approvals.Request{WorkspaceID: ws, Kind: ApprovalKind, RunID: run.ID, Key: fmt.Sprintf("check-%d", step), SourceID: p.ID, SourceName: p.Name,
		Title: clip("Check "+p.Name+" on the hosts of "+e.Name, 200), Description: b.String(), RequireAuth: true, DisallowSelf: !(policy.safe && policy.needed == 1),
		Groups: policy.groups, Timeout: 7 * 24 * time.Hour, StartedBy: starter})
}
