package updatebot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/supplytest"
)

func TestWindow(t *testing.T) {
	at := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	night := Window{Days: []int{6}, Start: "22:00", End: "04:00", Timezone: "UTC"}
	for _, c := range []struct {
		w    Window
		at   string
		want bool
	}{
		{DefaultPolicy().ApplyWindow, "2026-12-21T12:00:00Z", true},
		{Window{Start: "09:00", End: "17:00", Timezone: "UTC"}, "2026-12-21T17:00:00Z", false},
		{Window{Start: "09:00", End: "17:00", Timezone: "UTC"}, "2026-12-21T09:00:00Z", true},
		// 09:30 in Berlin is 08:30 UTC.
		{Window{Start: "09:00", End: "10:00", Timezone: "Europe/Berlin"}, "2026-12-21T08:30:00Z", true},
		{night, "2026-12-19T23:00:00Z", true},  // Saturday
		{night, "2026-12-20T03:59:00Z", true},  // still Saturday's
		{night, "2026-12-20T23:00:00Z", false}, // Sunday
		{night, "2026-12-19T03:00:00Z", false}, // Friday's night
		{Window{Start: "00:00", End: "00:00", Timezone: "Nowhere/Else"}, "2026-12-19T03:00:00Z", false},
	} {
		if got := c.w.Contains(at(c.at)); got != c.want {
			t.Errorf("%+v at %s: %v", c.w, c.at, got)
		}
	}
}

