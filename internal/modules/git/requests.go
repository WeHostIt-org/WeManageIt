package git

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Merge and pull requests WeManageIt keeps up to date and may merge itself
// (update proposals): GitLab, GitHub, Gitea and Forgejo, with the
// repository's own account.

// Proposal is a change to keep on one branch and in one request.
type Proposal struct {
	Branch string
	// Base is the branch to merge into; the repository's own when empty.
	Base string
	// Replaces is the commit WeManageIt last put on Branch, or empty for a
	// new branch.
	Replaces    string
	Files       map[string][]byte
	Message     string
	Title       string
	Description string
	Labels      []string
	Reviewers   []string
	// Number is the open request to update, or 0 to open one.
	Number int
}

// Request states.
const (
	RequestOpen   = "open"
	RequestMerged = "merged"
	RequestClosed = "closed"
)

// Checks of a request's commit: what CI answered.
const (
	ChecksNone    = "none"
	ChecksPending = "pending"
	ChecksPassed  = "passed"
	ChecksFailed  = "failed"
)

// RequestStatus is a request as its provider has it now.
type RequestStatus struct {
	State string
	// Commit is the head of its branch; Merged is the merge commit.
	Commit string
	Merged string
	Checks string
	// Conflict is set when the provider says it cannot be merged as it is.
	Conflict bool
}

// requestAPI is a repository's API: base is the project's address in it.
type requestAPI struct {
	provider, base string
	header         map[string]string
	c              Credential
}

func apiFor(r Repo, c Credential) (requestAPI, error) {
	if c.Token == "" {
		return requestAPI{}, errors.New("The repository has no account with a token, so WeManageIt cannot propose changes to it")
	}
	host, path, err := repoPath(r)
	if err != nil {
		return requestAPI{}, err
	}
	a, set := requestAPI{provider: r.Provider, c: c}, strings.TrimRight(c.API, "/")
	switch r.Provider {
	case "gitlab":
		if set == "" {
			set = "https://" + host + "/api/v4"
		}
		a.base, a.header = set+"/projects/"+url.PathEscape(path), map[string]string{"PRIVATE-TOKEN": c.Token}
	case "github":
		a.base = githubAPI(c, r.URL) + "/repos/" + path
		a.header = map[string]string{"Authorization": "Bearer " + c.Token, "Accept": "application/vnd.github+json"}
	case "gitea", "forgejo":
		if set == "" {
			set = "https://" + host + "/api/v1"
		}
		a.base, a.header = set+"/repos/"+path, map[string]string{"Authorization": "token " + c.Token}
	default:
		return a, fmt.Errorf("WeManageIt opens merge requests on GitLab, GitHub, Gitea and Forgejo, not %s", r.Provider)
	}
	return a, nil
}

func (a requestAPI) call(ctx context.Context, method, path string, body, out any) error {
	return apiCall(ctx, a.c, method, a.base+path, a.header, body, out)
}

func (a requestAPI) request(number int) string {
	if a.provider == "gitlab" {
		return "/merge_requests/" + strconv.Itoa(number)
	}
	return "/pulls/" + strconv.Itoa(number)
}

// proposalRepo is a repository with its credential, at base's head: a
// repository pinned to a commit still takes proposals to its branch.
func (m *Module) proposalRepo(ctx context.Context, repoID, base string) (Repo, Credential, error) {
	r, c, err := m.Credentials(ctx, repoID)
	if err != nil {
		return r, c, err
	}
	if base != "" {
		if !ValidBranch(base) {
			return r, c, errors.New("Not a branch name")
		}
		r.Branch = base
	}
	r.Commit = ""
	return r, c, nil
}

// Snapshot opens the head of a repository's branch (its own when branch is
// empty) for reading. Close it.
func (m *Module) Snapshot(ctx context.Context, repoID, branch string) (*Tree, error) {
	r, c, err := m.proposalRepo(ctx, repoID, branch)
	if err != nil {
		return nil, err
	}
	return OpenTree(ctx, r, c, "")
}

