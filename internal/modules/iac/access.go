package iac

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

// person is an active account with its own role, read again whenever a
// run acts as it: a run never acts with rights its person has lost.
func (m *Module) person(ctx context.Context, userID string) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active' AND kind NOT IN ('share','customer')`, userID).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return u, errors.New("The person this run acts as is no longer active")
	}
	return u, nil
}

// caller is the request's person with their own role, not one a right
// raised them to.
func caller(ctx context.Context) platform.User { return workspaces.Caller(ctx) }

// holds reports whether a person holds a right; administrators hold all.
func (m *Module) holds(ctx context.Context, u platform.User, right string) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, right))
}

// visibleTo reports whether a person sees a project with an access list.
func (m *Module) visibleTo(ctx context.Context, u platform.User, access []string) bool {
	if len(access) == 0 || u.Role == "admin" {
		return true
	}
	if m.Principals == nil {
		return false
	}
	for _, p := range m.Principals(ctx, u.ID) {
		if slices.Contains(access, p) {
			return true
		}
	}
	return false
}

// mayPlan checks a person may still start plans of a project: active,
// holding the plan right, and seeing the project.
func (m *Module) mayPlan(ctx context.Context, userID string, p Project) (platform.User, error) {
	u, err := m.person(ctx, userID)
	if err != nil {
		return u, err
	}
	if !m.holds(ctx, u, "iac.plan") {
		return u, fmt.Errorf("%s may no longer start plans", u.Username)
	}
	if !m.visibleTo(ctx, u, p.Access) {
		return u, fmt.Errorf("%s may no longer see this project", u.Username)
	}
	return u, nil
}

// mayRunOn checks a person may run things on where an environment runs:
// execute rights on its Server, or on every Server of a Build Runner pool.
// Pools of temporary cloud instances are for administrators. Core's own
// host is never a runner.
func (m *Module) mayRunOn(ctx context.Context, u platform.User, kind, runnerID string) error {
	servers := []string{runnerID}
	if kind == "builder" {
		if m.Builders == nil {
			return errors.New("Build Runners are unavailable")
		}
		b, err := m.Builders.Get(ctx, runnerID)
		if err != nil {
			return errors.New("Choose a Build Runner to run plans on")
		}
		if b.Kind != "servers" {
			if u.Role != "admin" {
				return errors.New("Build Runners of temporary cloud instances run plans for administrators only")
			}
			return nil
		}
		if len(b.EnvironmentIDs) == 0 {
			return errors.New("The Build Runner has no Servers")
		}
		servers = b.EnvironmentIDs
	}
	for _, id := range servers {
		var name, endpoint, kind string
		if m.DB.QueryRow(ctx, `SELECT name,endpoint,kind FROM environments x WHERE x.id::text=$1`+m.ownedBy(ctx, "environments", "x", 2), id, tenantArg(ctx)).Scan(&name, &endpoint, &kind) != nil {
			return errors.New("Choose a Docker Server to run plans on")
		}
		if err := runnerEndpoint(kind, endpoint); err != nil {
			return err
		}
		if u.Role != "admin" && (m.CanExecute == nil || !m.CanExecute(ctx, u.ID, "server", id)) {
			return fmt.Errorf("You may not run things on the Server %s", name)
		}
	}
	return nil
}

// notCoreHost refuses a runner whose Docker engine is Core's own, which a
// Server reached through an agent on Core's host would be.
func (m *Module) notCoreHost(ctx context.Context, e *containers.Engine) error {
	if m.CoreEngineIDs == nil {
		return nil
	}
	core := m.CoreEngineIDs(ctx)
	if len(core) == 0 {
		return nil
	}
	b, err := e.Call(ctx, "GET", "/info", nil)
	if err != nil {
		return errors.New("The runner did not describe its engine")
	}
	var info struct{ ID string }
	if json.Unmarshal(b, &info) != nil || info.ID == "" {
		return errors.New("The runner did not describe its engine")
	}
	if slices.Contains(core, info.ID) {
		return errors.New("Plans never run on Core's own host: this Server's engine is Core's")
	}
	return nil
}

