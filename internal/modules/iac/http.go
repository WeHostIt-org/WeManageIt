package iac

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

// Variable values and webhook secrets never reach the audit trail.
var (
	_ = platform.AuditSecrets("POST /api/iac/projects/{id}/variables", "value")
	_ = platform.AuditSecrets("PUT /api/iac/variables/{id}", "value")
)

// errNotFound is answered for anything the caller may not see.
var errNotFound = errors.New("not found")

// tenantCols remembers which other modules' tables have tenant_id.
var tenantCols sync.Map

// ownedBy is the tenant filter for another module's table, or a filter
// that keeps the argument used while that table has no tenant_id yet.
func (m *Module) ownedBy(ctx context.Context, table, alias string, arg int) string {
	if v, ok := tenantCols.Load(table); !ok || !v.(bool) {
		var has bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name='tenant_id' AND data_type='bigint')`, table).Scan(&has)
		if !has {
			return " AND $" + itoa(arg) + "::bigint IS NOT NULL"
		}
		tenantCols.Store(table, true)
	}
	if alias != "" {
		alias += "."
	}
	return " AND " + alias + "tenant_id=$" + itoa(arg)
}

const projectColumns = `p.id::text,p.name,p.description,p.repository_id,COALESCE(g.name,''),p.branch,p.path,p.image_id::text,i.name,i.tool,
 p.workspace_id,p.access,p.webhook_secret<>'',COALESCE(u.username,''),p.push_plans,p.merge_request_plans,p.fork_plans,
 p.request_comments,p.playbook,p.version,p.created_at,p.updated_at`

func (m *Module) projectFrom(ctx context.Context) string {
	return ` FROM iac_projects p JOIN iac_runner_images i ON i.id=p.image_id
 LEFT JOIN git_repositories g ON g.id::text=p.repository_id LEFT JOIN users u ON u.id::text=p.webhook_owner`
}

func scanProject(row pgx.Row) (Project, error) {
	var p Project
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.RepositoryID, &p.Repository, &p.Branch, &p.Path, &p.ImageID, &p.Image, &p.Tool,
		&p.WorkspaceID, &p.Access, &p.Webhook, &p.WebhookOwner, &p.PushPlans, &p.MergeRequestPlans, &p.ForkPlans,
		&p.RequestComments, &p.Playbook, &p.Version, &p.CreatedAt, &p.UpdatedAt)
	if p.Access == nil {
		p.Access = []string{}
	}
	p.Environments, p.Variables = []Environment{}, []Variable{}
	return p, err
}

// project reads a project the caller may see, with its environments and
// variables; errNotFound for one they may not.
func (m *Module) project(ctx context.Context, id string) (Project, error) {
	if !uuidPattern.MatchString(id) {
		return Project{}, errNotFound
	}
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1 AND p.tenant_id=$2`, id, tenantArg(ctx)))
	if err != nil || !m.visible(ctx, p.Access) {
		return Project{}, errNotFound
	}
	if p.Environments, err = m.environments(ctx, p.ID); err != nil {
		return p, err
	}
	p.Variables, err = m.variables(ctx, p.ID)
	return p, err
}

const environmentColumns = `e.id::text,e.project_id::text,e.name,e.runner_kind,e.runner_id,
 COALESCE((SELECT x.name FROM environments x WHERE x.id::text=e.runner_id),(SELECT b.name FROM builders b WHERE b.id::text=e.runner_id),''),
 e.network,e.proxy_url,e.cpus::float8,e.memory_mb,e.disk_mb,e.pids,e.timeout_minutes,e.disk_quota,e.backend,e.workspace_name,e.credential_id,
 e.approvals,e.approver_groups,e.safe,e.apply_on_merge,e.server_tags,e.servers,e.ssh_login,
 e.schedule_hours,e.schedule_owner,e.schedule_next,e.schedule_note,e.version,e.schedule_owner_id,e.check_login,e.auto_host_checks,e.show_diff,e.cost_estimate,
 e.scan_images,e.scan_fail_at`

func scanEnvironment(row pgx.Row) (Environment, error) {
	var e Environment
	err := row.Scan(&e.ID, &e.ProjectID, &e.Name, &e.RunnerKind, &e.RunnerID, &e.RunnerName, &e.Network, &e.ProxyURL, &e.CPUs, &e.MemoryMB,
		&e.DiskMB, &e.Pids, &e.TimeoutMinutes, &e.DiskQuota, &e.Backend, &e.WorkspaceName, &e.CredentialID,
		&e.Approvals, &e.ApproverGroups, &e.Safe, &e.ApplyOnMerge, &e.ServerTags, &e.Servers, &e.SSHLogin,
		&e.ScheduleHours, &e.ScheduleOwner, &e.ScheduleNext, &e.ScheduleNote, &e.Version, &e.scheduleOwnerID, &e.CheckLogin, &e.AutoHostChecks, &e.ShowDiff, &e.CostEstimate,
		&e.ScanImages, &e.ScanFailAt)
	if e.ScanImages == nil {
		e.ScanImages = []string{}
	}
	if e.ApproverGroups == nil {
		e.ApproverGroups = []string{}
	}
	if e.ServerTags == nil {
		e.ServerTags = []string{}
	}
	if e.Servers == nil {
		e.Servers = []string{}
	}
	return e, err
}

