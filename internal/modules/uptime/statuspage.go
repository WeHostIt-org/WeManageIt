package uptime

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// RegisterStatus adds the public status page routes: the page, its files,
// its incident feeds, Uptime Kuma's status page JSON and badges. None of
// them needs signing in, and none sets a cookie.
func (m *Module) RegisterStatus(mux *http.ServeMux) {
	mux.HandleFunc("GET /status/{slug}", m.statusPage)
	mux.HandleFunc("GET /status/{slug}/assets/{asset}", m.statusAsset)
	mux.HandleFunc("GET /status/{slug}/feed.rss", m.statusFeed)
	mux.HandleFunc("GET /status/{slug}/feed.atom", m.statusFeed)
	mux.HandleFunc("GET /api/status-page/{slug}", m.kumaStatusPage)
	mux.HandleFunc("GET /api/status-page/heartbeat/{slug}", m.kumaHeartbeats)
	mux.HandleFunc("GET /api/badge/slo/{id}", m.sloBadge)
	mux.HandleFunc("GET /api/badge/{id}/{kind}", m.badge)
	mux.HandleFunc("GET /api/badge/{id}/{kind}/{duration}", m.badge)
}

// Rendered pages and JSON are kept this long, per page.
const (
	statusTTL      = 10 * time.Second
	statusCacheMax = 512
)

type statusCache struct {
	mu      sync.Mutex
	entries map[string]*rendered
}

// statusCaches holds each module's cache (tests run several modules).
var statusCaches sync.Map

func (m *Module) statusCache() *statusCache {
	c, _ := statusCaches.LoadOrStore(m, &statusCache{entries: map[string]*rendered{}})
	return c.(*statusCache)
}

func (m *Module) cached(key string) *rendered {
	c := m.statusCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.entries[key]
	if r == nil {
		return nil
	}
	if age := m.now().Sub(r.at); age < 0 || age >= statusTTL {
		delete(c.entries, key)
		return nil
	}
	return r
}

func (m *Module) keep(key string, r *rendered) {
	c := m.statusCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= statusCacheMax {
		now := m.now()
		for k, e := range c.entries {
			if now.Sub(e.at) >= statusTTL {
				delete(c.entries, k)
			}
		}
		// Still full: drop arbitrary entries until there is room.
		for k := range c.entries {
			if len(c.entries) < statusCacheMax {
				break
			}
			delete(c.entries, k)
		}
	}
	c.entries[key] = r
}

// dropRendered forgets a page's cached renderings.
func (m *Module) dropRendered(pageID string) {
	c := m.statusCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.entries {
		if e.pageID == pageID {
			delete(c.entries, k)
		}
	}
}

func write(w http.ResponseWriter, r *http.Request, status int, header map[string]string, body []byte) {
	for k, v := range header {
		w.Header().Set(k, v)
	}
	if header["X-Frame-Options"] == "" {
		w.Header().Del("X-Frame-Options")
	}
	w.WriteHeader(status)
	if r.Method != "HEAD" {
		_, _ = w.Write(body)
	}
}

// notFoundPage is the 404 page, with the same policy as pages.
var notFoundPage = func() *rendered {
	var buf bytes.Buffer
	if err := pageTemplate.ExecuteTemplate(&buf, "not-found", struct{ Styles template.HTML }{template.HTML("<style>" + baseCSS + "</style>")}); err != nil {
		panic(err)
	}
	h := statusHeaders(PageOptions{}, []string{hashOf(baseCSS)}, nil, nil)
	h["Cache-Control"] = "no-store"
	h["X-Robots-Tag"] = "noindex"
	return &rendered{body: buf.Bytes(), header: h}
}()

