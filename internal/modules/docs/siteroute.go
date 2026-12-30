package docs

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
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
	// Caches and Protects say the plugin can cache the site, and put a
	// bot check and rate limit in front of it.
	Caches   bool `json:"caches"`
	Protects bool `json:"protects"`
}

// SiteRouting is what the site's Route Through panel shows.
type SiteRouting struct {
	// Via is the chosen router ("" for none); Target the address the route
	// sends readers to ("" for DefaultTarget).
	Via    string `json:"via"`
	Target string `json:"target"`
	// Cache has the router's shared cache hold the site's pages and files,
	// cleared when what readers see changes; Protect has it check for bots
	// and limit each client's requests.
	Cache   bool `json:"cache"`
	Protect bool `json:"protect"`
	// PurgedAt is when the cache was last cleared, PurgeError why the last
	// try failed.
	PurgedAt   *time.Time `json:"purgedAt"`
	PurgeError string     `json:"purgeError"`
	// DefaultTarget is Core's public address, used when Target is empty.
	DefaultTarget string `json:"defaultTarget"`
	// State is none, applying (an attempt started), made, failed or
	// waiting (a change freeze); Host the name a route was made or
	// attempted for, Note what the plugin said it made, Error why the last
	// try failed or waits.
	State   string       `json:"state"`
	Host    string       `json:"host"`
	Note    string       `json:"note"`
	Error   string       `json:"error"`
	At      *time.Time   `json:"at"`
	Routers []SiteRouter `json:"routers"`
	Version int          `json:"version"`
	// Notice, after Forget Route, says what may be left at the provider.
	Notice string `json:"notice,omitempty"`
}

// SiteRouteInput chooses how a site's host name is routed: Via is one of
// the routers ("" for none), Target where the route sends readers ("" for
// Core's public address), and Version the one read.
type SiteRouteInput struct {
	Via     string `json:"via"`
	Target  string `json:"target"`
	Cache   bool   `json:"cache"`
	Protect bool   `json:"protect"`
	Version int    `json:"version"`
}

// SiteRouteForget forgets the route Core made or attempted: Version is the
// one read.
type SiteRouteForget struct {
	Version int `json:"version"`
}