func (m *Module) environments(ctx context.Context, project string) ([]Environment, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+environmentColumns+` FROM iac_environments e WHERE e.project_id=$1 AND e.tenant_id=$2 ORDER BY lower(e.name)`, project, tenantArg(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Environment{}
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (m *Module) variables(ctx context.Context, project string) ([]Variable, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,project_id::text,COALESCE(environment_id::text,''),name,kind,source,sensitive,value,reference
 FROM iac_variables WHERE project_id=$1 AND tenant_id=$2 ORDER BY kind,name`, project, tenantArg(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Variable{}
	for rows.Next() {
		var v Variable
		var sealed string
		if err = rows.Scan(&v.ID, &v.ProjectID, &v.EnvironmentID, &v.Name, &v.Kind, &v.Source, &v.Sensitive, &sealed, &v.Reference); err != nil {
			return nil, err
		}
		v.HasValue = sealed != ""
		if !v.Sensitive && sealed != "" {
			plain, _, err := m.Vault.OpenFor("iac.variable", v.ID, sealed)
			if err != nil {
				return nil, errors.New("A variable could not be decrypted")
			}
			v.Value = plain
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// environment reads an environment with its project, both visible.
func (m *Module) environment(ctx context.Context, id string) (Environment, Project, error) {
	if !uuidPattern.MatchString(id) {
		return Environment{}, Project{}, errNotFound
	}
	e, err := scanEnvironment(m.DB.QueryRow(ctx, `SELECT `+environmentColumns+` FROM iac_environments e WHERE e.id=$1 AND e.tenant_id=$2`, id, tenantArg(ctx)))
	if err != nil {
		return e, Project{}, errNotFound
	}
	p, err := m.project(ctx, e.ProjectID)
	return e, p, err
}

func (m *Module) listProjects(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.tenant_id=$1 ORDER BY lower(p.name) LIMIT 1000`, tenantArg(ctx))
	if err != nil {
		platform.Error(w, 500, "Could not load projects")
		return
	}
	out := []Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load projects")
			return
		}
		if m.visible(ctx, p.Access) {
			out = append(out, p)
		}
	}
	rows.Close()
	ids := make([]string, len(out))
	for i, p := range out {
		ids[i] = p.ID
	}
	runs, err := m.latestRuns(ctx, ids)
	if err != nil {
		platform.Error(w, 500, "Could not load projects")
		return
	}
	for i := range out {
		if run, ok := runs[out[i].ID]; ok {
			out[i].LastRun = &run
		}
		if out[i].Environments, err = m.environments(ctx, out[i].ID); err != nil {
			platform.Error(w, 500, "Could not load projects")
			return
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getProject(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, err := m.project(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Project not found")
		return
	}
	platform.JSON(w, 200, p)
}

// checkProject checks what a project names exists in the caller's tenant.
func (m *Module) checkProject(ctx context.Context, in ProjectInput) error {
	var ok bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM git_repositories g WHERE g.id::text=$1`+m.ownedBy(ctx, "git_repositories", "g", 2)+`)`, in.RepositoryID, tenantArg(ctx)).Scan(&ok) != nil || !ok {
		return errors.New("Choose a Git repository")
	}
	var tool string
	if m.DB.QueryRow(ctx, `SELECT tool FROM iac_runner_images WHERE id=$1 AND tenant_id=$2`, in.ImageID, tenantArg(ctx)).Scan(&tool) != nil {
		return errors.New("Choose a runner image")
	}
	if isScanner(tool) {
		return errors.New("A scan image runs as a step of an environment's plans: choose OpenTofu, Terraform, Ansible or Pulumi for the project")
	}
	if tool == "ansible" && in.Playbook == "" {
		return errors.New("Give the playbook an Ansible project runs, such as site.yml")
	}
	if tool != "ansible" && in.Playbook != "" {
		return errors.New("Only a project with an Ansible image runs a playbook")
	}
	if in.WorkspaceID != "" {
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces w WHERE w.id::text=$1`+m.ownedBy(ctx, "workspaces", "w", 2)+`)`, in.WorkspaceID, tenantArg(ctx)).Scan(&ok) != nil || !ok {
			return errors.New("Choose an Automation workspace")
		}
	}
	return nil
}

