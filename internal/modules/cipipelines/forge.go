package cipipelines

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/git"
)

// States of a pipeline, a stage and a job. Pending is a stage or job that
// waits for the ones before it.
const (
	Running  = "running"
	Queued   = "queued"
	Waiting  = "waiting" // for a person
	Failed   = "failed"
	Passed   = "passed"
	Canceled = "canceled"
	Skipped  = "skipped"
	Pending  = "pending"
)

// Project is a repository of a connected Git account.
type Project struct {
	// Key names the project here: its account and its ID or path there.
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	Provider string    `json:"provider"`
	Account  string    `json:"account"`
	URL      string    `json:"url"`
	ActiveAt time.Time `json:"activeAt"`
}

// Stage is a stage of a GitLab pipeline, or a job of a workflow run.
type Stage struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// Pipeline is a GitLab pipeline or a workflow run.
type Pipeline struct {
	Project string `json:"project"`
	ID      int64  `json:"id"`
	// Number is what people see: the pipeline's ID on GitLab, the run's
	// number elsewhere.
	Number   int64  `json:"number"`
	Ref      string `json:"ref"`
	Title    string `json:"title"`
	Workflow string `json:"workflow"`
	By       string `json:"by"`
	State    string `json:"state"`
	URL      string `json:"url"`
	// Stages are empty when they were not read: for older pipelines.
	Stages     []Stage    `json:"stages"`
	CreatedAt  time.Time  `json:"createdAt"`
	StartedAt  *time.Time `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	// Seconds is how long it took, 0 while it is unfinished; Usual is the
	// median of the project's earlier ones that passed, 0 when unknown.
	Seconds int `json:"seconds"`
	Usual   int `json:"usual"`

	jobs []Job
}

func (p Pipeline) unfinished() bool {
	return p.State == Running || p.State == Queued || p.State == Waiting
}

// Job is one job of a pipeline.
type Job struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Stage string `json:"stage"`
	State string `json:"state"`
	URL   string `json:"url"`
	// Optional is a job that may fail, or be left out, without failing the
	// pipeline.
	Optional   bool       `json:"optional"`
	StartedAt  *time.Time `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`

	title, by string
}

// forge is what this module asks of a Git account; *git.Forge answers.
type forge interface {
	Call(ctx context.Context, method, path string, body, out any) error
	Tail(ctx context.Context, path string, most int) (string, bool, error)
}

// api is an account's server.
type api struct {
	forge
	account, name, provider string
	app                     bool
}

// maxProjects bounds the projects read of one account.
const maxProjects = 200

// projects lists what the account's token may see, the most recently active
// first.
func (a api) projects(ctx context.Context) ([]Project, error) {
	out := []Project{}
	add := func(id, name, link string, at time.Time) {
		out = append(out, Project{Key: a.account + ":" + id, Name: name, Provider: a.provider, Account: a.name, URL: link, ActiveAt: at})
	}
	for page := 1; len(out) < maxProjects; page++ {
		at, n := "per_page=50&page="+strconv.Itoa(page), 0
		if a.provider == "gitlab" {
			var list []struct {
				ID     int64     `json:"id"`
				Path   string    `json:"path_with_namespace"`
				URL    string    `json:"web_url"`
				Active time.Time `json:"last_activity_at"`
			}
			if err := a.Call(ctx, "GET", "/projects?membership=true&archived=false&simple=true&order_by=last_activity_at&sort=desc&"+at, nil, &list); err != nil {
				return nil, err
			}
			for _, p := range list {
				add(strconv.FormatInt(p.ID, 10), p.Path, p.URL, p.Active)
			}
			n = len(list)
		} else {
			type repo struct {
				Path     string    `json:"full_name"`
				URL      string    `json:"html_url"`
				Pushed   time.Time `json:"pushed_at"`
				Updated  time.Time `json:"updated_at"`
				Archived bool      `json:"archived"`
			}
			var list []repo
			var err error
			switch {
			case a.app:
				var in struct {
					Repositories []repo `json:"repositories"`
				}
				err = a.Call(ctx, "GET", "/installation/repositories?"+at, nil, &in)
				list = in.Repositories
			case a.provider == "gitea":
				err = a.Call(ctx, "GET", "/user/repos?limit=50&page="+strconv.Itoa(page), nil, &list)
			default:
				err = a.Call(ctx, "GET", "/user/repos?sort=pushed&"+at, nil, &list)
			}
			if err != nil {
				return nil, err
			}
			for _, p := range list {
				if !p.Archived && repoPath(p.Path) {
					when := p.Pushed
					if when.IsZero() {
						when = p.Updated
					}
					add(p.Path, p.Path, p.URL, when)
				}
			}
			n = len(list)
		}
		if n < 50 {
			break
		}
	}
	slices.SortStableFunc(out, func(x, y Project) int { return y.ActiveAt.Compare(x.ActiveAt) })
	return out, nil
}

// repoPath accepts owner/name and nothing that could lead elsewhere.
func repoPath(s string) bool {
	owner, name, ok := strings.Cut(s, "/")
	good := func(x string) bool {
		return x != "" && len(x) <= 100 && x != "." && x != ".." && strings.Trim(x, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-") == ""
	}
	return ok && good(owner) && good(name)
}

// at is the project's path in the API, or an error for a key that cannot be
// one.
func (a api) at(id string) (string, error) {
	if a.provider == "gitlab" {
		if _, err := strconv.ParseUint(id, 10, 63); err != nil {
			return "", errNoProject
		}
		return "/projects/" + id, nil
	}
	if !repoPath(id) {
		return "", errNoProject
	}
	return "/repos/" + id, nil
}

var errNoProject = errors.New("That project was not found")

// history is how many pipelines of a project are read, and detailed how many
// finished ones of the last day are read with their stages.
const (
	history  = 20
	detailed = 5
)

// pipelines reads a project's latest pipelines, newest first. known gives
// the jobs of a finished pipeline that was read before.
func (a api) pipelines(ctx context.Context, project string, now time.Time, known func(int64, time.Time) []Job, keep func(int64, time.Time, []Job)) ([]Pipeline, error) {
	_, id, _ := strings.Cut(project, ":")
	path, err := a.at(id)
	if err != nil {
		return nil, err
	}
	var out []Pipeline
	var updated []time.Time
	if a.provider == "gitlab" {
		var list []struct {
			ID      int64     `json:"id"`
			Ref     string    `json:"ref"`
			Status  string    `json:"status"`
			Name    *string   `json:"name"`
			URL     string    `json:"web_url"`
			Created time.Time `json:"created_at"`
			Updated time.Time `json:"updated_at"`
		}
		if err := a.Call(ctx, "GET", path+"/pipelines?per_page="+strconv.Itoa(history), nil, &list); err != nil {
			return nil, err
		}
		for _, p := range list {
			x := Pipeline{Project: project, ID: p.ID, Number: p.ID, Ref: gitlabRef(p.Ref), State: gitlabState(p.Status), URL: p.URL, CreatedAt: p.Created}
			if p.Name != nil {
				x.Title = *p.Name
			}
			if !x.unfinished() {
				x.FinishedAt = &p.Updated
			}
			out, updated = append(out, x), append(updated, p.Updated)
		}
	} else {
		var in struct {
			Runs []run `json:"workflow_runs"`
		}
		q := "per_page="
		if a.provider == "gitea" {
			q = "limit="
		}
		if err := a.Call(ctx, "GET", path+"/actions/runs?"+q+strconv.Itoa(history), nil, &in); err != nil {
			return nil, err
		}
		for _, r := range in.Runs {
			x := r.pipeline(project)
			out, updated = append(out, x), append(updated, r.last())
		}
	}
	fresh := 0
	for i := range out {
		p := &out[i]
		if !p.unfinished() {
			if i > 0 && (fresh >= detailed || now.Sub(p.CreatedAt) > 24*time.Hour) {
				p.time()
				continue
			}
			fresh++
			p.jobs = known(p.ID, updated[i])
		}
		if p.jobs == nil {
			if p.jobs, err = a.jobs(ctx, path, p.ID); err != nil {
				var limited *git.LimitedError
				if errors.As(err, &limited) || ctx.Err() != nil {
					return nil, err
				}
				// The pipeline still shows, without its stages.
				p.jobs = nil
			} else if !p.unfinished() {
				keep(p.ID, updated[i], p.jobs)
			}
		}
		p.tell(a.provider == "gitlab")
		p.time()
	}
	usual(out)
	return out, nil
}

// gitlabRef shortens the ref of a merge request's pipeline.
func gitlabRef(ref string) string {
	if rest, ok := strings.CutPrefix(ref, "refs/merge-requests/"); ok {
		n, _, _ := strings.Cut(rest, "/")
		return "!" + n
	}
	return ref
}

func gitlabState(s string) string {
	switch s {
	case "running", "canceling":
		return Running
	case "manual":
		return Waiting
	case "success":
		return Passed
	case "failed":
		return Failed
	case "canceled":
		return Canceled
	case "skipped":
		return Skipped
	}
	return Queued // created, waiting_for_resource, preparing, pending, scheduled
}

// run is a workflow run of GitHub or Gitea.
type run struct {
	ID         int64      `json:"id"`
	Number     int64      `json:"run_number"`
	Name       string     `json:"name"`
	Title      string     `json:"display_title"`
	Branch     string     `json:"head_branch"`
	Status     string     `json:"status"`
	Conclusion string     `json:"conclusion"`
	URL        string     `json:"html_url"`
	Created    time.Time  `json:"created_at"`
	Updated    time.Time  `json:"updated_at"`
	Started    *time.Time `json:"run_started_at"`
	// Gitea's names.
	StartedAt   *time.Time `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
	Actor       struct {
		Login string `json:"login"`
	} `json:"actor"`
	Trigger struct {
		Login string `json:"login"`
	} `json:"triggering_actor"`
}

