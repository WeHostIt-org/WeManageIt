package webanalytics

import (
	"crypto/hmac"
	"crypto/sha256"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file turns what a browser or an access log says into what is kept.
// The address and the user agent go in and never come out: only a hash with
// the day's salt, a country and the families of device, browser and system.

// visitorHash tells one visitor of a site from another for a day. The salt
// is random, belongs to one site and one day, and is deleted after it, so
// the hash can be neither reversed, recomputed nor followed to another day
// or site.
func visitorHash(salt []byte, site, address, agent string) []byte {
	mac := hmac.New(sha256.New, salt)
	for _, s := range []string{site, address, agent} {
		mac.Write([]byte(s))
		mac.Write([]byte{0})
	}
	return mac.Sum(nil)[:12]
}

// clip keeps at most n characters of printable text.
func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

// personal matches what must not be kept from an address: an email, also
// percent-encoded, and long random or numeric tokens such as reset links.
var (
	emailText = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+(@|%40)[a-z0-9.\-]+\.[a-z]{2,}`)
	tokenText = regexp.MustCompile(`^[A-Za-z0-9_\-.=]{32,}$`)
)

func scrubSegment(s string) string {
	if emailText.MatchString(s) {
		return emailText.ReplaceAllString(s, ":email")
	}
	// A readable slug has separators and few digits; a token does not.
	if tokenText.MatchString(s) {
		digits, breaks := 0, 0
		for _, r := range s {
			switch {
			case r >= '0' && r <= '9':
				digits++
			case r == '-' || r == '_' || r == '.':
				breaks++
			}
		}
		if breaks < 2 || digits*4 > len(s) {
			return ":token"
		}
	}
	return s
}

// page is a page's address as it is kept.
type page struct {
	host, path                        string
	utmSource, utmMedium, utmCampaign string
	// clickKind and clickID are what the ad's network put on the link, and
	// ad is the ad's ID there.
	clickKind, clickID, ad string
}

// clickKinds are the click IDs of Meta, Google and TikTok.
var clickKinds = []string{"fbclid", "gclid", "gbraid", "wbraid", "ttclid"}

var clickText = regexp.MustCompile(`^[A-Za-z0-9_.\-]{10,500}$`)
var adText = regexp.MustCompile(`^[0-9]{5,30}$`)

// parsePage reads a page's address: the path, without its fragment, and of
// its query only the parameters the site allows. Campaign parameters are
// kept apart.
func parsePage(raw string, keep []string) (page, bool) {
	if len(raw) > 4000 {
		return page{}, false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return page{}, false
	}
	segments := strings.Split(u.EscapedPath(), "/")
	for i, s := range segments {
		segments[i] = scrubSegment(s)
	}
	p := page{host: hostname(u.Hostname()), path: strings.Join(segments, "/")}
	if p.path == "" {
		p.path = "/"
	}
	q := u.Query()
	kept := url.Values{}
	for _, k := range keep {
		if v := q.Get(k); v != "" {
			kept.Set(k, scrubSegment(clip(v, 100)))
		}
	}
	if len(kept) > 0 {
		p.path += "?" + kept.Encode()
	}
	p.path = clip(p.path, 500)
	tag := func(k string) string { return emailText.ReplaceAllString(clip(q.Get(k), 100), ":email") }
	p.utmSource, p.utmMedium, p.utmCampaign = tag("utm_source"), tag("utm_medium"), tag("utm_campaign")
	for _, k := range clickKinds {
		if v := q.Get(k); clickText.MatchString(v) {
			p.clickKind, p.clickID = k, v
			break
		}
	}
	if v := q.Get("ad_id"); adText.MatchString(v) {
		p.ad = v
	}
	return p, true
}

// hostname is a host in lower case without a final dot.
func hostname(h string) string { return strings.TrimSuffix(strings.ToLower(h), ".") }

// covers says whether one of a site's domains is host, or above it.
func covers(domains []string, host string) bool {
	host = hostname(host)
	return host != "" && slices.ContainsFunc(domains, func(d string) bool { return host == d || strings.HasSuffix(host, "."+d) })
}

// referrerHost is where a visit came from: the host only, since the rest of
// a referrer may say who came. A site's own pages are no referrer.
func referrerHost(raw string, domains []string) string {
	if raw == "" || len(raw) > 4000 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "android-app") {
		return ""
	}
	h := strings.TrimPrefix(hostname(u.Hostname()), "www.")
	if _, err := netip.ParseAddr(h); err == nil || h == "" || covers(domains, h) {
		return ""
	}
	return clip(h, 200)
}

// sources names well-known referrers by a label of their host.
var sources = map[string]string{
	"google": "Google", "bing": "Bing", "duckduckgo": "DuckDuckGo", "yahoo": "Yahoo", "ecosia": "Ecosia", "baidu": "Baidu", "yandex": "Yandex", "startpage": "Startpage", "qwant": "Qwant",
	"facebook": "Facebook", "instagram": "Instagram", "linkedin": "LinkedIn", "lnkd": "LinkedIn", "reddit": "Reddit", "twitter": "X", "youtube": "YouTube", "pinterest": "Pinterest",
	"github": "GitHub", "gitlab": "GitLab", "stackoverflow": "Stack Overflow", "wikipedia": "Wikipedia", "mastodon": "Mastodon", "bsky": "Bluesky",
}

// source is what a visit is attributed to: its campaign's source, a
// well-known referrer's name, its referrer, or nothing (direct).
func source(p page, referrer string) string {
	if p.utmSource != "" {
		return p.utmSource
	}
	switch referrer {
	case "t.co", "x.com":
		return "X"
	case "news.ycombinator.com":
		return "Hacker News"
	}
	labels := strings.Split(referrer, ".")
	// The registered name is the label before the suffix (google.co.uk).
	for i := len(labels) - 2; i >= 0 && i >= len(labels)-3; i-- {
		if name, ok := sources[labels[i]]; ok {
			return name
		}
	}
	return referrer
}

// bots are parts of user agents of crawlers, previews, monitors and
// libraries. bot, crawl and spider cover most by convention.
var bots = []string{
	"bot", "crawl", "spider", "slurp", "headless", "phantomjs", "puppeteer", "playwright", "selenium", "lighthouse", "pagespeed", "gtmetrix", "pingdom", "uptime", "monitor", "statuscake",
	"facebookexternalhit", "embedly", "quora link preview", "whatsapp", "telegram", "skypeuripreview", "slack-imgproxy", "vkshare", "w3c_validator", "validator", "preview", "scan", "nikto", "sqlmap", "nmap", "zgrab", "masscan",
	"curl", "wget", "python", "java/", "go-http-client", "okhttp", "libwww", "httpclient", "axios", "node-fetch", "undici", "ruby", "perl", "php", "scrapy", "aiohttp", "postman", "insomnia", "feed", "rss", "archive", "wemanageit",
}

// isBot says whether a user agent is not a person's browser.
func isBot(agent string) bool {
	a := strings.ToLower(agent)
	return len(a) < 20 || !strings.Contains(a, "mozilla/") || slices.ContainsFunc(bots, func(b string) bool { return strings.Contains(a, b) })
}

// family reads a user agent down to its families; versions are dropped.
func family(agent string) (device, browser, system string) {
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(agent, p) })
	}
	switch {
	case has("iPhone", "iPod"):
		device, system = "Phone", "iOS"
	case has("iPad"):
		device, system = "Tablet", "iOS"
	case has("Android"):
		device, system = "Tablet", "Android"
		if has("Mobile") {
			device = "Phone"
		}
	case has("Windows"):
		device, system = "Desktop", "Windows"
	case has("Macintosh", "Mac OS X"):
		device, system = "Desktop", "macOS"
	case has("CrOS"):
		device, system = "Desktop", "ChromeOS"
	case has("Linux", "X11"):
		device, system = "Desktop", "Linux"
	default:
		device, system = "Other", "Other"
	}
	// Browsers name the ones they are built on too, so the order matters.
	switch {
	case has("Edg/", "EdgA/", "EdgiOS/"):
		browser = "Edge"
	case has("OPR/", "Opera"):
		browser = "Opera"
	case has("SamsungBrowser/"):
		browser = "Samsung Internet"
	case has("Vivaldi/"):
		browser = "Vivaldi"
	case has("Firefox/", "FxiOS/"):
		browser = "Firefox"
	case has("Chrome/", "CriOS/", "Chromium/"):
		browser = "Chrome"
	case has("Safari/"):
		browser = "Safari"
	default:
		browser = "Other"
	}
	return
}

// Kinds of events.
const (
	KindView     = "view"
	KindEvent    = "event"
	KindOutbound = "outbound"
	KindDownload = "download"
	// kindLeave ends a visit; it is not kept as an event.
	kindLeave = "leave"
)

// eventName is what an event is counted under: a custom event's name, or
// the address of an outbound link or file without its query.
func eventName(kind, name string) (string, bool) {
	if kind == KindEvent {
		name = emailText.ReplaceAllString(clip(name, 80), ":email")
		return name, name != ""
	}
	p, ok := parsePage(name, nil)
	return clip(p.host+p.path, 300), ok
}
