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
	// Request is where it is and what it would merge.
	Request Request
}

// Request identifies a merge request by what it does, not only by its
// number: whoever may edit one can point it at another branch.
type Request struct {
	Number int `json:"number"`
	// Project is the provider's ID of the project it merges into, and
	// SourceProject of the one its branch is in.
	Project       string `json:"project"`
	SourceProject string `json:"sourceProject"`
	Source        string `json:"source"`
	Target        string `json:"target"`
}

// Differs says how now is not the request it was, in a few words, or
// returns an empty string.
func (was Request) Differs(now Request) string {
	switch {
	case was.Project == "" || was.Source == "" || was.Target == "" || now.Project == "" || now.Source == "" || now.Target == "":
		return "the provider did not say which branches it merges"
	case was.Project != now.Project:
		return "it belongs to another project"
	case was.Target != now.Target:
		return "it merges into " + shown(now.Target) + ", not " + shown(was.Target)
	case now.SourceProject != was.SourceProject:
		return "its branch comes from another project"
	case was.Source != now.Source:
		return "it merges the branch " + shown(now.Source) + ", not " + shown(was.Source)
	}
	return ""
}

// Landed is Differs for a request that was merged: where it went. Its
// branch is gone by then, and some providers name it no more.
func (was Request) Landed(now Request) string {
	now.Source, now.SourceProject = was.Source, was.SourceProject
	return was.Differs(now)
}

// shown is a branch name a provider sent, fit for a message.
func shown(branch string) string {
	if !ValidBranch(branch) {
		return "another branch"
	}
	return branch
}

// ErrRequestChanged refuses to merge a request that is not the one that was
// opened.
var ErrRequestChanged = errors.New("The request was changed at the provider")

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
// updates the one it has. The request and its address come back with the
// commit. A request that could not be opened leaves Number 0 and a note;
// labels and reviewers that could not be set only leave a note.
func (m *Module) ProposeUpdate(ctx context.Context, repoID string, p Proposal) (Change, Request, error) {
	r, c, err := m.proposalRepo(ctx, repoID, p.Base)
	if err != nil {
		return Change{}, Request{}, err
	}
	a, err := apiFor(r, c)
	if err != nil {
		return Change{}, Request{}, err
	}
	out := Change{Branch: p.Branch}
	if p.Replaces == "" {
		out.Commit, err = CommitBranch(ctx, r, c, p.Branch, p.Files, p.Message, "WeManageIt", "")
	} else {
		out.Commit, err = ReplaceBranch(ctx, r, c, p.Branch, p.Replaces, p.Files, p.Message)
	}
	if err != nil {
		return Change{}, Request{}, err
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
		return out, Request{Number: p.Number}, nil
	}
	req, link, err := a.open(ctx, p.Branch, r.Branch, p.Title, p.Description)
	if err != nil {
		out.URL, out.Note = compareURL(r, p.Branch), "The branch was pushed, but no request was opened: "+err.Error()
		return out, Request{}, nil
	}
	out.URL, out.Request = link, true
	notes := []string{}
	if len(p.Labels) > 0 {
		if err := a.label(ctx, req.Number, p.Labels); err != nil {
			notes = append(notes, "Labels were not set: "+err.Error())
		}
	}
	if len(p.Reviewers) > 0 {
		if err := a.review(ctx, req.Number, p.Reviewers); err != nil {
			notes = append(notes, "Reviewers were not asked: "+err.Error())
		}
	}
	out.Note = strings.Join(notes, ". ")
	return out, req, nil
}

// requestBody is a request as providers answer it: GitLab's fields, then
// those of GitHub, Gitea and Forgejo.
type requestBody struct {
	IID           int    `json:"iid"`
	WebURL        string `json:"web_url"`
	SourceBranch  string `json:"source_branch"`
	TargetBranch  string `json:"target_branch"`
	ProjectID     int64  `json:"project_id"`
	SourceProject int64  `json:"source_project_id"`
	TargetProject int64  `json:"target_project_id"`

	Number  int         `json:"number"`
	HTMLURL string      `json:"html_url"`
	Head    requestSide `json:"head"`
	Base    requestSide `json:"base"`
}

type requestSide struct {
	SHA  string `json:"sha"`
	Ref  string `json:"ref"`
	Repo *struct {
		ID int64 `json:"id"`
	} `json:"repo"`
}

func (b requestBody) request(provider string) Request {
	id := func(n int64) string {
		if n <= 0 {
			return ""
		}
		return strconv.FormatInt(n, 10)
	}
	if provider == "gitlab" {
		target := b.TargetProject
		if target == 0 {
			target = b.ProjectID
		}
		return Request{Number: b.IID, Project: id(target), SourceProject: id(b.SourceProject), Source: b.SourceBranch, Target: b.TargetBranch}
	}
	r := Request{Number: b.Number, Source: b.Head.Ref, Target: b.Base.Ref}
	if b.Base.Repo != nil {
		r.Project = id(b.Base.Repo.ID)
	}
	// A deleted fork leaves no repository: another project than the base.
	if b.Head.Repo != nil {
		r.SourceProject = id(b.Head.Repo.ID)
	}
	return r
}

