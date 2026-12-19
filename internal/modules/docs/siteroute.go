package docs

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Route Through (WMI-2308, docs/DOCS-WORKSPACE.md#route-through): a plugin that
// contributes siteRoute (plugin API 17) makes the reverse proxy route or
// DNS record that sends a site's own host name to WeManageIt, so nobody
// makes it by hand. An administrator chooses the plugin connection and
// the target per site; the background work (routeBatch) then makes the
// route once the name is proved, and takes it away when the name stops
// being served (claim failed or expired, the site offline, the space no
// longer public or deleted) or the choice changes. Docs names no
// provider: server.go hands it the plugins module's adapters.

// SiteRouter is a plugin connection that can route a site's host name.
type SiteRouter struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Label string `json:"label"`
}

// SiteRouting is what the site's Route Through panel shows.
type SiteRouting struct {
	// Via is the chosen router ("" for none); Target the address the route
	// sends readers to.
	Via    string `json:"via"`
	Target string `json:"target"`
	// DefaultTarget is Core's public address, offered as the target.
	DefaultTarget string `json:"defaultTarget"`
	// State is none, made or failed; Host the name a route was made for,
	// Note what the plugin said it made, Error why the last try failed.
	State   string       `json:"state"`
	Host    string       `json:"host"`
	Note    string       `json:"note"`
	Error   string       `json:"error"`
	At      *time.Time   `json:"at"`
	Routers []SiteRouter `json:"routers"`
	Version int          `json:"version"`
}

// SiteRouteInput chooses how a site's host name is routed: Via is one of
// the routers ("" for none), Target where the route sends readers, and
// Version the one read.
type SiteRouteInput struct {
	Via     string `json:"via"`
	Target  string `json:"target"`
	Version int    `json:"version"`
}

// schemaV12 keeps each site's route (WMI-2308). route_via and
// route_target are the administrator's choice; route_made_via,
// route_host and route_id what was made, so a route is taken away
// through the connection that made it even after the choice changed.
const schemaV12 = `ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_via text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_target text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_made_via text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_host text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_id text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_state text NOT NULL DEFAULT 'none';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_note text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_error text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_at timestamptz;
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_version integer NOT NULL DEFAULT 0;
INSERT INTO module_migrations VALUES('docs',12) ON CONFLICT DO NOTHING;`

// Docs schema versions 10 (the sign-in gate's constraint) and 11
// (docs_import_items.history) belong to the sign-in gate work
// (WMI-2307), which applies them in New before this. Until that work is
// combined with this branch they are placeholders: nothing here applies
// or records them, so a database this branch migrated still gets them
// from the combined code. schemaV12 depends on neither.