// refAllowed checks a person may have a variable read a reference in the
// project's workspace: they must be a member of it, a bao:// reference
// must fall under what the workspace may read, and a Shared Value must be
// one the workspace may use. Missing and forbidden Shared Values get the
// same answer.
func (m *Module) refAllowed(ctx context.Context, u platform.User, workspace, ref string) error {
	if workspace == "" {
		return errors.New("References need the project's Automation workspace")
	}
	if workspaces.Role(ctx, m.DB, workspace, u) == "" {
		return errors.New("References need membership of the project's workspace")
	}
	if secretref.Is(ref) {
		return secretref.Allowed(ctx, m.DB, u.Role == "admin", workspace, ref)
	}
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stack_values v WHERE v.name=$1 AND ($3 OR v.name=ANY(COALESCE((SELECT shared_values FROM workspaces w WHERE w.id::text=$2),'{}'))))`,
		ref, workspace, u.Role == "admin").Scan(&ok)
	if !ok && len(sharedvalues.NotGranted(ctx, m.DB, u.ID, sharedvalues.Bind, []string{ref}, sharedvalues.Place{Workspace: workspace})) > 0 {
		return fmt.Errorf("Shared Value %s is not available to the project's workspace", ref)
	}
	return nil
}

// inWorkspace checks the caller may choose a workspace: its members only.
func (m *Module) inWorkspace(ctx context.Context, workspace string) error {
	if workspace == "" || workspaces.Role(ctx, m.DB, workspace, caller(ctx)) != "" {
		return nil
	}
	return errors.New("Choose an Automation workspace you are a member of")
}

// pauseWebhook clears who webhook runs act as, after a change to what or
// where a project runs, until someone confirms the webhook again.
func pauseWebhook(ctx context.Context, tx pgx.Tx, project string) error {
	_, err := tx.Exec(ctx, `UPDATE iac_projects SET webhook_owner='' WHERE id=$1`, project)
	return err
}

// confirmWebhook makes the caller the person webhook runs act as, without
// a new secret (POST /api/iac/projects/{id}/webhook/confirm).
func (m *Module) confirmWebhook(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	p, err := m.project(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Project not found")
		return
	}
	if !p.Webhook {
		platform.Error(w, 409, "Set the webhook first")
		return
	}
	u := caller(ctx)
	if _, err := m.mayPlan(ctx, u.ID, p); err != nil {
		platform.Error(w, 403, "Only someone who may start plans of this project confirms its webhook")
		return
	}
	for _, e := range p.Environments {
		if err := m.mayRunOn(ctx, u, e.RunnerKind, e.RunnerID); err != nil {
			platform.Error(w, 403, e.Name+": "+err.Error())
			return
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Projects unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE iac_projects SET webhook_owner=$2 WHERE id=$1 AND tenant_id=$3`, p.ID, u.ID, tenantArg(ctx)); err != nil {
		platform.Error(w, 500, "Could not confirm the webhook")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.webhook.confirm", "iac-project:"+p.ID, "success", nil, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not confirm the webhook")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Network is a Docker network an administrator allowed plans to use on a
// Server; Untrusted ones are also given to untrusted plans.
type Network struct {
	ID            string    `json:"id"`
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	Name          string    `json:"name"`
	Untrusted     bool      `json:"untrusted"`
	CreatedBy     string    `json:"createdBy"`
	CreatedAt     time.Time `json:"createdAt"`
}

// NetworkInput allows a network.
type NetworkInput struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Untrusted     bool   `json:"untrusted"`
}

func (m *Module) listNetworks(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT n.id::text,n.environment_id,COALESCE((SELECT x.name FROM environments x WHERE x.id::text=n.environment_id),''),n.name,n.untrusted,n.created_by,n.created_at
 FROM iac_networks n WHERE n.tenant_id=$1 ORDER BY 3,n.name LIMIT 500`, tenantArg(ctx))
	if err != nil {
		platform.Error(w, 500, "Could not load networks")
		return
	}
	defer rows.Close()
	out := []Network{}
	for rows.Next() {
		var n Network
		if err = rows.Scan(&n.ID, &n.EnvironmentID, &n.Server, &n.Name, &n.Untrusted, &n.CreatedBy, &n.CreatedAt); err != nil {
			platform.Error(w, 500, "Could not load networks")
			return
		}
		out = append(out, n)
	}
	platform.JSON(w, 200, out)
}

// createNetwork allows a network on a Server, after asking the Server
// that it is no host network and belongs to no stack or Compose project.
// Administrators only.
func (m *Module) createNetwork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if !jobs.InstanceAdmin(ctx) {
		platform.Error(w, 403, "Administrators allow networks for plans")
		return
	}
	var in NetworkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !uuidPattern.MatchString(in.EnvironmentID) || !networkPattern.MatchString(in.Name) || in.Name == "none" || in.Name == "host" || in.Name == "default" || in.Name == "bridge" {
		platform.Error(w, 400, "Choose a Server and the name of a network on it (not host, bridge or none)")
		return
	}
	if err := m.mayRunOn(ctx, caller(ctx), "server", in.EnvironmentID); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Engine == nil {
		platform.Error(w, 503, "Docker runners are unavailable")
		return
	}
	check, cancel := context.WithTimeout(ctx, 30*time.Second)
	e, err := m.Engine(check, in.EnvironmentID)
	if err == nil {
		err = describeNetwork(check, e, in.Name)
		e.Close()
	}
	cancel()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Networks unavailable")
		return
	}
	defer tx.Rollback(ctx)
	id := platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO iac_networks(id,environment_id,name,untrusted,created_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6)`,
		id, in.EnvironmentID, in.Name, in.Untrusted, platform.CurrentUser(r).Username, tenantArg(ctx)); err != nil {
		platform.Error(w, conflictOr(err, 500), conflictMessage(err, "This network is already allowed on the Server", "Could not allow the network"))
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.network.allow", "iac-network:"+id, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not allow the network")
		return
	}
	platform.JSON(w, 201, map[string]string{"id": id})
}

