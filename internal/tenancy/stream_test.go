package tenancy

import (
	"context"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestStreamCheck: a long-lived stream opened inside a tenant (live
// events) stays open while its person may still open it there as they did,
// and its re-check fails once they are removed, their role changes, a
// section is withheld from the tenant, or their support access ends.
func TestStreamCheck(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	member, staff := platform.ID(), platform.ID()
	for _, sql := range []string{
		`INSERT INTO tenants(id,slug,name,status) VALUES(42,'acme','Acme','active')`,
		`INSERT INTO users(id,username,role,password_hash) VALUES('` + member + `','member-42','viewer','x'),('` + staff + `','staff-42','admin','x')`,
		`INSERT INTO tenant_members(tenant_id,user_id,role) VALUES(42,'` + member + `','operator')`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	open := func(userID string) func(context.Context) error {
		t.Helper()
		st, err := m.load(ctx, userID, "", "")
		if err != nil {
			t.Fatal(err)
		}
		a, ok := st.pick("acme")
		if !ok {
			t.Fatalf("%s cannot enter the tenant", userID)
		}
		if a.Support != nil {
			a.Role = "viewer"
		}
		r := httptest.NewRequest("GET", "/api/events", nil)
		c := platform.WithUser(r.Context(), platform.User{ID: userID, Role: "viewer"})
		c = context.WithValue(tenant.With(c, 42), accessKey{}, a)
		check := m.StreamCheck(r.WithContext(c))
		if check == nil {
			t.Fatal("no re-check for a stream inside a tenant")
		}
		return check
	}
	step := func(check func(context.Context) error, sql string, open bool) {
		t.Helper()
		if sql != "" {
			if _, err := db.Exec(ctx, sql); err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
		}
		if err := check(ctx); (err == nil) != open {
			t.Fatalf("after %q: %v, want open=%v", sql, err, open)
		}
	}
	check := open(member)
	step(check, "", true)
	step(check, `UPDATE tenant_members SET role='viewer' WHERE user_id='`+member+`'`, false)
	step(check, `UPDATE tenant_members SET role='operator' WHERE user_id='`+member+`'`, true)
	step(check, `INSERT INTO tenant_sections(tenant_id,audience,section,hidden) VALUES(42,'tenant','tenant/logs',true)`, false)
	step(check, `DELETE FROM tenant_sections WHERE tenant_id=42`, true)
	step(check, `UPDATE tenants SET status='suspended' WHERE id=42`, true) // reads go on
	step(check, `UPDATE tenant_members SET removed_at=now() WHERE user_id='`+member+`'`, false)

	// The platform's streams have no tenant re-check.
	r := httptest.NewRequest("GET", "/api/events", nil)
	if m.StreamCheck(r.WithContext(context.WithValue(r.Context(), accessKey{}, platformAccess()))) != nil {
		t.Fatal("a platform stream got a tenant re-check")
	}
}
