package docs

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

func TestEvaluate(t *testing.T) {
	alice := Viewer{UserID: "a", Groups: map[string]bool{"ops": true}}
	bob := Viewer{UserID: "b", Groups: map[string]bool{}}
	admin := Viewer{UserID: "z", Admin: true}
	rule := func(page, kind, id, access string) Rule {
		return Rule{PageID: page, PrincipalKind: kind, PrincipalID: id, Access: access}
	}
	cases := []struct {
		name       string
		v          Viewer
		owner, vis string
		rules      []Rule
		chain      []string
		want       Level
	}{
		{"nobody signed in", Viewer{}, "", "internal", nil, nil, None},
		{"restricted by default", bob, "o", "restricted", nil, []string{"p"}, None},
		{"internal space is readable", bob, "o", "internal", nil, []string{"p"}, View},
		{"public space is readable", bob, "o", "public", nil, nil, View},
		{"owner administers", bob, "b", "restricted", []Rule{rule("", "user", "b", "deny")}, []string{"p"}, Admin},
		{"instance admin administers", admin, "o", "restricted", []Rule{rule("", "everyone", "", "deny")}, nil, Admin},
		{"group grant on space", alice, "o", "restricted", []Rule{rule("", "group", "ops", "edit")}, []string{"p"}, Edit},
		{"grant inherited down the tree", bob, "o", "restricted", []Rule{rule("p", "user", "b", "edit")}, []string{"p", "c"}, Edit},
		{"grant not upward", bob, "o", "restricted", []Rule{rule("c", "user", "b", "edit")}, []string{"p"}, None},
		{"sibling grant does not apply", bob, "o", "restricted", []Rule{rule("x", "user", "b", "admin")}, []string{"p", "c"}, None},
		{"page deny beats space allow", alice, "o", "internal", []Rule{rule("", "group", "ops", "edit"), rule("p", "user", "a", "deny")}, []string{"p", "c"}, None},
		{"deny for everyone hides subtree", bob, "o", "internal", []Rule{rule("p", "everyone", "", "deny")}, []string{"p", "c"}, None},
		{"space admin is not reached by page deny", alice, "o", "restricted", []Rule{rule("", "user", "a", "admin"), rule("p", "group", "ops", "deny")}, []string{"p"}, Admin},
		{"space deny beats space admin", alice, "o", "restricted", []Rule{rule("", "user", "a", "admin"), rule("", "group", "ops", "deny")}, []string{"p"}, None},
		{"highest allow wins", alice, "o", "restricted", []Rule{rule("", "everyone", "", "view"), rule("p", "group", "ops", "admin")}, []string{"p"}, Admin},
		{"page admin is not space admin", alice, "o", "restricted", []Rule{rule("p", "group", "ops", "admin")}, nil, None},
		{"unknown group does not match", bob, "o", "restricted", []Rule{rule("", "group", "ops", "edit")}, nil, None},
	}
	for _, c := range cases {
		if got := Evaluate(c.v, c.owner, c.vis, c.rules, c.chain); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestHelpers(t *testing.T) {
	for in, want := range map[string]string{"Café Runbook: Step 1!": "cafe-runbook-step-1", "   ": "page", "--A--B--": "a-b", "Straße": "strasse"} {
		if got := Slugify(in, 80); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Slugify(strings.Repeat("ab-", 40), 80); len(got) > 80 || strings.HasSuffix(got, "-") {
		t.Errorf("long slug %q", got)
	}
	for in, want := range map[string]string{"../../etc/passwd": "passwd", "a\"b<c>.png": "abc.png", "C:\\x\\y.png": "y.png", "": "image", "..": "image", "a\x00b\n.png": "ab.png"} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, want %q", in, got, want)
		}
	}
	if s := snippet(strings.Repeat("word ", 100)+"needle"+strings.Repeat(" word", 100), "NEEDLE"); !strings.Contains(s, "needle") || !strings.HasPrefix(s, "…") {
		t.Errorf("snippet %q", s)
	}
	if got := prefixQuery(`back up! 50%_off\ ')' & | :*`); got != "back:* & up:* & 50:* & off:*" {
		t.Errorf("prefixQuery %q", got)
	}
	a := []Rule{{PrincipalKind: "user", PrincipalID: "1", Access: "view"}, {PrincipalKind: "everyone", Access: "deny"}}
	b := []Rule{a[1], a[0]}
	if fingerprint(a) != fingerprint(b) || fingerprint(a) == fingerprint(a[:1]) {
		t.Error("fingerprint")
	}
}

// harness serves the module with a person and a tenant taken from test
// headers, as auth and the tenancy gate would set them.
type harness struct {
	t   *testing.T
	ctx context.Context
	m   *Module
	h   http.Handler
}

func newHarness(t *testing.T) *harness {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "docs_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	for _, sql := range []string{
		// Core's base tables (users, audit) exist; the auth module adds these.
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`,
		`CREATE TABLE IF NOT EXISTS iam_groups(id uuid PRIMARY KEY,name text NOT NULL,tenant_id bigint NOT NULL DEFAULT 1)`,
		`CREATE TABLE IF NOT EXISTS iam_group_members(group_id uuid NOT NULL,user_id uuid NOT NULL,tenant_id bigint NOT NULL DEFAULT 1)`,
		`CREATE TABLE IF NOT EXISTS tenant_members(tenant_id bigint NOT NULL,user_id uuid NOT NULL,role text NOT NULL DEFAULT 'viewer',removed_at timestamptz)`,
		`CREATE TABLE IF NOT EXISTS tenant_groups(id uuid PRIMARY KEY,tenant_id bigint NOT NULL,name text NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tenant_group_members(group_id uuid NOT NULL,user_id uuid NOT NULL)`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// A second start changes nothing.
	if _, err := New(ctx, db); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := platform.WithUser(r.Context(), platform.User{ID: r.Header.Get("X-Test-User"), Username: r.Header.Get("X-Test-Name"), Role: r.Header.Get("X-Test-Role")})
		if tn := r.Header.Get("X-Test-Tenant"); tn == "2" {
			c = tenant.With(c, 2)
			// The gate gives a member's tenant role and lowers the instance
			// role to operator at most.
			if u := platform.ContextUser(c); u.Role == "admin" {
				u.Role = "operator"
				c = tenant.WithRole(platform.WithUser(c, u), "admin")
			} else {
				c = tenant.WithRole(c, u.Role)
			}
		} else {
			c = tenant.With(c, tenant.Platform)
		}
		mux.ServeHTTP(w, r.WithContext(c))
	})
	return &harness{t: t, ctx: ctx, m: m, h: h}
}

type person struct {
	id, name, role, tenant string
}

func (h *harness) person(name, role, tn string) person {
	p := person{id: platform.ID(), name: name, role: role, tenant: tn}
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO users(id,username,role,password_hash) VALUES($1,$2,$3,'')`, p.id, name, role); err != nil {
		h.t.Fatal(err)
	}
	return p
}

func (h *harness) call(p person, method, path string, body any, want int) []byte {
	h.t.Helper()
	var reader io.Reader
	if b, ok := body.([]byte); ok {
		reader = bytes.NewReader(b)
	} else if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("X-Test-User", p.id)
	req.Header.Set("X-Test-Name", p.name)
	req.Header.Set("X-Test-Role", p.role)
	req.Header.Set("X-Test-Tenant", p.tenant)
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	if rec.Code != want {
		h.t.Fatalf("%s %s as %s: %d %s", method, path, p.name, rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func newRequest(p person, method, path string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Test-User", p.id)
	req.Header.Set("X-Test-Name", p.name)
	req.Header.Set("X-Test-Role", p.role)
	req.Header.Set("X-Test-Tenant", p.tenant)
	return req
}

func serve(h *harness, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return v
}

// TestTenantIsolation: spaces, pages and their paths, search, images and
// trash of one tenant are invisible to another, whatever the IDs.
func TestTenantIsolation(t *testing.T) {
	h := newHarness(t)
	one := h.person("platform-admin", "admin", "1")
	two := h.person("tenant-admin", "admin", "2")
	s1 := decode[Space](t, h.call(one, "POST", "/api/docs/spaces", map[string]any{"name": "Handbook", "visibility": "internal"}, 201))
	p1 := decode[Page](t, h.call(one, "POST", "/api/docs/pages", map[string]any{"spaceId": s1.ID, "title": "Secret Plan", "body": "alpha bravo"}, 201))
	// The same key is free in the other tenant.
	s2 := decode[Space](t, h.call(two, "POST", "/api/docs/spaces", map[string]any{"name": "Handbook", "visibility": "internal"}, 201))
	if s2.Key != s1.Key || s2.ID == s1.ID {
		t.Fatalf("keys per tenant: %+v %+v", s1, s2)
	}
	if got := decode[[]Space](t, h.call(two, "GET", "/api/docs/spaces", nil, 200)); len(got) != 1 || got[0].ID != s2.ID {
		t.Fatalf("tenant 2 lists %+v", got)
	}
	h.call(two, "GET", "/api/docs/spaces/"+s1.ID, nil, 404)
	h.call(two, "GET", "/api/docs/spaces/"+s1.ID+"/tree", nil, 404)
	h.call(two, "GET", "/api/docs/pages/"+p1.ID, nil, 404)
	h.call(two, "GET", "/api/docs/pages/"+p1.ID+"/versions", nil, 404)
	h.call(two, "PUT", "/api/docs/pages/"+p1.ID, map[string]any{"title": "x", "body": "x", "baseRevision": 1}, 404)
	h.call(two, "DELETE", "/api/docs/pages/"+p1.ID, map[string]any{}, 404)
	h.call(two, "POST", "/api/docs/pages", map[string]any{"spaceId": s1.ID, "title": "Intruder"}, 404)
	h.call(two, "GET", "/api/docs/spaces/"+s2.Key+"/resolve?path=secret-plan", nil, 404)
	if got := decode[[]SearchResult](t, h.call(two, "GET", "/api/docs/search?q=bravo", nil, 200)); len(got) != 0 {
		t.Fatalf("tenant 2 found %+v", got)
	}
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	a := decode[Attachment](t, h.call(one, "POST", "/api/docs/pages/"+p1.ID+"/attachments?name=dot.png", png, 201))
	h.call(two, "GET", a.URL, nil, 404)
	h.call(one, "GET", a.URL, nil, 200)
	h.call(one, "DELETE", "/api/docs/pages/"+p1.ID, map[string]any{}, 200)
	if got := decode[Trash](t, h.call(two, "GET", "/api/docs/trash", nil, 200)); len(got.Pages) != 0 {
		t.Fatalf("tenant 2 trash %+v", got)
	}
	// Every row the first tenant wrote is the platform's.
	var foreign int
	for _, table := range Tables {
		var n int
		if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM `+table+` WHERE tenant_id NOT IN (1,2)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		foreign += n
	}
	var inTwo int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_pages WHERE tenant_id=2`).Scan(&inTwo)
	if foreign != 0 || inTwo != 0 {
		t.Fatalf("rows outside their tenant: %d, pages in tenant 2: %d", foreign, inTwo)
	}
}
