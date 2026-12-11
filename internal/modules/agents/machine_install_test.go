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
