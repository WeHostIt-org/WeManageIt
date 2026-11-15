package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"wemanageit/internal/platform"
)

const testPassword = "authentication-test-password"

type authFixture struct {
	m       *Module
	handler http.Handler
	admin   *http.Cookie
	id      string
}

func fixture(t *testing.T) authFixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	name := borrowSchema(t, root)
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); returnSchema(ctx, root, name); root.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{3}, 32))
	m, err := New(ctx, db, vault, "setup-secret", false)
	if err != nil {
		t.Fatal(err)
	}
	public, private := http.NewServeMux(), http.NewServeMux()
	m.Register(public)
	m.RegisterUsers(private)
	m.RegisterSecurity(private, public)
	private.HandleFunc("GET /api/probe", func(w http.ResponseWriter, r *http.Request) { platform.JSON(w, 200, platform.CurrentUser(r)) })
	private.HandleFunc("POST /api/admin-probe", func(w http.ResponseWriter, r *http.Request) {
		if platform.RequireRole(w, r, "admin") {
			platform.JSON(w, 200, true)
		}
	})
	// Checks a recent sign-in once per item, as an import of several
	// accounts did.
	private.HandleFunc("POST /api/recent-probe", func(w http.ResponseWriter, r *http.Request) {
		for range 3 {
			if !m.Recent(w, r) {
				return
			}
		}
		platform.JSON(w, 200, true)
	})
	public.Handle("/api/", m.Protect(private))
	f := authFixture{m: m, handler: public}
	w := f.call(t, "POST", "/api/auth/setup", map[string]string{"username": "administrator", "password": testPassword, "setupToken": "setup-secret"}, nil, 200)
	f.admin = findCookie(t, w, "wmi_session")
	var user platform.User
	json.Unmarshal(w.Body.Bytes(), &user)
	f.id = user.ID
	return f
}

// schemas are emptied schemas that earlier fixtures migrated. Creating,
// migrating and dropping a schema took most of each test, so fixtures
// reuse them: migrations on an existing schema only add what is missing.
var schemas struct {
	sync.Mutex
	free []string
}

func borrowSchema(t *testing.T, root *pgxpool.Pool) string {
	t.Helper()
	schemas.Lock()
	defer schemas.Unlock()
	if n := len(schemas.free); n > 0 {
		name := schemas.free[n-1]
		schemas.free = schemas.free[:n-1]
		return name
	}
	name := "auth_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err := root.Exec(context.Background(), "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	return name
}

// returnSchema empties every table and sequence for the next fixture,
// which seeds it again through migrations, or drops the schema if it
// cannot. Foreign key triggers are off while the tables are emptied.
func returnSchema(ctx context.Context, root *pgxpool.Pool, name string) {
	var sql string
	err := root.QueryRow(ctx, `SELECT 'BEGIN; SET LOCAL session_replication_role=replica;'
		|| coalesce((SELECT string_agg(format('DELETE FROM %I.%I;', schemaname, tablename), '') FROM pg_tables WHERE schemaname=$1), '')
		|| coalesce((SELECT string_agg(format('SELECT setval(%L, 1, false);', quote_ident(schemaname) || '.' || quote_ident(sequencename)), '') FROM pg_sequences WHERE schemaname=$1), '')
		|| 'COMMIT;'`, name).Scan(&sql)
	if err == nil {
		_, err = root.Exec(ctx, sql)
	}
	if err != nil {
		root.Exec(ctx, "DROP SCHEMA "+name+" CASCADE")
		return
	}
	schemas.Lock()
	schemas.free = append(schemas.free, name)
	schemas.Unlock()
}

