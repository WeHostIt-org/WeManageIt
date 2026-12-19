// Package websites edits websites a team already runs: Git holds the site's
// source and a WeManageIt-managed container runs the image built from it.
// A site links a saved Git repository to its content directory and its
// deployment target; editors change content through drafts that publish as
// one reviewed commit.
package websites

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

type Module struct {
	DB    *pgxpool.Pool
	Git   *git.Module
	cache contentCache
	trees treeCache
	// Deployer runs releases on the site's container.
	Deployer Deployer
	// Previewer builds and runs previews; domains caches where they are
	// served.
	Previewer Previewer
	domains   previewDomains
	// running counts publishes in progress, for Wait.
	running sync.WaitGroup
	// Vault seals the Claude API key; AIClient calls the Claude API, nil
	// using http.DefaultClient.
	Vault    *platform.Vault
	AIClient *http.Client
	// Timings bound releases and previews; set them before Start.
	Timings Timings
}

// Wait blocks until publishes in progress finish.
func (m *Module) Wait() { m.running.Wait() }

// Site is a website connected to WeManageIt.
type Site struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Domains      []string `json:"domains"`
	RepositoryID string   `json:"repositoryId"`
	Repository   string   `json:"repository"`
	// Branch is the branch editors publish to; empty uses the repository's.
	Branch        string   `json:"branch"`
	ContentDir    string   `json:"contentDir"`
	AssetDirs     []string `json:"assetDirs"`
	EnvironmentID string   `json:"environmentId"`
	Environment   string   `json:"environment"`
	// Container is the container or Compose service that runs the site.
	Container string `json:"container"`
	// Image is the image repository CI pushes, tagged by commit.
	Image string `json:"image"`
	// CheckURL is fetched after a release runs, to check that the site
	// answers; empty uses the first domain over HTTPS.
	CheckURL string `json:"checkUrl"`
	// PreviewEnvironmentID is the server previews build and run on (one
	// with the agent); empty uses the site's server.
	PreviewEnvironmentID string `json:"previewEnvironmentId"`
	// PreviewDockerfile builds previews, relative to the repository root;
	// PreviewPort is the port the built image serves the site on.
	PreviewDockerfile string    `json:"previewDockerfile"`
	PreviewPort       int       `json:"previewPort"`
	Version           int       `json:"version"`
	UpdatedAt         time.Time `json:"updatedAt"`
	// Role is the caller's: admin, publisher or editor.
	Role string `json:"role"`
}

// Member is a person with a role on one site.
type Member struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// Site roles. Administrators hold every permission on every site.
const (
	RoleEditor    = "editor"
	RolePublisher = "publisher"
	RoleAdmin     = "admin"
)

var (
	namePattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,79}$`)
	domainPattern    = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	containerPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	imagePattern     = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-][a-z0-9]+)*)+$`)
	branchPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
)

const schema = `CREATE TABLE website_sites(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,domains text[] NOT NULL DEFAULT '{}',
 repository_id uuid NOT NULL REFERENCES git_repositories(id) ON DELETE RESTRICT,branch text NOT NULL DEFAULT '',
 content_dir text NOT NULL DEFAULT 'src/content',asset_dirs text[] NOT NULL DEFAULT '{public}',
 environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,container text NOT NULL DEFAULT '',image text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,created_by uuid NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE website_members(site_id uuid NOT NULL REFERENCES website_sites(id) ON DELETE CASCADE,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL CHECK(role IN ('editor','publisher')),PRIMARY KEY(site_id,user_id));
CREATE INDEX website_members_user ON website_members(user_id);`

// drafts hold one shared set of unpublished changes per site, with its
// review state.
const draftSchema = `CREATE TABLE website_drafts(site_id uuid PRIMARY KEY REFERENCES website_sites(id) ON DELETE CASCADE,base_commit text NOT NULL,
 operations jsonb NOT NULL DEFAULT '[]',version integer NOT NULL DEFAULT 1,updated_by uuid REFERENCES users(id) ON DELETE SET NULL,updated_at timestamptz NOT NULL DEFAULT now(),
 review_state text NOT NULL DEFAULT 'editing' CHECK(review_state IN ('editing','review','approved')),
 requested_by uuid REFERENCES users(id) ON DELETE SET NULL,approved_by uuid REFERENCES users(id) ON DELETE SET NULL);`

// migrations are applied in order; each runs once.
var migrations = []string{schema, draftSchema, releaseSchema, deploySchema, assetSchema, codeSchema, reportSchema, extractionSchema, checkSchema, previewSchema}

