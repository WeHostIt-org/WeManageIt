package errortracking

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/klauspost/compress/gzip"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Filters leave out events before they count.
type Filters struct {
	// Local leaves out errors of pages on a developer's own machine,
	// Crawlers those of crawlers, Extensions those of browser extensions.
	Local      bool `json:"local"`
	Crawlers   bool `json:"crawlers"`
	Extensions bool `json:"extensions"`
	// Messages, Releases and Environments leave out what matches; * is
	// anything.
	Messages     []string `json:"messages"`
	Releases     []string `json:"releases"`
	Environments []string `json:"environments"`
}

// AlertSettings say what raises an alert.
type AlertSettings struct {
	New        bool `json:"new"`
	Regression bool `json:"regression"`
	// Hourly alerts when one issue has this many events in an hour; 0 is
	// off.
	Hourly int `json:"hourly"`
	// Spike alerts when spike protection starts.
	Spike bool   `json:"spike"`
	Level string `json:"level"`
}

// ProjectSettings are what a person chooses for a project.
type ProjectSettings struct {
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Enabled  bool   `json:"enabled"`
	// Origins are the websites whose pages may send errors, such as
	// https://www.example.com, https://*.example.com or *. Servers and
	// apps send no origin and need none.
	Origins []string `json:"origins"`
	// KeepDays is how long events are kept.
	KeepDays int `json:"keepDays"`
	// PerMinute is the most events taken in a minute, and Sample the part
	// of events that is kept, in percent.
	PerMinute int `json:"perMinute"`
	Sample    int `json:"sample"`
	// Protect refuses events while there are far more than usual.
	Protect bool          `json:"protect"`
	Privacy Privacy       `json:"privacy"`
	Filters Filters       `json:"filters"`
	Rules   []Rule        `json:"rules"`
	Alerts  AlertSettings `json:"alerts"`
	// Deploys names the Stack that runs the application.
	Deploys Deploys `json:"deploys"`
}

// Project is an application whose errors are collected.
type Project struct {
	ProjectSettings
	ID string `json:"id"`
	// Number names the project to client libraries, which want digits.
	Number     int64 `json:"number"`
	Revision   int   `json:"revision"`
	Unresolved int   `json:"unresolved"`
	// Events, Filtered and Refused count this month's.
	Events   int64 `json:"events"`
	Filtered int64 `json:"filtered"`
	Refused  int64 `json:"refused"`
	// Refusal says why events were last refused.
	Refusal   string     `json:"refusal"`
	RefusedAt *time.Time `json:"refusedAt"`
	LastAt    *time.Time `json:"lastAt"`
	CreatedAt time.Time  `json:"createdAt"`

	tenant tenant.ID
	salt   string
}

// ProjectInput saves a project.
type ProjectInput struct {
	ProjectSettings
	Revision int `json:"revision"`
}

// ProjectList are the projects the caller may read.
type ProjectList struct {
	Projects []Project `json:"projects"`
	// Manage says the caller may change projects, Triage issues.
	Manage bool `json:"manage"`
	Triage bool `json:"triage"`
	Tenant bool `json:"tenant"`
	// MapStorage is how many bytes of source maps the tenant may keep, and
	// MapsKept how many it does.
	MapStorage int64 `json:"mapStorage"`
	MapsKept   int64 `json:"mapsKept"`
}

func defaults() ProjectSettings {
	return ProjectSettings{Enabled: true, Origins: []string{}, KeepDays: 30, PerMinute: 300, Sample: 100, Protect: true,
		Privacy: Privacy{Names: []string{}, Patterns: []string{}}, Rules: []Rule{},
		Filters: Filters{Local: true, Crawlers: true, Extensions: true, Messages: []string{}, Releases: []string{}, Environments: []string{}},
		Alerts:  AlertSettings{New: true, Regression: true, Spike: true, Level: "warning"}}
}

const (
	maxProjects = 200
	maxMaps     = 500
	// uploadWait is how long an upload waits for its turn, and uploadFor
	// how long it may take.
	uploadWait = 20 * time.Second
	uploadFor  = 2 * time.Minute
)

