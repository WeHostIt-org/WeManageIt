package tenancy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestSlugProblem(t *testing.T) {
	for s, ok := range map[string]bool{
		"acme": true, "acme-ltd": true, "a1b": true, "abc": true, strings.Repeat("a", 40): true,
		"ab": false, strings.Repeat("a", 41): false, "1acme": false, "-acme": false, "acme-": false,
		"ac--me": false, "xn--acme": false, "acme_ltd": false, "acme.ltd": false, "Acme": false, "ácme": false,
		"acme ltd": false, "admin": false, "api": false, "www": false, "static": false, "platform": false,
		"healthz": false, "worker-api": false, "tenants": false, "": false,
	} {
		if got := SlugProblem(s) == ""; got != ok {
			t.Errorf("%q: allowed %v, want %v (%s)", s, got, ok, SlugProblem(s))
		}
	}
	if NormalizeSlug("  ACME ") != "acme" {
		t.Fatal("NormalizeSlug")
	}
}

// TestSlugsReserveRoutes: no tenant can take a name the instance serves at
// its top level, so /t/<slug> and tenant links can never collide with or
// impersonate Core's own pages.
func TestSlugsReserveRoutes(t *testing.T) {
	top := map[string]bool{}
	// The web app's own top-level pages (web/src/main.tsx).
	for _, s := range []string{"approve", "form", "chat", "apps", "files", "desktop", "assets"} {
		top[s] = true
	}
	if main, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "main.tsx")); err == nil {
		for _, m := range regexp.MustCompile(`startsWith\("/([A-Za-z0-9_-]+)/`).FindAllStringSubmatch(string(main), -1) {
			top[strings.ToLower(m[1])] = true
		}
	}
	// Every module registers its own routes, public ones included (agent
	// enrolment, hooks, ingest), so the server and every module are read.
	files, err := filepath.Glob(filepath.Join("..", "server", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("server sources: %v", err)
	}
	if err := filepath.WalkDir(filepath.Join("..", "modules"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") {
			files = append(files, path)
		}
		return err
	}); err != nil {
		t.Fatalf("module sources: %v", err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			// Routes registered through a constant (davPrefix, socketPath):
			// a string constant named …Path or …Prefix that starts with "/".
			if spec, ok := n.(*ast.ValueSpec); ok {
				for i, name := range spec.Names {
					if i >= len(spec.Values) || !(strings.HasSuffix(name.Name, "Path") || strings.HasSuffix(name.Name, "Prefix")) {
						continue
					}
					if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if v, _ := strconv.Unquote(lit.Value); strings.HasPrefix(v, "/") {
							if first := strings.Split(strings.TrimPrefix(v, "/"), "/")[0]; first != "" {
								top[strings.ToLower(first)] = true
							}
						}
					}
				}
				return true
			}
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			fn, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (fn.Sel.Name != "HandleFunc" && fn.Sel.Name != "Handle") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			pattern, _ := strconv.Unquote(lit.Value)
			if _, path, found := strings.Cut(pattern, " "); found {
				pattern = path
			}
			first := strings.Split(strings.TrimPrefix(pattern, "/"), "/")[0]
			if first != "" && !strings.HasPrefix(first, "{") {
				top[strings.ToLower(first)] = true
			}
			return true
		})
	}
	if !top["api"] || len(top) < 10 {
		t.Fatalf("found too few top-level routes: %v", top)
	}
	for s := range top {
		// Names shorter than a slug cannot collide.
		if len(s) >= SlugMin && slugLike(s) && SlugProblem(s) == "" {
			t.Errorf("top-level route /%s is not a reserved slug", s)
		}
	}
}

func TestMatchRoute(t *testing.T) {
	for _, c := range []struct {
		pattern, method, path string
		want                  bool
	}{
		{"GET /api/tenant", "GET", "/api/tenant", true},
		{"GET /api/tenant", "POST", "/api/tenant", false},
		{"GET /api/tenant", "GET", "/api/tenant/", false},
		{"GET /api/tenant", "GET", "/api/tenants", false},
		{"PUT /api/tenant/members/{user}", "PUT", "/api/tenant/members/abc", true},
		{"PUT /api/tenant/members/{user}", "PUT", "/api/tenant/members/", false},
		{"PUT /api/tenant/members/{user}", "PUT", "/api/tenant/members/a%2F..%2F..%2Ftenants", true},
		{"PUT /api/tenant/members/{user}", "PUT", "/api/tenant/members/a/b", false},
		{"GET /api/tenant/members", "GET", "/api/tenant/%6Dembers", false},
	} {
		if got := matchRoute(c.pattern, c.method, c.path); got != c.want {
			t.Errorf("%s against %s %s: %v", c.pattern, c.method, c.path, got)
		}
	}
	// Every route served inside a tenant is a tenancy route; nothing of
	// another module is served there until phase TN3.
	for _, r := range append(TenantRoutes(), AnyContextRoutes()...) {
		_, path, _ := strings.Cut(r, " ")
		if !strings.HasPrefix(path, "/api/tenant") && !strings.HasPrefix(path, "/api/tenancy/") && path != "/api/me" && path != "/api/client-errors" {
			t.Errorf("%s is served inside tenants", r)
		}
	}
}

func TestPolicyAllows(t *testing.T) {
	open := Policy{}
	if !open.allows("203.0.113.9") || !open.allows("") {
		t.Fatal("an empty list allows every address")
	}
	p := Policy{IPAllow: []string{"203.0.113.0/24", "2001:db8::/32"}}
	for addr, want := range map[string]bool{
		"203.0.113.9": true, "::ffff:203.0.113.9": true, "203.0.114.1": false, "2001:db8::1": true,
		"2001:db9::1": false, "": false, "not-an-address": false,
	} {
		if p.allows(addr) != want {
			t.Errorf("%q: %v", addr, !want)
		}
	}
}

func TestStandingPick(t *testing.T) {
	st := standing{staff: false, options: []Access{{Tenant: 2, Slug: "acme", Role: "owner"}, {Tenant: 3, Slug: "globex", Role: "viewer", Support: &SupportGrant{ID: "x"}}}}
	for want, ok := range map[string]bool{"acme": true, "ACME": true, "2": true, "globex": true, "platform": false, "1": false, "4": false, "nosuch": false, "": false, "02": true} {
		if _, got := st.pick(want); got != ok {
			t.Errorf("pick %q: %v", want, got)
		}
	}
	// Support access is never someone's home.
	if a, ok := st.home(); !ok || a.Slug != "acme" {
		t.Fatalf("home %+v %v", a, ok)
	}
	st.options = append(st.options, Access{Tenant: 4, Slug: "initech", Role: "viewer"})
	if _, ok := st.home(); ok {
		t.Fatal("two tenants must choose")
	}
	staff := standing{staff: true}
	if a, ok := staff.home(); !ok || a.Tenant != 1 {
		t.Fatal("staff are home in the platform")
	}
	if _, ok := staff.pick("platform"); !ok {
		t.Fatal("staff pick the platform")
	}
}

func TestInvitationTokens(t *testing.T) {
	a, b := newToken(), newToken()
	if a == b || !tokenShaped(a) || !tokenShaped(b) || len(a) != tokenLength {
		t.Fatalf("tokens %q %q", a, b)
	}
	if tokenShaped("wmiti_short") || tokenShaped(strings.Repeat("x", tokenLength)) {
		t.Fatal("token shape")
	}
	if digest(a) == a || len(digest(a)) != 64 {
		t.Fatal("digest")
	}
}
