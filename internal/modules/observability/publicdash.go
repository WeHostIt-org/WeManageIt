package observability

// Public dashboards (docs/DASHBOARDS.md#public-dashboards): a dashboard's
// administrator may publish a read-only link that works without signing
// in. The link's key is random and stored only as a digest, it can be
// revoked and may expire, and the instance setting is off until an
// administrator turns it on.
//
// What a visitor can ask for is fixed by the link: the dashboard's own saved
// queries (never query text, a data source or a time range of the
// visitor's), the variable values the owner allowed, and ranges up to the
// owner's limit. Data is read as the person who shared the link, with the
// reach they had then, narrowed to what they have now: it stops when they
// lose the dashboard or are disabled. The public routes never read a
// session; cookies and Authorization headers are dropped before anything
// else runs.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
)

// SharingSettings are the instance's dashboard sharing choices.
type SharingSettings struct {
	// PublicDashboards allows public links to dashboards (off by default).
	PublicDashboards bool `json:"publicDashboards"`
	// Rendering allows PNG and PDF rendering through the Renderer add-on.
	Rendering bool `json:"rendering"`
}

// sharing is the settings' sharing block, all off when never set.
func (s Settings) sharing() SharingSettings {
	if s.Sharing == nil {
		return SharingSettings{}
	}
	return *s.Sharing
}

// PublicLink is a public dashboard link's description; its key is shown
// once, when it is made.
type PublicLink struct {
	ID           string              `json:"id"`
	DashboardID  string              `json:"dashboardId"`
	CreatedBy    string              `json:"createdBy"`
	CreatedAt    time.Time           `json:"createdAt"`
	ExpiresAt    *time.Time          `json:"expiresAt"`
	RevokedAt    *time.Time          `json:"revokedAt"`
	RevokedBy    string              `json:"revokedBy,omitempty"`
	Variables    map[string][]string `json:"variables"`
	MaxRange     int                 `json:"maxRangeSeconds"`
	DefaultRange int                 `json:"defaultRangeSeconds"`
	Refresh      int                 `json:"refreshSeconds"`
	Views        int64               `json:"views"`
	LastViewAt   *time.Time          `json:"lastViewAt"`
	// Active is false once revoked or expired.
	Active bool `json:"active"`
}

// PublicLinkInput makes a public link.
type PublicLinkInput struct {
	DashboardID string `json:"dashboardId"`
	// ExpiresHours is 0 for a link that does not expire, at most a year.
	ExpiresHours int `json:"expiresHours"`
	// Variables are the values a visitor may choose, by variable name;
	// variables left out keep the dashboard's saved value.
	Variables map[string][]string `json:"variables"`
	// MaxRangeSeconds is the longest range a visitor may ask for;
	// DefaultRangeSeconds the range the page opens with.
	MaxRangeSeconds     int `json:"maxRangeSeconds"`
	DefaultRangeSeconds int `json:"defaultRangeSeconds"`
	// RefreshSeconds is 0 (no refresh) or at least 30.
	RefreshSeconds int `json:"refreshSeconds"`
	// AcknowledgePublic confirms that anyone with the link sees the data.
	AcknowledgePublic bool `json:"acknowledgePublic"`
}

// Public link limits.
const (
	publicMinRefresh    = 30
	publicMaxExpiry     = 24 * 365
	publicMaxVariables  = 20
	publicMaxValues     = 100
	publicBodyLimit     = 64 << 10
	publicLinkPerMinute = 120
	publicAddrPerMinute = 60
	publicMaxPanels     = 100
)

// PublicRanges are the ranges (seconds) a visitor may choose from, up to
// the link's longest.
var PublicRanges = []int{300, 900, 3600, 3 * 3600, 6 * 3600, 12 * 3600, 24 * 3600, 2 * 24 * 3600, 7 * 24 * 3600, 30 * 24 * 3600}

// PublicPagePolicy is the public page's Content-Security-Policy: its own
// scripts, styles and data only, no frames (custom panels are not drawn
// there), never framed itself, no forms.
const PublicPagePolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; " +
	"connect-src 'self'; worker-src 'self' blob:; manifest-src 'self'; frame-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// publicPanelTypes are the panels a public page draws. Others (custom code,
// lists that read other pages, unknown ones) are listed as not shown.
var publicPanelTypes = map[string]bool{
	"obs.timeseries": true, "obs.stat": true, "obs.gauge": true, "obs.bargauge": true, "obs.barchart": true, "obs.table": true,
	"obs.heatmap": true, "obs.histogram": true, "obs.logs": true, "obs.traces": true, "obs.nodegraph": true, "obs.geomap": true,
	"obs.statetimeline": true, "obs.statushistory": true, "obs.text": true, "obs.piechart": true, "obs.candlestick": true,
	"obs.xychart": true, "obs.trend": true, "obs.row": true, "obs.flamegraph": true,
}

