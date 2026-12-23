package software

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/vulnerabilities/software", m.fleet)
	mux.HandleFunc("GET /api/vulnerabilities/software/servers/{id}", m.server)
	mux.HandleFunc("GET /api/vulnerabilities/software/servers/{id}/export", m.exportServer)
	mux.HandleFunc("GET /api/vulnerabilities/software/stacks/{id}", m.stack)
	mux.HandleFunc("GET /api/vulnerabilities/software/stacks/{id}/export", m.exportStack)
}

// Filter narrows packages. Version is a prefix ("3.0", "3.0.*") or a
// comparison (">=3.0.0", "<3.1").
type Filter struct {
	Query, Name, Version, Ecosystem, License string
	// Server and Stack narrow the fleet view; Artifact one SBOM of a
	// Server or Stack.
	Server, Stack, Artifact string
	// PURL is a package URL in its normal form; without a version, it finds
	// every version.
	PURL string
	// Documents also finds packages in the component lists build pipelines
	// handed in, for people who see every Server.
	Documents bool
}

// plainPURL is a package URL column without its qualifiers, with the
// characters tools encode differently written out.
const plainPURL = `replace(replace(replace(replace(split_part(split_part(lower(c.purl),'?',1),'#',1),'%40','@'),'%2b','+'),'%3a',':'),'%7e','~')`

func purlClause(p string, a *args) string {
	p = strings.NewReplacer("%40", "@", "%2b", "+", "%3a", ":", "%7e", "~").Replace(strings.ToLower(p))
	col := plainPURL
	if strings.HasPrefix(p, "pkg:pypi/") {
		col = "replace(" + col + ",'_','-')"
	}
	if strings.LastIndex(p, "@") > strings.LastIndex(p, "/") {
		return col + "=" + a.add(p)
	}
	return "(" + col + "=" + a.add(p) + " OR " + col + " LIKE " + a.add(like(p)+"@%") + ")"
}

// links is where packages are: what runs, and with documents what was only
// built, which has no Server.
func (f Filter) links() string {
	if !f.Documents {
		return "vuln_links"
	}
	return `(SELECT artifact_id,environment_id,kind,resource,project FROM vuln_links UNION ALL SELECT artifact_id,NULL::uuid,'document',repository||'@'||digest,'' FROM supply_documents)`
}

func filterOf(r *http.Request) Filter {
	q := r.URL.Query()
	return Filter{Query: strings.TrimSpace(q.Get("q")), Name: strings.TrimSpace(q.Get("name")), Version: strings.TrimSpace(q.Get("version")),
		Ecosystem: strings.ToLower(strings.TrimSpace(q.Get("ecosystem"))), License: strings.TrimSpace(q.Get("license")),
		Server: q.Get("server"), Stack: q.Get("stack"), Artifact: q.Get("artifact")}
}

type args []any

func (a *args) add(v any) string {
	*a = append(*a, v)
	return "$" + strconv.Itoa(len(*a))
}

func like(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(s))
}

// versionClause compares the version_key column with a pattern.
func versionClause(col, v string, a *args) (string, error) {
	for _, op := range []string{">=", "<=", ">", "<", "="} {
		if rest, ok := strings.CutPrefix(v, op); ok {
			rest = strings.TrimSpace(rest)
			if rest == "" {
				return "", errors.New("Give a version after " + op)
			}
			if op == "=" {
				return col + "=" + a.add(VersionKey(rest)), nil
			}
			return col + op + a.add(VersionKey(rest)), nil
		}
	}
	return col + " LIKE " + a.add(like(VersionPrefix(v))+"%"), nil
}

// where builds the conditions on c (software_components).
func (f Filter) where(a *args) (string, error) {
	conds := []string{"true"}
	if f.Query != "" {
		p := a.add("%" + like(f.Query) + "%")
		conds = append(conds, "(lower(c.name) LIKE "+p+" OR lower(c.source) LIKE "+p+" OR lower(c.purl) LIKE "+p+")")
	}
	if f.Name != "" {
		p := a.add(strings.ToLower(f.Name))
		conds = append(conds, "(lower(c.name)="+p+" OR lower(c.source)="+p+")")
	}
	if f.Version != "" {
		c, err := versionClause("c.version_key", f.Version, a)
		if err != nil {
			return "", err
		}
		conds = append(conds, c)
	}
	if f.Ecosystem != "" {
		conds = append(conds, "c.ecosystem="+a.add(f.Ecosystem))
	}
	if f.License != "" {
		conds = append(conds, "EXISTS(SELECT 1 FROM unnest(c.licenses) x WHERE lower(x) LIKE "+a.add("%"+like(f.License)+"%")+")")
	}
	if f.PURL != "" {
		conds = append(conds, purlClause(f.PURL, a))
	}
	if f.Artifact != "" {
		conds = append(conds, "c.artifact_id::text="+a.add(f.Artifact))
	}
	return strings.Join(conds, " AND "), nil
}

