package webanalytics

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Goal is something a visit may reach: a page or an event.
type Goal struct {
	Name string `json:"name"`
	// Kind is page or event.
	Kind string `json:"kind"`
	// Match is the page's path or the event's name; a * at the end matches
	// whatever follows.
	Match string `json:"match"`
}

// Funnel is several steps that a visit goes through in order, with other
// pages between them or not.
type Funnel struct {
	Name  string `json:"name"`
	Steps []Goal `json:"steps"`
}

// SiteSettings are what a site's owner may change.
type SiteSettings struct {
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
	Enabled bool     `json:"enabled"`
	// Timezone is where the site's days begin.
	Timezone string `json:"timezone"`
	// KeepMonths is how long visits are kept, 1 to 60 (24).
	KeepMonths int `json:"keepMonths"`
	// RespectSignals counts nobody whose browser sends Do Not Track or
	// Global Privacy Control.
	RespectSignals bool `json:"respectSignals"`
	// KeepQuery are the query parameters kept with a page's path.
	KeepQuery []string `json:"keepQuery"`
	Goals     []Goal   `json:"goals"`
	Funnels   []Funnel `json:"funnels"`
	// AdClicks keeps the ID an ad network put on the link that began a
	// visit, so that Advertising can say which ad led to a goal. Off unless
	// someone turns it on: the ID may tell the network who clicked.
	AdClicks bool `json:"adClicks"`
	// Report is off, weekly or monthly.
	Report string `json:"report"`
	// LogServer reads visits from the proxy's access log on a server
	// instead of the script; LogPath names the file, or is empty for the
	// usual places.
	LogServer string `json:"logServer"`
	LogPath   string `json:"logPath"`
}

// Site is a website whose visits are counted.
type Site struct {
	ID string `json:"id"`
	SiteSettings
	// Key names the site in its script. It is public.
	Key      string `json:"key"`
	Revision int    `json:"revision"`
	// LastAt is the newest visit, and Events how many were collected and
	// refused by a limit this month.
	LastAt  *time.Time `json:"lastAt"`
	Events  int64      `json:"events"`
	Refused int64      `json:"refused"`
	// LogState and LogMessage say how the access log's last read went.
	LogState   string    `json:"logState"`
	LogMessage string    `json:"logMessage"`
	CreatedAt  time.Time `json:"createdAt"`

	tenant     tenant.ID
	secret     string
	reportedAt *time.Time
}

// SiteInput creates or changes a site.
type SiteInput struct {
	SiteSettings
	Revision int `json:"revision"`
}

// SiteList is the sites the caller may read.
type SiteList struct {
	Sites []Site `json:"sites"`
	// Manage says the caller may add and change sites.
	Manage bool `json:"manage"`
	// Tenant is set inside a tenant, where access logs and reports to the
	// Alerters are not offered.
	Tenant bool `json:"tenant"`
	// ImportRows is how many imported rows the tenant may keep, and Imported
	// how many it does.
	ImportRows int64 `json:"importRows"`
	Imported   int64 `json:"imported"`
}

// SiteSecret is the secret a site's server sends events with, shown once.
type SiteSecret struct {
	Site
	Secret string `json:"secret"`
}

// stored is the part of the settings kept as JSON.
type stored struct {
	Timezone       string   `json:"timezone"`
	KeepMonths     int      `json:"keepMonths"`
	RespectSignals bool     `json:"respectSignals"`
	KeepQuery      []string `json:"keepQuery"`
	Goals          []Goal   `json:"goals"`
	Funnels        []Funnel `json:"funnels"`
	Report         string   `json:"report"`
	AdClicks       bool     `json:"adClicks,omitempty"`
}

const (
	maxSites = 200
	maxGoals = 50
	// Each funnel is a query of its own in every report.
	maxFunnels = 20
	maxSteps   = 10
)