func (m *Module) registerPublic(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/observe/public-dashboards", m.listPublic)
	private.HandleFunc("POST /api/observe/public-dashboards", m.createPublic)
	private.HandleFunc("POST /api/observe/public-dashboards/{id}/revoke", m.revokePublic)
	public.HandleFunc("GET /public/api/dashboards/{key}", m.publicDashboard)
	public.HandleFunc("GET /public/api/dashboards/{key}/data", m.publicData)
}

// ---- Managing links (signed in) ----

// dashboardAccess reads a dashboard as a user: its JSON, name and the
// user's level (view, edit or admin).
func (m *Module) dashboardAccess(ctx context.Context, dashboardID, userID string) (json.RawMessage, string, string, error) {
	if m.Dashboard == nil {
		return nil, "", "", errNotFound
	}
	raw, name, err := m.Dashboard(ctx, dashboardID, userID)
	if err != nil {
		return nil, "", "", errNotFound
	}
	var d struct {
		Access string `json:"access"`
	}
	_ = json.Unmarshal(raw, &d)
	return raw, name, d.Access, nil
}

const publicColumns = `id::text, dashboard_id::text, created_by_name, created_at, expires_at, revoked_at, revoked_by,
	variables, max_range_s, default_range_s, refresh_s, views, last_view_at`

func scanPublic(row interface{ Scan(...any) error }) (PublicLink, error) {
	var l PublicLink
	var vars []byte
	err := row.Scan(&l.ID, &l.DashboardID, &l.CreatedBy, &l.CreatedAt, &l.ExpiresAt, &l.RevokedAt, &l.RevokedBy,
		&vars, &l.MaxRange, &l.DefaultRange, &l.Refresh, &l.Views, &l.LastViewAt)
	_ = json.Unmarshal(vars, &l.Variables)
	if l.Variables == nil {
		l.Variables = map[string][]string{}
	}
	l.Active = l.RevokedAt == nil && (l.ExpiresAt == nil || l.ExpiresAt.After(time.Now()))
	return l, err
}

func (m *Module) listPublic(w http.ResponseWriter, r *http.Request) {
	u := user(r)
	dash := r.URL.Query().Get("dashboard")
	q := `SELECT ` + publicColumns + ` FROM obs_public_dashboards WHERE `
	var args []any
	switch {
	case dash != "":
		if _, err := uuid.Parse(dash); err != nil {
			platform.Error(w, 400, "dashboard: a dashboard ID")
			return
		}
		// Those who administer the dashboard see all its links; others only
		// the ones they made.
		_, _, access, err := m.dashboardAccess(r.Context(), dash, u.ID)
		if err == nil && (access == "admin" || isAdmin(r)) {
			q += `dashboard_id::text=$1`
			args = []any{dash}
		} else {
			q += `dashboard_id::text=$1 AND created_by=$2`
			args = []any{dash, u.ID}
		}
	case isAdmin(r):
		q += `true`
	default:
		q += `created_by=$1`
		args = []any{u.ID}
	}
	rows, err := m.DB.Query(r.Context(), q+` ORDER BY created_at DESC LIMIT 500`, args...)
	if err != nil {
		platform.Error(w, 500, "Public links could not be read")
		return
	}
	defer rows.Close()
	links := []PublicLink{}
	for rows.Next() {
		if l, err := scanPublic(rows); err == nil {
			links = append(links, l)
		}
	}
	platform.JSON(w, 200, map[string]any{"enabled": m.Current().sharing().PublicDashboards, "links": links})
}

// validRange says whether seconds is one of the offered ranges.
func validRange(seconds int) bool { return slices.Contains(PublicRanges, seconds) }

// checkPublicInput checks a new link against the dashboard's variables.
func checkPublicInput(in *PublicLinkInput, dash json.RawMessage) string {
	switch {
	case !in.AcknowledgePublic:
		return "A public link shows this dashboard's data to anyone who has the link; confirm with acknowledgePublic"
	case in.ExpiresHours < 0 || in.ExpiresHours > publicMaxExpiry:
		return "expiresHours: 0 (never) to 8760 (a year)"
	case in.MaxRangeSeconds == 0:
		in.MaxRangeSeconds = 24 * 3600
	}
	if !validRange(in.MaxRangeSeconds) {
		return "maxRangeSeconds: one of the offered ranges, at most 30 days"
	}
	if in.DefaultRangeSeconds == 0 {
		in.DefaultRangeSeconds = min(6*3600, in.MaxRangeSeconds)
	}
	if !validRange(in.DefaultRangeSeconds) || in.DefaultRangeSeconds > in.MaxRangeSeconds {
		return "defaultRangeSeconds: one of the offered ranges, no longer than maxRangeSeconds"
	}
	if in.RefreshSeconds != 0 && (in.RefreshSeconds < publicMinRefresh || in.RefreshSeconds > 3600) {
		return "refreshSeconds: 0 (off) or 30 to 3600"
	}
	if len(in.Variables) > publicMaxVariables {
		return "variables: at most 20"
	}
	known := map[string]bool{}
	for _, v := range dashboardVariables(dash) {
		known[v.Name] = true
	}
	for name, values := range in.Variables {
		if !known[name] {
			return "variables: the dashboard has no variable " + name
		}
		if len(values) == 0 || len(values) > publicMaxValues {
			return "variables." + name + ": 1 to 100 values"
		}
		for _, v := range values {
			if len(v) > 200 || strings.ContainsAny(v, "\x00\n") {
				return "variables." + name + ": values are single lines of at most 200 characters"
			}
		}
	}
	return ""
}