func (m *Module) createProject(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ProjectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.checkProject(ctx, in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.inWorkspace(ctx, in.WorkspaceID); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if len(in.Access) > 0 && !jobs.InstanceAdmin(ctx) && !m.visible(ctx, in.Access) {
		platform.Error(w, 400, "Keep yourself on the access list, or leave it empty")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	id := platform.ID()
	_, err = tx.Exec(ctx, `INSERT INTO iac_projects(id,name,description,repository_id,branch,path,image_id,workspace_id,access,push_plans,merge_request_plans,fork_plans,created_by,tenant_id,request_comments,playbook)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, id, in.Name, in.Description, in.RepositoryID, in.Branch, in.Path, in.ImageID, in.WorkspaceID, in.Access,
		in.PushPlans, in.MergeRequestPlans, in.ForkPlans, platform.CurrentUser(r).Username, tenantArg(ctx), in.RequestComments, in.Playbook)
	if err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "A project with this name exists", "Could not save the project"))
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.project.create", "iac-project:"+id, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the project")
		return
	}
	p, _ := m.project(ctx, id)
	platform.JSON(w, 201, p)
}

func (m *Module) updateProject(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ProjectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	before, err := m.project(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Project not found")
		return
	}
	if err = in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err = m.checkProject(ctx, in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var tool string
	_ = m.DB.QueryRow(ctx, `SELECT tool FROM iac_runner_images WHERE id=$1 AND tenant_id=$2`, in.ImageID, tenantArg(ctx)).Scan(&tool)
	if (before.Tool == "pulumi") != (tool == "pulumi") {
		platform.Error(w, 400, "A Pulumi project keeps a Pulumi image, and another project cannot take one: add a new project instead")
		return
	}
	if in.WorkspaceID != before.WorkspaceID {
		if err = m.inWorkspace(ctx, in.WorkspaceID); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	if len(in.Access) > 0 && !jobs.InstanceAdmin(ctx) && !m.visible(ctx, in.Access) {
		platform.Error(w, 400, "Keep yourself on the access list, or leave it empty")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE iac_projects SET name=$3,description=$4,repository_id=$5,branch=$6,path=$7,image_id=$8,workspace_id=$9,access=$10,
 push_plans=$11,merge_request_plans=$12,fork_plans=$13,request_comments=$15,playbook=$16,version=version+1,updated_at=now() WHERE id=$1 AND version=$2 AND tenant_id=$14`,
		before.ID, in.Version, in.Name, in.Description, in.RepositoryID, in.Branch, in.Path, in.ImageID, in.WorkspaceID, in.Access,
		in.PushPlans, in.MergeRequestPlans, in.ForkPlans, tenantArg(ctx), in.RequestComments, in.Playbook)
	if err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "A project with this name exists", "Could not save the project"))
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The project changed since you opened it; reload it and try again")
		return
	}
	if runsDifferently(before, in) {
		if err = m.projectChanged(ctx, tx, before); err != nil {
			platform.Error(w, 500, "Could not save the project")
			return
		}
		if err = pauseWebhook(ctx, tx, before.ID); err != nil {
			platform.Error(w, 500, "Could not save the project")
			return
		}
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.project.update", "iac-project:"+before.ID, "success", inputOfProject(before), in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the project")
		return
	}
	p, _ := m.project(ctx, before.ID)
	platform.JSON(w, 200, p)
}

func inputOfProject(p Project) ProjectInput {
	return ProjectInput{Name: p.Name, Description: p.Description, RepositoryID: p.RepositoryID, Branch: p.Branch, Path: p.Path, ImageID: p.ImageID,
		WorkspaceID: p.WorkspaceID, Access: p.Access, PushPlans: p.PushPlans, MergeRequestPlans: p.MergeRequestPlans, ForkPlans: p.ForkPlans, RequestComments: p.RequestComments,
		Playbook: p.Playbook, Version: p.Version}
}

// runsDifferently reports whether a change to a project changes what or
// where its plans run, or who sees it: the webhook then waits for someone
// to confirm it again.
func runsDifferently(p Project, in ProjectInput) bool {
	return p.RepositoryID != in.RepositoryID || p.Branch != in.Branch || p.Path != in.Path || p.ImageID != in.ImageID || p.WorkspaceID != in.WorkspaceID || p.Playbook != in.Playbook ||
		!slices.Equal(p.Access, in.Access) || p.PushPlans != in.PushPlans || p.MergeRequestPlans != in.MergeRequestPlans || p.ForkPlans != in.ForkPlans
}

func (m *Module) removeProject(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	p, err := m.project(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Project not found")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var open bool
	if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_runs WHERE project_id=$1 AND (state IN ('queued','running') OR NOT cleaned))`, p.ID).Scan(&open) != nil || open {
		platform.Error(w, 409, "A run of this project is still going or being cleaned up; wait for it to end")
		return
	}
	if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_state_versions v JOIN iac_environments e ON e.id=v.environment_id WHERE e.project_id=$1)`, p.ID).Scan(&open) != nil || open {
		platform.Error(w, 409, "An environment of this project keeps built-in state; remove that environment first")
		return
	}
	if _, err = tx.Exec(ctx, `DELETE FROM iac_projects WHERE id=$1 AND tenant_id=$2`, p.ID, tenantArg(ctx)); err != nil {
		platform.Error(w, 500, "Could not remove the project")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.project.delete", "iac-project:"+p.ID, "success", inputOfProject(p), nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the project")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// rotateWebhook sets a new webhook secret, shown once, and makes the
