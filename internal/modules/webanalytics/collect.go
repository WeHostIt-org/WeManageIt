package webanalytics

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
	"wemanageit/internal/platform/tenant"
)

//go:embed script.js
var scriptSource string

const (
	maxHit = 8 << 10
	// Limits a minute: of one address, and of one site.
	perAddress = 120
	perSite    = 6000
	// readFor is how long a sender may take.
	readFor = 10 * time.Second
	// idle ends a visit.
	idle = 30 * time.Minute
)

func (m *Module) script(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	words, _ := json.Marshal(m.Limits.Get(r.Context()).SecretParameters)
	_, _ = io.WriteString(w, strings.Replace(scriptSource, "SECRET_PARAMETERS", string(words), 1))
}

// cors lets any page read the empty answer: which sites may send is
// decided by the site's domains. Credentials are never allowed.
func cors(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	w.Header().Set("Cache-Control", "no-store")
}

func preflight(w http.ResponseWriter, _ *http.Request) {
	cors(w)
	w.Header().Set("Access-Control-Allow-Methods", "POST")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.WriteHeader(http.StatusNoContent)
}

// Hit is a page view or event as the script sends it.
type Hit struct {
	// Site is the site's key.
	Site string `json:"site"`
	// Kind is view, event, outbound, download or leave.
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	Referrer string `json:"referrer"`
	// Name is a custom event's name, or where an outbound link or a
	// download goes.
	Name string `json:"name"`
}

// ServerHit is what a site's own server sends, for the visitor it serves.
type ServerHit struct {
	Hit
	// Address and UserAgent are the visitor's. They are used once and
	// never stored.
	Address   string `json:"address"`
	UserAgent string `json:"userAgent"`
}

// visit is a hit with who sent it, on its way to being counted.
type visit struct {
	Hit
	at             time.Time
	address, agent string
	// country is what a trusted proxy says; empty looks the address up.
	country string
}

// proxyCountry is the country a trusted proxy names in CF-IPCountry; the
// header of anyone else is not believed.
func proxyCountry(r *http.Request) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !platform.TrustedProxy(net.IP(peer.Addr().Unmap().AsSlice())) {
		return ""
	}
	c := strings.ToUpper(r.Header.Get("CF-IPCountry"))
	// XX and T1 are Cloudflare's codes for unknown and Tor.
	if len(c) != 2 || c == "XX" || strings.Trim(c, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return ""
	}
	return c
}

var keyText = regexp.MustCompile(`^[0-9a-f]{24}$`)

// siteByKey finds an enabled site whose tenant's work runs.
func (m *Module) siteByKey(ctx context.Context, key string) (Site, bool, error) {
	if !keyText.MatchString(key) {
		return Site{}, false, nil
	}
	list, err := m.sites(ctx, `s.key=$1 AND s.enabled`, key)
	if err != nil || len(list) != 1 {
		return Site{}, false, err
	}
	s := list[0]
	return s, s.tenant == tenant.Platform || (m.TenantOpen != nil && m.TenantOpen(ctx, s.tenant)), nil
}

func readHit(w http.ResponseWriter, r *http.Request, into any) bool {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(readFor))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHit))
	if err != nil {
		platform.Error(w, 413, "An event is at most 8 KiB")
		return false
	}
	if json.Unmarshal(body, into) != nil {
		platform.Error(w, 400, "The event is not valid")
		return false
	}
	return true
}

func (m *Module) tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	platform.Error(w, 429, "Too many events; try again in a minute")
}

// enter takes places, or answers that there are none.
func (m *Module) enter(ctx context.Context, w http.ResponseWriter, seats []intake.Seat) (leave func(), ok bool) {
	if leave, ok = m.taking.Enter(seats...); !ok {
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 429, "Too many events at once; try again in a moment")
	}
	return leave, ok
}

