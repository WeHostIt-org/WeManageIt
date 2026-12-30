package docs

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yuin/goldmark/ast"
	gmtext "github.com/yuin/goldmark/text"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/net/idna"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Public sites (DW5): a space whose visibility is public can be published
// as a site that anyone may read without signing in. Only pages published
// one by one are served, each as the revision that was published (stable)
// while later edits stay drafts until published again. The site is served
// by its own handler (publicserve.go) with no session, no API and a strict
// policy, at /pub/docs/<slug>/ on Core's address and, once its DNS record
// proves it, on a host name of its own. Every request checks again that
// the space is still public and that the page is published and readable by
// everyone, so unpublishing, a new deny or a page in the trash take effect
// at once. Links to pages that are not published, to other spaces and to
// Core itself are shown as plain text, files are served only from
// published pages and only when the malware scanner found them clean, and
// live blocks and raw HTML are left out.

// PublicSite is a space's public site, as its administrators see it.
type PublicSite struct {
	Configured bool   `json:"configured"`
	Enabled    bool   `json:"enabled"`
	Slug       string `json:"slug"`
	Title      string `json:"title"`
	Accent     string `json:"accent"`
	Footer     string `json:"footer"`
	NoIndex    bool   `json:"noIndex"`
	// Hostname is the site's own name; HostState none, pending, verified or
	// failed. HostRecord and HostToken are the TXT record that proves it.
	Hostname   string     `json:"hostname"`
	HostState  string     `json:"hostState"`
	HostRecord string     `json:"hostRecord,omitempty"`
	HostToken  string     `json:"hostToken,omitempty"`
	HostError  string     `json:"hostError,omitempty"`
	CheckedAt  *time.Time `json:"checkedAt,omitempty"`
	// Gate is none, password or signin (people signed in to WeManageIt);
	// PasswordSet says a password is stored.
	Gate        string `json:"gate"`
	PasswordSet bool   `json:"passwordSet"`
	// Path is the site's address on Core; URL the one to share.
	Path      string `json:"path"`
	URL       string `json:"url"`
	Published int    `json:"published"`
	Version   int    `json:"version"`
	// Publishable says the space's visibility allows a site.
	Publishable bool `json:"publishable"`
}

// PublicSiteInput sets a space's public site.
type PublicSiteInput struct {
	Enabled  bool   `json:"enabled"`
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	Accent   string `json:"accent"`
	Footer   string `json:"footer"`
	NoIndex  bool   `json:"noIndex"`
	Hostname string `json:"hostname"`
	Gate     string `json:"gate"`
	// Password sets a new password for the gate ("" keeps the stored one).
	Password string `json:"password"`
	Version  int    `json:"version"`
}

// PublicPage is a page of the space as the site sees it.
type PublicPage struct {
	PageID string `json:"pageId"`
	Title  string `json:"title"`
	Path   string `json:"path"`
	// Revision is the page's current revision; PublishedRevision the one
	// the site serves (0 when not published). Draft says the page changed
	// since it was published.
	Revision          int        `json:"revision"`
	PublishedRevision int        `json:"publishedRevision"`
	Draft             bool       `json:"draft"`
	PublishedAt       *time.Time `json:"publishedAt,omitempty"`
	PublishedByName   string     `json:"publishedByName,omitempty"`
	// Blocked says why the page cannot be published ("" when it can).
	Blocked string `json:"blocked,omitempty"`
	// Issues is the link audit: what the site will leave out or show as
	// plain text.
	Issues []string `json:"issues"`
}

// PublishInput publishes a page's revision.
type PublishInput struct {
	Revision int `json:"revision"`
}

// accents are the site colours: dark enough for links on white (WCAG 2.2
// AA, 4.5:1 or more).
var accents = map[string]string{
	"teal": "#0b6e6e", "blue": "#1f5fbf", "violet": "#6b3fb8", "green": "#2d6a2d",
	"orange": "#a34a00", "slate": "#3d4a5c",
}

var siteSlugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{1,48}[a-z0-9])$`)

const (
	sitePrefix   = "/pub/docs/"
	siteTXT      = "_wemanageit-docs."
	wellKnownDoc = "/.well-known/wemanageit-docs/"
)

type siteRow struct {
	PublicSite
	space, id      string
	t              int64
	passwordHash   string
	gateSecret     []byte
	visibility     string
	spaceDeleted   bool
	homePageID     string
	spaceName, key string
	// cached says the provider that routes the host name keeps copies.
	cached bool
	brand  SiteBrand
}

// SiteBrand is a tenant's branding on its public sites.
type SiteBrand struct {
	// Open is false once the tenant is archived or the platform withholds
	// its Docs: its sites are not found then.
	Open bool
	// Accent is #rrggbb, readable on white, or "".
	Accent     string
	Logo, Icon bool
	// Version is the branding's, in the images' addresses.
	Version int
}

// brandAccent is the site colour that follows the tenant's branding.
const brandAccent = "brand"

// accent is the colour of the site's links and buttons.
func (s siteRow) accent() string {
	if s.Accent == brandAccent && s.brand.Accent != "" {
		return s.brand.Accent
	}
	if c := accents[s.Accent]; c != "" {
		return c
	}
	return accents["teal"]
}

// look names what the branding changes on a site's pages.
func (s siteRow) look() string {
	if s.t == int64(tenant.Platform) {
		return ""
	}
	return fmt.Sprintf("-b%d%s", s.brand.Version, strings.TrimPrefix(s.brand.Accent, "#"))
}

// image is the path of the tenant's logo or icon on a site ("" for none).
func (s siteRow) image(kind string) string {
	if kind == "logo" && !s.brand.Logo || kind == "icon" && !s.brand.Icon {
		return ""
	}
	return fmt.Sprintf("%s%s-%d", brandPrefix, kind, s.brand.Version)
}

// brandPrefix starts the path of a tenant's images on its sites.
const brandPrefix = "_brand/"

func (m *Module) siteRow(ctx context.Context, q querier, space string) (siteRow, error) {
	var s siteRow
	err := q.QueryRow(ctx, `SELECT enabled,slug,title,accent,footer,noindex,hostname,host_token,host_state,host_error,checked_at,gate,password_hash,gate_secret,version,
 (SELECT count(*) FROM docs_public_pages p WHERE p.tenant_id=s.tenant_id AND p.space_id=s.space_id)
 FROM docs_public_sites s WHERE tenant_id=$1 AND space_id=$2`, tenantOf(ctx), space).Scan(&s.Enabled, &s.Slug, &s.Title, &s.Accent, &s.Footer, &s.NoIndex,
		&s.Hostname, &s.HostToken, &s.HostState, &s.HostError, &s.CheckedAt, &s.Gate, &s.passwordHash, &s.gateSecret, &s.Version, &s.Published)
	s.space, s.t = space, tenantOf(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		s.Accent, s.Gate, s.HostState = "teal", "none", "none"
		if s.t != int64(tenant.Platform) {
			s.Accent = brandAccent
		}
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.Configured = true
	s.PasswordSet = s.passwordHash != ""
	return s, nil
}

// shown fills what administrators see from a site row.
func (s siteRow) shown(publishable bool) PublicSite {
	p := s.PublicSite
	p.Publishable = publishable
	if p.Slug != "" {
		p.Path = sitePrefix + p.Slug + "/"
		p.URL = p.Path
	}
	if p.Hostname != "" {
		p.HostRecord = siteTXT + p.Hostname
		if p.HostState == "verified" {
			p.URL = "https://" + p.Hostname + "/"
		}
	} else {
		p.HostToken = ""
	}
	return p
}

// siteSpace is the space of a site, for its administrators only.
func (m *Module) siteSpace(r *http.Request) (*world, error) {
	wd, err := m.loadWorld(r.Context(), m.viewer(r), r.PathValue("space"), false)
	if err != nil {
		return nil, err
	}
	if wd.spaceLevel() < Admin {
		if wd.spaceLevel() == None && !wd.reach {
			return nil, errNotFound
		}
		return nil, refuse(403, "Only the space's administrators may manage its public site")
	}
	return wd, nil
}

func (m *Module) getSite(w http.ResponseWriter, r *http.Request) {
	wd, err := m.siteSpace(r)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	s, err := m.siteRow(r.Context(), m.DB, wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	platform.JSON(w, 200, s.shown(wd.space.Visibility == "public"))
}

// normalizeSiteHost checks a host name and returns it in lower-case ASCII.
func normalizeSiteHost(raw string) (string, error) {
	h := strings.TrimSuffix(strings.TrimSpace(raw), ".")
	switch {
	case h == "":
		return "", nil
	case strings.Contains(h, "*"):
		return "", errors.New("Wildcard names are not supported")
	case net.ParseIP(strings.Trim(h, "[]")) != nil:
		return "", errors.New("Give a DNS name, not an IP address")
	case strings.ContainsAny(h, "/:@ \\?#[]"):
		return "", errors.New("Give the name only, without a scheme, port or path")
	}
	a, err := idna.Lookup.ToASCII(h)
	if err != nil {
		return "", fmt.Errorf("%q is not a valid DNS name", raw)
	}
	a = strings.ToLower(a)
	labels := strings.Split(a, ".")
	if len(a) > 253 || len(labels) < 2 {
		return "", errors.New("Give a full name with at least one dot, such as docs.example.com")
	}
	for _, l := range labels {
		if !dnsLabel.MatchString(l) {
			return "", fmt.Errorf("%q is not a valid DNS name", raw)
		}
	}
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", errors.New("Give a DNS name, not an IP address")
	}
	return a, nil
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func randomToken(prefix string, n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return prefix + fmt.Sprintf("%x", b)
}

func (m *Module) putSite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, err := m.siteSpace(r)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	var in PublicSiteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Slug = strings.TrimSpace(in.Slug)
	in.Title = strings.TrimSpace(in.Title)
	in.Footer = strings.TrimSpace(in.Footer)
	if in.Accent == "" {
		in.Accent = "teal"
		if tenantOf(ctx) != int64(tenant.Platform) {
			in.Accent = brandAccent
		}
	}
	if in.Gate == "" {
		in.Gate = "none"
	}
	host, herr := normalizeSiteHost(in.Hostname)
	switch {
	case herr != nil:
		platform.Error(w, 400, herr.Error())
		return
	case !siteSlugPattern.MatchString(in.Slug):
		platform.Error(w, 400, "The address is 3 to 50 lowercase letters, digits and hyphens")
		return
	case in.Title == "" || len(in.Title) > 120 || strings.ContainsAny(in.Title, "\x00\r\n"):
		platform.Error(w, 400, "Give the site a title of at most 120 characters")
		return
	case len(in.Footer) > 300 || strings.ContainsAny(in.Footer, "\x00"):
		platform.Error(w, 400, "The footer is at most 300 characters")
		return
	case accents[in.Accent] == "" && !(in.Accent == brandAccent && tenantOf(ctx) != int64(tenant.Platform)):
		platform.Error(w, 400, "accent is teal, blue, violet, green, orange or slate")
		return
	case in.Gate != "none" && in.Gate != "password" && in.Gate != "signin":
		platform.Error(w, 400, "gate is none, password or signin")
		return
	case in.Password != "" && (len(in.Password) < 10 || len(in.Password) > 72):
		platform.Error(w, 400, "The password is 10 to 72 characters")
		return
	case in.Enabled && wd.space.Visibility != "public":
		platform.Error(w, 409, "Only a public space can be published; change the space's visibility to Public first")
		return
	}
	if host != "" && m.CoreNames != nil && slices.Contains(m.CoreNames(), host) {
		platform.Error(w, 400, "That is one of Core's own names; give a separate name for the site")
		return
	}
	if host != "" && m.reservedHost(ctx, host) {
		platform.Error(w, 409, "A tenant's domain, a status page, the File Share page or website previews use that name")
		return
	}
	var hash string
	if in.Password != "" {
		b, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
		if err != nil {
			fail(w, err, "Public site")
			return
		}
		hash = string(b)
	}
	u := platform.CurrentUser(r)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		cur, err := m.siteRow(ctx, tx, wd.space.ID)
		if err != nil {
			return err
		}
		if cur.Version != in.Version {
			return refuse(409, "Someone changed this site meanwhile; reload and try again")
		}
		if in.Gate == "password" && hash == "" && cur.passwordHash == "" {
			return refuse(400, "Set a password for the gate")
		}
		// A new name, or one whose claim expired, gets a new token and a
		// week to be proved; until then it blocks nobody.
		token, state, claimed := cur.HostToken, cur.HostState, false
		if host != cur.Hostname || token == "" {
			token, state, claimed = randomToken("wmi-docs-", 16), "pending", true
		}
		if host == "" {
			token, state = "", "none"
		}
		// A new password signs every reader out of the gate.
		secret := cur.gateSecret
		if hash != "" || len(secret) == 0 || in.Gate != cur.Gate {
			secret = make([]byte, 32)
			_, _ = rand.Read(secret)
		}
		_, err = tx.Exec(ctx, `INSERT INTO docs_public_sites(space_id,tenant_id,enabled,slug,title,accent,footer,noindex,hostname,host_token,host_state,gate,password_hash,gate_secret,updated_by,host_claimed_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,CASE WHEN $16::boolean THEN now() END)
 ON CONFLICT(space_id) DO UPDATE SET enabled=EXCLUDED.enabled,slug=EXCLUDED.slug,title=EXCLUDED.title,accent=EXCLUDED.accent,footer=EXCLUDED.footer,noindex=EXCLUDED.noindex,
 hostname=EXCLUDED.hostname,host_token=EXCLUDED.host_token,host_state=EXCLUDED.host_state,
 host_claimed_at=CASE WHEN $16::boolean THEN now() ELSE docs_public_sites.host_claimed_at END,
 host_error=CASE WHEN EXCLUDED.hostname=docs_public_sites.hostname THEN docs_public_sites.host_error ELSE '' END,
 gate=EXCLUDED.gate,password_hash=CASE WHEN EXCLUDED.password_hash='' THEN docs_public_sites.password_hash ELSE EXCLUDED.password_hash END,
 gate_secret=EXCLUDED.gate_secret,version=docs_public_sites.version+1,updated_by=EXCLUDED.updated_by,updated_at=now()`,
			wd.space.ID, tenantOf(ctx), in.Enabled, in.Slug, in.Title, in.Accent, in.Footer, in.NoIndex, host, token, state, in.Gate, hash, secret, u.Username, claimed)
		if uniqueViolation(err) {
			return refuse(409, "Another site uses that address or host name")
		}
		return err
	})
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	m.audit(r, "docs.site.update", wd.space.ID)
	m.wakeUp()
	m.sites.forget()
	s, err := m.siteRow(ctx, m.DB, wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	platform.JSON(w, 200, s.shown(true))
}

// SiteResolver looks up TXT records; tests replace it.
var SiteResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
} = net.DefaultResolver

// verifySite checks the TXT record that proves the site's host name. Core
// only reads DNS: it never fetches the name.
func (m *Module) verifySite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, err := m.siteSpace(r)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	s, err := m.siteRow(ctx, m.DB, wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	if s.Hostname == "" {
		platform.Error(w, 409, "Give the site a host name first")
		return
	}
	if s.HostState == "expired" || s.HostToken == "" {
		platform.Error(w, 409, "The claim on this name expired; save the host name again for a new token")
		return
	}
	state, msg, _ := m.checkHost(ctx, s.Hostname, s.HostToken)
	_, err = m.DB.Exec(ctx, `UPDATE docs_public_sites SET host_state=$3,host_error=$4,checked_at=now() WHERE tenant_id=$1 AND space_id=$2 AND hostname=$5`,
		tenantOf(ctx), wd.space.ID, state, msg, s.Hostname)
	if uniqueViolation(err) {
		// Another site proved the name first.
		state = "failed"
		_, err = m.DB.Exec(ctx, `UPDATE docs_public_sites SET host_state='failed',host_error=$3,checked_at=now() WHERE tenant_id=$1 AND space_id=$2`,
			tenantOf(ctx), wd.space.ID, "Another site has proved this name")
	}
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	platform.Audit(m.DB, r, "docs.site.verify", wd.space.ID, map[bool]string{true: "success", false: "failure"}[state == "verified"])
	m.sites.forget()
	s, err = m.siteRow(ctx, m.DB, wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	platform.JSON(w, 200, s.shown(wd.space.Visibility == "public"))
}

// checkHost reads the TXT record that proves a host name (Core only reads
// DNS: it never fetches the name) and checks no one else holds the name.
func (m *Module) checkHost(ctx context.Context, host, token string) (state, msg string, unsure bool) {
	if m.reservedHost(ctx, host) {
		return "failed", "A tenant's domain, a status page, the File Share page or website previews use that name", false
	}
	tctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	list, lerr := SiteResolver.LookupTXT(tctx, siteTXT+host)
	cancel()
	for _, v := range list {
		if strings.TrimSpace(v) == token {
			return "verified", "", false
		}
	}
	if lerr != nil {
		// A lookup that failed (rather than found no record) is unsure.
		var dnsErr *net.DNSError
		unsure = !errors.As(lerr, &dnsErr) || !dnsErr.IsNotFound
		return "failed", "No TXT record " + siteTXT + host + " was found", unsure
	}
	return "failed", "The TXT record " + siteTXT + host + " does not hold the token", false
}

// published is what a site serves of a page: slug and title as they were
// when it was published.
type published struct {
	page, path, slug, title, body string
	revision                      int
	at                            time.Time
	by                            string
}

func (m *Module) publishedPages(ctx context.Context, q querier, t int64, space string) (map[string]published, error) {
	rows, err := q.Query(ctx, `SELECT page_id::text,slug,title,body,revision,published_at,published_by_name FROM docs_public_pages WHERE tenant_id=$1 AND space_id=$2`, t, space)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]published{}
	for rows.Next() {
		var p published
		if err := rows.Scan(&p.page, &p.slug, &p.title, &p.body, &p.revision, &p.at, &p.by); err != nil {
			return nil, err
		}
		out[p.page] = p
	}
	return out, rows.Err()
}

// blocked says why a page may not be on the site ("" when it may).
func blocked(wd *world, id string) string {
	switch {
	case wd.space.Visibility != "public":
		return "The space is not public"
	case wd.nodes[id] == nil || wd.nodes[id].Deleted:
		return "The page is in the trash"
	case wd.restricted(id):
		return "Not everyone may read this page (a deny applies to it or a page above it)"
	}
	return ""
}

// sitePages lists the space's pages with what the site serves of them and
// the link audit of each.
func (m *Module) sitePages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, err := m.siteSpace(r)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	pub, err := m.publishedPages(ctx, m.DB, tenantOf(ctx), wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	live := map[string]string{}
	for id := range pub {
		if blocked(wd, id) == "" {
			live[wd.path(id)] = wd.path(id)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,title,body,revision FROM docs_pages WHERE tenant_id=$1 AND space_id=$2 AND deleted_at IS NULL ORDER BY title`, tenantOf(ctx), wd.space.ID)
	if err != nil {
		fail(w, err, "Public site")
		return
	}
	var out []PublicPage
	type body struct{ id, text string }
	var bodies []body
	for rows.Next() {
		var p PublicPage
		var b string
		if err := rows.Scan(&p.PageID, &p.Title, &b, &p.Revision); err != nil {
			rows.Close()
			fail(w, err, "Public site")
			return
		}
		out = append(out, p)
		bodies = append(bodies, body{p.PageID, b})
	}
	rows.Close()
	// The audit judges each page's files as if it were published as it is.
	withDrafts := map[string]published{}
	for k, v := range pub {
		withDrafts[k] = v
	}
	for i, p := range out {
		if _, ok := pub[p.PageID]; !ok {
			withDrafts[p.PageID] = published{page: p.PageID, body: bodies[i].text}
		}
	}
	files := m.publicFiles(ctx, tenantOf(ctx), wd.space.ID, withDrafts)
	var core []string
	if m.CoreNames != nil {
		core = m.CoreNames()
	}
	for i := range out {
		p := &out[i]
		p.Path = wd.path(p.PageID)
		p.Blocked = blocked(wd, p.PageID)
		text := bodies[i].text
		if s, ok := pub[p.PageID]; ok {
			p.PublishedRevision, p.PublishedAt, p.PublishedByName = s.revision, &s.at, s.by
			p.Draft = s.revision != p.Revision
			if p.Draft {
				text = s.body
			}
		}
		// The audit counts the page as published, so its own files and
		// links to itself are judged as they will be.
		withSelf := map[string]string{p.Path: p.Path}
		for k, v := range live {
			withSelf[k] = v
		}
		_, p.Issues = renderSite(text, siteLinks{from: p.Path, pages: withSelf, files: files, self: p.PageID, base: "/", core: core,
			reserved: func(h string) bool { return m.HostTaken != nil && m.HostTaken(ctx, h) }})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Path < out[b].Path })
	if out == nil {
		out = []PublicPage{}
	}
	platform.JSON(w, 200, out)
}