// caller the person webhook runs act as.
func (m *Module) rotateWebhook(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	p, err := m.project(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Project not found")
		return
	}
	var in struct {
		Off bool `json:"off"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	if !in.Off {
		if _, err := m.mayPlan(ctx, caller(ctx).ID, p); err != nil {
			platform.Error(w, 403, "Only someone who may start plans of this project sets its webhook")
			return
		}
	}
	secret, sealed, owner := "", "", ""
	if !in.Off {
		secret = strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
		sealed, owner = m.Vault.SealFor("iac.webhook", p.ID, secret), platform.CurrentUser(r).ID
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE iac_projects SET webhook_secret=$2,webhook_owner=$3,updated_at=now() WHERE id=$1 AND tenant_id=$4`, p.ID, sealed, owner, tenantArg(ctx)); err != nil {
		platform.Error(w, 500, "Could not change the webhook")
		return
	}
	action := "iac.webhook.rotate"
	if in.Off {
		action = "iac.webhook.off"
	}
	if err = platform.AuditTx(ctx, tx, r, action, "iac-project:"+p.ID, "success", nil, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not change the webhook")
		return
	}
	if in.Off {
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	platform.JSON(w, 200, map[string]string{"secret": secret, "path": "/hooks/iac/" + p.ID})
}

// checkEnvironment checks the runner and Credential an environment names.
func (m *Module) checkEnvironment(ctx context.Context, p Project, in EnvironmentInput) error {
	var ok bool
	if in.RunnerKind == "builder" && (m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM builders b WHERE b.id::text=$1`+m.ownedBy(ctx, "builders", "b", 2)+`)`, in.RunnerID, tenantArg(ctx)).Scan(&ok) != nil || !ok) {
		return errors.New("Choose a Build Runner to run plans on")
	}
	u := caller(ctx)
	if err := m.mayRunOn(ctx, u, in.RunnerKind, in.RunnerID); err != nil {
		return err
	}
	if err := m.checkNetworkChoice(ctx, in.RunnerKind, in.RunnerID, in.Network); err != nil {
		return err
	}
	if err := m.checkScans(ctx, p, in); err != nil {
		return err
	}
	if err := checkPulumi(p, in); err != nil {
		return err
	}
	if in.CredentialID != "" {
		if p.WorkspaceID == "" {
			return errors.New("Choose the project's Automation workspace first: Credentials belong to one")
		}
		var kind string
		if m.DB.QueryRow(ctx, `SELECT type FROM connection_resources c WHERE c.id::text=$1 AND c.workspace_id::text=$2`+m.ownedBy(ctx, "connection_resources", "c", 3), in.CredentialID, p.WorkspaceID, tenantArg(ctx)).Scan(&kind) != nil {
			return errors.New("Choose a Credential of the project's workspace")
		}
		if kind != CredentialType {
			return errors.New("Choose a Credential of the type Runner Environment Variables")
		}
		if u.Role != "admin" && (m.MayUseCredential == nil || m.MayUseCredential(ctx, u.ID, p.WorkspaceID, in.CredentialID) != nil) {
			return errors.New("Choose a Credential you may use")
		}
	}
	return nil
}

// runnerEndpoint refuses runners plans may not use: Kubernetes clusters,
// and Core's own Docker socket, so a plan never runs on Core's host.
func runnerEndpoint(kind, endpoint string) error {
	if kind != "" && kind != "docker" {
		return errors.New("Plans run on Docker Servers; choose one")
	}
	if strings.HasPrefix(endpoint, "unix:") || endpoint == "" {
		return errors.New("Plans never run on Core's own host: choose a Server reached through its agent or over TLS, or a Build Runner")
	}
	return nil
}

func (m *Module) createEnvironment(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in EnvironmentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	p, err := m.project(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Project not found")
		return
	}
	if err = in.check(); err == nil {
		err = m.checkEnvironment(ctx, p, in)
	}
	if err == nil {
		err = m.checkApplyPolicy(ctx, p, Environment{Approvals: 1, ApproverGroups: []string{}}, &in)
	}
	if err == nil {
		err = m.checkHosts(ctx, p, in)
	}
	if p.Tool == "ansible" {
		// A playbook keeps no state: the backend settings do not apply.
		in.Backend, in.WorkspaceName = "none", ""
	}
	sched := schedule{}
	if err == nil {
		sched, err = m.scheduleFor(ctx, p, Environment{}, in)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	id := platform.ID()
	_, err = tx.Exec(ctx, `INSERT INTO iac_environments(id,project_id,name,runner_kind,runner_id,network,proxy_url,cpus,memory_mb,disk_mb,pids,timeout_minutes,disk_quota,backend,workspace_name,credential_id,tenant_id,
 approvals,approver_groups,safe,apply_on_merge,server_tags,servers,ssh_login,schedule_hours,schedule_owner_id,schedule_owner,schedule_next,schedule_note,check_login,auto_host_checks,show_diff,cost_estimate)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,'',$29,$30,$31,$32)`, id, p.ID, in.Name, in.RunnerKind, in.RunnerID, in.Network, in.ProxyURL, in.CPUs, in.MemoryMB,
		in.DiskMB, in.Pids, in.TimeoutMinutes, in.DiskQuota, in.Backend, in.WorkspaceName, in.CredentialID, tenantArg(ctx),
		in.Approvals, in.ApproverGroups, in.Safe, in.ApplyOnMerge, in.ServerTags, in.Servers, in.SSHLogin, in.ScheduleHours, sched.ownerID, sched.owner, sched.next,
		in.CheckLogin, in.AutoHostChecks, in.ShowDiff, in.CostEstimate)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE iac_environments SET scan_images=$2,scan_fail_at=$3 WHERE id=$1`, id, in.ScanImages, in.ScanFailAt)
	}
	if err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "The project has an environment with this name", "Could not save the environment"))
		return
	}
	if err = pauseWebhook(ctx, tx, p.ID); err != nil {
		platform.Error(w, 500, "Could not save the environment")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.environment.create", "iac-environment:"+id, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the environment")
		return
	}
	e, _, _ := m.environment(ctx, id)
	platform.JSON(w, 201, e)
}