func (m *Module) statusPage(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if !slugPattern.MatchString(slug) {
		write(w, r, 404, notFoundPage.header, notFoundPage.body)
		return
	}
	key := "page:" + slug
	out := m.cached(key)
	if out == nil {
		d, err := m.loadStatusPage(r.Context(), slug)
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				slog.ErrorContext(r.Context(), "Uptime: loading a status page failed", "page", slug, "error", err, "request_id", platform.RequestID(r.Context()))
				write(w, r, 503, map[string]string{"Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store", "Retry-After": "10",
					"Content-Security-Policy": "default-src 'none'; sandbox"}, []byte("The status page is unavailable for a moment; try again shortly.\n"))
				return
			}
			write(w, r, 404, notFoundPage.header, notFoundPage.body)
			return
		}
		if out, err = m.renderPage(d); err != nil {
			slog.ErrorContext(r.Context(), "Uptime: rendering a status page failed", "page", slug, "error", err, "request_id", platform.RequestID(r.Context()))
			http.Error(w, "The status page could not be shown", 500)
			return
		}
		m.keep(key, out)
	}
	write(w, r, 200, out.header, out.body)
}

// publicHeaders go on every public status response that is not a page.
func publicHeaders(contentType string, maxAge int) map[string]string {
	return map[string]string{
		"Content-Type":            contentType,
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"Cache-Control":           "public, max-age=" + strconv.Itoa(maxAge),
		"X-Frame-Options":         "DENY",
	}
}

func (m *Module) statusAsset(w http.ResponseWriter, r *http.Request) {
	slug, id := r.PathValue("slug"), r.PathValue("asset")
	notFound := func() {
		h := publicHeaders("text/plain; charset=utf-8", 0)
		h["Cache-Control"] = "no-store"
		write(w, r, 404, h, []byte("File not found\n"))
	}
	if slugPattern.MatchString(slug) && strings.HasPrefix(id, brandLogo) {
		m.tenantLogo(w, r, slug, id)
		return
	}
	if !slugPattern.MatchString(slug) || !uuidPattern.MatchString(id) {
		notFound()
		return
	}
	var typ, sum string
	var data []byte
	err := m.DB.QueryRow(r.Context(), `SELECT a.content_type,a.bytes,a.sha256 FROM uptime_assets a JOIN uptime_pages p ON p.id=a.page_id
 WHERE p.slug=$1 AND p.published AND a.id=$2`, slug, id).Scan(&typ, &data, &sum)
	if err != nil || !assetTypes[typ] {
		notFound()
		return
	}
	h := publicHeaders(typ, 31536000)
	h["Cache-Control"] = "public, max-age=31536000, immutable"
	h["ETag"] = `"` + sum + `"`
	// Pages are opaque origins, so their fonts are cross-origin requests.
	h["Access-Control-Allow-Origin"] = "*"
	h["Cross-Origin-Resource-Policy"] = "cross-origin"
	if typ == "image/svg+xml" {
		h["Content-Security-Policy"] = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	}
	if r.Header.Get("If-None-Match") == h["ETag"] {
		write(w, r, 304, h, nil)
		return
	}
	write(w, r, 200, h, data)
}

// Kuma's status page JSON.

type kumaConfig struct {
	Slug                  string  `json:"slug"`
	Title                 string  `json:"title"`
	Description           string  `json:"description"`
	Icon                  string  `json:"icon"`
	AutoRefreshInterval   int     `json:"autoRefreshInterval"`
	Theme                 string  `json:"theme"`
	Published             bool    `json:"published"`
	ShowTags              bool    `json:"showTags"`
	CustomCSS             string  `json:"customCSS"`
	FooterText            string  `json:"footerText"`
	ShowPoweredBy         bool    `json:"showPoweredBy"`
	GoogleAnalyticsID     *string `json:"googleAnalyticsId"`
	AnalyticsID           *string `json:"analyticsId"`
	AnalyticsScriptURL    *string `json:"analyticsScriptUrl"`
	AnalyticsType         *string `json:"analyticsType"`
	ShowCertificateExpiry bool    `json:"showCertificateExpiry"`
}

