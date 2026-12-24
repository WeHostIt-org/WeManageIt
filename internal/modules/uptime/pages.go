package uptime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schema3 adds status pages, incidents and page assets.
const schema3 = `CREATE TABLE uptime_pages(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,slug text NOT NULL UNIQUE,title text NOT NULL,
 description text NOT NULL DEFAULT '',footer text NOT NULL DEFAULT '',logo uuid,theme text NOT NULL DEFAULT 'auto' CHECK(theme IN ('auto','dark','light')),
 published boolean NOT NULL DEFAULT false,options jsonb NOT NULL DEFAULT '{}',css text NOT NULL DEFAULT '',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL,version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE uptime_page_groups(id uuid PRIMARY KEY,page_id uuid NOT NULL REFERENCES uptime_pages(id) ON DELETE CASCADE,name text NOT NULL,position integer NOT NULL DEFAULT 0);
CREATE INDEX uptime_page_groups_page ON uptime_page_groups(page_id,position);
CREATE TABLE uptime_page_monitors(group_id uuid NOT NULL REFERENCES uptime_page_groups(id) ON DELETE CASCADE,
 monitor_id uuid NOT NULL REFERENCES uptime_monitors(id) ON DELETE CASCADE,position integer NOT NULL DEFAULT 0,
 display_name text NOT NULL DEFAULT '',show_url boolean NOT NULL DEFAULT false,PRIMARY KEY(group_id,monitor_id));
CREATE INDEX uptime_page_monitors_monitor ON uptime_page_monitors(monitor_id);
CREATE TABLE uptime_assets(id uuid PRIMARY KEY,page_id uuid NOT NULL REFERENCES uptime_pages(id) ON DELETE CASCADE,name text NOT NULL DEFAULT '',
 content_type text NOT NULL,bytes bytea NOT NULL,sha256 text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX uptime_assets_page ON uptime_assets(page_id);
CREATE TABLE uptime_incidents(id uuid PRIMARY KEY,title text NOT NULL,style text NOT NULL DEFAULT 'warning' CHECK(style IN ('info','warning','danger','primary','light','dark')),
 state text NOT NULL DEFAULT 'investigating' CHECK(state IN ('investigating','identified','monitoring','resolved')),pinned boolean NOT NULL DEFAULT true,
 page_ids uuid[] NOT NULL DEFAULT '{}',monitor_ids uuid[] NOT NULL DEFAULT '{}',started_at timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL,version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX uptime_incidents_time ON uptime_incidents(started_at DESC);
CREATE TABLE uptime_incident_updates(id bigserial PRIMARY KEY,incident_id uuid NOT NULL REFERENCES uptime_incidents(id) ON DELETE CASCADE,
 state text NOT NULL,body text NOT NULL,at timestamptz NOT NULL DEFAULT now(),author text NOT NULL DEFAULT '');
CREATE INDEX uptime_incident_updates_incident ON uptime_incident_updates(incident_id,at);`

