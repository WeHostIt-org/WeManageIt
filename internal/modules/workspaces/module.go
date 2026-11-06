// Package workspaces organizes automation (Actions, Procedures and
// Schedules) into workspaces with members, folders, a trash and search.
//
// Members who are not administrators can read their workspaces; creating,
// editing, running, moving and restoring items stays with administrators,
// because executions run with administrator authority.
package workspaces

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// DefaultID is the workspace that holds items created before workspaces
// and items created without naming one.
const DefaultID = "00000000-0000-4000-8000-000000000001"

// Kinds are the item kinds a workspace holds, in display order. New kinds
// (scripts, flows, apps) join here; tags and search follow automatically.
var Kinds = []string{"action", "flow", "app", "procedure", "schedule", "resource", "pipeline"}

type kindInfo struct {
	table string
	// resource is the jobs resource prefix of the kind's runs.
	resource string
}

var kinds = map[string]kindInfo{
	"action":    {"actions", "action:"},
	"flow":      {"flows", "flow:"},
	"app":       {"apps", "app:"},
	"procedure": {"procedures", "procedure:"},
	"schedule":  {"schedules", ""},
	// Connection resources (package connresources) are used, not run.
	"resource": {"connection_resources", ""},
	// Pipelines (package pipelines) run as pipeline:<id>.
	"pipeline": {"pipelines", "pipeline:"},
	// Runbooks (package runbooks) are worked through by people; their runs
	// are not executions. Deleting one keeps it, marked deleted.
	"runbook": {"runbooks", ""},
}

const schema = `
CREATE TABLE workspaces(id uuid PRIMARY KEY,name text NOT NULL,description text NOT NULL DEFAULT '',color text NOT NULL DEFAULT '',
 trash_days integer NOT NULL DEFAULT 30 CHECK(trash_days BETWEEN 1 AND 365),version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),created_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX workspaces_name ON workspaces(lower(name));
INSERT INTO workspaces(id,name,description) VALUES('` + DefaultID + `','Default','Automation created before workspaces, and automation created without choosing a workspace.');
CREATE TABLE workspace_members(workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL CHECK(role IN ('admin','viewer')),added_by text NOT NULL,added_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,user_id));
CREATE TABLE workspace_invitations(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,role text NOT NULL CHECK(role IN ('admin','viewer')),
 invited_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL,UNIQUE(workspace_id,user_id));
CREATE TABLE workspace_folders(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,name text NOT NULL,
 description text NOT NULL DEFAULT '',owners uuid[] NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),created_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX workspace_folders_name ON workspace_folders(workspace_id,lower(name));
CREATE TABLE workspace_trash(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,kind text NOT NULL,
 item_id uuid NOT NULL,name text NOT NULL,folder_id uuid,data jsonb NOT NULL,metadata jsonb,deleted_by text NOT NULL,deleted_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX workspace_trash_workspace ON workspace_trash(workspace_id,deleted_at DESC);
ALTER TABLE actions ADD CONSTRAINT actions_workspace FOREIGN KEY(workspace_id) REFERENCES workspaces(id),
 ADD CONSTRAINT actions_folder FOREIGN KEY(folder_id) REFERENCES workspace_folders(id) ON DELETE SET NULL;
ALTER TABLE procedures ADD CONSTRAINT procedures_workspace FOREIGN KEY(workspace_id) REFERENCES workspaces(id),
 ADD CONSTRAINT procedures_folder FOREIGN KEY(folder_id) REFERENCES workspace_folders(id) ON DELETE SET NULL;
ALTER TABLE schedules ADD CONSTRAINT schedules_workspace FOREIGN KEY(workspace_id) REFERENCES workspaces(id),
 ADD CONSTRAINT schedules_folder FOREIGN KEY(folder_id) REFERENCES workspace_folders(id) ON DELETE SET NULL;
ALTER TABLE actions DROP CONSTRAINT IF EXISTS actions_name_key;
ALTER TABLE procedures DROP CONSTRAINT IF EXISTS procedures_name_key;
ALTER TABLE schedules DROP CONSTRAINT IF EXISTS schedules_name_key;
CREATE UNIQUE INDEX actions_workspace_name ON actions(workspace_id,name);
CREATE UNIQUE INDEX procedures_workspace_name ON procedures(workspace_id,name);
CREATE UNIQUE INDEX schedules_workspace_name ON schedules(workspace_id,name);
CREATE INDEX actions_folder ON actions(folder_id) WHERE folder_id IS NOT NULL;
CREATE INDEX procedures_folder ON procedures(folder_id) WHERE folder_id IS NOT NULL;
CREATE INDEX schedules_folder ON schedules(folder_id) WHERE folder_id IS NOT NULL;
INSERT INTO module_migrations VALUES('workspaces',1);`

