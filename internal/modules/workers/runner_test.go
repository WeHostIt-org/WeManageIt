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
	// A missing file (an install from before the runner) gets a new token,
	// which later reads return unchanged.
	missing := filepath.Join(dir, "missing")
	made, err := runnerToken(missing)
	if err != nil || !strings.HasPrefix(made, "wmw_") || len(made) != 52 {
		t.Fatalf("new token: %q %v", made, err)
	}
	if again, err := runnerToken(missing); err != nil || again != made {
		t.Fatalf("token changed: %q %v", again, err)
	}
	if fi, err := os.Stat(missing); err != nil || (os.PathSeparator == '/' && fi.Mode().Perm() != 0o600) {
		t.Fatalf("token file mode: %v %v", fi, err)
	}
	// A directory that is not there is an error, not a token.
	if _, err := runnerToken(filepath.Join(dir, "none", "token")); err == nil {
		t.Error("made a token without a directory")
	}
}

// The reserved group refuses init and periodic scripts, which would run
// outside the runner's sandbox; other groups keep them.
func TestRunnerGroupRefusesScripts(t *testing.T) {
	for _, g := range []Group{
		{Name: RunnerGroup, Tags: []string{"wmi-runner"}, InitScript: "apk add jq"},
		{Name: RunnerGroup, Tags: []string{"wmi-runner"}, PeriodicScript: "true", PeriodicMinutes: 5},
	} {
		if err := g.validate(); err == nil || !strings.Contains(err.Error(), "outside its sandbox") {
			t.Errorf("%+v: %v", g, err)
		}
	}
	plain := Group{Name: RunnerGroup, Tags: []string{"wmi-runner"}}
	if err := plain.validate(); err != nil {
		t.Errorf("runner group without scripts: %v", err)
	}
	other := Group{Name: "build", Tags: []string{"build"}, InitScript: "apk add jq"}
	if err := other.validate(); err != nil {
		t.Errorf("other group: %v", err)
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
