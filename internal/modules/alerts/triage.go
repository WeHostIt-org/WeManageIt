package alerts

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/sections"
)

// Triage: the Alerts page's list, filtered, sorted critical first, grouped
// by rule and resource, counted and paged here rather than in the browser
// (docs/ALERTS.md#triage).

// AlertGroup is the alerts of one rule about one resource that match the
// list's filters.
type AlertGroup struct {
	// Key names the group; group=<key> lists its alerts.
	Key string `json:"key"`
	// Count is how many alerts match, and Open how many of them are open.
	Count int `json:"count"`
	Open  int `json:"open"`
	// Earlier counts the resolved alerts of the same rule and resource that
	// match but that a list of open alerts leaves out; state=all lists them.
	Earlier int `json:"earlier"`
	// FirstAt and LastAt are when the first and the last of them opened.
	FirstAt time.Time `json:"firstAt"`
	LastAt  time.Time `json:"lastAt"`
	// Alert is the one that matters most: open before resolved, then the
	// highest level, then the newest.
	Alert Alert `json:"alert"`
}

// AlertCounts counts open alerts by level. The list's filters apply, except
// the level, so each count is what choosing that level lists.
type AlertCounts struct {
	Open     int `json:"open"`
	Critical int `json:"critical"`
	Warning  int `json:"warning"`
	Info     int `json:"info"`
}

// AlertScope is a Server, or another resource, that alerts are about.
type AlertScope struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Environment is the Server the resource is on, if any.
	Environment string `json:"environment"`
	Count       int    `json:"count"`
}

// AlertTriage is a page of the Alerts list: Groups when grouped, Alerts
// otherwise.
type AlertTriage struct {
	Grouped bool         `json:"grouped"`
	Groups  []AlertGroup `json:"groups"`
	Alerts  []Alert      `json:"alerts"`
	// Total is how many groups (or alerts) all pages hold, and Matching how
	// many alerts they stand for.
	Total    int         `json:"total"`
	Matching int         `json:"matching"`
	Limit    int         `json:"limit"`
	Offset   int         `json:"offset"`
	Counts   AlertCounts `json:"counts"`
	// Servers and Resources are the scopes to choose from, whatever the
	// other filters.
	Servers   []AlertScope `json:"servers"`
	Resources []AlertScope `json:"resources"`
	// Workspaces are the alerts each workspace has under the same filters,
	// whatever the workspace asked for, so a page can offer the others.
	Workspaces []AlertWorkspace `json:"workspaces"`
}

// AlertWorkspace is how many of the matching alerts belong to a workspace:
// the one with the page an alert's type is about, "" when it has none.
type AlertWorkspace struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
}

// workspaceOf is the id of the workspace a type of alert belongs to, such
// as infrastructure, or "".
func workspaceOf(alertType string) string {
	ws, _, _ := strings.Cut(sections.ForEvent("alert."+alertType), "/")
	return ws
}

// alertGroup is the SQL key of the group of alert a: its rule (the type,
// and the Observe, database, detection or response rule within it) and the
// resource it is about. An alert about no named resource groups with those
// of its own condition.
const alertGroup = `md5(concat_ws(chr(31),a.type,COALESCE(NULLIF(a.details->>'rule_uid',''),a.details->>'rule',''),COALESCE(a.environment_id::text,''),
 CASE WHEN a.resource_id<>'' OR a.resource_name<>'' THEN a.resource_kind||chr(31)||COALESCE(NULLIF(a.resource_id,''),a.resource_name) ELSE 'key'||chr(31)||a.key END))`

const levelRank = `array_position(ARRAY['info','warning','critical'],a.level)`

const alertSelect = `SELECT a.id,a.type,a.level,COALESCE(a.environment_id::text,''),COALESCE(e.name,''),a.resource_kind,a.resource_id,a.resource_name,a.title,a.message,a.started_at,a.resolved_at,a.details,
 COALESCE((SELECT json_agg(json_build_object('alerter',x.name,'event',d.event,'state',d.state,'attempts',d.attempts,'error',d.last_error,'sentAt',d.sent_at) ORDER BY d.id)
  FROM alert_deliveries d JOIN alerters x ON x.id=d.alerter_id WHERE d.alert_id=a.id),'[]')
 FROM alerts a LEFT JOIN environments e ON e.id=a.environment_id `