// moment is t, or nil for the zero times Gitea sends.
func moment(t *time.Time) *time.Time {
	if t == nil || t.Year() < 2000 {
		return nil
	}
	return t
}

func (r run) last() time.Time {
	if t := moment(r.CompletedAt); t != nil {
		return *t
	}
	return r.Updated
}

func (r run) pipeline(project string) Pipeline {
	p := Pipeline{Project: project, ID: r.ID, Number: r.Number, Ref: r.Branch, Title: r.Title, Workflow: r.Name, By: cmp.Or(r.Trigger.Login, r.Actor.Login),
		State: runState(r.Status, r.Conclusion), URL: r.URL, CreatedAt: r.Created, StartedAt: moment(r.Started)}
	if p.StartedAt == nil {
		p.StartedAt = moment(r.StartedAt)
	}
	if p.CreatedAt.Year() < 2000 && p.StartedAt != nil {
		p.CreatedAt = *p.StartedAt
	}
	if p.State == Queued {
		p.StartedAt = nil
	}
	if last := r.last(); !p.unfinished() && last.Year() >= 2000 {
		p.FinishedAt = &last
	}
	return p
}

// runState reads the status and conclusion of a run or a job of GitHub, or
// Gitea, which may put the conclusion in the status.
func runState(status, conclusion string) string {
	if status != "completed" {
		conclusion = status
	}
	switch conclusion {
	case "success":
		return Passed
	case "failure", "timed_out", "startup_failure":
		return Failed
	case "cancelled", "canceled":
		return Canceled
	case "skipped", "neutral", "stale":
		return Skipped
	case "in_progress", "running":
		return Running
	case "waiting", "action_required":
		return Waiting
	}
	return Queued // queued, requested, pending
}

