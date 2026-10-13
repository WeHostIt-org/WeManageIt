package fleets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/params"
	"wemanageit/internal/platform"
)

const deploymentSchema = `CREATE TABLE fleet_deployments(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,description text NOT NULL DEFAULT '',project text NOT NULL,
 group_ids uuid[] NOT NULL DEFAULT '{}',environment_ids uuid[] NOT NULL DEFAULT '{}',
 source text NOT NULL DEFAULT 'inline' CHECK(source IN ('inline','git')),compose text NOT NULL DEFAULT '',
 repository_id uuid REFERENCES git_repositories(id) ON DELETE RESTRICT,file text NOT NULL DEFAULT '',config_dir text NOT NULL DEFAULT '',
 variables text NOT NULL DEFAULT '',auto_reconcile boolean NOT NULL DEFAULT false,commit text NOT NULL DEFAULT '',reconciled_at timestamptz,
 owner_id uuid REFERENCES users(id) ON DELETE SET NULL,
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE TABLE fleet_deployment_targets(deployment_id uuid NOT NULL REFERENCES fleet_deployments(id) ON DELETE CASCADE,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,job_id uuid,digest text NOT NULL DEFAULT '',commit text NOT NULL DEFAULT '',
 deployed_at timestamptz,deployed_by text NOT NULL DEFAULT '',PRIMARY KEY(deployment_id,environment_id));`

// Deployment puts one Compose definition on every targeted environment.
type Deployment struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Description    string            `json:"description"`
	Project        string            `json:"project"`
	GroupIDs       []string          `json:"groupIds"`
	EnvironmentIDs []string          `json:"environmentIds"`
	Source         string            `json:"source"`
	Compose        string            `json:"compose"`
	RepositoryID   string            `json:"repositoryId"`
	File           string            `json:"file"`
	ConfigDir      string            `json:"configDir"`
	Variables      map[string]string `json:"variables"`
	AutoReconcile  bool              `json:"autoReconcile"`
	Commit         string            `json:"commit"`
	ReconciledAt   *time.Time        `json:"reconciledAt"`
	Version        int               `json:"version"`
	UpdatedAt      time.Time         `json:"updatedAt"`
	UpdatedBy      string            `json:"updatedBy"`
	Targets        []Target          `json:"targets"`
}

// Target is a deployment's state on one environment.
type Target struct {
	EnvironmentID string     `json:"environmentId"`
	Environment   string     `json:"environment"`
	JobID         string     `json:"jobId,omitempty"`
	State         string     `json:"state"`
	Digest        string     `json:"digest"`
	Commit        string     `json:"commit,omitempty"`
	DeployedAt    *time.Time `json:"deployedAt"`
	DeployedBy    string     `json:"deployedBy,omitempty"`
}

// PlanTarget is what deploying would do on one environment.
type PlanTarget struct {
	EnvironmentID string    `json:"environmentId"`
	Environment   string    `json:"environment"`
	Action        string    `json:"action"` // create, update, unchanged, blocked
	Digest        string    `json:"digest"`
	Missing       []string  `json:"missing"`
	Findings      []Finding `json:"findings"`
	Problem       string    `json:"problem,omitempty"`
	Diff          string    `json:"diff,omitempty"`
	definition    string
	edge          bool
}

// FleetPlan is a deployment's per-environment plan.
type FleetPlan struct {
	Commit  string         `json:"commit,omitempty"`
	Targets []PlanTarget   `json:"targets"`
	Summary map[string]int `json:"summary"`
}

var (
	deploymentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,79}$`)
	relPath        = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,300}$`)
)

func (m *Module) registerDeployments(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fleets/deployments", m.listDeployments)
	mux.HandleFunc("POST /api/fleets/deployments", m.saveDeployment)
	mux.HandleFunc("PUT /api/fleets/deployments/{id}", m.saveDeployment)
	mux.HandleFunc("DELETE /api/fleets/deployments/{id}", m.removeDeployment)
	mux.HandleFunc("GET /api/fleets/deployments/{id}/plan", m.planDeployment)
	mux.HandleFunc("POST /api/fleets/deployments/{id}/deploy", m.deployDeployment)
}

func digestOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (in *Deployment) normalize() error {
	in.Name, in.Description, in.Project = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), strings.TrimSpace(in.Project)
	in.File, in.ConfigDir = strings.Trim(strings.TrimSpace(in.File), "/"), strings.Trim(strings.TrimSpace(in.ConfigDir), "/")
	in.GroupIDs, in.EnvironmentIDs = unique(in.GroupIDs), unique(in.EnvironmentIDs)
	if in.Source == "" {
		in.Source = "inline"
	}
	if in.Variables == nil {
		in.Variables = map[string]string{}
	}
	switch {
	case !deploymentName.MatchString(in.Name):
		return errors.New("Use a name of 1–80 letters, digits, spaces, dots, dashes or underscores")
	case !stacks.ValidProject(in.Project):
		return errors.New("Use a lowercase Compose project name: letters, digits, dashes and underscores")
	case len(in.Description) > 500:
		return errors.New("Keep the description under 500 characters")
	case len(in.GroupIDs)+len(in.EnvironmentIDs) == 0:
		return errors.New("Target at least one group or environment")
	case len(in.GroupIDs) > 50 || len(in.EnvironmentIDs) > 1000:
		return errors.New("Target at most 50 groups and 1,000 environments")
	}
	switch in.Source {
	case "inline":
		if strings.TrimSpace(in.Compose) == "" || len(in.Compose) > 256<<10 {
			return errors.New("Enter a Compose definition of up to 256 KiB")
		}
		in.RepositoryID, in.File, in.ConfigDir = "", "", ""
	case "git":
		if in.RepositoryID == "" || !relPath.MatchString(in.File) || strings.Contains(in.File, "..") {
			return errors.New("Choose a repository and the Compose file's path in it")
		}
		if in.ConfigDir != "" && (!relPath.MatchString(in.ConfigDir) || strings.Contains(in.ConfigDir, "..")) {
			return errors.New("Enter the configuration directory as a path in the repository")
		}
		in.Compose = ""
	default:
		return errors.New("Deploy an inline definition or one from Git")
	}
	return params.Validate(in.Variables)
}