func scanAlert(row pgx.CollectableRow) (Alert, error) {
	var a Alert
	var deliveries []byte
	err := row.Scan(&a.ID, &a.Type, &a.Level, &a.EnvironmentID, &a.Environment, &a.ResourceKind, &a.ResourceID, &a.ResourceName, &a.Title, &a.Message, &a.StartedAt, &a.ResolvedAt, &a.Details, &deliveries)
	if err == nil {
		err = json.Unmarshal(deliveries, &a.Deliveries)
	}
	a.Workspace = workspaceOf(a.Type)
	return a, err
}

// parseLevels reads a comma-separated level filter.
func parseLevels(v string) ([]string, bool) {
	out := []string{}
	for _, l := range strings.Split(v, ",") {
		if l == "" {
			continue
		}
		if levels[l] == 0 {
			return nil, false
		}
		out = append(out, l)
	}
	return out, true
}

// triageBase picks the alerts a person may see: $1 the state, $2 whether
// they are an administrator, $3 their ID, and $4 to $8 the scopes
// visibleScopes allowed. Anything raised since those were read waits for
// the next read.
var triageBase = ` FROM alerts a LEFT JOIN environments e ON e.id=a.environment_id
 WHERE ($1='all' OR a.resolved_at IS NULL) AND ` + personal(`$2`, `$3`) + `
 AND (a.type,a.level,COALESCE(a.environment_id::text,''),a.resource_kind,a.resource_id) IN (SELECT * FROM unnest($4::text[],$5::text[],$6::text[],$7::text[],$8::text[]))`

// personal keeps account and tenant notices from other people: admin and
// user are the parameters that say who asks.
func personal(admin, user string) string {
	return `(a.type NOT IN ('identity','tenant_quota') OR ` + admin + ` OR (a.type='identity' AND a.details->>'userId'=` + user + `))`
}

// triageFilters narrows triageBase: $9 the Server, $10 the resource's kind,
// $11 its ID or name, $12 text and $13 a group's key.
const triageFilters = ` AND ($9='' OR a.environment_id::text=$9)
 AND ($10='' OR (a.resource_kind=$10 AND COALESCE(NULLIF(a.resource_id,''),a.resource_name)=$11))
 AND ($12='' OR strpos(lower(concat_ws(' ',a.title,a.message,a.resource_name,e.name,replace(a.type,'_',' '),(SELECT string_agg(d.value,' ') FROM jsonb_each_text(a.details) d))),lower($12))>0)
 AND ($13='' OR ` + alertGroup + `=$13)`

// visibleScopes reads which kinds of alert, by type, level, Server and
// resource, a person may see: as GET /api/alerts scopes its list. The rule
// is Go's (Reach, sections), so it is asked once per distinct scope and the
// answer goes back into SQL (scopeArgs), which can then count and page
// exactly.
func (m *Module) visibleScopes(ctx context.Context, tx pgx.Tx, r *http.Request) ([]Alert, error) {
	u := platform.CurrentUser(r)
	admin := u.Role == "admin"
	rows, err := tx.Query(ctx, `SELECT DISTINCT a.type,a.level,COALESCE(a.environment_id::text,''),a.resource_kind,a.resource_id FROM alerts a WHERE `+personal(`$1`, `$2`), admin, u.ID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Alert, error) {
		var a Alert
		return a, row.Scan(&a.Type, &a.Level, &a.EnvironmentID, &a.ResourceKind, &a.ResourceID)
	})
	if err != nil {
		return nil, err
	}
	if r.URL.Query().Get("include") != "hidden" {
		// Below critical, alerts from sections the person does not see are
		// left out; failing to read those leaves nothing out.
		if e, err := sections.ForUser(ctx, m.DB, u.ID); err == nil {
			list = slices.DeleteFunc(list, func(a Alert) bool { return e.Silenced("alert."+a.Type, a.Level) })
		}
	}
	return scoped(list, platform.Reaching(r, "read"), admin), nil
}

// scopeArgs are triageBase's parameters: the state, who asks and the scopes
// to read.
func scopeArgs(r *http.Request, state string, scopes []Alert) []any {
	u := platform.CurrentUser(r)
	var types, lvls, envs, kinds, ids = []string{}, []string{}, []string{}, []string{}, []string{}
	for _, a := range scopes {
		types, lvls, envs = append(types, a.Type), append(lvls, a.Level), append(envs, a.EnvironmentID)
		kinds, ids = append(kinds, a.ResourceKind), append(ids, a.ResourceID)
	}
	return []any{state, u.Role == "admin", u.ID, types, lvls, envs, kinds, ids}
}