// schemaFlows adds Flows (version 2): their constraints, and Schedules
// that run them.
const schemaFlows = `
ALTER TABLE flows ADD CONSTRAINT flows_workspace FOREIGN KEY(workspace_id) REFERENCES workspaces(id),
 ADD CONSTRAINT flows_folder FOREIGN KEY(folder_id) REFERENCES workspace_folders(id) ON DELETE SET NULL;
ALTER TABLE schedules ADD CONSTRAINT schedules_flow FOREIGN KEY(flow_id) REFERENCES flows(id);
INSERT INTO module_migrations VALUES('workspaces',2);`

// schemaApps (version 5) adds the constraints of apps.
const schemaApps = `
ALTER TABLE apps ADD CONSTRAINT apps_workspace FOREIGN KEY(workspace_id) REFERENCES workspaces(id),
 ADD CONSTRAINT apps_folder FOREIGN KEY(folder_id) REFERENCES workspace_folders(id) ON DELETE SET NULL;
INSERT INTO module_migrations VALUES('workspaces',5);`

// Module serves workspaces. It must start after the actions, flows, apps,
// procedures and schedules modules: they add workspace and folder columns, and this
// module adds their constraints.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// Secure requires HTTPS origins for co-editing WebSockets.
	Secure bool
	// PrepareErrorHandler prepares a run of a workspace's error handler
	// Action with a failure's arguments.
	PrepareErrorHandler func(ctx context.Context, actionID string, args map[string]any) (ErrorStarter, error)
	now                 func() time.Time
	collab              *hub
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.workspaces.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workspaces' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workspaces' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaFlows); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workspaces' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaGroups); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workspaces' AND version=4)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaScheduleActions); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workspaces' AND version=5)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaApps); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workspaces' AND version=6)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaRoles); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workspaces' AND version=7)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaSharedValues); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='workspaces' AND version=8)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaErrorHandlers); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Jobs: queue, now: time.Now, collab: newHub()}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/workspaces", m.list)
	mux.HandleFunc("POST /api/workspaces", m.create)
	mux.HandleFunc("GET /api/workspaces/search", m.search)
	mux.HandleFunc("GET /api/workspaces/{id}", m.get)
	mux.HandleFunc("PUT /api/workspaces/{id}", m.update)
	mux.HandleFunc("DELETE /api/workspaces/{id}", m.remove)
	mux.HandleFunc("GET /api/workspaces/{id}/members", m.members)
	mux.HandleFunc("PUT /api/workspaces/{id}/members/{user}", m.setMember)
	mux.HandleFunc("DELETE /api/workspaces/{id}/members/{user}", m.removeMember)
	mux.HandleFunc("POST /api/workspaces/{id}/invitations", m.invite)
	mux.HandleFunc("DELETE /api/workspaces/{id}/invitations/{invitation}", m.revoke)
	mux.HandleFunc("GET /api/invitations", m.invitations)
	mux.HandleFunc("POST /api/invitations/{invitation}/accept", m.accept)
	mux.HandleFunc("POST /api/invitations/{invitation}/decline", m.decline)
	mux.HandleFunc("GET /api/workspaces/{id}/folders", m.folders)
	mux.HandleFunc("POST /api/workspaces/{id}/folders", m.saveFolder)
	mux.HandleFunc("PUT /api/workspaces/{id}/folders/{folder}", m.saveFolder)
	mux.HandleFunc("DELETE /api/workspaces/{id}/folders/{folder}", m.removeFolder)
	mux.HandleFunc("GET /api/workspaces/{id}/groups", m.groups)
	mux.HandleFunc("POST /api/workspaces/{id}/groups", m.saveGroup)
	mux.HandleFunc("PUT /api/workspaces/{id}/groups/{group}", m.saveGroup)
	mux.HandleFunc("DELETE /api/workspaces/{id}/groups/{group}", m.removeGroup)
	mux.HandleFunc("GET /api/workspaces/{id}/items", m.items)
	mux.HandleFunc("GET /api/workspaces/{id}/items/{kind}/{item}", m.item)
	mux.HandleFunc("PUT /api/workspaces/{id}/items/{kind}/{item}/folder", m.assign)
	mux.HandleFunc("POST /api/workspaces/{id}/items/{kind}/{item}/move", m.move)
	mux.HandleFunc("GET /api/workspaces/{id}/runs/{job}", m.run)
	mux.HandleFunc("GET /api/workspaces/{id}/trash", m.trash)
	mux.HandleFunc("POST /api/workspaces/{id}/trash/{entry}/restore", m.restore)
	mux.HandleFunc("DELETE /api/workspaces/{id}/trash/{entry}", m.purge)
	mux.HandleFunc("GET /api/actions/{id}/collaborate", m.collaborate("action"))
	mux.HandleFunc("GET /api/flows/{id}/collaborate", m.collaborate("flow"))
	mux.HandleFunc("GET /api/workspaces/{id}/error-handler", m.getErrorHandler)
	mux.HandleFunc("PUT /api/workspaces/{id}/error-handler", m.putErrorHandler)
	m.registerInstance(mux)
	mux.HandleFunc("GET /api/workspaces/{id}/permissions", m.permissions)
	mux.HandleFunc("POST /api/workspaces/{id}/permissions", m.grant)
	mux.HandleFunc("DELETE /api/workspaces/{id}/permissions/{permission}", m.revokePermission)
	mux.HandleFunc("GET /api/workspaces/{id}/shared-values", m.sharedValues)
	mux.HandleFunc("PUT /api/workspaces/{id}/shared-values", m.setSharedValues)
}