var errStorage = errors.New("no storage left")

func megabytes(n int64) string {
	return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MiB"
}

var originText = regexp.MustCompile(`^(\*|https?://(\*\.)?[a-z0-9.\-]+(:\d{1,5})?)$`)

// tidy trims a list of texts and drops empty and repeated ones.
func tidy(list []string, n int) []string {
	out := []string{}
	for _, s := range list {
		if s = line(s, n); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func (s *ProjectSettings) check() string {
	s.Name, s.Platform = line(s.Name, 81), line(s.Platform, 40)
	if n := len([]rune(s.Name)); n == 0 || n > 80 {
		return "Give the project a name of up to 80 characters"
	}
	s.Origins = tidy(s.Origins, 300)
	for i, o := range s.Origins {
		s.Origins[i] = strings.TrimSuffix(strings.ToLower(o), "/")
		if !originText.MatchString(s.Origins[i]) {
			return "Write websites as https://www.example.com, https://*.example.com or *"
		}
	}
	if s.KeepDays == 0 {
		s.KeepDays = 30
	}
	if s.PerMinute == 0 {
		s.PerMinute = 300
	}
	if s.Alerts.Level == "" {
		s.Alerts.Level = "warning"
	}
	f, p := &s.Filters, &s.Privacy
	f.Messages, f.Releases, f.Environments, p.Names, p.Patterns = tidy(f.Messages, 300), tidy(f.Releases, 200), tidy(f.Environments, 64), tidy(p.Names, 100), tidy(p.Patterns, 300)
	if msg := s.Deploys.check(); msg != "" {
		return msg
	}
	switch {
	case len(s.Origins) > 50:
		return "A project has up to 50 websites"
	case s.KeepDays < 1 || s.KeepDays > 365:
		return "Keep events for 1 to 365 days"
	case s.PerMinute < 1 || s.PerMinute > 10_000:
		return "Take 1 to 10,000 events a minute"
	case s.Sample < 1 || s.Sample > 100:
		return "Keep 1 to 100 percent of events"
	case len(f.Messages) > 50 || len(f.Releases) > 50 || len(f.Environments) > 50 || len(p.Names) > 50 || len(p.Patterns) > 20:
		return "A filter has up to 50 entries, and a project up to 20 patterns"
	case s.Alerts.Hourly < 0 || s.Alerts.Hourly > 1_000_000:
		return "Alert at 1 to 1,000,000 events an hour, or 0 for never"
	case !slices.Contains([]string{"info", "warning", "critical"}, s.Alerts.Level):
		return "The alert level is info, warning or critical"
	}
	for _, x := range p.Patterns {
		re, err := regexp.Compile(x)
		if err != nil {
			return "The pattern " + x + " is not a valid regular expression"
		}
		if re.MatchString("") {
			return "The pattern " + x + " matches everything"
		}
	}
	rules := []Rule{}
	for _, r := range s.Rules {
		r.Match, r.Group = line(r.Match, 300), line(r.Group, 200)
		if !slices.Contains([]string{"type", "message", "file", "transaction", "logger", "release"}, r.Field) || r.Match == "" || r.Group == "" {
			return "A grouping rule has a field, what it matches and a group"
		}
		rules = append(rules, r)
	}
	if s.Rules = rules; len(rules) > 50 {
		return "A project has up to 50 grouping rules"
	}
	return ""
}

// list reads projects that match a condition over p and arguments from $1.
func (m *Module) list(ctx context.Context, where string, args ...any) ([]Project, error) {
	month := "'" + m.now().UTC().Format("2006-01") + "-01'::date"
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.number,p.name,p.platform,p.enabled,p.settings,p.salt,p.refusal,p.refused_at,p.revision,p.created_at,p.tenant_id,
 (SELECT count(*) FROM error_issues i WHERE i.project_id=p.id AND i.status='unresolved'),(SELECT max(i.last_at) FROM error_issues i WHERE i.project_id=p.id),
 COALESCE(u.events,0),COALESCE(u.filtered,0),COALESCE(u.refused,0)
 FROM error_projects p LEFT JOIN error_usage u ON u.project_id=p.id AND u.month=`+month+` WHERE `+where+` ORDER BY lower(p.name),p.id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Project, error) {
		var p Project
		var raw []byte
		var owner int64
		var name, kind string
		var enabled bool
		if err := row.Scan(&p.ID, &p.Number, &name, &kind, &enabled, &raw, &p.salt, &p.Refusal, &p.RefusedAt, &p.Revision, &p.CreatedAt, &owner, &p.Unresolved, &p.LastAt, &p.Events, &p.Filtered, &p.Refused); err != nil {
			return p, err
		}
		p.ProjectSettings = defaults()
		err := json.Unmarshal(raw, &p.ProjectSettings)
		p.tenant, p.Name, p.Platform, p.Enabled = tenant.ID(owner), name, kind, enabled
		return p, err
	})
}

