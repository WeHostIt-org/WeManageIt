package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackupS3Repositories backs up to an S3-compatible repository (rclone
// serving S3 with access keys) described by its fields: provider, endpoint,
// bucket, prefix and region, with the keys as write-only credentials.
func TestBackupS3Repositories(t *testing.T) {
	rclone := tool(t, "WMI_TEST_RCLONE", "rclone")
	f := newBackupFixture(t)
	data := filepath.Join(f.dir, "s3")
	os.MkdirAll(filepath.Join(data, "backups"), 0700)
	addr := freePort(t)
	background(t, rclone, "serve", "s3", "--addr", addr, "--auth-key", "AKIDTEST,s3-secret-key", "--force-path-style", data)
	waitTCP(t, addr)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})

	for _, bad := range []map[string]any{
		{"name": "x", "kind": "s3", "password": "p", "config": map[string]any{"provider": "aws", "bucket": "Bad_Bucket"}, "env": map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}},
		{"name": "x", "kind": "s3", "password": "p", "config": map[string]any{"provider": "minio", "bucket": "backups"}, "env": map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}},
		{"name": "x", "kind": "s3", "password": "p", "config": map[string]any{"provider": "aws", "bucket": "backups"}},
		{"name": "x", "kind": "s3", "password": "p", "config": map[string]any{"provider": "minio", "endpoint": "https://host/path", "bucket": "backups"}, "env": map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}},
		{"name": "x", "kind": "ftp", "password": "p"},
	} {
		f.call("POST", "/api/backup-repositories", bad, 400)
	}
	// AWS needs no endpoint; R2 gets the region auto.
	aws := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "aws", "kind": "s3", "password": "p",
		"config": map[string]any{"provider": "aws", "bucket": "company-backups", "prefix": "/servers/01/", "region": "eu-west-1"},
		"env":    map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}}, 200))
	var repos []struct{ ID, Kind, URL string }
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if repos[0].ID != aws || repos[0].URL != "s3:s3.amazonaws.com/company-backups/servers/01" || repos[0].Kind != "s3" {
		t.Fatalf("aws %+v", repos)
	}

	minio := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "minio", "kind": "s3", "password": "repository-password",
		"config": map[string]any{"provider": "minio", "endpoint": "http://" + addr, "bucket": "backups", "prefix": "storage-01", "region": "us-east-1"},
		"env":    map[string]string{"AWS_ACCESS_KEY_ID": "AKIDTEST", "AWS_SECRET_ACCESS_KEY": "s3-secret-key"}}, 200))
	// Editing keeps the saved keys when left empty.
	f.call("PUT", "/api/backup-repositories/"+minio, map[string]any{"name": "minio", "kind": "s3", "version": 1,
		"config": map[string]any{"provider": "minio", "endpoint": "http://" + addr, "bucket": "backups", "prefix": "storage-01", "region": "us-east-1"},
		"env":    map[string]string{"AWS_ACCESS_KEY_ID": "", "AWS_SECRET_ACCESS_KEY": ""}}, 200)
	if body := string(f.call("GET", "/api/backup-repositories", nil, 200)); strings.Contains(body, "s3-secret-key") {
		t.Fatal("credentials returned")
	}
	policy := f.policy("to-s3", []string{filepath.Join(src, "app")}, minio)
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=s3:http://" + addr + "/backups/storage-01", "RESTIC_PASSWORD=repository-password",
		"AWS_ACCESS_KEY_ID=AKIDTEST", "AWS_SECRET_ACCESS_KEY=s3-secret-key", "AWS_DEFAULT_REGION=us-east-1"}, "ls", "latest")
	if err != nil || !strings.Contains(out, "config.yml") {
		t.Fatalf("snapshot in S3: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(data, "backups", "storage-01", "config")); err != nil {
		t.Fatalf("the repository is not under the bucket's prefix: %v", err)
	}
}