var (
	domainText = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	paramText  = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,40}$`)
	// credential matches parameters that hold secrets or say who someone
	// is: they cannot be kept.
	credential = regexp.MustCompile(`(?i)(token|secret|passw|^pwd$|auth|session|^sid$|^key$|api_?key|signature|^sig$|^code$|email|e-mail|phone|^name$|user|^uid$|jwt|otp)`)
)

func (s *SiteSettings) check() string {
	s.Name = clip(s.Name, 81)
	if n := len([]rune(s.Name)); n == 0 || n > 80 {
		return "Give the site a name of up to 80 characters"
	}
	domains := []string{}
	for _, d := range s.Domains {
		if d = hostname(strings.TrimSpace(d)); d == "" || slices.Contains(domains, d) {
			continue
		}
		if _, err := netip.ParseAddr(d); len(d) > 253 || (err != nil && !domainText.MatchString(d)) {
			return "Write domains as names, such as www.example.com"
		}
		domains = append(domains, d)
	}
	if s.Domains = domains; len(domains) == 0 || len(domains) > 20 {
		return "Give the site 1 to 20 domains"
	}
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "Local" {
		return "Unknown time zone"
	}
	if s.KeepMonths == 0 {
		s.KeepMonths = 24
	}
	if s.KeepMonths < 1 || s.KeepMonths > 60 {
		return "Keep visits for 1 to 60 months"
	}
	params := []string{}
	for _, p := range s.KeepQuery {
		if p = strings.TrimSpace(p); p == "" || slices.Contains(params, p) {
			continue
		}
		if !paramText.MatchString(p) {
			return "Query parameters are letters, digits and . _ -"
		}
		if credential.MatchString(p) {
			return "The parameter " + p + " may hold a secret or say who someone is, so it cannot be kept"
		}
		params = append(params, p)
	}
	if s.KeepQuery = params; len(params) > 20 {
		return "Keep up to 20 query parameters"
	}
	goals := []Goal{}
	for _, g := range s.Goals {
		g.Name, g.Match = clip(g.Name, 80), clip(g.Match, 300)
		if g.Name == "" || g.Match == "" || (g.Kind != "page" && g.Kind != "event") {
			return "A goal has a name, a kind (page or event) and what it matches"
		}
		if slices.ContainsFunc(goals, func(x Goal) bool { return x.Name == g.Name }) {
			return "Two goals are named " + g.Name
		}
		goals = append(goals, g)
	}
	if s.Goals = goals; len(goals) > maxGoals {
		return "A site has up to 50 goals"
	}
	funnels := []Funnel{}
	for _, f := range s.Funnels {
		if f.Name = clip(f.Name, 80); f.Name == "" || len(f.Steps) < 2 || len(f.Steps) > maxSteps {
			return "A funnel has a name and 2 to 10 steps"
		}
		if slices.ContainsFunc(funnels, func(x Funnel) bool { return x.Name == f.Name }) {
			return "Two funnels are named " + f.Name
		}
		steps := []Goal{}
		for _, g := range f.Steps {
			g.Name, g.Match = clip(g.Name, 80), clip(g.Match, 300)
			if g.Name == "" || g.Match == "" || (g.Kind != "page" && g.Kind != "event") {
				return "A step has a name, a kind (page or event) and what it matches"
			}
			steps = append(steps, g)
		}
		funnels = append(funnels, Funnel{f.Name, steps})
	}
	if s.Funnels = funnels; len(funnels) > maxFunnels {
		return "A site has up to 20 funnels"
	}
	if s.Report == "" {
		s.Report = "off"
	}
	if !slices.Contains([]string{"off", "weekly", "monthly"}, s.Report) {
		return "Send the report weekly, monthly or not at all"
	}
	if s.LogServer != "" && !uuidText.MatchString(s.LogServer) {
		return "Unknown server"
	}
	if s.LogServer == "" {
		s.LogPath = ""
	}
	if s.LogPath != "" && !agentprotocol.ValidProxyLogPath(s.LogPath) {
		return "The access log is a file below /var/log, /opt or /srv ending in .log or .json"
	}
	return ""
}

func (s SiteSettings) json() string {
	b, _ := json.Marshal(stored{s.Timezone, s.KeepMonths, s.RespectSignals, s.KeepQuery, s.Goals, s.Funnels, s.Report, s.AdClicks})
	return string(b)
}

func (s SiteSettings) location() *time.Location {
	if l, err := time.LoadLocation(s.Timezone); err == nil {
		return l
	}
	return time.UTC
}

// sites reads sites that match a condition over s and arguments from $1.
func (m *Module) sites(ctx context.Context, where string, args ...any) ([]Site, error) {
	return sitesOf(ctx, m.DB, m.now(), where, args...)
}

func sitesOf(ctx context.Context, q querier, now time.Time, where string, args ...any) ([]Site, error) {
	month := "'" + now.UTC().Format("2006-01") + "-01'::date"
	rows, err := q.Query(ctx, `SELECT s.id::text,s.name,s.domains,s.key,s.secret,s.enabled,s.settings,COALESCE(s.log_server::text,''),s.log_path,s.reported_at,s.revision,s.created_at,s.tenant_id,
 (SELECT max(v.last_at) FROM web_analytics_visits v WHERE v.site_id=s.id),COALESCE(u.events,0),COALESCE(u.refused,0),COALESCE(l.state,''),COALESCE(l.message,'')
 FROM web_analytics_sites s LEFT JOIN web_analytics_usage u ON u.site_id=s.id AND u.month=`+month+`
 LEFT JOIN web_analytics_logs l ON l.server_id=s.log_server AND l.path=s.log_path WHERE `+where+` ORDER BY lower(s.name),s.id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Site, error) {
		var s Site
		var raw []byte
		var owner int64
		if err := row.Scan(&s.ID, &s.Name, &s.Domains, &s.Key, &s.secret, &s.Enabled, &raw, &s.LogServer, &s.LogPath, &s.reportedAt, &s.Revision, &s.CreatedAt, &owner,
			&s.LastAt, &s.Events, &s.Refused, &s.LogState, &s.LogMessage); err != nil {
			return s, err
		}
		s.tenant = tenant.ID(owner)
		v := stored{Timezone: "UTC", KeepMonths: 24, RespectSignals: true, Report: "off"}
		err := json.Unmarshal(raw, &v)
		s.Timezone, s.KeepMonths, s.RespectSignals, s.KeepQuery, s.Goals, s.Funnels, s.Report, s.AdClicks = v.Timezone, v.KeepMonths, v.RespectSignals, v.KeepQuery, v.Goals, v.Funnels, v.Report, v.AdClicks
		if s.KeepQuery == nil {
			s.KeepQuery = []string{}
		}
		if s.Goals == nil {
			s.Goals = []Goal{}
		}
		if s.Funnels == nil {
			s.Funnels = []Funnel{}
		}
		return s, err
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

// reads says whether the person may read analytics: on the platform those
// who may read everything or hold a right, in a tenant every member.
func (m *Module) reads(r *http.Request) bool {
	return inTenant(r) || m.manages(r) || m.holds(r, ReadRight) || platform.Everything(platform.Reaching(r, "read"))
}

// mustManage answers for people who may not change sites.
func (m *Module) mustManage(w http.ResponseWriter, r *http.Request) bool {
	if m.manages(r) {
		return true
	}
	platform.Error(w, 403, "Changing Web Analytics needs the Web analytics right")
	return false
}

// site finds the site a request names in the caller's own tenant. Any
// other answers 404, as one that does not exist.
func (m *Module) site(w http.ResponseWriter, r *http.Request) (Site, bool) {
	if id := r.PathValue("id"); uuidText.MatchString(id) && m.reads(r) {
		list, err := m.sites(r.Context(), `s.id=$1 AND s.tenant_id=$2`, id, owner(r))
		if err != nil {
			platform.Error(w, 500, "Could not load the site")
			return Site{}, false
		}
		if len(list) == 1 {
			return m.shown(r, list[0]), true
		}
	}
	platform.Error(w, 404, "Site not found")
	return Site{}, false
}

// shown hides a server the person may not read.
func (m *Module) shown(r *http.Request, s Site) Site {
	if s.LogServer != "" && !m.manages(r) && (m.ServerVisible == nil || !m.ServerVisible(r, s.LogServer)) {
		s.LogServer, s.LogPath, s.LogMessage = "", "", ""
	}
	return s
}

func (m *Module) listSites(w http.ResponseWriter, r *http.Request) {
	out := SiteList{Sites: []Site{}, Manage: m.manages(r), Tenant: inTenant(r)}
	if m.reads(r) {
		list, err := m.sites(r.Context(), `s.tenant_id=$1`, owner(r))
		if err != nil {
			platform.Error(w, 500, "Could not load the sites")
			return
		}
		for _, s := range list {
			out.Sites = append(out.Sites, m.shown(r, s))
		}
		if out.Imported, err = imported(r.Context(), m.DB, owner(r)); err != nil {
			platform.Error(w, 500, "Could not load the sites")
			return
		}
		out.ImportRows = m.importRows(r.Context(), tenant.ID(owner(r)))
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

// input reads and checks a site's settings. Access logs belong to the
// platform's servers and reports go to its Alerters, so neither is offered
// in a tenant.
//
// An access log holds the visits of every site a server serves, and the
// right to manage analytics says nothing about servers. So only an
// administrator chooses the log, or the domains read from it.
func (m *Module) input(w http.ResponseWriter, r *http.Request, before SiteSettings) (SiteInput, bool) {
	in := SiteInput{SiteSettings: SiteSettings{Enabled: true, RespectSignals: true}}
	if !m.mustManage(w, r) || !platform.Decode(w, r, &in) {
		return in, false
	}
	msg := in.check()
	switch {
	case msg != "":
	case inTenant(r) && in.LogServer != "":
		msg = "Reading a proxy's access log is not available in a tenant; use the script"
	case inTenant(r) && in.Report != "off":
		msg = "Scheduled reports are not available in a tenant yet"
	case in.LogServer != "" && platform.CurrentUser(r).Role != "admin" &&
		(in.LogServer != before.LogServer || in.LogPath != before.LogPath || slices.ContainsFunc(in.Domains, func(d string) bool { return !covers(before.Domains, d) })):
		platform.Error(w, 403, "Only an administrator can choose an access log and the domains read from it")
		return in, false
	case in.LogServer != "" && in.LogServer != before.LogServer && (m.ServerVisible == nil || !m.ServerVisible(r, in.LogServer)):
		msg = "Unknown server"
	}
	if msg != "" {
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
		slog.ErrorContext(ctx, "Web Analytics: a change was not audited", "action", action, "error", err)
	}
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (m *Module) createSite(w http.ResponseWriter, r *http.Request) {
	in, ok := m.input(w, r, SiteSettings{})
	if !ok {
		return
	}
	ctx := r.Context()
	var n int
	key, err := randomHex(12)
	secret, err2 := randomHex(32)
	if err = errors.Join(err, err2, m.DB.QueryRow(ctx, `SELECT count(*) FROM web_analytics_sites WHERE tenant_id=$1`, owner(r)).Scan(&n)); err != nil {
		platform.Error(w, 500, "Could not add the site")
		return
	}
	if n >= maxSites {
		platform.Error(w, 409, "There are already 200 sites; remove one first")
		return
	}
	id := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO web_analytics_sites(id,name,domains,key,secret,enabled,settings,log_server,log_path,updated_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,$11)`,
		id, in.Name, in.Domains, key, m.Vault.SealBytesFor("webanalytics.site", id, []byte(secret)), in.Enabled, in.json(), nullable(in.LogServer), in.LogPath, platform.CurrentUser(r).Username, owner(r)); err != nil {
		platform.Error(w, 500, "Could not add the site")
		return
	}
	m.audited(r, "webanalytics.site.create", id, nil, in.SiteSettings)
	r.SetPathValue("id", id)
	if s, ok := m.site(w, r); ok {
		platform.JSON(w, 201, SiteSecret{s, secret})
	}
}

func (m *Module) updateSite(w http.ResponseWriter, r *http.Request) {
	before, ok := m.site(w, r)
	if !ok {
		return
	}
	in, ok := m.input(w, r, before.SiteSettings)
	if !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE web_analytics_sites SET name=$4,domains=$5,enabled=$6,settings=$7::jsonb,log_server=$8,log_path=$9,updated_by=$10,updated_at=now(),revision=revision+1 WHERE id=$1 AND tenant_id=$2 AND revision=$3`,
		before.ID, owner(r), in.Revision, in.Name, in.Domains, in.Enabled, in.json(), nullable(in.LogServer), in.LogPath, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not save the site")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This site changed since you opened it; reload it")
		return
	}
	m.audited(r, "webanalytics.site.update", before.ID, before.SiteSettings, in.SiteSettings)
	if s, ok := m.site(w, r); ok {
		platform.JSON(w, 200, s)
	}
}

func (m *Module) deleteSite(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	if !ok || !m.mustManage(w, r) {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM web_analytics_sites WHERE id=$1 AND tenant_id=$2`, s.ID, owner(r)); err != nil {
		platform.Error(w, 500, "Could not remove the site")
		return
	}
	m.audited(r, "webanalytics.site.delete", s.ID, s.SiteSettings, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) rotateSite(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	if !ok || !m.mustManage(w, r) {
		return
	}
	secret, err := randomHex(32)
	if err == nil {
		_, err = m.DB.Exec(r.Context(), `UPDATE web_analytics_sites SET secret=$3,revision=revision+1 WHERE id=$1 AND tenant_id=$2`, s.ID, owner(r), m.Vault.SealBytesFor("webanalytics.site", s.ID, []byte(secret)))
	}
	if err != nil {
		platform.Error(w, 500, "Could not rotate the secret")
		return
	}
	m.audited(r, "webanalytics.site.rotate", s.ID, nil, nil)
	s.Revision++
	platform.JSON(w, 200, SiteSecret{s, secret})
}

// View is a period and filters someone saved for a site.
type View struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Query is the page's query string.
	Query string `json:"query"`
}

// ViewInput saves a view.
type ViewInput struct {
	Name  string `json:"name"`
	Query string `json:"query"`
}

func (m *Module) listViews(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,query FROM web_analytics_views WHERE site_id=$1 AND tenant_id=$2 ORDER BY lower(name),id`, s.ID, owner(r))
	if err == nil {
		var list []View
		if list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[View]); err == nil {
			platform.JSON(w, 200, append([]View{}, list...))
			return
		}
	}
	platform.Error(w, 500, "Could not load the saved views")
}

func (m *Module) createView(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	var in ViewInput
	if !ok || !m.mustManage(w, r) || !platform.Decode(w, r, &in) {
		return
	}
	in.Name = clip(in.Name, 81)
	q, err := url.ParseQuery(in.Query)
	if err != nil || len(in.Query) > 1000 || in.Name == "" || len([]rune(in.Name)) > 80 {
		platform.Error(w, 400, "Give the view a name of up to 80 characters")
		return
	}
	for k := range q {
		if !slices.Contains(filterKeys, k) && !slices.Contains([]string{"days", "from", "to"}, k) {
			q.Del(k)
		}
	}
	out := View{platform.ID(), in.Name, q.Encode()}
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO web_analytics_views(id,site_id,name,query,tenant_id) SELECT $1,$2,$3,$4,$5 WHERE (SELECT count(*) FROM web_analytics_views WHERE site_id=$2)<50`, out.ID, s.ID, out.Name, out.Query, owner(r))
	if err != nil {
		platform.Error(w, 500, "Could not save the view")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "A site has up to 50 saved views; remove one first")
		return
	}
	m.audited(r, "webanalytics.view.create", s.ID, nil, out)
	platform.JSON(w, 201, out)
}

func (m *Module) deleteView(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	if !ok || !m.mustManage(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM web_analytics_views WHERE id::text=$1 AND site_id=$2 AND tenant_id=$3`, r.PathValue("view"), s.ID, owner(r))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Saved view not found")
		return
	}
	m.audited(r, "webanalytics.view.delete", s.ID, map[string]string{"view": r.PathValue("view")}, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// AdSites are the sites whose goals Advertising may count, for someone who
// may read them.
func (m *Module) AdSites(r *http.Request) ([]Site, error) {
	if !m.reads(r) {
		return nil, nil
	}
	return m.sites(r.Context(), `s.tenant_id=$1`, owner(r))
}