// owner is the tenant the person making r acts in: every query of a
// request names it.
func owner(r *http.Request) int64 { return int64(tenant.Of(r.Context())) }

func inTenant(r *http.Request) bool { return tenant.Of(r.Context()) != tenant.Platform }

func (m *Module) holds(r *http.Request, right string) bool {
	return m.HoldsRight != nil && m.HoldsRight(r, right)
}

func (m *Module) manages(r *http.Request) bool {
	return platform.CurrentUser(r).Role == "admin" || m.holds(r, ManageRight)
}

// reads says whether the person may read errors: on the platform those who
// may read everything or hold a right, in a tenant every member.
func (m *Module) reads(r *http.Request) bool {
	return inTenant(r) || m.manages(r) || m.holds(r, ReadRight) || platform.Everything(platform.Reaching(r, "read"))
}

// triages says whether the person may resolve, ignore and assign issues.
func (m *Module) triages(r *http.Request) bool {
	return m.manages(r) || (platform.CurrentUser(r).Role == "operator" && m.reads(r))
}

func (m *Module) mustManage(w http.ResponseWriter, r *http.Request) bool {
	if m.manages(r) {
		return true
	}
	platform.Error(w, 403, "Changing Errors projects needs the Errors right")
	return false
}

// project finds the project a request names in the caller's own tenant.
// Any other answers 404, as one that does not exist.
func (m *Module) project(w http.ResponseWriter, r *http.Request) (Project, bool) {
	if id := r.PathValue("id"); uuidText.MatchString(id) && m.reads(r) {
		list, err := m.list(r.Context(), `p.id=$1 AND p.tenant_id=$2`, id, owner(r))
		if err != nil {
			platform.Error(w, 500, "Could not load the project")
			return Project{}, false
		}
		if len(list) == 1 {
			return list[0], true
		}
	}
	platform.Error(w, 404, "Project not found")
	return Project{}, false
}

// managed is project for those who may change it.
func (m *Module) managed(w http.ResponseWriter, r *http.Request) (Project, bool) {
	p, ok := m.project(w, r)
	return p, ok && m.mustManage(w, r)
}