type kumaIncident struct {
	ID              string `json:"id"`
	Style           string `json:"style"`
	Title           string `json:"title"`
	Content         string `json:"content"`
	Pin             bool   `json:"pin"`
	CreatedDate     string `json:"createdDate"`
	LastUpdatedDate string `json:"lastUpdatedDate"`
}

type kumaTag struct {
	TagID string `json:"tag_id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Value string `json:"value"`
}

type kumaMonitor struct {
	ID                      string    `json:"id"`
	Name                    string    `json:"name"`
	SendURL                 bool      `json:"sendUrl"`
	Type                    string    `json:"type"`
	URL                     string    `json:"url,omitempty"`
	Tags                    []kumaTag `json:"tags,omitempty"`
	CertExpiryDaysRemaining *int      `json:"certExpiryDaysRemaining,omitempty"`
	ValidCert               *bool     `json:"validCert,omitempty"`
}

type kumaGroup struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Weight      int           `json:"weight"`
	MonitorList []kumaMonitor `json:"monitorList"`
}

type kumaTimeslot struct {
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type kumaMaintenance struct {
	ID           string         `json:"id"`
	Title        string         `json:"title"`
	Description  string         `json:"description"`
	Strategy     string         `json:"strategy"`
	Active       bool           `json:"active"`
	Status       string         `json:"status"`
	Timezone     string         `json:"timezone"`
	TimeslotList []kumaTimeslot `json:"timeslotList"`
}

// KumaStatusPage is GET /api/status-page/{slug}, as Uptime Kuma answers it.
type KumaStatusPage struct {
	Config          kumaConfig        `json:"config"`
	Incident        *kumaIncident     `json:"incident"`
	PublicGroupList []kumaGroup       `json:"publicGroupList"`
	MaintenanceList []kumaMaintenance `json:"maintenanceList"`
}

type kumaBeat struct {
	Status int    `json:"status"`
	Time   string `json:"time"`
	Msg    string `json:"msg"`
	Ping   *int   `json:"ping"`
}

// KumaHeartbeats is GET /api/status-page/heartbeat/{slug}.
type KumaHeartbeats struct {
	HeartbeatList map[string][]kumaBeat `json:"heartbeatList"`
	UptimeList    map[string]float64    `json:"uptimeList"`
}

// kumaTime is Kuma's database time format, in UTC.
func kumaTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05.000") }

func kumaView(d *pageData) KumaStatusPage {
	p := d.page
	out := KumaStatusPage{PublicGroupList: []kumaGroup{}, MaintenanceList: []kumaMaintenance{}}
	out.Config = kumaConfig{Slug: p.Slug, Title: p.Title, Description: p.Description, AutoRefreshInterval: p.Options.RefreshSeconds, Theme: p.Theme,
		Published: p.Published, ShowTags: p.Options.ShowTags, CustomCSS: p.CSS, FooterText: p.Footer, ShowPoweredBy: p.Options.ShowPoweredBy,
		ShowCertificateExpiry: p.Options.ShowCertExpiry}
	if p.Logo != nil {
		out.Config.Icon = "/status/" + p.Slug + "/assets/" + *p.Logo
	}
	if a := p.Options.Analytics; a != nil && a.Provider != "" {
		id, typ := a.ID, a.Provider
		out.Config.AnalyticsID, out.Config.AnalyticsType = &id, &typ
		if a.URL != "" {
			u := a.URL
			out.Config.AnalyticsScriptURL = &u
		}
		if a.Provider == "google" {
			out.Config.GoogleAnalyticsID = &id
		}
	}
	for _, in := range d.incidents {
		if in.ResolvedAt != nil || !in.Pinned {
			continue
		}
		ki := &kumaIncident{ID: in.ID, Style: in.Style, Title: in.Title, Pin: true, CreatedDate: kumaTime(in.StartedAt), LastUpdatedDate: kumaTime(in.UpdatedAt)}
		if len(in.Updates) > 0 {
			ki.Content = in.Updates[0].Body
		}
		out.Incident = ki
		break
	}
	for gi, g := range p.Groups {
		kg := kumaGroup{ID: g.ID, Name: g.Name, Weight: gi + 1, MonitorList: []kumaMonitor{}}
		for _, pm := range g.Monitors {
			mon, ok := d.monitors[pm.MonitorID]
			if !ok {
				continue
			}
			km := kumaMonitor{ID: mon.ID, Name: mon.Name, Type: mon.Type, SendURL: pm.ShowURL}
			if pm.DisplayName != "" {
				km.Name = pm.DisplayName
			}
			if pm.ShowURL {
				km.URL = monitorURL(mon.Spec)
			}
			if p.Options.ShowTags {
				km.Tags = []kumaTag{}
				for _, t := range mon.Tags {
					km.Tags = append(km.Tags, kumaTag{TagID: t.ID, Name: t.Name, Color: t.Color, Value: t.Value})
				}
			}
			if p.Options.ShowCertExpiry {
				days, valid := -1, false
				if c := mon.State.Cert; c != nil && !c.NotAfter.IsZero() {
					days, valid = certDays(c.NotAfter, d.now), c.Valid
				}
				km.CertExpiryDaysRemaining, km.ValidCert = &days, &valid
			}
			kg.MonitorList = append(kg.MonitorList, km)
		}
		out.PublicGroupList = append(out.PublicGroupList, kg)
	}
	for _, w := range d.windows {
		km := kumaMaintenance{ID: w.ID, Title: w.Title, Description: w.Description, Strategy: w.Strategy, Active: w.Active, Timezone: w.Timezone,
			Status: "scheduled", TimeslotList: []kumaTimeslot{}}
		if w.On {
			km.Status = "under-maintenance"
		}
		if w.From != nil && w.To != nil {
			km.TimeslotList = append(km.TimeslotList, kumaTimeslot{StartDate: kumaTime(*w.From), EndDate: kumaTime(*w.To)})
		}
		out.MaintenanceList = append(out.MaintenanceList, km)
	}
	return out
}

func kumaBeats(d *pageData) KumaHeartbeats {
	out := KumaHeartbeats{HeartbeatList: map[string][]kumaBeat{}, UptimeList: map[string]float64{}}
	for id, mon := range d.monitors {
		list := []kumaBeat{}
		words := beatWords(d, mon)
		for _, b := range mon.State.Recent {
			list = append(list, kumaBeat{Status: b.Status, Time: kumaTime(b.At), Msg: words(b), Ping: b.LatencyMs})
		}
		out.HeartbeatList[id] = list
		if u := mon.State.Uptime24h; u != nil {
			out.UptimeList[id+"_24"] = *u
		}
	}
	return out
}

// statusJSON answers one of the status page JSON routes from the cache.
func (m *Module) statusJSON(w http.ResponseWriter, r *http.Request, kind string, beats int, view func(*pageData) any) {
	slug := r.PathValue("slug")
	jsonError := func(status int, msg string) {
		h := publicHeaders("application/json", 0)
		h["Cache-Control"] = "no-store"
		b, _ := json.Marshal(map[string]any{"ok": false, "msg": msg})
		write(w, r, status, h, b)
	}
	if !slugPattern.MatchString(slug) {
		jsonError(404, "Status page not found")
		return
	}
	key := kind + ":" + slug
	out := m.cached(key)
	if out == nil {
		d, err := m.loadPageData(r.Context(), slug, beats)
		if errors.Is(err, pgx.ErrNoRows) {
			jsonError(404, "Status page not found")
			return
		}
		if err != nil {
			slog.ErrorContext(r.Context(), "Uptime: loading status page data failed", "page", slug, "error", err, "request_id", platform.RequestID(r.Context()))
			jsonError(503, "The status page is unavailable for a moment")
			return
		}
		body, err := json.Marshal(view(d))
		if err != nil {
			jsonError(500, "Could not write the status page")
			return
		}
		out = &rendered{pageID: d.page.ID, body: body, header: publicHeaders("application/json", 10), at: d.now}
		m.keep(key, out)
	}
	write(w, r, 200, out.header, out.body)
}

func (m *Module) kumaStatusPage(w http.ResponseWriter, r *http.Request) {
	m.statusJSON(w, r, "json", 0, func(d *pageData) any { return kumaView(d) })
}

func (m *Module) kumaHeartbeats(w http.ResponseWriter, r *http.Request) {
	m.statusJSON(w, r, "beats", 100, func(d *pageData) any { return kumaBeats(d) })
}

// Feeds.

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]{1,5})?$|^\[[0-9A-Fa-f:.]+\](:[0-9]{1,5})?$`)