// Page is a status page.
type Page struct {
	ID string `json:"id"`
	// Name is the internal name; Title is what visitors see.
	Name        string      `json:"name"`
	Slug        string      `json:"slug"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Footer      string      `json:"footer"`
	Logo        *string     `json:"logo"`
	Theme       string      `json:"theme"`
	Published   bool        `json:"published"`
	Options     PageOptions `json:"options"`
	CSS         string      `json:"css"`
	// Template is the published template (design §5.2); empty uses the
	// built-in layout. The design API reads and changes it.
	Template string `json:"-"`
	// MonitorCount counts the monitors shown, in lists.
	MonitorCount int         `json:"monitorCount"`
	Groups       []PageGroup `json:"groups"`
	Assets       []Asset     `json:"assets"`
	Version      int         `json:"version"`
	UpdatedAt    time.Time   `json:"updatedAt"`
}

// PageOptions are a status page's display settings, as in Uptime Kuma.
type PageOptions struct {
	ShowTags       bool `json:"showTags"`
	ShowPoweredBy  bool `json:"showPoweredBy"`
	ShowCertExpiry bool `json:"showCertExpiry"`
	// RefreshSeconds reloads the page; 0 never does (minimum 20).
	RefreshSeconds int  `json:"refreshSeconds"`
	NoIndex        bool `json:"noindex"`
	// ExternalImages allows https: images in the CSS and descriptions;
	// they tell a third party who views the page, so they are off by
	// default.
	ExternalImages bool `json:"externalImages"`
	// IncidentDays keeps resolved incidents on the page that many days.
	IncidentDays int `json:"incidentDays"`
	// Embed lets other sites frame the page.
	Embed bool `json:"embed"`
	// Analytics is a provider's site ID; Core writes the snippet.
	Analytics *Analytics `json:"analytics"`
	// ShowDetails shows the checks' own messages on the page and in its
	// JSON; off, failures show generic words ("timed out", "unexpected
	// status 503"), since probe messages can name internal addresses,
	// users and agents.
	ShowDetails bool `json:"showDetails"`
	// SLOs are the SLOs the page shows, by ID, in order. Each must be
	// marked as public; one that no longer is disappears from the page.
	SLOs []string `json:"slos,omitempty"`
}

// Analytics names a privacy-respecting snippet Core generates; pasted code
// is never accepted.
type Analytics struct {
	// Provider is google, umami, plausible or matomo.
	Provider string `json:"provider"`
	// ID is the site or measurement ID.
	ID string `json:"id"`
	// URL is the self-hosted Umami, Plausible or Matomo address.
	URL string `json:"url"`
	// Integrity is the script's Subresource Integrity hash
	// (sha384-…), required for a self-hosted server: only the providers'
	// own hosts may serve a script the page trusts unchecked.
	Integrity string `json:"integrity,omitempty"`
}

// analyticsHosts are the providers' own script origins, which need no
// integrity hash.
var analyticsHosts = map[string]*regexp.Regexp{
	"umami":     regexp.MustCompile(`^https://(cloud|analytics)\.umami\.is$`),
	"plausible": regexp.MustCompile(`^https://plausible\.io$`),
	"matomo":    regexp.MustCompile(`^https://[a-z0-9][a-z0-9-]{0,62}\.matomo\.cloud$`),
}

var sriPattern = regexp.MustCompile(`^sha(256|384|512)-[A-Za-z0-9+/]{43,86}={0,2}$`)

// officialAnalytics says whether a's script comes from its provider's own
// host.
func officialAnalytics(a *Analytics) bool {
	if a.Provider == "google" {
		return true
	}
	if a.Provider == "plausible" && a.URL == "" {
		return true
	}
	re := analyticsHosts[a.Provider]
	return re != nil && re.MatchString(strings.ToLower(a.URL))
}

// PageGroup is a titled list of monitors on a page.
type PageGroup struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Monitors []PageMonitor `json:"monitors"`
}

// PageMonitor is a monitor shown on a page.
type PageMonitor struct {
	MonitorID string `json:"monitorId"`
	// DisplayName replaces the monitor's name on the page.
	DisplayName string `json:"displayName"`
	// ShowURL links the monitor's address (Kuma's clickable URL).
	ShowURL bool `json:"showUrl"`
}

// Asset is an image or font a page uses.
type Asset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Size        int    `json:"size"`
}