// ProposeUpdate commits a proposal to its branch and opens its request, or
// updates the one it has. The request's number and address come back with
// the commit. A request that could not be opened leaves Number 0 and a
// note; labels and reviewers that could not be set only leave a note.
func (m *Module) ProposeUpdate(ctx context.Context, repoID string, p Proposal) (Change, int, error) {
	r, c, err := m.proposalRepo(ctx, repoID, p.Base)
	if err != nil {
		return Change{}, 0, err
	}
	a, err := apiFor(r, c)
	if err != nil {
		return Change{}, 0, err
	}
	out := Change{Branch: p.Branch}
	if p.Replaces == "" {
		out.Commit, err = CommitBranch(ctx, r, c, p.Branch, p.Files, p.Message, "WeManageIt", "")
	} else {
		out.Commit, err = ReplaceBranch(ctx, r, c, p.Branch, p.Replaces, p.Files, p.Message)
	}
	if err != nil {
		return Change{}, 0, err
	}
	if p.Number > 0 {
		body := map[string]any{"title": p.Title, "description": p.Description}
		method := "PUT"
		if a.provider != "gitlab" {
			method, body = "PATCH", map[string]any{"title": p.Title, "body": p.Description}
		}
		out.Request = true
		if err = a.call(ctx, method, a.request(p.Number), body, nil); err != nil {
			out.Note = "The request's text was not updated: " + err.Error()
		}
		return out, p.Number, nil
	}
	number, link, err := a.open(ctx, p.Branch, r.Branch, p.Title, p.Description)
	if err != nil {
		out.URL, out.Note = compareURL(r, p.Branch), "The branch was pushed, but no request was opened: "+err.Error()
		return out, 0, nil
	}
	out.URL, out.Request = link, true
	notes := []string{}
	if len(p.Labels) > 0 {
		if err := a.label(ctx, number, p.Labels); err != nil {
			notes = append(notes, "Labels were not set: "+err.Error())
		}
	}
	if len(p.Reviewers) > 0 {
		if err := a.review(ctx, number, p.Reviewers); err != nil {
			notes = append(notes, "Reviewers were not asked: "+err.Error())
		}
	}
	out.Note = strings.Join(notes, ". ")
	return out, number, nil
}

func (a requestAPI) open(ctx context.Context, branch, base, title, description string) (int, string, error) {
	var out struct {
		IID     int    `json:"iid"`
		Number  int    `json:"number"`
		WebURL  string `json:"web_url"`
		HTMLURL string `json:"html_url"`
	}
	var err error
	if a.provider == "gitlab" {
		err = a.call(ctx, "POST", "/merge_requests", map[string]any{"source_branch": branch, "target_branch": base, "title": title, "description": description, "remove_source_branch": true}, &out)
	} else {
		err = a.call(ctx, "POST", "/pulls", map[string]any{"title": title, "head": branch, "base": base, "body": description}, &out)
	}
	if err != nil {
		return 0, "", err
	}
	number, link := out.IID+out.Number, out.WebURL+out.HTMLURL
	if number <= 0 || !strings.HasPrefix(link, "https://") {
		return 0, "", errors.New("the provider did not return the request's address")
	}
	return number, link, nil
}

func (a requestAPI) label(ctx context.Context, number int, labels []string) error {
	switch a.provider {
	case "gitlab":
		return a.call(ctx, "PUT", a.request(number), map[string]any{"add_labels": strings.Join(labels, ",")}, nil)
	case "github":
		return a.call(ctx, "POST", "/issues/"+strconv.Itoa(number)+"/labels", map[string]any{"labels": labels}, nil)
	}
	// Gitea and Forgejo take the IDs of labels the repository has.
	var known []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := a.call(ctx, "GET", "/labels?limit=100", nil, &known); err != nil {
		return err
	}
	ids := []int64{}
	for _, l := range known {
		if slices.Contains(labels, l.Name) {
			ids = append(ids, l.ID)
		}
	}
	if len(ids) == 0 {
		return errors.New("the repository has no labels of these names")
	}
	return a.call(ctx, "POST", "/issues/"+strconv.Itoa(number)+"/labels", map[string]any{"labels": ids}, nil)
}

var providerUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)

// ValidProviderUser reports whether name can be a user name at a provider.
func ValidProviderUser(name string) bool { return providerUser.MatchString(name) }

func (a requestAPI) review(ctx context.Context, number int, names []string) error {
	if a.provider != "gitlab" {
		return a.call(ctx, "POST", a.request(number)+"/requested_reviewers", map[string]any{"reviewers": names}, nil)
	}
	// GitLab takes user IDs.
	ids := []int64{}
	root := a.base[:strings.LastIndex(a.base, "/projects/")]
	for _, name := range names {
		var found []struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		}
		if err := apiCall(ctx, a.c, "GET", root+"/users?username="+url.QueryEscape(name), a.header, nil, &found); err != nil {
			return err
		}
		for _, u := range found {
			if strings.EqualFold(u.Username, name) {
				ids = append(ids, u.ID)
			}
		}
	}
	if len(ids) == 0 {
		return errors.New("GitLab has no users of these names")
	}
	return a.call(ctx, "PUT", a.request(number), map[string]any{"reviewer_ids": ids}, nil)
}

// RequestStatus reads a request and its commit's checks.
func (m *Module) RequestStatus(ctx context.Context, repoID string, number int) (RequestStatus, error) {
	r, c, err := m.proposalRepo(ctx, repoID, "")
	if err != nil {
		return RequestStatus{}, err
	}
	a, err := apiFor(r, c)
	if err != nil {
		return RequestStatus{}, err
	}
	return a.status(ctx, number)
}

