package backuppolicies

import (
	"strings"
	"testing"

	"wemanageit/internal/edition"
)

// TestBackupEditionLimits: WeRecoverIt has no backup gate, since nothing it
// runs consults it, and repositories keep the shared values they use but
// take no new ones. The full edition keeps both.
func TestBackupEditionLimits(t *testing.T) {
	defer edition.SetRunning(edition.Edition{})
	edition.SetRunning(edition.MustGet(edition.Backup))
	backup := &Module{Serves: edition.MustGet(edition.Backup).Has}
	if backup.GateIncluded() || backup.sharedIncluded() {
		t.Fatal("WeRecoverIt includes the gate or shared values")
	}
	if !strings.Contains(gateNotIncluded(), "WeRecoverIt") || !strings.Contains(repositoryRemoved("browse it"), "removed from WeRecoverIt") {
		t.Fatalf("messages do not name WeRecoverIt: %q", gateNotIncluded())
	}
	full := &Module{}
	if !full.GateIncluded() || !full.sharedIncluded() {
		t.Fatal("the full edition leaves out the gate or shared values")
	}
	secure := &Module{Serves: edition.MustGet(edition.Vulnerabilities).Has}
	if !secure.GateIncluded() {
		t.Fatal("vulnerability fixes consult the gate")
	}
	saved := map[string]string{"AWS_SECRET_ACCESS_KEY": "S3_SECRET"}
	for _, c := range []struct {
		in RepositoryInput
		ok bool
	}{
		{RepositoryInput{Password: "typed"}, true},
		{RepositoryInput{PasswordSecret: "BACKUP_PASSWORD"}, true},
		{RepositoryInput{PasswordSecret: "OTHER"}, false},
		{RepositoryInput{SharedEnv: map[string]string{"AWS_SECRET_ACCESS_KEY": "S3_SECRET"}}, true},
		{RepositoryInput{SharedEnv: map[string]string{"AWS_SECRET_ACCESS_KEY": "ANOTHER"}}, false},
		{RepositoryInput{SharedEnv: map[string]string{"AWS_ACCESS_KEY_ID": "S3_KEY"}}, false},
	} {
		err := sharedAllowed("BACKUP_PASSWORD", saved, c.in)
		if (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.in, err)
		}
	}
	if err := sharedAllowed("", nil, RepositoryInput{PasswordSecret: "NEW"}); err == nil || !strings.Contains(err.Error(), "not included in WeRecoverIt") {
		t.Fatalf("a new repository took a shared value: %v", err)
	}
}
