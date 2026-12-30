package server

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestTenantDataKeys covers the key each tenant's secrets are sealed with,
// and the addresses a tenant's integrations may reach.
func TestTenantDataKeys(t *testing.T) {
	f, alpha, bravo, ann, ben := ownServersFixture(t, "tenantdatakeys")
	db := f.app.Auth.DB
	add := func(value string) (id, sealed string) {
		t.Helper()
		var out struct{ ID string }
		c := ann
		if value == "bravo-value" {
			c = ben
		}
		f.decode(f.expect(c, "POST", "/api/tenant/secrets", map[string]any{"name": "TOKEN", "value": value}, nil, 201, ""), &out)
		if err := db.QueryRow(f.ctx, `SELECT value FROM tenant_secrets WHERE id::text=$1`, out.ID).Scan(&sealed); err != nil {
			t.Fatal(err)
		}
		return out.ID, sealed
	}
	id, sealed := add("alpha-value")
	other, _ := add("bravo-value")
	reveal := func(id string, status int) string {
		t.Helper()
		var out struct{ Value string }
		body := f.expect(ann, "POST", "/api/tenant/secrets/"+id+"/reveal", map[string]any{"reason": "a test of keys"}, nil, status, "")
		if status == 200 {
			f.decode(body, &out)
		}
		return out.Value
	}
	if got := reveal(id, 200); got != "alpha-value" {
		t.Fatalf("revealed %q", got)
	}
	var keys int
	if err := db.QueryRow(f.ctx, `SELECT count(DISTINCT wrapped) FROM tenant_data_keys`).Scan(&keys); err != nil || keys != 2 {
		t.Fatalf("%d data keys (%v)", keys, err)
	}
	// The installation's key alone does not open it, and a value sealed
	// for one tenant does not open as another's even in its row.
	vault := f.app.Auth.Vault
	const purpose = "tenancy.secret"
	inner, err := vault.OpenBound(purpose, id, sealed)
	if err != nil || !strings.HasPrefix(inner, fmt.Sprintf("tk1:%d:", alpha)) || strings.Contains(inner, "alpha-value") {
		t.Fatalf("the outer seal holds %q (%v)", inner, err)
	}
	k := platform.TenantKeys{DB: db, Vault: vault}
	if _, err := k.Open(f.ctx, bravo, purpose, id, sealed); !errors.Is(err, platform.ErrTenantKey) {
		t.Fatalf("bravo opened alpha's value: %v", err)
	}
	moved := vault.SealFor(purpose, id, strings.Replace(inner, fmt.Sprintf("tk1:%d:", alpha), fmt.Sprintf("tk1:%d:", bravo), 1))
	if _, err := k.Open(f.ctx, bravo, purpose, id, moved); !errors.Is(err, platform.ErrTenantKey) {
		t.Fatalf("a renamed value opened: %v", err)
	}
	foreign, err := k.Seal(f.ctx, bravo, purpose, id, "bravo-value")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(f.ctx, `UPDATE tenant_secrets SET value=$2 WHERE id::text=$1`, id, foreign); err != nil {
		t.Fatal(err)
	}
	reveal(id, 500)
	// A value from before data keys still opens; one for no row never does.
	for _, c := range []struct {
		value  string
		status int
	}{{vault.SealFor(purpose, id, "older"), 200}, {vault.Seal("older"), 500}} {
		if _, err := db.Exec(f.ctx, `UPDATE tenant_secrets SET value=$2 WHERE id::text=$1`, id, c.value); err != nil {
			t.Fatal(err)
		}
		reveal(id, c.status)
	}
	// Replacing the master key moves the outer seal and leaves the inside.
	if next, found := vault.Reseal(sealed); next != sealed || found.Unknown != 0 {
		t.Fatalf("resealing %+v", found)
	}
	// Without its key nothing opens again, and an archived tenant gets no
	// new one.
	if _, err := db.Exec(f.ctx, `DELETE FROM tenant_data_keys WHERE tenant_id=$1`, alpha); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Open(f.ctx, alpha, purpose, id, sealed); !errors.Is(err, platform.ErrTenantKey) {
		t.Fatalf("opened without its key: %v", err)
	}
	if _, err := db.Exec(f.ctx, `UPDATE tenants SET status='archived',archived_at=now() WHERE id=$1`, alpha); err != nil {
		if _, err := db.Exec(f.ctx, `UPDATE tenants SET status='archived' WHERE id=$1`, alpha); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := k.Seal(f.ctx, alpha, purpose, id, "x"); !errors.Is(err, platform.ErrTenantKey) {
		t.Fatalf("an archived tenant got a key: %v", err)
	}

	// Outgoing addresses.
	path := fmt.Sprintf("/api/tenants/%d/limits", bravo)
	for _, bad := range []string{"*", "localhost", "https://x.example.com", "a..b", "*.com:443", "x.example.com/path"} {
		var cur map[string]any
		f.decode(f.expect(f.admin, "GET", path, nil, nil, 200, ""), &cur)
		cur["egressHosts"] = []string{bad}
		f.expect(f.admin, "PUT", path, cur, nil, 400, "")
	}
	f.limits(bravo, map[string]any{"egressHosts": []string{"Hooks.Example.com.", "*.example.org", "203.0.113.7"}})
	f.expect(ben, "PUT", "/api/tenant/sign-in/provider", map[string]any{"name": "Own", "kind": "oidc", "issuer": "https://id.example.net", "clientId": "c", "clientSecret": "s", "joinRole": "viewer", "enabled": true, "version": 0}, nil, 400, "That address is not among the outgoing addresses your provider allows")
	_ = other
}
