package versions

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/supporter"
)

// TestSupporterEndpoints: only an administrator adds or removes the key, a
// key somebody else signed is refused, the key is never sent back, and a
// row written past the check shows no badge.
func TestSupporterEndpoints(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "adoption_supporter_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`)
	config, _ := pgxpool.ParseConfig(databaseURL)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(ctx, supporterSchema); err != nil {
		t.Fatal(err)
	}
	m := &Module{DB: db}

	public, private, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(public)
	key := supporter.Key{ID: "k1", Name: "Example Person", Since: "2027-01-31"}
	good, err := supporter.Sign(private, key)
	if err != nil {
		t.Fatal(err)
	}
	forged, _ := supporter.Sign(other, key)

	call := func(h http.HandlerFunc, role, body string, want int) Supporter {
		t.Helper()
		r := httptest.NewRequest("PUT", "/api/supporter", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "u1", Username: "person", Role: role}))
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Fatalf("%d, want %d: %s", w.Code, want, w.Body)
		}
		if strings.Contains(w.Body.String(), "WMI-SUPPORTER-1") {
			t.Fatal("the key was sent back")
		}
		var s Supporter
		_ = json.Unmarshal(w.Body.Bytes(), &s)
		return s
	}
	body := func(k string) string { b, _ := json.Marshal(map[string]string{"key": k}); return string(b) }

	// A build without a public key accepts none.
	t.Setenv(supporter.Env, "")
	if _, err := supporter.PublicKey(); err != nil {
		if s := call(m.getSupporter, "viewer", "", 200); s.Available || s.Supporter {
			t.Fatalf("%+v", s)
		}
		call(m.saveSupporter, "admin", body(good), 409)
	}
	t.Setenv(supporter.Env, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))

	// Neither do administrators of a tenant, with or without its context.
	for _, ctx := range []context.Context{tenant.With(ctx, 7), tenant.WithStaff(ctx, false)} {
		for _, h := range []http.HandlerFunc{m.saveSupporter, m.removeSupporter} {
			r := httptest.NewRequest("PUT", "/api/supporter", strings.NewReader(body(good)))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h(w, r.WithContext(platform.WithUser(ctx, platform.User{ID: "u2", Role: "admin"})))
			if w.Code != 403 {
				t.Errorf("a tenant's administrator: %d", w.Code)
			}
		}
	}
	call(m.saveSupporter, "viewer", body(good), 403)
	call(m.saveSupporter, "operator", body(good), 403)
	call(m.saveSupporter, "admin", body(forged), 400)
	if s := call(m.getSupporter, "viewer", "", 200); !s.Available || s.Supporter {
		t.Fatalf("before: %+v", s)
	}
	if s := call(m.saveSupporter, "admin", body(good), 200); !s.Supporter || s.Name != key.Name || s.Since != key.Since {
		t.Fatalf("after: %+v", s)
	}
	if s := call(m.getSupporter, "viewer", "", 200); !s.Supporter {
		t.Fatalf("a viewer sees %+v", s)
	}
	call(m.removeSupporter, "viewer", "", 403)
	if _, err = db.Exec(ctx, `UPDATE supporter_key SET key=$1`, forged); err != nil {
		t.Fatal(err)
	}
	if s := call(m.getSupporter, "viewer", "", 200); s.Supporter || s.Name != "" {
		t.Fatalf("an unsigned row shows %+v", s)
	}
	if s := call(m.removeSupporter, "admin", "", 200); s.Supporter {
		t.Fatalf("removed: %+v", s)
	}
}
