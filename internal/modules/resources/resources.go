// Package resources organizes everything WeManageIt manages: tags,
// descriptions and quick links on any resource, a paged catalog, global
// search and the dashboard summary.
package resources

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

type Module struct {
	DB *pgxpool.Pool
	// Containers lists an environment's containers for search.
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// Sites finds the websites a user can open, for search.
	Sites func(ctx context.Context, u platform.User, q string, limit int) ([]Result, error)
	// Services lists the services each saved stack declares.
	Services func(ctx context.Context) ([]stacks.StackServices, error)
	// Asleep reports whether an asynchronous server is between check-ins.
	Asleep func(ctx context.Context, id string) bool
	// Backups counts enabled backup policies, those needing attention, and
	// those whose last run failed.
	Backups func(ctx context.Context) (policies, attention, failing int, err error)
	// CoreCertificate is when Core's HTTPS certificate expires, or nil when
	// Core serves plain HTTP.
	CoreCertificate func() *time.Time
	// Unencrypted counts network paths that carry data in plain text (see
	// the encryption module).
	Unencrypted func(ctx context.Context) int
	// Approvals lists the waiting approvals a user may answer.
	Approvals func(ctx context.Context, u platform.User) ([]WaitingApproval, error)
	// Vulnerabilities counts the open findings in a user's scope that call
	// for action.
	Vulnerabilities func(ctx context.Context, u platform.User) (VulnerabilityCounts, error)
}

// Link is a quick link shown with a resource, such as a runbook or dashboard.
type Link struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Resource is a catalog entry with its organization details.
type Resource struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Context places the resource: a stack's environment, a repository's URL.
	Context     string   `json:"context"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Links       []Link   `json:"links"`
}

// Details are the editable organization fields of a resource.
type Details struct {
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Links       []Link   `json:"links"`
}

// Page is one page of the catalog.
type Page struct {
	Items  []Resource     `json:"items"`
	Total  int            `json:"total"`
	Offset int            `json:"offset"`
	Limit  int            `json:"limit"`
	Kinds  map[string]int `json:"kinds"`
	Tags   []string       `json:"tags"`
}

// Kinds are the catalogued resource kinds. Environments (including servers)
// are visible to every role; the rest are administrator resources.
var Kinds = []string{"environment", "stack", "repository", "checkout", "build", "builder", "sync", "automation", "procedure", "action", "flow", "schedule", "registry", "webhook"}

const schema = `CREATE TABLE resource_metadata(kind text NOT NULL,id text NOT NULL,description text NOT NULL DEFAULT '',
 tags text[] NOT NULL DEFAULT '{}',links jsonb NOT NULL DEFAULT '[]',updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '',
 PRIMARY KEY(kind,id));
