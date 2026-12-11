//go:build linux

package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"wemanageit/internal/agentprotocol"
)

// TestIDSFIFONeverBlocks: a FIFO in place of a log is neither opened for
// long nor read, so a read cannot hang, and it is never removed.
func TestIDSFIFONeverBlocks(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 10, 10, 30, 0, 0, time.UTC)
	eveDir := filepath.Join(root, filepath.FromSlash(agentprotocol.IDSSuricataLogDir))
	zeekDir := filepath.Join(root, filepath.FromSlash(agentprotocol.IDSZeekLogDir))
	for _, d := range []string{eveDir, zeekDir, filepath.Join(zeekDir, "rotated")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fifos := []string{filepath.Join(eveDir, "eve-20261210-10.json"), filepath.Join(eveDir, "eve-20261201-00.json"), filepath.Join(zeekDir, "dns.log"),
		filepath.Join(zeekDir, "rotated", "dns.2026-12-01-00-00-00.log")}
	for _, p := range fifos {
		if err := unix.Mkfifo(p, 0o644); err != nil {
			t.Skip("mkfifo:", err)
		}
		_ = os.Chtimes(p, now.Add(-72*time.Hour), now.Add(-72*time.Hour))
	}
	done := make(chan agentprotocol.IDSRead, 1)
	go func() {
		done <- readIDS(context.Background(), idsHost(root, now), agentprotocol.IDSReadRequest{Records: true,
			Cursors: map[string]string{"suricata": "eve||0|0", "zeek.dns": "zeek|dns.log|0|0"}})
	}()
	select {
	case r := <-done:
		if r.Lines != 0 || r.Pruned != 0 {
			t.Fatalf("read or removed a FIFO: %+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a FIFO blocked the read")
	}
	for _, p := range fifos {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s removed: %v", p, err)
		}
	}
}

// TestIDSPruneOnlyOwnFiles: old rotated files are removed only when they
// match the agent's own pattern; others, and names with newlines or glob
// characters, stay.
func TestIDSPruneOnlyOwnFiles(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 10, 10, 30, 0, 0, time.UTC)
	rot := filepath.Join(root, filepath.FromSlash(agentprotocol.IDSZeekLogDir), "rotated")
	if err := os.MkdirAll(rot, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := "dns.2026-12-01-00-00-00.log"
	keep := []string{"dns.2026-12-01-00-00-00.log\nx", "*.log", "passwd", "../x.log", "dns.2026-12-01-00-00-00.log.bak"}
	for _, n := range append([]string{gone}, keep...) {
		p := filepath.Join(rot, n)
		if filepath.Dir(p) != rot {
			continue
		}
		writeLines(t, p, "x")
		_ = os.Chtimes(p, now.Add(-72*time.Hour), now.Add(-72*time.Hour))
	}
	r := readIDS(context.Background(), idsHost(root, now), agentprotocol.IDSReadRequest{})
	if r.Pruned != 1 {
		t.Fatalf("pruned %d", r.Pruned)
	}
	if _, err := os.Lstat(filepath.Join(rot, gone)); err == nil {
		t.Fatal("the agent's own old file stayed")
	}
	for _, n := range keep {
		p := filepath.Join(rot, n)
		if filepath.Dir(p) != rot {
			continue
		}
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%q removed", n)
		}
	}
}