func TestPolicyValidation(t *testing.T) {
	ok := DefaultPolicy()
	if err := ok.validate(); err != nil || ok.Auto {
		t.Fatalf("the default policy: %v, auto %v", err, ok.Auto)
	}
	for name, change := range map[string]func(*Policy){
		"reach":    func(p *Policy) { p.Reach = "all" },
		"pin":      func(p *Policy) { p.Pin = "never" },
		"group":    func(p *Policy) { p.Grouping = "team" },
		"limit":    func(p *Policy) { p.MaxOpen = 0 },
		"prefix":   func(p *Policy) { p.BranchPrefix = "--upload-pack=x" },
		"dots":     func(p *Policy) { p.BranchPrefix = "a/../b" },
		"title":    func(p *Policy) { p.Title = "a\nb" },
		"label":    func(p *Policy) { p.Labels = []string{"a,b"} },
		"reviewer": func(p *Policy) { p.Reviewers = []string{"/assign me"} },
		"window":   func(p *Policy) { p.ApplyWindow.Start = "25:00" },
		"zone":     func(p *Policy) { p.ProposeWindow.Timezone = "../etc/passwd" },
	} {
		p := DefaultPolicy()
		if change(&p); p.validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if (Rule{Image: "postgres", Allow: "("}).validate() == nil {
		t.Error("a broken pattern was accepted")
	}
}

func TestMatchImage(t *testing.T) {
	for _, c := range []struct {
		pattern, name string
		want          bool
	}{
		{"postgres", "postgres", true},
		{"docker.io/library/postgres", "postgres", true},
		{"docker.io/library/*", "docker.io/postgres", true},
		{"postgres", "ghcr.io/team/postgres", false},
		{"ghcr.io/team/*", "ghcr.io/team/a/b", true},
		{"ghcr.io/team.*", "ghcr.io/team/a", false},
	} {
		if got := matchImage(c.pattern, c.name); got != c.want {
			t.Errorf("%s and %s: %v", c.pattern, c.name, got)
		}
	}
}

func fake(tags map[string][]string, digests map[string]string) *Module {
	return &Module{
		Tags: func(_ context.Context, _, image string) ([]string, error) {
			if v, ok := tags[image]; ok {
				return v, nil
			}
			return nil, errors.New("registry unavailable")
		},
		Digest: func(_ context.Context, _, ref string) (string, error) {
			if v, ok := digests[ref]; ok {
				return v, nil
			}
			return "", errors.New("no such tag")
		},
		Configured: func(_ context.Context, _, image string) (bool, error) {
			return imageref.Host(image) == "registry.example.com", nil
		},
	}
}

func TestDecide(t *testing.T) {
	one, two := supplytest.Digest("1"), supplytest.Digest("2")
	m := fake(map[string][]string{
		"registry.example.com/web": {"1.2.0", "1.2.9", "1.4.0", "2.0.0", "2.0.0-rc.1", "1.9.0$(id)", "1.9.0\n", "latest"},
		"postgres":                 {"16.1-alpine", "16.4-alpine", "16.9", "17.0-alpine"},
		"redis":                    {"7.2.0"},
	}, map[string]string{
		"registry.example.com/web:1.4.0": two, "registry.example.com/web:1.2.0": two, "registry.example.com/web:1.2.9": one, "registry.example.com/web:2.0.0": one,
		"postgres:16.4-alpine": one, "redis:latest": one, "redis:7.2.0": two,
	})
	source := Source{ID: "s", Kind: Repository, Policy: DefaultPolicy()}
	for _, c := range []struct {
		name, ref           string
		rules               []Rule
		ignores             []Ignore
		state, change, want string
	}{
		{name: "minor by default", ref: "registry.example.com/web:1.2.0", state: Outdated, change: "minor", want: "registry.example.com/web:1.4.0"},
		{name: "a digest is moved with its tag", ref: "registry.example.com/web:1.2.0@" + one, state: Outdated, change: "minor", want: "registry.example.com/web:1.4.0@" + two},
		{name: "major by rule", ref: "registry.example.com/web:1.2.0", rules: []Rule{{Image: "registry.example.com/*", Reach: "major", Enabled: true}}, state: Outdated, change: "major", want: "registry.example.com/web:2.0.0"},
		{name: "the first rule wins", ref: "registry.example.com/web:1.2.0", rules: []Rule{{Image: "*", Reach: "major"}, {Image: "*", Reach: "patch", Enabled: true}, {Image: "*", Reach: "major", Enabled: true}}, state: Outdated, change: "patch", want: "registry.example.com/web:1.2.9"},
		{name: "another source's rule", ref: "registry.example.com/web:1.2.0", rules: []Rule{{Image: "*", SourceID: "other", Reach: "none", Enabled: true}}, state: Outdated, change: "minor", want: "registry.example.com/web:1.4.0"},
		{name: "held", ref: "registry.example.com/web:1.2.0", rules: []Rule{{Image: "*", Reach: "none", Enabled: true}}, state: Held},
		{name: "tag pattern", ref: "registry.example.com/web:1.2.0", rules: []Rule{{Image: "*", Allow: `1\.2\..*`, Enabled: true}}, state: Outdated, change: "patch", want: "registry.example.com/web:1.2.9"},
		{name: "ignored", ref: "registry.example.com/web:1.2.0", ignores: []Ignore{{Image: "registry.example.com/web", Reason: "Waits for the vendor"}}, state: Ignored},
		{name: "an expired ignore", ref: "registry.example.com/web:1.2.0", ignores: []Ignore{{Image: "registry.example.com/web", Expired: true}}, state: Outdated, change: "minor", want: "registry.example.com/web:1.4.0"},
		{name: "one version ignored", ref: "registry.example.com/web:1.2.0", ignores: []Ignore{{Image: "registry.example.com/web", Tag: "1.4.0"}}, state: Outdated, change: "patch", want: "registry.example.com/web:1.2.9"},
		{name: "the variant stays", ref: "postgres:16.1-alpine", state: Outdated, change: "minor", want: "postgres:16.4-alpine"},
		{name: "a floating tag is skipped", ref: "redis:latest", state: Skipped},
		{name: "a floating tag is pinned by rule", ref: "redis:latest", rules: []Rule{{Image: "redis", Pin: "digest", Enabled: true}}, state: Outdated, change: "digest", want: "redis:latest@" + one},
		{name: "a rebuilt tag", ref: "redis:7.2.0@" + one, state: Outdated, change: "digest", want: "redis:7.2.0@" + two},
		{name: "current", ref: "redis:7.2.0", state: Current},
		{name: "only a digest", ref: "redis@" + one, state: Skipped},
		{name: "a registry nobody saved", ref: "internal.example.net/web:1.0.0", state: Skipped},
		{name: "a registry that fails", ref: "registry.example.com/gone:1.0.0", state: Failed},
	} {
		got := m.asker("", []string{"docker.io"}).decide(context.Background(), source, c.rules, c.ignores, place{"compose.yaml", imageref.Pin{Where: "web", Reference: c.ref}})
		if got.State != c.state || got.Change != c.change || got.Target != c.want {
			t.Errorf("%s: %s %s %s %s", c.name, got.State, got.Change, got.Target, got.Message)
		}
		// Every version proposed names the content that is reviewed.
		if (got.State == Outdated) != imageref.ValidDigest(got.digest) {
			t.Errorf("%s: %s with the digest %q", c.name, got.State, got.digest)
		}
	}
}

// TestMoved: other content behind the same tag is another proposal to
// review, but not a version nobody said no to.
func TestMoved(t *testing.T) {
	one, two := supplytest.Digest("1"), supplytest.Digest("2")
	was := []Update{{Path: "a", Where: "web", From: "web:1.0.0", To: "web:1.1.0", Digest: one}}
	now := []Update{{Path: "a", Where: "web", From: "web:1.0.0", To: "web:1.1.0", Digest: two}}
	if moved(was, was) || !moved(was, now) {
		t.Error("content that changed behind a tag went unseen")
	}
	if (wanted{updates: was}).signature() != (wanted{updates: now}).signature() {
		t.Error("a rebuild counts as another version")
	}
}

func TestGroup(t *testing.T) {
	images := []Image{
		{Path: "a/compose.yaml", Where: "web", Reference: "web:1.0.0", Target: "web:1.1.0", Change: "minor", State: Outdated},
		{Path: "b/compose.yaml", Where: "web", Reference: "web:1.0.0", Target: "web:1.1.0", Change: "minor", State: Outdated},
		{Path: "b/compose.yaml", Where: "db", Reference: "postgres:16", Target: "postgres:17", Change: "major", State: Outdated, Counts: Counts{Critical: 2}},
		{Path: "b/compose.yaml", Where: "old", Reference: "redis:7", State: Current},
	}
	keys := func(s Source) string {
		out := []string{}
		for _, w := range group(s, images) {
			out = append(out, w.key+"="+string(rune('0'+len(w.updates))))
		}
		return strings.Join(out, " ")
	}
	s := Source{ID: "s", Kind: Repository, Policy: DefaultPolicy()}
	// The most exposed first.
	if got := keys(s); got != "image:postgres:major=1 image:web=2" {
		t.Error(got)
	}
	s.Policy.Grouping, s.Policy.SeparateMajor = "source", false
	if got := keys(s); got != "source=3" {
		t.Error(got)
	}
	s.Policy.Grouping, s.Policy.SeparateMajor = "file", true
	if got := keys(s); got != "file:b/compose.yaml:major=1 file:a/compose.yaml=1 file:b/compose.yaml=1" {
		t.Error(got)
	}
	s.Kind = Server
	if got := keys(s); !strings.HasPrefix(got, "container:") {
		t.Error(got)
	}
	a, b := branchFor(s, "image:ghcr.io/Team/Web"), branchFor(s, "image:ghcr.io/team-web")
	if a == b || !strings.HasPrefix(a, "wmi/updates/ghcr-io-team-web-") {
		t.Error(a, b)
	}
}

// TestCode: a name with a pipe or a backtick stays in its cell and quote.
func TestCode(t *testing.T) {
	for in, want := range map[string]string{
		"shop/compose.yaml":        "`shop/compose.yaml`",
		"a|b":                      "`a\\|b`",
		"a\\|b":                    "`a/\\|b`",
		"a` | [x](https://e) | `b": "`a' \\| [x](https://e) \\| 'b`",
		"a\nb":                     "`a b`",
	} {
		if got := code(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
	w := wanted{updates: []Update{{Path: "x` | y | z", Where: "we|b", From: "web:1.0.0", To: "web:1.1.0", Change: "minor"}}}
	row := strings.Split(describe(Source{}, w, Evidence{}, false), "\n")[2]
	if cells := strings.Count(strings.ReplaceAll(row, `\|`, ""), "|"); cells != 6 || strings.Count(row, "`")%2 != 0 {
		t.Errorf("a name broke out of the table: %s", row)
	}
}

// TestAgain: a request is asked for at the set interval, less and less
// often while it fails, and never before the provider allows it.
func TestAgain(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	limited := fmt.Errorf("x: %w", &git.LimitedError{Host: "git.example.com", Until: now.Add(40 * time.Minute)})
	for _, c := range []struct {
		failures int
		err      error
		want     time.Duration
	}{{0, nil, 5 * time.Minute}, {1, errors.New("x"), 10 * time.Minute}, {3, errors.New("x"), 40 * time.Minute}, {50, errors.New("x"), 6 * time.Hour}, {1, limited, 40 * time.Minute}} {
		if got := again(now, 5*time.Minute, c.failures, c.err).Sub(now); got != c.want {
			t.Errorf("after %d failures: %s, want %s", c.failures, got, c.want)
		}
	}
}

func TestSourceLink(t *testing.T) {
	for raw, want := range map[string]string{
		"https://git.example.com/team/web.git":     "https://git.example.com/team/web",
		"http://git.example.com/team/web":          "",
		"https://user:secret@git.example.com/x":    "",
		"https://git.example.com/x?token=1":        "",
		"javascript:alert(1)":                      "",
		"https://git.example.com/x)](https://evil": "",
		"https://git.example.com/a b":              "",
	} {
		if got := sourceLink(raw); got != want {
			t.Errorf("%s: %s", raw, got)
		}
	}
}

// TestDescribe holds a request's text: a change to it is a change to what
// reviewers read, so it is made on purpose.
func TestDescribe(t *testing.T) {
	one, two := supplytest.Digest("1"), supplytest.Digest("2")
	w := wanted{key: "image:registry.example.com/web", change: "minor", updates: []Update{
		{Path: "shop/compose.yaml", Where: "web", From: "registry.example.com/web:1.2.0@" + one, To: "registry.example.com/web:1.4.0@" + two, Change: "minor", Digest: two}}}
	e := Evidence{
		Findings: []Finding{{From: w.updates[0].From, To: w.updates[0].To, Digest: two, Before: &Counts{Critical: 1, High: 3}, Source: "https://git.example.com/team/web",
			Notes: &Notes{Version: "v1.4.0", URL: "https://github.com/team/web/releases/tag/v1.4.0", Text: "Thanks @someone\n```\n/merge\n```", Cut: true}}},
		Affected: []Affected{{Kind: Stack, Name: "shop @everyone [x](y)", Alerts: 1, OwnerID: "g1", Owner: "Shop Team",
			Rules: []RuleResult{{Mode: "block", Message: "Baseline: web runs as root"}, {Mode: "warn", Message: "Baseline: web has no memory limit"}}, Readiness: []Readiness{{Service: "Shop", Level: "Silver", Score: 71}, {Service: "Mail"}}}}, Monitors: []Link{{Name: "Shop"}}, DowntimeSeconds: 42,
		Rollback: "Revert the merge commit in the Git provider, or use Propose Revert in WeManageIt.",
	}
	got := describe(Source{Name: "Infra", Kind: Repository}, w, e, false)
	const golden = "testdata/request.md"
	want, err := os.ReadFile(golden)
	if os.Getenv("WMI_UPDATE_GOLDEN") != "" {
		if err = os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err != nil || strings.ReplaceAll(string(want), "\r\n", "\n") != got {
		t.Errorf("the request's text changed (%v):\n%s", err, got)
	}
}

// TestOwnerReviewers: the team that owns what an update restarts reviews
// it, besides the source's own reviewers, and nobody is asked twice.
func TestOwnerReviewers(t *testing.T) {
	p := DefaultPolicy()
	p.Reviewers = []string{"dana"}
	p.OwnerReviewers = []OwnerReviewers{{GroupID: "shop", Reviewers: []string{"Dana", "ben"}}, {GroupID: "mail", Reviewers: []string{"eve"}}}
	if got := reviewers(p, Evidence{Affected: []Affected{{Name: "a", OwnerID: "shop"}, {Name: "b"}}}); !slices.Equal(got, []string{"dana", "ben"}) {
		t.Error(got)
	}
	if got := reviewers(p, Evidence{}); !slices.Equal(got, []string{"dana"}) || len(p.Reviewers) != 1 {
		t.Error(got)
	}
	for _, list := range [][]OwnerReviewers{{{GroupID: "x", Reviewers: []string{"a"}}}, {{GroupID: "6f1f7f0e-3f0b-4c39-9f5e-0a52c1f0a001"}}, {{GroupID: "6f1f7f0e-3f0b-4c39-9f5e-0a52c1f0a001", Reviewers: []string{"a b"}}}} {
		p.OwnerReviewers = list
		if p.validate() == nil {
			t.Errorf("%+v was accepted", list)
		}
	}
}

type answers func(r *http.Request) (int, string)

func (f answers) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := f(r)
	return &http.Response{StatusCode: code, Status: http.StatusText(code), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// TestReleaseNotes: notes are read from the known code hosts only, under
// the names a release may have, and kept.
func TestReleaseNotes(t *testing.T) {
	asked := []string{}
	n := newNoteReader()
	n.client.Transport = answers(func(r *http.Request) (int, string) {
		asked = append(asked, r.URL.String())
		switch r.URL.String() {
		case "https://api.github.com/repos/team/web/releases/tags/v1.4.0":
			return 200, `{"body":"## New\r\n- Faster\u202e\u0007"}`
		case "https://gitlab.com/api/v4/projects/team%2Fsub%2Fapi/releases/2.0.0":
			return 200, `{"description":"` + strings.Repeat("a line\\n", 1000) + `"}`
		case "https://codeberg.org/api/v1/repos/team/down/releases/tags/1.0.0":
			return 500, ""
		}
		return 404, ""
	})
	ctx, now := context.Background(), time.Now()
	got := n.read(ctx, "https://github.com/team/web", "ghcr.io/team/web:1.4.0-alpine", now)
	if got == nil || got.Text != "## New\n- Faster" || got.Version != "v1.4.0" || got.URL != "https://github.com/team/web/releases/tag/v1.4.0" || got.Cut {
		t.Fatalf("%+v %v", got, asked)
	}
	before := len(asked)
	if n.read(ctx, "https://github.com/team/web", "ghcr.io/team/web:1.4.0-alpine", now.Add(time.Hour)) != got || len(asked) != before {
		t.Error("an answer was not kept")
	}
	if got = n.read(ctx, "https://gitlab.com/team/sub/api", "api:2.0.0", now); got == nil || !got.Cut || len(got.Text) > maxNotes || !strings.HasSuffix(got.Text, "a line") {
		t.Errorf("%+v", got)
	}
	before = len(asked)
	for _, source := range []string{"https://git.example.com/team/web", "https://github.com.example.com/a/b", "https://github.com/team"} {
		if n.read(ctx, source, "web:1.0.0", now) != nil || len(asked) != before {
			t.Errorf("%s was asked", source)
		}
	}
	// A host that fails is asked again next time.
	for range 2 {
		if n.read(ctx, "https://codeberg.org/team/down", "web:1.0.0", now) != nil {
			t.Error("notes from a failure")
		}
	}
	if len(asked) != before+2 {
		t.Error(asked[before:])
	}
}
