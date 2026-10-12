package s3_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"wemanageit/internal/s3"
	"wemanageit/internal/s3/s3test"
)

// TestClient stores, reads and removes objects on a real S3 server: rclone
// serve s3 (WMI_TEST_RCLONE), which checks AWS Signature Version 4.
func TestClient(t *testing.T) {
	rclone := os.Getenv("WMI_TEST_RCLONE")
	if rclone == "" {
		t.Skip("set WMI_TEST_RCLONE to an rclone executable")
	}
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "caches"), 0o755)
	endpoint := s3test.Serve(t, rclone, root, "wmi-access", "wmi-secret-key")
	ctx := context.Background()
	c := &s3.Client{Endpoint: endpoint, Bucket: "caches", AccessKey: "wmi-access", SecretKey: "wmi-secret-key", PathStyle: true}
	key := "team/wmi-deps/pip/key with spaces+plus.tar.gz"
	if ok, err := c.Exists(ctx, key); err != nil || ok {
		t.Fatalf("missing object: %v %v", ok, err)
	}
	body := bytes.Repeat([]byte("dependencies "), 50000)
	if err := c.Put(ctx, key, bytes.NewReader(body), int64(len(body)), "application/gzip"); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.Exists(ctx, key); err != nil || !ok {
		t.Fatalf("stored object: %v %v", ok, err)
	}
	r, err := c.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	r.Close()
	if !bytes.Equal(got, body) {
		t.Fatalf("read %d bytes, want %d", len(got), len(body))
	}
	stored, err := os.ReadFile(filepath.Join(root, "caches", filepath.FromSlash(key)))
	if err != nil || !bytes.Equal(stored, body) {
		t.Fatalf("the server stored something else: %v", err)
	}
	if err := c.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, key); !s3.NotFound(err) {
		t.Fatalf("deleted object: %v", err)
	}
	bad := *c
	bad.SecretKey = "wrong"
	if err := bad.Put(ctx, "x", strings.NewReader("x"), 1, ""); err == nil || s3.NotFound(err) {
		t.Fatalf("a wrong secret was accepted: %v", err)
	} else {
		fmt.Println("wrong secret:", err)
	}
}
