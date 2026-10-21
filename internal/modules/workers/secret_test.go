package workers

import (
	"strings"
	"testing"
)

func TestWorkerSecretIssueAndVerify(t *testing.T) {
	secret, hash, err := newWorkerSecret()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, "wms_") || len(secret) != 4+64 {
		t.Fatalf("secret %q", secret)
	}
	if hash == secret || hash != digest(secret) || strings.Contains(hash, secret[4:]) {
		t.Fatalf("Core must keep only the digest: %q", hash)
	}
	if !secretMatches(hash, secret) {
		t.Fatal("the issued secret must match")
	}
	other, _, _ := newWorkerSecret()
	if other == secret {
		t.Fatal("secrets must be random")
	}
	for _, bad := range []string{"", other, secret + "x", hash, strings.ToUpper(secret)} {
		if secretMatches(hash, bad) {
			t.Errorf("%q matched", bad)
		}
	}
	// A worker with no secret issued yet matches nothing, not even "".
	if secretMatches("", "") || secretMatches("", secret) || secretMatches("", digest("")) {
		t.Fatal("an empty digest must match nothing")
	}
}

func TestWorkerSecretTwoStages(t *testing.T) {
	secret, hash, _ := newWorkerSecret()
	other, _, _ := newWorkerSecret()
	steps := []struct {
		name      string
		hash      string
		confirmed bool
		presented string
		want      secretStep
	}{
		{"new worker", "", false, "", secretIssue},
		{"new worker with a stale secret", "", false, other, secretIssue},
		{"old binary while pending", hash, false, "", secretIssue},
		{"lost response: a stale secret while pending", hash, false, other, secretIssue},
		{"echo of the pending secret", hash, false, secret, secretConfirm},
		{"confirmed secret", hash, true, secret, secretKeep},
		{"confirmed, none sent", hash, true, "", secretRefuse},
		{"confirmed, wrong one sent", hash, true, other, secretRefuse},
	}
	for _, s := range steps {
		if got := heartbeatSecret(s.hash, s.confirmed, s.presented); got != s.want {
			t.Errorf("%s: %v, want %v", s.name, got, s.want)
		}
	}
	requests := []struct {
		name             string
		hash             string
		confirmed        bool
		presented        string
		allowed, confirm bool
	}{
		{"legacy worker, no secret", "", false, "", true, false},
		{"pending, none sent (old binary)", hash, false, "", true, false},
		{"pending, wrong one sent", hash, false, other, true, false},
		{"pending, echoed", hash, false, secret, true, true},
		{"confirmed, sent", hash, true, secret, true, false},
		{"confirmed, none sent", hash, true, "", false, false},
		{"confirmed, wrong one sent", hash, true, other, false, false},
	}
	for _, s := range requests {
		allowed, confirm := requestSecret(s.hash, s.confirmed, s.presented)
		if allowed != s.allowed || confirm != s.confirm {
			t.Errorf("%s: allowed %v confirm %v", s.name, allowed, confirm)
		}
	}
}