func (m *Module) loadDeployments(ctx context.Context, where string, args ...any) ([]Deployment, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,project,group_ids::text[],environment_ids::text[],source,compose,coalesce(repository_id::text,''),file,config_dir,variables,auto_reconcile,commit,reconciled_at,version,updated_at,updated_by
 FROM fleet_deployments `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	out := []Deployment{}
	sealed := [][2]string{}
	for rows.Next() {
		var d Deployment
		var compose, vars string
		if err = rows.Scan(&d.ID, &d.Name, &d.Description, &d.Project, &d.GroupIDs, &d.EnvironmentIDs, &d.Source, &compose, &d.RepositoryID, &d.File, &d.ConfigDir, &vars, &d.AutoReconcile, &d.Commit, &d.ReconciledAt, &d.Version, &d.UpdatedAt, &d.UpdatedBy); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, d)
		sealed = append(sealed, [2]string{compose, vars})
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		d := &out[i]
		if sealed[i][0] != "" {
			if d.Compose, err = m.Vault.Open(sealed[i][0]); err != nil {
				return nil, errors.New("Could not decrypt a fleet deployment")
			}
		}
		if d.Variables, err = m.openVariables(sealed[i][1]); err != nil {
			return nil, err
		}
		if d.Targets, err = m.targets(ctx, d.ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (m *Module) targets(ctx context.Context, id string) ([]Target, error) {
	rows, err := m.DB.Query(ctx, `SELECT t.environment_id::text,e.name,coalesce(t.job_id::text,''),coalesce(j.state,''),t.digest,t.commit,t.deployed_at,t.deployed_by
 FROM fleet_deployment_targets t JOIN environments e ON e.id=t.environment_id LEFT JOIN jobs j ON j.id=t.job_id WHERE t.deployment_id::text=$1 ORDER BY e.name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Target{}
	for rows.Next() {
		var t Target
		if err = rows.Scan(&t.EnvironmentID, &t.Environment, &t.JobID, &t.State, &t.Digest, &t.Commit, &t.DeployedAt, &t.DeployedBy); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// canOperate reports whether a person may run something on every one of the
// environments: administrators always, others through operator group access.
func (m *Module) canOperate(ctx context.Context, u platform.User, members []Member) (bool, error) {
	envs, all, err := m.Accessible(ctx, u, "operator")
	if err != nil || all {
		return all, err
	}
	for _, mb := range members {
		if !envs[mb.ID] {
			return false, nil
		}
	}
	return len(members) > 0, nil
}

func (m *Module) listDeployments(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	envs, all, err := m.Accessible(r.Context(), u, "viewer")
	if err != nil {
		platform.Error(w, 500, "Could not load fleet deployments")
		return
	}
	list, err := m.loadDeployments(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load fleet deployments")
		return
	}
	if all {
		platform.JSON(w, 200, list)
		return
	}
	// Others see the deployments on environments they can access, without
	// variables, which can hold credentials.
	out := []Deployment{}
	for _, d := range list {
		members, err := m.Members(r.Context(), d.GroupIDs, d.EnvironmentIDs)
		if err != nil {
			platform.Error(w, 500, "Could not load fleet deployments")
			return
		}
		visible := false
		for _, mb := range members {
			visible = visible || envs[mb.ID]
		}
		if visible {
			d.Variables, d.Compose = map[string]string{}, ""
			out = append(out, d)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveDeployment(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Deployment
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.checkTargets(r.Context(), in.GroupIDs, in.EnvironmentIDs); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Source == "git" {
		if _, err := m.Git.Repository(r.Context(), in.RepositoryID); err != nil {
			platform.Error(w, 400, "The Git repository is unavailable")
			return
		}
	}
	compose := ""
	if in.Compose != "" {
		compose = m.Vault.Seal(in.Compose)
	}
	var repo any
	if in.RepositoryID != "" {
		repo = in.RepositoryID
	}
	id, u := r.PathValue("id"), platform.CurrentUser(r)
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO fleet_deployments(id,name,description,project,group_ids,environment_ids,source,compose,repository_id,file,config_dir,variables,auto_reconcile,updated_by,owner_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, id, in.Name, in.Description, in.Project, in.GroupIDs, in.EnvironmentIDs, in.Source, compose, repo, in.File, in.ConfigDir, m.sealVariables(in.Variables), in.AutoReconcile, u.Username, u.ID)
	} else {
		var n int64
		tag, e := m.DB.Exec(r.Context(), `UPDATE fleet_deployments SET name=$2,description=$3,project=$4,group_ids=$5,environment_ids=$6,source=$7,compose=$8,repository_id=$9,file=$10,config_dir=$11,variables=$12,auto_reconcile=$13,updated_by=$14,owner_id=$16,updated_at=now(),version=version+1
 WHERE id::text=$1 AND version=$15`, id, in.Name, in.Description, in.Project, in.GroupIDs, in.EnvironmentIDs, in.Source, compose, repo, in.File, in.ConfigDir, m.sealVariables(in.Variables), in.AutoReconcile, u.Username, in.Version, u.ID)
		if e == nil {
			n = tag.RowsAffected()
		}
		err = e
		if err == nil && n == 0 {
			platform.Error(w, 409, "The deployment changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save the deployment. Check that its name is unique.")
		return
	}
	platform.Audit(m.DB, r, "fleet.deployment.save", id, "success")
	list, err := m.loadDeployments(r.Context(), "WHERE id::text=$1", id)
	if err != nil || len(list) == 0 {
		platform.Error(w, 500, "Could not load the deployment")
		return
	}
	platform.JSON(w, 200, list[0])
}

func (m *Module) checkTargets(ctx context.Context, groups, envs []string) error {
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM fleet_groups WHERE id::text=ANY($1)`, groups).Scan(&n); err != nil || n != len(groups) {
		return errors.New("One of the chosen groups no longer exists")
	}
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM environments WHERE id::text=ANY($1) AND kind='docker'`, envs).Scan(&n); err != nil || n != len(envs) {
		return errors.New("Choose Docker environments; one of them is missing or a Kubernetes cluster")
	}
	return nil
}

// removeDeployment forgets a deployment. Saved stacks and running services
// on the environments stay as they are unless teardown is requested.
func (m *Module) removeDeployment(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM fleet_deployments WHERE id::text=$1`, id)
	if err != nil {
		platform.Error(w, 500, "Could not remove the deployment")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Deployment not found")
		return
	}
	platform.Audit(m.DB, r, "fleet.deployment.remove", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// source fetches a Git deployment's Compose file and configuration
// directory at a commit ("" is the branch head).
type source struct {
	commit  string
	compose string
	// files maps configuration file paths relative to the directory to
	// their content.
	files map[string]string
}

func (m *Module) fetchSource(ctx context.Context, d Deployment, commit string) (source, error) {
	if d.Source != "git" {
		return source{compose: d.Compose}, nil
	}
	repo, err := m.Git.Repository(ctx, d.RepositoryID)
	if err != nil {
		return source{}, errors.New("The Git repository is unavailable")
	}
	src, err := m.Git.Resolve(ctx, repo)
	if err != nil {
		return source{}, err
	}
	var tree Tree
	if m.openTree != nil {
		tree, err = m.openTree(ctx, src, commit)
	} else {
		var t *gitmodule.Tree
		t, err = gitmodule.OpenTree(ctx, src.Repo, src.Credential, commit)
		if err == nil {
			tree = t
		}
	}
	if err != nil {
		return source{}, err
	}
	defer tree.Close()
	out := source{commit: tree.Commit(), files: map[string]string{}}
	if out.compose, err = tree.Read(d.File); err != nil {
		return source{}, fmt.Errorf("Could not read %s: %w", d.File, err)
	}
	if d.ConfigDir != "" {
		for _, sub := range []string{"groups", "devices"} {
			names, err := tree.List(path.Join(d.ConfigDir, sub))
			if err != nil {
				continue // the directory is optional
			}
			for _, name := range names {
				if !strings.HasSuffix(name, ".env") {
					continue
				}
				text, err := tree.Read(name)
				if err != nil {
					return source{}, fmt.Errorf("Could not read %s: %w", name, err)
				}
				out.files[strings.TrimPrefix(name, d.ConfigDir+"/")] = text
			}
		}
	}
	return out, nil
}

// Render produces one environment's Compose definition. Variables layer, the
// later winning: the deployment's own, built-in values, each targeted group
// the environment belongs to (its saved variables, then its Git file
// groups/<group>.env), then the environment's saved device variables and its
// Git file devices/<environment>.env.
func (m *Module) render(ctx context.Context, d Deployment, src source, env Member, groups []Group) (string, []string, error) {
	vars := params.Merge(d.Variables, map[string]string{"WMI_ENVIRONMENT": env.Name, "WMI_ENVIRONMENT_ID": env.ID, "WMI_DEPLOYMENT": d.Name})
	names := []string{}
	for _, g := range groups {
		if !contains(d.GroupIDs, g.ID) || !memberOf(g, env.ID) {
			continue
		}
		names = append(names, g.Name)
		vars = params.Merge(vars, g.Variables)
		if text, ok := src.files["groups/"+g.Name+".env"]; ok {
			file, err := params.ParseEnv(text)
			if err != nil {
				return "", nil, fmt.Errorf("groups/%s.env: %w", g.Name, err)
			}
			vars = params.Merge(vars, file)
		}
	}
	vars["WMI_GROUPS"] = strings.Join(names, ",")
	device, err := m.device(ctx, env.ID)
	if err != nil {
		return "", nil, err
	}
	vars = params.Merge(vars, device)
	if text, ok := src.files["devices/"+env.Name+".env"]; ok {
		file, err := params.ParseEnv(text)
		if err != nil {
			return "", nil, fmt.Errorf("devices/%s.env: %w", env.Name, err)
		}
		vars = params.Merge(vars, file)
	}
	out, missing, err := params.Interpolate(src.compose, vars, params.Options{Keep: true})
	return out, missing, err
}

func memberOf(g Group, env string) bool {
	for _, mb := range g.Members {
		if mb.ID == env {
			return true
		}
	}
	return false
}

// plan renders the deployment for every target and compares it with the
// saved stacks.
func (m *Module) plan(ctx context.Context, d Deployment, commit string) (FleetPlan, error) {
	plan := FleetPlan{Targets: []PlanTarget{}, Summary: map[string]int{}}
	src, err := m.fetchSource(ctx, d, commit)
	if err != nil {
		return plan, err
	}
	plan.Commit = src.commit
	members, err := m.Members(ctx, d.GroupIDs, d.EnvironmentIDs)
	if err != nil {
		return plan, err
	}
	groups, err := m.loadGroups(ctx, "")
	if err != nil {
		return plan, err
	}
	claimed, err := m.claimedProjects(ctx, d)
	if err != nil {
		return plan, err
	}
	for _, env := range members {
		t := PlanTarget{EnvironmentID: env.ID, Environment: env.Name, Missing: []string{}, Findings: []Finding{}, edge: env.Edge}
		switch {
		case env.Kind != "docker":
			t.Action, t.Problem = "blocked", "Kubernetes clusters do not run Compose; use an application template instead"
		case claimed[env.ID] != "":
			t.Action, t.Problem = "blocked", "Fleet deployment "+claimed[env.ID]+" already deploys project "+d.Project+" here"
		default:
			t.definition, t.Missing, err = m.render(ctx, d, src, env, groups)
			if err != nil {
				t.Action, t.Problem = "blocked", err.Error()
				break
			}
			t.Digest = digestOf(t.definition)
			if t.Findings, err = m.Check(ctx, env.ID, "compose", t.definition); err != nil {
				return plan, err
			}
			current, found, err := m.Stacks.Saved(ctx, env.ID, d.Project)
			if err != nil {
				return plan, err
			}
			switch {
			case len(t.Findings) > 0:
				t.Action, t.Problem = "blocked", "Blocked by an enforced governance policy"
			case !found:
				t.Action = "create"
			case current == t.definition:
				t.Action = "unchanged"
			default:
				t.Action = "update"
				t.Diff = lineDiff(current, t.definition)
			}
		}
		plan.Summary[t.Action]++
		plan.Targets = append(plan.Targets, t)
	}
	return plan, nil
}

// claimedProjects maps environments to other fleet deployments of the same
// Compose project.
func (m *Module) claimedProjects(ctx context.Context, d Deployment) (map[string]string, error) {
	out := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT t.environment_id::text,f.name FROM fleet_deployment_targets t JOIN fleet_deployments f ON f.id=t.deployment_id
 WHERE f.project=$1 AND f.id::text<>$2`, d.Project, d.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var env, name string
		if err = rows.Scan(&env, &name); err != nil {
			return nil, err
		}
		out[env] = name
	}
	return out, rows.Err()
}

func (m *Module) deploymentFor(w http.ResponseWriter, r *http.Request) (Deployment, []Member, bool) {
	list, err := m.loadDeployments(r.Context(), "WHERE id::text=$1", r.PathValue("id"))
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "Deployment not found")
		return Deployment{}, nil, false
	}
	members, err := m.Members(r.Context(), list[0].GroupIDs, list[0].EnvironmentIDs)
	if err != nil {
		platform.Error(w, 500, "Could not resolve the deployment's targets")
		return Deployment{}, nil, false
	}
	ok, err := m.canOperate(r.Context(), platform.CurrentUser(r), members)
	if err != nil || !ok {
		platform.Error(w, 403, "You need operator access to every environment this deployment targets")
		return Deployment{}, nil, false
	}
	return list[0], members, true
}

func (m *Module) planDeployment(w http.ResponseWriter, r *http.Request) {
	d, _, ok := m.deploymentFor(w, r)
	if !ok {
		return
	}
	plan, err := m.plan(r.Context(), d, "")
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, plan)
}