func (m *Module) updateEnvironment(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in EnvironmentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	before, p, err := m.environment(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return
	}
	if err = in.check(); err == nil {
		err = m.checkEnvironment(ctx, p, in)
	}
	if err == nil {
		err = m.checkApplyPolicy(ctx, p, before, &in)
	}
	if err == nil {
		err = m.checkHosts(ctx, p, in)
	}
	if p.Tool == "ansible" {
		// A playbook keeps no state: the backend settings do not apply.
		in.Backend, in.WorkspaceName = "none", ""
	}
	sched := schedule{}
	if err == nil {
		sched, err = m.scheduleFor(ctx, p, before, in)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE iac_environments SET name=$3,runner_kind=$4,runner_id=$5,network=$6,proxy_url=$7,cpus=$8,memory_mb=$9,disk_mb=$10,pids=$11,
 timeout_minutes=$12,disk_quota=$13,backend=$14,workspace_name=$15,credential_id=$16,approvals=$18,approver_groups=$19,safe=$20,apply_on_merge=$21,
 server_tags=$22,servers=$23,ssh_login=$24,schedule_hours=$25,schedule_owner_id=$26,schedule_owner=$27,schedule_next=$28,schedule_note=CASE WHEN $29 THEN $30 ELSE schedule_note END,
 check_login=$31,auto_host_checks=$32,show_diff=$33,cost_estimate=$34,version=version+1,updated_at=now() WHERE id=$1 AND version=$2 AND tenant_id=$17`,
		before.ID, in.Version, in.Name, in.RunnerKind, in.RunnerID, in.Network, in.ProxyURL, in.CPUs, in.MemoryMB, in.DiskMB, in.Pids, in.TimeoutMinutes,
		in.DiskQuota, in.Backend, in.WorkspaceName, in.CredentialID, tenantArg(ctx), in.Approvals, in.ApproverGroups, in.Safe, in.ApplyOnMerge,
		in.ServerTags, in.Servers, in.SSHLogin, in.ScheduleHours, sched.ownerID, sched.owner, sched.next, sched.renewed, sched.note,
		in.CheckLogin, in.AutoHostChecks, in.ShowDiff, in.CostEstimate)
	if err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "The project has an environment with this name", "Could not save the environment"))
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The environment changed since you opened it; reload it and try again")
		return
	}
	if _, err = tx.Exec(ctx, `UPDATE iac_environments SET scan_images=$2,scan_fail_at=$3 WHERE id=$1`, before.ID, in.ScanImages, in.ScanFailAt); err != nil {
		platform.Error(w, 500, "Could not save the environment")
		return
	}
	if err = pauseWebhook(ctx, tx, p.ID); err != nil {
		platform.Error(w, 500, "Could not save the environment")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.environment.update", "iac-environment:"+before.ID, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the environment")
		return
	}
	e, _, _ := m.environment(ctx, before.ID)
	platform.JSON(w, 200, e)
}

func (m *Module) removeEnvironment(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	e, _, err := m.environment(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var open bool
	if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_runs WHERE environment_id=$1 AND (state IN ('queued','running') OR NOT cleaned))`, e.ID).Scan(&open) != nil || open {
		platform.Error(w, 409, "A run in this environment is still going or being cleaned up; wait for it to end")
		return
	}
	// Built-in state is removed with its environment only when an
	// administrator confirms it by the environment's name.
	var kept bool
	if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_state_versions WHERE environment_id=$1)`, e.ID).Scan(&kept) != nil ||
		(kept && (!jobs.InstanceAdmin(ctx) || r.URL.Query().Get("confirmState") != e.Name)) {
		platform.Error(w, 409, "This environment keeps built-in state. Download the state first; an administrator then removes the environment by confirming its name")
		return
	}
	if _, err = tx.Exec(ctx, `DELETE FROM iac_environments WHERE id=$1 AND tenant_id=$2`, e.ID, tenantArg(ctx)); err != nil {
		platform.Error(w, 500, "Could not remove the environment")
		return
	}
	if err = pauseWebhook(ctx, tx, e.ProjectID); err != nil {
		platform.Error(w, 500, "Could not remove the environment")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.environment.delete", "iac-environment:"+e.ID, "success", e, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the environment")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// checkVariable checks a variable's environment and reference: the
// person saving it must be a member of the project's workspace, and the
// reference one that workspace may read (refAllowed).
func (m *Module) checkVariable(ctx context.Context, p Project, in VariableInput) error {
	if in.EnvironmentID != "" {
		found := false
		for _, e := range p.Environments {
			found = found || e.ID == in.EnvironmentID
		}
		if !found {
			return errors.New("Choose one of the project's environments")
		}
	}
	if in.Source != "reference" {
		return nil
	}
	if !secretref.Is(in.Reference) {
		if err := sharedvalues.Validate(map[string]string{"V": in.Reference}); err != nil {
			return err
		}
	}
	return m.refAllowed(ctx, caller(ctx), p.WorkspaceID, in.Reference)
}

func (m *Module) createVariable(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in VariableInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	p, err := m.project(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Project not found")
		return
	}
	if err = in.check(); err == nil {
		err = m.checkVariable(ctx, p, in)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if len(p.Variables) >= 500 {
		platform.Error(w, 400, "A project has at most 500 variables")
		return
	}
	id := platform.ID()
	sealed := ""
	if in.Source == "value" && in.Value != "" {
		sealed = m.Vault.SealFor("iac.variable", id, in.Value)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var env any
	if in.EnvironmentID != "" {
		env = in.EnvironmentID
	}
	_, err = tx.Exec(ctx, `INSERT INTO iac_variables(id,project_id,environment_id,name,kind,source,sensitive,value,reference,created_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		id, p.ID, env, in.Name, in.Kind, in.Source, in.Sensitive, sealed, in.Reference, platform.CurrentUser(r).Username, tenantArg(ctx))
	if err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "This variable is already set for that environment", "Could not save the variable"))
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.variable.create", "iac-variable:"+id, "success", nil, auditVariable(in)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the variable")
		return
	}
	if in.Sensitive || in.Source == "reference" {
		m.clearSafe(ctx, p.ID, in.EnvironmentID)
	}
	platform.JSON(w, 201, map[string]string{"id": id})
}

