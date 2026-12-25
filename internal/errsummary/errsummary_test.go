package errsummary

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestExplain(t *testing.T) {
	for text, code := range map[string]string{
		"open /srv/data/app.db: permission denied":                                              "permission-denied",
		"PUT https://s3.example.com/b: AccessDenied: Access Denied.":                            "permission-denied",
		"git@git.example.com: Permission denied (publickey).":                                   "authentication-failed",
		"fatal: Authentication failed for 'https://git.example.com/a/b.git/'":                   "authentication-failed",
		"Fatal: wrong password or no key found":                                                 "authentication-failed",
		"FATAL: password authentication failed for user \"app\"":                                "authentication-failed",
		"the API answered with status 401":                                                      "authentication-failed",
		"unable to create lock in backend: repository is already locked by PID 7 on storage-01": "repository-locked",
		"fatal: Unable to create '/srv/app/.git/index.lock': File exists.":                      "repository-locked",
		"dial tcp 192.0.2.10:443: connect: connection refused":                                  "network-unreachable",
		"dial tcp 192.0.2.10:443: connect: network is unreachable":                              "network-unreachable",
		"dial tcp 192.0.2.10:443: i/o timeout":                                                  "network-unreachable",
		"dial tcp: lookup db.example.com: no such host":                                         "name-not-found",
		"tls: failed to verify certificate: x509: certificate signed by unknown authority":      "certificate",
		"write /srv/backups/x: no space left on device":                                         "no-space",
		"Get \"https://api.example.com\": context deadline exceeded":                            "timeout",
		strings.Repeat("noise ", 9000) + "permission denied":                                    "permission-denied",
		"exit status 1":       "",
		"Port 4010 is in use": "",
		"3 rows, 401 bytes":   "",
		"":                    "",
	} {
		got := ""
		if e := Explain(text); e != nil {
			got = e.Code
			if e.Summary == "" || e.Fix == "" {
				t.Errorf("%s has no summary or fix", e.Code)
			}
		}
		if got != code {
			t.Errorf("%.80q: got %q, want %q", text, got, code)
		}
	}
}

func TestLockAge(t *testing.T) {
	e := Explain("repository is already locked by PID 7 on storage-01\nlock was created at 2026-01-02 03:04:05 (26m51.458s ago)")
	if e == nil || !strings.HasSuffix(e.Summary, "The lock was made 26 minutes ago.") {
		t.Fatalf("%+v", e)
	}
	for d, want := range map[time.Duration]string{
		300 * time.Millisecond: "less than a second", 1500 * time.Millisecond: "1 second", 90 * time.Second: "1 minute",
		30 * time.Hour: "30 hours", 72*time.Hour + time.Second: "3 days",
	} {
		if got := Age(d); got != want {
			t.Errorf("%s: got %q, want %q", d, got, want)
		}
	}
}

// TestGuide: every explanation has its heading in the guide.
func TestGuide(t *testing.T) {
	guide, err := os.ReadFile("../../docs/COMMON-ERRORS.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rules {
		if !strings.Contains(string(guide), "\n## "+r.Section+"\n") {
			t.Errorf("docs/COMMON-ERRORS.md has no heading %q", r.Section)
		}
	}
}