// migrateRoutes applies schemaV12 once.
func migrateRoutes(ctx context.Context, tx pgx.Tx) error {
	var applied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=12)`).Scan(&applied); err != nil || applied {
		return err
	}
	_, err := tx.Exec(ctx, schemaV12)
	return err
}

const (
	// routeRetry is how long a route that failed waits before it is tried
	// again; routeBatchSize how many sites one batch handles.
	routeRetry     = 15 * time.Minute
	routeBatchSize = 5
	maxRouteText   = 300
)

func (m *Module) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/docs/spaces/{space}/site/route", m.getRoute)
	mux.HandleFunc("PUT /api/docs/spaces/{space}/site/route", m.putRoute)
}

// routeAdmin is the space for a route request: its site administrators
// who are also instance administrators, since the route is made at a
// plugin connection of the whole instance.
func (m *Module) routeAdmin(r *http.Request) (*world, error) {
	wd, err := m.siteSpace(r)
	if err != nil {
		return nil, err
	}
	if platform.CurrentUser(r).Role != "admin" {
		return nil, refuse(403, "Only administrators choose how a site's host name is routed")
	}
	return wd, nil
}

func (m *Module) routers(ctx context.Context) []SiteRouter {
	if m.Routers == nil {
		return []SiteRouter{}
	}
	list, err := m.Routers(ctx)
	if err != nil || list == nil {
		return []SiteRouter{}
	}
	return list
}

func (m *Module) routing(ctx context.Context, space string) (SiteRouting, error) {
	var s SiteRouting
	err := m.DB.QueryRow(ctx, `SELECT route_via,route_target,route_state,route_host,route_note,route_error,route_at,route_version FROM docs_public_sites WHERE tenant_id=$1 AND space_id=$2`,
		tenantOf(ctx), space).Scan(&s.Via, &s.Target, &s.State, &s.Host, &s.Note, &s.Error, &s.At, &s.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		s.State = "none"
		err = nil
	}
	if m.DefaultTarget != nil {
		s.DefaultTarget = m.DefaultTarget(ctx)
	}
	s.Routers = m.routers(ctx)
	return s, err
}

func (m *Module) getRoute(w http.ResponseWriter, r *http.Request) {
	wd, err := m.routeAdmin(r)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	s, err := m.routing(r.Context(), wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	platform.JSON(w, 200, s)
}

// routeTarget checks the target: an http or https address with a host,
// and at most a port, no path, query, user or fragment.
func routeTarget(raw string) (string, error) {
	t := strings.TrimSuffix(strings.TrimSpace(raw), "/")
	u, err := url.Parse(t)
	switch {
	case t == "":
		return "", errors.New("Give the address the route sends readers to, such as WeManageIt's public address")
	case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil:
		return "", errors.New("The target is an http or https address, such as https://wmi.example.com")
	case u.Path != "" || u.RawQuery != "" || u.Fragment != "" || len(t) > 300:
		return "", errors.New("The target is an address without a path, such as https://wmi.example.com")
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

func (m *Module) putRoute(w http.ResponseWriter, r *http.Request) {
	wd, err := m.routeAdmin(r)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	var in SiteRouteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	target := ""
	if in.Via != "" {
		if !slices.ContainsFunc(m.routers(ctx), func(x SiteRouter) bool { return x.ID == in.Via }) {
			platform.Error(w, 400, "Choose one of the plugin connections that can route a site's host name")
			return
		}
		if target, err = routeTarget(in.Target); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	tag, err := m.DB.Exec(ctx, `UPDATE docs_public_sites SET route_via=$3,route_target=$4,route_version=route_version+1,
 route_at=CASE WHEN route_via=$3 AND route_target=$4 THEN route_at ELSE NULL END
 WHERE tenant_id=$1 AND space_id=$2 AND route_version=$5`, tenantOf(ctx), wd.space.ID, in.Via, target, in.Version)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM docs_public_sites WHERE tenant_id=$1 AND space_id=$2)`, tenantOf(ctx), wd.space.ID).Scan(&exists)
		if !exists {
			platform.Error(w, 409, "Save the public site first")
		} else {
			platform.Error(w, 409, "Someone changed the route meanwhile; reload and try again")
		}
		return
	}
	platform.Audit(m.DB, r, "docs.site.route", wd.space.ID, "success")
	m.wakeUp()
	s, err := m.routing(ctx, wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	platform.JSON(w, 200, s)
}

// routeDue is a site whose route is not what it should be.
type routeDue struct {
	t                        int64
	space, want, via, target string
	madeVia, host, id        string
}