// feedBase is the origin of the feeds' absolute links: the status domain
// the request came in on when it is a verified one, otherwise Core's
// public URL. A Host header Core does not know never ends up in a feed
// (and in caches in front). Without a public URL, links are relative.
func (m *Module) feedBase(r *http.Request) string {
	if host := requestHost(r.Host); host != "" && hostPattern.MatchString(r.Host) {
		if s, ok := m.lookupHost(r.Context(), host); ok && s.verified {
			scheme := "http"
			if r.TLS != nil || platform.ForwardedHTTPS(r) {
				scheme = "https"
			}
			return scheme + "://" + host
		}
	}
	var public string
	_ = m.DB.QueryRow(r.Context(), `SELECT public_url FROM auth_settings`).Scan(&public)
	if u, err := url.Parse(strings.TrimSpace(public)); err == nil && (u.Scheme == "http" || u.Scheme == "https") && hostPattern.MatchString(u.Host) {
		return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/")
	}
	return ""
}

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Atom    string     `xml:"xmlns:atom,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title         string    `xml:"title"`
	Link          string    `xml:"link"`
	Description   string    `xml:"description"`
	Self          atomLink  `xml:"atom:link"`
	LastBuildDate string    `xml:"lastBuildDate"`
	Items         []rssItem `xml:"item"`
}

type rssItem struct {
	Title       string  `xml:"title"`
	Link        string  `xml:"link"`
	GUID        rssGUID `xml:"guid"`
	PubDate     string  `xml:"pubDate"`
	Category    string  `xml:"category"`
	Description string  `xml:"description"`
}

type rssGUID struct {
	Value     string `xml:",chardata"`
	Permalink bool   `xml:"isPermaLink,attr"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr,omitempty"`
	Type string `xml:"type,attr,omitempty"`
}

