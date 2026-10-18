package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/platform"
)

// TestMutualTLSAndPinnedCore runs Core with its own certificate authority
// and an agent that only has the authority's fingerprint: the agent fetches
// and pins the authority, enrols, keeps the authority with its identity,
// and talks to Core over mutual TLS. Older agents (no protocol name) still
// connect, and a TLS certificate that differs from the signing one is
// refused.
func TestMutualTLSAndPinnedCore(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "agent_transit_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	core, err := agents.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	certs, err := certificates.New(ctx, db, vault, certificates.Options{Enabled: true, Hostnames: []string{"localhost"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = certs.Start(ctx); err != nil {
		t.Fatal(err)
	}
	certs.ClientCAs, core.CoreCA = core.ClientCAs, certs.AgentTrust
	mux := http.NewServeMux()
	core.Register(mux, mux)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux, TLSConfig: certs.TLSConfig()}
	go srv.ServeTLS(l, "", "")
	defer srv.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	coreURL := "https://localhost:" + port

	newKey := func() string {
		r := httptest.NewRequest("POST", "/api/agent-keys", strings.NewReader(`{"Name":"test","Days":1,"MaxUses":1}`))
		r = r.WithContext(platform.WithUser(ctx, platform.User{Username: "test", Role: "admin"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var key map[string]string
		json.Unmarshal(w.Body.Bytes(), &key)
		file := filepath.Join(t.TempDir(), "key")
		os.WriteFile(file, []byte(key["key"]), 0600)
		return file
	}
	transport := func(id string) string {
		var s string
		db.QueryRow(ctx, `SELECT transport FROM agents WHERE id=$1`, id).Scan(&s)
		return s
	}
	fingerprint := certs.AuthorityFingerprint(ctx)
	if len(fingerprint) != 64 {
		t.Fatalf("fingerprint %q", fingerprint)
	}

	// Without the authority, the agent refuses Core's certificate.
	dir := t.TempDir()
	config := Config{Core: coreURL, Name: "pinned", KeyFile: newKey(), StateFile: filepath.Join(dir, "identity.json"), Socket: filepath.Join(dir, "docker.sock")}
	plain, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err = plain.enroll(ctx); err == nil {
		t.Fatal("enrolled without trusting Core's authority")
	}
	// A wrong fingerprint is refused before anything is sent.
	config.CAFingerprint = strings.Repeat("ab", 32)
	if _, err = New(config); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("wrong fingerprint: %v", err)
	}
	// The right one (colons and upper case as Settings shows it) works.
	var parts []string
	for i := 0; i < 64; i += 2 {
		parts = append(parts, strings.ToUpper(fingerprint[i:i+2]))
	}
	config.CAFingerprint = strings.Join(parts, ":")
	client, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err = client.enroll(ctx); err != nil {
		t.Fatal(err)
	}
	ca, _ := certs.Authority(ctx)
	if client.identity.CoreCA != ca {
		t.Fatal("Core's authority not kept with the identity")
	}
	lease := func(c *Client) {
		t.Helper()
		if code, _ := c.post(ctx, "lease", map[string]string{"ID": "none"}, nil, true); code != 410 {
			t.Fatalf("lease: HTTP %d", code)
		}
	}
	lease(client)
	if got := transport(client.identity.ID); got != "mtls" {
		t.Fatalf("transport %q, want mtls", got)
	}

	// After a restart without -ca or the fingerprint, the stored authority
	// is enough.
	config.CAFingerprint = ""
	again, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	lease(again)

	// An agent that does not offer the protocol name (older agents) is not
	// asked for a certificate and is still accepted, as TLS.
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(ca))
	signed := func(tlsConfig *tls.Config, identity agentprotocol.Identity) int {
		t.Helper()
		key, err := privateKey(identity)
		if err != nil {
			t.Fatal(err)
		}
		body := []byte(`{"ID":"none"}`)
		r, _ := http.NewRequestWithContext(ctx, "POST", coreURL+"/agent/v1/lease", bytes.NewReader(body))
		agentprotocol.Sign(r, body, identity.Certificate, key)
		res, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig}}).Do(r)
		if err != nil {
			return 0
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := signed(&tls.Config{RootCAs: pool}, client.identity); code != 410 {
		t.Fatalf("older agent: HTTP %d", code)
	}
	if got := transport(client.identity.ID); got != "tls" {
		t.Fatalf("older agent transport %q", got)
	}

	// A second agent's certificate on the connection with the first agent's
	// signature is refused.
	dir2 := t.TempDir()
	other, err := New(Config{Core: coreURL, Name: "other", KeyFile: newKey(), StateFile: filepath.Join(dir2, "identity.json"), Socket: filepath.Join(dir2, "docker.sock"), CAFingerprint: fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	if err = other.enroll(ctx); err != nil {
		t.Fatal(err)
	}
	otherKey, _ := privateKey(other.identity)
	otherDER, _ := base64.StdEncoding.DecodeString(other.identity.Certificate)
	mixed := &tls.Config{RootCAs: pool, NextProtos: []string{"http/1.1", agentprotocol.ALPN}, Certificates: []tls.Certificate{{Certificate: [][]byte{otherDER}, PrivateKey: otherKey}}}
	if code := signed(mixed, client.identity); code != 401 {
		t.Fatalf("mismatched TLS certificate: HTTP %d", code)
	}
	if code := signed(mixed, other.identity); code != 410 {
		t.Fatalf("matching TLS certificate: HTTP %d", code)
	}

	// /agent/v1/ca.pem serves the authority the install command pins.
	res, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}).Get(coreURL + "/agent/v1/ca.pem")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("ca.pem: %v", err)
	}
	res.Body.Close()
}
