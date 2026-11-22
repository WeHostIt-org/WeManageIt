package actions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// PlacementSettings are the instance's settings for scripts placed on
// WeManageIt: the Docker server container runtimes fall back to when no
// runner offers them, and (read only) what the bundled runner offers now.
type PlacementSettings struct {
	// DefaultEnvironmentID is the Default Docker Server for Container
	// Runtimes; empty is none.
	DefaultEnvironmentID string `json:"defaultEnvironmentId"`
	// Runner is the bundled runner's live workers and the runtimes they
	// offer (read only).
	Runner RunnerStatus `json:"runner"`
}

// RunnerStatus describes the live workers under RunnerTag.
type RunnerStatus struct {
	Tag      string   `json:"tag"`
	Workers  int      `json:"workers"`
	Runtimes []string `json:"runtimes"`
}

func (m *Module) registerPlacement(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/actions/placement", m.getPlacement)
	mux.HandleFunc("PUT /api/actions/placement", m.savePlacement)
}

// storedPlacement reads the saved settings; none saved is no default.
func (m *Module) storedPlacement(ctx context.Context) PlacementSettings {
	var raw []byte
	var out PlacementSettings
	if m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='scriptPlacement'`).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &out)
	}
	out.Runner = RunnerStatus{Tag: RunnerTag, Runtimes: []string{}}
	return out
}

// defaultServer is the Default Docker Server for Container Runtimes, while
// it is still a Docker server; "" when none is set or it is gone.
func (m *Module) defaultServer(ctx context.Context) string {
	id := m.storedPlacement(ctx).DefaultEnvironmentID
	if id == "" {
		return ""
	}
	var docker bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1 AND kind<>'kubernetes')`, id).Scan(&docker) != nil || !docker {
		return ""
	}
	return id
}

// runnerQuery lists the runtimes live workers in groups with RunnerTag
// offer, and how many such workers there are.
const runnerQuery = `SELECT count(DISTINCT w.id),COALESCE(array_agg(DISTINCT r) FILTER (WHERE r IS NOT NULL),'{}')
 FROM workers w JOIN worker_groups g ON g.name=w.group_name LEFT JOIN LATERAL unnest(w.runtimes) r ON true
 WHERE $1=ANY(g.tags) AND w.last_seen>now()-interval '60 seconds'`

// runner reports the bundled runner's live workers and their runtimes.
// Without the workers module's tables it reports none.
func (m *Module) runner(ctx context.Context) RunnerStatus {
	s := RunnerStatus{Tag: RunnerTag, Runtimes: []string{}}
	if err := m.DB.QueryRow(ctx, runnerQuery, RunnerTag).Scan(&s.Workers, &s.Runtimes); err != nil {
		return RunnerStatus{Tag: RunnerTag, Runtimes: []string{}}
	}
	return s
}

// runnerOffers reports whether a live bundled runner has the runtime's
// interpreter.
func (m *Module) runnerOffers(ctx context.Context, runtime string) bool {
	for _, r := range m.runner(ctx).Runtimes {
		if r == runtime {
			return true
		}
	}
	return false
}

// route decides where a run of an Action with these settings goes now.
func (m *Module) route(ctx context.Context, rt Runtime, s Settings) (Route, error) {
	if rt.Kind != "container" || s.Where(rt) != PlacementCore || s.Tag != "" {
		return chooseRoute(rt, s, false, "")
	}
	return chooseRoute(rt, s, m.runnerOffers(ctx, rt.ID), m.defaultServer(ctx))
}

func (m *Module) getPlacement(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := m.storedPlacement(r.Context())
	out.Runner = m.runner(r.Context())
	platform.JSON(w, 200, out)
}

func (m *Module) savePlacement(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PlacementSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	in.DefaultEnvironmentID = strings.TrimSpace(in.DefaultEnvironmentID)
	if in.DefaultEnvironmentID != "" {
		var docker bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1 AND kind<>'kubernetes')`, in.DefaultEnvironmentID).Scan(&docker) != nil || !docker {
			platform.Error(w, 400, "Choose a Docker Server, or none")
			return
		}
	}
	b, _ := json.Marshal(map[string]string{"defaultEnvironmentId": in.DefaultEnvironmentID})
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO settings(key,value) VALUES('scriptPlacement',$1) ON CONFLICT(key) DO UPDATE SET value=$1`, b); err != nil {
		platform.Error(w, 500, "Could not save where scripts run")
		return
	}
	platform.Audit(m.DB, r, "actions.placement.save", "scriptPlacement", "success")
	m.getPlacement(w, r)
}

// hasDependencies reports a run that installs packages. The bundled runner
// installs none yet, so such runs of scripts on WeManageIt use the Default
// Docker Server for Container Runtimes, which installs them into /deps.
func hasDependencies(man *Manifest) bool {
	return man != nil && len(man.Deps) > 0
}

var errDependenciesNeedServer = errors.New("This script installs dependencies, which the bundled runner does not do yet, and no Default Docker Server for Container Runtimes is set. " +
	"Set one in Script Isolation (Instance Defaults and Requirement… in a Script's Settings), or choose Container on a Server in this Script's Settings")

// errDefaultServerAccess refuses the Default Docker Server to a run whose
// actor may not execute on it.
var errDefaultServerAccess = errors.New("No runner took this run, and the person it runs as has no execute access to the Default Docker Server for Container Runtimes. " +
	"An administrator can grant that access, start the bundled runner, or choose Container on a Server the person may use")

// defaultServerAccess decides whether a run may fall back to the default
// Docker server: an instance administrator's own run always may; a run
// through a delegation (a workspace role, rights or permissions) only when
// its actor may execute on that server.
func defaultServerAccess(delegated bool, permitted func() bool) error {
	if !delegated || permitted() {
		return nil
	}
	return errDefaultServerAccess
}

// defaultServerAllowed applies defaultServerAccess to a run's job and
// actor.
func (m *Module) defaultServerAllowed(ctx context.Context, job, user, env string) error {
	return defaultServerAccess(m.delegated(ctx, job), func() bool {
		return m.Permits != nil && user != "" && m.Permits(ctx, user, "server:"+env+":execute")
	})
}

// placementMigration writes the placement of container-runtime Actions
// saved before placements existed, as Settings.Where reads it: a Docker
// server is a container on it, anything else (a worker tag, or nothing)
// runs from WeManageIt. Rows that have a placement are left alone, so it
// runs at every start without changing anything twice.
const placementMigration = `UPDATE actions SET settings=settings||jsonb_build_object('placement',
 CASE WHEN COALESCE(settings->>'environmentId','')<>'' THEN 'container' ELSE 'core' END)
 WHERE runtime=ANY($1) AND NOT settings ? 'placement'`

// containerRuntimeIDs are the runtimes with a placement choice.
func containerRuntimeIDs() []string {
	out := []string{}
	for _, rt := range Runtimes {
		if rt.Kind == "container" {
			out = append(out, rt.ID)
		}
	}
	return out
}

// routeTimeout bounds the lookups that route a run as it is queued.
const routeTimeout = 3 * time.Second
