package quickaccess

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"wemanageit/internal/sections"
)

func TestValidHref(t *testing.T) {
	for _, ok := range []string{"#Servers", "#observe/explore?q=rate(x[5m])&from=now-1h", "#server/abc/overview", "#dashboard/ops", "/files/", "#Executions?state=failed"} {
		if err := ValidHref(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "https://evil.example", "http://x/#Servers", "//evil.example/x", "///x", "javascript:alert(1)", "JAVASCRIPT:alert(1)",
		"vbscript:x", "data:text/html,x", "mailto:a@b", "Servers", "/\\evil", "#a b", "#a\tb", "#a\nb", " #Servers", strings.Repeat("#", 2001),
	} {
		if err := ValidHref(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// No secrets: parameters named like them, or values shaped like them.
	for _, leak := range []string{"#observe/explore?token=x", "#x?api_key=1", "#x?apikey=1", "/x?password=1", "#x?a=1&session=2", "#x?q=wmi_0123456789abcdef", "#x?q=eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0"} {
		if err := ValidHref(leak); !errors.Is(err, ErrSecret) && !errors.Is(err, ErrHref) {
			t.Errorf("%q: %v", leak, err)
		}
	}
	if err := ValidHref("#x?token=1"); !errors.Is(err, ErrSecret) {
		t.Fatalf("token parameter: %v", err)
	}
}

func TestCleanLabel(t *testing.T) {
	if s, err := CleanLabel("  Core Latency "); err != nil || s != "Core Latency" {
		t.Fatalf("%q %v", s, err)
	}
	for _, bad := range []string{strings.Repeat("é", 81), "two\nlines", "glpat-abcdefghijklmnop", "wmi_abcdefghij", "-----BEGIN PRIVATE KEY-----"} {
		if _, err := CleanLabel(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCheck(t *testing.T) {
	for _, in := range []Input{
		{Kind: "page", PageKey: "nowhere/x"},
		{Kind: "page", PageKey: "observe"},
		{Kind: "page", PageKey: "Observe/Explore"},
		{Kind: "page", PageKey: "observe/explore", Href: "#observe/explore"},
		{Kind: "view", PageKey: "observe/explore"},
		{Kind: "view", PageKey: "observe/explore", Href: "https://x"},
		{Kind: "star", PageKey: "observe/explore"},
	} {
		if _, err := in.Check(); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
	if c, err := (Input{Kind: "view", PageKey: " observe/explore ", Href: "#observe/explore?q=up", Label: " Up "}).Check(); err != nil || c.PageKey != "observe/explore" || c.Label != "Up" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestLimit(t *testing.T) {
	for in, want := range map[int]int{0: 100, -1: 100, 9: 100, 10: 10, 250: 250, 1000: 1000, 1001: 100} {
		if got := Limit(in); got != want {
			t.Errorf("Limit(%d) = %d", in, got)
		}
	}
	if !strings.Contains(LimitError{100}.Error(), "at most 100 entries") {
		t.Fatal(LimitError{100}.Error())
	}
}

// TestSectionsRule is decision 2 of the plan: a star beats the person's own
// hiding, an administrator's Always Hidden beats the star.
func TestSectionsRule(t *testing.T) {
	own := sections.Effective{Prefs: sections.Prefs{Hidden: []string{"observe", "infrastructure/servers"}}, Locks: map[string]sections.Lock{}}
	for _, k := range []string{"observe/explore", "infrastructure/servers"} {
		if own.Visible(k) || HiddenByAdmin(own, k) {
			t.Errorf("own hiding: %s visible=%v hiddenByAdmin=%v", k, own.Visible(k), HiddenByAdmin(own, k))
		}
	}
	locked := sections.Effective{Locks: sections.Resolve([]sections.Policy{
		{Scope: "instance", Section: "observe", Mode: sections.Hidden},
		{Scope: "instance", Section: "status/monitors", Mode: sections.Hidden},
		{Scope: "instance", Section: "incidents", Mode: sections.Hidden},
		{Scope: "instance", Section: "incidents/on-call", Mode: sections.Shown},
	})}
	for k, want := range map[string]bool{"observe/explore": true, "status/monitors": true, "status/status-pages": false, "infrastructure/servers": false, "incidents/on-call": true} {
		if got := HiddenByAdmin(locked, k); got != want {
			t.Errorf("HiddenByAdmin(%s) = %v", k, got)
		}
	}
}

// TestEveryWebPageCanBeStarred reads the web's one list of pages
// (web/src/lib/workspaces.ts) and checks that each page's section key, the
// key its star stores, is one Core accepts: a new page needs nothing more
// to be starred, and Sections already lists it.
func TestEveryWebPageCanBeStarred(t *testing.T) {
	b, err := os.ReadFile("../../web/src/lib/workspaces.ts")
	if err != nil {
		t.Skip("web source not present:", err)
	}
	src := string(b)
	block := func(start, end string) string {
		i := strings.Index(src, start)
		j := strings.Index(src[max(i, 0):], end)
		if i < 0 || j < 0 {
			t.Fatalf("%s not found", start)
		}
		return src[i : i+j]
	}
	entry := regexp.MustCompile(`(?m)^\s*"?([^":\n]+?)"?:\s*"([^"]+)"`)
	ids := map[string]string{}
	for _, m := range entry.FindAllStringSubmatch(block("export const areaIds", "};"), -1) {
		ids[m[1]] = m[2]
	}
	slug := regexp.MustCompile(`[^a-z0-9]+`)
	n := 0
	for _, m := range entry.FindAllStringSubmatch(block("export const pageAreas", "} satisfies"), -1) {
		id, ok := ids[m[2]]
		if !ok {
			t.Errorf("page %s is in an unknown area %s", m[1], m[2])
			continue
		}
		key := id + "/" + strings.Trim(slug.ReplaceAllString(strings.ToLower(m[1]), "-"), "-")
		if !ValidPageKey(key) {
			t.Errorf("page %s: key %s refused", m[1], key)
		}
		n++
	}
	if n < 100 {
		t.Fatalf("read only %d pages", n)
	}
}
