package work

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

type fakeBranches struct{ made []string }

func (f *fakeBranches) Repositories(context.Context) ([]BranchRepository, error) {
	return []BranchRepository{{ID: "g1", Name: "Shop", Branch: "main"}, {ID: "g2", Name: "Secret", Branch: "main"}}, nil
}

func (f *fakeBranches) CreateBranch(_ context.Context, repo, name string) (string, error) {
	if name == "OPS-1-taken" {
		return "", errors.New("The repository already has a branch with that name")
	}
	f.made = append(f.made, repo+" "+name)
	return "https://git.example.com/shop/-/tree/" + name, nil
}

// TestCreateBranchForIssue (WMI-3945): people who may edit an issue make
// branches named after it, only in the repositories an instance
// administrator chose for the project.
func TestCreateBranchForIssue(t *testing.T) {
	h := newHarness(t)
	admin, lead, dev, reader := h.person("ada", "admin", ""), h.person("lena", "operator", ""), h.person("dan", "operator", ""), h.person("rita", "viewer", "")
	task := ""
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if x.Name == "Task" {
			task = x.ID
		}
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "tasks", LeadID: lead.id}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: dev.id, Permissions: []string{"browse", "create", "edit"}},
		{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}},
	}}, 200)
	h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: task, Summary: "Slow"}, 201)
	const branches, repos = "/api/work/issues/OPS-1/branches", "/api/work/projects/OPS/branch-repositories"

	// Without a Git server there is nothing to choose.
	if list := decode[[]BranchRepository](t, h.call(dev, "GET", branches, nil, 200)); len(list) != 0 {
		t.Fatalf("repositories %+v", list)
	}
	git := &fakeBranches{}
	h.m.Branches = git
	h.call(dev, "POST", branches, BranchInput{Repository: "g1", Name: "OPS-1-slow"}, 400)

	// Only an instance administrator chooses, from what there is.
	h.call(dev, "GET", repos, nil, 403)
	if x := decode[BranchRepositories](t, h.call(lead, "GET", repos, nil, 200)); len(x.Available) != 0 {
		t.Fatalf("a project administrator is shown %+v", x.Available)
	}
	h.call(lead, "PUT", repos, BranchRepositoriesInput{Repositories: []string{"g1"}}, 403)
	h.call(admin, "PUT", repos, BranchRepositoriesInput{Repositories: []string{"nope"}}, 400)
	if x := decode[BranchRepositories](t, h.call(admin, "PUT", repos, BranchRepositoriesInput{Repositories: []string{"g1", "g1"}}, 200)); len(x.Repositories) != 1 || len(x.Available) != 2 {
		t.Fatalf("chosen %+v", x)
	}

	h.call(reader, "GET", branches, nil, 403)
	h.call(reader, "POST", branches, BranchInput{Repository: "g1", Name: "OPS-1-slow"}, 403)
	h.call(dev, "POST", branches, BranchInput{Repository: "g2", Name: "OPS-1-slow"}, 400)
	for _, name := range []string{"main", "OPS-12-slow", "XOPS-1", ""} {
		h.call(dev, "POST", branches, BranchInput{Repository: "g1", Name: name}, 400)
	}
	if out := h.call(dev, "POST", branches, BranchInput{Repository: "g1", Name: "OPS-1-taken"}, 409); !bytes.Contains(out, []byte("already has")) {
		t.Fatalf("a branch that exists: %s", out)
	}
	if len(git.made) != 0 {
		t.Fatalf("made %v", git.made)
	}
	made := decode[Branch](t, h.call(dev, "POST", branches, BranchInput{Repository: "g1", Name: " fix/ops-1-slow "}, 201))
	if made.Name != "fix/ops-1-slow" || made.URL == "" || len(git.made) != 1 {
		t.Fatalf("branch %+v, %v", made, git.made)
	}
	if refs := decode[[]Ref](t, h.call(reader, "GET", "/api/work/issues/OPS-1/refs", nil, 200)); len(refs) != 1 || refs[0].Kind != "branch" || refs[0].URL != made.URL {
		t.Fatalf("references %+v", refs)
	}
}