// gitlabJob is a job as GitLab lists it.
type gitlabJob struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Stage    string     `json:"stage"`
	Status   string     `json:"status"`
	Optional bool       `json:"allow_failure"`
	URL      string     `json:"web_url"`
	Started  *time.Time `json:"started_at"`
	Done     *time.Time `json:"finished_at"`
	User     *struct {
		Username string `json:"username"`
	} `json:"user"`
	Commit *struct {
		Title string `json:"title"`
	} `json:"commit"`
}

// jobs reads a pipeline's jobs, the ones tried again only once.
func (a api) jobs(ctx context.Context, path string, id int64) ([]Job, error) {
	n := strconv.FormatInt(id, 10)
	out := []Job{}
	if a.provider != "gitlab" {
		var in struct {
			Jobs []struct {
				ID         int64      `json:"id"`
				Name       string     `json:"name"`
				Status     string     `json:"status"`
				Conclusion string     `json:"conclusion"`
				URL        string     `json:"html_url"`
				Started    *time.Time `json:"started_at"`
				Done       *time.Time `json:"completed_at"`
			} `json:"jobs"`
		}
		if err := a.Call(ctx, "GET", path+"/actions/runs/"+n+"/jobs?per_page=100", nil, &in); err != nil {
			return nil, err
		}
		for _, j := range in.Jobs {
			x := Job{ID: j.ID, Name: j.Name, Stage: j.Name, State: runState(j.Status, j.Conclusion), URL: j.URL, StartedAt: moment(j.Started), FinishedAt: moment(j.Done)}
			if x.State == Queued || x.State == Waiting {
				x.StartedAt = nil
			}
			out = append(out, x)
		}
		return out, nil
	}
	var list []gitlabJob
	for page := 1; page <= 3; page++ {
		var part []gitlabJob
		if err := a.Call(ctx, "GET", path+"/pipelines/"+n+"/jobs?include_retried=true&per_page=100&page="+strconv.Itoa(page), nil, &part); err != nil {
			return nil, err
		}
		if list = append(list, part...); len(part) < 100 {
			break
		}
	}
	// The oldest first: GitLab makes the jobs in the order of the stages.
	// A job tried again keeps its first place.
	slices.SortFunc(list, func(x, y gitlabJob) int { return cmp.Compare(x.ID, y.ID) })
	for _, j := range list {
		x := Job{ID: j.ID, Name: j.Name, Stage: j.Stage, Optional: j.Optional, URL: j.URL, StartedAt: j.Started, FinishedAt: j.Done}
		switch j.Status {
		case "manual":
			x.State = Waiting
		case "created", "waiting_for_resource", "preparing", "scheduled":
			x.State = Pending
		default:
			x.State = gitlabState(j.Status)
		}
		if j.User != nil {
			x.by = j.User.Username
		}
		if j.Commit != nil {
			x.title = j.Commit.Title
		}
		if i := slices.IndexFunc(out, func(o Job) bool { return o.Name == x.Name }); i >= 0 {
			out[i] = x
		} else {
			out = append(out, x)
		}
	}
	return out, nil
}