func (m *Module) listProjects(w http.ResponseWriter, r *http.Request) {
	out := ProjectList{Projects: []Project{}, Manage: m.manages(r), Triage: m.triages(r), Tenant: inTenant(r)}
	if m.reads(r) {
		list, err := m.list(r.Context(), `p.tenant_id=$1`, owner(r))
		if err != nil {
			platform.Error(w, 500, "Could not load the projects")
			return
		}
		out.Projects = append(out.Projects, list...)
		if out.MapsKept, err = mapsKept(r.Context(), m.DB, owner(r)); err != nil {
			platform.Error(w, 500, "Could not load the projects")
			return
		}
		out.MapStorage = m.mapStorage(r.Context(), tenant.ID(owner(r)))
	}
	platform.JSON(w, 200, out)
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (m *Module) input(w http.ResponseWriter, r *http.Request) (ProjectInput, bool) {
	in := ProjectInput{ProjectSettings: defaults()}
	if !m.mustManage(w, r) || !platform.Decode(w, r, &in) {
		return in, false
	}
	if msg := in.check(); msg != "" {
		platform.Error(w, 400, msg)
		return in, false
	}
	return in, true
}

// audited records what a person changed, in their tenant's trail. A
// confined request cannot write to the audit, so the entry is written
// outside its confinement, still as its tenant.
func (m *Module) audited(r *http.Request, action, resource string, before, after any) {
	id := tenant.Of(r.Context())
	ctx, cancel := context.WithTimeout(context.WithoutCancel(tenant.With(tenant.AsPlatform(r.Context()), id)), 5*time.Second)
	defer cancel()
	if err := platform.AuditTx(ctx, m.DB, r, action, resource, "success", before, after); err != nil {
		slog.ErrorContext(ctx, "Errors: a change was not audited", "action", action, "error", err)
	}
}

func (m *Module) createProject(w http.ResponseWriter, r *http.Request) {
	in, ok := m.input(w, r)
	if !ok || !m.stackAllowed(w, r, in.Deploys.Stack, "") {
		return
	}
	ctx := r.Context()
	fail := func() { platform.Error(w, 500, "Could not add the project") }
	var n int
	salt := make([]byte, 32)
	_, err := rand.Read(salt)
	if err = errors.Join(err, m.DB.QueryRow(ctx, `SELECT count(*) FROM error_projects WHERE tenant_id=$1`, owner(r)).Scan(&n)); err != nil {
		fail()
		return
	}
	if n >= maxProjects {
		platform.Error(w, 409, "There are already 200 projects; remove one first")
		return
	}
	id, raw := platform.ID(), marshal(in.ProjectSettings)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO error_projects(id,name,platform,enabled,settings,salt,updated_by,tenant_id) VALUES($1,$2,$3,$4,$5::jsonb,$6,$7,$8)`,
		id, in.Name, in.Platform, in.Enabled, raw, m.Vault.SealBytesFor("errors.salt", id, salt), platform.CurrentUser(r).Username, owner(r)); err != nil {
		fail()
		return
	}
	if _, err = m.addKey(ctx, tx, r, id, "Default"); err != nil {
		fail()
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail()
		return
	}
	m.audited(r, "errors.project.create", id, nil, in.ProjectSettings)
	r.SetPathValue("id", id)
	if p, ok := m.project(w, r); ok {
		platform.JSON(w, 201, p)
	}
}

func marshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (m *Module) updateProject(w http.ResponseWriter, r *http.Request) {
	before, ok := m.project(w, r)
	if !ok {
		return
	}
	in, ok := m.input(w, r)
	if !ok || !m.stackAllowed(w, r, in.Deploys.Stack, before.Deploys.Stack) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE error_projects SET name=$4,platform=$5,enabled=$6,settings=$7::jsonb,updated_by=$8,updated_at=now(),revision=revision+1 WHERE id=$1 AND tenant_id=$2 AND revision=$3`,
		before.ID, owner(r), in.Revision, in.Name, in.Platform, in.Enabled, marshal(in.ProjectSettings), platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not save the project")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Someone else changed the project; reload it")
		return
	}
	m.projects.Clear()
	m.audited(r, "errors.project.update", before.ID, before.ProjectSettings, in.ProjectSettings)
	if p, ok := m.project(w, r); ok {
		platform.JSON(w, 200, p)
	}
}