// scopeClause limits l (vuln_links) to the Servers u may see.
func (m *Module) scopeClause(ctx context.Context, u platform.User, a *args) (string, error) {
	if m.Scope == nil {
		return "true", nil
	}
	all, envs, err := m.Scope(ctx, u)
	if err != nil {
		return "", err
	}
	if all {
		return "true", nil
	}
	if envs == nil {
		envs = []string{}
	}
	return "l.environment_id::text=ANY(" + a.add(envs) + ")", nil
}

// Use is where a package runs.
type Use struct {
	ServerID   string `json:"serverId"`
	ServerName string `json:"serverName"`
	// Kind is host, container, image, or document for a component list of an
	// image that a pipeline built.
	Kind     string `json:"kind"`
	Resource string `json:"resource"`
	StackID  string `json:"stackId,omitempty"`
	Stack    string `json:"stack,omitempty"`
}

// Group is a package at one version across the fleet.
type Group struct {
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	Ecosystem string   `json:"ecosystem"`
	PURL      string   `json:"purl"`
	Licenses  []string `json:"licenses"`
	Servers   int      `json:"servers"`
	Stacks    int      `json:"stacks"`
	// Uses lists up to 25 places the package runs.
	Uses []Use `json:"uses"`
}

// FleetPage is a page of packages across the Servers in the caller's scope.
type FleetPage struct {
	Items []Group `json:"items"`
	Total int     `json:"total"`
	// Servers is how many Servers have an inventory, Indexed when it was last
	// changed.
	Servers int        `json:"servers"`
	Indexed *time.Time `json:"indexed,omitempty"`
}

func reader(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "viewer", "operator", "admin")
}