// collect takes a hit from a visitor's browser. The browser itself names
// the page's origin, which must be one of the site's domains, so a key
// copied from a site's source counts nothing elsewhere.
func (m *Module) collect(w http.ResponseWriter, r *http.Request) {
	cors(w)
	ctx := tenant.AsPlatform(r.Context())
	address := platform.ClientIP(r)
	if !m.rate.Address("a:", address, perAddress, m.now()) {
		m.tooMany(w)
		return
	}
	var h Hit
	if !readHit(w, r, &h) {
		return
	}
	leave, ok := m.enter(ctx, w, m.Limits.Get(ctx).arrived(address))
	if !ok {
		return
	}
	defer leave()
	s, ok, err := m.siteByKey(ctx, h.Site)
	if err != nil {
		platform.Error(w, 503, "Try again shortly")
		return
	}
	origin, err := url.Parse(r.Header.Get("Origin"))
	if !ok || err != nil || !covers(s.Domains, origin.Hostname()) {
		platform.Error(w, 403, "Unknown site, or a page that is not one of its domains")
		return
	}
	if s.RespectSignals && (r.Header.Get("Sec-GPC") == "1" || r.Header.Get("DNT") == "1") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if s.LogServer != "" && h.Kind == KindView {
		// The access log counts this site's pages; the script adds events.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	m.answer(ctx, w, s, visit{Hit: h, at: m.now().UTC(), address: address, agent: r.UserAgent(), country: proxyCountry(r)})
}

// serverEvent takes a hit from a site's own server, which knows the site's
// secret.
func (m *Module) serverEvent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := tenant.AsPlatform(r.Context())
	if !m.rate.Address("s:", platform.ClientIP(r), perSite, m.now()) {
		m.tooMany(w)
		return
	}
	var h ServerHit
	if !readHit(w, r, &h) {
		return
	}
	leave, ok := m.enter(ctx, w, m.Limits.Get(ctx).arrived(platform.ClientIP(r)))
	if !ok {
		return
	}
	defer leave()
	s, ok, err := m.siteByKey(ctx, h.Site)
	if err != nil {
		platform.Error(w, 503, "Try again shortly")
		return
	}
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	secret, err := m.Vault.OpenBytesFor("webanalytics.site", s.ID, s.secret)
	if !ok || !bearer || err != nil || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), secret) != 1 {
		platform.Error(w, 401, "Unknown site or wrong secret")
		return
	}
	if a, err := netip.ParseAddr(h.Address); err != nil || a.Zone() != "" {
		platform.Error(w, 400, "address is the visitor's IP address")
		return
	}
	m.answer(ctx, w, s, visit{Hit: h.Hit, at: m.now().UTC(), address: h.Address, agent: h.UserAgent})
}

var (
	errInvalid = errors.New("the event is not valid")
	errFull    = errors.New("the month's events are used up")
)

func (m *Module) answer(ctx context.Context, w http.ResponseWriter, s Site, v visit) {
	if !m.rate.Key("k:"+s.ID, perSite, m.now()) {
		m.tooMany(w)
		return
	}
	leave, ok := m.enter(ctx, w, m.Limits.Get(ctx).belongs(s))
	if !ok {
		return
	}
	defer leave()
	switch err := m.count(ctx, s, v); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, errInvalid):
		platform.Error(w, 400, "The event is not valid")
	case errors.Is(err, errFull):
		w.Header().Set("Retry-After", "86400")
		platform.Error(w, 429, "This month's events are used up")
	default:
		// The error may quote what was sent, so only its kind is logged.
		slog.WarnContext(ctx, "Web Analytics: an event could not be counted", "site", s.ID)
		platform.Error(w, 503, "Try again shortly")
	}
}

// allowance is how much of a tenant's month is left, read once a minute.
type allowance struct {
	at   time.Time
	full bool
}

// full says whether a tenant used up its month's events.
func (m *Module) full(ctx context.Context, id tenant.ID) bool {
	if id == tenant.Platform || m.Limit == nil {
		return false
	}
	now := m.now()
	if v, ok := m.limit.Load(id); ok && now.Sub(v.(allowance).at) < time.Minute {
		return v.(allowance).full
	}
	a := allowance{at: now}
	if most := m.Limit(ctx, id); most != nil {
		var used int64
		if err := m.DB.QueryRow(ctx, `SELECT COALESCE(sum(events),0)::bigint FROM web_analytics_usage WHERE tenant_id=$1 AND month=$2::date`, int64(id), month(now)).Scan(&used); err == nil {
			a.full = used >= *most
		}
	}
	m.limit.Store(id, a)
	return a.full
}

func month(t time.Time) string { return t.UTC().Format("2006-01") + "-01" }

