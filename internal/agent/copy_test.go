package agent

import (
	"slices"
	"strings"
	"testing"
)

func TestCopyEnv(t *testing.T) {
	target := []string{"PATH=/bin", "RESTIC_REPOSITORY=s3:target", "RESTIC_PASSWORD=t", "AWS_ACCESS_KEY_ID=shared", "RESTIC_CACHE_DIR=/c", "WMI_RESTIC_LIMIT_UPLOAD=10"}
	source := []string{"PATH=/bin", "RESTIC_REPOSITORY=sftp:host:/src", "RESTIC_PASSWORD=s", "AWS_ACCESS_KEY_ID=shared", "RESTIC_CACHE_DIR=/c", "WMI_RESTIC_LIMIT_UPLOAD=20", "RCLONE_CONFIG=/r"}
	env, err := copyEnv(target, source)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RESTIC_REPOSITORY=s3:target", "RESTIC_FROM_REPOSITORY=sftp:host:/src", "RESTIC_FROM_PASSWORD=s", "RCLONE_CONFIG=/r", "WMI_RESTIC_LIMIT_UPLOAD=10"} {
		if !slices.Contains(env, want) {
			t.Fatalf("missing %s in %v", want, env)
		}
	}
	// One restic process has one value per variable.
	source[3] = "AWS_ACCESS_KEY_ID=other"
	if _, err := copyEnv(target, source); err == nil || !strings.Contains(err.Error(), "AWS_ACCESS_KEY_ID") {
		t.Fatalf("conflict %v", err)
	}
}