// schemaV12 keeps each site's route (WMI-2308). route_via and
// route_target are the administrator's choice, and route_by_id and
// route_by the administrator who saved it, whom background changes are
// attributed to; route_made_via, route_host, route_made_target and
// route_id what was made or attempted, so a route is taken away through
// the connection that made it even after the choice changed, or after an
// attempt that failed part-way.
const schemaV12 = `ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_via text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_target text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_by_id text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_by text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_made_via text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_host text NOT NULL DEFAULT '';
ALTER TABLE docs_public_sites ADD COLUMN IF NOT EXISTS route_made_target text NOT NULL DEFAULT '';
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
	// routeRetry is how long a route that failed, or waits for a change
	// freeze, waits before it is tried again; routeBatchSize how many
	// sites one batch handles.
	routeRetry     = 15 * time.Minute
	routeBatchSize = 5
	maxRouteText   = 300
	// RouteKind is the Change Calendar kind of a background route change.
	RouteKind = "docs.site.route"
)

// routeCall bounds one plugin call; routeBudget one pass over the due
// sites, so a hanging plugin cannot hold up the rest of the Docs
// background work for long.
var routeCall, routeBudget = 30 * time.Second, 90 * time.Second

func (m *Module) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/docs/spaces/{space}/site/route", m.getRoute)
	mux.HandleFunc("PUT /api/docs/spaces/{space}/site/route", m.putRoute)
	mux.HandleFunc("POST /api/docs/spaces/{space}/site/route/forget", m.forgetRoute)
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

func (m *Module) defaultTarget(ctx context.Context) string {
	if m.DefaultTarget == nil {
		return ""
	}
	return m.DefaultTarget(ctx)
}

func (m *Module) routing(ctx context.Context, space string) (SiteRouting, error) {
	var s SiteRouting
	err := m.DB.QueryRow(ctx, `SELECT route_via,route_target,route_state,route_host,route_note,route_error,route_at,route_version,route_cache,route_protect,route_purged_at,route_purge_error FROM docs_public_sites WHERE tenant_id=$1 AND space_id=$2`,
		tenantOf(ctx), space).Scan(&s.Via, &s.Target, &s.State, &s.Host, &s.Note, &s.Error, &s.At, &s.Version, &s.Cache, &s.Protect, &s.PurgedAt, &s.PurgeError)
	if errors.Is(err, pgx.ErrNoRows) {
		s.State = "none"
		err = nil
	}
	s.DefaultTarget = m.defaultTarget(ctx)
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

var routeLabels = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// routeTarget checks the target: an http or https address whose host is
// a name of letter, digit and hyphen labels or an IP address, with at
// most a port (1 to 65535), no path, query, user or fragment, and not
// the site's own host name (which would send readers in a circle). It
// answers the address in lowercase.
func routeTarget(raw, siteHost string) (string, error) {
	t := strings.TrimSuffix(strings.TrimSpace(raw), "/")
	if t == "" {
		return "", errors.New("Give the address the route sends readers to, such as WeManageIt's public address")
	}
	u, err := url.Parse(t)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return "", errors.New("The target is an http or https address, such as https://wmi.example.com")
	}
	if u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || len(t) > 300 {
		return "", errors.New("The target is an address without a path, such as https://wmi.example.com")
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if strings.HasSuffix(u.Host, ":") {
		return "", errors.New("The target's port is a number from 1 to 65535")
	}
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || strings.HasPrefix(port, "0") {
			return "", errors.New("The target's port is a number from 1 to 65535")
		}
	}
	if net.ParseIP(host) == nil && (len(host) > 253 || !routeLabels.MatchString(host)) {
		return "", errors.New("The target's host is a name of letters, digits and hyphens, or an IP address")
	}
	if siteHost != "" && strings.EqualFold(host, strings.TrimSuffix(siteHost, ".")) {
		return "", errors.New("The target is the site's own host name; give WeManageIt's address instead")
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
	var siteHost string
	err = m.DB.QueryRow(ctx, `SELECT hostname FROM docs_public_sites WHERE tenant_id=$1 AND space_id=$2`, tenantOf(ctx), wd.space.ID).Scan(&siteHost)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "Save the public site first")
		return
	} else if err != nil {
		fail(w, err, "Public site")
		return
	}
	target := ""
	if in.Via != "" {
		routers := m.routers(ctx)
		i := slices.IndexFunc(routers, func(x SiteRouter) bool { return x.ID == in.Via })
		if i < 0 {
			platform.Error(w, 400, "Choose one of the plugin connections that can route a site's host name")
			return
		}
		if (in.Cache && !routers[i].Caches) || (in.Protect && !routers[i].Protects) {
			platform.Error(w, 400, "That plugin connection cannot do this in front of a site")
			return
		}
		// An empty target is Core's public address, checked as it is now
		// and kept empty, so the route follows that address.
		check := in.Target
		if strings.TrimSpace(check) == "" {
			if check = m.defaultTarget(ctx); check == "" {
				platform.Error(w, 400, "Give the address the route sends readers to: WeManageIt has no public address set")
				return
			}
		}
		if _, err = routeTarget(check, siteHost); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if strings.TrimSpace(in.Target) != "" {
			target, _ = routeTarget(in.Target, siteHost)
		}
	}
	if in.Via == "" {
		in.Cache, in.Protect = false, false
	}
	u := platform.CurrentUser(r)
	tag, err := m.DB.Exec(ctx, `UPDATE docs_public_sites SET route_via=$3,route_target=$4,route_cache=$8,route_protect=$9,route_version=route_version+1,route_by_id=$6,route_by=$7,
 route_at=CASE WHEN route_via=$3 AND route_target=$4 AND route_cache=$8 AND route_protect=$9 THEN route_at ELSE NULL END
 WHERE tenant_id=$1 AND space_id=$2 AND route_version=$5`, tenantOf(ctx), wd.space.ID, in.Via, target, in.Version, u.ID, u.Username, in.Cache, in.Protect)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone changed the route meanwhile; reload and try again")
		return
	}
	m.audit(r, "docs.site.route", wd.space.ID)
	m.wakeUp()
	s, err := m.routing(ctx, wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	platform.JSON(w, 200, s)
}

// forgetRoute stops tracking what was made or attempted, for a route
// whose removal keeps failing (the plugin was uninstalled, the connection
// deleted): Core clears the choice too, so nothing is made again until
// someone chooses. Whatever the plugin made may still exist; the answer
// says so. It needs a recent sign-in.
func (m *Module) forgetRoute(w http.ResponseWriter, r *http.Request) {
	wd, err := m.routeAdmin(r)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	var in SiteRouteForget
	if !platform.Decode(w, r, &in) {
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	ctx := r.Context()
	var host, via string
	err = m.DB.QueryRow(ctx, `UPDATE docs_public_sites s SET route_via='',route_target='',route_cache=false,route_protect=false,route_made_options='',route_made_via='',route_host='',route_made_target='',route_id='',
 route_state='none',route_note='',route_error='',route_at=now(),route_version=s.route_version+1
 FROM docs_public_sites o WHERE o.tenant_id=s.tenant_id AND o.space_id=s.space_id AND s.tenant_id=$1 AND s.space_id=$2 AND s.route_version=$3
 RETURNING o.route_host,o.route_made_via`, tenantOf(ctx), wd.space.ID, in.Version).Scan(&host, &via)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "Someone changed the route meanwhile; reload and try again")
		return
	} else if err != nil {
		fail(w, err, "Public site")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "docs.site.route.forget", wd.space.ID, "success", map[string]string{"host": host, "connection": via}))
	s, err := m.routing(ctx, wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	s.Notice = "WeManageIt no longer keeps a route for this site."
	if host != "" {
		s.Notice = "WeManageIt no longer keeps the route for " + host + ". What the plugin made for it may still exist at the proxy or DNS host: remove it there yourself."
	}
	platform.JSON(w, 200, s)
}

// routeDue is a site whose route is not what it should be.
type routeDue struct {
	t                             int64
	space, want, via, target      string
	madeVia, host, madeTarget, id string
	byID, by                      string
	opts                          RouteOptions
}

// routeBatch brings a few sites' routes to what they should be: a route
// for the proved host name of an online site of a Public space whose
// administrator chose a connection, to the chosen target, and none
// otherwise. It removes before it makes; a failure, or a change freeze,
// is kept on the site and tried again after routeRetry. The background
// work runs on the leader only, so one Core routes a site at a time, and
// it runs after the other Docs work, within routeBudget.
func (m *Module) routeBatch(ctx context.Context) (int, error) {
	if m.RouteApply == nil || m.RouteRemove == nil {
		return 0, nil
	}
	var list []routeDue
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH want AS (
 SELECT s.tenant_id,s.space_id,
  CASE WHEN s.route_via<>'' AND s.host_state='verified' AND s.hostname<>'' AND s.enabled AND sp.visibility='public' AND sp.deleted_at IS NULL THEN s.hostname ELSE '' END AS host
 FROM docs_public_sites s JOIN docs_spaces sp ON sp.id=s.space_id AND sp.tenant_id=s.tenant_id
 WHERE s.route_via<>'' OR s.route_host<>'')
SELECT s.tenant_id,s.space_id::text,w.host,s.route_via,s.route_target,s.route_made_via,s.route_host,s.route_made_target,s.route_id,s.route_by_id,s.route_by,s.route_cache,s.route_protect
 FROM want w JOIN docs_public_sites s ON s.tenant_id=w.tenant_id AND s.space_id=w.space_id
 WHERE (w.host<>s.route_host OR (w.host<>'' AND (s.route_made_via<>s.route_via OR s.route_made_target<>s.route_target OR s.route_made_options<>`+wantOptions+` OR s.route_state<>'made')))
 AND (s.route_state NOT IN ('failed','waiting') OR s.route_at IS NULL OR s.route_at<now()-make_interval(secs=>$1))
 ORDER BY s.route_at NULLS FIRST LIMIT $2`, routeRetry.Seconds(), routeBatchSize)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d routeDue
			if err := rows.Scan(&d.t, &d.space, &d.want, &d.via, &d.target, &d.madeVia, &d.host, &d.madeTarget, &d.id, &d.byID, &d.by, &d.opts.Cache, &d.opts.Protect); err != nil {
				rows.Close()
				return err
			}
			list = append(list, d)
		}
		rows.Close()
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	end := time.Now().Add(routeBudget)
	for _, d := range list {
		if ctx.Err() != nil || time.Now().After(end) {
			// The rest are found again by the next pass.
			break
		}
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
// what should be, and records the outcome on the site. Each change asks
// the Change Calendar first and is audited for the administrator who
// saved the choice.
func (m *Module) route(ctx context.Context, d routeDue) {
	// A result that cannot be written is found again by the next pass.
	save := func(sql string, args ...any) { _, _ = m.DB.Exec(ctx, sql, append([]any{d.t, d.space}, args...)...) }
	failed := func(msg string) {
		save(`UPDATE docs_public_sites SET route_state='failed',route_error=$3,route_at=now() WHERE tenant_id=$1 AND space_id=$2`, clipRoute(msg))
	}
	actor := platform.User{ID: d.byID, Username: d.by, Role: "admin"}
	audit := func(action, host, via, outcome string, err error) {
		details := map[string]string{"host": host, "connection": via}
		if err != nil {
			details["error"] = clipRoute(err.Error())
		}
		by := d.by
		if by == "" {
			by = "system"
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: by + " via Docs routes", ActorID: d.byID, Action: action, Resource: d.space, Outcome: outcome, Details: details})
	}
	// gate holds a change during a freeze: the site waits and is tried
	// again after routeRetry.
	gate := func(host string) bool {
		if m.RouteGate == nil {
			return true
		}
		if err := m.RouteGate(ctx, actor, RouteKind, "Route for "+host); err != nil {
			save(`UPDATE docs_public_sites SET route_state='waiting',route_error=$3,route_at=now() WHERE tenant_id=$1 AND space_id=$2`,
				clipRoute("Waiting for the Change Calendar: "+err.Error()))
			return false
		}
		return true
	}
	call := func(f func(context.Context) error) error {
		c, cancel := context.WithTimeout(ctx, routeCall)
		defer cancel()
		return f(c)
	}
	if d.host != "" && (d.host != d.want || d.madeVia != d.via) {
		if !gate(d.host) {
			return
		}
		err := call(func(c context.Context) error {
			return m.RouteRemove(c, d.madeVia, routeKey(d.space, d.host), d.host, d.id)
		})
		if err != nil {
			audit("docs.site.route.remove", d.host, d.madeVia, "failure", err)
			failed("Removing the route for " + d.host + " failed: " + err.Error())
			return
		}
		audit("docs.site.route.remove", d.host, d.madeVia, "success", nil)
		save(`UPDATE docs_public_sites SET route_state='none',route_made_via='',route_host='',route_made_target='',route_made_options='',route_id='',route_note='',route_error='',route_at=now() WHERE tenant_id=$1 AND space_id=$2`)
		d.host, d.id = "", ""
	}
	if d.want == "" {
		if d.host == "" {
			save(`UPDATE docs_public_sites SET route_state='none',route_error='',route_at=now() WHERE tenant_id=$1 AND space_id=$2`)
		}
		return
	}
	target := d.target
	if target == "" {
		target = m.defaultTarget(ctx)
	}
	checked, err := routeTarget(target, d.want)
	if err != nil {
		failed("Making the route for " + d.want + " failed: " + err.Error())
		return
	}
	if !gate(d.want) {
		return
	}
	// The attempt is recorded first, so a plugin that fails part-way has
	// what it made removed later through the same connection and key.
	save(`UPDATE docs_public_sites SET route_state='applying',route_made_via=$3,route_host=$4,route_error='',route_at=now() WHERE tenant_id=$1 AND space_id=$2`, d.via, d.want)
	var id, note string
	err = call(func(c context.Context) (err error) {
		id, note, err = m.RouteApply(c, d.via, routeKey(d.space, d.want), d.want, checked, d.opts)
		return err
	})
	if err != nil {
		audit("docs.site.route.apply", d.want, d.via, "failure", err)
		failed("Making the route for " + d.want + " failed: " + err.Error())
		return
	}
	audit("docs.site.route.apply", d.want, d.via, "success", nil)
	save(`UPDATE docs_public_sites SET route_state='made',route_made_target=$3,route_id=$4,route_note=$5,route_made_options=$6,route_purge_key='',route_error='',route_at=now() WHERE tenant_id=$1 AND space_id=$2`,
		d.target, id, clipRoute(note), d.opts.String())
}

func clipRoute(s string) string {
	s = strings.TrimSpace(s)
	for len(s) > maxRouteText {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}