var (
	slugPattern  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)
	analyticsID  = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,100}$`)
	reservedSlug = []string{"api", "assets", "static", "admin", "login", "status", "new"}
)

func (o *PageOptions) clean() error {
	if o.RefreshSeconds != 0 && (o.RefreshSeconds < 20 || o.RefreshSeconds > 86400) {
		return errors.New("Refresh every 20 seconds to 24 hours, or never")
	}
	if o.IncidentDays == 0 {
		o.IncidentDays = 14
	}
	if o.IncidentDays < 1 || o.IncidentDays > 365 {
		return errors.New("Keep resolved incidents 1 to 365 days")
	}
	if len(o.SLOs) > 20 {
		return errors.New("Show up to 20 SLOs")
	}
	for i, id := range o.SLOs {
		if !uuidPattern.MatchString(id) || slices.Contains(o.SLOs[:i], id) {
			return errors.New("Each SLO appears once, named by its ID")
		}
	}
	if a := o.Analytics; a != nil {
		if a.Provider == "" {
			o.Analytics = nil
			return nil
		}
		if !slices.Contains([]string{"google", "umami", "plausible", "matomo"}, a.Provider) || !analyticsID.MatchString(a.ID) {
			return errors.New("Analytics takes a provider (Google, Umami, Plausible or Matomo) and its site ID")
		}
		if a.Provider == "google" {
			a.URL = ""
		} else if a.URL != "" || a.Provider != "plausible" {
			u, err := urlHTTPS(a.URL)
			if err != nil {
				return errors.New("Give the analytics server's https address")
			}
			a.URL = u
		}
		a.Integrity = strings.TrimSpace(a.Integrity)
		if officialAnalytics(a) {
			a.Integrity = ""
		} else if !sriPattern.MatchString(a.Integrity) {
			return errors.New("A self-hosted analytics script needs its integrity hash (sha384-…), so the page runs only that script")
		}
	}
	return nil
}

// urlHTTPS checks an https base address and returns it without a trailing
// slash.
func urlHTTPS(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if !strings.HasPrefix(raw, "https://") || len(raw) > 300 || strings.ContainsAny(raw, " \"'<>`") {
		return "", errors.New("not an https address")
	}
	return raw, nil
}

