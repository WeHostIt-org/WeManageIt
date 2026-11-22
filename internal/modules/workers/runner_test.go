package workers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunnerToken(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		f := filepath.Join(dir, "token")
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return f
	}
	good := "wmw_" + strings.Repeat("a1", 24)
	if got, err := runnerToken(write(good + "\n")); err != nil || got != good {
		t.Fatalf("good token: %q %v", got, err)
	}
	for _, bad := range []string{"", "secret", "wmw_short", "wmw_" + strings.Repeat("a", 20) + " " + strings.Repeat("b", 20)} {
		if _, err := runnerToken(write(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := runnerToken(filepath.Join(dir, "missing")); err == nil {
		t.Error("accepted a missing file")
	}
}

func TestWriteTrust(t *testing.T) {
	dir := t.TempDir()
	ca := "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	for _, want := range []string{ca, ca, ""} {
		if err := writeTrust(dir, want); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(filepath.Join(dir, "ca.pem"))
		if string(got) != want {
			t.Fatalf("ca.pem %q, want %q", got, want)
		}
	}
}
