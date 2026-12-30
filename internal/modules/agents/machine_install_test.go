package agents

import (
	"context"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestMachineInstall issues the key a cloud server enrols with: it needs
// Core's public HTTPS address, enrols only the named server, once, and is
// short-lived.
func TestMachineInstall(t *testing.T) {
	m, mux := fixture(t)
	ctx := context.Background()
	if _, err := m.IssueMachineInstall(ctx, "Cloud: web-1", "web-1", 20*time.Minute, true); err == nil {
		t.Fatal("issued without a public address")
	}
	if _, err := m.DB.Exec(ctx, `CREATE TABLE IF NOT EXISTS auth_settings(public_url text NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	if tag, err := m.DB.Exec(ctx, `UPDATE auth_settings SET public_url='https://manage.example.org/'`); err != nil {
		t.Fatal(err)
	} else if tag.RowsAffected() == 0 {
		if _, err := m.DB.Exec(ctx, `INSERT INTO auth_settings(public_url) VALUES('https://manage.example.org/')`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.IssueMachineInstall(ctx, "Cloud: web-1", "web-1", 3*time.Hour, true); err == nil {
		t.Fatal("a key for three hours was issued")
	}
	in, err := m.IssueMachineInstall(ctx, "Cloud: web-1", "web-1", 20*time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	if in.Core != "https://manage.example.org" || in.Token == "" || in.ExpiresAt.After(time.Now().Add(21*time.Minute)) {
		t.Fatalf("%+v", in)
	}
	var stored int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM agent_keys WHERE digest=$1 AND max_uses=1 AND server_name='web-1'`, digest(in.Token)).Scan(&stored)
	if stored != 1 {
		t.Fatal("the key is not single-use and bound to its server")
	}
	csr, _ := newCSR(t)
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: in.Token, Name: "web-2", CSR: csr}, "", 403)
	if identity, _ := enroll(t, mux, in.Token, "web-1"); identity.ID == "" {
		t.Fatal("did not enrol")
	}
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: in.Token, Name: "web-1", CSR: csr}, "", 401)
}

// TestMachineReinstall: a server Core rebuilt enrols again as the Server it
// was, with a key made for it alone; its earlier identity stops working at
// once, and a revoked Server never comes back this way.
func TestMachineReinstall(t *testing.T) {
	m, mux := fixture(t)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `CREATE TABLE IF NOT EXISTS auth_settings(public_url text NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM auth_settings`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO auth_settings(public_url) VALUES('https://manage.example.org/')`); err != nil {
		t.Fatal(err)
	}
	in, err := m.IssueMachineInstall(ctx, "Cloud: web-1", "web-1", 20*time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	first, firstKey := enroll(t, mux, in.Token, "web-1")
	signed(t, mux, first, firstKey, "trust", map[string]string{}, 200)
	again, err := m.IssueMachineReinstall(ctx, "Cloud: web-1", first.ID, 20*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	second, secondKey := enroll(t, mux, again.Token, "web-1")
	if second.ID != first.ID {
		t.Fatalf("the rebuilt server enrolled as %s, not %s", second.ID, first.ID)
	}
	signed(t, mux, second, secondKey, "trust", map[string]string{}, 200)
	signed(t, mux, first, firstKey, "trust", map[string]string{}, 401)
	csr, _ := newCSR(t)
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: again.Token, Name: "web-1", CSR: csr}, "", 401)
	third, err := m.IssueMachineReinstall(ctx, "Cloud: web-1", first.ID, 20*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE agents SET revoked=true WHERE id::text=$1`, first.ID); err != nil {
		t.Fatal(err)
	}
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: third.Token, Name: "web-1", CSR: csr}, "", 409)
	if _, err := m.IssueMachineReinstall(ctx, "Cloud: web-1", first.ID, 20*time.Minute); err == nil {
		t.Fatal("a revoked Server got a key")
	}
}
