package actions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

// A workspace developer edits Actions through a request raised to
// administrator, so the request alone would let them bind any shared
// secret or Docker server. mayBind checks what the settings name against
// the caller's own access: shared values the workspace may use (see
// workspaces.MayUseSharedValues) and execute on the Docker server.
// Instance administrators acting as themselves bind anything.
func (m *Module) mayBind(ctx context.Context, workspaceID string, s Settings) error {
	u := platform.ContextUser(ctx)
	if !workspaces.Delegated(ctx) || u.ID == "" {
		return nil
	}
	if workspaceID == "" {
		workspaceID = workspaces.DefaultID
	}
	names := []string{s.SSH}
	// A connection resource is the workspace's own; a run uses it as
	// whoever it acts as.
	if !strings.HasPrefix(s.Connection, ResourcePrefix) {
		names = append(names, s.Connection)
	}
	for _, v := range s.Env {
		if secretref.Is(v) {
			if err := secretref.Allowed(ctx, m.DB, false, workspaceID, v); err != nil {
				return err
			}
			continue
		}
		names = append(names, v)
	}
	if missing := workspaces.MayUseSharedValues(ctx, m.DB, workspaceID, names); len(missing) > 0 {
		return fmt.Errorf("This workspace may not use the shared value %s; ask an administrator to allow it", missing[0])
	}
	if s.EnvironmentID != "" && (m.Permits == nil || !m.Permits(ctx, u.ID, "server:"+s.EnvironmentID+":execute")) {
		return errors.New("You need execute access to that Docker server")
	}
	return nil
}

// secretInputsAllowed checks the shared values a run's secret inputs name
// (bindings, environment name to shared value name). A run queued by an
// administrator acting as themselves picks any; a run queued through a
// workspace role or a permission picks only a value its input lists
// (enum), its default, one the workspace may use or one they were granted.
func (m *Module) secretInputsAllowed(ctx context.Context, p payload, bindings map[string]string) error {
	var delegation, actorRole, actor string
	_ = m.DB.QueryRow(ctx, `SELECT j.delegation,COALESCE(u.role,''),COALESCE(u.id::text,'') FROM jobs j LEFT JOIN users u ON u.id=j.actor_id WHERE j.id::text=$1`, p.Job).Scan(&delegation, &actorRole, &actor)
	if delegation == "" && actorRole == "admin" {
		return nil
	}
	var workspace string
	_ = m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM (SELECT workspace_id FROM actions WHERE id::text=$1 UNION ALL SELECT workspace_id FROM flows WHERE id::text=$1
 UNION ALL SELECT workspace_id FROM apps WHERE id::text=$1) w LIMIT 1`, p.ActionID).Scan(&workspace)
	if p.InWorkspace != "" {
		workspace = p.InWorkspace
	}
	refWorkspace := workspace
	if refWorkspace == "" {
		refWorkspace = workspaces.DefaultID
	}
	// A reference is checked against its backend's workspaces and path
	// prefixes, for each run.
	for _, name := range p.Schema.Secrets() {
		if ref, _ := p.Arguments[name].(string); secretref.Is(ref) {
			if err := secretref.Allowed(ctx, m.DB, false, refWorkspace, ref); err != nil {
				return fmt.Errorf("Input %s: %w", name, err)
			}
		}
	}
	var allowed []string
	if workspace != "" {
		_ = m.DB.QueryRow(ctx, `SELECT shared_values FROM workspaces WHERE id::text=$1`, workspace).Scan(&allowed)
	}
	for _, name := range p.Schema.Secrets() {
		ref, _ := p.Arguments[name].(string)
		if ref == "" || secretref.Is(ref) {
			continue
		}
		prop := p.Schema.Properties[name]
		listed := slices.ContainsFunc(prop.Enum, func(e any) bool { return fmt.Sprint(e) == ref })
		if !listed && fmt.Sprint(prop.Default) != ref && !slices.Contains(allowed, ref) &&
			len(sharedvalues.NotGranted(ctx, m.DB, actor, sharedvalues.Use, []string{ref}, sharedvalues.Place{Workspace: refWorkspace})) > 0 {
			return fmt.Errorf("Input %s may not use the shared value %s; list it in the input's choices or allow it for the workspace", name, ref)
		}
	}
	return nil
}

// workspaceOf is a saved Action's workspace, or "" when it is missing.
func (m *Module) workspaceOf(ctx context.Context, id string) string {
	var workspace string
	_ = m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM actions WHERE id::text=$1`, id).Scan(&workspace)
	return workspace
}
