// Package s3test runs a real S3-compatible server for tests.
package s3test

import (
	"io"
	"net"
	"os/exec"
	"testing"
	"time"
)

// Serve starts rclone's S3 server on a directory and returns its endpoint.
// Buckets are directories under root; requests must be signed with the
// access and secret key (AWS Signature Version 4).
func Serve(t testing.TB, rclone, root, access, secret string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command(rclone, "serve", "s3", "--auth-key", access+","+secret, "--addr", addr, "--force-path-style=true", root)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return "http://" + addr
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("rclone serve s3 did not start")
	return ""
}
