package git

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

// ErrBranchExists says a branch to make is there already.
var ErrBranchExists = errors.New("The repository already has a branch with that name")

// CreateBranch makes an empty branch at the head of a repository's own
// branch, through the provider's API with the repository's account, and
// answers the branch's page. Nothing is cloned or committed.
func (m *Module) CreateBranch(ctx context.Context, repoID, name string) (string, error) {
	r, c, err := m.Credentials(ctx, repoID)
	if err != nil {
		return "", err
	}
	return createBranch(ctx, r, c, name)
}

func createBranch(ctx context.Context, r Repo, c Credential, name string) (string, error) {
	if !ValidBranch(name) {
		return "", errors.New("Not a branch name")
	}
	if c.Token == "" {
		return "", errors.New("The repository has no account with a token, so WeManageIt cannot make a branch in it")
	}
	a, err := apiFor(r, c)
	if err != nil {
		return "", err
	}
	host, path, err := repoPath(r)
	if err != nil {
		return "", err
	}
	page := "https://" + host + "/" + path
	// Providers answer a name in use in different ways, so look first. A
	// failed look says nothing: making the branch then answers why.
	look, tree := "/branches/"+name, "/src/branch/"
	switch a.provider {
	case "gitlab":
		look, tree = "/repository/branches/"+url.PathEscape(name), "/-/tree/"
	case "github":
		tree = "/tree/"
	}
	if a.call(ctx, "GET", look, nil, nil) == nil {
		return "", ErrBranchExists
	}
	switch a.provider {
	case "gitlab":
		err = a.call(ctx, "POST", "/repository/branches", map[string]any{"branch": name, "ref": r.Branch}, nil)
	case "github":
		var head struct {
			Object struct {
				SHA string `json:"sha"`
			} `json:"object"`
		}
		if err = a.call(ctx, "GET", "/git/ref/heads/"+r.Branch, nil, &head); err != nil {
			break
		}
		if !fullSHA.MatchString(head.Object.SHA) {
			err = errors.New("the provider did not name the commit to start from")
			break
		}
		err = a.call(ctx, "POST", "/git/refs", map[string]any{"ref": "refs/heads/" + name, "sha": head.Object.SHA}, nil)
	default:
		err = a.call(ctx, "POST", "/branches", map[string]any{"new_branch_name": name, "old_branch_name": r.Branch}, nil)
	}
	if err != nil {
		return "", err
	}
	parts := strings.Split(name, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return page + tree + strings.Join(parts, "/"), nil
}