func page(r *http.Request) (limit, offset int) {
	limit, offset = 100, 0
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 5000 {
		limit = v
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && v > 0 {
		offset = v
	}
	return
}

// Fleet lists packages grouped by name and version.
func (m *Module) Fleet(ctx context.Context, u platform.User, f Filter, limit, offset int) (FleetPage, error) {
	var a args
	where, err := f.where(&a)
	if err != nil {
		return FleetPage{}, err
	}
	scope, err := m.scopeClause(ctx, u, &a)
	if err != nil {
		return FleetPage{}, err
	}
	if f.Server != "" {
		scope += " AND l.environment_id::text=" + a.add(f.Server)
	}
	if f.Stack != "" {
		scope += " AND EXISTS(SELECT 1 FROM stacks s WHERE s.id::text=" + a.add(f.Stack) + " AND s.environment_id=l.environment_id AND s.name=l.project)"
	}
	base := `FROM software_components c JOIN ` + f.links() + ` l ON l.artifact_id=c.artifact_id WHERE ` + where + ` AND ` + scope
	out := FleetPage{Items: []Group{}}
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 `+base+` GROUP BY lower(c.name),c.version,c.ecosystem) g`, a...).Scan(&out.Total); err != nil {
		return out, err
	}
	var sa args
	sc, err := m.scopeClause(ctx, u, &sa)
	if err != nil {
		return out, err
	}
	_ = m.DB.QueryRow(ctx, `SELECT count(DISTINCT l.environment_id),max(s.indexed_at) FROM vuln_links l JOIN software_artifacts s ON s.artifact_id=l.artifact_id WHERE `+sc, sa...).Scan(&out.Servers, &out.Indexed)
	lim, off := a.add(limit), a.add(offset)
	rows, err := m.DB.Query(ctx, `SELECT min(c.name),c.version,c.ecosystem,min(c.purl),array_remove(array_agg(DISTINCT array_to_string(c.licenses,', ')),''),
 count(DISTINCT l.environment_id),count(DISTINCT st.id),
 to_jsonb((array_agg(DISTINCT jsonb_build_object('serverId',l.environment_id::text,'serverName',COALESCE(e.name,''),'kind',CASE WHEN va.kind='host' THEN 'host' ELSE l.kind END,
  'resource',CASE WHEN va.kind='host' THEN COALESCE(e.name,'') ELSE l.resource END,'stackId',COALESCE(st.id::text,''),'stack',COALESCE(st.name,''))))[1:25])
 FROM software_components c JOIN `+f.links()+` l ON l.artifact_id=c.artifact_id JOIN vuln_artifacts va ON va.id=c.artifact_id
 LEFT JOIN environments e ON e.id=l.environment_id LEFT JOIN stacks st ON st.environment_id=l.environment_id AND st.name=l.project AND l.project<>''
 WHERE `+where+` AND `+scope+` GROUP BY lower(c.name),c.version,c.ecosystem ORDER BY lower(min(c.name)),max(c.version_key) DESC LIMIT `+lim+` OFFSET `+off, a...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var g Group
		var uses []map[string]string
		if err = rows.Scan(&g.Name, &g.Version, &g.Ecosystem, &g.PURL, &g.Licenses, &g.Servers, &g.Stacks, &uses); err != nil {
			return out, err
		}
		g.Uses = useList(uses)
		out.Items = append(out.Items, g)
	}
	return out, rows.Err()
}

func useList(raw []map[string]string) []Use {
	out := make([]Use, 0, len(raw))
	seen := map[Use]bool{}
	for _, u := range raw {
		x := Use{ServerID: u["serverId"], ServerName: u["serverName"], Kind: u["kind"], Resource: u["resource"], StackID: u["stackId"], Stack: u["stack"]}
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func (m *Module) fleet(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	limit, offset := page(r)
	out, err := m.Fleet(r.Context(), platform.CurrentUser(r), filterOf(r), limit, offset)
	if err != nil {
		writeError(w, err, "Could not load the software inventory")
		return
	}
	platform.JSON(w, 200, out)
}

func writeError(w http.ResponseWriter, err error, fallback string) {
	var pe interface{ SQLState() string }
	if errors.As(err, &pe) || errors.Is(err, context.Canceled) {
		platform.Error(w, 500, fallback)
		return
	}
	platform.Error(w, 400, err.Error())
}

// Artifact is an SBOM a Server or Stack runs.
type Artifact struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	OS         string     `json:"os"`
	Components int        `json:"components"`
	Indexed    *time.Time `json:"indexed,omitempty"`
	Error      string     `json:"error,omitempty"`
	// Uses are the containers and tags using an image.
	Uses []Use `json:"uses"`
}

// Package is a package of one SBOM.
type Package struct {
	Component
	ArtifactID string `json:"artifactId"`
}

// Inventory is a Server's or Stack's software.
type Inventory struct {
	Kind      string     `json:"kind"`
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	ServerID  string     `json:"serverId"`
	Scanned   *time.Time `json:"scanned,omitempty"`
	HostError string     `json:"hostError,omitempty"`
	// Host is the last scan's host packages: covered, failed or not-agent
	// (empty before the first scan).
	Host      string     `json:"host"`
	Artifacts []Artifact `json:"artifacts"`
	Packages  []Package  `json:"packages"`
	// Total is how many packages match the filter; Packages holds a page.
	Total int `json:"total"`
	// Ecosystems are those present, for the filter.
	Ecosystems []string `json:"ecosystems"`
}

var errNotFound = errors.New("not found")

// target resolves a Server or Stack in the caller's scope to its Server
// and Compose project.
func (m *Module) target(ctx context.Context, u platform.User, kind, id string) (inv Inventory, project string, err error) {
	inv = Inventory{Kind: kind, ID: id, Artifacts: []Artifact{}, Packages: []Package{}, Ecosystems: []string{}}
	switch kind {
	case "server":
		inv.ServerID = id
		err = m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, id).Scan(&inv.Name)
	case "stack":
		err = m.DB.QueryRow(ctx, `SELECT environment_id::text,name FROM stacks WHERE id::text=$1`, id).Scan(&inv.ServerID, &inv.Name)
		project = inv.Name
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return inv, "", errNotFound
	}
	if err != nil {
		return inv, "", err
	}
	if m.Scope != nil {
		all, envs, err := m.Scope(ctx, u)
		if err != nil {
			return inv, "", err
		}
		if !all && !contains(envs, inv.ServerID) {
			return inv, "", errNotFound
		}
	}
	return inv, project, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Inventory lists a Server's or Stack's SBOMs and a page of their packages.
// limit 0 returns every package (exports).
func (m *Module) Inventory(ctx context.Context, u platform.User, kind, id string, f Filter, limit, offset int) (Inventory, error) {
	inv, project, err := m.target(ctx, u, kind, id)
	if err != nil {
		return inv, err
	}
	var hostErr *string
	_ = m.DB.QueryRow(ctx, `SELECT scanned_at,host,host_error FROM vuln_coverage WHERE environment_id::text=$1`, inv.ServerID).Scan(&inv.Scanned, &inv.Host, &hostErr)
	if hostErr != nil {
		inv.HostError = *hostErr
	}
	var a args
	links := `l.environment_id::text=` + a.add(inv.ServerID)
	if project != "" {
		links += ` AND l.project=` + a.add(project) + ` AND l.kind='container'`
	}
	rows, err := m.DB.Query(ctx, `SELECT va.id::text,va.kind,va.name,COALESCE(s.os,''),COALESCE(s.components,0),s.indexed_at,COALESCE(s.error,''),
 array_agg(DISTINCT l.kind||'|'||l.resource||'|'||COALESCE(st.id::text,'')||'|'||COALESCE(st.name,'')) FROM vuln_links l JOIN vuln_artifacts va ON va.id=l.artifact_id
 LEFT JOIN software_artifacts s ON s.artifact_id=va.id LEFT JOIN stacks st ON st.environment_id=l.environment_id AND st.name=l.project AND l.project<>''
 WHERE `+links+` GROUP BY va.id,va.kind,va.name,s.os,s.components,s.indexed_at,s.error ORDER BY va.kind='host' DESC,va.name`, a...)
	if err != nil {
		return inv, err
	}
	ids := []string{}
	for rows.Next() {
		var x Artifact
		var uses []string
		if err = rows.Scan(&x.ID, &x.Kind, &x.Name, &x.OS, &x.Components, &x.Indexed, &x.Error, &uses); err != nil {
			rows.Close()
			return inv, err
		}
		x.Uses = []Use{}
		for _, raw := range uses {
			p := strings.SplitN(raw, "|", 4)
			if len(p) == 4 && x.Kind != "host" {
				x.Uses = append(x.Uses, Use{ServerID: inv.ServerID, Kind: p[0], Resource: p[1], StackID: p[2], Stack: p[3]})
			}
		}
		if x.Kind == "host" {
			x.Name = inv.Name
			if kind == "stack" {
				continue
			}
		}
		inv.Artifacts = append(inv.Artifacts, x)
		ids = append(ids, x.ID)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return inv, err
	}
	var b args
	where, err := f.where(&b)
	if err != nil {
		return inv, err
	}
	set := `c.artifact_id::text=ANY(` + b.add(ids) + `)`
	if err = m.DB.QueryRow(ctx, `SELECT count(*),COALESCE(array_agg(DISTINCT c.ecosystem) FILTER (WHERE c.ecosystem<>''),'{}') FROM software_components c WHERE `+set+` AND `+where, b...).Scan(&inv.Total, &inv.Ecosystems); err != nil {
		return inv, err
	}
	q := `SELECT c.artifact_id::text,c.ref,c.name,c.version,c.ecosystem,c.purl,c.licenses,c.source,c.layer FROM software_components c WHERE ` + set + ` AND ` + where + ` ORDER BY lower(c.name),c.version_key,c.artifact_id`
	if limit > 0 {
		q += ` LIMIT ` + b.add(limit) + ` OFFSET ` + b.add(offset)
	}
	rows, err = m.DB.Query(ctx, q, b...)
	if err != nil {
		return inv, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Package
		if err = rows.Scan(&p.ArtifactID, &p.Ref, &p.Name, &p.Version, &p.Ecosystem, &p.PURL, &p.Licenses, &p.Source, &p.Layer); err != nil {
			return inv, err
		}
		inv.Packages = append(inv.Packages, p)
	}
	return inv, rows.Err()
}

func (m *Module) inventory(w http.ResponseWriter, r *http.Request, kind string) {
	if !reader(w, r) {
		return
	}
	limit, offset := page(r)
	inv, err := m.Inventory(r.Context(), platform.CurrentUser(r), kind, r.PathValue("id"), filterOf(r), limit, offset)
	if err != nil {
		m.inventoryError(w, err)
		return
	}
	platform.JSON(w, 200, inv)
}

func (m *Module) inventoryError(w http.ResponseWriter, err error) {
	if errors.Is(err, errNotFound) {
		platform.Error(w, 404, "Not found")
		return
	}
	writeError(w, err, "Could not load the software inventory")
}

func (m *Module) server(w http.ResponseWriter, r *http.Request) { m.inventory(w, r, "server") }
func (m *Module) stack(w http.ResponseWriter, r *http.Request)  { m.inventory(w, r, "stack") }