// count keeps a hit: it finds or begins its visit and adds the event. A
// crawler's is dropped without a word.
func (m *Module) count(ctx context.Context, s Site, v visit) error {
	if isBot(v.agent) {
		return nil
	}
	if !slices.Contains([]string{KindView, KindEvent, KindOutbound, KindDownload, kindLeave}, v.Kind) {
		return errInvalid
	}
	p, ok := parsePage(v.URL, s.KeepQuery)
	if !ok || !covers(s.Domains, p.host) {
		return errInvalid
	}
	name := ""
	if v.Kind != KindView && v.Kind != kindLeave {
		if name, ok = eventName(v.Kind, v.Name); !ok {
			return errInvalid
		}
	}
	// Everything written belongs to the site's tenant.
	ctx = tenant.With(ctx, s.tenant)
	salt, err := m.salt(ctx, s.ID, v.at)
	if err != nil {
		return err
	}
	visitor := visitorHash(salt, s.ID, v.address, v.agent)
	if v.Kind == kindLeave {
		// Only how long the visit lasted: a leave never begins one.
		_, err = m.DB.Exec(ctx, `UPDATE web_analytics_visits SET last_at=GREATEST(last_at,$3) WHERE id=(SELECT id FROM web_analytics_visits WHERE site_id=$1 AND visitor=$2 AND last_at>$3::timestamptz-interval '30 minutes' ORDER BY last_at DESC LIMIT 1)`, s.ID, visitor, v.at)
		return err
	}
	if m.full(ctx, s.tenant) {
		_, _ = m.DB.Exec(ctx, `INSERT INTO web_analytics_usage(site_id,month,refused) VALUES($1,$2::date,1) ON CONFLICT(site_id,month) DO UPDATE SET refused=web_analytics_usage.refused+1`, s.ID, month(v.at))
		return errFull
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Two hits of one visitor at once must not begin two visits.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(encode($1,'hex'),0))`, visitor); err != nil {
		return err
	}
	views, events := 1, 0
	if v.Kind != KindView {
		views, events = 0, 1
	}
	if !s.AdClicks {
		p.clickKind, p.clickID, p.ad = "", "", ""
	}
	var id string
	err = tx.QueryRow(ctx, `UPDATE web_analytics_visits SET last_at=GREATEST(last_at,$3),views=views+$4,events=events+$5,entry=CASE WHEN entry='' THEN $6 ELSE entry END,exit=CASE WHEN $6<>'' THEN $6 ELSE exit END
 WHERE id=(SELECT id FROM web_analytics_visits WHERE site_id=$1 AND visitor=$2 AND last_at>$3::timestamptz-interval '30 minutes' ORDER BY last_at DESC LIMIT 1) RETURNING id::text`,
		s.ID, visitor, v.at, views, events, onView(v.Kind, p.path)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		id = platform.ID()
		device, browser, system := family(v.agent)
		country := v.country
		if a, perr := netip.ParseAddr(v.address); country == "" && perr == nil && m.Country != nil {
			country = m.Country(a)
		}
		referrer := referrerHost(v.Referrer, s.Domains)
		_, err = tx.Exec(ctx, `INSERT INTO web_analytics_visits(id,site_id,visitor,started_at,last_at,views,events,entry,exit,referrer,source,medium,campaign,country,device,browser,os) VALUES($1,$2,$3,$4,$4,$5,$6,$7,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			id, s.ID, visitor, v.at, views, events, onView(v.Kind, p.path), referrer, source(p, referrer), p.utmMedium, p.utmCampaign, country, device, browser, system)
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO web_analytics_events(id,site_id,visit_id,at,kind,path,name) VALUES($1,$2,$3,$4,$5,$6,$7)`, platform.ID(), s.ID, id, v.at, v.Kind, p.path, name); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO web_analytics_usage(site_id,month,events) VALUES($1,$2::date,1) ON CONFLICT(site_id,month) DO UPDATE SET events=web_analytics_usage.events+1`, s.ID, month(v.at)); err != nil {
		return err
	}
	var goals []AdGoal
	if s.AdClicks && m.AdGoal != nil {
		// Someone who comes back through another ad was led by that one.
		if p.clickID != "" || p.ad != "" {
			if _, err = tx.Exec(ctx, `UPDATE web_analytics_visits SET click_kind=$2,click_id=$3,ad=$4,clicked_at=$5 WHERE id=$1`, id, p.clickKind, p.clickID, p.ad, v.at); err != nil {
				return err
			}
		}
		if goals, err = m.adGoals(ctx, tx, s, id, v.Kind, p.path, name, v.at); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	for _, g := range goals {
		if err = m.AdGoal(ctx, g); err != nil {
			slog.WarnContext(ctx, "Web Analytics: a goal did not reach Advertising", "site", s.ID)
		}
	}
	return nil
}

// AdGoal is a goal reached in a visit that an ad began.
type AdGoal struct {
	Site, Visit, Goal string
	// ClickKind is the name of the network's click ID, such as gclid.
	ClickKind, ClickID, Ad string
	ClickedAt, At          time.Time
}

func (m *Module) adGoals(ctx context.Context, tx pgx.Tx, s Site, visit, kind, path, name string, at time.Time) ([]AdGoal, error) {
	reached := []string{}
	for _, g := range s.Goals {
		value, want := path, KindView
		if g.Kind == "event" {
			value, want = name, KindEvent
		}
		if kind != want {
			continue
		}
		start, wild := strings.CutSuffix(g.Match, "*")
		if value == g.Match || wild && strings.HasPrefix(value, start) {
			reached = append(reached, g.Name)
		}
	}
	if len(reached) == 0 {
		return nil, nil
	}
	x := AdGoal{Site: s.ID, Visit: visit, At: at}
	var clicked *time.Time
	if err := tx.QueryRow(ctx, `SELECT click_kind,click_id,ad,clicked_at FROM web_analytics_visits WHERE id=$1`, visit).Scan(&x.ClickKind, &x.ClickID, &x.Ad, &clicked); err != nil || clicked == nil {
		return nil, err
	}
	x.ClickedAt = *clicked
	out := []AdGoal{}
	for _, g := range reached {
		x.Goal = g
		out = append(out, x)
	}
	return out, nil
}

func onView(kind, path string) string {
	if kind == KindView {
		return path
	}
	return ""
}