// publishPage publishes a page's current revision on the space's site.
func (m *Module) publishPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in PublishInput
	if !platform.Decode(w, r, &in) {
		return
	}
	wd, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if wd.spaceLevel() < Admin {
		platform.Error(w, 403, "Only the space's administrators may publish pages")
		return
	}
	if why := blocked(wd, p.ID); why != "" {
		platform.Error(w, 409, why)
		return
	}
	u := platform.CurrentUser(r)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var rev int
		var slug, title, body string
		if err := tx.QueryRow(ctx, `SELECT revision,slug,title,body FROM docs_pages WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL FOR SHARE`, tenantOf(ctx), p.ID).Scan(&rev, &slug, &title, &body); err != nil {
			return err
		}
		if in.Revision != rev {
			return refuse(409, "The page changed since you reviewed it; check it again before publishing")
		}
		var site bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM docs_public_sites WHERE tenant_id=$1 AND space_id=$2)`, tenantOf(ctx), wd.space.ID).Scan(&site); err != nil {
			return err
		}
		if !site {
			return refuse(409, "Set up the space's public site first")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_public_pages(page_id,tenant_id,space_id,revision,slug,title,body,published_by,published_by_name)
 VALUES($1,$2,$3,$4,$9,$5,$6,$7,$8)
 ON CONFLICT(page_id) DO UPDATE SET revision=EXCLUDED.revision,slug=EXCLUDED.slug,title=EXCLUDED.title,body=EXCLUDED.body,published_by=EXCLUDED.published_by,
 published_by_name=EXCLUDED.published_by_name,published_at=now()`, p.ID, tenantOf(ctx), wd.space.ID, rev, title, body, u.ID, u.Username, slug); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE docs_public_sites SET version=version+1 WHERE tenant_id=$1 AND space_id=$2`, tenantOf(ctx), wd.space.ID)
		return err
	})
	if err != nil {
		fail(w, err, "Page")
		return
	}
	m.audit(r, "docs.site.publish", p.ID)
	m.wakeUp()
	w.WriteHeader(204)
}

// unpublishPage takes a page off the site at once.
func (m *Module) unpublishPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if wd.spaceLevel() < Admin {
		platform.Error(w, 403, "Only the space's administrators may unpublish pages")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM docs_public_pages WHERE tenant_id=$1 AND page_id=$2`, tenantOf(ctx), p.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE docs_public_sites SET version=version+1 WHERE tenant_id=$1 AND space_id=$2`, tenantOf(ctx), wd.space.ID)
		return err
	})
	if err != nil {
		fail(w, err, "Page")
		return
	}
	m.audit(r, "docs.site.unpublish", p.ID)
	m.wakeUp()
	w.WriteHeader(204)
}

// siteLinks is what a page's links may lead to on the site.
type siteLinks struct {
	// from is the page's Docs path; pages maps the Docs path of each page
	// the site serves to its path on the site.
	from  string
	pages map[string]string
	// files maps attachment IDs the site serves to their names.
	files map[string]string
	self  string
	// base is the site's address ("/" on its own host, or /pub/docs/x/).
	base string
	// core are Core's own host names, whose links are never shown;
	// reserved says another name belongs to a tenant or another module.
	core     []string
	reserved func(string) bool
}

// renderSite turns a published page's Markdown into HTML for the site and
// says what it left out or showed as text. Raw HTML is never rendered.
func renderSite(src string, l siteLinks) (string, []string) {
	b := []byte(src)
	doc := markdown.Parser().Parse(gmtext.NewReader(b))
	issues := map[string]bool{}
	unlink := func(n ast.Node) {
		parent := n.Parent()
		if parent == nil {
			return
		}
		for c := n.FirstChild(); c != nil; {
			next := c.NextSibling()
			parent.InsertBefore(parent, n, c)
			c = next
		}
		parent.RemoveChild(parent, n)
	}
	var drop, plain []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.FencedCodeBlock:
			info := ""
			if v.Info != nil {
				info = string(v.Info.Segment.Value(b))
			}
			var body strings.Builder
			for i := 0; i < v.Lines().Len(); i++ {
				s := v.Lines().At(i)
				body.Write(s.Value(b))
			}
			if _, ok := liveBlockOf(info, body.String()); ok {
				issues["Live blocks are left out of public sites"] = true
				drop = append(drop, n)
			}
		case *ast.HTMLBlock, *ast.RawHTML:
			issues["HTML in the page is left out"] = true
			drop = append(drop, n)
		case *ast.Link:
			dest, ok, why := l.point(string(v.Destination))
			if ok {
				v.Destination = []byte(dest)
			} else {
				if why != "" {
					issues[why] = true
				}
				plain = append(plain, n)
			}
		case *ast.AutoLink:
			if _, ok, why := l.point(string(v.URL(b))); !ok {
				if why != "" {
					issues[why] = true
				}
				drop = append(drop, n)
			}
		case *ast.Image:
			dest, ok, why := l.point(string(v.Destination))
			if ok {
				v.Destination = []byte(dest)
			} else {
				if why != "" {
					issues[why] = true
				}
				drop = append(drop, n)
			}
		}
		return ast.WalkContinue, nil
	})
	for _, n := range plain {
		unlink(n)
	}
	for _, n := range drop {
		if p := n.Parent(); p != nil {
			p.RemoveChild(p, n)
		}
	}
	var out bytes.Buffer
	if err := markdown.Renderer().Render(&out, b, doc); err != nil {
		return "", []string{"The page could not be rendered"}
	}
	list := make([]string, 0, len(issues))
	for k := range issues {
		list = append(list, k)
	}
	sort.Strings(list)
	return out.String(), list
}

// point decides where a link of a published page leads on the site: ok
// false shows it as text (or leaves an image out), with the reason.
func (l siteLinks) point(dest string) (string, bool, string) {
	d := strings.TrimSpace(dest)
	low := strings.ToLower(d)
	switch {
	case d == "":
		return "", false, ""
	case strings.HasPrefix(d, "#docs/"):
		return "", false, "Links to other spaces are shown as plain text"
	case strings.HasPrefix(d, "#"):
		return d, true, ""
	case strings.HasPrefix(low, "mailto:"):
		return d, true, ""
	case strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://"):
		u, err := url.Parse(d)
		if err != nil || u.User != nil {
			return "", false, "Links with a user name or password are shown as plain text"
		}
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		if a, err := idna.Lookup.ToASCII(host); err == nil {
			host = a
		}
		for _, c := range l.core {
			if host == strings.TrimSuffix(strings.ToLower(c), ".") {
				return "", false, "Links to WeManageIt itself are shown as plain text"
			}
		}
		if host != "" && l.reserved != nil && l.reserved(host) {
			return "", false, "Links to WeManageIt itself are shown as plain text"
		}
		return d, true, ""
	case strings.HasPrefix(d, "/api/docs/attachments/"):
		id, _, _ := strings.Cut(strings.TrimPrefix(d, "/api/docs/attachments/"), "?")
		id, _, _ = strings.Cut(id, "/")
		if name, ok := l.files[id]; ok {
			return l.base + "_files/" + id + "/" + url.PathEscape(name), true, ""
		}
		return "", false, "Files that are not on a published page, or that the malware scanner has not found clean, are left out"
	case schemePrefix.MatchString(d) || strings.HasPrefix(d, "//") || strings.HasPrefix(d, "/api/"):
		return "", false, "Links into WeManageIt or other addresses are shown as plain text"
	}
	target, frag, _ := strings.Cut(d, "#")
	target, _, _ = strings.Cut(target, "?")
	resolved, ok := resolveRel(l.from, target)
	if !ok {
		return "", false, "Links that climb above the space are shown as plain text"
	}
	sitePath, ok := l.pages[resolved]
	if !ok {
		return "", false, "Links to pages that are not published are shown as plain text"
	}
	out := l.base + escapePath(sitePath)
	if frag != "" {
		out += "#" + url.PathEscape(frag)
	}
	return out, true, ""
}

// attachmentRef finds the files a page's text shows.
var attachmentRef = regexp.MustCompile(`/api/docs/attachments/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`)

// publicFiles are the files the site serves: those of published pages
// that their published text shows and the malware scanner found clean. A
// file added to a page after it was published waits for its next publish.
func (m *Module) publicFiles(ctx context.Context, t int64, space string, pub map[string]published) map[string]string {
	out := map[string]string{}
	if len(pub) == 0 {
		return out
	}
	ids := make([]string, 0, len(pub))
	refs := map[string]bool{}
	for id, p := range pub {
		ids = append(ids, id)
		for _, m := range attachmentRef.FindAllStringSubmatch(p.body, 500) {
			refs[strings.ToLower(m[1])] = true
		}
	}
	if len(refs) == 0 {
		return out
	}
	shown := make([]string, 0, len(refs))
	for id := range refs {
		shown = append(shown, id)
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM docs_attachments WHERE tenant_id=$1 AND page_id=ANY($2::uuid[]) AND id=ANY($3::uuid[]) AND scan='clean'`, t, ids, shown)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			out[id] = safeFileName(name)
		}
	}
	return out
}