// deployDeployment saves each target's rendered definition as its stack and
// queues a Compose deploy there. Unchanged targets are skipped unless
// redeploy is set; blocked targets never run.
func (m *Module) deployDeployment(w http.ResponseWriter, r *http.Request) {
	d, _, ok := m.deploymentFor(w, r)
	if !ok {
		return
	}
	var in struct {
		EnvironmentIDs []string `json:"environmentIds"`
		Redeploy       bool     `json:"redeploy"`
		Commit         string   `json:"commit"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	started, err := m.deploy(r.Context(), platform.CurrentUser(r), d, in.Commit, in.EnvironmentIDs, in.Redeploy)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "fleet.deployment.deploy", d.ID, "success")
	platform.JSON(w, 202, started)
}

// Started reports what a deploy queued.
type Started struct {
	Commit  string       `json:"commit,omitempty"`
	Jobs    []Target     `json:"jobs"`
	Skipped []PlanTarget `json:"skipped"`
}

func (m *Module) deploy(ctx context.Context, u platform.User, d Deployment, commit string, only []string, redeploy bool) (Started, error) {
	owner, err := m.owner(ctx, "fleet_deployments", d.ID)
	if err != nil {
		return Started{}, err
	}
	plan, err := m.plan(ctx, d, commit)
	if err != nil {
		return Started{}, err
	}
	out := Started{Commit: plan.Commit, Jobs: []Target{}, Skipped: []PlanTarget{}}
	for _, t := range plan.Targets {
		if len(only) > 0 && !contains(only, t.EnvironmentID) {
			continue
		}
		if t.Action == "blocked" || (t.Action == "unchanged" && !redeploy) {
			out.Skipped = append(out.Skipped, t)
			continue
		}
		if err = m.Stacks.SaveDefinition(ctx, t.EnvironmentID, d.Project, t.definition, u); err != nil {
			return out, fmt.Errorf("%s: %w", t.Environment, err)
		}
		var stackID string
		if err = m.DB.QueryRow(ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND name=$2`, t.EnvironmentID, d.Project).Scan(&stackID); err != nil {
			return out, err
		}
		prepared, err := m.Stacks.PrepareProcedure(ctx, stackID, "deploy")
		if err != nil {
			return out, fmt.Errorf("%s: %w", t.Environment, err)
		}
		job, err := m.Jobs.Enqueue(ctx, owner, prepared.Kind, prepared.Resource, label(d.Name+" · "+t.Environment, u, owner), prepared.Payload)
		if err != nil {
			return out, fmt.Errorf("%s: %w", t.Environment, err)
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO fleet_deployment_targets(deployment_id,environment_id,job_id,digest,commit,deployed_at,deployed_by) VALUES($1,$2,$3,$4,$5,now(),$6)
 ON CONFLICT(deployment_id,environment_id) DO UPDATE SET job_id=$3,digest=$4,commit=$5,deployed_at=now(),deployed_by=$6`, d.ID, t.EnvironmentID, job.ID, t.Digest, plan.Commit, u.Username); err != nil {
			return out, err
		}
		out.Jobs = append(out.Jobs, Target{EnvironmentID: t.EnvironmentID, Environment: t.Environment, JobID: job.ID, State: job.State, Digest: t.Digest})
	}
	if plan.Commit != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE fleet_deployments SET commit=$2,reconciled_at=now() WHERE id::text=$1`, d.ID, plan.Commit)
	}
	return out, nil
}