// Start removes trash entries past their workspace's retention every hour.
func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			_ = m.expire(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// access is what a user may do in a workspace.
type access struct {
	// Role is admin, developer, operator or viewer for members, and owner
	// for instance administrators, who have every workspace.
	Role string
}

// Manage covers members, invitations, settings and folders.
func (a access) Manage() bool { return a.Role == "owner" || a.Role == "admin" }

// Items covers moving items between workspaces and the trash, which stay
// with instance administrators. Developers edit items through their own
// operations (see ItemLevel).
func (a access) Items() bool { return a.Role == "owner" }

var errNoWorkspace = errors.New("workspace not found")

// accessTo resolves a user's access; workspaces they cannot see are not
// found, so their names never leak.
func (m *Module) accessTo(ctx context.Context, u platform.User, id string) (access, error) {
	var role string
	err := m.DB.QueryRow(ctx, `SELECT CASE WHEN $2='admin' THEN 'owner' ELSE COALESCE((SELECT role FROM workspace_members WHERE workspace_id=w.id AND user_id::text=$3),'') END
 FROM workspaces w WHERE w.id::text=$1`, id, u.Role, u.ID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && role == "") {
		return access{}, errNoWorkspace
	}
	return access{role}, err
}

// require resolves access for a request and writes the error response.
func (m *Module) require(w http.ResponseWriter, r *http.Request, allowed func(access) bool) (access, bool) {
	a, err := m.accessTo(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	switch {
	case errors.Is(err, errNoWorkspace):
		platform.Error(w, 404, "Workspace not found")
	case err != nil:
		platform.Error(w, 500, "Could not check workspace access")
	case allowed != nil && !allowed(a):
		platform.Error(w, 403, "You do not have permission for this operation")
	default:
		return a, true
	}
	return a, false
}

func viewer(access) bool { return true }

// Exists reports whether a workspace exists, for modules that create items.
func Exists(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id string) bool {
	var ok bool
	_ = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspaces WHERE id::text=$1)`, id).Scan(&ok)
	return ok
}
