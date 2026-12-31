// Package cipipelines is the CI Pipelines page (docs/CI-PIPELINES.md): the
// pipelines of every project the connected Git accounts can see, on GitLab,
// GitHub, Gitea and Forgejo, in one view.
//
// Nothing about a pipeline is stored. Core asks the servers while somebody
// looks, and shares what it read between everyone who looks. Only which
// projects a person wants to see is kept.
package cipipelines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// ci_pipeline_preferences is tenant-owned.
const schema = `CREATE TABLE IF NOT EXISTS ci_pipeline_preferences(user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,value jsonb NOT NULL,updated_at timestamptz NOT NULL DEFAULT now());`

// Rights for people who are not administrators.
const (
	ReadRight   = "cipipelines.read"
	ManageRight = "cipipelines.manage"
)

// Module serves the page.
type Module struct {
	DB       *pgxpool.Pool
	HasRight func(ctx context.Context, userID, right string) bool
	// accounts and open reach the Git accounts (tests replace them).
	accounts func(ctx context.Context) ([]git.ForgeAccount, error)
	open     func(ctx context.Context, account string) (api, error)
	now      func() time.Time

	mu       sync.Mutex
	lists    map[string]*projectList
	projects map[string]*latest
	jobs     map[string]finished
}

// projectList is what was read of an account's projects.
type projectList struct {
	sync.Mutex
	at   time.Time
	list []Project
	err  error
}

// latest is what was read of a project's pipelines.
type latest struct {
	sync.Mutex
	at   time.Time
	list []Pipeline
	err  error
}

// finished are the jobs of a pipeline that ended, until it is tried again.
type finished struct {
	updated, at time.Time
	jobs        []Job
}

// New prepares the table.
func New(ctx context.Context, db *pgxpool.Pool, accounts *git.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.cipipelines.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, now: time.Now, lists: map[string]*projectList{}, projects: map[string]*latest{}, jobs: map[string]finished{}}
	if accounts != nil {
		m.accounts = accounts.ForgeAccounts
		m.open = func(ctx context.Context, id string) (api, error) {
			f, err := accounts.Forge(ctx, id)
			return api{forge: f, account: id, name: f.Name, provider: f.Provider, app: f.App}, err
		}
	}
	return m, nil
}

// Register adds the routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ci-pipelines", m.view)
	mux.HandleFunc("GET /api/ci-pipelines/projects", m.listProjects)
	mux.HandleFunc("PUT /api/ci-pipelines/preferences", m.savePreferences)
	mux.HandleFunc("GET /api/ci-pipelines/pipeline", m.detail)
	mux.HandleFunc("GET /api/ci-pipelines/log", m.jobLog)
	mux.HandleFunc("POST /api/ci-pipelines/{action}", m.act)
}

func (m *Module) may(w http.ResponseWriter, r *http.Request, rights ...string) bool {
	if m.holds(r, rights...) {
		return true
	}
	platform.Error(w, 403, "You need the CI pipelines permission. Ask an administrator")
	return false
}

func (m *Module) holds(r *http.Request, rights ...string) bool {
	u := platform.CurrentUser(r)
	return u.Role == "admin" || m.HasRight != nil && slices.ContainsFunc(rights, func(x string) bool { return m.HasRight(r.Context(), u.ID, x) })
}

// How long what was read holds: projects, a project with unfinished
// pipelines and a project at rest.
const (
	projectsFor = 5 * time.Minute
	busyFor     = 10 * time.Second
	restFor     = time.Minute
	// maxShown bounds the projects of one view, and atOnce the requests to
	// the servers.
	maxShown = 50
	atOnce   = 8
)

// Problem is an account or project that could not be read.
type Problem struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

// explain puts an error of a server into words.
func explain(err error) string {
	var status *git.StatusError
	var limited *git.LimitedError
	switch {
	case errors.As(err, &limited):
		return limited.Error()
	case errors.As(err, &status):
		switch status.Status {
		case 401:
			return "The server refused the account's token. It may have expired"
		case 403:
			return "The account's token may not do this. On GitLab it needs the api scope (read_api to look only), on GitHub access to Actions"
		case 404:
			return "The server does not have this, or the account's token may not see it"
		}
		return status.Error()
	case errors.Is(err, git.ErrNoAPI), errors.Is(err, errCannotApprove), errors.Is(err, errUnsupported), errors.Is(err, errNoProject):
		return err.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "The server did not answer in time"
	}
	return "The server could not be reached, or its answer could not be read"
}

