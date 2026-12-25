package workspaces

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"sort"

	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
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
// for everyone else those outside the workspace's list that nobody granted
// them there either.
func MayUseSharedValues(ctx context.Context, db sharedvalues.DB, workspaceID string, names []string) []string {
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
	return sharedvalues.NotGranted(ctx, db, Caller(ctx).ID, sharedvalues.Bind, missing, sharedvalues.Place{Workspace: workspaceID})
}

// NewBindings checks the values a Stack or container would name: the
// caller needs a grant for each secret and reference that was not named
// there before, unless they are an administrator acting as themselves, and
// a secret that needs a second administrator needs one for everybody, and
// again when what it is given to changes.
// Someone allowed to deploy to a Server is not thereby allowed every
// secret of the installation.
func NewBindings(ctx context.Context, db sharedvalues.DB, before, after map[string]string, at sharedvalues.Place) error {
	u := Caller(ctx)
	had := map[string]bool{}
	for _, n := range before {
		had[n] = true
	}
	names := []string{}
	for _, n := range after {
		if n != "" && !had[n] && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	// A second administrator agreed to what got the values then. That is
	// checked for all of them, whether they are new or not.
	all := names
	if at.For != nil || at.Changed {
		all = []string{}
		for _, n := range after {
			if n != "" && !slices.Contains(all, n) {
				all = append(all, n)
			}
		}
	}
	if len(all) == 0 {
		return nil
	}
	all = slices.Sorted(slices.Values(all))
	sort.Strings(names) // Visible variables are no secrets, and stay free to bind.
	var visible []string
	if err := db.QueryRow(ctx, `SELECT COALESCE(array_agg(name),'{}') FROM stack_values WHERE name=ANY($1) AND NOT secret AND NOT reference`, names).Scan(&visible); err != nil {
		return errors.New("Could not check who may bind these values")
	}
	names = slices.DeleteFunc(names, func(n string) bool { return slices.Contains(visible, n) })
	if len(names) > 0 && (u.Role != "admin" || platform.RaisedWithoutGrant(ctx)) {
		if missing := sharedvalues.NotGranted(ctx, db, u.ID, sharedvalues.Bind, names, at); len(missing) > 0 {
			return errors.New("You may not bind the secret " + missing[0] + " here. Ask for access under Secrets.")
		}
	}
	return sharedvalues.Disclosed(ctx, u, all, at)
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
	// Everyone who edits in the workspace may then hand them to their code.
	id := r.PathValue("id")
	var before []string
	var name string
	if err := m.DB.QueryRow(r.Context(), `SELECT name,shared_values FROM workspaces WHERE id::text=$1`, id).Scan(&name, &before); err != nil {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	added := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return slices.Contains(before, n) })
	if err := sharedvalues.Disclosed(r.Context(), Caller(r.Context()), added, sharedvalues.Place{Workspace: id, List: name}); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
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