// pageOf reads limit (1 to 200, default 50) and offset.
func pageOf(w http.ResponseWriter, r *http.Request) (limit, offset int, ok bool) {
	limit = 50
	var err error
	if v := r.URL.Query().Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > 200 {
			platform.Error(w, 400, "limit must be from 1 to 200")
			return 0, 0, false
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if offset, err = strconv.Atoi(v); err != nil || offset < 0 || offset > 1_000_000 {
			platform.Error(w, 400, "offset must be 0 or more")
			return 0, 0, false
		}
	}
	return limit, offset, true
}

// triage lists alerts for the Alerts page: open ones first, critical first
// within them, then the newest, grouped by rule and resource unless
// grouped=false or one group is asked for.
func (m *Module) triage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	if state == "" {
		state = "open"
	}
	if state != "all" && state != "open" {
		platform.Error(w, 400, "state must be open or all")
		return
	}
	lvls, ok := parseLevels(q.Get("level"))
	if !ok {
		platform.Error(w, 400, "level must be info, warning or critical, or several separated by commas")
		return
	}
	kind, resource, ok := strings.Cut(q.Get("resource"), ":")
	if kind != "" && !ok {
		platform.Error(w, 400, "resource must be a kind and an ID, such as stack:<id>")
		return
	}
	text := strings.TrimSpace(q.Get("q"))
	if len(text) > 200 {
		platform.Error(w, 400, "Search for up to 200 characters")
		return
	}
	workspace := q.Get("workspace")
	if workspace != "" && !slices.Contains(pluginkit.Areas, workspace) {
		platform.Error(w, 400, "workspace must be a workspace's ID, such as infrastructure")
		return
	}
	limit, offset, ok := pageOf(w, r)
	if !ok {
		return
	}
	group := q.Get("group")
	out := AlertTriage{Grouped: group == "" && q.Get("grouped") != "false", Groups: []AlertGroup{}, Alerts: []Alert{}, Limit: limit, Offset: offset,
		Servers: []AlertScope{}, Resources: []AlertScope{}, Workspaces: []AlertWorkspace{}}
	// One snapshot, so the counts and the rows always agree.
	err := pgx.BeginTxFunc(r.Context(), m.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return m.readTriage(r, tx, state, workspace, lvls, []any{q.Get("environment"), kind, resource, text, group}, &out)
	})
	if err != nil {
		platform.Error(w, 500, "Could not load alerts")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) readTriage(r *http.Request, tx pgx.Tx, state, workspace string, lvls []string, filters []any, out *AlertTriage) error {
	ctx := r.Context()
	scopes, err := m.visibleScopes(ctx, tx, r)
	if err != nil {
		return err
	}
	const inLevel = `(cardinality($14::text[])=0 OR a.level=ANY($14))`
	everywhere := append(append(scopeArgs(r, state, scopes), filters...), lvls)
	if out.Workspaces, err = triageWorkspaces(ctx, tx, `SELECT a.type,count(*)`+triageBase+triageFilters+` AND `+inLevel+` GROUP BY 1`, everywhere); err != nil {
		return err
	}
	if workspace != "" {
		scopes = slices.DeleteFunc(scopes, func(a Alert) bool { return workspaceOf(a.Type) != workspace })
	}
	base := scopeArgs(r, state, scopes)
	args := append(slices.Clone(base), filters...)
	args = append(args, lvls)
	var groups, alerts int
	if err = tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE a.resolved_at IS NULL),count(*) FILTER(WHERE a.resolved_at IS NULL AND a.level='critical'),
 count(*) FILTER(WHERE a.resolved_at IS NULL AND a.level='warning'),count(*) FILTER(WHERE a.resolved_at IS NULL AND a.level='info'),
 count(*) FILTER(WHERE `+inLevel+`),count(DISTINCT `+alertGroup+`) FILTER(WHERE `+inLevel+`)`+triageBase+triageFilters, args...).
		Scan(&out.Counts.Open, &out.Counts.Critical, &out.Counts.Warning, &out.Counts.Info, &alerts, &groups); err != nil {
		return err
	}
	out.Matching, out.Total = alerts, alerts
	if out.Grouped {
		out.Total = groups
	}
	if out.Servers, out.Resources, err = triageScopes(ctx, tx, base); err != nil {
		return err
	}
	matching := triageBase + triageFilters + ` AND ` + inLevel
	args = append(args, out.Limit, out.Offset)
	if !out.Grouped {
		rows, err := tx.Query(ctx, `SELECT a.id`+matching+` ORDER BY (a.resolved_at IS NULL) DESC,`+levelRank+` DESC,a.started_at DESC,a.id DESC LIMIT $15 OFFSET $16`, args...)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		found, err := alertsByID(ctx, tx, ids)
		if err != nil {
			return err
		}
		for _, id := range ids {
			out.Alerts = append(out.Alerts, found[id])
		}
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT g,n,open,first,last,top FROM (SELECT `+alertGroup+` AS g,count(*) AS n,count(*) FILTER(WHERE a.resolved_at IS NULL) AS open,
 min(a.started_at) AS first,max(a.started_at) AS last,(array_agg(a.id ORDER BY (a.resolved_at IS NULL) DESC,`+levelRank+` DESC,a.started_at DESC,a.id DESC))[1] AS top,
 COALESCE(max(`+levelRank+`) FILTER(WHERE a.resolved_at IS NULL),0) AS open_level,max(`+levelRank+`) AS level`+matching+` GROUP BY 1) x
 ORDER BY open_level DESC,level DESC,last DESC,g LIMIT $15 OFFSET $16`, args...)
	if err != nil {
		return err
	}
	keys, ids := []string{}, []int64{}
	if out.Groups, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (AlertGroup, error) {
		var g AlertGroup
		err := row.Scan(&g.Key, &g.Count, &g.Open, &g.FirstAt, &g.LastAt, &g.Alert.ID)
		keys, ids = append(keys, g.Key), append(ids, g.Alert.ID)
		return g, err
	}); err != nil {
		return err
	}
	found, err := alertsByID(ctx, tx, ids)
	if err != nil {
		return err
	}
	earlier := map[string]int{}
	if state == "open" && len(keys) > 0 {
		// The same filters, over the alerts that are resolved.
		past := slices.Clone(args[:14])
		past[0] = "all"
		rows, err := tx.Query(ctx, `SELECT `+alertGroup+`,count(*)`+matching+` AND a.resolved_at IS NOT NULL AND `+alertGroup+`=ANY($15) GROUP BY 1`, append(past, keys)...)
		if err != nil {
			return err
		}
		var key string
		var n int
		if _, err = pgx.ForEachRow(rows, []any{&key, &n}, func() error { earlier[key] = n; return nil }); err != nil {
			return err
		}
	}
	for i := range out.Groups {
		g := &out.Groups[i]
		g.Alert, g.Earlier = found[g.Alert.ID], earlier[g.Key]
	}
	return nil
}

