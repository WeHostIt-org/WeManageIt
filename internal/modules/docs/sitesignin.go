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
	"sync"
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
	// maxTickets bounds the tickets kept as used.
	maxTickets = 10000
)

// usedTickets are the tickets already turned into cookies on this Core,
// until they expire.
var usedTickets = struct {
	sync.Mutex
	m map[string]int64
}{m: map[string]int64{}}

func useTicket(nonce string, exp int64) bool {
	usedTickets.Lock()
	defer usedTickets.Unlock()
	now := time.Now().Unix()
	if len(usedTickets.m) >= maxTickets {
		for k, e := range usedTickets.m {
			if e < now {
				delete(usedTickets.m, k)
			}
		}
		if len(usedTickets.m) >= maxTickets {
			return false
		}
	}
	if _, seen := usedTickets.m[nonce]; seen {
		return false
	}
	usedTickets.m[nonce] = exp
	return true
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

// signinPage is what a reader without the cookie sees.
func (m *Module) signinPage(ctx context.Context, s siteRow, base, path string) string {
	// On Core's own address the API is on this origin; on the site's own
	// host name readers go to Core's public address.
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
	q := url.Values{"next": {siteNext(path)}}
	if base == "/" {
		q.Set("host", "1")
	}
	link := core + "/api/docs/sites/" + s.Slug + "/sign-in?" + q.Encode()
	return "<h1>Sign In Required</h1><p>This site is for people signed in to WeManageIt. Sign in there in this browser, then choose Continue.</p>" +
		`<p><a href="` + html.EscapeString(link) + `">Continue</a></p>`
}

// ticket turns a ticket from Core into the site's reader cookie.
func (m *Module) ticket(w http.ResponseWriter, r *http.Request, s siteRow, base string) {
	q := r.URL.Query()
	exp, nonce, next, sig := q.Get("exp"), q.Get("n"), siteNext(q.Get("next")), q.Get("sig")
	n, err := strconv.ParseInt(exp, 10, 64)
	ok := err == nil && time.Now().Unix() <= n && len(nonce) == 32 &&
		subtle.ConstantTimeCompare([]byte(sig), []byte(ticketSign(s, exp, nonce, next))) == 1 && useTicket(nonce, n)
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

// siteSignIn is Core's side of the sign-in gate: a signed-in person of the
// site's tenant who may read its space is sent back to the site with a
// ticket. Sites of other tenants, other gates and sites that are off are
// not found.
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
	if _, err := m.loadWorld(ctx, m.viewer(r), s.space, false); err != nil {
		platform.Error(w, 404, "Site not found")
		return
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
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, to, http.StatusSeeOther)
}
