package agents

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// perfLayer is a performance layer on a fake Valkey.
func perfLayer(t *testing.T) (*perfcache.Layer, *valkeytest.Server) {
	t.Helper()
	srv := valkeytest.Start(t, "secret")
	client := valkey.New(valkey.Options{Address: srv.Addr, Password: "secret", Timeout: time.Second})
	t.Cleanup(func() { client.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	settings := perfcache.Defaults()
	return &perfcache.Layer{Prefix: "wmi:agents:", Cache: client, Data: client, Seal: vault.SealFor, Open: vault.OpenFor,
		KeyMAC: vault.Derive("perfcache.keys"), Settings: func() perfcache.Settings { return settings }}, srv
}

// TestSeenBatching keeps repeated agent requests' last-seen times in
// Valkey and writes them in a batch; a revoked agent is never written back
// to seen, a request that reports something new is written at once, and
// with Valkey gone every request is written directly again.
func TestSeenBatching(t *testing.T) {
	m, mux := fixture(t)
	layer, srv := perfLayer(t)
	m.Perf = layer
	ctx := context.Background()
	_, token := key(t, mux, 3)
	one, priv := enroll(t, mux, token, "one")
	two, priv2 := enroll(t, mux, token, "two")
	lastSeen := func(id string) time.Time {
		t.Helper()
		var at time.Time
		if err := m.DB.QueryRow(ctx, `SELECT last_seen FROM agents WHERE id=$1`, id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	// The first request writes the row, as without batching.
	signed(t, mux, one, priv, "lease", map[string]string{"ID": "missing"}, 410)
	first := lastSeen(one.ID)
	time.Sleep(20 * time.Millisecond)
	// The next one only reaches Valkey.
	signed(t, mux, one, priv, "lease", map[string]string{"ID": "missing"}, 410)
	if !lastSeen(one.ID).Equal(first) {
		t.Fatal("a request that reported nothing new wrote the agents table")
	}
	kept := layer.LastSeen(ctx, 1, []string{one.ID})[one.ID]
	if !kept.After(first) {
		t.Fatalf("Valkey keeps %v, want after %v", kept, first)
	}
	if n, err := layer.FlushSeen(ctx, m.WriteSeen); err != nil || n != 1 {
		t.Fatalf("flush: %d %v", n, err)
	}
	if got := lastSeen(one.ID); got.Before(kept.Add(-time.Millisecond)) {
		t.Fatalf("flushed %v, want %v", got, kept)
	}

	// A request that reports something new (another version) is written
	// at once.
	before := lastSeen(two.ID)
	signed(t, mux, two, priv2, "lease", map[string]string{"ID": "missing"}, 410)
	time.Sleep(20 * time.Millisecond)
	r := signedWith(t, mux, two, priv2, map[string]string{"X-WMI-Agent-Version": "9.9.9"})
	if r != 410 {
		t.Fatalf("lease: %d", r)
	}
	var version string
	m.DB.QueryRow(ctx, `SELECT version FROM agents WHERE id=$1`, two.ID).Scan(&version)
	if version != "9.9.9" || !lastSeen(two.ID).After(before) {
		t.Fatalf("a changed report was not written at once (version %q)", version)
	}

	// Revoked after its time was kept: the batch does not bring it back.
	signed(t, mux, one, priv, "lease", map[string]string{"ID": "missing"}, 410)
	request(t, mux, "POST", "/api/agents/"+one.ID+"/revoke", nil, "admin", 200)
	revokedAt := lastSeen(one.ID)
	layer.FlushSeen(ctx, m.WriteSeen)
	if !lastSeen(one.ID).Equal(revokedAt) {
		t.Fatal("a batched time was written to a revoked agent")
	}
	signed(t, mux, one, priv, "lease", map[string]string{"ID": "missing"}, 401)

	// Another tenant's batch does not touch this agent.
	layer.Seen(ctx, 7, two.ID, time.Now())
	at := lastSeen(two.ID)
	layer.FlushSeen(ctx, m.WriteSeen)
	if !lastSeen(two.ID).Equal(at) {
		t.Fatal("a batch for another tenant wrote this tenant's agent")
	}

	// Valkey gone: every request writes the row again.
	srv.Close()
	at = lastSeen(two.ID)
	time.Sleep(20 * time.Millisecond)
	signedWith(t, mux, two, priv2, map[string]string{"X-WMI-Agent-Version": "9.9.9"})
	if !lastSeen(two.ID).After(at) {
		t.Fatal("with Valkey down a request was not written directly")
	}
}

// signedWith sends a signed lease with extra headers and returns its status.
func signedWith(t *testing.T, mux http.Handler, identity agentprotocol.Identity, key ed25519.PrivateKey, headers map[string]string) int {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"ID": "missing"})
	r := httptest.NewRequest("POST", "/agent/v1/lease", bytes.NewReader(body))
	agentprotocol.Sign(r, body, identity.Certificate, key)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w.Code
}