// lineDiff is a compact unified-style diff: removed and added lines with
// a little context.
func lineDiff(before, after string) string {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	// Longest common subsequence over lines; definitions are small.
	if len(a)*len(b) > 4_000_000 {
		return "(definition too large to compare line by line)"
	}
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out = append(out, "  "+a[i])
			i++
			j++
		case j < len(b) && (i == len(a) || lcs[i][j+1] >= lcs[i+1][j]):
			out = append(out, "+ "+b[j])
			j++
		default:
			out = append(out, "- "+a[i])
			i++
		}
	}
	// Keep changed lines and two lines of context around them.
	keep := make([]bool, len(out))
	for k, line := range out {
		if !strings.HasPrefix(line, "  ") {
			for c := max(0, k-2); c <= min(len(out)-1, k+2); c++ {
				keep[c] = true
			}
		}
	}
	var b2 strings.Builder
	gap := false
	for k, line := range out {
		if keep[k] {
			b2.WriteString(line + "\n")
			gap = false
		} else if !gap {
			b2.WriteString("…\n")
			gap = true
		}
	}
	return b2.String()
}

// reconcile redeploys Git-sourced deployments set to reconcile when their
// branch moves or a target drifts.
func (m *Module) reconcile(ctx context.Context) {
	list, err := m.loadDeployments(ctx, "WHERE auto_reconcile")
	if err != nil {
		return
	}
	system := platform.User{Username: "fleet reconciliation", Role: "admin"}
	for _, d := range list {
		plan, err := m.plan(ctx, d, "")
		if err != nil {
			continue
		}
		changed := false
		for _, t := range plan.Targets {
			changed = changed || t.Action == "create" || t.Action == "update"
		}
		if changed && !m.busy(ctx, d) {
			_, _ = m.deploy(ctx, system, d, plan.Commit, nil, false)
		} else {
			_, _ = m.DB.Exec(ctx, `UPDATE fleet_deployments SET reconciled_at=now() WHERE id::text=$1`, d.ID)
		}
	}
}

// busy reports whether a deployment still has queued or running jobs.
func (m *Module) busy(ctx context.Context, d Deployment) bool {
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fleet_deployment_targets t JOIN jobs j ON j.id=t.job_id WHERE t.deployment_id::text=$1 AND j.state IN ('pending','running')`, d.ID).Scan(&n)
	return n > 0
}

// Start runs the background loop: scheduled Edge jobs every 30 seconds,
// GitOps reconciliation and policy drift checks every 5 minutes.
func (m *Module) Start(ctx context.Context) {
	m.running.Add(1)
	go func() {
		defer m.running.Done()
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		var last time.Time
		for {
			m.runSchedules(ctx)
			if time.Since(last) >= 5*time.Minute {
				last = time.Now()
				m.reconcile(ctx)
				m.checkPolicies(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

// Wait blocks until the background loop stops.
func (m *Module) Wait() { m.running.Wait() }
