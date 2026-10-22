package workspaces

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"sort"

	"wemanageit/internal/platform"
)

// Shared configuration values (variables and secrets) are instance-wide.
// Instance administrators bind any of them; a workspace member editing
// through their workspace role binds only the values an administrator
// allowed for that workspace. The allow-list is the shared values' use
// scope; it never reveals a value.

// schemaSharedValues (version 7) adds each workspace's shared values.
const schemaSharedValues = `
ALTER TABLE workspaces ADD COLUMN shared_values text[] NOT NULL DEFAULT '{}';
INSERT INTO module_migrations VALUES('workspaces',7);`

var sharedValueName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// SharedValues lists the shared values a workspace's members may bind.
type SharedValues struct {
	Names   []string `json:"names"`
	Version int      `json:"version"`
}

// SharedValuesInput replaces the list; Version is the workspace's.
type SharedValuesInput struct {
	Names   []string `json:"names"`
	Version int      `json:"version"`
}

// MayUseSharedValues reports which of names the caller may not bind in a
// workspace: none for instance administrators acting as themselves, and
// those outside the workspace's list for everyone else.
func MayUseSharedValues(ctx context.Context, db querier, workspaceID string, names []string) []string {
	if Caller(ctx).Role == "admin" {
		return nil
	}
	var allowed []string
	_ = db.QueryRow(ctx, `SELECT shared_values FROM workspaces WHERE id::text=$1`, workspaceID).Scan(&allowed)
	missing := []string{}
	for _, n := range names {
		if n != "" && !slices.Contains(allowed, n) && !slices.Contains(missing, n) {
			missing = append(missing, n)
		}
	}
	return missing
}

func (m *Module) sharedValues(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, viewer); !ok {
		return
	}
	var out SharedValues
	if err := m.DB.QueryRow(r.Context(), `SELECT shared_values,version FROM workspaces WHERE id::text=$1`, r.PathValue("id")).Scan(&out.Names, &out.Version); err != nil {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	if out.Names == nil {
		out.Names = []string{}
	}
	platform.JSON(w, 200, out)
}

// setSharedValues is for instance administrators acting as themselves:
// the list is what lets workspace developers use instance secrets.
func (m *Module) setSharedValues(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if Delegated(r.Context()) {
		platform.Error(w, 403, "Only administrators choose a workspace's shared values")
		return
	}
	var in SharedValuesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	names := []string{}
	for _, n := range in.Names {
		if !sharedValueName.MatchString(n) {
			platform.Error(w, 400, "Use shared value names")
			return
		}
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) > 256 {
		platform.Error(w, 400, "Allow at most 256 shared values")
		return
	}
	sort.Strings(names)
	tag, err := m.DB.Exec(r.Context(), `UPDATE workspaces SET shared_values=$2,version=version+1 WHERE id::text=$1 AND version=$3`, r.PathValue("id"), names, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the shared values")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The workspace is missing or changed since you opened it")
		return
	}
	platform.Audit(m.DB, r, "workspace.shared_values", r.PathValue("id"), "success")
	platform.JSON(w, 200, SharedValues{Names: names, Version: in.Version + 1})
}
