package agents

import (
	"context"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// TestSecretRoot: Core knows where an agent keeps files with secrets, and
// does not guess for one that does not say.
func TestSecretRoot(t *testing.T) {
	m, mux := fixture(t)
	ctx := context.Background()
	_, token := key(t, mux, 1)
	identity, private := enroll(t, mux, token, "files")
	root := func(want string, refused bool) {
		t.Helper()
		got, err := m.SecretRoot(ctx, identity.ID)
		if got != want || (err != nil) != refused {
			t.Fatalf("%q, %v; want %q, refused %v", got, err, want, refused)
		}
	}
	options := func(list []string) {
		t.Helper()
		if _, err := m.DB.Exec(ctx, `UPDATE agents SET options=$2 WHERE id=$1`, identity.ID, list); err != nil {
			t.Fatal(err)
		}
	}
	// It has not said anything, and may be too old to.
	root("", true)
	options([]string{"secret-files"})
	root("", true)
	options([]string{})
	root("", false)
	report := func(dir string) {
		t.Helper()
		signed(t, mux, identity, private, "checkin", agentprotocol.Checkin{Mode: "async", Interval: 60, SecretFiles: dir}, 200)
	}
	report("/run/files")
	root("/run/files", false)
	report("relative")
	root("/run/files", false)
	report("")
	root("", false)
	// A server without an agent keeps none.
	if got, err := m.SecretRoot(ctx, "local"); got != "" || err != nil {
		t.Fatal(got, err)
	}
}