// allProjects lists the projects of every account, the most recently active
// first. Accounts for something else (no token, or a server whose API is not
// known) are left out.
func (m *Module) allProjects(ctx context.Context) ([]Project, []Problem, error) {
	accounts, err := m.accounts(ctx)
	if err != nil {
		return nil, nil, err
	}
	lists := make([]*projectList, len(accounts))
	m.mu.Lock()
	for i, a := range accounts {
		if lists[i] = m.lists[a.ID]; lists[i] == nil {
			lists[i] = &projectList{}
			m.lists[a.ID] = lists[i]
		}
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for i, l := range lists {
		wg.Go(func() {
			l.Lock()
			defer l.Unlock()
			hold := projectsFor
			if l.err != nil {
				hold = restFor
			}
			if !l.at.IsZero() && m.now().Sub(l.at) < hold {
				return
			}
			// What is read serves the next person too, so it does not stop
			// with this request.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
			defer cancel()
			a, err := m.open(ctx, accounts[i].ID)
			var list []Project
			if err == nil {
				list, err = a.projects(ctx)
			}
			if err != nil && !errors.Is(err, git.ErrNoAPI) {
				slog.WarnContext(ctx, "CI pipelines: an account's projects could not be read", "account", accounts[i].Name, "error", err)
			}
			if err == nil || l.list == nil {
				l.list = list
			}
			l.at, l.err = m.now(), err
		})
	}
	wg.Wait()
	out, problems := []Project{}, []Problem{}
	for i, l := range lists {
		l.Lock()
		out = append(out, l.list...)
		if l.err != nil && !errors.Is(l.err, git.ErrNoAPI) {
			problems = append(problems, Problem{accounts[i].Name, explain(l.err)})
		}
		l.Unlock()
	}
	slices.SortStableFunc(out, func(x, y Project) int { return y.ActiveAt.Compare(x.ActiveAt) })
	return out, problems, nil
}

// read gives a project's pipelines, asking the server when what is known is
// too old. An error comes with the last list that was read.
func (m *Module) read(ctx context.Context, project string) ([]Pipeline, error) {
	m.mu.Lock()
	l := m.projects[project]
	if l == nil {
		l = &latest{}
		m.projects[project] = l
	}
	m.mu.Unlock()
	l.Lock()
	defer l.Unlock()
	hold := restFor
	if l.err == nil && slices.ContainsFunc(l.list, func(p Pipeline) bool { return p.State == Running || p.State == Queued }) {
		hold = busyFor
	}
	if !l.at.IsZero() && m.now().Sub(l.at) < hold {
		return l.list, l.err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
	defer cancel()
	account, _, _ := strings.Cut(project, ":")
	a, err := m.open(ctx, account)
	var list []Pipeline
	if err == nil {
		key := func(id int64) string { return project + "#" + strconv.FormatInt(id, 10) }
		list, err = a.pipelines(ctx, project, m.now(), func(id int64, at time.Time) []Job {
			m.mu.Lock()
			defer m.mu.Unlock()
			if f, ok := m.jobs[key(id)]; ok && f.updated.Equal(at) {
				return f.jobs
			}
			return nil
		}, func(id int64, at time.Time, jobs []Job) {
			m.mu.Lock()
			defer m.mu.Unlock()
			now := m.now()
			if len(m.jobs) > 2000 {
				for k, f := range m.jobs {
					if now.Sub(f.at) > time.Hour {
						delete(m.jobs, k)
					}
				}
			}
			m.jobs[key(id)] = finished{at, now, jobs}
		})
	}
	if err == nil {
		l.list = list
	}
	l.at, l.err = m.now(), err
	return l.list, err
}

// forget makes the next look at a project ask the server.
func (m *Module) forget(project string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.projects, project)
}

// Preferences are what a person chose for the page.
type Preferences struct {
	// Projects are the keys of the projects the page opens with.
	Projects []string `json:"projects"`
	// Layout is state (by what is happening) or project.
	Layout string `json:"layout"`
	// Names are the person's usernames on the Git servers. With Follow, a
	// project joins Projects when a pipeline in it was started by one.
	Names  []string `json:"names"`
	Follow bool     `json:"follow"`
}

var (
	projectKey = regexp.MustCompile(`^[0-9a-f-]{36}:[A-Za-z0-9._/-]{1,201}$`)
	forgeName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
)

func (p *Preferences) validate() error {
	slices.Sort(p.Projects)
	p.Projects = slices.Compact(p.Projects)
	if len(p.Projects) > maxShown {
		return fmt.Errorf("Choose at most %d projects", maxShown)
	}
	for _, k := range p.Projects {
		if !projectKey.MatchString(k) {
			return errors.New("A project is not one of the list")
		}
	}
	if p.Layout != "state" && p.Layout != "project" {
		return errors.New("The layout is state or project")
	}
	if len(p.Names) > 5 {
		return errors.New("Give at most five usernames")
	}
	for i, n := range p.Names {
		p.Names[i] = strings.TrimPrefix(strings.TrimSpace(n), "@")
		if !forgeName.MatchString(p.Names[i]) {
			return errors.New("A username has letters, digits, dots, dashes and underscores only")
		}
	}
	if p.Projects == nil {
		p.Projects = []string{}
	}
	if p.Names == nil {
		p.Names = []string{}
	}
	return nil
}

func (m *Module) preferences(ctx context.Context, user string) (Preferences, error) {
	p := Preferences{Projects: []string{}, Layout: "state", Names: []string{}}
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT value FROM ci_pipeline_preferences WHERE user_id=$1`, user).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(raw, &p); err != nil {
		return p, err
	}
	return p, p.validate()
}

func (m *Module) savePreferences(w http.ResponseWriter, r *http.Request) {
	if !m.may(w, r, ReadRight, ManageRight) {
		return
	}
	var in Preferences
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(in)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO ci_pipeline_preferences(user_id,value) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET value=EXCLUDED.value,updated_at=now()`, platform.CurrentUser(r).ID, raw); err != nil {
		platform.Error(w, 500, "Could not save your choice")
		return
	}
	platform.JSON(w, 200, in)
}