func (m *Module) deleteProject(w http.ResponseWriter, r *http.Request) {
	p, ok := m.managed(w, r)
	if !ok {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM error_projects WHERE id=$1 AND tenant_id=$2`, p.ID, owner(r)); err != nil {
		platform.Error(w, 500, "Could not remove the project")
		return
	}
	m.projects.Clear()
	m.audited(r, "errors.project.delete", p.ID, p.ProjectSettings, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Key lets an application send errors to a project. It is part of the
// application, often of a public web page, so it can do nothing else.
type Key struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Key       string    `json:"key"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// KeyInput names a new key.
type KeyInput struct {
	Name string `json:"name"`
}

func (m *Module) addKey(ctx context.Context, tx pgx.Tx, r *http.Request, project, name string) (Key, error) {
	k := Key{ID: platform.ID(), Name: name, CreatedBy: platform.CurrentUser(r).Username, CreatedAt: m.now().UTC()}
	var err error
	if k.Key, err = randomHex(16); err != nil {
		return k, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO error_keys(id,project_id,name,digest,key,created_by,created_at,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		k.ID, project, k.Name, digest(k.Key), m.Vault.SealBytesFor("errors.key", k.ID, []byte(k.Key)), k.CreatedBy, k.CreatedAt, owner(r))
	return k, err
}

func (m *Module) listKeys(w http.ResponseWriter, r *http.Request) {
	p, ok := m.managed(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,key,created_by,created_at FROM error_keys WHERE project_id=$1 AND tenant_id=$2 ORDER BY created_at,id`, p.ID, owner(r))
	var list []Key
	if err == nil {
		list, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Key, error) {
			var k Key
			var sealed string
			err := row.Scan(&k.ID, &k.Name, &sealed, &k.CreatedBy, &k.CreatedAt)
			if err != nil {
				return k, err
			}
			plain, err := m.Vault.OpenBytesFor("errors.key", k.ID, sealed)
			k.Key = string(plain)
			return k, err
		})
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the keys")
		return
	}
	platform.JSON(w, 200, append([]Key{}, list...))
}

func (m *Module) createKey(w http.ResponseWriter, r *http.Request) {
	p, ok := m.managed(w, r)
	var in KeyInput
	if !ok || !platform.Decode(w, r, &in) {
		return
	}
	if in.Name = line(in.Name, 80); in.Name == "" {
		platform.Error(w, 400, "Give the key a name")
		return
	}
	ctx := r.Context()
	var k Key
	var n int
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) (err error) {
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM error_keys WHERE project_id=$1`, p.ID).Scan(&n); err != nil || n >= 20 {
			return err
		}
		k, err = m.addKey(ctx, tx, r, p.ID, in.Name)
		return err
	})
	if err != nil {
		platform.Error(w, 500, "Could not add the key")
		return
	}
	if n >= 20 {
		platform.Error(w, 409, "A project has up to 20 keys; remove one first")
		return
	}
	m.audited(r, "errors.key.create", p.ID, nil, map[string]string{"key": k.ID, "name": k.Name})
	platform.JSON(w, 201, k)
}

func (m *Module) deleteKey(w http.ResponseWriter, r *http.Request) {
	p, ok := m.managed(w, r)
	if !ok {
		return
	}
	if !m.remove(w, r, "error_keys", p.ID, r.PathValue("key"), "Key") {
		return
	}
	m.projects.Clear()
	m.audited(r, "errors.key.delete", p.ID, map[string]string{"key": r.PathValue("key")}, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// remove deletes a row of a project. table is one of this file's own.
func (m *Module) remove(w http.ResponseWriter, r *http.Request, table, project, id, what string) bool {
	if uuidText.MatchString(id) {
		tag, err := m.DB.Exec(r.Context(), `DELETE FROM `+table+` WHERE id=$1 AND project_id=$2 AND tenant_id=$3`, id, project, owner(r))
		if err != nil {
			platform.Error(w, 500, "Could not remove it")
			return false
		}
		if tag.RowsAffected() == 1 {
			return true
		}
	}
	platform.Error(w, 404, what+" not found")
	return false
}

// Release is a version of the application.
type Release struct {
	ID          string     `json:"id"`
	Version     string     `json:"version"`
	Commit      string     `json:"commit"`
	URL         string     `json:"url"`
	Environment string     `json:"environment"`
	CreatedAt   time.Time  `json:"createdAt"`
	DeployedAt  *time.Time `json:"deployedAt"`
	LastAt      *time.Time `json:"lastAt"`
	Events      int64      `json:"events"`
	// NewIssues first happened in the release.
	NewIssues  int `json:"newIssues"`
	SourceMaps int `json:"sourceMaps"`
}

// ReleaseInput names a release, or says that it was deployed.
type ReleaseInput struct {
	Version     string `json:"version"`
	Commit      string `json:"commit"`
	URL         string `json:"url"`
	Environment string `json:"environment"`
	// Deployed marks it as deployed now.
	Deployed bool `json:"deployed"`
}

func (m *Module) releases(ctx context.Context, project string, tenantID int64) ([]Release, error) {
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.version,r.commit,r.url,r.environment,r.created_at,r.deployed_at,r.last_at,r.events,
 (SELECT count(*) FROM error_issues i WHERE i.project_id=r.project_id AND i.first_release=r.version),(SELECT count(*) FROM error_sourcemaps s WHERE s.project_id=r.project_id AND s.release=r.version)
 FROM error_releases r WHERE r.project_id=$1 AND r.tenant_id=$2 ORDER BY r.created_at DESC,r.id LIMIT 200`, project, tenantID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (x Release, err error) {
		err = row.Scan(&x.ID, &x.Version, &x.Commit, &x.URL, &x.Environment, &x.CreatedAt, &x.DeployedAt, &x.LastAt, &x.Events, &x.NewIssues, &x.SourceMaps)
		return
	})
}

func (m *Module) listReleases(w http.ResponseWriter, r *http.Request) {
	p, ok := m.project(w, r)
	if !ok {
		return
	}
	list, err := m.releases(r.Context(), p.ID, owner(r))
	if err != nil {
		platform.Error(w, 500, "Could not load the releases")
		return
	}
	platform.JSON(w, 200, append([]Release{}, list...))
}

func (m *Module) saveRelease(w http.ResponseWriter, r *http.Request) {
	p, ok := m.managed(w, r)
	var in ReleaseInput
	if !ok || !platform.Decode(w, r, &in) {
		return
	}
	in.Version, in.Commit, in.URL, in.Environment = line(in.Version, 200), line(in.Commit, 64), strings.TrimSpace(in.URL), line(in.Environment, 64)
	if in.Version == "" {
		platform.Error(w, 400, "Give the release's version")
		return
	}
	if u, err := url.Parse(in.URL); in.URL != "" && (err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(in.URL) > 500) {
		platform.Error(w, 400, "The link is a web address without a password")
		return
	}
	var at *time.Time
	if in.Deployed {
		now := m.now().UTC()
		at = &now
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO error_releases(id,project_id,version,commit,url,environment,created_at,deployed_at,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
 ON CONFLICT(project_id,version) DO UPDATE SET commit=COALESCE(NULLIF(EXCLUDED.commit,''),error_releases.commit),url=COALESCE(NULLIF(EXCLUDED.url,''),error_releases.url),
 environment=COALESCE(NULLIF(EXCLUDED.environment,''),error_releases.environment),deployed_at=COALESCE(EXCLUDED.deployed_at,error_releases.deployed_at)`,
		platform.ID(), p.ID, in.Version, in.Commit, in.URL, in.Environment, m.now().UTC(), at, owner(r)); err != nil {
		platform.Error(w, 500, "Could not save the release")
		return
	}
	m.audited(r, "errors.release.save", p.ID, nil, in)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// SourceMap is an uploaded source map. Its content, which usually holds the
// source code, is never sent out as a whole.
type SourceMap struct {
	ID        string    `json:"id"`
	Release   string    `json:"release"`
	File      string    `json:"file"`
	DebugID   string    `json:"debugId"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

func (m *Module) listMaps(w http.ResponseWriter, r *http.Request) {
	p, ok := m.project(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,release,file,debug_id,size,created_at FROM error_sourcemaps WHERE project_id=$1 AND tenant_id=$2 ORDER BY created_at DESC,file LIMIT 1000`, p.ID, owner(r))
	var list []SourceMap
	if err == nil {
		list, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x SourceMap, err error) {
			err = row.Scan(&x.ID, &x.Release, &x.File, &x.DebugID, &x.Size, &x.CreatedAt)
			return
		})
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the source maps")
		return
	}
	platform.JSON(w, 200, append([]SourceMap{}, list...))
}