CREATE INDEX resource_metadata_tags ON resource_metadata USING gin(tags);`

// catalogFor joins every resource table with its organization details.
// Environment tags stay in the environments table, which servers and
// onboarding keys already use; the rest live in resource_metadata.
//
// A stack, checkout or build is placed by its server's name, and server
// holds that server's ID. servers is the parameter holding the servers the
// person may read (NULL for all): the context of an entry on any other
// server is empty, so it is never shown, matched, sorted on or counted. A
// grant on a stack does not reveal its server.
func catalogFor(servers string) string {
	return `WITH base(kind,id,name,context,tags,description,server) AS (
 SELECT 'environment',e.id::text,e.name,CASE WHEN e.kind='kubernetes' THEN 'Kubernetes cluster' WHEN e.endpoint LIKE 'agent://%' THEN 'Server' ELSE 'Docker engine' END,e.tags,'',NULL::text FROM environments e
 UNION ALL SELECT 'stack',s.id::text,s.name,e.name,NULL::text[],'',e.id::text FROM stacks s JOIN environments e ON e.id=s.environment_id
 UNION ALL SELECT 'repository',id::text,name,url,NULL,'',NULL FROM git_repositories
 UNION ALL SELECT 'checkout',c.id::text,c.name,COALESCE(e.name,'Builder '||bl.name),NULL,'',e.id::text FROM checkouts c LEFT JOIN environments e ON e.id=c.environment_id LEFT JOIN builders bl ON bl.id=c.builder_id
 UNION ALL SELECT 'build',b.id::text,b.name,COALESCE(e.name,'Builder '||bl.name),NULL,'',e.id::text FROM builds b LEFT JOIN environments e ON e.id=b.environment_id LEFT JOIN builders bl ON bl.id=b.builder_id
 UNION ALL SELECT 'builder',id::text,name,CASE kind WHEN 'aws' THEN 'AWS instances' ELSE 'Server pool' END,NULL,'',NULL FROM builders
 UNION ALL SELECT 'sync',id::text,name,path,NULL,'',NULL FROM gitops_syncs
 UNION ALL SELECT 'automation',a.id::text,COALESCE(r.name,g.name,''),CASE a.target_kind WHEN 'sync' THEN 'Resource sync' ELSE 'Git repository' END,NULL,'',NULL FROM gitops_automations a
  LEFT JOIN git_repositories r ON a.target_kind='repository' AND r.id=a.target_id LEFT JOIN gitops_syncs g ON a.target_kind='sync' AND g.id=a.target_id
 UNION ALL SELECT 'procedure',id::text,name,'',NULL,description,NULL FROM procedures
 UNION ALL SELECT 'action',id::text,name,'',NULL,description,NULL FROM actions
 UNION ALL SELECT 'flow',id::text,name,'',NULL,description,NULL FROM flows
 UNION ALL SELECT 'schedule',id::text,name,expression,NULL,'',NULL FROM schedules
 UNION ALL SELECT 'registry',id::text,name,address,NULL,'',NULL FROM registries
 UNION ALL SELECT 'webhook',id::text,name,action,NULL,'',NULL FROM webhook_triggers
), catalog AS (
 SELECT b.kind,b.id,b.name,CASE WHEN b.server IS NULL OR ` + servers + `::text[] IS NULL OR b.server=ANY(` + servers + `::text[]) THEN b.context ELSE '' END AS context,
  COALESCE(b.tags,m.tags,'{}'::text[]) AS tags,COALESCE(NULLIF(m.description,''),b.description) AS description,COALESCE(m.links,'[]'::jsonb) AS links
 FROM base b LEFT JOIN resource_metadata m ON m.kind=b.kind AND m.id=b.id
)`
}

// catalog is the catalog with every context, for administrators.
var catalog = catalogFor("NULL")

func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.resources.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='resources' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('resources',1);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/resources", m.list)
	mux.HandleFunc("PUT /api/resources/{kind}/{id}", m.update)
	mux.HandleFunc("GET /api/search", m.search)
	mux.HandleFunc("GET /api/summary", m.summary)
	mux.HandleFunc("GET /api/attention", m.attention)
}

// escape escapes a search term for ILIKE.
func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

// like matches a search term anywhere.
func like(s string) string { return "%" + escape(s) + "%" }

// filter is the WHERE clause shared by the catalog list and search: $1 kind,
// $2 administrator, $3 tag, $4 search pattern, and scope the parameter
// holding the entries (kind/id) the person may read, NULL for all.
func filter(scope string) string {
	return ` WHERE ($1='' OR kind=$1) AND ($2::boolean OR kind='environment') AND ($3='' OR tags @> ARRAY[$3]::text[])
 AND ($4='' OR name ILIKE $4 OR description ILIKE $4 OR context ILIKE $4 OR array_to_string(tags,' ') ILIKE $4 OR links::text ILIKE $4)
 AND (` + scope + `::text[] IS NULL OR kind||'/'||id=ANY(` + scope + `))`
}

// permissionKinds maps catalog kinds to the permission kinds that scope
// them in resource mode; other kinds keep the role's access.
var permissionKinds = map[string]string{"environment": "server", "stack": "stack", "repository": "repository", "checkout": "checkout", "build": "build", "procedure": "procedure", "registry": "registry"}

// scope lists the catalog entries (kind/id) the person may read, and the
// servers (environment IDs) they may read, whose names may place other
// entries. Both are nil when their role's view is not narrowed (outside
// resource mode, and for administrators).
func (m *Module) scope(r *http.Request, admin bool) (entries, servers []string, err error) {
	reach := platform.Reaching(r, "read")
	if platform.Everything(reach) {
		return nil, nil, nil
	}
	rows, err := m.DB.Query(r.Context(), catalog+`SELECT kind,id FROM base WHERE $1::boolean OR kind='environment'`, admin)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	entries, servers = []string{}, []string{}
	for rows.Next() {
		var kind, id string
		if err := rows.Scan(&kind, &id); err != nil {
			return nil, nil, err
		}
		p, ok := permissionKinds[kind]
		if !ok || reach(p, id) {
			entries = append(entries, kind+"/"+id)
		}
		if kind == "environment" && reach("server", id) {
			servers = append(servers, id)
		}
	}
	return entries, servers, rows.Err()
}

func scan(rows pgx.Rows) (Resource, error) {
	var r Resource
	var links []byte
	err := rows.Scan(&r.Kind, &r.ID, &r.Name, &r.Context, &r.Tags, &r.Description, &links)
	if err == nil {
		err = json.Unmarshal(links, &r.Links)
	}
	if r.Tags == nil {
		r.Tags = []string{}
	}
	if r.Links == nil {
		r.Links = []Link{}
	}
	return r, err
}

// list returns a page of the catalog, filtered by kind, tag and text and
// sorted by Core.
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	limit, offset, sort, desc, err := containers.Paging(r, 500, "name", "kind", "context")
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	q := r.URL.Query()
	kind, tag, text := q.Get("kind"), q.Get("tag"), strings.TrimSpace(q.Get("q"))
	if kind != "" && !slices.Contains(Kinds, kind) {
		platform.Error(w, 400, "kind must be one of "+strings.Join(Kinds, ", "))
		return
	}
	pattern := ""
	if text != "" {
		pattern = like(text)
	}
	admin := platform.CurrentUser(r).Role == "admin"
	scope, servers, err := m.scope(r, admin)
	if err != nil {
		platform.Error(w, 500, "Could not load resources")
		return
	}
	order := map[string]string{"name": "lower(name)", "kind": "kind", "context": "lower(context)"}[sort]
	direction := " ASC"
	if desc {
		direction = " DESC"
	}
	rows, err := m.DB.Query(r.Context(), catalogFor("$8")+`SELECT kind,id,name,context,tags,description,links FROM catalog`+filter("$7")+
		` ORDER BY `+order+direction+`,lower(name)`+direction+`,id LIMIT $5 OFFSET $6`, kind, admin, tag, pattern, limit, offset, scope, servers)
	if err != nil {
		platform.Error(w, 500, "Could not load resources")
		return
	}
	out := Page{Items: []Resource{}, Offset: offset, Limit: limit, Kinds: map[string]int{}, Tags: []string{}}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read resources")
			return
		}
		out.Items = append(out.Items, item)
	}
	rows.Close()
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load resources")
		return
	}
	// Kind counts for the current tag and text, and every tag in use.
	if err = m.DB.QueryRow(r.Context(), catalogFor("$6")+`SELECT COALESCE(jsonb_object_agg(kind,n),'{}'),COALESCE(sum(n) FILTER (WHERE $1='' OR kind=$1),0)::int,
 COALESCE((SELECT array_agg(DISTINCT t ORDER BY t) FROM catalog, unnest(tags) t WHERE ($2::boolean OR kind='environment') AND ($5::text[] IS NULL OR kind||'/'||id=ANY($5))),'{}')
 FROM (SELECT kind,count(*) n FROM catalog`+strings.Replace(filter("$5"), "($1='' OR kind=$1) AND ", "", 1)+` GROUP BY kind) k`,
		kind, admin, tag, pattern, scope, servers).Scan(&out.Kinds, &out.Total, &out.Tags); err != nil {
		platform.Error(w, 500, "Could not count resources")
		return
	}
	platform.JSON(w, 200, out)
}

// Validate checks and normalizes details, for other modules that keep
// them (the inventory).
func (in *Details) Validate() error { return in.validate() }

func (in *Details) validate() error {
	in.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(in.Description) > 500 {
		return errors.New("Keep the description to 500 characters")
	}
	tags := []string{}
	for _, t := range in.Tags {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	if len(tags) > 20 {
		return errors.New("Maximum 20 tags")
	}
	for _, t := range tags {
		if utf8.RuneCountInString(t) > 40 {
			return errors.New("Tags must be 40 characters or fewer")
		}
	}
	in.Tags = tags
	if len(in.Links) > 10 {
		return errors.New("Add at most 10 quick links")
	}
	if in.Links == nil {
		in.Links = []Link{}
	}
	for i, l := range in.Links {
		l.Title, l.URL = strings.TrimSpace(l.Title), strings.TrimSpace(l.URL)
		u, err := url.Parse(l.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(l.URL) > 2048 {
			return errors.New("Quick links need an http or https address")
		}
		if l.Title == "" {
			l.Title = u.Host
		}
		if utf8.RuneCountInString(l.Title) > 60 {
			return errors.New("Quick link titles must be 60 characters or fewer")
		}
		in.Links[i] = l
	}
	return nil
}

// update replaces a resource's description, tags and quick links.
func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	kind, id := r.PathValue("kind"), r.PathValue("id")
	var in Details
	if !slices.Contains(Kinds, kind) {
		platform.Error(w, 404, "Unknown resource kind")
		return
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save details")
		return
	}
	defer tx.Rollback(r.Context())
	var exists bool
	if err = tx.QueryRow(r.Context(), catalog+`SELECT EXISTS(SELECT 1 FROM catalog WHERE kind=$1 AND id=$2)`, kind, id).Scan(&exists); err != nil || !exists {
		platform.Error(w, 404, "Resource not found")
		return
	}
	tags := in.Tags
	if kind == "environment" {
		if _, err = tx.Exec(r.Context(), `UPDATE environments SET tags=$2 WHERE id=$1::uuid`, id, in.Tags); err != nil {
			platform.Error(w, 500, "Could not save tags")
			return
		}
		tags = []string{}
	}
	links, _ := json.Marshal(in.Links)
	if _, err = tx.Exec(r.Context(), `INSERT INTO resource_metadata(kind,id,description,tags,links,updated_by) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(kind,id) DO UPDATE SET description=$3,tags=$4,links=$5,updated_at=now(),updated_by=$6`, kind, id, in.Description, tags, links, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save details")
		return
	}
	// Forget details of catalog resources that no longer exist. Rows of
	// other kinds belong to the inventory, keyed by its asset keys.
	if _, err = tx.Exec(r.Context(), catalog+`DELETE FROM resource_metadata m WHERE m.kind=ANY($1) AND NOT EXISTS(SELECT 1 FROM base b WHERE b.kind=m.kind AND b.id=m.id)`, Kinds); err != nil {
		platform.Error(w, 500, "Could not save details")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save details")
		return
	}
	platform.Audit(m.DB, r, "resource.update", kind+"/"+id, "success")
	platform.JSON(w, 200, in)
}