// auditVariable is what the audit trail records of a variable: never a
// sensitive value.
func auditVariable(in VariableInput) VariableInput {
	if in.Sensitive {
		in.Value = ""
	}
	return in
}

func (m *Module) variableProject(ctx context.Context, id string) (Variable, Project, string, error) {
	if !uuidPattern.MatchString(id) {
		return Variable{}, Project{}, "", errNotFound
	}
	var project, sealed string
	if m.DB.QueryRow(ctx, `SELECT project_id::text,value FROM iac_variables WHERE id=$1 AND tenant_id=$2`, id, tenantArg(ctx)).Scan(&project, &sealed) != nil {
		return Variable{}, Project{}, "", errNotFound
	}
	p, err := m.project(ctx, project)
	if err != nil {
		return Variable{}, p, "", err
	}
	for _, v := range p.Variables {
		if v.ID == id {
			return v, p, sealed, nil
		}
	}
	return Variable{}, p, "", errNotFound
}

func (m *Module) updateVariable(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in VariableInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	before, p, sealed, err := m.variableProject(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Variable not found")
		return
	}
	if err = in.check(); err == nil {
		err = m.checkVariable(ctx, p, in)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	switch {
	case in.Source == "value" && in.Value != "":
		sealed = m.Vault.SealFor("iac.variable", before.ID, in.Value)
	case in.Source == "value" && in.Sensitive && before.Source == "value" && before.Sensitive:
		// An empty value keeps the saved sensitive one.
	default:
		sealed = ""
	}
	var env any
	if in.EnvironmentID != "" {
		env = in.EnvironmentID
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE iac_variables SET environment_id=$2,name=$3,kind=$4,source=$5,sensitive=$6,value=$7,reference=$8,updated_at=now() WHERE id=$1 AND tenant_id=$9`,
		before.ID, env, in.Name, in.Kind, in.Source, in.Sensitive, sealed, in.Reference, tenantArg(ctx)); err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "This variable is already set for that environment", "Could not save the variable"))
		return
	}
	before.Value = ""
	if err = platform.AuditTx(ctx, tx, r, "iac.variable.update", "iac-variable:"+before.ID, "success", before, auditVariable(in)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the variable")
		return
	}
	// A variable that holds a secret, before or now, reaches the
	// environments it was and is for.
	if in.Sensitive || in.Source == "reference" || before.Sensitive || before.Source == "reference" {
		m.clearSafe(ctx, p.ID, before.EnvironmentID)
		m.clearSafe(ctx, p.ID, in.EnvironmentID)
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeVariable(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	v, p, _, err := m.variableProject(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Variable not found")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM iac_variables WHERE id=$1 AND tenant_id=$2`, v.ID, tenantArg(ctx)); err != nil {
		platform.Error(w, 500, "Could not remove the variable")
		return
	}
	v.Value = ""
	if err = platform.AuditTx(ctx, tx, r, "iac.variable.delete", "iac-variable:"+v.ID, "success", v, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the variable")
		return
	}
	if v.Sensitive || v.Source == "reference" {
		m.clearSafe(ctx, p.ID, v.EnvironmentID)
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) listImages(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.name,i.tool,i.version,i.image,i.updated_at,(SELECT count(*) FROM iac_projects p WHERE p.image_id=i.id),
 i.approved_image=i.image,i.approved_by FROM iac_runner_images i WHERE i.tenant_id=$1 ORDER BY lower(i.name) LIMIT 500`, tenantArg(ctx))
	if err != nil {
		platform.Error(w, 500, "Could not load runner images")
		return
	}
	defer rows.Close()
	out := []RunnerImage{}
	for rows.Next() {
		var i RunnerImage
		if err = rows.Scan(&i.ID, &i.Name, &i.Tool, &i.Version, &i.Image, &i.Updated, &i.Projects, &i.Approved, &i.ApprovedBy); err != nil {
			platform.Error(w, 500, "Could not load runner images")
			return
		}
		i.Licence = Licence(i.Tool)
		if !i.Approved {
			i.ApprovedBy = ""
		}
		out = append(out, i)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) createImage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RunnerImageInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Runner images unavailable")
		return
	}
	defer tx.Rollback(ctx)
	id := platform.ID()
	// An administrator's image is approved at its digest; anyone else's
	// waits for an administrator before runs with Credentials use it.
	approved, approver := "", ""
	if jobs.InstanceAdmin(ctx) {
		approved, approver = in.Image, platform.CurrentUser(r).Username
	}
	if _, err = tx.Exec(ctx, `INSERT INTO iac_runner_images(id,name,tool,version,image,licence,created_by,approved_image,approved_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		id, in.Name, in.Tool, in.Version, in.Image, Licence(in.Tool), platform.CurrentUser(r).Username, approved, approver, tenantArg(ctx)); err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "A runner image with this name exists", "Could not save the runner image"))
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.image.create", "iac-image:"+id, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the runner image")
		return
	}
	platform.JSON(w, 201, map[string]string{"id": id})
}