func (m *Module) createPublic(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, publicBodyLimit)
	var in PublicLinkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.Current().sharing().PublicDashboards {
		platform.Error(w, 403, "Public dashboards are turned off; an administrator can turn them on in Settings, Observability")
		return
	}
	if _, err := uuid.Parse(in.DashboardID); err != nil {
		platform.Error(w, 400, "dashboardId: a dashboard ID")
		return
	}
	u := user(r)
	dash, name, access, err := m.dashboardAccess(r.Context(), in.DashboardID, u.ID)
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	if access != "admin" {
		platform.Error(w, 403, "Only the dashboard's owner, its folder's administrators and administrators make public links")
		return
	}
	if msg := checkPublicInput(&in, dash); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	// The sharer's reach now is frozen into the link; each view narrows it
	// to their reach at that time.
	metrics, logs, err := m.reachScopes(r.Context(), u.ID)
	if err != nil {
		platform.Error(w, 403, "Your access could not be determined")
		return
	}
	scope, _ := json.Marshal(frozenScope{Metrics: metrics, Logs: logs})
	vars, _ := json.Marshal(in.Variables)
	var expires *time.Time
	if in.ExpiresHours > 0 {
		t := time.Now().Add(time.Duration(in.ExpiresHours) * time.Hour)
		expires = &t
	}
	id := uuid.NewString()
	key, d := newKey()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO obs_public_dashboards(id, key_digest, dashboard_id, created_by, created_by_name, expires_at, scope, variables,
		max_range_s, default_range_s, refresh_s) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		id, d, in.DashboardID, u.ID, u.Username, expires, scope, vars, in.MaxRangeSeconds, in.DefaultRangeSeconds, in.RefreshSeconds); err != nil {
		platform.Error(w, 500, "The link could not be made")
		return
	}
	m.audit(r, "observability.public_dashboard.create", "public_dashboard:"+id, "success", map[string]any{
		"dashboard": in.DashboardID, "name": name, "expiresHours": in.ExpiresHours, "variables": len(in.Variables),
		"maxRangeSeconds": in.MaxRangeSeconds, "refreshSeconds": in.RefreshSeconds})
	m.publishNow("/observe/public-dashboards")
	platform.JSON(w, 201, map[string]string{"id": id, "key": key, "url": "/public/dashboards/" + key})
}

