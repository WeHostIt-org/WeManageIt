package auth

import (
	"context"
	"net/http"
	"regexp"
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

// evalRun is starting or cancelling a Flow's evaluation run, which
// needs run rather than write.
var evalRun = regexp.MustCompile(`^(evaluations/[^/]+/runs|evaluation-runs/[^/]+/cancel)$`)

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
	case r.Method == http.MethodPost && (rest == "run" || rest == "call" || kind == "flow" && (evalRun.MatchString(rest) || rest == "nodes/{node}/test-chat")):
		target.Level = "execute"
	}
	return target, true
}

// classifyFlowRun finds the Flow a run's operations act on: reading a run
// (its nodes, items and live stream) needs read on its Flow, and
// cancelling, restarting or cancelling its retry needs run. A test run of
// an unsaved definition has no Flow; see ownTestRun.
func (m *Module) classifyFlowRun(r *http.Request, job string) (resourceTarget, bool) {
	ctx := r.Context()
	if !hasTable(ctx, m.DB, "flow_runs") {
		return resourceTarget{}, false
	}
	var flow string
	if m.DB.QueryRow(ctx, `SELECT f.id::text FROM flow_runs fr JOIN flows f ON f.id=fr.flow_id WHERE fr.job_id::text=$1`, job).Scan(&flow) != nil {
		return resourceTarget{}, false
	}
	target := resourceTarget{Kind: "flow", ID: flow, Level: "read"}
	if r.Method != http.MethodGet {
		target.Level = "execute"
	}
	return target, true
}

// ownTestRun reports whether a run is a test of an unsaved definition that
// the caller started; they may read and cancel it while they develop in a
// workspace.
func (m *Module) ownTestRun(ctx context.Context, job, userID string) bool {
	if !hasTable(ctx, m.DB, "flow_runs") {
		return false
	}
	var own bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id
 WHERE fr.job_id::text=$1 AND fr.test AND j.actor_id::text=$2 AND NOT EXISTS(SELECT 1 FROM flows f WHERE f.id=fr.flow_id))`, job, userID).Scan(&own)
	return own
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
var createsInWorkspace = map[string]bool{"/api/actions": true, "/api/flows": true, "/api/apps": true, "/api/procedures": true, "/api/flow-templates": true}

// developerTools are editing helpers any workspace developer may call.
var developerTools = map[string]bool{
	"POST /api/actions/infer": true, "GET /api/actions/runtime": true, "GET /api/actions/languages": true,
	"POST /api/flows/check": true, "POST /api/flows/node-options": true, "POST /api/flows/ai/build": true, "POST /api/flows/test": true, "POST /api/flows/openflow": true, "POST /api/flows/convert": true,
	"POST /api/flows/import/n8n": true,
	"POST /api/apps/types":       true, "GET /api/apps/templates": true,
}

// memberTools are catalogs any workspace member may read: the Builder
// shows them to read-only members too. The AI usage routes are here as
// well, with the vector store routes; their handlers check the caller's
// role in the workspace named. The Flow template handlers check membership
// of the template's workspace themselves.
var memberTools = map[string]bool{
	"GET /api/flows/node-types": true, "GET /api/flows/expressions/helpers": true, "GET /api/flows/languages": true,
	"GET /api/flows/ai/usage": true, "PUT /api/flows/ai/limits": true, "GET /api/flows/ai/prices": true, "PUT /api/flows/ai/prices": true,
	"GET /api/flows/ai/vector-stores": true, "POST /api/flows/ai/vector-stores/archive": true,
	"GET /api/flow-templates": true, "GET /api/flow-templates/{id}": true,
}

// templateChanges change a workspace's Flow template: its developers and
// admins may.
var templateChanges = map[string]bool{
	"PUT /api/flow-templates/{id}": true, "POST /api/flow-templates/{id}/archive": true, "POST /api/flow-templates/{id}/restore": true,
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
	case memberTools[key]:
		if !m.memberAnywhere(ctx, u.ID) {
			return false
		}
		m.serveAs(w, r, next, u, need, "workspace:*:member", nil)
		return true
	case templateChanges[key]:
		p := pathSegments(r.URL.EscapedPath())
		if len(p) < 3 || !hasTable(ctx, m.DB, "flow_templates") {
			return false
		}
		var workspace string
		if m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM flow_templates WHERE id::text=$1`, p[2]).Scan(&workspace) != nil || !m.workspaceGrant(ctx, u.ID, workspace, "developer") {
			return false
		}
		m.serveAs(w, r, next, u, need, "workspace:"+workspace+":developer", nil)
		return true
	case strings.HasPrefix(op.Path, "/api/flow-runs/{job}"):
		// Only reading and cancelling: a test run is never restarted.
		p := pathSegments(r.URL.EscapedPath())
		if len(p) < 3 || r.Method != http.MethodGet && op.Path != "/api/flow-runs/{job}/cancel" {
			return false
		}
		if !m.ownTestRun(ctx, p[2], u.ID) || !workspaces.DeveloperAnywhere(ctx, m.DB, u.ID) {
			return false
		}
		m.serveAs(w, r, next, u, need, "workspace:*:developer", nil)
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
	if !hasTable(ctx, m.DB, "workspace_members") {
		return false
	}
	if role == "member" && workspace == "*" {
		return workspaces.MemberAnywhere(ctx, m.DB, userID)
	}
	if role != "developer" {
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