// dropSchemas drops the schemas left for reuse when the tests end.
func dropSchemas() {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" || len(schemas.free) == 0 {
		return
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		return
	}
	defer root.Close()
	for _, name := range schemas.free {
		root.Exec(ctx, "DROP SCHEMA "+name+" CASCADE")
	}
}
func (f authFixture) call(t *testing.T, method, path string, body any, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("X-WMI-Request", "1")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	return w
}
func findCookie(t *testing.T, w *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == name && c.MaxAge > 0 {
			return c
		}
	}
	t.Fatalf("No %s cookie", name)
	return nil
}
func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func (f authFixture) login(t *testing.T, name string, status int) *httptest.ResponseRecorder {
	return f.call(t, "POST", "/api/auth/login", map[string]string{"username": name, "password": testPassword}, nil, status)
}
func TestRegistrationApprovalDisableAndAPIKeys(t *testing.T) {
	f := fixture(t)
	in := map[string]string{"username": "new-user", "password": testPassword}
	f.call(t, "POST", "/api/auth/register", in, nil, 403)
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org", Registration: true, Approval: true}, f.admin, 200)
	f.call(t, "POST", "/api/auth/register", in, nil, 201)
	f.login(t, "new-user", 401)
	accounts := decode[[]AuthUser](t, f.call(t, "GET", "/api/authentication/users", nil, f.admin, 200))
	id := ""
	for _, u := range accounts {
		if u.Username == "new-user" {
			id = u.ID
			if u.Status != "pending" || u.Role != "viewer" {
				t.Fatal(u)
			}
		}
	}
	if id == "" {
		t.Fatal("missing user")
	}
	f.call(t, "PUT", "/api/authentication/users/"+id, map[string]string{"status": "active"}, f.admin, 200)
	cookie := findCookie(t, f.login(t, "new-user", 200), "wmi_session")
	f.call(t, "POST", "/api/me/api-keys", map[string]any{"name": "overprivileged", "days": 1, "role": "admin"}, cookie, 400)
	key := decode[map[string]string](t, f.call(t, "POST", "/api/me/api-keys", map[string]any{"name": "read-only", "days": 1, "role": "viewer"}, cookie, 201))
	list := f.call(t, "GET", "/api/me/api-keys", nil, cookie, 200)
	if strings.Contains(list.Body.String(), key["key"]) {
		t.Fatal("API secret leaked")
	}
	var saved string
	if err := f.m.DB.QueryRow(context.Background(), `SELECT digest FROM auth_api_keys WHERE id=$1`, key["id"]).Scan(&saved); err != nil || saved == key["key"] {
		t.Fatal("key not hashed", err)
	}
	bearer := func(path, method string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", "Bearer "+key["key"])
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("bearer %s: %d %s", path, w.Code, w.Body.String())
		}
	}
	bearer("/api/probe", "GET", 200)
	bearer("/api/admin-probe", "POST", 403)
	bearer("/api/me/security", "GET", 403)
	f.call(t, "PUT", "/api/authentication/users/"+id, map[string]string{"status": "disabled"}, f.admin, 200)
	f.call(t, "GET", "/api/probe", nil, cookie, 401)
	bearer("/api/probe", "GET", 401)
	f.login(t, "new-user", 401)
	f.call(t, "PUT", "/api/authentication/users/"+f.id, map[string]string{"status": "disabled"}, f.admin, 409)
	if _, err := f.m.DB.Exec(context.Background(), `UPDATE sessions SET authenticated_at=now()-interval '6 minutes'`); err != nil {
		t.Fatal(err)
	}
	f.call(t, "POST", "/api/me/api-keys", map[string]any{"name": "old-session", "role": "admin", "days": 1}, f.admin, 403)
}
func TestTOTPAndRecoveryAreSingleUse(t *testing.T) {
	f := fixture(t)
	setup := decode[map[string]string](t, f.call(t, "POST", "/api/me/totp/begin", nil, f.admin, 200))
	step := time.Now().Unix() / 30
	result := decode[struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}](t, f.call(t, "POST", "/api/me/totp/finish", map[string]string{"challenge": setup["challenge"], "code": totpCode(setup["secret"], step)}, f.admin, 200))
	if len(result.RecoveryCodes) != 8 {
		t.Fatal(result)
	}
	var secret string
	if err := f.m.DB.QueryRow(context.Background(), `SELECT secret FROM auth_totp WHERE user_id=$1`, f.id).Scan(&secret); err != nil || secret == setup["secret"] {
		t.Fatal("unencrypted factor", err)
	}
	challenge := findCookie(t, f.login(t, "administrator", 202), "wmi_challenge")
	f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": totpCode(setup["secret"], step)}, challenge, 401) // enrollment code cannot be replayed.
	challenge = findCookie(t, f.login(t, "administrator", 202), "wmi_challenge")
	verified := f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": result.RecoveryCodes[0]}, challenge, 200)
	session := findCookie(t, verified, "wmi_session")
	f.call(t, "GET", "/api/probe", nil, session, 200)
	f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": result.RecoveryCodes[1]}, challenge, 401)
	challenge = findCookie(t, f.login(t, "administrator", 202), "wmi_challenge")
	f.call(t, "POST", "/api/auth/factor/totp", map[string]string{"code": result.RecoveryCodes[0]}, challenge, 401)
	f.call(t, "POST", "/api/me/totp/finish", map[string]string{"challenge": setup["challenge"], "code": totpCode(setup["secret"], step)}, session, 400)
	f.call(t, "DELETE", "/api/me/totp", nil, session, 200)
	f.login(t, "administrator", 200)
}
func TestSessionCannotBypassNewFactor(t *testing.T) {
	f := fixture(t)
	_, err := f.m.DB.Exec(context.Background(), `INSERT INTO auth_totp(user_id,secret) VALUES($1,$2)`, f.id, f.m.Vault.Seal("JBSWY3DPEHPK3PXP"))
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/", nil)
	if f.m.issueSession(w, r, platform.User{ID: f.id}) || w.Code != 401 {
		t.Fatal("session bypassed MFA")
	}
}
func TestTOTPStandardVectorAndChallengeExpiry(t *testing.T) {
	if totpCode("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", 1) != "287082" {
		t.Fatal("RFC 6238 vector")
	}
	f := fixture(t)
	token, err := f.m.challenge(context.Background(), f.id, "test", map[string]string{"secret": "sensitive"})
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	f.m.DB.QueryRow(context.Background(), `SELECT data FROM auth_challenges WHERE digest=$1`, digest(token)).Scan(&stored)
	if strings.Contains(stored, "sensitive") {
		t.Fatal("challenge not encrypted")
	}
	f.m.DB.Exec(context.Background(), `UPDATE auth_challenges SET expires_at=now()-interval '1 second'`)
	if _, err = f.m.readChallenge(context.Background(), token, "test", nil, true); err == nil {
		t.Fatal("expired challenge accepted")
	}
}