func New(ctx context.Context, db *pgxpool.Pool, g *git.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.websites.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='websites' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if !applied {
			if _, err = tx.Exec(ctx, sql); err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('websites',$1)`, i+1); err != nil {
				return nil, err
			}
		}
	}
	if err = interrupted(ctx, tx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Git: g}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/websites/sites", m.list)
	mux.HandleFunc("POST /api/websites/sites", m.save)
	mux.HandleFunc("GET /api/websites/sites/{id}", m.get)
	mux.HandleFunc("PUT /api/websites/sites/{id}", m.save)
	mux.HandleFunc("DELETE /api/websites/sites/{id}", m.remove)
	mux.HandleFunc("GET /api/websites/sites/{id}/members", m.members)
	mux.HandleFunc("PUT /api/websites/sites/{id}/members", m.saveMembers)
	mux.HandleFunc("GET /api/websites/sites/{id}/content", m.content)
	mux.HandleFunc("GET /api/websites/sites/{id}/draft", m.draft)
	mux.HandleFunc("PUT /api/websites/sites/{id}/draft", m.saveDraft)
	mux.HandleFunc("DELETE /api/websites/sites/{id}/draft", m.discardDraft)
	mux.HandleFunc("POST /api/websites/sites/{id}/draft/rebase", m.rebase)
	mux.HandleFunc("POST /api/websites/sites/{id}/draft/review", m.review)
	mux.HandleFunc("POST /api/websites/sites/{id}/publish", m.publish)
	mux.HandleFunc("GET /api/websites/sites/{id}/releases", m.releases)
	mux.HandleFunc("POST /api/websites/sites/{id}/releases/{release}/deploy", m.redeploy)
	mux.HandleFunc("GET /api/websites/sites/{id}/assets", m.assets)
	mux.HandleFunc("GET /api/websites/sites/{id}/assets/file", m.assetFile)
	mux.HandleFunc("PUT /api/websites/sites/{id}/assets/file", m.putAsset)
	mux.HandleFunc("DELETE /api/websites/sites/{id}/assets/file", m.removeAsset)
	mux.HandleFunc("GET /api/websites/sites/{id}/report", m.report)
	mux.HandleFunc("GET /api/websites/sites/{id}/code", m.codeTree)
	mux.HandleFunc("GET /api/websites/sites/{id}/code/file", m.codeFile)
	mux.HandleFunc("PUT /api/websites/sites/{id}/code/file", m.putCode)
	mux.HandleFunc("DELETE /api/websites/sites/{id}/code/file", m.removeCode)
	mux.HandleFunc("GET /api/websites/sites/{id}/extractions", m.extractions)
	mux.HandleFunc("POST /api/websites/sites/{id}/extractions", m.startExtraction)
	mux.HandleFunc("POST /api/websites/sites/{id}/extractions/{extraction}/apply", m.applyExtraction)
	mux.HandleFunc("GET /api/websites/sites/{id}/previews", m.previews)
	mux.HandleFunc("POST /api/websites/sites/{id}/previews", m.startPreview)
	mux.HandleFunc("DELETE /api/websites/sites/{id}/previews/{preview}", m.stopPreview)
	mux.HandleFunc("GET /api/websites/preview-settings", m.getPreviewSettings)
	mux.HandleFunc("PUT /api/websites/preview-settings", m.putPreviewSettings)
	mux.HandleFunc("GET /api/websites/settings", m.settings)
	mux.HandleFunc("PUT /api/websites/settings", m.saveSettings)
}

const fields = `s.id,s.name,s.domains,s.repository_id,r.name,s.branch,s.content_dir,s.asset_dirs,COALESCE(s.environment_id::text,''),COALESCE(e.name,''),
 s.container,s.image,s.check_url,COALESCE(s.preview_environment_id::text,''),s.preview_dockerfile,s.preview_port,s.version,s.updated_at`
const from = ` FROM website_sites s JOIN git_repositories r ON r.id=s.repository_id LEFT JOIN environments e ON e.id=s.environment_id`
const columns = fields + from

func scan(row pgx.Row) (Site, error) {
	var s Site
	err := row.Scan(&s.ID, &s.Name, &s.Domains, &s.RepositoryID, &s.Repository, &s.Branch, &s.ContentDir, &s.AssetDirs, &s.EnvironmentID, &s.Environment, &s.Container, &s.Image, &s.CheckURL, &s.PreviewEnvironmentID, &s.PreviewDockerfile, &s.PreviewPort, &s.Version, &s.UpdatedAt)
	return s, err
}

// Role returns a user's role on a site: admin for administrators, the
// member's role, or "" without access.
func (m *Module) Role(ctx context.Context, u platform.User, siteID string) (string, error) {
	if u.Role == "admin" {
		var ok bool
		err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM website_sites WHERE id::text=$1)`, siteID).Scan(&ok)
		if err != nil || !ok {
			return "", err
		}
		return RoleAdmin, nil
	}
	var role string
	err := m.DB.QueryRow(ctx, `SELECT role FROM website_members WHERE site_id::text=$1 AND user_id::text=$2`, siteID, u.ID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// allows reports whether a site role grants another: admin covers publisher,
// which covers editor.
func allows(have, need string) bool {
	rank := map[string]int{RoleEditor: 1, RolePublisher: 2, RoleAdmin: 3}
	return have != "" && rank[have] >= rank[need]
}

// access loads a site the caller may use with at least the given role. It
// writes the response and returns false otherwise; sites the caller cannot
// see are reported as missing.
func (m *Module) access(w http.ResponseWriter, r *http.Request, need string) (Site, bool) {
	id := r.PathValue("id")
	role, err := m.Role(r.Context(), platform.CurrentUser(r), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the site")
		return Site{}, false
	}
	if role == "" {
		platform.Error(w, 404, "Site not found")
		return Site{}, false
	}
	if !allows(role, need) {
		platform.Error(w, 403, "You do not have permission for this operation")
		return Site{}, false
	}
	s, err := m.Get(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, "Site not found")
		return Site{}, false
	}
	s.Role = role
	return s, true
}

