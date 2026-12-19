package agents

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

func fixture(t *testing.T) (*Module, *http.ServeMux) {
	t.Helper()
	// Tests never reach the network: no address is publicly trusted unless
	// a test says so.
	probe := probePublic
	probePublic = func(context.Context, string, string) (string, error) {
		return "", errors.New("no network in tests")
	}
	t.Cleanup(func() { probePublic = probe })
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "agents_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); _, _ = root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); root.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{3}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	// Reopening must preserve CA trust and not destroy existing data.
	reopened, err := New(ctx, db, vault)
	if err != nil || !bytes.Equal(m.ca.Raw, reopened.ca.Raw) {
		t.Fatal("CA persistence", err)
	}
	// The tenancy migration adds tenant_id to tenant-owned tables in a
	// whole Core; agents and environments need it here.
	for _, table := range []string{"agents", "environments"} {
		if _, err := db.Exec(ctx, `ALTER TABLE `+table+` ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1`); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	m.Register(mux, mux)
	(&environments.Module{DB: db, Vault: vault}).Register(mux)
	return m, mux
}
func request(t *testing.T, mux http.Handler, method, path string, in any, role string, want int) []byte {
	t.Helper()
	b, _ := json.Marshal(in)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{Username: "tester", Role: role}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s: got %d want %d: %s", path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}
func newCSR(t *testing.T) (string, ed25519.PrivateKey) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(der), key
}
func key(t *testing.T, mux http.Handler, max int) (string, string) {
	t.Helper()
	raw := request(t, mux, "POST", "/api/agent-keys", map[string]any{"name": "hosts", "days": 7, "maxUses": max, "tags": []string{"production"}, "autoApprove": true}, "admin", 201)
	var out map[string]string
	json.Unmarshal(raw, &out)
	return out["id"], out["key"]
}
func enroll(t *testing.T, mux http.Handler, token, name string) (agentprotocol.Identity, ed25519.PrivateKey) {
	t.Helper()
	csr, private := newCSR(t)
	raw := request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: token, Name: name, CSR: csr}, "", 201)
	var identity agentprotocol.Identity
	if err := json.Unmarshal(raw, &identity); err != nil {
		t.Fatal(err)
	}
	return identity, private
}
func signed(t *testing.T, mux http.Handler, identity agentprotocol.Identity, key ed25519.PrivateKey, action string, in any, want int) []byte {
	t.Helper()
	body, _ := json.Marshal(in)
	r := httptest.NewRequest("POST", "/agent/v1/"+action, bytes.NewReader(body))
	agentprotocol.Sign(r, body, identity.Certificate, key)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s: got %d want %d: %s", action, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}
func TestEnrollmentLimitsIsolationAndRevocation(t *testing.T) {
	m, mux := fixture(t)
	keyID, token := key(t, mux, 2)
	one, priv := enroll(t, mux, token, "one")
	two, priv2 := enroll(t, mux, token, "two")
	csr, _ := newCSR(t)
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: token, Name: "three", CSR: csr}, "", 401)
	listed := request(t, mux, "GET", "/api/agent-keys", nil, "admin", 200)
	if bytes.Contains(listed, []byte(token)) {
		t.Fatal("enrollment secret leaked")
	}
	var stored string
	if err := m.DB.QueryRow(context.Background(), `SELECT digest FROM agent_keys WHERE id=$1`, keyID).Scan(&stored); err != nil || stored == token {
		t.Fatal("plaintext enrollment key", err)
	}
	request(t, mux, "PUT", "/api/agents/"+one.ID, map[string]any{"name": "renamed", "tags": []string{"edge"}}, "admin", 200)
	request(t, mux, "PUT", "/api/environments/"+one.ID, map[string]any{"name": "escape", "endpoint": "unix:///var/run/docker.sock"}, "admin", 400)
	request(t, mux, "POST", "/api/environments", map[string]any{"name": "spoof", "endpoint": "agent://" + one.ID}, "admin", 400)
	for _, role := range []string{"viewer", "operator"} {
		request(t, mux, "GET", "/api/agents", nil, role, 200)
		request(t, mux, "GET", "/api/agent-keys", nil, role, 403)
		request(t, mux, "POST", "/api/agents/"+one.ID+"/revoke", nil, role, 403)
		request(t, mux, "POST", "/api/agent-keys", nil, role, 403)
		request(t, mux, "PUT", "/api/agents/"+one.ID, nil, role, 403)
	}
	request(t, mux, "DELETE", "/api/agent-keys/"+keyID, nil, "admin", 200)
	signed(t, mux, one, priv, "lease", map[string]string{"ID": "missing"}, 410) // Key revocation preserves identity.
	request(t, mux, "POST", "/api/agents/"+one.ID+"/revoke", nil, "admin", 200)
	signed(t, mux, one, priv, "lease", map[string]string{"ID": "missing"}, 401)
	signed(t, mux, two, priv2, "lease", map[string]string{"ID": "missing"}, 410)
	if _, err := m.start(context.Background(), one.ID, agentprotocol.Task{}); err == nil {
		t.Fatal("revoked server accepted operation")
	}
	_, err := m.DB.Exec(context.Background(), `UPDATE agents SET last_seen=now()-interval '2 minutes' WHERE id=$1`, two.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.start(context.Background(), two.ID, agentprotocol.Task{}); err == nil {
		t.Fatal("offline server accepted operation")
	}
}
func TestSignatureReplayTamperAndRenewal(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	identity, private := enroll(t, mux, token, "signed")
	body := []byte(`{"ID":"missing"}`)
	r := httptest.NewRequest("POST", "/agent/v1/lease", bytes.NewReader(body))
	agentprotocol.Sign(r, body, identity.Certificate, private)
	if _, err := m.authenticate(r, []byte(`{"ID":"tampered"}`)); err == nil {
		t.Fatal("tampering accepted")
	}
	if _, err := m.authenticate(r, body); err != nil {
		t.Fatal(err)
	}
	if _, err := m.authenticate(r, body); err == nil {
		t.Fatal("replay accepted")
	}
	csr, nextPrivate := newCSR(t)
	var next agentprotocol.Identity
	json.Unmarshal(signed(t, mux, identity, private, "renew", map[string]string{"CSR": csr}, 200), &next)
	signed(t, mux, next, nextPrivate, "lease", map[string]string{"ID": "missing"}, 410)
	signed(t, mux, identity, private, "lease", map[string]string{"ID": "missing"}, 410)
	der, _ := base64.StdEncoding.DecodeString(identity.Certificate)
	cert, _ := x509.ParseCertificate(der)
	if _, err := m.DB.Exec(context.Background(), `UPDATE agent_certificates SET expires_at=now()-interval '1 second' WHERE serial=$1`, cert.SerialNumber.String()); err != nil {
		t.Fatal(err)
	}
	signed(t, mux, identity, private, "lease", map[string]string{"ID": "missing"}, 401)
	signed(t, mux, next, nextPrivate, "lease", map[string]string{"ID": "missing"}, 410)
	request(t, mux, "DELETE", "/api/environments/"+identity.ID, nil, "admin", 200)
	signed(t, mux, next, nextPrivate, "lease", map[string]string{"ID": "missing"}, 401)
}
func TestStreamingRoutingAndCancellation(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	identity, private := enroll(t, mux, token, "stream")
	other, otherPrivate := enroll(t, mux, token, "other")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+identity.ID+"/v1.47/containers/json", nil)
	responses := make(chan *http.Response, 1)
	errs := make(chan error, 1)
	go func() { res, err := m.RoundTrip(req); responses <- res; errs <- err }()
	var task agentprotocol.Task
	json.Unmarshal(signed(t, mux, identity, private, "poll", nil, 200), &task)
	if task.Path != "/v1.47/containers/json" || task.Kind != "docker" {
		t.Fatal(task)
	}
	signed(t, mux, other, otherPrivate, "result", agentprotocol.Result{ID: task.ID, Status: 200}, 410)
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: task.ID, Status: 200, Sequence: 1}, 409)
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: task.ID, Status: 200, Body: []byte("first")}, 200)
	res := <-responses
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	first := make([]byte, 5)
	if _, err := io.ReadFull(res.Body, first); err != nil || string(first) != "first" {
		t.Fatal("not streaming", err)
	}
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: task.ID, Sequence: 1, Body: []byte(" second"), Done: true}, 200)
	rest, err := io.ReadAll(res.Body)
	if err != nil || string(rest) != " second" {
		t.Fatalf("stream ended incorrectly: %q %v", rest, err)
	}
	p, err := m.start(ctx, identity.ID, agentprotocol.Task{Kind: "compose", Action: "deploy", Project: "app", Definition: "services: {}"})
	if err != nil {
		t.Fatal(err)
	}
	p.cancel()
	signed(t, mux, identity, private, "lease", map[string]string{"ID": p.task.ID}, 410)
}

