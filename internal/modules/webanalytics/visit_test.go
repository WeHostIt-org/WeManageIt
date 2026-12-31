package webanalytics

import (
	"bytes"
	"testing"
)

const (
	chrome  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	edge    = chrome + " Edg/140.0.0.0"
	safari  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
	firefox = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
)

func TestPageKeepsNoPersonalData(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Example.com/a?email=x@example.com&token=1#top":                         "/a",
		"https://example.com/users/ann%40example.com/edit":                              "/users/:email/edit",
		"https://example.com/users/ann@example.com":                                     "/users/:email",
		"https://example.com/reset/9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15": "/reset/:token",
		"https://example.com/blog/how-we-moved-our-website-to-a-new-server":             "/blog/how-we-moved-our-website-to-a-new-server",
		"https://example.com": "/",
		"https://example.com/search?q=shoes&page=2&session=abc":             "/search?page=2",
		"https://example.com/search?page=bob%40example.com&utm_source=News": "/search?page=%3Aemail",
	} {
		p, ok := parsePage(raw, []string{"page"})
		if !ok || p.path != want || p.host != "example.com" {
			t.Errorf("%s: %+v, want %s", raw, p, want)
		}
	}
	for _, raw := range []string{"", "/a", "javascript:alert(1)", "file:///etc/passwd", "https://"} {
		if _, ok := parsePage(raw, nil); ok {
			t.Errorf("%q taken", raw)
		}
	}
	p, _ := parsePage("https://example.com/?utm_source=News&utm_medium=email&utm_campaign=a@example.com", nil)
	if p.utmSource != "News" || p.utmMedium != "email" || p.utmCampaign != ":email" || p.path != "/" {
		t.Errorf("campaign: %+v", p)
	}
}

func TestVisitorHash(t *testing.T) {
	a := visitorHash([]byte("monday"), "s1", "192.0.2.1", chrome)
	if !bytes.Equal(a, visitorHash([]byte("monday"), "s1", "192.0.2.1", chrome)) {
		t.Fatal("not stable within a day")
	}
	for name, b := range map[string][]byte{
		"another day":     visitorHash([]byte("tuesday"), "s1", "192.0.2.1", chrome),
		"another site":    visitorHash([]byte("monday"), "s2", "192.0.2.1", chrome),
		"another address": visitorHash([]byte("monday"), "s1", "192.0.2.2", chrome),
		"another browser": visitorHash([]byte("monday"), "s1", "192.0.2.1", firefox),
	} {
		if bytes.Equal(a, b) {
			t.Errorf("%s has the same hash", name)
		}
	}
}

func TestBotsAndFamilies(t *testing.T) {
	for _, a := range []string{"", "curl/8.5.0", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "Mozilla/5.0 (X11; Linux x86_64) HeadlessChrome/140.0 Safari/537.36",
		"python-requests/2.32", "Mozilla/5.0 (compatible; bingbot/2.0)", "Go-http-client/2.0", "facebookexternalhit/1.1"} {
		if !isBot(a) {
			t.Errorf("%q is a bot", a)
		}
	}
	for a, want := range map[string][3]string{
		chrome:  {"Desktop", "Chrome", "Windows"},
		edge:    {"Desktop", "Edge", "Windows"},
		safari:  {"Phone", "Safari", "iOS"},
		firefox: {"Desktop", "Firefox", "Linux"},
		"Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36": {"Phone", "Chrome", "Android"},
	} {
		d, b, s := family(a)
		if isBot(a) || [3]string{d, b, s} != want {
			t.Errorf("%s: %s %s %s", a, d, b, s)
		}
	}
}

func TestReferrers(t *testing.T) {
	own := []string{"example.com"}
	for raw, want := range map[string][2]string{
		"https://www.google.co.uk/search?q=secret": {"google.co.uk", "Google"},
		"https://t.co/abc":                         {"t.co", "X"},
		"https://blog.example.org/post?id=1":       {"blog.example.org", "blog.example.org"},
		"https://shop.example.com/cart":            {"", ""},
		"https://192.0.2.7/":                       {"", ""},
		"javascript:alert(1)":                      {"", ""},
		"":                                         {"", ""},
	} {
		h := referrerHost(raw, own)
		if h != want[0] || source(page{}, h) != want[1] {
			t.Errorf("%q: %q %q", raw, h, source(page{}, h))
		}
	}
	if source(page{utmSource: "newsletter"}, "google.com") != "newsletter" {
		t.Error("the campaign comes first")
	}
	if covers(own, "badexample.com") || covers(own, "") || !covers(own, "WWW.example.com.") {
		t.Error("domains")
	}
	if n, ok := eventName(KindOutbound, "https://example.org/a?user=1"); !ok || n != "example.org/a" {
		t.Error("outbound", n)
	}
	if _, ok := eventName(KindEvent, "  "); ok {
		t.Error("an empty event name was taken")
	}
}

func TestAdClicksOfALink(t *testing.T) {
	p, ok := parsePage("https://example.com/a?gclid=Cj0KCQabcdefgh&ad_id=9000001&x=1", nil)
	if !ok || p.path != "/a" || p.clickKind != "gclid" || p.clickID != "Cj0KCQabcdefgh" || p.ad != "9000001" {
		t.Fatalf("%+v", p)
	}
	if p, _ = parsePage("https://example.com/a?fbclid=bad%20one&ad_id=me", nil); p.clickID != "" || p.ad != "" {
		t.Fatalf("%+v", p)
	}
}