func TestSecurityChangesRejectStalePrimaryProof(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	u, err := f.m.currentUser(ctx, f.id)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a valid primary credential checked just before a password change.
	request := httptest.NewRequest("POST", "/", nil)
	request = request.WithContext(context.WithValue(request.Context(), epochProof{}, int64(0)))
	f.call(t, "POST", "/api/me/password", map[string]string{"current": testPassword, "password": "a-new-long-password-value"}, f.admin, 200)
	w := httptest.NewRecorder()
	if f.m.issueSession(w, request, u) || w.Code != 401 {
		t.Fatal("stale primary proof survived a password change")
	}
	f.call(t, "GET", "/api/me", nil, f.admin, 401)
}

func TestAPIKeyCreationRechecksRevokedSession(t *testing.T) {
	f := fixture(t)
	r := httptest.NewRequest("POST", "/api/me/api-keys", strings.NewReader(`{"name":"stale","role":"admin","days":1}`))
	r.AddCookie(f.admin)
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: f.id, Role: "admin"}))
	if _, err := f.m.DB.Exec(r.Context(), `DELETE FROM sessions WHERE user_id=$1`, f.id); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.m.createAPIKey(w, r)
	if w.Code != 403 {
		t.Fatalf("revoked session created a key: %d", w.Code)
	}
	var count int
	if err := f.m.DB.QueryRow(r.Context(), `SELECT count(*) FROM auth_api_keys`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unexpected key count %d: %v", count, err)
	}
}

// Audit 2026-11 M-7 and L-3: changing the password ends personal API keys
// (a key minted from a stolen session does not outlive the recovery), and
// wrong current passwords lock like sign-in does.
func TestPasswordChangeRevokesKeysAndCurrentPasswordLocks(t *testing.T) {
	f := fixture(t)
	key := decode[map[string]string](t, f.call(t, "POST", "/api/me/api-keys", map[string]any{"name": "laptop", "days": 1, "role": "viewer"}, f.admin, 201))
	for i := 0; i < lockAfter; i++ {
		f.call(t, "POST", "/api/me/password", map[string]string{"current": "wrong-password-xyz", "password": "a-new-long-password-value"}, f.admin, 403)
	}
	f.call(t, "POST", "/api/me/password", map[string]string{"current": testPassword, "password": "a-new-long-password-value"}, f.admin, 429)
	f.m.DB.Exec(context.Background(), `UPDATE auth_failures SET locked_until=now()-interval '1 second'`)
	f.call(t, "POST", "/api/me/password", map[string]string{"current": testPassword, "password": "a-new-long-password-value"}, f.admin, 200)
	var left int
	if err := f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM auth_api_keys WHERE id=$1`, key["id"]).Scan(&left); err != nil || left != 0 {
		t.Fatalf("personal API key survived a password change: %d %v", left, err)
	}
}