// tell fills in what a pipeline's jobs say about it.
func (p *Pipeline) tell(gitlab bool) {
	if len(p.jobs) == 0 {
		return
	}
	if gitlab {
		p.By = p.jobs[0].by
		p.Title = cmp.Or(p.Title, p.jobs[0].title)
		var first, last *time.Time
		for _, j := range p.jobs {
			if j.StartedAt != nil && (first == nil || j.StartedAt.Before(*first)) {
				first = j.StartedAt
			}
			if j.FinishedAt != nil && (last == nil || j.FinishedAt.After(*last)) {
				last = j.FinishedAt
			}
		}
		p.StartedAt = first
		if !p.unfinished() && last != nil {
			p.FinishedAt = last
		}
	}
	p.Stages = stages(p.jobs)
}

// time sets how long a finished pipeline took.
func (p *Pipeline) time() {
	if p.unfinished() || p.FinishedAt == nil {
		return
	}
	from := p.CreatedAt
	if p.StartedAt != nil {
		from = *p.StartedAt
	}
	p.Seconds = max(0, int(p.FinishedAt.Sub(from).Seconds()))
}

// stages sums the jobs up by stage, in order.
func stages(jobs []Job) []Stage {
	out, in := []Stage{}, map[string][]Job{}
	for _, j := range jobs {
		if _, ok := in[j.Stage]; !ok {
			out = append(out, Stage{Name: j.Stage})
		}
		in[j.Stage] = append(in[j.Stage], j)
	}
	for i := range out {
		has := map[string]bool{}
		for _, j := range in[out[i].Name] {
			// What may fail or be left out does not decide.
			if j.Optional && (j.State == Failed || j.State == Waiting) {
				has[Skipped] = true
				continue
			}
			has[j.State] = true
		}
		state := Skipped
		begun := has[Passed]
		switch {
		case has[Failed]:
			state = Failed
		case has[Running]:
			state = Running
		case has[Canceled]:
			state = Canceled
		case has[Waiting]:
			state = Waiting
		case has[Queued] && !begun:
			state = Queued
		case has[Queued], has[Pending] && begun:
			state = Running
		case has[Pending]:
			state = Pending
		case has[Passed]:
			state = Passed
		}
		out[i].State = state
	}
	return out
}

