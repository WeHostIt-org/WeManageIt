package git

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Change is a change proposed to a repository: a branch with one commit,
// and the merge or pull request asking to merge it into the repository's
// branch. Request is false when no request could be opened; URL then
// links to where one can be opened by hand.
type Change struct {
	Branch  string `json:"branch"`
	Commit  string `json:"commit"`
	URL     string `json:"url"`
	Request bool   `json:"request"`
	Note    string `json:"note,omitempty"`
}

// Propose commits files on a new branch of a repository and opens a merge
// request (GitLab) or pull request (GitHub, Gitea, Forgejo) for it. Nothing
// is committed to the repository's own branch.
func (m *Module) Propose(ctx context.Context, repoID, branch string, files map[string][]byte, title, description string) (Change, error) {
	r, c, err := m.Credentials(ctx, repoID)
	if err != nil {
		return Change{}, err
	}
	if c.Token == "" {
		return Change{}, errors.New("The repository has no account with a token, so WeManageIt cannot push a branch to it")
	}
	commit, err := CommitBranch(ctx, r, c, branch, files, title+"\n\n"+description, "WeManageIt", "")
	if err != nil {
		return Change{}, err
	}
	out := Change{Branch: branch, Commit: commit}
	link, err := OpenRequest(ctx, r, c, branch, title, description)
	if err != nil {
		out.URL, out.Note = compareURL(r, branch), "The branch was pushed, but no request was opened: "+err.Error()
		return out, nil
	}
	out.URL, out.Request = link, true
	return out, nil
}

// repoPath splits a repository's https URL into its host and path.
func repoPath(r Repo) (string, string, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", "", errors.New("Merge requests need an https repository URL")
	}
	return u.Host, strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git"), nil
}

// OpenRequest opens a merge or pull request from branch into the
// repository's branch, and returns its address.
func OpenRequest(ctx context.Context, r Repo, c Credential, branch, title, description string) (string, error) {
	host, path, err := repoPath(r)
	if err != nil {
		return "", err
	}
	var out struct {
		WebURL  string `json:"web_url"`
		HTMLURL string `json:"html_url"`
	}
	switch r.Provider {
	case "gitlab":
		api := strings.TrimRight(c.API, "/")
		if api == "" {
			api = "https://" + host + "/api/v4"
		}
		err = apiCall(ctx, c, "POST", api+"/projects/"+url.PathEscape(path)+"/merge_requests", map[string]string{"PRIVATE-TOKEN": c.Token},
			map[string]any{"source_branch": branch, "target_branch": r.Branch, "title": title, "description": description, "remove_source_branch": true}, &out)
	case "github":
		err = apiCall(ctx, c, "POST", githubAPI(c, r.URL)+"/repos/"+path+"/pulls", map[string]string{"Authorization": "Bearer " + c.Token, "Accept": "application/vnd.github+json"},
			map[string]any{"title": title, "head": branch, "base": r.Branch, "body": description}, &out)
	case "gitea", "forgejo":
		api := strings.TrimRight(c.API, "/")
		if api == "" {
			api = "https://" + host + "/api/v1"
		}
		err = apiCall(ctx, c, "POST", api+"/repos/"+path+"/pulls", map[string]string{"Authorization": "token " + c.Token},
			map[string]any{"title": title, "head": branch, "base": r.Branch, "body": description}, &out)
	default:
		return "", fmt.Errorf("WeManageIt opens merge requests on GitLab, GitHub, Gitea and Forgejo, not %s", r.Provider)
	}
	if err != nil {
		return "", err
	}
	if link := out.WebURL + out.HTMLURL; strings.HasPrefix(link, "https://") {
		return link, nil
	}
	return "", errors.New("the provider did not return the request's address")
}

// compareURL links to where a branch's request can be opened by hand.
func compareURL(r Repo, branch string) string {
	host, path, err := repoPath(r)
	if err != nil {
		return r.URL
	}
	if r.Provider == "gitlab" {
		return "https://" + host + "/" + path + "/-/merge_requests/new?merge_request%5Bsource_branch%5D=" + url.QueryEscape(branch)
	}
	return "https://" + host + "/" + path + "/compare/" + url.PathEscape(r.Branch) + "..." + url.PathEscape(branch)
}