// View is the page.
type View struct {
	Projects []Project `json:"projects"`
	// Pipelines are the latest of each project, newest first.
	Pipelines []Pipeline `json:"pipelines"`
	Problems  []Problem  `json:"problems"`
	// Hidden counts the projects left out because there are too many.
	Hidden      int         `json:"hidden"`
	Preferences Preferences `json:"preferences"`
	// Manage is whether the person may retry, cancel and approve.
	Manage bool `json:"manage"`
	// Accounts counts the Git accounts there are.
	Accounts int       `json:"accounts"`
	At       time.Time `json:"at"`
}

func (m *Module) view(w http.ResponseWriter, r *http.Request) {
	if !m.may(w, r, ReadRight, ManageRight) {
		return
	}
	ctx, user := r.Context(), platform.CurrentUser(r).ID
	prefs, err := m.preferences(ctx, user)
	if err != nil {
		platform.Error(w, 500, "Could not load your choice of projects")
		return
	}
	all, problems, err := m.allProjects(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the Git accounts")
		return
	}
	accounts, err := m.accounts(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the Git accounts")
		return
	}
	out := View{Projects: []Project{}, Pipelines: []Pipeline{}, Problems: problems, Preferences: prefs, Manage: m.holds(r, ManageRight), Accounts: len(accounts), At: m.now()}
	mine := r.URL.Query().Get("scope") != "all" && len(prefs.Projects) > 0
	shown, extra := []Project{}, map[string]bool{}
	for _, p := range all {
		switch {
		case !mine || slices.Contains(prefs.Projects, p.Key):
			if len(shown) < maxShown+10 {
				shown = append(shown, p)
			}
		case prefs.Follow && len(prefs.Names) > 0 && len(extra) < 10:
			// Looked at only to see whether the person works there now.
			extra[p.Key] = true
			shown = append(shown, p)
		}
	}
	if !mine && len(shown) > maxShown {
		shown = shown[:maxShown]
		out.Hidden = len(all) - maxShown
	}
	lists, errs := make([][]Pipeline, len(shown)), make([]error, len(shown))
	var wg sync.WaitGroup
	slot := make(chan struct{}, atOnce)
	for i, p := range shown {
		wg.Go(func() {
			slot <- struct{}{}
			defer func() { <-slot }()
			lists[i], errs[i] = m.read(ctx, p.Key)
		})
	}
	wg.Wait()
	joined := false
	for i, p := range shown {
		if extra[p.Key] {
			if !slices.ContainsFunc(lists[i], func(x Pipeline) bool {
				return m.now().Sub(x.CreatedAt) < 24*time.Hour && slices.ContainsFunc(prefs.Names, func(n string) bool { return strings.EqualFold(n, x.By) })
			}) || len(out.Preferences.Projects) >= maxShown {
				continue
			}
			out.Preferences.Projects, joined = append(out.Preferences.Projects, p.Key), true
		}
		out.Projects = append(out.Projects, p)
		out.Pipelines = append(out.Pipelines, lists[i]...)
		// GitHub answers 404 for a repository without Actions; a project
		// that never had a pipeline is not a problem either.
		var status *git.StatusError
		if errs[i] != nil && !(errors.As(errs[i], &status) && status.Status == 404) {
			out.Problems = append(out.Problems, Problem{p.Name, explain(errs[i])})
		}
	}
	if joined {
		raw, _ := json.Marshal(out.Preferences)
		if _, err := m.DB.Exec(ctx, `UPDATE ci_pipeline_preferences SET value=$2,updated_at=now() WHERE user_id=$1 AND value->'follow'='true'`, user, raw); err != nil {
			slog.WarnContext(ctx, "CI pipelines: a project could not be added to a person's own", "error", err)
		}
	}
	slices.SortStableFunc(out.Pipelines, func(x, y Pipeline) int { return y.CreatedAt.Compare(x.CreatedAt) })
	platform.JSON(w, 200, out)
}