func (m *Module) removeNetwork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if !jobs.InstanceAdmin(ctx) {
		platform.Error(w, 403, "Administrators allow networks for plans")
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Network not found")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Networks unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM iac_networks WHERE id=$1 AND tenant_id=$2`, id, tenantArg(ctx))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Network not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.network.remove", "iac-network:"+id, "success", nil, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the network")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// allowedNetwork reports whether a network is allowed on a Server, and
// whether untrusted plans may use it.
func (m *Module) allowedNetwork(ctx context.Context, server, name string) (allowed, untrusted bool) {
	if name == "none" {
		return true, true
	}
	err := m.DB.QueryRow(ctx, `SELECT untrusted FROM iac_networks WHERE environment_id=$1 AND name=$2 AND tenant_id=$3`, server, name, tenantArg(ctx)).Scan(&untrusted)
	return err == nil, untrusted
}

// checkNetworkChoice checks an environment's network is allowed on every
// Server it may run on.
func (m *Module) checkNetworkChoice(ctx context.Context, kind, runnerID, network string) error {
	if network == "none" {
		return nil
	}
	servers := []string{runnerID}
	if kind == "builder" {
		b, err := m.Builders.Get(ctx, runnerID)
		if err != nil || b.Kind != "servers" {
			return errors.New("Plans on temporary cloud instances run with no network")
		}
		servers = b.EnvironmentIDs
	}
	for _, s := range servers {
		if ok, _ := m.allowedNetwork(ctx, s, network); !ok {
			return fmt.Errorf("An administrator has not allowed the network %s for plans on every Server it may run on", network)
		}
	}
	return nil
}

// stackLabels mark networks a stack or Compose project owns; plans never
// join them.
var stackLabels = []string{"com.docker.compose.project", "com.docker.stack.namespace", "wemanageit.stack", "wemanageit.project"}

// describeNetwork refuses networks plans may not join: the host's, and
// those of stacks and Compose projects.
func describeNetwork(ctx context.Context, e *containers.Engine, name string) error {
	b, err := e.Call(ctx, "GET", "/networks/"+url.PathEscape(name), nil)
	if err != nil {
		return fmt.Errorf("The network %s is not on the runner", name)
	}
	var n struct {
		Driver   string
		Internal bool
		Labels   map[string]string
	}
	if json.Unmarshal(b, &n) != nil {
		return errors.New("Docker did not describe the network")
	}
	if n.Driver == "host" || n.Driver == "null" {
		return fmt.Errorf("The network %s is the host's; choose another", name)
	}
	for _, l := range stackLabels {
		if _, ok := n.Labels[l]; ok {
			return fmt.Errorf("The network %s belongs to a stack or Compose project; plans never join one", name)
		}
	}
	return nil
}

// approveImage approves a runner image at its current digest, for runs
// that get Credentials or secrets. Administrators only.
func (m *Module) approveImage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	if !jobs.InstanceAdmin(ctx) {
		platform.Error(w, 403, "Administrators approve runner images")
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Runner image not found")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Runner images unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var image string
	if tx.QueryRow(ctx, `UPDATE iac_runner_images SET approved_image=image,approved_by=$3 WHERE id=$1 AND tenant_id=$2 RETURNING image`, id, tenantArg(ctx), platform.CurrentUser(r).Username).Scan(&image) != nil {
		platform.Error(w, 404, "Runner image not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.image.approve", "iac-image:"+id, "success", nil, map[string]string{"image": image}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not approve the runner image")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// imageInUseElsewhere reports whether a project the caller cannot see uses
// an image: such an image is changed or removed only by someone who sees
// every project using it.
func (m *Module) imageInUseElsewhere(ctx context.Context, image string) bool {
	if jobs.InstanceAdmin(ctx) {
		return false
	}
	rows, err := m.DB.Query(ctx, `SELECT access FROM iac_projects WHERE image_id=$1 AND tenant_id=$2`, image, tenantArg(ctx))
	if err != nil {
		return true
	}
	defer rows.Close()
	for rows.Next() {
		var access []string
		if rows.Scan(&access) != nil || !m.visible(ctx, access) {
			return true
		}
	}
	return rows.Err() != nil
}