func (m *Module) uploadMap(w http.ResponseWriter, r *http.Request) {
	p, ok := m.managed(w, r)
	if !ok {
		return
	}
	version, file := line(r.URL.Query().Get("release"), 200), strings.TrimSuffix(fileName(r.URL.Query().Get("file")), ".map")
	// A large map takes much memory to receive and to read, so each project
	// uploads one at a time and holds up no other tenant's.
	owned := tenant.ID(owner(r))
	waiting, stop := context.WithTimeout(r.Context(), uploadWait)
	defer stop()
	leave, err := m.uploads.Wait(waiting, parsingSeats(owned, p.ID)...)
	if err != nil {
		w.Header().Set("Retry-After", "30")
		platform.Error(w, 429, "Too many source maps are being uploaded; try again in a moment")
		return
	}
	defer leave()
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadFor))
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMap))
	if err != nil {
		platform.Error(w, 413, "A source map is at most 16 MiB")
		return
	}
	id, err := readMap(b)
	switch {
	case err != nil:
		platform.Error(w, 400, "The file is not a source map (version 3)")
		return
	case file == "/":
		platform.Error(w, 400, "Name the built file the map belongs to, such as /assets/app.js")
		return
	case version == "" && id == "":
		platform.Error(w, 400, "Name the release, or upload a map with a debug ID")
		return
	}
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	_, _ = z.Write(b)
	_ = z.Close()
	ctx := r.Context()
	x := SourceMap{ID: platform.ID(), Release: version, File: file, DebugID: id, Size: len(b), CreatedAt: m.now().UTC()}
	full, most, kept := false, m.mapStorage(ctx, owned), int64(0)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM error_sourcemaps WHERE project_id=$1`, p.ID).Scan(&n); err != nil {
			return err
		}
		if full = n >= maxMaps; full {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM error_sourcemaps WHERE project_id=$1 AND release=$2 AND file=$3`, p.ID, version, file); err != nil {
			return err
		}
		if version != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO error_releases(id,project_id,version,created_at,tenant_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, platform.ID(), p.ID, version, x.CreatedAt, owner(r)); err != nil {
				return err
			}
		}
		// Two uploads at once must not both take what is left.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema()||':errors.maps:'||$1::text))`, strconv.FormatInt(owner(r), 10)); err != nil {
			return err
		}
		var err error
		if kept, err = mapsKept(ctx, tx, owner(r)); err != nil {
			return err
		}
		if kept+int64(packed.Len()) > most {
			return errStorage
		}
		_, err = tx.Exec(ctx, `INSERT INTO error_sourcemaps(id,project_id,release,file,debug_id,size,body,created_at,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, x.ID, p.ID, version, file, id, x.Size, packed.Bytes(), x.CreatedAt, owner(r))
		return err
	})
	if errors.Is(err, errStorage) {
		platform.Error(w, 409, "Source maps may take "+megabytes(most)+" and take "+megabytes(kept)+" already; remove old ones first")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not keep the source map")
		return
	}
	if full {
		platform.Error(w, 409, "A project has up to "+strconv.Itoa(maxMaps)+" source maps; remove old ones first")
		return
	}
	m.audited(r, "errors.sourcemap.upload", p.ID, nil, x)
	platform.JSON(w, 201, x)
}

func (m *Module) deleteMap(w http.ResponseWriter, r *http.Request) {
	p, ok := m.managed(w, r)
	if !ok || !m.remove(w, r, "error_sourcemaps", p.ID, r.PathValue("map"), "Source map") {
		return
	}
	m.audited(r, "errors.sourcemap.delete", p.ID, map[string]string{"map": r.PathValue("map")}, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