// alertsByID reads alerts with their deliveries.
func alertsByID(ctx context.Context, tx pgx.Tx, ids []int64) (map[int64]Alert, error) {
	out := map[int64]Alert{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, alertSelect+`WHERE a.id=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanAlert)
	for _, a := range list {
		out[a.ID] = a
	}
	return out, err
}

// triageWorkspaces adds up the alerts of each type by workspace, in the
// workspaces' order.
func triageWorkspaces(ctx context.Context, tx pgx.Tx, query string, args []any) ([]AlertWorkspace, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	var kind string
	var n int
	if _, err = pgx.ForEachRow(rows, []any{&kind, &n}, func() error { counts[workspaceOf(kind)] += n; return nil }); err != nil {
		return nil, err
	}
	out := []AlertWorkspace{}
	for _, id := range append(slices.Clone(pluginkit.Areas), "") {
		if counts[id] > 0 {
			out = append(out, AlertWorkspace{ID: id, Count: counts[id]})
		}
	}
	return out, nil
}

// triageScopes lists the Servers and resources the visible alerts are
// about, by name.
func triageScopes(ctx context.Context, tx pgx.Tx, base []any) (servers, resources []AlertScope, err error) {
	servers, resources = []AlertScope{}, []AlertScope{}
	rows, err := tx.Query(ctx, `SELECT 'environment',a.environment_id::text,COALESCE(e.name,''),'',count(*)`+triageBase+` AND a.environment_id IS NOT NULL GROUP BY a.environment_id,e.name
 UNION ALL SELECT a.resource_kind,COALESCE(NULLIF(a.resource_id,''),a.resource_name),COALESCE(NULLIF(max(a.resource_name),''),max(a.resource_id)),COALESCE(max(e.name),''),count(*)`+
		triageBase+` AND a.resource_kind NOT IN ('','environment') AND (a.resource_id<>'' OR a.resource_name<>'') GROUP BY 1,2 ORDER BY 3,4,2`, base...)
	if err != nil {
		return nil, nil, err
	}
	var s AlertScope
	_, err = pgx.ForEachRow(rows, []any{&s.Kind, &s.ID, &s.Name, &s.Environment, &s.Count}, func() error {
		if s.Kind == "environment" {
			servers = append(servers, s)
		} else {
			resources = append(resources, s)
		}
		return nil
	})
	return servers, resources, err
}