func (m *Module) updateImage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RunnerImageInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Runner image not found")
		return
	}
	if m.imageInUseElsewhere(ctx, id) {
		platform.Error(w, 403, "Projects you cannot see use this runner image; ask an administrator to change it")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Runner images unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var before RunnerImageInput
	if tx.QueryRow(ctx, `SELECT name,tool,version,image FROM iac_runner_images WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, id, tenantArg(ctx)).Scan(&before.Name, &before.Tool, &before.Version, &before.Image) != nil {
		platform.Error(w, 404, "Runner image not found")
		return
	}
	if isScanner(before.Tool) != isScanner(in.Tool) || (before.Tool == "pulumi") != (in.Tool == "pulumi") {
		platform.Error(w, 400, "A scan image stays a scan image, a Pulumi image a Pulumi image, and another plan image one of those: add a new runner image instead")
		return
	}
	approve := ""
	if jobs.InstanceAdmin(ctx) {
		approve = platform.CurrentUser(r).Username
	}
	if _, err = tx.Exec(ctx, `UPDATE iac_runner_images SET name=$2,tool=$3,version=$4,image=$5,licence=$6,updated_at=now(),
 approved_image=CASE WHEN $7<>'' THEN $5 ELSE approved_image END,approved_by=CASE WHEN $7<>'' THEN $7 ELSE approved_by END WHERE id=$1`, id, in.Name, in.Tool, in.Version, in.Image, Licence(in.Tool), approve); err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "A runner image with this name exists", "Could not save the runner image"))
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.image.update", "iac-image:"+id, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the runner image")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeImage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Runner image not found")
		return
	}
	if m.imageInUseElsewhere(ctx, id) {
		platform.Error(w, 403, "Projects you cannot see use this runner image; ask an administrator to change it")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Runner images unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM iac_runner_images WHERE id=$1 AND tenant_id=$2`, id, tenantArg(ctx))
	if err != nil {
		platform.Error(w, 409, "Projects still use this runner image; choose another for them first")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Runner image not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.image.delete", "iac-image:"+id, "success", nil, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the runner image")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// lookUpDigest asks the image's registry for the digest of a tag, through
// a chosen Docker Server's registry credentials, so it can be pinned.
func (m *Module) lookUpDigest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Image         string `json:"image"`
		EnvironmentID string `json:"environmentId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Image = strings.TrimSpace(in.Image)
	if name, _, found := strings.Cut(in.Image, "@"); found {
		in.Image = name
	}
	probe := in.Image + "@sha256:" + strings.Repeat("0", 64)
	if !imagePattern.MatchString(probe) || !uuidPattern.MatchString(in.EnvironmentID) {
		platform.Error(w, 400, "Give an image with its tag, and the Server whose registry credentials to use")
		return
	}
	if err := m.mayRunOn(r.Context(), caller(r.Context()), "server", in.EnvironmentID); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if m.RemoteDigest == nil {
		platform.Error(w, 503, "Registry lookups are unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	digest, err := m.RemoteDigest(ctx, in.EnvironmentID, in.Image)
	if err != nil || !strings.HasPrefix(digest, "sha256:") {
		platform.Error(w, 502, "The registry did not give a digest for this image")
		return
	}
	pinned := in.Image + "@" + digest
	if !imagePattern.MatchString(pinned) {
		platform.Error(w, 502, "The registry gave a digest Core does not accept")
		return
	}
	platform.JSON(w, 200, map[string]string{"image": pinned, "digest": digest})
}

func (m *Module) settings(ctx context.Context) Settings {
	s := DefaultSettings
	_ = m.DB.QueryRow(ctx, `SELECT plan_file_hours,max_source_mb,max_file_mb,max_files,fetch_minutes FROM iac_settings WHERE tenant_id=$1`, tenantArg(ctx)).Scan(&s.PlanFileHours, &s.MaxSourceMB, &s.MaxFileMB, &s.MaxFiles, &s.FetchMinutes)
	return s
}

func (m *Module) readSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, m.settings(r.Context()))
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	before := m.settings(ctx)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Settings unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO iac_settings(plan_file_hours,max_source_mb,max_file_mb,max_files,fetch_minutes,updated_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT (tenant_id) DO UPDATE SET plan_file_hours=EXCLUDED.plan_file_hours,max_source_mb=EXCLUDED.max_source_mb,max_file_mb=EXCLUDED.max_file_mb,
 max_files=EXCLUDED.max_files,fetch_minutes=EXCLUDED.fetch_minutes,updated_by=EXCLUDED.updated_by,updated_at=now()`, in.PlanFileHours, in.MaxSourceMB, in.MaxFileMB, in.MaxFiles, in.FetchMinutes, platform.CurrentUser(r).Username, tenantArg(ctx)); err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.settings", "iac-settings", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	platform.JSON(w, 200, in)
}

