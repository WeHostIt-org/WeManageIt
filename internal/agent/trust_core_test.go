package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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

// TestAgentTrustThroughCore: an administrator sets Agent Trust in Core
// (with step-up); an enrolled agent takes it from Core's trust answer and
// reports it; a signed report that the agent cannot verify Core's
// certificate shows on the Server until the agent reaches Core again.
func TestAgentTrustThroughCore(t *testing.T) {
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
	schema := "agent_trust_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	stepUps := 0
	core.StepUp = func(http.ResponseWriter, *http.Request) bool { stepUps++; return true }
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
	admin := func(method, path string, body any) (int, agents.TrustOverview) {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		r = r.WithContext(platform.WithUser(ctx, platform.User{Username: "admin", Role: "admin"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var o agents.TrustOverview
		json.Unmarshal(w.Body.Bytes(), &o)
		return w.Code, o
	}

	r := httptest.NewRequest("POST", "/api/agent-keys", strings.NewReader(`{"Name":"test","Days":1,"MaxUses":1,"AutoApprove":true}`))
	r = r.WithContext(platform.WithUser(ctx, platform.User{Username: "test", Role: "admin"}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var key map[string]string
	json.Unmarshal(w.Body.Bytes(), &key)
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	os.WriteFile(keyFile, []byte(key["key"]), 0600)
	client, err := New(Config{Core: coreURL, Name: "trusting", KeyFile: keyFile, StateFile: filepath.Join(dir, "identity.json"), Socket: filepath.Join(dir, "docker.sock"), CAFingerprint: certs.AuthorityFingerprint(ctx)})
	if err != nil {
		t.Fatal(err)
	}
	// The system's authorities do not trust Core's own.
	client.systemRoots = func() (*x509.CertPool, error) { return x509.NewCertPool(), nil }
	if err = client.enroll(ctx); err != nil {
		t.Fatal(err)
	}
	lease := func() {
		t.Helper()
		if code, _ := client.post(ctx, "lease", map[string]string{"ID": "none"}, nil, true); code != 410 {
			t.Fatalf("lease: HTTP %d", code)
		}
	}
	lease()
	server := func() agents.TrustServer {
		t.Helper()
		_, o := admin("GET", "/api/agents/trust", nil)
		if len(o.Servers) != 1 {
			t.Fatalf("servers %+v", o.Servers)
		}
		return o.Servers[0]
	}
	if s := server(); s.Trust != agentprotocol.TrustPinned || !s.Online {
		t.Fatalf("reported %+v", s)
	}

	// Moving to a publicly trusted certificate: Core says so, with
	// step-up; the agent trusts both until Core's certificate is publicly
	// trusted (here it never is).
	if code, _ := admin("PUT", "/api/agents/trust", map[string]string{"mode": "sideways"}); code != 400 {
		t.Fatalf("invalid mode: HTTP %d", code)
	}
	code, o := admin("PUT", "/api/agents/trust", map[string]string{"mode": agentprotocol.TrustPublic})
	if code != 200 || o.Mode != agentprotocol.TrustPublic || o.UpdatedBy != "admin" || stepUps != 1 {
		t.Fatalf("set: HTTP %d %+v (step-ups %d)", code, o, stepUps)
	}
	client.trusted = time.Time{}
	client.refreshTrust(ctx)
	if got := client.trustMode(); got != agentprotocol.TrustBoth {
		t.Fatalf("agent took %q", got)
	}
	lease()
	if s := server(); s.Trust != agentprotocol.TrustBoth {
		t.Fatalf("reported %q", s.Trust)
	}

	// A trust problem shows until the agent reaches Core again.
	tlsClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: client.roots()}}}
	if err = client.postWith(ctx, tlsClient, "trust-problem", agentprotocol.TrustProblem{Issuer: "Public Issuer\x00 R4"}); err != nil {
		t.Fatal(err)
	}
	s := server()
	if s.Problem == nil || s.Problem.Issuer != "Public Issuer R4" {
		t.Fatalf("problem %+v", s.Problem)
	}
	var transportSeen string
	db.QueryRow(ctx, `SELECT transport FROM agents WHERE id=$1`, s.ID).Scan(&transportSeen)
	if transportSeen != "mtls" {
		t.Fatalf("the report was recorded as a request (transport %q)", transportSeen)
	}
	lease()
	if s := server(); s.Problem != nil {
		t.Fatalf("problem still shown: %+v", s.Problem)
	}
}