// project is the ID of the repository's own project at its provider.
func (a requestAPI) project(ctx context.Context) (string, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	if err := a.call(ctx, "GET", "", nil, &out); err != nil {
		return "", err
	}
	if out.ID <= 0 {
		return "", errors.New("the provider did not return the project")
	}
	return strconv.FormatInt(out.ID, 10), nil
}

// open opens a request and checks that the provider opened what was asked,
// in the repository's own project.
func (a requestAPI) open(ctx context.Context, branch, base, title, description string) (Request, string, error) {
	project, err := a.project(ctx)
	if err != nil {
		return Request{}, "", err
	}
	var out requestBody
	if a.provider == "gitlab" {
		err = a.call(ctx, "POST", "/merge_requests", map[string]any{"source_branch": branch, "target_branch": base, "title": title, "description": description, "remove_source_branch": true}, &out)
	} else {
		err = a.call(ctx, "POST", "/pulls", map[string]any{"title": title, "head": branch, "base": base, "body": description}, &out)
	}
	if err != nil {
		return Request{}, "", err
	}
	got, link := out.request(a.provider), out.WebURL+out.HTMLURL
	if got.Number <= 0 || !strings.HasPrefix(link, "https://") {
		return Request{}, "", errors.New("the provider did not return the request's address")
	}
	if why := (Request{Project: project, SourceProject: project, Source: branch, Target: base}).Differs(got); why != "" {
		return Request{}, "", errors.New("the provider opened another request than asked: " + why)
	}
	return got, link, nil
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
		requestBody
		State          string `json:"state"`
		SHA            string `json:"sha"`
		MergeCommit    string `json:"merge_commit_sha"`
		SquashCommit   string `json:"squash_commit_sha"`
		Conflicts      bool   `json:"has_conflicts"`
		Merged         bool   `json:"merged"`
		Mergeable      *bool  `json:"mergeable"`
		MergeableState string `json:"mergeable_state"`
		Pipeline       *struct {
			Status string `json:"status"`
			SHA    string `json:"sha"`
		} `json:"head_pipeline"`
	}
	if err := a.call(ctx, "GET", a.request(number), nil, &in); err != nil {
		return RequestStatus{}, err
	}
	out := RequestStatus{State: RequestOpen, Commit: in.SHA + in.Head.SHA, Checks: ChecksNone, Conflict: in.Conflicts, Request: in.request(a.provider)}
	switch {
	case in.Merged || in.State == "merged":
		out.State, out.Merged = RequestMerged, in.MergeCommit
		if out.Merged == "" {
			out.Merged = in.SquashCommit
		}
	case in.State == "closed":
		out.State = RequestClosed
	}
	if out.Request.Number != number {
		return RequestStatus{}, errors.New("the provider answered with another request")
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

// Merge merges a request, only while it is still the one that was opened
// (was) and its branch is still at commit. Providers check the commit
// themselves but not where the request leads, so that is read right before
// the merge and again after it: a request pointed elsewhere in between is
// reported as changed (ErrRequestChanged), with merged set.
func (m *Module) Merge(ctx context.Context, repoID string, was Request, commit string) (merged bool, err error) {
	r, c, err := m.proposalRepo(ctx, repoID, "")
	if err != nil {
		return false, err
	}
	a, err := apiFor(r, c)
	if err != nil {
		return false, err
	}
	return a.merge(ctx, was, commit)
}

func (a requestAPI) merge(ctx context.Context, was Request, commit string) (bool, error) {
	if !fullSHA.MatchString(commit) {
		return false, errors.New("Not a commit")
	}
	st, err := a.status(ctx, was.Number)
	if err != nil {
		return false, err
	}
	if why := was.Differs(st.Request); why != "" {
		return false, fmt.Errorf("%w: %s", ErrRequestChanged, why)
	}
	if st.State != RequestOpen || st.Commit != commit {
		return false, errors.New("the request is not open at the commit that was reviewed")
	}
	path := a.request(was.Number) + "/merge"
	switch a.provider {
	case "gitlab":
		err = a.call(ctx, "PUT", path, map[string]any{"sha": commit, "should_remove_source_branch": true}, nil)
	case "github":
		var out struct {
			Merged bool `json:"merged"`
		}
		if err = a.call(ctx, "PUT", path, map[string]any{"sha": commit}, &out); err == nil && !out.Merged {
			err = errors.New("the provider did not merge the request")
		}
	default:
		err = a.call(ctx, "POST", path, map[string]any{"Do": "merge", "head_commit_id": commit, "delete_branch_after_merge": true}, nil)
	}
	if err != nil {
		return false, err
	}
	if st, err := a.status(ctx, was.Number); err == nil {
		if why := was.Landed(st.Request); why != "" {
			return true, fmt.Errorf("%w while it was merged: %s", ErrRequestChanged, why)
		}
	}
	return true, nil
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
