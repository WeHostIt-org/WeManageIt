package gitops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/fleets"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/params"
)

// Step is one planned change, in apply order. Exported fields are what administrators review;
// the plan digest covers all of them, including digests of current and desired content.
type Step struct {
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Environment string   `json:"environment,omitempty"`
	Action      string   `json:"action"` // create, update, unchanged, delete, retain, release
	Deploy      bool     `json:"deploy"`
	Adopt       bool     `json:"adopt,omitempty"`
	After       []string `json:"after,omitempty"`
	Notes       []string `json:"notes,omitempty"`
	Diff        string   `json:"diff,omitempty"`
	Current     string   `json:"current,omitempty"`
	Desired     string   `json:"desired,omitempty"`
	// Policy is what the deployment breaks of the deploy policies. It is
	// not part of the digest: applying checks the policies again.
	Policy []PolicyNote `json:"policy,omitempty"`

	key     string
	envID   string
	repo    gitmodule.Repo
	repoID  string
	version int
	project string
	compose string
	source  string
	input   containers.CreateInput
	state   string

	connID string
	owner  string
	decl   map[string]any
	sync   *plugins.SyncKind
}

// PolicyNote is one deploy policy rule a step breaks: mode is warn,
// approve or block.
type PolicyNote struct {
	Mode    string `json:"mode"`
	Message string `json:"message"`
}

// DeployRules shows and checks the deploy policies for a plan's steps.
type DeployRules interface {
	StackNotes(ctx context.Context, environmentID string, d stacks.Deployment) []PolicyNote
	ContainerNotes(ctx context.Context, environmentID, name string, config map[string]any) []PolicyNote
	CheckStack(ctx context.Context, e environments.Environment, d stacks.Deployment, out io.Writer) error
	CheckContainer(ctx context.Context, e environments.Environment, name string, config map[string]any, out io.Writer) error
}

func (s Step) deployment() stacks.Deployment {
	return stacks.Deployment{Project: s.project, Files: []string{s.compose}, Variables: map[string]string{}}
}

// deploys reports whether applying a step starts something new.
func (s Step) deploys() bool {
	return (s.Kind == "stack" && s.Deploy || s.Kind == "deployment") && (s.Action == "create" || s.Action == "update")
}

func (m *Module) notePolicies(ctx context.Context, plan *Plan) {
	for i := range plan.Steps {
		s := &plan.Steps[i]
		if m.Rules == nil || !s.deploys() {
			continue
		}
		if s.Kind == "stack" {
			s.Policy = m.Rules.StackNotes(ctx, s.envID, s.deployment())
		} else if config, err := containers.BuildConfig(s.input); err == nil {
			s.Policy = m.Rules.ContainerNotes(ctx, s.envID, s.input.Name, config)
		}
	}
}

// checkPolicies runs the deploy policies for every step before the first
// one is applied, so a sync is not stopped halfway by the last of them.
// Each deployment is checked again when it runs.
func (m *Module) checkPolicies(ctx context.Context, plan *Plan, out io.Writer) error {
	refused := 0
	for _, s := range plan.Steps {
		if m.Rules == nil || !s.deploys() {
			continue
		}
		e, _, err := m.Environments.Get(ctx, s.envID)
		if err != nil {
			continue // Applying the step reports it.
		}
		if s.Kind == "stack" {
			err = m.Rules.CheckStack(ctx, e, s.deployment(), out)
		} else if config, buildErr := containers.BuildConfig(s.input); buildErr == nil {
			err = m.Rules.CheckContainer(ctx, e, s.input.Name, config, out)
		}
		if err != nil {
			refused++
			fmt.Fprintf(out, "%s %s on %s: %s\n", s.Kind, s.Name, s.Environment, err)
		}
	}
	if refused > 0 {
		return fmt.Errorf("The deploy policies hold %d of the changes. Nothing was applied", refused)
	}
	return nil
}

type SourceCommit struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
}
type Plan struct {
	Commit  string         `json:"commit"`
	Files   []string       `json:"files"`
	Sources []SourceCommit `json:"sources"`
	Steps   []Step         `json:"steps"`
	Summary map[string]int `json:"summary"`
	Digest  string         `json:"digest"`
}

// workspace holds the fetched trees a plan was computed from, so apply uses identical content.
type workspace struct {
	trees  map[string]Tree // "" is the sync repository; other keys are repository names
	repos  map[string]gitmodule.Repo
	synced map[string]bool
}

func (w *workspace) Close() {
	for _, t := range w.trees {
		t.Close()
	}
}

type environment struct{ ID, Name, Endpoint string }