// Overview is the area at a glance.
type Overview struct {
	Projects     int   `json:"projects"`
	Environments int   `json:"environments"`
	Running      int   `json:"running"`
	Failed24h    int   `json:"failed24h"`
	Changes      int   `json:"changes"`
	Images       int   `json:"images"`
	Recent       []Run `json:"recent"`
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	o := Overview{}
	filter, args := m.visibleFilter(ctx, 2)
	all := append([]any{tenantArg(ctx)}, args...)
	err := m.DB.QueryRow(ctx, `SELECT count(*),COALESCE(sum((SELECT count(*) FROM iac_environments e WHERE e.project_id=p.id)),0)::int FROM iac_projects p WHERE p.tenant_id=$1`+filter, all...).Scan(&o.Projects, &o.Environments)
	if err == nil {
		err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE r.state IN ('queued','running')),count(*) FILTER (WHERE r.state='failed' AND r.created_at>now()-interval '24 hours'),
 count(*) FILTER (WHERE r.state='planned' AND r.created_at>now()-interval '24 hours')
 FROM iac_runs r JOIN iac_projects p ON p.id=r.project_id WHERE r.tenant_id=$1`+filter, all...).Scan(&o.Running, &o.Failed24h, &o.Changes)
	}
	if err == nil {
		err = m.DB.QueryRow(ctx, `SELECT count(*) FROM iac_runner_images WHERE tenant_id=$1`, tenantArg(ctx)).Scan(&o.Images)
	}
	if err == nil {
		o.Recent, err = m.runs(ctx, "", 8)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the overview")
		return
	}
	platform.JSON(w, 200, o)
}

// visibleFilter limits a query on iac_projects p to the projects the
// caller may see, with the argument it needs from position arg.
func (m *Module) visibleFilter(ctx context.Context, arg int) (string, []any) {
	if jobs.InstanceAdmin(ctx) {
		return "", nil
	}
	principals := []string{}
	if u := platform.ContextUser(ctx); u.ID != "" && m.Principals != nil {
		principals = m.Principals(ctx, u.ID)
	}
	return " AND (cardinality(p.access)=0 OR p.access && $" + itoa(arg) + "::text[])", []any{principals}
}

func conflictOr(err error, status int) int {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return 409
	}
	return status
}

func conflictMessage(err error, conflict, other string) string {
	if conflictOr(err, 0) == 409 {
		return conflict
	}
	return other
}