// ProjectList is what a person can choose from.
type ProjectList struct {
	Projects []Project `json:"projects"`
	Problems []Problem `json:"problems"`
}

func (m *Module) listProjects(w http.ResponseWriter, r *http.Request) {
	if !m.may(w, r, ReadRight, ManageRight) {
		return
	}
	list, problems, err := m.allProjects(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the Git accounts")
		return
	}
	platform.JSON(w, 200, ProjectList{list, problems})
}

// project opens a project's API: only one the page lists.
func (m *Module) project(ctx context.Context, key string) (Project, api, string, error) {
	all, _, err := m.allProjects(ctx)
	if err != nil {
		return Project{}, api{}, "", err
	}
	i := slices.IndexFunc(all, func(p Project) bool { return p.Key == key })
	if i < 0 {
		return Project{}, api{}, "", errNoProject
	}
	account, id, _ := strings.Cut(key, ":")
	a, err := m.open(ctx, account)
	if err != nil {
		return all[i], a, "", err
	}
	path, err := a.at(id)
	return all[i], a, path, err
}

func fail(w http.ResponseWriter, err error) {
	if errors.Is(err, errNoProject) {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.Error(w, 502, explain(err)+".")
}

// Detail is one pipeline with its jobs.
type Detail struct {
	Pipeline Pipeline `json:"pipeline"`
	Jobs     []Job    `json:"jobs"`
	// Gates are the environments a GitHub run waits for that the account
	// may approve.
	Gates []string `json:"gates"`
	// Can is what the person can do with it: retry, cancel and approve.
	Can []string `json:"can"`
}

// numberIn reads a positive number of the query.
func numberIn(r *http.Request, name string) int64 {
	n, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	if err != nil || n < 1 {
		return 0
	}
	return n
}

func (m *Module) detail(w http.ResponseWriter, r *http.Request) {
	if !m.may(w, r, ReadRight, ManageRight) {
		return
	}
	ctx, key, id := r.Context(), r.URL.Query().Get("project"), numberIn(r, "id")
	_, a, path, err := m.project(ctx, key)
	if err != nil {
		fail(w, err)
		return
	}
	list, err := m.read(ctx, key)
	i := slices.IndexFunc(list, func(p Pipeline) bool { return p.ID == id })
	if i < 0 {
		if err != nil {
			fail(w, err)
			return
		}
		platform.Error(w, 404, "That pipeline is not among the project's latest")
		return
	}
	out := Detail{Pipeline: list[i], Jobs: list[i].jobs, Gates: []string{}, Can: []string{}}
	if out.Jobs == nil {
		if out.Jobs, err = a.jobs(ctx, path, id); err != nil {
			fail(w, err)
			return
		}
		out.Pipeline.jobs = out.Jobs
		out.Pipeline.tell(a.provider == "gitlab")
	}
	if a.provider == "github" && out.Pipeline.State == Waiting {
		if list, err := a.gates(ctx, path, id); err == nil {
			for _, g := range list {
				if g.Can {
					out.Gates = append(out.Gates, g.Environment.Name)
				}
			}
		}
	}
	if m.holds(r, ManageRight) {
		out.Can = can(a.provider, out)
	}
	platform.JSON(w, 200, out)
}

// can is what may be asked of a pipeline as it is.
func can(provider string, d Detail) []string {
	out := []string{}
	p := d.Pipeline
	if p.State == Failed || p.State == Canceled && provider != "github" {
		out = append(out, "retry")
	}
	if p.unfinished() && provider != "gitea" {
		out = append(out, "cancel")
	}
	if len(d.Gates) > 0 || provider == "gitlab" && slices.ContainsFunc(d.Jobs, func(j Job) bool { return j.State == Waiting }) {
		out = append(out, "approve")
	}
	return out
}

// Log is the end of a job's log.
type Log struct {
	Text string `json:"text"`
	// Cut says that the log began earlier.
	Cut bool `json:"cut"`
}

const (
	logBytes = 48 << 10
	logLines = 300
)

var (
	// GitLab folds a log with section_start:<time>:<name> and escape codes.
	sections = regexp.MustCompile(`section_(?:start|end):\d+:[^\r\n]*?\r?(?:\x1b\[0K|$)`)
	escapes  = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07`)
	stamps   = regexp.MustCompile(`(?m)^\x{FEFF}?\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d+Z (?:\d\d[OE][ +]?)?`)
)

// clean leaves a log's words: no colors, folds or time stamps, and of a line
// written over itself only how it ended.
func clean(text string, cut bool) Log {
	text = strings.ToValidUTF8(text, "")
	text = stamps.ReplaceAllString(text, "")
	text = escapes.ReplaceAllString(sections.ReplaceAllString(text, ""), "")
	lines := strings.Split(strings.ReplaceAll(strings.TrimRight(text, "\r\n "), "\r\n", "\n"), "\n")
	if cut && len(lines) > 1 {
		lines = lines[1:] // Its beginning is missing.
	}
	if len(lines) > logLines {
		lines, cut = lines[len(lines)-logLines:], true
	}
	for i, l := range lines {
		l = strings.TrimRight(l, "\r")
		lines[i] = strings.Map(func(c rune) rune {
			if c < ' ' && c != '\t' {
				return -1
			}
			return c
		}, l[strings.LastIndexByte(l, '\r')+1:])
	}
	return Log{strings.Join(lines, "\n"), cut}
}

func (m *Module) jobLog(w http.ResponseWriter, r *http.Request) {
	if !m.may(w, r, ReadRight, ManageRight) {
		return
	}
	job := numberIn(r, "job")
	if job == 0 {
		platform.Error(w, 400, "Name the job")
		return
	}
	_, a, path, err := m.project(r.Context(), r.URL.Query().Get("project"))
	if err != nil {
		fail(w, err)
		return
	}
	text, cut, err := a.Tail(r.Context(), a.log(path, job), logBytes)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, clean(text, cut))
}

// Action names the pipeline to act on, and for approve on GitLab the job to
// start.
type Action struct {
	Project string `json:"project"`
	ID      int64  `json:"id"`
	Job     int64  `json:"job"`
}

func (m *Module) act(w http.ResponseWriter, r *http.Request) {
	what := r.PathValue("action")
	if what != "retry" && what != "cancel" && what != "approve" {
		platform.Error(w, 404, "Not found")
		return
	}
	if !m.may(w, r, ManageRight) {
		return
	}
	var in Action
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	p, a, path, err := m.project(ctx, in.Project)
	if err != nil {
		fail(w, err)
		return
	}
	if in.ID < 1 {
		platform.Error(w, 400, "Name the pipeline")
		return
	}
	resource := p.Name + " #" + strconv.FormatInt(in.ID, 10)
	if what == "approve" && a.provider == "gitlab" {
		// Only a job of this pipeline that waits for a person.
		jobs, err := a.jobs(ctx, path, in.ID)
		if err != nil {
			fail(w, err)
			return
		}
		i := slices.IndexFunc(jobs, func(j Job) bool { return j.ID == in.Job && j.State == Waiting })
		if i < 0 {
			platform.Error(w, 409, "That job does not wait for a person any more")
			return
		}
		resource += " " + jobs[i].Name
	}
	err = a.act(ctx, path, what, in.ID, in.Job)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "cipipelines."+what, resource, outcome)
	m.forget(in.Project)
	if err != nil {
		var status *git.StatusError
		if errors.As(err, &status) && status.Status == 409 {
			platform.Error(w, 409, "The pipeline has changed meanwhile. Look at it again")
			return
		}
		fail(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