type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	ID        string      `xml:"id"`
	Title     string      `xml:"title"`
	Updated   string      `xml:"updated"`
	Published string      `xml:"published"`
	Link      atomLink    `xml:"link"`
	Category  atomTerm    `xml:"category"`
	Content   atomContent `xml:"content"`
}

type atomTerm struct {
	Term string `xml:"term,attr"`
}

type atomContent struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

// incidentHTML is an incident's timeline as HTML for feed readers.
func incidentHTML(in Incident) string {
	var b strings.Builder
	for _, u := range in.Updates {
		b.WriteString("<p><strong>" + incidentWords[u.State] + "</strong> · " + when(u.At) + "</p>\n")
		b.WriteString(string(Markdown(u.Body)) + "\n")
	}
	return b.String()
}

func lastUpdate(in Incident) time.Time {
	t := in.StartedAt
	if len(in.Updates) > 0 && in.Updates[0].At.After(t) {
		t = in.Updates[0].At
	}
	if in.ResolvedAt != nil && in.ResolvedAt.After(t) {
		t = *in.ResolvedAt
	}
	return t
}

func (m *Module) statusFeed(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	atom := strings.HasSuffix(r.URL.Path, ".atom")
	notFound := func() {
		h := publicHeaders("text/plain; charset=utf-8", 0)
		h["Cache-Control"] = "no-store"
		write(w, r, 404, h, []byte("Status page not found\n"))
	}
	if !slugPattern.MatchString(slug) {
		notFound()
		return
	}
	ctx := r.Context()
	p, _, err := m.publicPage(ctx, slug)
	if err != nil {
		notFound()
		return
	}
	days := max(p.Options.IncidentDays, 90)
	list, err := m.Incidents(ctx, p.ID, m.now().AddDate(0, 0, -days), 50)
	if err != nil {
		slog.ErrorContext(ctx, "Uptime: status feed failed", "page", slug, "error", err, "request_id", platform.RequestID(r.Context()))
		http.Error(w, "The feed is unavailable for a moment", 503)
		return
	}
	pageURL := m.feedBase(r) + "/status/" + p.Slug
	updated := p.UpdatedAt
	for _, in := range list {
		if t := lastUpdate(in); t.After(updated) {
			updated = t
		}
	}
	var body []byte
	var typ string
	if atom {
		f := atomFeed{ID: "urn:uuid:" + p.ID, Title: p.Title + ": incidents", Updated: updated.UTC().Format(time.RFC3339),
			Links: []atomLink{{Href: pageURL, Rel: "alternate", Type: "text/html"}, {Href: pageURL + "/feed.atom", Rel: "self", Type: "application/atom+xml"}}}
		for _, in := range list {
			f.Entries = append(f.Entries, atomEntry{ID: "urn:uuid:" + in.ID, Title: in.Title + " (" + incidentWords[in.State] + ")",
				Updated: lastUpdate(in).UTC().Format(time.RFC3339), Published: in.StartedAt.UTC().Format(time.RFC3339),
				Link: atomLink{Href: pageURL, Rel: "alternate", Type: "text/html"}, Category: atomTerm{Term: in.State},
				Content: atomContent{Type: "html", Body: incidentHTML(in)}})
		}
		body, err = xml.MarshalIndent(f, "", "  ")
		typ = "application/atom+xml; charset=utf-8"
	} else {
		f := rssFeed{Version: "2.0", Atom: "http://www.w3.org/2005/Atom", Channel: rssChannel{Title: p.Title + ": incidents", Link: pageURL,
			Description: "Incidents and their updates on " + p.Title, Self: atomLink{Href: pageURL + "/feed.rss", Rel: "self", Type: "application/rss+xml"},
			LastBuildDate: updated.UTC().Format(time.RFC1123Z)}}
		for _, in := range list {
			f.Channel.Items = append(f.Channel.Items, rssItem{Title: in.Title + " (" + incidentWords[in.State] + ")", Link: pageURL,
				GUID: rssGUID{Value: "urn:uuid:" + in.ID}, PubDate: lastUpdate(in).UTC().Format(time.RFC1123Z), Category: in.State,
				Description: incidentHTML(in)})
		}
		body, err = xml.MarshalIndent(f, "", "  ")
		typ = "application/rss+xml; charset=utf-8"
	}
	if err != nil {
		http.Error(w, "The feed could not be written", 500)
		return
	}
	h := publicHeaders(typ, 60)
	if p.Options.NoIndex {
		h["X-Robots-Tag"] = "noindex"
	}
	write(w, r, 200, h, append([]byte(xml.Header), body...))
}

// onPublishedPage reports whether a monitor is on a published page.
func (m *Module) onPublishedPage(ctx context.Context, id string) bool {
	var owner tenant.ID
	if err := m.DB.QueryRow(ctx, `SELECT p.tenant_id FROM uptime_page_monitors pm JOIN uptime_page_groups g ON g.id=pm.group_id
 JOIN uptime_pages p ON p.id=g.page_id WHERE p.published AND pm.monitor_id=$1 LIMIT 1`, id).Scan(&owner); err != nil {
		return false
	}
	if owner == tenant.Platform {
		return true
	}
	if m.Tenants == nil {
		return false
	}
	t, err := m.Tenants.Page(ctx, owner)
	return err == nil && t.Open
}