// PageInput creates or replaces a page.
type PageInput struct {
	Name        string      `json:"name"`
	Slug        string      `json:"slug"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Footer      string      `json:"footer"`
	Logo        *string     `json:"logo"`
	Theme       string      `json:"theme"`
	Published   bool        `json:"published"`
	Options     PageOptions `json:"options"`
	CSS         string      `json:"css"`
	Groups      []PageGroup `json:"groups"`
	Version     int         `json:"version"`
}

func (in *PageInput) validate() error {
	in.Name, in.Title, in.Slug = strings.TrimSpace(in.Name), strings.TrimSpace(in.Title), strings.ToLower(strings.TrimSpace(in.Slug))
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 150 {
		return errors.New("Give the page a title of up to 150 characters")
	}
	if in.Name == "" {
		in.Name = in.Title
	}
	if utf8.RuneCountInString(in.Name) > 150 {
		return errors.New("Name the page in up to 150 characters")
	}
	if !slugPattern.MatchString(in.Slug) || slices.Contains(reservedSlug, in.Slug) {
		return errors.New("The address is 1–64 lower-case letters, digits and dashes (not api, assets, static, admin, login, status or new)")
	}
	if utf8.RuneCountInString(in.Description) > 5000 || utf8.RuneCountInString(in.Footer) > 2000 {
		return errors.New("Keep the description under 5000 and the footer under 2000 characters")
	}
	if in.Theme == "" {
		in.Theme = "auto"
	}
	if !slices.Contains([]string{"auto", "dark", "light"}, in.Theme) {
		return errors.New("The theme is auto, dark or light")
	}
	if len(in.CSS) > 256<<10 {
		return errors.New("Keep the CSS under 256 KiB")
	}
	if err := in.Options.clean(); err != nil {
		return err
	}
	if len(in.Groups) > 50 {
		return errors.New("Use up to 50 groups")
	}
	seen := map[string]bool{}
	for i := range in.Groups {
		g := &in.Groups[i]
		g.Name = strings.TrimSpace(g.Name)
		if utf8.RuneCountInString(g.Name) > 150 {
			return errors.New("Name groups in up to 150 characters")
		}
		if g.ID == "" || !uuidPattern.MatchString(g.ID) {
			g.ID = platform.ID()
		}
		if len(g.Monitors) > 500 {
			return errors.New("Show up to 500 monitors in a group")
		}
		for j := range g.Monitors {
			pm := &g.Monitors[j]
			if !uuidPattern.MatchString(pm.MonitorID) || seen[g.ID+pm.MonitorID] {
				return errors.New("Each monitor appears once per group, named by its ID")
			}
			seen[g.ID+pm.MonitorID] = true
			pm.DisplayName = strings.TrimSpace(pm.DisplayName)
			if utf8.RuneCountInString(pm.DisplayName) > 150 {
				return errors.New("Keep display names under 150 characters")
			}
		}
	}
	if in.Logo != nil && *in.Logo == "" {
		in.Logo = nil
	}
	if in.Logo != nil && !uuidPattern.MatchString(*in.Logo) {
		return errors.New("The logo is one of the page's images")
	}
	return nil
}

const pageColumns = `id::text,name,slug,title,description,footer,logo::text,theme,published,options,css,template,version,updated_at`

func scanPage(row pgx.Row) (Page, error) {
	var p Page
	var opts []byte
	err := row.Scan(&p.ID, &p.Name, &p.Slug, &p.Title, &p.Description, &p.Footer, &p.Logo, &p.Theme, &p.Published, &opts, &p.CSS, &p.Template, &p.Version, &p.UpdatedAt)
	if err == nil {
		_ = json.Unmarshal(opts, &p.Options)
	}
	p.Groups, p.Assets = []PageGroup{}, []Asset{}
	return p, err
}

// loadPage reads a page with its groups and assets. where selects by id
// or slug.
func (m *Module) loadPage(ctx context.Context, where string, arg any) (Page, error) {
	p, err := scanPage(m.DB.QueryRow(ctx, `SELECT `+pageColumns+` FROM uptime_pages WHERE `+where, arg))
	if err != nil {
		return p, err
	}
	rows, err := m.DB.Query(ctx, `SELECT g.id::text,g.name,pm.monitor_id::text,pm.display_name,pm.show_url FROM uptime_page_groups g
 LEFT JOIN uptime_page_monitors pm ON pm.group_id=g.id WHERE g.page_id=$1 ORDER BY g.position,g.name,pm.position`, p.ID)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var gid, gname string
		var mid, dname *string
		var show *bool
		if err := rows.Scan(&gid, &gname, &mid, &dname, &show); err != nil {
			rows.Close()
			return p, err
		}
		if len(p.Groups) == 0 || p.Groups[len(p.Groups)-1].ID != gid {
			p.Groups = append(p.Groups, PageGroup{ID: gid, Name: gname, Monitors: []PageMonitor{}})
		}
		if mid != nil {
			g := &p.Groups[len(p.Groups)-1]
			g.Monitors = append(g.Monitors, PageMonitor{MonitorID: *mid, DisplayName: *dname, ShowURL: *show})
		}
	}
	rows.Close()
	arows, err := m.DB.Query(ctx, `SELECT id::text,name,content_type,octet_length(bytes) FROM uptime_assets WHERE page_id=$1 ORDER BY created_at`, p.ID)
	if err != nil {
		return p, err
	}
	defer arows.Close()
	for arows.Next() {
		var a Asset
		if err := arows.Scan(&a.ID, &a.Name, &a.ContentType, &a.Size); err != nil {
			return p, err
		}
		p.Assets = append(p.Assets, a)
	}
	return p, arows.Err()
}

func (m *Module) pages(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT `+pageColumns+` FROM uptime_pages ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load status pages")
		return
	}
	out := []Page{}
	for rows.Next() {
		p, err := scanPage(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load status pages")
			return
		}
		out = append(out, p)
	}
	rows.Close()
	counts, err := m.DB.Query(r.Context(), `SELECT g.page_id::text,count(DISTINCT pm.monitor_id) FROM uptime_page_groups g JOIN uptime_page_monitors pm ON pm.group_id=g.id GROUP BY g.page_id`)
	if err == nil {
		byPage := map[string]int{}
		for counts.Next() {
			var id string
			var n int
			if counts.Scan(&id, &n) == nil {
				byPage[id] = n
			}
		}
		counts.Close()
		for i := range out {
			out[i].MonitorCount = byPage[out[i].ID]
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) page(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Status page not found")
		return
	}
	p, err := m.loadPage(r.Context(), "id=$1", id)
	if err != nil {
		platform.Error(w, 404, "Status page not found")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) savePage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PageInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.SanitizeCSS != nil {
		clean, err := m.SanitizeCSS(in.CSS, in.Options.ExternalImages)
		if err != nil {
			platform.Error(w, 400, "The CSS: "+err.Error())
			return
		}
		in.CSS = clean
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if len(in.Options.SLOs) > 0 {
		shown := map[string]PublicSLO{}
		if m.SLOs != nil {
			shown = m.SLOs(ctx, in.Options.SLOs)
		}
		for _, slo := range in.Options.SLOs {
			if _, ok := shown[slo]; !ok && !m.pageShowsSLO(ctx, id, slo) {
				platform.Error(w, 400, "A page shows only SLOs that are marked as public in Observe")
				return
			}
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the page")
		return
	}
	defer tx.Rollback(ctx)
	opts, _ := json.Marshal(in.Options)
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO uptime_pages(id,name,slug,title,description,footer,logo,theme,published,options,css,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,'')::uuid)`, id, in.Name, in.Slug, in.Title, in.Description, in.Footer, in.Logo, in.Theme,
			in.Published, opts, in.CSS, platform.CurrentUser(r).ID)
	} else {
		if !uuidPattern.MatchString(id) {
			platform.Error(w, 404, "Status page not found")
			return
		}
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `UPDATE uptime_pages SET name=$2,slug=$3,title=$4,description=$5,footer=$6,logo=$7,theme=$8,published=$9,options=$10,css=$11,
 version=version+1,updated_at=now() WHERE id=$1 AND version=$12`, id, in.Name, in.Slug, in.Title, in.Description, in.Footer, in.Logo, in.Theme, in.Published, opts, in.CSS, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This page changed or was deleted since you opened it; reload and try again")
			return
		}
	}
	if err == nil && in.Logo != nil {
		var ok bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_assets WHERE id=$1 AND page_id=$2 AND content_type LIKE 'image/%')`, *in.Logo, id).Scan(&ok); err == nil && !ok {
			platform.Error(w, 400, "The logo is one of the page's images")
			return
		}
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM uptime_page_groups WHERE page_id=$1`, id)
	}
	for gi, g := range in.Groups {
		if err != nil {
			break
		}
		if _, err = tx.Exec(ctx, `INSERT INTO uptime_page_groups(id,page_id,name,position) VALUES($1,$2,$3,$4)`, g.ID, id, g.Name, gi); err != nil {
			break
		}
		for mi, pm := range g.Monitors {
			if _, err = tx.Exec(ctx, `INSERT INTO uptime_page_monitors(group_id,monitor_id,position,display_name,show_url) VALUES($1,$2,$3,$4,$5)`,
				g.ID, pm.MonitorID, mi, pm.DisplayName, pm.ShowURL); err != nil {
				break
			}
		}
	}
	if err == nil {
		audit := in
		audit.CSS = fmt.Sprintf("%d bytes", len(in.CSS))
		err = platform.AuditTx(ctx, tx, r, "uptime.page.save", "status-page:"+id, "success", nil, audit)
	}
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "uptime_pages_slug_key"):
			platform.Error(w, 409, "Another page uses that address")
		case strings.Contains(err.Error(), "uptime_pages_name_key"):
			platform.Error(w, 409, "Another page has that name")
		case strings.Contains(err.Error(), "uptime_page_monitors_monitor_id_fkey"):
			platform.Error(w, 400, "Monitor not found")
		case strings.Contains(err.Error(), "uptime_page_groups_pkey"):
			platform.Error(w, 400, "Group IDs are taken by another page")
		default:
			platform.Error(w, 500, "Could not save the page")
		}
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the page")
		return
	}
	m.pageChanged(id)
	m.domainsChanged(ctx)
	p, err := m.loadPage(ctx, "id=$1", id)
	if err != nil {
		platform.Error(w, 500, "Could not load the page")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) removePage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM uptime_pages WHERE id::text=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Status page not found")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE uptime_incidents SET page_ids=array_remove(page_ids,$1::uuid) WHERE $1::uuid=ANY(page_ids)`, id)
	platform.Audit(m.DB, r, "uptime.page.delete", "status-page:"+id, "success")
	m.pageChanged(id)
	m.domainsChanged(r.Context())
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Images and fonts a page may use, by the type their bytes show.
var assetTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/svg+xml": true, "image/x-icon": true,
	"font/woff2": true, "font/woff": true}