func (m *Module) revokePublic(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := uuid.Parse(id); err != nil {
		platform.Error(w, 404, "Link not found")
		return
	}
	u := user(r)
	var dash, by string
	if err := m.DB.QueryRow(r.Context(), `SELECT dashboard_id::text, created_by FROM obs_public_dashboards WHERE id::text=$1 AND revoked_at IS NULL`, id).Scan(&dash, &by); err != nil {
		platform.Error(w, 404, "Link not found")
		return
	}
	if by != u.ID && !isAdmin(r) {
		if _, _, access, err := m.dashboardAccess(r.Context(), dash, u.ID); err != nil || access != "admin" {
			platform.Error(w, 404, "Link not found")
			return
		}
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE obs_public_dashboards SET revoked_at=now(), revoked_by=$2 WHERE id::text=$1 AND revoked_at IS NULL`, id, u.Username); err != nil {
		platform.Error(w, 500, "The link could not be revoked")
		return
	}
	m.public.forget(id)
	m.audit(r, "observability.public_dashboard.revoke", "public_dashboard:"+id, "success", map[string]any{"dashboard": dash})
	m.publishNow("/observe/public-dashboards")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ---- Scopes ----

// frozenScope is the sharer's reach when the link was made.
type frozenScope struct {
	Metrics promql.Scope `json:"metrics"`
	Logs    promql.Scope `json:"logs"`
}

// reachScopes is a stored user's scope for metrics and traces, and for
// logs (which also need the logs permission). It fails for a disabled
// person.
func (m *Module) reachScopes(ctx context.Context, userID string) (promql.Scope, promql.Scope, error) {
	if m.ReachOf == nil {
		return promql.Scope{}, promql.Scope{}, errNotFound
	}
	reach, u, err := m.ReachOf(ctx, userID)
	if err != nil {
		return promql.Scope{}, promql.Scope{}, err
	}
	metrics, err := scopeOf(ctx, m, reach, u)
	if err != nil {
		return promql.Scope{}, promql.Scope{}, err
	}
	// Without a way to ask for the logs level, logs are out of reach.
	logs := promql.Scope{Tenants: []string{}}
	if m.ReachAt != nil {
		if lr, lu, err := m.ReachAt(ctx, userID, "read:logs"); err == nil {
			if logs, err = scopeOf(ctx, m, lr, lu); err != nil {
				return promql.Scope{}, promql.Scope{}, err
			}
		}
	}
	return metrics, logs, nil
}

// common is the values in both lists, never nil.
func common(a, b []string) []string {
	out := []string{}
	for _, x := range a {
		if slices.Contains(b, x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

// intersectScope is what both scopes reach: a link never reads more than
// its sharer could when it was made, nor more than they can now.
func intersectScope(a, b promql.Scope) promql.Scope {
	var out promql.Scope
	switch {
	case a.All && b.All:
		out.All = true
	case a.All:
		out.Environments = append([]string{}, b.Environments...)
	case b.All:
		out.Environments = append([]string{}, a.Environments...)
	default:
		out.Environments = common(a.Environments, b.Environments)
	}
	out.Instance = a.Instance && b.Instance
	switch {
	case a.Tenants == nil && b.Tenants == nil:
	case a.Tenants == nil:
		out.Tenants = append([]string{}, b.Tenants...)
	case b.Tenants == nil:
		out.Tenants = append([]string{}, a.Tenants...)
	default:
		out.Tenants = common(a.Tenants, b.Tenants)
	}
	return out
}

// ---- The public routes ----

// publicLink is a link being served.
type publicLink struct {
	id, dashboardID, sharer string
	scope                   frozenScope
	variables               map[string][]string
	maxRange, defRange      int
	refresh                 int
}

// cleanPublic drops whatever could carry a session before a public route
// runs: these routes act only as the link, never as the caller.
func cleanPublic(w http.ResponseWriter, r *http.Request) *http.Request {
	r.Header.Del("Cookie")
	r.Header.Del("Authorization")
	r.Header.Del("X-Api-Key")
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	// A fresh context: no user, no reach, nothing an earlier handler set;
	// it still ends when the request does.
	ctx, cancel := context.WithCancel(context.Background())
	context.AfterFunc(r.Context(), cancel)
	return r.WithContext(ctx)
}

// notFoundPublic is every refusal that must not say why.
func notFoundPublic(w http.ResponseWriter) { platform.Error(w, 404, "Not found") }

// openPublic finds a live link by key and checks that its sharer still
// may see the dashboard; any failure is a bare 404.
func (m *Module) openPublic(ctx context.Context, key string) (publicLink, json.RawMessage, bool) {
	var l publicLink
	if !m.Current().sharing().PublicDashboards || key == "" || len(key) > 100 {
		return l, nil, false
	}
	var scope, vars []byte
	err := m.DB.QueryRow(ctx, `SELECT id::text, dashboard_id::text, created_by, scope, variables, max_range_s, default_range_s, refresh_s
		FROM obs_public_dashboards WHERE key_digest=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`, digest(key)).
		Scan(&l.id, &l.dashboardID, &l.sharer, &scope, &vars, &l.maxRange, &l.defRange, &l.refresh)
	if err != nil {
		return l, nil, false
	}
	if json.Unmarshal(scope, &l.scope) != nil || json.Unmarshal(vars, &l.variables) != nil {
		return l, nil, false
	}
	// The sharer must still be active and still see the dashboard.
	if m.ReachOf == nil {
		return l, nil, false
	}
	if _, _, err := m.ReachOf(ctx, l.sharer); err != nil {
		return l, nil, false
	}
	dash, _, _, err := m.dashboardAccess(ctx, l.dashboardID, l.sharer)
	if err != nil {
		return l, nil, false
	}
	return l, dash, true
}

// PublicPage serves the public dashboard page, a document of its own
// without the app shell, at /public/dashboards/{key}. A key that does not
// open a live link gets a bare 404.
func (m *Module) PublicPage(file string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r = cleanPublicKeepPath(w, r)
		if !m.public.allow(r, "") {
			tooMany(w)
			return
		}
		if _, _, ok := m.openPublic(r.Context(), r.PathValue("key")); !ok {
			notFoundPublic(w)
			return
		}
		servePage(w, file, PublicPagePolicy)
	}
}

// cleanPublicKeepPath is cleanPublic for handlers registered outside this
// module's mux, which keep their path values.
func cleanPublicKeepPath(w http.ResponseWriter, r *http.Request) *http.Request {
	key := r.PathValue("key")
	addr := platform.ClientIP(r)
	r = cleanPublic(w, r)
	r.SetPathValue("key", key)
	r.RemoteAddr = addr
	return r
}

// servePage serves a built page with its own policy.
func servePage(w http.ResponseWriter, file, policy string) {
	b, err := os.ReadFile(file)
	if err != nil {
		platform.Error(w, 503, "The page is not built")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	platform.Error(w, 429, "Too many requests; try again in a minute")
}

// PublicVariable is a variable as the public page shows it: only the
// values the owner allowed.
type PublicVariable struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Values  []string `json:"values"`
	Current string   `json:"current"`
}

// PublicPanel is a panel as the public page draws it: no queries, data
// sources, links or actions.
type PublicPanel struct {
	ID              string          `json:"id"`
	Type            string          `json:"type"`
	Title           string          `json:"title"`
	Description     string          `json:"description,omitempty"`
	Options         json.RawMessage `json:"options,omitempty"`
	FieldConfig     json.RawMessage `json:"fieldConfig,omitempty"`
	Transformations json.RawMessage `json:"transformations,omitempty"`
	// Hidden says why a panel is not drawn on a public page.
	Hidden string `json:"hidden,omitempty"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	W      int    `json:"w"`
	H      int    `json:"h"`
}

// PublicDashboard is what the public page needs.
type PublicDashboard struct {
	Title          string           `json:"title"`
	Columns        int              `json:"columns"`
	TimeZone       string           `json:"timeZone"`
	Panels         []PublicPanel    `json:"panels"`
	Variables      []PublicVariable `json:"variables"`
	Ranges         []int            `json:"ranges"`
	DefaultRange   int              `json:"defaultRange"`
	RefreshSeconds int              `json:"refreshSeconds"`
}

// dashVar is a dashboard variable as stored.
type dashVar struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Type    string `json:"type"`
	Current struct {
		Value any `json:"value"`
	} `json:"current"`
	Options []struct {
		Value any `json:"value"`
	} `json:"options"`
	IncludeAll bool    `json:"includeAll"`
	AllValue   *string `json:"allValue"`
}