// state is the current configuration the plan compares against.
type state struct {
	envs      map[string]environment // by name
	envNames  map[string]string      // id → name
	accounts  map[string]string      // name → id
	accNames  map[string]string      // id → name
	repos     map[string]gitmodule.Repo
	owned     map[string]owned
	desired   map[string]gitmodule.Repo // repositories declared in this plan
	declared  map[string]bool
	sync      Sync
	pins      map[string]string
	plan      *Plan
	workspace *workspace
	// pluginKinds are the tables installed plugins add, loaded once.
	pluginKinds map[string]plugins.SyncKind
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
func (m *Module) fetch(ctx context.Context, src gitmodule.Source, commit string) (Tree, error) {
	if m.open != nil {
		return m.open(ctx, src, commit)
	}
	return gitmodule.OpenTree(ctx, src.Repo, src.Credential, commit)
}

// build fetches definitions and compares them with current configuration. pins maps "" (the sync
// repository) and repository names to exact commits; apply passes the reviewed plan's commits.
func (m *Module) build(ctx context.Context, s Sync, pins map[string]string) (plan *Plan, ws *workspace, err error) {
	ws = &workspace{trees: map[string]Tree{}, repos: map[string]gitmodule.Repo{}, synced: map[string]bool{}}
	defer func() {
		if err != nil {
			ws.Close()
		}
	}()
	saved, err := m.Git.Repository(ctx, s.RepositoryID)
	if err != nil {
		return nil, ws, errors.New("The sync's Git repository is unavailable")
	}
	src, err := m.Git.Resolve(ctx, saved)
	if err != nil {
		return nil, ws, err
	}
	tree, err := m.fetch(ctx, src, pins[""])
	if err != nil {
		return nil, ws, err
	}
	ws.trees[""] = tree
	listed, err := tree.List(s.Path)
	if err != nil {
		return nil, ws, err
	}
	paths := []string{}
	for _, p := range listed {
		if strings.HasSuffix(p, ".toml") {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, ws, fmt.Errorf("No .toml files found at %s in %s", s.Path, saved.Name)
	}
	if len(paths) > maxFiles {
		return nil, ws, fmt.Errorf("A resource sync reads at most %d TOML files", maxFiles)
	}
	files := []File{}
	for _, p := range paths {
		content, err := tree.Read(p)
		if err != nil {
			return nil, ws, err
		}
		files = append(files, File{p, content})
	}
	doc, err := Parse(files)
	if err != nil {
		return nil, ws, err
	}
	order, err := doc.Order()
	if err != nil {
		return nil, ws, err
	}
	st := &state{envs: map[string]environment{}, envNames: map[string]string{}, accNames: map[string]string{}, desired: map[string]gitmodule.Repo{}, declared: map[string]bool{}, sync: s, pins: pins, workspace: ws}
	if err = m.load(ctx, st); err != nil {
		return nil, ws, err
	}
	plan = &Plan{Commit: tree.Commit(), Files: paths, Sources: []SourceCommit{}, Steps: []Step{}, Summary: map[string]int{}}
	st.plan = plan
	for _, n := range order {
		var step Step
		var steps []Step
		switch n.Kind {
		case "repository":
			step, err = m.planRepository(ctx, st, doc.Repositories[n.Index])
		case "deployment":
			step, err = m.planDeployment(st, doc.Deployments[n.Index])
		case "stack":
			if doc.Stacks[n.Index].Group != "" {
				steps, err = m.planGroupStack(ctx, st, doc.Stacks[n.Index])
			} else {
				step, err = m.planStack(ctx, st, doc.Stacks[n.Index])
			}
		default:
			step, err = m.planPlugin(ctx, st, doc.Plugins[n.Index])
		}
		if err != nil {
			return nil, ws, err
		}
		if steps == nil {
			steps = []Step{step}
		}
		for _, step := range steps {
			o, ok := st.owned[step.Kind+"|"+step.key]
			if ok && o.Sync != s.ID {
				return nil, ws, fmt.Errorf("%s %q is managed by another resource sync", step.Kind, step.Name)
			}
			if st.declared[step.Kind+"|"+step.key] {
				return nil, ws, fmt.Errorf("%s %q targets the same resource as another declaration", step.Kind, step.Name)
			}
			st.declared[step.Kind+"|"+step.key] = true
			if !ok && step.Action != "create" {
				step.Adopt = true
				step.Notes = append(step.Notes, "Adopts the existing "+step.Kind+" into this sync.")
			}
			step.After = n.After
			plan.Steps = append(plan.Steps, step)
		}
	}
	m.planOrphans(ctx, st)
	for _, step := range plan.Steps {
		plan.Summary[step.Action]++
	}
	b, _ := json.Marshal(struct {
		Commit  string
		Files   []string
		Sources []SourceCommit
		Steps   []Step
	}{plan.Commit, plan.Files, plan.Sources, plan.Steps})
	plan.Digest = digest(string(b))
	m.notePolicies(ctx, plan)
	return plan, ws, nil
}
func (m *Module) load(ctx context.Context, st *state) error {
	rows, err := m.DB.Query(ctx, `SELECT id,name,endpoint FROM environments`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var e environment
		if err = rows.Scan(&e.ID, &e.Name, &e.Endpoint); err != nil {
			rows.Close()
			return err
		}
		st.envs[e.Name] = e
		st.envNames[e.ID] = e.Name
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if st.accounts, err = m.Git.AccountIDs(ctx); err != nil {
		return err
	}
	for name, id := range st.accounts {
		st.accNames[id] = name
	}
	if st.repos, err = m.Git.RepositoriesByName(ctx); err != nil {
		return err
	}
	st.owned, err = m.ownership(ctx)
	return err
}
func (st *state) environment(kind, name, env string) (environment, error) {
	e, ok := st.envs[env]
	if !ok {
		return e, fmt.Errorf("%s %q: environment %q not found", kind, name, env)
	}
	return e, nil
}

// renderRepo is the reviewable canonical form of a repository configuration.
func (st *state) renderRepo(r gitmodule.Repo) string {
	account := "(public)"
	if r.AccountID != "" {
		account = st.accNames[r.AccountID]
	}
	lines := []string{"url = " + r.URL, "provider = " + r.Provider, "account = " + account, "branch = " + r.Branch}
	if r.Commit != "" {
		lines = append(lines, "commit = "+r.Commit)
	}
	if r.ComposePath != "" {
		lines = append(lines, "compose_path = "+r.ComposePath)
	}
	if r.EnvironmentID != "" {
		lines = append(lines, "environment = "+st.envNames[r.EnvironmentID], "project = "+r.Project)
	}
	lines = append(lines, fmt.Sprintf("webhook = %t", r.Webhook), fmt.Sprintf("auto_deploy = %t", r.AutoDeploy))
	if r.RepositoryFiles {
		lines = append(lines, "repository_files = true")
	}
	return strings.Join(lines, "\n") + "\n"
}
func (m *Module) planRepository(ctx context.Context, st *state, r RepositoryResource) (Step, error) {
	desired := gitmodule.Repo{Name: r.Name, URL: r.URL, Provider: r.Provider, Branch: r.Branch, Commit: r.Commit, ComposePath: r.ComposePath, Project: r.Project, Webhook: r.Webhook, AutoDeploy: r.AutoDeploy, RepositoryFiles: r.RepositoryFiles}
	if desired.Branch == "" {
		desired.Branch = "main"
	}
	if r.Account != "" {
		id, ok := st.accounts[r.Account]
		if !ok {
			return Step{}, fmt.Errorf("repository %q: Git account %q not found; add it under Git repositories → Accounts", r.Name, r.Account)
		}
		desired.AccountID = id
	}
	if r.Environment != "" {
		e, err := st.environment("repository", r.Name, r.Environment)
		if err != nil {
			return Step{}, err
		}
		desired.EnvironmentID = e.ID
	}
	desired, err := gitmodule.Normalize(desired)
	if err != nil {
		return Step{}, fmt.Errorf("repository %q: %s", r.Name, err)
	}
	if _, err = m.Git.Resolve(ctx, desired); err != nil {
		return Step{}, fmt.Errorf("repository %q: %s", r.Name, err)
	}
	st.desired[r.Name] = desired
	text := st.renderRepo(desired)
	step := Step{Kind: "repository", Name: r.Name, key: r.Name, repo: desired, Desired: digest(text)}
	current, ok := st.repos[r.Name]
	if !ok {
		step.Action = "create"
		step.Diff = lineDiff("", text)
	} else {
		step.repoID, step.version = current.ID, current.Version
		before := st.renderRepo(current)
		step.Current = digest(before)
		if before == text {
			step.Action = "unchanged"
		} else {
			step.Action = "update"
			step.Diff = lineDiff(before, text)
			step.Notes = append(step.Notes, "Saving clears the repository's last synced snapshot.")
		}
	}
	if desired.Webhook && step.Action != "unchanged" {
		step.Notes = append(step.Notes, "Generate the webhook secret from Git repositories after applying.")
	}
	return step, nil
}

// renderDeployment is the canonical, reviewable container definition.
func renderDeployment(in containers.CreateInput) string {
	b, _ := json.MarshalIndent(in, "", "  ")
	return string(b) + "\n"
}
func (m *Module) planDeployment(st *state, d DeploymentResource) (Step, error) {
	e, err := st.environment("deployment", d.Name, d.Environment)
	if err != nil {
		return Step{}, err
	}
	in := d.Input()
	text := renderDeployment(in)
	step := Step{Kind: "deployment", Name: d.Name, Environment: e.Name, key: e.ID + "/" + in.Name, envID: e.ID, input: in, state: text, Desired: digest(text)}
	o, ok := st.owned["deployment|"+step.key]
	switch {
	case !ok:
		step.Action = "create"
		step.Diff = lineDiff("", text)
		step.Notes = append(step.Notes, "Creates container "+in.Name+", or replaces an existing container with that name. A replaced container is kept stopped as a backup.")
	case o.Digest == step.Desired:
		step.Action = "unchanged"
		step.Current = o.Digest
	default:
		step.Action = "update"
		step.Current = o.Digest
		step.Diff = lineDiff(o.State, text)
		step.Notes = append(step.Notes, "Replaces container "+in.Name+"; the previous container is kept stopped as a backup. Volumes are preserved.")
	}
	step.Deploy = step.Action != "unchanged"
	return step, nil
}

// sourceTree fetches a repository supplying stack files once per plan.
func (m *Module) sourceTree(ctx context.Context, st *state, name string) (Tree, error) {
	if t, ok := st.workspace.trees[name]; ok && name != "" {
		return t, nil
	}
	repo, ok := st.desired[name]
	if !ok {
		if repo, ok = st.repos[name]; !ok {
			return nil, fmt.Errorf("repository %q is neither declared nor saved", name)
		}
	}
	src, err := m.Git.Resolve(ctx, repo)
	if err != nil {
		return nil, fmt.Errorf("repository %q: %s", name, err)
	}
	t, err := m.fetch(ctx, src, st.pins[name])
	if err != nil {
		return nil, fmt.Errorf("repository %q: %s", name, err)
	}
	st.workspace.trees[name] = t
	st.workspace.repos[name] = repo
	st.plan.Sources = append(st.plan.Sources, SourceCommit{name, t.Commit()})
	return t, nil
}
func (m *Module) planStack(ctx context.Context, st *state, s StackResource) (Step, error) {
	e, err := st.environment("stack", s.Name, s.Environment)
	if err != nil {
		return Step{}, err
	}
	return m.planStackOn(ctx, st, s, e, nil)
}

// planGroupStack plans a stack on every Docker environment of an
// environment or Edge group. Variables come from the sync repository's
// config_dir: groups/<group>.env, then devices/<environment>.env.
func (m *Module) planGroupStack(ctx context.Context, st *state, s StackResource) ([]Step, error) {
	var groupID string
	if err := m.DB.QueryRow(ctx, `SELECT id::text FROM fleet_groups WHERE name=$1`, s.Group).Scan(&groupID); err != nil {
		return nil, fmt.Errorf("stack %q: environment group %q not found", s.Name, s.Group)
	}
	rows, err := m.DB.Query(ctx, `SELECT e.name FROM `+fleets.MemberRows+` gm JOIN environments e ON e.id=gm.environment_id
 WHERE gm.group_id::text=$1 AND e.kind='docker' ORDER BY e.name`, groupID)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, name)
	}
	rows.Close()
	if len(names) == 0 {
		return nil, fmt.Errorf("stack %q: group %q has no Docker environments", s.Name, s.Group)
	}
	tree := st.workspace.trees[""]
	dir := strings.Trim(s.ConfigDir, "/")
	read := func(sub, name string) (map[string]string, error) {
		if dir == "" {
			return nil, nil
		}
		listed, err := tree.List(dir + "/" + sub)
		if err != nil {
			return nil, nil // the directory is optional
		}
		want := dir + "/" + sub + "/" + name + ".env"
		for _, p := range listed {
			if p != want {
				continue
			}
			text, err := tree.Read(p)
			if err != nil {
				return nil, err
			}
			vars, err := params.ParseEnv(text)
			if err != nil {
				return nil, fmt.Errorf("%s: %s", p, err)
			}
			return vars, nil
		}
		return nil, nil
	}
	groupVars, err := read("groups", s.Group)
	if err != nil {
		return nil, fmt.Errorf("stack %q: %s", s.Name, err)
	}
	steps := []Step{}
	for _, name := range names {
		e, err := st.environment("stack", s.Name, name)
		if err != nil {
			return nil, err
		}
		deviceVars, err := read("devices", name)
		if err != nil {
			return nil, fmt.Errorf("stack %q: %s", s.Name, err)
		}
		vars := params.Merge(map[string]string{"WMI_GROUP": s.Group, "WMI_ENVIRONMENT": name}, groupVars, deviceVars)
		step, err := m.planStackOn(ctx, st, s, e, vars)
		if err != nil {
			return nil, err
		}
		step.Notes = append(step.Notes, "Group "+s.Group+".")
		steps = append(steps, step)
	}
	return steps, nil
}

// planStackOn plans a stack on one environment. vars, for group stacks,
// are substituted into the Compose file first.
func (m *Module) planStackOn(ctx context.Context, st *state, s StackResource, e environment, vars map[string]string) (Step, error) {
	var err error
	project := s.ProjectName()
	content := s.Compose
	if s.File != "" {
		tree := st.workspace.trees[""]
		if s.Repository != "" {
			if tree, err = m.sourceTree(ctx, st, s.Repository); err != nil {
				return Step{}, fmt.Errorf("stack %q: %s", s.Name, err)
			}
		}
		if content, err = tree.Read(s.File); err != nil {
			return Step{}, fmt.Errorf("stack %q: %s", s.Name, err)
		}
	}
	if vars != nil {
		if content, _, err = params.Interpolate(content, vars, params.Options{Keep: true}); err != nil {
			return Step{}, fmt.Errorf("stack %q on %s: %s", s.Name, e.Name, err)
		}
	}
	if strings.TrimSpace(content) == "" || len(content) > 256*1024 {
		return Step{}, fmt.Errorf("stack %q: Compose definition must be non-empty and at most 256 KiB", s.Name)
	}
	step := Step{Kind: "stack", Name: s.Name, Environment: e.Name, key: e.ID + "/" + project, envID: e.ID, project: project, compose: content, source: s.Repository, Desired: digest(content)}
	if project != s.Name {
		step.Notes = append(step.Notes, "Compose project "+project+".")
	}
	current, found, err := m.Stacks.Saved(ctx, e.ID, project)
	if err != nil {
		return Step{}, err
	}
	switch {
	case !found:
		step.Action = "create"
		step.Diff = lineDiff("", content)
	case current == content:
		step.Action = "unchanged"
		step.Current = digest(current)
	default:
		step.Action = "update"
		step.Current = digest(current)
		step.Diff = lineDiff(current, content)
	}
	step.Deploy = (s.Deploy == nil || *s.Deploy) && step.Action != "unchanged"
	if step.Deploy {
		step.Notes = append(step.Notes, "Deploys with docker compose up -d --remove-orphans; services removed from the file are removed.")
	} else if step.Action != "unchanged" {
		step.Notes = append(step.Notes, "Saves the definition without deploying (deploy = false).")
	}
	return step, nil
}

// planOrphans handles resources this sync applied earlier that are no longer declared.
func (m *Module) planOrphans(ctx context.Context, st *state) {
	keys := []string{}
	for k, o := range st.owned {
		if o.Sync == st.sync.ID && !st.declared[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		o := st.owned[k]
		kind, key, _ := strings.Cut(k, "|")
		step := Step{Kind: kind, Name: o.Name, key: key, Current: o.Digest, Action: "retain"}
		envID, project, _ := strings.Cut(key, "/")
		if kind != "repository" {
			step.envID, step.project = envID, project
			step.Environment = st.envNames[envID]
		}
		exists := true
		switch kind {
		case "repository":
			r, ok := st.repos[key]
			exists = ok
			step.repoID = r.ID
		case "stack":
			_, found, err := m.Stacks.Saved(ctx, envID, project)
			exists = err != nil || found
		}
		switch {
		case !exists:
			step.Action = "release"
			step.Notes = []string{"Already removed outside this sync; its ownership record is cleared."}
		case !st.sync.Prune:
			step.Notes = []string{"No longer declared. It is kept; enable pruning to remove it from WeManageIt."}
		case kind == "repository":
			step.Action = "delete"
			step.Notes = []string{"Forgets the repository configuration. Deployed workloads are unaffected."}
		case kind == "stack":
			step.Action = "delete"
			step.Notes = []string{"Forgets the saved Compose definition. Running services are not torn down."}
		case !coreKinds[kind] && kind != "repository":
			// With pruning, a plugin declaration that left Git is released.
			m.releasePlugin(ctx, st, &step, envID, o.Name)
		default:
			step.Action = "release"
			step.Notes = []string{"Stops managing this container. The container itself is left in place."}
		}
		st.plan.Steps = append(st.plan.Steps, step)
	}
}