// routeBatch brings a few sites' routes to what they should be: a route
// for the proved host name of an online site of a Public space whose
// administrator chose a connection, and none otherwise. It removes before
// it makes, and a failure is kept on the site and tried again after
// routeRetry. The background work runs on the leader only, so one Core
// routes a site at a time.
func (m *Module) routeBatch(ctx context.Context) (int, error) {
	if m.RouteApply == nil || m.RouteRemove == nil {
		return 0, nil
	}
	var list []routeDue
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH want AS (
 SELECT s.tenant_id,s.space_id,s.route_via,s.route_target,s.route_made_via,s.route_host,s.route_id,
  CASE WHEN s.route_via<>'' AND s.route_target<>'' AND s.host_state='verified' AND s.hostname<>'' AND s.enabled AND sp.visibility='public' AND sp.deleted_at IS NULL THEN s.hostname ELSE '' END AS host
 FROM docs_public_sites s JOIN docs_spaces sp ON sp.id=s.space_id AND sp.tenant_id=s.tenant_id
 WHERE s.route_via<>'' OR s.route_host<>'')
SELECT w.tenant_id,w.space_id::text,w.host,w.route_via,w.route_target,w.route_made_via,w.route_host,w.route_id FROM want w JOIN docs_public_sites s ON s.tenant_id=w.tenant_id AND s.space_id=w.space_id
 WHERE (w.host<>w.route_host OR (w.host<>'' AND (w.route_made_via<>w.route_via OR s.route_state<>'made')))
 AND (s.route_state<>'failed' OR s.route_at IS NULL OR s.route_at<now()-make_interval(secs=>$1))
 ORDER BY s.route_at NULLS FIRST LIMIT $2`, routeRetry.Seconds(), routeBatchSize)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d routeDue
			if err := rows.Scan(&d.t, &d.space, &d.want, &d.via, &d.target, &d.madeVia, &d.host, &d.id); err != nil {
				rows.Close()
				return err
			}
			list = append(list, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, d := range list {
		m.route(tenant.With(ctx, tenant.ID(d.t)), d)
	}
	// Failures wait for routeRetry, so a pass that only failed reports
	// nothing left to do now.
	return 0, nil
}

// routeKey is the same for the same site and host name, so a plugin
// updates what it made rather than making it twice.
func routeKey(space, host string) string { return "docs-site:" + space + ":" + host }

// route removes what was made, when it is not what should be, then makes
// what should be, and records the outcome on the site.
func (m *Module) route(ctx context.Context, d routeDue) {
	// A result that cannot be written is found again by the next pass.
	save := func(sql string, args ...any) { _, _ = m.DB.Exec(ctx, sql, append([]any{d.t, d.space}, args...)...) }
	if d.host != "" && (d.host != d.want || d.madeVia != d.via) {
		if err := m.RouteRemove(ctx, d.madeVia, routeKey(d.space, d.host), d.host, d.id); err != nil {
			save(`UPDATE docs_public_sites SET route_state='failed',route_error=$3,route_at=now() WHERE tenant_id=$1 AND space_id=$2`,
				clipRoute("Removing the route for "+d.host+" failed: "+err.Error()))
			return
		}
		save(`UPDATE docs_public_sites SET route_state='none',route_made_via='',route_host='',route_id='',route_note='',route_error='',route_at=now() WHERE tenant_id=$1 AND space_id=$2`)
		d.host, d.id = "", ""
	}
	if d.want == "" {
		if d.host == "" {
			save(`UPDATE docs_public_sites SET route_state='none',route_error='',route_at=now() WHERE tenant_id=$1 AND space_id=$2`)
		}
		return
	}
	id, note, err := m.RouteApply(ctx, d.via, routeKey(d.space, d.want), d.want, d.target)
	if err != nil {
		save(`UPDATE docs_public_sites SET route_state='failed',route_error=$3,route_at=now() WHERE tenant_id=$1 AND space_id=$2`,
			clipRoute("Making the route for "+d.want+" failed: "+err.Error()))
		return
	}
	save(`UPDATE docs_public_sites SET route_state='made',route_made_via=$3,route_host=$4,route_id=$5,route_note=$6,route_error='',route_at=now() WHERE tenant_id=$1 AND space_id=$2`,
		d.via, d.want, id, clipRoute(note))
}

func clipRoute(s string) string {
	s = strings.TrimSpace(s)
	for len(s) > maxRouteText {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}
