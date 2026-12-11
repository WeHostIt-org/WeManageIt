package secanalytics

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/secretscan"
)

// The secrets below are made up for the tests; none is a real credential.

// TestSecretKeySealed keeps the fingerprint key sealed with the master key,
// and seals a key an earlier version kept in clear without changing the
// fingerprints it made.
func TestSecretKeySealed(t *testing.T) {
	f := newFixture(t)
	old := bytes.Repeat([]byte{0xab}, 32)
	raw, _ := json.Marshal(map[string]string{"key": hex.EncodeToString(old)})
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO settings(key,value) VALUES($1,$2)`, secretKeyRow, raw); err != nil {
		t.Fatal(err)
	}
	k, err := f.m.secretKey(f.ctx)
	if err != nil || !bytes.Equal(k, old) {
		t.Fatalf("migrated key %x %v", k, err)
	}
	var stored string
	if err := f.m.DB.QueryRow(f.ctx, `SELECT value::text FROM settings WHERE key=$1`, secretKeyRow).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, hex.EncodeToString(old)) || !strings.Contains(stored, `"sealed": "v2:`) {
		t.Fatal("the key is still kept in clear")
	}
	if k2, err := f.m.secretKey(f.ctx); err != nil || !bytes.Equal(k2, old) {
		t.Fatalf("sealed key reads back %v", err)
	}
	// A fresh installation makes a sealed key.
	if _, err := f.m.DB.Exec(f.ctx, `DELETE FROM settings WHERE key=$1`, secretKeyRow); err != nil {
		t.Fatal(err)
	}
	k3, err := f.m.secretKey(f.ctx)
	if err != nil || len(k3) != 32 || bytes.Equal(k3, old) {
		t.Fatalf("new key %v", err)
	}
	if err := f.m.DB.QueryRow(f.ctx, `SELECT value::text FROM settings WHERE key=$1`, secretKeyRow).Scan(&stored); err != nil || strings.Contains(stored, hex.EncodeToString(k3)) {
		t.Fatal("a new key is kept in clear")
	}
	// Without the master key there is no fingerprint key.
	vault := f.m.Vault
	f.m.Vault = nil
	if _, err := f.m.secretKey(f.ctx); err == nil {
		t.Fatal("a key without the master key")
	}
	f.m.Vault = vault
}

// TestExcerptCutsNoSecret: the excerpt is masked over the whole line before
// it is cut, so no part of a secret near the cut stays readable, and the
// fingerprint of a masked secret is not shown.
func TestExcerptCutsNoSecret(t *testing.T) {
	tokenA := "ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789"
	opaque := "Zx9Qw8Er7Ty6Ui5Op4As3Df2Gh1Jk0LzXcVbNm"
	body := strings.Repeat("a ", 40) + tokenA + strings.Repeat(" b", 60) + " key AKIAIOSFODNN7EXAMPLE " + strings.Repeat("c ", 120) + "x=" + opaque + " end [redacted:api_key:0123456789abcdef01234567]"
	ms := secretscan.Find(body)
	mk, _ := secretscan.FindMarkers(body)
	ms = append(ms, mk...)
	var first secretscan.Match
	for _, m := range ms {
		if m.Kind == secretscan.CloudKey {
			first = m
		}
	}
	got := excerptOf(body, ms, first)
	for _, part := range []string{"ghp_", "aBcDeF", "0123456789", "AKIA", "Zx9Qw8", "LzXcVbNm", "0123456789abcdef"} {
		if strings.Contains(got, part) {
			t.Fatalf("%q is in the excerpt %q", part, got)
		}
	}
	if !strings.Contains(got, "[redacted:cloud_key]") {
		t.Fatalf("excerpt %q", got)
	}
	// Each cut is on its own: a cut through a token drops it.
	long := strings.Repeat("y", 3000) + " DB_PASSWORD=hunter2hunter " + strings.Repeat("z", 3000)
	lm := secretscan.Find(long)
	if e := excerptOf(long, lm, lm[0]); strings.Contains(e, "hunter2") || len(e) > 600 {
		t.Fatalf("long line excerpt %q", e)
	}
}

// TestSecretTriageNeedsWrite: marking a finding needs write access to its
// Server besides the right.
func TestSecretTriageNeedsWrite(t *testing.T) {
	f := newFixture(t)
	var lines []LogLine
	f.fakeLogs(&lines)
	lines = append(lines, LogLine{At: f.now.Add(-time.Second), Env: f.envA, Key: "a1", Body: "aws key AKIAIOSFODNN7EXAMPLE loaded"})
	s := SecretSettings{Enabled: true, AlertsPerDay: 5}
	f.admin("PUT", "/api/secret-scanning/settings", s, &s)
	if err := f.m.ScanSecretsOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	var all []SecretFinding
	f.admin("GET", "/api/secret-scanning/findings", nil, &all)
	if len(all) != 1 {
		t.Fatalf("findings %+v", all)
	}
	path := fmt.Sprintf("/api/secret-scanning/findings/%d/status", all[0].ID)
	// reader-a1 reads web-1 and holds Security analysis, but cannot change web-1.
	f.rights["reader-a1|security.analyze"] = true
	if code, b := f.call("reader-a1", "viewer", "POST", path, SecretStatusInput{Status: "false_positive"}); code != 403 {
		t.Fatalf("triage with read access only: %d %s", code, b)
	}
	// reader-a2 may also change web-1.
	f.m.CanWrite = func(_ context.Context, user, kind, id string) bool {
		return kind == "server" && user == "reader-a2" && id == f.envA
	}
	f.rights["reader-a2|security.analyze"] = true
	if code, b := f.call("reader-a2", "viewer", "POST", path, SecretStatusInput{Status: "resolved"}); code != 200 {
		t.Fatalf("triage with write access: %d %s", code, b)
	}
}