func TestExpiredKeysAndEnrollmentRollback(t *testing.T) {
	m, mux := fixture(t)
	id, token := key(t, mux, 1)
	enroll(t, mux, token, "unique")
	secondID, second := key(t, mux, 1)
	csr, _ := newCSR(t)
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: second, Name: "unique", CSR: csr}, "", 409)
	var uses int
	if err := m.DB.QueryRow(context.Background(), `SELECT uses FROM agent_keys WHERE id=$1`, secondID).Scan(&uses); err != nil || uses != 0 {
		t.Fatal("failed enrollment consumed a use", uses, err)
	}
	if _, err := m.DB.Exec(context.Background(), `UPDATE agent_keys SET expires_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: token, Name: "expired", CSR: csr}, "", 401)
}

func TestConcurrentEnrollmentLimit(t *testing.T) {
	m, mux := fixture(t)
	id, token := key(t, mux, 1)
	csr, _ := newCSR(t)
	var workers sync.WaitGroup
	statuses := make(chan int, 2)
	for _, name := range []string{"first", "second"} {
		workers.Add(1)
		go func() {
			defer workers.Done()
			body, _ := json.Marshal(agentprotocol.Enrollment{Key: token, Name: name, CSR: csr})
			r := httptest.NewRequest("POST", "/agent/v1/enroll", bytes.NewReader(body))
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			statuses <- w.Code
		}()
	}
	workers.Wait()
	close(statuses)
	success, rejected := 0, 0
	for status := range statuses {
		if status == 201 {
			success++
		} else if status == 401 {
			rejected++
		} else {
			t.Fatal(status)
		}
	}
	if success != 1 || rejected != 1 {
		t.Fatal("use limit raced", success, rejected)
	}
	var uses int
	if err := m.DB.QueryRow(context.Background(), `SELECT uses FROM agent_keys WHERE id=$1`, id).Scan(&uses); err != nil || uses != 1 {
		t.Fatal(uses, err)
	}
}

// TestPendingApproval: a key without auto-approval enrols servers that get
// no tags and only read requests until an administrator approves them
// with a matching fingerprint.
func TestPendingApproval(t *testing.T) {
	m, mux := fixture(t)
	raw := request(t, mux, "POST", "/api/agent-keys", map[string]any{"name": "fleet", "days": 1, "maxUses": 1, "tags": []string{"production"}}, "admin", 201)
	var out map[string]string
	json.Unmarshal(raw, &out)
	identity, private := enroll(t, mux, out["key"], "rogue")
	ctx := context.Background()
	var tags []string
	if err := m.DB.QueryRow(ctx, `SELECT tags FROM environments WHERE id=$1`, identity.ID).Scan(&tags); err != nil || len(tags) != 0 {
		t.Fatalf("pending server got tags %v %v", tags, err)
	}
	if m.Approved(ctx, identity.ID) {
		t.Fatal("approved without an administrator")
	}
	if _, err := m.start(ctx, identity.ID, agentprotocol.Task{Kind: "compose", Action: "deploy"}); err == nil || !strings.Contains(err.Error(), "approval") {
		t.Fatalf("pending server accepted work: %v", err)
	}
	if _, err := m.start(ctx, identity.ID, agentprotocol.Task{Kind: "docker", Method: "POST", Path: "/containers/x/start"}); err == nil {
		t.Fatal("pending server accepted a Docker write")
	}
	p, err := m.start(ctx, identity.ID, agentprotocol.Task{Kind: "docker", Method: "GET", Path: "/containers/json"})
	if err != nil {
		t.Fatalf("read refused: %v", err)
	}
	p.cancel()
	der, _ := base64.StdEncoding.DecodeString(identity.Certificate)
	cert, _ := x509.ParseCertificate(der)
	fp := fingerprint(cert.PublicKey.(ed25519.PublicKey))
	if fingerprint(private.Public().(ed25519.PublicKey)) != fp {
		t.Fatal("fingerprint is not the agent's key")
	}
	request(t, mux, "POST", "/api/agents/"+identity.ID+"/approve", map[string]string{"fingerprint": "00000000"}, "admin", 400)
	request(t, mux, "POST", "/api/agents/"+identity.ID+"/approve", nil, "operator", 403)
	request(t, mux, "POST", "/api/agents/"+identity.ID+"/approve", map[string]string{"fingerprint": fp[:8]}, "admin", 200)
	if !m.Approved(ctx, identity.ID) {
		t.Fatal("not approved")
	}
	if err := m.DB.QueryRow(ctx, `SELECT tags FROM environments WHERE id=$1`, identity.ID).Scan(&tags); err != nil || len(tags) != 1 || tags[0] != "production" {
		t.Fatalf("approved server tags %v %v", tags, err)
	}
	p, err = m.start(ctx, identity.ID, agentprotocol.Task{Kind: "compose", Action: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	p.cancel()

	// A key for one named server enrols only that name, and checks the key
	// before signing anything.
	request(t, mux, "POST", "/api/agent-keys", map[string]any{"name": "one", "days": 1, "maxUses": 0, "serverName": "db-01"}, "admin", 400)
	raw = request(t, mux, "POST", "/api/agent-keys", map[string]any{"name": "one", "days": 1, "maxUses": 1, "serverName": "db-01", "serverKind": "docker"}, "admin", 201)
	json.Unmarshal(raw, &out)
	csr, _ := newCSR(t)
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: out["key"], Name: "db-02", CSR: csr}, "", 403)
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: out["key"], Name: "db-01", CSR: csr, Kind: "kubernetes"}, "", 403)
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: strings.Repeat("A", 43), Name: "db-01", CSR: "not a csr"}, "", 401)
	enroll(t, mux, out["key"], "db-01")
}

// TestSignedTasksAndTrust: every task a poll delivers is signed for that
// agent with the key enrolment, renewal and the trust operation hand out.
func TestSignedTasksAndTrust(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	identity, private := enroll(t, mux, token, "signed-tasks")
	pub, _ := base64.StdEncoding.DecodeString(identity.TaskKey)
	if identity.TaskKey != m.TaskKey() || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("task key %q", identity.TaskKey)
	}
	var trust agentprotocol.Identity
	json.Unmarshal(signed(t, mux, identity, private, "trust", struct{}{}, 200), &trust)
	if trust.TaskKey != identity.TaskKey || trust.ID != identity.ID {
		t.Fatalf("trust %+v", trust)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := m.start(ctx, identity.ID, agentprotocol.Task{Kind: "stats"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.cancel()
	var task agentprotocol.Task
	json.Unmarshal(signed(t, mux, identity, private, "poll", nil, 200), &task)
	if err := agentprotocol.VerifyTask(identity.ID, task, ed25519.PublicKey(pub), time.Now()); err != nil {
		t.Fatalf("delivered task: %v", err)
	}
	if err := agentprotocol.VerifyTask("another-agent", task, ed25519.PublicKey(pub), time.Now()); err == nil {
		t.Fatal("task verifies for another agent")
	}
	// Requiring mutual TLS refuses requests without the client certificate
	// once it has been seen, and only then.
	request(t, mux, "PUT", "/api/agents/"+identity.ID, map[string]any{"name": "signed-tasks", "requireMtls": true}, "admin", 200)
	signed(t, mux, identity, private, "lease", map[string]string{"ID": "missing"}, 410)
	if _, err := m.DB.Exec(ctx, `UPDATE agents SET mtls_seen=now() WHERE id=$1`, identity.ID); err != nil {
		t.Fatal(err)
	}
	signed(t, mux, identity, private, "lease", map[string]string{"ID": "missing"}, 401)
	request(t, mux, "PUT", "/api/agents/"+identity.ID, map[string]any{"name": "signed-tasks", "requireMtls": false}, "admin", 200)
	signed(t, mux, identity, private, "lease", map[string]string{"ID": "missing"}, 410)
	// The key survives a restart.
	vault, _ := platform.NewVault(bytes.Repeat([]byte{3}, 32))
	again, err := New(context.Background(), m.DB, vault)
	if err != nil || again.TaskKey() != m.TaskKey() {
		t.Fatalf("task key changed on restart: %v", err)
	}
}

// TestUptimeKeyEnablesVantage: only keys with the uptime capability call
// the vantage hook, once per enrolment, inside the enrolment.
func TestUptimeKeyEnablesVantage(t *testing.T) {
	m, mux := fixture(t)
	var enabled []string
	m.EnableVantage = func(_ context.Context, _ pgx.Tx, id string) error {
		enabled = append(enabled, id)
		return nil
	}
	_, plain := key(t, mux, 0)
	enroll(t, mux, plain, "no-uptime")
	raw := request(t, mux, "POST", "/api/agent-keys", map[string]any{"name": "probes", "days": 1, "maxUses": 1, "uptime": true}, "admin", 201)
	var out map[string]string
	json.Unmarshal(raw, &out)
	identity, _ := enroll(t, mux, out["key"], "probe-1")
	if len(enabled) != 1 || enabled[0] != identity.ID {
		t.Fatalf("vantage hook calls %v", enabled)
	}
	if listed := request(t, mux, "GET", "/api/agent-keys", nil, "admin", 200); !bytes.Contains(listed, []byte(`"uptime":true`)) {
		t.Fatalf("keys %s", listed)
	}
}

// TestEnrollmentRateLimit refuses a burst of enrolments from one address.
func TestEnrollmentRateLimit(t *testing.T) {
	l := newLimiter(3, time.Minute)
	now := time.Now()
	for i := 0; i < 3; i++ {
		if !l.allow("10.0.0.1", now) {
			t.Fatal("refused within the limit")
		}
	}
	if l.allow("10.0.0.1", now) || !l.allow("10.0.0.2", now) {
		t.Fatal("limit is not per address")
	}
	if !l.allow("10.0.0.1", now.Add(2*time.Minute)) {
		t.Fatal("window did not pass")
	}
}

func TestComposeDelegatesAndPreservesRemoteFailure(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	identity, private := enroll(t, mux, token, "compose")
	stack := &stacks.Module{Environments: &environments.Module{AgentCompose: m.Compose}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var output bytes.Buffer
	done := make(chan error, 1)
	definition := "services:\n  app:\n    image: nginx:alpine\n"
	go func() {
		done <- stack.ExecuteDefinition(ctx, "deploy", "demo", definition, environments.Environment{Endpoint: "agent://" + identity.ID}, nil, &output)
	}()
	var task agentprotocol.Task
	json.Unmarshal(signed(t, mux, identity, private, "poll", nil, 200), &task)
	if task.Kind != "compose" || task.Definition != definition || task.Project != "demo" || task.Action != "deploy" {
		t.Fatal("lost Compose snapshot", task)
	}
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: task.ID, Status: 200, Body: []byte("pulling image\n")}, 200)
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: task.ID, Sequence: 1, Done: true, Error: "Compose deploy failed"}, 200)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "Compose deploy failed") {
		t.Fatal("lost remote failure", err)
	}
	if output.String() != "pulling image\n" {
		t.Fatal("lost progress", output.String())
	}
}