// sniffAsset finds an asset's type from its bytes; SVG is checked to hold
// no script.
func sniffAsset(b []byte) (string, error) {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", nil
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg", nil
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif", nil
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp", nil
	case bytes.HasPrefix(b, []byte{0, 0, 1, 0}):
		return "image/x-icon", nil
	case bytes.HasPrefix(b, []byte("wOF2")):
		return "font/woff2", nil
	case bytes.HasPrefix(b, []byte("wOFF")):
		return "font/woff", nil
	}
	head := strings.ToLower(string(b[:min(len(b), 1024)]))
	if strings.Contains(head, "<svg") {
		low := strings.ToLower(string(b))
		for _, bad := range []string{"<script", "javascript:", "onload", "onerror", "onclick", "<foreignobject", "<iframe", "<embed", "<object", "xlink:href=\"http", "href=\"http", "@import"} {
			if strings.Contains(low, bad) {
				return "", errors.New("SVG images may not contain scripts, event handlers, external links or embedded documents")
			}
		}
		return "image/svg+xml", nil
	}
	return "", errors.New("Upload PNG, JPEG, GIF, WebP, SVG or ICO images, or WOFF/WOFF2 fonts")
}

func (m *Module) uploadAsset(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	var in struct {
		Name string `json:"name"`
		// Data is the file, base64.
		Data string `json:"data"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	b, err := base64.StdEncoding.DecodeString(in.Data)
	if err != nil || len(b) == 0 || len(b) > 1<<20 {
		platform.Error(w, 400, "Upload a file of up to 1 MiB, base64-encoded")
		return
	}
	typ, err := sniffAsset(b)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var count int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM uptime_assets WHERE page_id::text=$1`, id).Scan(&count); err != nil || count >= 50 {
		platform.Error(w, 400, "A page holds up to 50 files")
		return
	}
	sum := sha256.Sum256(b)
	aid := platform.ID()
	name := strings.TrimSpace(in.Name)
	if utf8.RuneCountInString(name) > 120 {
		name = string([]rune(name)[:120])
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO uptime_assets(id,page_id,name,content_type,bytes,sha256) SELECT $1,id,$3,$4,$5,$6 FROM uptime_pages WHERE id::text=$2`,
		aid, id, name, typ, b, hex.EncodeToString(sum[:])); err != nil {
		platform.Error(w, 404, "Status page not found")
		return
	}
	platform.Audit(m.DB, r, "uptime.page.asset", "status-page:"+id, "success")
	m.pageChanged(id)
	platform.JSON(w, 200, Asset{ID: aid, Name: name, ContentType: typ, Size: len(b)})
}

func (m *Module) removeAsset(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM uptime_assets WHERE id::text=$1 AND page_id::text=$2`, r.PathValue("asset"), id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "File not found")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE uptime_pages SET logo=NULL WHERE id::text=$1 AND logo::text=$2`, id, r.PathValue("asset"))
	platform.Audit(m.DB, r, "uptime.page.asset.delete", "status-page:"+id, "success")
	m.pageChanged(id)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// pageChanged drops cached renderings of a page.
func (m *Module) pageChanged(id string) {
	m.dropRendered(id)
	if m.OnPageChanged != nil {
		m.OnPageChanged(id)
	}
}