// Get loads a site.
func (m *Module) Get(ctx context.Context, id string) (Site, error) {
	return scan(m.DB.QueryRow(ctx, `SELECT `+columns+` WHERE s.id::text=$1`, id))
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	rows, err := m.DB.Query(r.Context(), `SELECT `+fields+`,CASE WHEN $1 THEN 'admin' ELSE mem.role END`+from+`
 LEFT JOIN website_members mem ON mem.site_id=s.id AND mem.user_id::text=$2 WHERE $1 OR mem.user_id IS NOT NULL ORDER BY lower(s.name)`, u.Role == "admin", u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load sites")
		return
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		var s Site
		if err := rows.Scan(&s.ID, &s.Name, &s.Domains, &s.RepositoryID, &s.Repository, &s.Branch, &s.ContentDir, &s.AssetDirs, &s.EnvironmentID, &s.Environment, &s.Container, &s.Image, &s.CheckURL, &s.PreviewEnvironmentID, &s.PreviewDockerfile, &s.PreviewPort, &s.Version, &s.UpdatedAt, &s.Role); err != nil {
			platform.Error(w, 500, "Could not load sites")
			return
		}
		s.hideServers(r)
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

// hideServers empties the servers a site runs and previews on for a member
// who may not read them: site membership does not reveal the server.
func (s *Site) hideServers(r *http.Request) {
	reach := platform.Reaching(r, "read")
	if s.EnvironmentID != "" && !reach("server", s.EnvironmentID) {
		s.EnvironmentID, s.Environment = "", ""
	}
	if s.PreviewEnvironmentID != "" && !reach("server", s.PreviewEnvironmentID) {
		s.PreviewEnvironmentID = ""
	}
}

// Search finds the sites u can open whose name, domains or repository
// contain q, at most limit of them.
func (m *Module) Search(ctx context.Context, u platform.User, q string, limit int) ([]Site, error) {
	pattern := "%" + strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(q) + "%"
	rows, err := m.DB.Query(ctx, `SELECT `+fields+`,CASE WHEN $1 THEN 'admin' ELSE mem.role END`+from+`
 LEFT JOIN website_members mem ON mem.site_id=s.id AND mem.user_id::text=$2 WHERE ($1 OR mem.user_id IS NOT NULL)
 AND (s.name ILIKE $3 OR r.name ILIKE $3 OR EXISTS(SELECT 1 FROM unnest(s.domains) d WHERE d ILIKE $3)) ORDER BY lower(s.name) LIMIT $4`, u.Role == "admin", u.ID, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		var s Site
		if err := rows.Scan(&s.ID, &s.Name, &s.Domains, &s.RepositoryID, &s.Repository, &s.Branch, &s.ContentDir, &s.AssetDirs, &s.EnvironmentID, &s.Environment, &s.Container, &s.Image, &s.CheckURL, &s.PreviewEnvironmentID, &s.PreviewDockerfile, &s.PreviewPort, &s.Version, &s.UpdatedAt, &s.Role); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if s, ok := m.access(w, r, RoleEditor); ok {
		s.hideServers(r)
		platform.JSON(w, 200, s)
	}
}

// cleanDir normalises a repository-relative directory; "" is the root.
func cleanDir(d string) (string, bool) {
	d = strings.Trim(strings.TrimSpace(d), "/")
	if d == "" || d == "." {
		return "", true
	}
	return d, git.ValidPath(d) && !strings.Contains(d, "..") && utf8.RuneCountInString(d) <= 200
}

func validate(s *Site) error {
	s.Name = strings.TrimSpace(s.Name)
	if !namePattern.MatchString(s.Name) {
		return errors.New("Use a name of up to 80 letters, digits, spaces, dots, dashes and underscores")
	}
	if len(s.Domains) > 20 {
		return errors.New("Use at most 20 domains")
	}
	seen := map[string]bool{}
	domains := []string{}
	for _, d := range s.Domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || seen[d] {
			continue
		}
		if len(d) > 253 || !domainPattern.MatchString(d) {
			return errors.New(d + " is not a domain name")
		}
		seen[d] = true
		domains = append(domains, d)
	}
	s.Domains = domains
	s.Branch = strings.TrimSpace(s.Branch)
	if s.Branch != "" && (!branchPattern.MatchString(s.Branch) || strings.Contains(s.Branch, "..")) {
		return errors.New("Use a valid branch name, or leave it empty for the repository's branch")
	}
	var ok bool
	if s.ContentDir, ok = cleanDir(s.ContentDir); !ok || s.ContentDir == "" {
		return errors.New("Choose the repository directory that holds the site's content files, such as src/content")
	}
	if len(s.AssetDirs) > 10 {
		return errors.New("Use at most 10 asset directories")
	}
	assets := []string{}
	for _, d := range s.AssetDirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		c, ok := cleanDir(d)
		if !ok || c == "" {
			return errors.New(d + " is not a repository directory")
		}
		assets = append(assets, c)
	}
	s.AssetDirs = assets
	s.Container = strings.TrimSpace(s.Container)
	s.Image = strings.TrimSpace(s.Image)
	if s.EnvironmentID == "" && (s.Container != "" || s.Image != "") {
		return errors.New("Choose the server that runs the site")
	}
	if s.Container != "" && !containerPattern.MatchString(s.Container) {
		return errors.New("Use the container or Compose service name that runs the site")
	}
	if s.Image != "" && (len(s.Image) > 255 || !imagePattern.MatchString(s.Image)) {
		return errors.New("Use the image repository without a tag, such as registry.example.com/team/site")
	}
	s.CheckURL = strings.TrimSpace(s.CheckURL)
	if s.CheckURL != "" {
		u, err := url.Parse(s.CheckURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" || len(s.CheckURL) > 2048 {
			return errors.New("Use an http:// or https:// address for the site check, without a user name or password")
		}
	}
	s.PreviewDockerfile = strings.Trim(strings.TrimSpace(s.PreviewDockerfile), "/")
	if s.PreviewDockerfile == "" {
		s.PreviewDockerfile = "Dockerfile"
	}
	if !git.ValidPath(s.PreviewDockerfile) || strings.Contains(s.PreviewDockerfile, "..") || len(s.PreviewDockerfile) > 200 {
		return errors.New("Use the Dockerfile's path in the repository, such as Dockerfile")
	}
	if s.PreviewPort == 0 {
		s.PreviewPort = 80
	}
	if s.PreviewPort < 1 || s.PreviewPort > 65535 {
		return errors.New("Use the port the site's image serves it on, from 1 to 65535")
	}
	return nil
}

type input struct {
	Name                 string   `json:"name"`
	Domains              []string `json:"domains"`
	RepositoryID         string   `json:"repositoryId"`
	Branch               string   `json:"branch"`
	ContentDir           string   `json:"contentDir"`
	AssetDirs            []string `json:"assetDirs"`
	EnvironmentID        string   `json:"environmentId"`
	Container            string   `json:"container"`
	Image                string   `json:"image"`
	CheckURL             string   `json:"checkUrl"`
	PreviewEnvironmentID string   `json:"previewEnvironmentId"`
	PreviewDockerfile    string   `json:"previewDockerfile"`
	PreviewPort          int      `json:"previewPort"`
	Version              int      `json:"version"`
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in input
	if !platform.Decode(w, r, &in) {
		return
	}
	s := Site{Name: in.Name, Domains: in.Domains, RepositoryID: in.RepositoryID, Branch: in.Branch, ContentDir: in.ContentDir, AssetDirs: in.AssetDirs, EnvironmentID: in.EnvironmentID, Container: in.Container, Image: in.Image, CheckURL: in.CheckURL,
		PreviewEnvironmentID: in.PreviewEnvironmentID, PreviewDockerfile: in.PreviewDockerfile, PreviewPort: in.PreviewPort}
	if err := validate(&s); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err := m.Git.Repository(r.Context(), s.RepositoryID); err != nil {
		platform.Error(w, 400, "Choose a Git repository")
		return
	}
	var env any
	if s.EnvironmentID != "" {
		var ok bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1)`, s.EnvironmentID).Scan(&ok); !ok {
			platform.Error(w, 400, "Choose a server")
			return
		}
		env = s.EnvironmentID
	}
	var previewEnv any
	if s.PreviewEnvironmentID != "" {
		var ok bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1)`, s.PreviewEnvironmentID).Scan(&ok); !ok {
			platform.Error(w, 400, "Choose a server for previews")
			return
		}
		previewEnv = s.PreviewEnvironmentID
	}
	id, version := r.PathValue("id"), 1
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO website_sites(id,name,domains,repository_id,branch,content_dir,asset_dirs,environment_id,container,image,check_url,preview_environment_id,preview_dockerfile,preview_port,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, id, s.Name, s.Domains, s.RepositoryID, s.Branch, s.ContentDir, s.AssetDirs, env, s.Container, s.Image, s.CheckURL,
			previewEnv, s.PreviewDockerfile, s.PreviewPort, platform.CurrentUser(r).ID)
	} else {
		res, e := m.DB.Exec(r.Context(), `UPDATE website_sites SET name=$2,domains=$3,repository_id=$4,branch=$5,content_dir=$6,asset_dirs=$7,environment_id=$8,container=$9,image=$10,check_url=$12,
 preview_environment_id=$13,preview_dockerfile=$14,preview_port=$15,version=version+1,updated_at=now() WHERE id::text=$1 AND version=$11`,
			id, s.Name, s.Domains, s.RepositoryID, s.Branch, s.ContentDir, s.AssetDirs, env, s.Container, s.Image, in.Version, s.CheckURL, previewEnv, s.PreviewDockerfile, s.PreviewPort)
		err = e
		if err == nil && res.RowsAffected() == 0 {
			if _, e := m.Get(r.Context(), id); e != nil {
				platform.Error(w, 404, "Site not found")
			} else {
				platform.Error(w, 409, "This site changed since you opened it; reload and try again")
			}
			return
		}
		version = in.Version + 1
	}
	if err != nil {
		if strings.Contains(err.Error(), "website_sites_name_key") {
			platform.Error(w, 409, "Another site already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the site")
		return
	}
	platform.Audit(m.DB, r, "website.save", s.Name, "ok")
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Site not found")
		return
	}
	if _, err = m.DB.Exec(r.Context(), `DELETE FROM website_sites WHERE id=$1`, s.ID); err != nil {
		platform.Error(w, 500, "Could not remove the site")
		return
	}
	platform.Audit(m.DB, r, "website.remove", s.Name, "ok")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) members(w http.ResponseWriter, r *http.Request) {
	s, ok := m.access(w, r, RoleEditor)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT u.id,u.username,mem.role FROM website_members mem JOIN users u ON u.id=mem.user_id WHERE mem.site_id=$1 ORDER BY lower(u.username)`, s.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load members")
		return
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var mem Member
		if err := rows.Scan(&mem.UserID, &mem.Username, &mem.Role); err != nil {
			platform.Error(w, 500, "Could not load members")
			return
		}
		out = append(out, mem)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveMembers(w http.ResponseWriter, r *http.Request) {
	defer perfcache.AccessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Site not found")
		return
	}
	var body struct {
		Members []Member `json:"members"`
	}
	if !platform.Decode(w, r, &body) {
		return
	}
	in := body.Members
	if len(in) > 500 {
		platform.Error(w, 400, "Use at most 500 members")
		return
	}
	seen := map[string]bool{}
	for _, mem := range in {
		if mem.Role != RoleEditor && mem.Role != RolePublisher {
			platform.Error(w, 400, "Members are editors or publishers")
			return
		}
		if seen[mem.UserID] {
			platform.Error(w, 400, "Each person can have one role")
			return
		}
		seen[mem.UserID] = true
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save members")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `DELETE FROM website_members WHERE site_id=$1`, s.ID); err != nil {
		platform.Error(w, 500, "Could not save members")
		return
	}
	for _, mem := range in {
		tag, err := tx.Exec(r.Context(), `INSERT INTO website_members(site_id,user_id,role) SELECT $1,id,$3 FROM users WHERE id::text=$2`, s.ID, mem.UserID, mem.Role)
		if err != nil || tag.RowsAffected() == 0 {
			platform.Error(w, 400, "Choose existing people")
			return
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save members")
		return
	}
	platform.Audit(m.DB, r, "website.members", s.Name, "ok")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
