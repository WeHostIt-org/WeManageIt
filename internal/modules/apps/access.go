package apps

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Who may use an app (access and guest providers) and the databases it
// reaches (tables) are part of what a deploy publishes: each build keeps
// them, and /apps/<path> serves the deployed build's, so saving an app
// changes nothing its users see until someone deploys it.
//
// A workspace developer saves apps through a request raised to
// administrator. They may not change access or guest providers, which
// stay with administrators acting as themselves; tables they add must use
// shared values the workspace may use, and a Docker server needs execute.

// schemaBuildAccess (version 3) keeps access, settings and tables in each
// build. Existing builds take their app's current ones.
const schemaBuildAccess = `
ALTER TABLE app_builds ADD COLUMN access text NOT NULL DEFAULT 'members',ADD COLUMN settings jsonb NOT NULL DEFAULT '{}',ADD COLUMN tables jsonb NOT NULL DEFAULT '[]';
UPDATE app_builds b SET access=a.access,settings=a.settings,tables=a.tables FROM apps a WHERE a.id=b.app_id;
INSERT INTO module_migrations VALUES('apps',3);`

// mayChange checks a save by a raised caller against the app as saved. It
// returns the status to answer with when it refuses.
func (m *Module) mayChange(ctx context.Context, id string, in *Input) (int, error) {
	u := platform.ContextUser(ctx)
	if !workspaces.Delegated(ctx) || u.ID == "" {
		return 0, nil
	}
	current := App{Access: "members", Settings: Settings{}, Tables: []Table{}, WorkspaceID: in.WorkspaceID}
	if id != "" {
		var err error
		if current, err = scan(m.DB.QueryRow(ctx, `SELECT `+columns+from+` WHERE a.id::text=$1`, id)); err != nil {
			return 404, errors.New("App not found")
		}
	}
	if in.Access != current.Access || !slices.Equal(in.Settings.GuestProviders, current.Settings.GuestProviders) ||
		!slices.Equal(in.Settings.GuestGroups, current.Settings.GuestGroups) {
		return 403, errors.New("Only administrators change who may use an app")
	}
	names := []string{}
	for _, t := range in.Tables {
		if !slices.ContainsFunc(current.Tables, func(c Table) bool { return reflect.DeepEqual(c, t) }) {
			names = append(names, t.Connection)
		}
	}
	if missing := workspaces.MayUseSharedValues(ctx, m.DB, current.WorkspaceID, names); len(missing) > 0 {
		return 403, errors.New("This workspace may not use the shared value " + missing[0] + "; ask an administrator to allow it")
	}
	if env := in.Settings.EnvironmentID; env != "" && env != current.Settings.EnvironmentID &&
		(m.Permits == nil || !m.Permits(ctx, u.ID, "server:"+env+":execute")) {
		return 403, errors.New("You need execute access to that Docker server")
	}
	return 0, nil
}

// published replaces an app's access, settings and tables with its
// deployed build's. An app that was never deployed serves nothing, so it
// keeps its saved access (for the sign-in offer) but has no tables.
func (m *Module) published(ctx context.Context, a *App) {
	a.Tables = []Table{}
	if a.deployed == nil {
		return
	}
	a.Access, a.Settings = "members", Settings{}
	var settings, tables []byte
	if m.DB.QueryRow(ctx, `SELECT access,settings,tables FROM app_builds WHERE id::text=$1`, *a.deployed).Scan(&a.Access, &settings, &tables) != nil {
		a.Access = "members"
		return
	}
	_ = json.Unmarshal(settings, &a.Settings)
	_ = json.Unmarshal(tables, &a.Tables)
	if a.Tables == nil {
		a.Tables = []Table{}
	}
}