func (a requestAPI) status(ctx context.Context, number int) (RequestStatus, error) {
	var in struct {
		State          string `json:"state"`
		SHA            string `json:"sha"`
		MergeCommit    string `json:"merge_commit_sha"`
		SquashCommit   string `json:"squash_commit_sha"`
		Conflicts      bool   `json:"has_conflicts"`
		Merged         bool   `json:"merged"`
		Mergeable      *bool  `json:"mergeable"`
		MergeableState string `json:"mergeable_state"`
		Head           struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Pipeline *struct {
			Status string `json:"status"`
			SHA    string `json:"sha"`
		} `json:"head_pipeline"`
	}
	if err := a.call(ctx, "GET", a.request(number), nil, &in); err != nil {
		return RequestStatus{}, err
	}
	out := RequestStatus{State: RequestOpen, Commit: in.SHA + in.Head.SHA, Checks: ChecksNone, Conflict: in.Conflicts}
	switch {
	case in.Merged || in.State == "merged":
		out.State, out.Merged = RequestMerged, in.MergeCommit
		if out.Merged == "" {
			out.Merged = in.SquashCommit
		}
	case in.State == "closed":
		out.State = RequestClosed
	}
	if out.State != RequestOpen {
		return out, nil
	}
	if !fullSHA.MatchString(out.Commit) {
		return out, errors.New("the provider did not return the request's commit")
	}
	if a.provider == "gitlab" {
		if in.Pipeline != nil && (in.Pipeline.SHA == "" || in.Pipeline.SHA == out.Commit) {
			out.Checks = checkState(in.Pipeline.Status)
		}
		return out, nil
	}
	out.Conflict = in.Mergeable != nil && !*in.Mergeable && (a.provider != "github" || in.MergeableState == "dirty")
	return out, a.checks(ctx, &out)
}

// checks joins a commit's statuses with GitHub's check runs. A provider
// that cannot be asked counts as pending, never as passed.
func (a requestAPI) checks(ctx context.Context, out *RequestStatus) error {
	states := []string{}
	var combined struct {
		State string `json:"state"`
		Total int    `json:"total_count"`
	}
	if err := a.call(ctx, "GET", "/commits/"+out.Commit+"/status", nil, &combined); err != nil {
		out.Checks = ChecksPending
		return fmt.Errorf("could not read the checks: %w", err)
	}
	if combined.Total > 0 {
		states = append(states, checkState(combined.State))
	}
	if a.provider == "github" {
		var runs struct {
			Total int `json:"total_count"`
			Runs  []struct {
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"check_runs"`
		}
		if err := a.call(ctx, "GET", "/commits/"+out.Commit+"/check-runs?per_page=100", nil, &runs); err != nil {
			out.Checks = ChecksPending
			return fmt.Errorf("could not read the checks: %w", err)
		}
		for _, r := range runs.Runs {
			if r.Status != "completed" {
				states = append(states, ChecksPending)
				continue
			}
			states = append(states, checkState(r.Conclusion))
		}
		if runs.Total > len(runs.Runs) {
			states = append(states, ChecksPending)
		}
	}
	for _, s := range []string{ChecksFailed, ChecksPending, ChecksPassed} {
		if slices.Contains(states, s) {
			out.Checks = s
			return nil
		}
	}
	return nil
}

// checkState reads the words providers use. An unknown one is pending.
func checkState(s string) string {
	switch strings.ToLower(s) {
	case "success", "neutral", "skipped":
		return ChecksPassed
	case "failed", "failure", "error", "canceled", "cancelled", "timed_out", "action_required", "startup_failure", "stale", "warning":
		return ChecksFailed
	}
	return ChecksPending
}

// Merge merges a request, only while its branch is still at commit.
func (m *Module) Merge(ctx context.Context, repoID string, number int, commit string) error {
	r, c, err := m.proposalRepo(ctx, repoID, "")
	if err != nil {
		return err
	}
	a, err := apiFor(r, c)
	if err != nil {
		return err
	}
	if !fullSHA.MatchString(commit) {
		return errors.New("Not a commit")
	}
	switch a.provider {
	case "gitlab":
		return a.call(ctx, "PUT", a.request(number)+"/merge", map[string]any{"sha": commit, "should_remove_source_branch": true}, nil)
	case "github":
		var out struct {
			Merged bool `json:"merged"`
		}
		if err = a.call(ctx, "PUT", a.request(number)+"/merge", map[string]any{"sha": commit}, &out); err == nil && !out.Merged {
			err = errors.New("the provider did not merge the request")
		}
		return err
	}
	return a.call(ctx, "POST", a.request(number)+"/merge", map[string]any{"Do": "merge", "head_commit_id": commit, "delete_branch_after_merge": true}, nil)
}

// CloseRequest closes a request without merging it.
func (m *Module) CloseRequest(ctx context.Context, repoID string, number int) error {
	r, c, err := m.proposalRepo(ctx, repoID, "")
	if err != nil {
		return err
	}
	a, err := apiFor(r, c)
	if err != nil {
		return err
	}
	if a.provider == "gitlab" {
		return a.call(ctx, "PUT", a.request(number), map[string]any{"state_event": "close"}, nil)
	}
	return a.call(ctx, "PATCH", a.request(number), map[string]any{"state": "closed"}, nil)
}
