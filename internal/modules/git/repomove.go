package git

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// Moving what uses a repository to another saved repository (POST
// /api/git/repository-moves), for one repository per remote after an
// import created duplicates: the chosen Git Stacks, or everything that
// uses a repository. A preview checks, for each Git Stack, that the target
// has its Compose and env files at its path on the branch it would follow;
// applying saves only what is ready. Nothing is redeployed and no
// credential is copied: the Stacks use the target's own account. A target
// with the same remote as the source is a straight swap: no path questions,
// and the deployed commit is kept.

// MoveInput asks for a preview, or with Apply the move itself.
type MoveInput struct {
	Target string `json:"target"`
	// From moves everything that uses this repository; Stacks moves these
	// Git Stacks (from any repositories).
	From      string         `json:"from,omitempty"`
	Stacks    []string       `json:"stacks,omitempty"`
	Overrides []MoveOverride `json:"overrides,omitempty"`
	Apply     bool           `json:"apply"`
}

// MoveOverride sets a Git Stack's branch and run directory in the target.
type MoveOverride struct {
	ID           string `json:"id"`
	Branch       string `json:"branch"`
	RunDirectory string `json:"runDirectory"`
}

// MoveItem is one thing to move and what moving it means.
type MoveItem struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Detail   string `json:"detail,omitempty"`
	From     string `json:"from"`
	FromName string `json:"fromName"`
	// State is ready, adjust (files missing at this branch and path),
	// blocked (cannot move), and after applying moved or failed.
	State        string   `json:"state"`
	Branch       string   `json:"branch,omitempty"`
	RunDirectory string   `json:"runDirectory"`
	Files        []string `json:"files,omitempty"`
	Missing      []string `json:"missing,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	SameRemote   bool     `json:"sameRemote"`
	// KeepsCommit: the deployed commit is in the target, so it stays the
	// Stack's deployed commit; NeedsDeploy: it is not, so the Stack shows
	// as needing a deploy.
	KeepsCommit bool `json:"keepsCommit"`
	NeedsDeploy bool `json:"needsDeploy"`
}

// MovePlan is a preview, or what applying did.
type MovePlan struct {
	Target     string     `json:"target"`
	TargetName string     `json:"targetName"`
	Items      []MoveItem `json:"items"`
	// Hidden counts users of From the caller may not change; they stay.
	Hidden int `json:"hidden"`
	// Unused are source repositories nothing uses after applying, which
	// can be removed with the usual confirmation.
	Unused  []Usage `json:"unused"`
	Applied bool    `json:"applied"`
}

// moveKinds are the users of a repository a move updates, by table.
var moveKinds = map[string]string{"checkout": "checkouts", "build": "builds", "fleet-deployment": "fleet_deployments",
	"resource-sync": "gitops_syncs", "webhook": "webhook_triggers", "website": "website_sites"}

// targetFiles reads what a target repository holds, cached per branch and
// commit for one preview.
type targetFiles struct {
	m      *Module
	repo   Repo
	cred   Credential
	heads  map[string]bool
	err    error
	trees  map[string]map[string]treeBlob
	treeE  map[string]error
	has    map[string]bool
	listed bool
}

func (t *targetFiles) branches(ctx context.Context) (map[string]bool, error) {
	if !t.listed {
		t.listed = true
		list := t.m.listHeads
		if list == nil {
			list = listHeads
		}
		t.heads, t.err = list(ctx, t.repo, t.cred)
	}
	return t.heads, t.err
}

func (t *targetFiles) files(ctx context.Context, branch string) (map[string]treeBlob, error) {
	if b, ok := t.trees[branch]; ok || t.treeE[branch] != nil {
		return b, t.treeE[branch]
	}
	r := t.repo
	r.Branch, r.Commit = branch, ""
	tree, err := OpenTree(ctx, r, t.cred, "")
	if err == nil {
		t.trees[branch], err = tree.blobs()
		tree.Close()
	}
	t.treeE[branch] = err
	return t.trees[branch], err
}

func (t *targetFiles) hasCommit(ctx context.Context, sha string) bool {
	if v, ok := t.has[sha]; ok {
		return v
	}
	tree, err := OpenTree(ctx, t.repo, t.cred, sha)
	if err == nil {
		tree.Close()
	}
	t.has[sha] = err == nil
	return err == nil
}

// listHeads lists a repository's branches without fetching objects.
func listHeads(ctx context.Context, r Repo, c Credential) (map[string]bool, error) {
	t, err := newTree(ctx, c)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	listing, err := t.run(1<<20, "ls-remote", "--heads", "--", r.URL)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, line := range strings.Split(listing, "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			if b, ok := strings.CutPrefix(f[1], "refs/heads/"); ok {
				out[b] = true
			}
		}
	}
	return out, nil
}

// stackFiles are the files a Git Stack needs in its repository: its
// Compose files and additional env files, below its run directory.
func stackFiles(c stacks.Configuration, runDirectory string) []string {
	out := []string{}
	for _, f := range c.Git.FilePaths {
		out = append(out, path.Join(runDirectory, f))
	}
	for _, f := range c.AdditionalEnvFiles {
		out = append(out, path.Join(runDirectory, f.Path))
	}
	return out
}

// missingFiles lists the needed files a tree does not have.
func missingFiles(need []string, tree map[string]treeBlob) []string {
	out := []string{}
	for _, f := range need {
		if tree[f].sha == "" {
			out = append(out, f)
		}
	}
	return out
}

// chooseBranch is the branch a Stack follows in the target: the one asked
// for, else its current branch when the target has it, else the target's.
func chooseBranch(asked, current, targetDefault string, heads map[string]bool) (string, string) {
	switch {
	case asked != "":
		if !heads[asked] {
			return "", "Branch " + asked + " is not in the repository"
		}
		return asked, ""
	case heads[current]:
		return current, ""
	}
	return targetDefault, ""
}

// planStack previews one Git Stack's move.
func (m *Module) planStack(ctx context.Context, s stacks.Stack, target Repo, files *targetFiles, over *MoveOverride) MoveItem {
	it := MoveItem{Kind: "stack", ID: s.ID, Name: s.Name}
	if s.Configuration.Source != "git" || s.Configuration.Git == nil {
		it.State, it.Reason = "blocked", "Not a Git Stack"
		return it
	}
	g := *s.Configuration.Git
	it.From, it.RunDirectory = g.RepositoryID, g.RunDirectory
	source, err := m.getRepo(ctx, g.RepositoryID)
	if err == nil {
		it.FromName = source.Name
	}
	if g.RepositoryID == target.ID {
		it.State, it.Reason = "blocked", "It already uses "+target.Name
		return it
	}
	current := branchOf(g, source)
	if g.Commit != "" {
		it.Detail = "Pinned to " + short12(g.Commit)
	}
	it.SameRemote = err == nil && SameRemote(source.URL, target.URL)
	if it.SameRemote && over == nil {
		// The same remote: the same branches, paths and commits.
		it.State, it.Branch, it.KeepsCommit = "ready", current, s.GitCommit != ""
		return it
	}
	if over != nil {
		it.RunDirectory = strings.Trim(path.Clean("/"+over.RunDirectory), "/")
		if !ValidPath(it.RunDirectory) && it.RunDirectory != "" {
			it.State, it.Reason = "blocked", "Use a run directory inside the repository"
			return it
		}
	}
	heads, err := files.branches(ctx)
	if err != nil {
		it.State, it.Reason = "blocked", "Could not read "+target.Name+": "+err.Error()
		return it
	}
	asked := ""
	if over != nil {
		asked = over.Branch
	}
	branch, reason := chooseBranch(asked, current, target.Branch, heads)
	if reason != "" {
		it.State, it.Reason = "blocked", reason
		return it
	}
	it.Branch = branch
	tree, err := files.files(ctx, branch)
	if err != nil {
		it.State, it.Reason = "blocked", "Could not read branch "+branch+": "+err.Error()
		return it
	}
	it.Files = stackFiles(s.Configuration, it.RunDirectory)
	if it.Missing = missingFiles(it.Files, tree); len(it.Missing) > 0 {
		it.State = "adjust"
		return it
	}
	it.State = "ready"
	if g.Commit != "" && !files.hasCommit(ctx, strings.ToLower(g.Commit)) {
		it.State, it.Reason = "adjust", "The pinned commit is not in "+target.Name
		return it
	}
	if s.GitCommit != "" {
		it.KeepsCommit = it.SameRemote || files.hasCommit(ctx, s.GitCommit)
		it.NeedsDeploy = !it.KeepsCommit
	}
	return it
}

// PlanMove previews (or with in.Apply, applies) a move.
func (m *Module) PlanMove(ctx context.Context, in MoveInput, reach platform.Reach, audit func(action, resource, outcome string)) (MovePlan, error) {
	target, err := m.getRepo(ctx, in.Target)
	if err != nil {
		return MovePlan{}, errors.New("Choose a saved repository to move to")
	}
	if !reach("repository", target.ID) {
		return MovePlan{}, errors.New("You may not read the repository to move to")
	}
	plan := MovePlan{Target: target.ID, TargetName: target.Name, Items: []MoveItem{}, Unused: []Usage{}}
	cred, err := m.credential(ctx, target)
	if err != nil {
		return plan, err
	}
	files := &targetFiles{m: m, repo: target, cred: cred, trees: map[string]map[string]treeBlob{}, treeE: map[string]error{}, has: map[string]bool{}}
	overrides := map[string]*MoveOverride{}
	for i := range in.Overrides {
		overrides[in.Overrides[i].ID] = &in.Overrides[i]
	}
	stackIDs := slices.Clone(in.Stacks)
	var from Repo
	if in.From != "" {
		if from, err = m.getRepo(ctx, in.From); err != nil {
			return plan, errors.New("Repository not found")
		}
		if from.ID == target.ID {
			return plan, errors.New("Choose another repository to move to")
		}
		used, err := m.RepositoryUsages(ctx, from.ID, reach)
		if err != nil {
			return plan, err
		}
		plan.Hidden = used.Hidden
		for _, u := range used.Items {
			if u.Kind == "stack" {
				stackIDs = append(stackIDs, u.ID)
				continue
			}
			it := MoveItem{Kind: u.Kind, ID: u.ID, Name: u.Name, Detail: u.Detail, From: from.ID, FromName: from.Name, State: "ready", SameRemote: SameRemote(from.URL, target.URL)}
			if _, ok := moveKinds[u.Kind]; !ok {
				it.State, it.Reason = "blocked", "WeManageIt cannot move this kind"
			} else if !it.SameRemote {
				it.Reason = "Its paths and branch are not checked in " + target.Name
				if u.Kind == "webhook" {
					it.Reason = "Pushes must now arrive at " + target.Name + "'s webhook address"
				}
			}
			plan.Items = append(plan.Items, it)
		}
	}
	if len(stackIDs) > 500 {
		return plan, errors.New("Move at most 500 Stacks at once")
	}
	seen := map[string]bool{}
	for _, id := range stackIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		s, err := m.Stacks.WebhookTarget(ctx, id)
		if err != nil {
			plan.Items = append(plan.Items, MoveItem{Kind: "stack", ID: id, Name: id, State: "blocked", Reason: "Stack not found"})
			continue
		}
		if !reach("stack", id) {
			plan.Items = append(plan.Items, MoveItem{Kind: "stack", ID: id, Name: s.Name, State: "blocked", Reason: "You may not change this Stack"})
			continue
		}
		plan.Items = append(plan.Items, m.planStack(ctx, s, target, files, overrides[id]))
	}
	if !in.Apply {
		return plan, nil
	}
	plan.Applied = true
	sources := map[string]bool{}
	for i := range plan.Items {
		it := &plan.Items[i]
		if it.State != "ready" {
			continue
		}
		var err error
		if it.Kind == "stack" {
			branch := it.Branch
			if branch == target.Branch {
				branch = ""
			}
			err = m.Stacks.MoveRepository(ctx, it.ID, stacks.RepositoryMove{RepositoryID: target.ID, Branch: branch, RunDirectory: it.RunDirectory, KeepCommit: it.KeepsCommit})
		} else {
			err = m.moveUser(ctx, it.Kind, it.ID, it.From, target.ID)
		}
		if err != nil {
			it.State, it.Reason = "failed", err.Error()
			audit("git.repository.move", it.Kind+":"+it.ID, "failure")
			continue
		}
		it.State = "moved"
		sources[it.From] = true
		audit("git.repository.move", it.Kind+":"+it.ID, fmt.Sprintf("from %s to %s", it.FromName, target.Name))
	}
	for id := range sources {
		r, err := m.getRepo(ctx, id)
		if err != nil || r.EnvironmentID != "" {
			continue // A repository that deploys itself is still in use.
		}
		if u, err := m.RepositoryUsages(ctx, id, func(string, string) bool { return true }); err == nil && !u.Blocked() {
			plan.Unused = append(plan.Unused, Usage{Kind: "repository", ID: r.ID, Name: r.Name, Route: "#Git%20repositories"})
		}
	}
	slices.SortFunc(plan.Unused, func(a, b Usage) int { return strings.Compare(a.Name, b.Name) })
	return plan, nil
}

// moveUser points one non-Stack user of a repository at another.
func (m *Module) moveUser(ctx context.Context, kind, id, from, to string) error {
	table, ok := moveKinds[kind]
	if !ok {
		return errors.New("WeManageIt cannot move this kind")
	}
	extra := ""
	if kind == "resource-sync" {
		// A plan read from the old repository is planned again.
		extra = ",plan='',plan_commit='',plan_digest='',summary='{}',planned_at=NULL"
	}
	tag, err := m.DB.Exec(ctx, `UPDATE `+table+` SET repository_id=$2::uuid`+extra+` WHERE id::text=$1 AND repository_id::text=$3`, id, to, from)
	if err != nil {
		return errors.New("Could not save its repository")
	}
	if tag.RowsAffected() != 1 {
		return errors.New("It changed while moving it; preview again")
	}
	return nil
}

func (m *Module) repositoryMove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in MoveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if (in.From == "") == (len(in.Stacks) == 0) {
		platform.Error(w, 400, "Name a repository to move from, or the Stacks to move")
		return
	}
	reach := func(kind, id string) bool {
		if kind == "repository" {
			return platform.Reaching(r, "read")(kind, id)
		}
		return platform.Reaching(r, "write")(kind, id)
	}
	plan, err := m.PlanMove(r.Context(), in, reach, func(action, resource, outcome string) {
		platform.Audit(m.DB, r, action, resource, outcome)
	})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, plan)
}
