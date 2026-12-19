package docs

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// The sign-in gate of a public site (gate "signin", WMI-2307): only people
// signed in to WeManageIt, with whatever sign-in it uses (single sign-on
// included), read the site. The site itself never reads a session: the
// reader is sent to Core's API, which checks their session as any API call
// does and sends them back with a ticket. The ticket is good once, for a
// minute, and only for that site; the site turns it into its own reader
// cookie, as the password gate does.

const (
	// signinHours is how long a reader let in by the sign-in gate stays
	// in before Core is asked again.
	signinHours = 12
	// ticketSeconds is how long a ticket may wait to be used.
	ticketSeconds = 60
	// signinPerMinute bounds the tickets one person asks for a minute, and
	// siteSigninsPerMinute the people signing in to one site a minute
	// (each person counts once a minute).
	signinPerMinute      = 10
	siteSigninsPerMinute = 300
	// signinPath is Core's page that asks for the ticket: a page on Core's
	// own origin, so the call it makes carries the session cookie (which
	// is SameSite=Strict) even when the reader came from the site's own
	// host name on another domain.
	signinPath = "/site-sign-in"
)

// useTicket marks a ticket's nonce used in the site's tenant, for every
// Core: the first use wins. Used nonces are kept in docs_limits for ten
// minutes, well past the ticket's own lifetime.
func (m *Module) useTicket(ctx context.Context, t int64, nonce string) bool {
	_, _ = m.DB.Exec(ctx, `DELETE FROM docs_limits WHERE tenant_id=$1 AND key LIKE 'ticket:%' AND window_start<now()-interval '10 minutes'`, t)
	tag, err := m.DB.Exec(ctx, `INSERT INTO docs_limits(tenant_id,key,window_start,hits) VALUES($1,$2,now(),1) ON CONFLICT (tenant_id,key) DO NOTHING`, t, "ticket:"+nonce)
	return err == nil && tag.RowsAffected() == 1
}
func ticketSign(s siteRow, exp, nonce, next string) string {
	mac := hmac.New(sha256.New, s.gateSecret)
	mac.Write([]byte("ticket|" + s.space + "|" + exp + "|" + nonce + "|" + next))
	return hex.EncodeToString(mac.Sum(nil))
}

// siteNext is a path inside the site to go back to, or "".
func siteNext(p string) string {
	p = strings.TrimPrefix(p, "/")
	if len(p) > 500 || strings.ContainsAny(p, "\\\x00\r\n?#") || strings.HasPrefix(p, "/") || strings.Contains(p, "..") || strings.HasPrefix(p, "_") {
		return ""
	}
	return p
}

// signinPage is what a reader without the cookie sees: a link to Core's
// sign-in page for the site, on Core's own address.
func (m *Module) signinPage(ctx context.Context, s siteRow, base, path string) string {
	// Sites under /pub/docs/ are on Core's origin; on the site's own host
	// name readers go to Core's public address.
	core := ""
	if base == "/" && m.CoreURL != nil {
		core = strings.TrimRight(m.CoreURL(ctx), "/")
		if u, err := url.Parse(core); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			core = ""
		}
	}
	if base == "/" && core == "" {
		return "<h1>Sign In Required</h1><p>This site is for people signed in to WeManageIt, but WeManageIt's own address is not set. Ask the site's administrators.</p>"
	}
	q := url.Values{"site": {s.Slug}, "next": {siteNext(path)}}
	if base == "/" {
		q.Set("host", "1")
	}
	link := core + signinPath + "?" + q.Encode()
	return "<h1>Sign In Required</h1><p>This site is for people signed in to WeManageIt. Continue to WeManageIt, sign in if asked, and you come back here.</p>" +
		`<p><a href="` + html.EscapeString(link) + `">Continue</a></p>`
}

// ticket turns a ticket from Core into the site's reader cookie.
func (m *Module) ticket(w http.ResponseWriter, r *http.Request, s siteRow, base string) {
	q := r.URL.Query()
	exp, nonce, next, sig := q.Get("exp"), q.Get("n"), siteNext(q.Get("next")), q.Get("sig")
	n, err := strconv.ParseInt(exp, 10, 64)
	ok := err == nil && time.Now().Unix() <= n && len(nonce) == 32 &&
		subtle.ConstantTimeCompare([]byte(sig), []byte(ticketSign(s, exp, nonce, next))) == 1 && m.useTicket(r.Context(), s.t, nonce)
	if !ok {
		writeSitePage(w, r, s, base, nil, "Sign In Required", "<h1>Sign In Required</h1><p>That link has expired or was used already.</p>"+
			`<p><a href="`+html.EscapeString(base)+`">Try Again</a></p>`, 401, "", false)
		return
	}
	cexp := strconv.FormatInt(time.Now().Add(signinHours*time.Hour).Unix(), 10)
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{Name: gateCookie, Value: cexp + "." + gateSign(s, cexp), Path: base, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: signinHours * 3600})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, base+escapePath(next), http.StatusSeeOther)
}

// SiteTicket is where Core's sign-in page sends the reader: the site's
// /_ticket address with a ticket.
type SiteTicket struct {
	URL string `json:"url"`
}

// siteSignIn is Core's side of the sign-in gate, asked by Core's sign-in
// page (signinPath) on Core's own origin: a signed-in person of the site's
// tenant who may read its space gets the address that lets them into the
// site. Sites of other tenants, other gates and sites that are off are not
// found.
func (m *Module) siteSignIn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	slug := r.PathValue("slug")
	if !siteSlugPattern.MatchString(slug) {
		platform.Error(w, 404, "Site not found")
		return
	}
	s, err := m.loadSite(ctx, false, slug)
	if err != nil || s.t != tenantOf(ctx) || !s.Enabled || s.spaceDeleted || s.visibility != "public" || s.Gate != "signin" {
		platform.Error(w, 404, "Site not found")
		return
	}
	v := m.viewer(r)
	if _, err := m.loadWorld(ctx, v, s.space, false); err != nil {
		platform.Error(w, 404, "Site not found")
		return
	}
	if ok, err := m.hit(ctx, m.DB, "signin:"+v.UserID, signinPerMinute, time.Minute); err != nil || !ok {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many sign-ins to sites this minute; try again shortly")
		return
	}
	// A person counts once a minute toward the site's limit, so a few
	// accounts cannot use up a site's sign-ins.
	first, err := m.hit(ctx, m.DB, "signin-site-person:"+s.space+":"+v.UserID, 1, time.Minute)
	if err != nil {
		platform.Error(w, 500, "Could not sign in to the site")
		return
	}
	if first {
		if ok, err := m.hit(ctx, m.DB, "signin-site:"+s.space, siteSigninsPerMinute, time.Minute); err != nil || !ok {
			w.Header().Set("Retry-After", "60")
			platform.Error(w, 429, "This site had too many sign-ins this minute; try again shortly")
			return
		}
	}
	next := siteNext(r.URL.Query().Get("next"))
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	nonce := hex.EncodeToString(b)
	exp := strconv.FormatInt(time.Now().Add(ticketSeconds*time.Second).Unix(), 10)
	q := url.Values{"exp": {exp}, "n": {nonce}, "next": {next}, "sig": {ticketSign(s, exp, nonce, next)}}
	to := sitePrefix + s.Slug + "/_ticket?" + q.Encode()
	if r.URL.Query().Get("host") == "1" && s.Hostname != "" && s.HostState == "verified" {
		to = "https://" + s.Hostname + "/_ticket?" + q.Encode()
	}
	platform.Audit(m.DB, r, "docs.site.signin", s.space, "success")
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, SiteTicket{URL: to})
}
