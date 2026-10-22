package auth

import (
	"context"
	"net/http"
	"strings"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Workspace items (Actions, Flows, apps, Procedures and Schedules) take
// their access from workspace roles and folder and item permissions
// rather than instance permissions: developers edit, operators run and
// viewers read (see workspaces.ItemLevel). The same request raising
// applies, so a workspace operator can run an Action through the
// administrator-only run operation, and the execution carries the
// delegation.

// workspaceKinds maps the API's item paths to workspace item kinds.
var workspaceKinds = map[string]string{"actions": "action", "flows": "flow", "apps": "app", "schedules": "schedule", "procedures": "procedure", "pipelines": "pipeline"}

func isWorkspaceKind(kind string) bool {
	for _, k := range workspaceKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// classifyItem finds the workspace item an operation acts on. Schedules
// run as their saved owner, so only reading them is opened.
func classifyItem(r *http.Request, t, p []string) (resourceTarget, bool) {
	kind, ok := workspaceKinds[t[1]]
	if !ok || t[2] != "{id}" || kind == "procedure" {
		return resourceTarget{}, false
	}
	rest := strings.Join(t[3:], "/")
	target := resourceTarget{Kind: kind, ID: p[2], Level: "write"}
	switch {
	case r.Method == http.MethodGet && rest == "collaborate":
		target.Level = "write"
	case r.Method == http.MethodGet:
		target.Level = "read"
	case kind == "schedule":
		return resourceTarget{}, false
	case r.Method == http.MethodPost && (rest == "run" || rest == "call"):
		target.Level = "execute"
	}
	return target, true
}

// itemLevel is the caller's level on a workspace item.
func (m *Module) itemLevel(ctx context.Context, userID, kind, id string) int {
	if !hasTable(ctx, m.DB, "workspace_members") {
		return 0
	}
	var u platform.User
	if err := m.DB.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		return 0
	}
	level, _ := workspaces.ItemLevel(ctx, m.DB, u, kind, id)
	return level
}

// createsInWorkspace are operations that add an item to the workspace
// their body names (workspaceId, the default workspace when absent).
var createsInWorkspace = map[string]bool{"/api/actions": true, "/api/flows": true, "/api/apps": true, "/api/procedures": true}

// developerTools are editing helpers any workspace developer may call.
var developerTools = map[string]bool{
	"POST /api/actions/infer": true, "GET /api/actions/runtime": true, "GET /api/actions/languages": true,
	"POST /api/flows/check": true, "POST /api/flows/test": true, "POST /api/flows/openflow": true, "GET /api/flows/languages": true,
	"POST /api/apps/types": true, "GET /api/apps/templates": true,
}

// workspaceAccess opens workspace operations to members. It reports
// whether it served the request.
func (m *Module) workspaceAccess(w http.ResponseWriter, r *http.Request, next http.Handler, u platform.User, op Operation, need string) bool {
	ctx := r.Context()
	if !hasTable(ctx, m.DB, "workspace_members") || roleRank(u.Role) >= roleRank(need) {
		return false
	}
	key := op.Method + " " + op.Path
	switch {
	case op.Method == http.MethodPost && createsInWorkspace[op.Path]:
		workspace := bodyField(r, "workspaceId")
		if workspace == "" {
			workspace = workspaces.DefaultID
		}
		role := workspaces.Role(ctx, m.DB, workspace, u)
		if role != "admin" && role != "developer" {
			return false
		}
		m.serveAs(w, r, next, u, need, "workspace:"+workspace+":developer", nil)
		return true
	case developerTools[key]:
		workspace := m.toolWorkspace(ctx, r, u)
		if workspace == "" {
			return false
		}
		m.serveAs(w, r, next, u, need, "workspace:"+workspace+":developer", nil)
		return true
	}
	return false
}

// toolWorkspace is the workspace an editing helper acts for, where the
// caller develops: the body's workspaceId, the workspace of the body's
// flowId, or, for helpers that name none, the default workspace or the
// first the caller develops in. It is "" when the caller does not develop
// there. The flows handlers check the body again against the caller's own
// role, since the raised request would pass as administrator.
func (m *Module) toolWorkspace(ctx context.Context, r *http.Request, u platform.User) string {
	develops := func(id string) bool { return m.workspaceGrant(ctx, u.ID, id, "developer") }
	if id := bodyField(r, "flowId"); id != "" {
		var workspace string
		if m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM flows WHERE id::text=$1`, id).Scan(&workspace) != nil || !develops(workspace) {
			return ""
		}
		if named := bodyField(r, "workspaceId"); named != "" && named != workspace {
			return ""
		}
		return workspace
	}
	if id := bodyField(r, "workspaceId"); id != "" {
		if develops(id) {
			return id
		}
		return ""
	}
	if develops(workspaces.DefaultID) {
		return workspaces.DefaultID
	}
	var first string
	_ = m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM workspace_members WHERE user_id::text=$1 AND role IN ('admin','developer') ORDER BY workspace_id LIMIT 1`, u.ID).Scan(&first)
	return first
}

// workspaceGrant re-checks a workspace delegation for Permits.
func (m *Module) workspaceGrant(ctx context.Context, userID, workspace, role string) bool {
	if role != "developer" || !hasTable(ctx, m.DB, "workspace_members") {
		return false
	}
	if workspace == "*" {
		return workspaces.DeveloperAnywhere(ctx, m.DB, userID)
	}
	var have string
	_ = m.DB.QueryRow(ctx, `SELECT role FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2`, workspace, userID).Scan(&have)
	return have == "admin" || have == "developer"
}

// memberAnywhere reports whether someone belongs to any workspace.
func (m *Module) memberAnywhere(ctx context.Context, userID string) bool {
	return hasTable(ctx, m.DB, "workspace_members") && workspaces.MemberAnywhere(ctx, m.DB, userID)
}
