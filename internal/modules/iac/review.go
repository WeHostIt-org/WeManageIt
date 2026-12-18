package iac

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// maxReviewDiff bounds the diff a review shows.
const maxReviewDiff = 512 << 10

// onBranch checks with the Git host that a commit is on the project's
// branch: its head or one of its recent ancestors.
func (m *Module) onBranch(ctx context.Context, p Project, commit string) error {
	if m.Git == nil {
		return errors.New("Git is unavailable")
	}
	repo, err := m.Git.Repository(ctx, p.RepositoryID)
	if err != nil {
		return err
	}
	src, err := m.Git.Resolve(ctx, repo)
	if err != nil {
		return err
	}
	branch := p.Branch
	if branch == "" {
		branch = src.Repo.Branch
	}
	check, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return git.BranchHas(check, src.Repo, src.Credential, branch, commit)
}

// branchHead asks the Git host for the head of the project's branch.
func (m *Module) branchHead(ctx context.Context, p Project) (string, error) {
	repo, err := m.Git.Repository(ctx, p.RepositoryID)
	if err != nil {
		return "", err
	}
	src, err := m.Git.Resolve(ctx, repo)
	if err != nil {
		return "", err
	}
	if p.Branch != "" {
		src.Repo.Branch = p.Branch
	}
	check, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return git.RemoteHead(check, src.Repo, src.Credential)
}

// iacFile reports whether a review shows a file's changes: configuration,
// variable and lock files anywhere, and every file in the project's folder.
func iacFile(projectPath string) func(string) bool {
	return func(name string) bool {
		lower := strings.ToLower(name)
		for _, s := range []string{".tf", ".tf.json", ".tofu", ".tofu.json", ".tfvars", ".tfvars.json", ".hcl"} {
			if strings.HasSuffix(lower, s) {
				return true
			}
		}
		return projectPath == "." || strings.HasPrefix(name, projectPath+"/")
	}
}

// Review is what a person reads before approving a merge request's
// commit for a plan with Credentials.
type Review struct {
	git.Comparison
	RunID        string `json:"runId"`
	MergeRequest string `json:"mergeRequest"`
	Branch       string `json:"branch"`
	// Approvable says the run is an untrusted merge request plan of this
	// exact commit, which the caller may approve.
	Approvable bool   `json:"approvable"`
	Reason     string `json:"reason,omitempty"`
}

// reviewRun shows what an untrusted merge request's commit changes against
// the project's branch (GET /api/iac/runs/{id}/review).
func (m *Module) reviewRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	run, err := m.visibleRun(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	if run.Trigger != "merge_request" || !fullSHA(run.Commit) {
		platform.Error(w, 409, "Only merge request plans are reviewed")
		return
	}
	p, err := m.project(ctx, run.ProjectID)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	repo, err := m.Git.Repository(ctx, p.RepositoryID)
	if err == nil {
		var src git.Source
		if src, err = m.Git.Resolve(ctx, repo); err == nil {
			branch := p.Branch
			if branch == "" {
				branch = src.Repo.Branch
			}
			check, cancel := context.WithTimeout(ctx, 2*time.Minute)
			var cmp git.Comparison
			cmp, err = git.Compare(check, src.Repo, src.Credential, branch, run.Commit, iacFile(p.Path), maxReviewDiff)
			cancel()
			if err == nil {
				out := Review{Comparison: cmp, RunID: run.ID, MergeRequest: run.MergeRequest, Branch: branch}
				out.Approvable, out.Reason = m.approvable(ctx, run, p)
				platform.JSON(w, 200, out)
				return
			}
		}
	}
	platform.Error(w, 502, "Could not compare the commit with the project's branch")
}

// approvable says whether the caller may approve a run's commit.
func (m *Module) approvable(ctx context.Context, run Run, p Project) (bool, string) {
	if !run.Untrusted {
		return false, "This plan already ran with Credentials"
	}
	u := caller(ctx)
	if _, err := m.mayPlan(ctx, u.ID, p); err != nil {
		return false, "Approving needs the right to start plans"
	}
	e, _, err := m.environment(ctx, run.EnvironmentID)
	if err != nil {
		return false, "The environment was removed"
	}
	if err = m.mayRunOn(ctx, u, e.RunnerKind, e.RunnerID); err != nil {
		return false, err.Error()
	}
	if e.CredentialID != "" && u.Role != "admin" && (m.MayUseCredential == nil || m.MayUseCredential(ctx, u.ID, p.WorkspaceID, e.CredentialID) != nil) {
		return false, "Approving needs use of the environment's Credential"
	}
	return true, ""
}

// approveRun approves an untrusted merge request plan's exact commit and
// starts a plan of it with Credentials, acting as the approver
// (POST /api/iac/runs/{id}/approve). It needs a recent sign-in, the
// commit the person reviewed, the right to plan and use of the
// environment's Credential. A new commit needs a new approval.
func (m *Module) approveRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	// Approving gives a commit Credentials: a person does it, never an AI
	// client acting for one.
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients cannot approve plans")
		return
	}
	var in struct {
		Commit string `json:"commit"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	run, err := m.visibleRun(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	if run.Trigger != "merge_request" || !run.Untrusted || !fullSHA(run.Commit) {
		platform.Error(w, 409, "Only an untrusted merge request plan of a known commit is approved")
		return
	}
	if strings.ToLower(strings.TrimSpace(in.Commit)) != run.Commit {
		platform.Error(w, 409, "The commit you reviewed is not this plan's; review it again")
		return
	}
	p, err := m.project(ctx, run.ProjectID)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	if ok, reason := m.approvable(ctx, run, p); !ok {
		platform.Error(w, 403, reason)
		return
	}
	if m.StepUp == nil || !m.StepUp(w, r) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Approving needs a recent sign-in")
		}
		return
	}
	e, _, err := m.environment(ctx, run.EnvironmentID)
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return
	}
	u := platform.CurrentUser(r)
	t := trigger{Kind: "merge_request", Commit: run.Commit, MergeRequest: run.MergeRequest, ApprovedBy: u.Username, ApprovedFrom: run.ID}
	next, j, err := m.queue(ctx, u, p, e, t)
	if errors.Is(err, errTooMany) {
		platform.Error(w, 429, err.Error())
		return
	}
	if err != nil {
		jobs.Accepted(w, j, err)
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "iac.plan.approve", Resource: "iac-run:" + run.ID,
		Outcome: "success", Address: platform.ClientAddress(r), Details: map[string]any{"commit": run.Commit, "mergeRequest": run.MergeRequest, "run": next.ID}})
	platform.JSON(w, 202, next)
}