// usual sets how long each pipeline usually takes: the median of the last
// ten of the same workflow that passed, of the same branch when there are
// three.
func usual(list []Pipeline) {
	for i := range list {
		var same, all []int
		for j, q := range list {
			if j == i || q.State != Passed || q.Seconds == 0 || q.Workflow != list[i].Workflow || len(all) >= 10 {
				continue
			}
			all = append(all, q.Seconds)
			if q.Ref == list[i].Ref {
				same = append(same, q.Seconds)
			}
		}
		if len(same) >= 3 {
			all = same
		}
		if len(all) > 0 {
			slices.Sort(all)
			list[i].Usual = all[len(all)/2]
		}
	}
}

// gate is a deployment of a run that waits for a review.
type gate struct {
	Environment struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"environment"`
	Can bool `json:"current_user_can_approve"`
}

// gates are the environments a GitHub run waits for.
func (a api) gates(ctx context.Context, path string, id int64) ([]gate, error) {
	var out []gate
	err := a.Call(ctx, "GET", path+"/actions/runs/"+strconv.FormatInt(id, 10)+"/pending_deployments", nil, &out)
	return out, err
}

// act asks the server to retry or cancel a pipeline, to start a job that
// waits for a person, or to approve a run's deployments.
func (a api) act(ctx context.Context, path, what string, id, job int64) error {
	n := strconv.FormatInt(id, 10)
	post := func(p string, body any) error {
		var out json.RawMessage
		err := a.Call(ctx, "POST", path+p, body, &out)
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			return nil // An answer without a body.
		}
		return err
	}
	switch a.provider + " " + what {
	case "gitlab retry", "gitlab cancel":
		return post("/pipelines/"+n+"/"+what, map[string]any{})
	case "gitlab approve":
		return post("/jobs/"+strconv.FormatInt(job, 10)+"/play", map[string]any{})
	case "github retry":
		return post("/actions/runs/"+n+"/rerun-failed-jobs", map[string]any{})
	case "github cancel":
		return post("/actions/runs/"+n+"/cancel", map[string]any{})
	case "gitea retry":
		return post("/actions/runs/"+n+"/rerun", map[string]any{})
	case "github approve":
		list, err := a.gates(ctx, path, id)
		if err != nil {
			return err
		}
		ids := []int64{}
		for _, g := range list {
			if g.Can {
				ids = append(ids, g.Environment.ID)
			}
		}
		if len(ids) == 0 {
			return errCannotApprove
		}
		return post("/actions/runs/"+n+"/pending_deployments", map[string]any{"environment_ids": ids, "state": "approved", "comment": "Approved in WeManageIt"})
	}
	return errUnsupported
}

var (
	errCannotApprove = errors.New("The account may not approve this run")
	errUnsupported   = errors.New("This Git server cannot do that from WeManageIt. Open the pipeline there")
)

// log is the path of a job's log.
func (a api) log(path string, job int64) string {
	n := strconv.FormatInt(job, 10)
	if a.provider == "gitlab" {
		return path + "/jobs/" + n + "/trace"
	}
	return path + "/actions/jobs/" + n + "/logs"
}