func dashboardVariables(dash json.RawMessage) []dashVar {
	var d struct {
		Variables []dashVar `json:"variables"`
	}
	_ = json.Unmarshal(dash, &d)
	return d.Variables
}

func texts(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// savedVar is a variable's saved value, with "All" expanded to its options.
func savedVar(v dashVar) query.Var {
	vals := texts(v.Current.Value)
	if len(vals) == 1 && vals[0] == "$__all" {
		out := query.Var{All: true}
		if v.AllValue != nil {
			out.AllValue = *v.AllValue
		}
		for _, o := range v.Options {
			for _, s := range texts(o.Value) {
				if s != "$__all" {
					out.Values = append(out.Values, s)
				}
			}
		}
		return out
	}
	return query.Var{Values: vals}
}

// sanitize removes links and actions anywhere in a panel's options or
// field configuration, so a public page offers nothing to follow or run.
func sanitize(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var walk func(any) any
	walk = func(x any) any {
		switch t := x.(type) {
		case map[string]any:
			for _, k := range []string{"links", "dataLinks", "actions", "html", "css", "script"} {
				delete(t, k)
			}
			for k, c := range t {
				t[k] = walk(c)
			}
		case []any:
			for i, c := range t {
				t[i] = walk(c)
			}
		}
		return x
	}
	b, _ := json.Marshal(walk(v))
	return b
}

// publicView builds the public page's dashboard from the stored one.
func publicView(dash json.RawMessage, l publicLink) PublicDashboard {
	var d struct {
		Name    string `json:"name"`
		Columns int    `json:"columns"`
		Time    struct {
			TimeZone string `json:"timezone"`
		} `json:"time"`
		Widgets []struct {
			ID     string          `json:"id"`
			Type   string          `json:"type"`
			Title  string          `json:"title"`
			Config json.RawMessage `json:"config"`
		} `json:"widgets"`
		Layouts map[string][]struct {
			I          string `json:"i"`
			X, Y, W, H int
		} `json:"layouts"`
	}
	_ = json.Unmarshal(dash, &d)
	out := PublicDashboard{Title: d.Name, Columns: d.Columns, TimeZone: d.Time.TimeZone, Panels: []PublicPanel{}, Variables: []PublicVariable{},
		DefaultRange: l.defRange, RefreshSeconds: l.refresh}
	if out.Columns == 0 {
		out.Columns = 12
	}
	if tz := out.TimeZone; tz == "browser" || tz == "" {
		out.TimeZone = ""
	}
	for _, r := range PublicRanges {
		if r <= l.maxRange {
			out.Ranges = append(out.Ranges, r)
		}
	}
	pos := map[string][4]int{}
	for _, it := range d.Layouts["lg"] {
		pos[it.I] = [4]int{it.X, it.Y, it.W, it.H}
	}
	for _, wd := range d.Widgets {
		if !strings.HasPrefix(wd.Type, "obs.") || len(out.Panels) >= publicMaxPanels {
			continue
		}
		var c struct {
			Title           string          `json:"title"`
			Description     string          `json:"description"`
			Options         json.RawMessage `json:"options"`
			FieldConfig     json.RawMessage `json:"fieldConfig"`
			Transformations json.RawMessage `json:"transformations"`
		}
		_ = json.Unmarshal(wd.Config, &c)
		title := wd.Title
		if title == "" {
			title = c.Title
		}
		p := PublicPanel{ID: wd.ID, Type: wd.Type, Title: title, Description: c.Description}
		g := pos[wd.ID]
		p.X, p.Y, p.W, p.H = g[0], g[1], g[2], g[3]
		if publicPanelTypes[wd.Type] {
			p.Options, p.FieldConfig, p.Transformations = sanitize(c.Options), sanitize(c.FieldConfig), sanitize(c.Transformations)
		} else {
			p.Hidden = "This panel is not shown on public dashboards."
		}
		out.Panels = append(out.Panels, p)
	}
	sort.SliceStable(out.Panels, func(i, j int) bool {
		a, b := out.Panels[i], out.Panels[j]
		return a.Y < b.Y || (a.Y == b.Y && a.X < b.X)
	})
	for _, v := range dashboardVariables(dash) {
		allowed := l.variables[v.Name]
		if len(allowed) == 0 {
			continue
		}
		cur := allowed[0]
		for _, s := range savedVar(v).Values {
			if slices.Contains(allowed, s) {
				cur = s
				break
			}
		}
		label := v.Label
		if label == "" {
			label = v.Name
		}
		out.Variables = append(out.Variables, PublicVariable{Name: v.Name, Label: label, Values: allowed, Current: cur})
	}
	return out
}

func (m *Module) publicDashboard(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	r = cleanPublicKeepPath(w, r)
	r.SetPathValue("key", key)
	l, dash, ok := m.openPublic(r.Context(), key)
	if !ok {
		if !m.public.allow(r, "") {
			tooMany(w)
			return
		}
		notFoundPublic(w)
		return
	}
	if !m.public.allow(r, l.id) {
		tooMany(w)
		return
	}
	// A view is the page opening; refreshes do not count.
	_, _ = m.DB.Exec(r.Context(), `UPDATE obs_public_dashboards SET views=views+1, last_view_at=now() WHERE id::text=$1`, l.id)
	platform.JSON(w, 200, publicView(dash, l))
}

// publicParams reads a data request's parameters: range (seconds) and
// var-<name>. Anything else, such as query text or a data source, is
// refused.
func publicParams(r *http.Request, l publicLink, dash json.RawMessage) (int, query.Vars, string) {
	q := r.URL.Query()
	rng := l.defRange
	vars := query.Vars{}
	allowed := map[string][]string{}
	for _, v := range dashboardVariables(dash) {
		vars[v.Name] = savedVar(v)
		if a := l.variables[v.Name]; len(a) > 0 {
			allowed[v.Name] = a
			// An allowed variable starts at its first allowed value unless
			// the saved one is allowed.
			cur := savedVar(v)
			keep := len(cur.Values) > 0 && !cur.All
			for _, s := range cur.Values {
				keep = keep && slices.Contains(a, s)
			}
			if !keep {
				vars[v.Name] = query.Var{Values: []string{a[0]}}
			}
		}
	}
	for k, vals := range q {
		switch {
		case k == "range":
			n, err := strconv.Atoi(vals[0])
			if err != nil || len(vals) != 1 || !validRange(n) || n > l.maxRange {
				return 0, nil, "This range is not offered"
			}
			rng = n
		case strings.HasPrefix(k, "var-"):
			name := strings.TrimPrefix(k, "var-")
			a, ok := allowed[name]
			if !ok || len(vals) > publicMaxValues {
				return 0, nil, "This variable cannot be changed here"
			}
			for _, v := range vals {
				if !slices.Contains(a, v) {
					return 0, nil, "This value is not offered"
				}
			}
			vars[name] = query.Var{Values: append([]string{}, vals...)}
		default:
			return 0, nil, "Only range and variables can be chosen"
		}
	}
	return rng, vars, ""
}

// PublicData is the data of a public dashboard's panels.
type PublicData struct {
	From   int64                           `json:"from"`
	To     int64                           `json:"to"`
	Panels map[string]map[string]RefResult `json:"panels"`
}

func (m *Module) publicData(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	raw := r.URL.RawQuery
	r = cleanPublicKeepPath(w, r)
	r.URL.RawQuery = raw
	l, dash, ok := m.openPublic(r.Context(), key)
	if !ok {
		if !m.public.allow(r, "") {
			tooMany(w)
			return
		}
		notFoundPublic(w)
		return
	}
	if !m.public.allow(r, l.id) {
		tooMany(w)
		return
	}
	rng, vars, msg := publicParams(r, l, dash)
	if msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	// The same answer is kept for the link's refresh interval (at least 30
	// seconds), so a visitor cannot make Core read faster than that.
	ckey := l.id + "|" + strconv.Itoa(rng) + "|" + canonicalVars(vars)
	window := time.Duration(max(l.refresh, publicMinRefresh)) * time.Second
	if b, ok := m.public.cached(ckey); ok {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
		return
	}
	out, err := m.runPublic(r.Context(), l, dash, rng, vars)
	if err != nil {
		notFoundPublic(w)
		return
	}
	b, _ := json.Marshal(out)
	m.public.keep(ckey, b, window)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func canonicalVars(v query.Vars) string {
	names := make([]string, 0, len(v))
	for k := range v {
		names = append(names, k)
	}
	sort.Strings(names)
	// JSON quoting keeps one choice from reading as another: the value
	// "a,b" and the two values "a" and "b" make different keys.
	pairs := make([][2]any, 0, len(names))
	for _, k := range names {
		vals := v[k].Values
		if vals == nil {
			vals = []string{}
		}
		pairs = append(pairs, [2]any{k, vals})
	}
	b, _ := json.Marshal(pairs)
	return string(b)
}

// fixedScopeKey marks a request that runs with a fixed scope and person
// (a public link, a render), so resolve and runGroup do not read the
// caller's own access.
type fixedScopeKey struct{}

type fixedScope struct {
	metrics, logs promql.Scope
	user          platform.User
}

func withFixedScope(ctx context.Context, fs fixedScope) context.Context {
	return context.WithValue(ctx, fixedScopeKey{}, fs)
}

func fixedOf(r *http.Request) (fixedScope, bool) {
	fs, ok := r.Context().Value(fixedScopeKey{}).(fixedScope)
	return fs, ok
}

// resolveFixed finds a data source for a request with a fixed scope: the
// built-in stores and data sources the person may query. The inventory,
// event and profile sources read the caller's own session, so they are not
// offered here.
func (m *Module) resolveFixed(ctx context.Context, fs fixedScope, uid string, logs bool) (sources.Source, promql.Scope, error) {
	scope := fs.metrics
	if logs {
		scope = fs.logs
	}
	switch uid {
	case query.UIDInventory, query.UIDAnnotations, query.UIDProfiles:
		return nil, scope, errForbidden
	}
	if src, ok := m.Engine.BuiltinSource(uid); ok {
		return src, scope, nil
	}
	s, err := m.source(ctx, uid)
	if err != nil {
		return nil, scope, err
	}
	if !m.canQuery(ctx, fs.user, s) {
		return nil, scope, errForbidden
	}
	src, err := m.open(ctx, s)
	return src, scope, err
}

// runPublic runs a link's panels as its sharer, within the link's frozen
// reach narrowed to the sharer's reach now.
func (m *Module) runPublic(ctx context.Context, l publicLink, dash json.RawMessage, rng int, vars query.Vars) (PublicData, error) {
	reach, u, err := m.ReachOf(ctx, l.sharer)
	if err != nil {
		return PublicData{}, err
	}
	nowMetrics, err := scopeOf(ctx, m, reach, u)
	if err != nil {
		return PublicData{}, err
	}
	nowLogs := promql.Scope{Tenants: []string{}}
	if m.ReachAt != nil {
		if lr, lu, err := m.ReachAt(ctx, l.sharer, "read:logs"); err == nil {
			if nowLogs, err = scopeOf(ctx, m, lr, lu); err != nil {
				return PublicData{}, err
			}
		}
	}
	fs := fixedScope{metrics: intersectScope(l.scope.Metrics, nowMetrics), logs: intersectScope(l.scope.Logs, nowLogs), user: u}
	out, err := m.runPanelsAs(ctx, fs, dash, time.Duration(rng)*time.Second, time.Now(), vars, "", 0)
	if err != nil {
		return out, err
	}
	scrubPublicData(&out)
	return out, nil
}

// publicDataError is the only error text a public page shows for a query.
const publicDataError = "This panel's data could not be read"

// scrubPublicData leaves a public answer with data only: no executed query
// (which holds the query text and the scope's matchers), no notices, no
// error text (which can name data sources, addresses or labels) and no
// data links in the fields' configuration.
func scrubPublicData(d *PublicData) {
	for _, refs := range d.Panels {
		for ref, res := range refs {
			if res.Error != "" {
				res.Error = publicDataError
			}
			for i := range res.Frames {
				f := &res.Frames[i]
				f.Meta.ExecutedQuery = ""
				f.Meta.Notices = nil
				for j := range f.Fields {
					if c := f.Fields[j].Config; c != nil {
						for _, k := range []string{"links", "internal"} {
							delete(c, k)
						}
					}
				}
			}
			refs[ref] = res
		}
	}
}

// runPanelsAs runs every drawn observability panel of a dashboard (or one
// panel) with a fixed scope and person, through the same query path as
// dashboards.
func (m *Module) runPanelsAs(ctx context.Context, fs fixedScope, dash json.RawMessage, rng time.Duration, to time.Time, vars query.Vars, only string, refreshMs int64) (PublicData, error) {
	timeout := time.Duration(m.Current().Budgets.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	from := to.Add(-rng)
	req := httptest.NewRequest("POST", "/internal/fixed", bytes.NewReader(nil))
	req = req.WithContext(withFixedScope(platform.WithUser(ctx, fs.user), fs))
	var d struct {
		UID     string `json:"uid"`
		Widgets []struct {
			ID     string `json:"id"`
			Type   string `json:"type"`
			Config struct {
				Datasource    json.RawMessage   `json:"datasource"`
				Targets       []json.RawMessage `json:"targets"`
				MaxDataPoints int               `json:"maxDataPoints"`
			} `json:"config"`
		} `json:"widgets"`
	}
	if err := json.Unmarshal(dash, &d); err != nil {
		return PublicData{}, err
	}
	qr := QueryRequest{Vars: vars, Dashboard: d.UID, RefreshMs: refreshMs}
	out := PublicData{From: from.UnixMilli(), To: to.UnixMilli(), Panels: map[string]map[string]RefResult{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	n := 0
	for _, wd := range d.Widgets {
		if !publicPanelTypes[wd.Type] || len(wd.Config.Targets) == 0 || (only != "" && wd.ID != only) {
			continue
		}
		if n++; n > publicMaxPanels {
			break
		}
		targets := withPanelSource(wd.Config.Targets, wd.Config.Datasource)
		points := wd.Config.MaxDataPoints
		if points <= 0 || points > 2000 {
			points = 500
		}
		id := wd.ID
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			res := m.runQueries(ctx, req, qr, targets, from, to, runOpts{maxPoints: points})
			mu.Lock()
			out.Panels[id] = res
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out, nil
}

// withPanelSource gives targets without a data source the panel's.
func withPanelSource(targets []json.RawMessage, ds json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(targets))
	for _, t := range targets {
		var tm map[string]any
		if json.Unmarshal(t, &tm) != nil {
			continue
		}
		if _, ok := tm["datasource"]; !ok && len(ds) > 0 {
			var v any
			_ = json.Unmarshal(ds, &v)
			tm["datasource"] = v
		}
		b, _ := json.Marshal(tm)
		out = append(out, b)
	}
	return out
}

// ---- Rate limits and the answer cache ----

// publicGate limits public requests per link and per address, a minute at
// a time, and keeps data answers for the link's refresh interval.
type publicGate struct {
	mu      sync.Mutex
	window  time.Time
	counts  map[string]int
	answers map[string]publicAnswer
}

type publicAnswer struct {
	body    []byte
	expires time.Time
}

// allow counts a request from r's address, and for link when given.
func (g *publicGate) allow(r *http.Request, link string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if g.counts == nil || now.Sub(g.window) >= time.Minute {
		g.window, g.counts = now, map[string]int{}
	}
	addr := "a:" + r.RemoteAddr
	if g.counts[addr] >= publicAddrPerMinute {
		return false
	}
	if link != "" && g.counts["l:"+link] >= publicLinkPerMinute {
		return false
	}
	g.counts[addr]++
	if link != "" {
		g.counts["l:"+link]++
	}
	return true
}

func (g *publicGate) cached(key string) ([]byte, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	a, ok := g.answers[key]
	if !ok || time.Now().After(a.expires) {
		return nil, false
	}
	return a.body, true
}

func (g *publicGate) keep(key string, body []byte, d time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.answers == nil {
		g.answers = map[string]publicAnswer{}
	}
	now := time.Now()
	if len(g.answers) > 1000 {
		for k, a := range g.answers {
			if now.After(a.expires) {
				delete(g.answers, k)
			}
		}
	}
	if len(g.answers) < 2000 {
		g.answers[key] = publicAnswer{body: body, expires: now.Add(d)}
	}
}

// forget drops a revoked link's kept answers.
func (g *publicGate) forget(link string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for k := range g.answers {
		if strings.HasPrefix(k, link+"|") {
			delete(g.answers, k)
		}
	}
}
