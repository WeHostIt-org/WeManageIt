package iac

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadReadme(t *testing.T) {
	write := func(files map[string]string) string {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		for name, body := range files {
			tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o644})
			tw.Write([]byte(body))
		}
		tw.Close()
		path := filepath.Join(t.TempDir(), "src.tar")
		os.WriteFile(path, b.Bytes(), 0o600)
		return path
	}
	// README.md of the project's folder wins over README, and other folders
	// are never read.
	src := write(map[string]string{
		"work/network/README":           "plain",
		"work/network/README.md":        "# Network",
		"work/network/sub/README.md":    "deeper",
		"work/README.md":                "top",
		"work/network/policy/README.md": "policy",
	})
	got, cut, err := readReadme(src, "network")
	if err != nil || got != "# Network" || cut {
		t.Fatalf("%q %v %v", got, cut, err)
	}
	if got, _, _ := readReadme(src, "."); got != "top" {
		t.Fatalf("root: %q", got)
	}
	if got, _, _ := readReadme(src, "none"); got != "" {
		t.Fatalf("missing: %q", got)
	}
	// Longer than the limit: cut on a character boundary.
	long := strings.Repeat("é", maxReadme)
	got, cut, err = readReadme(write(map[string]string{"work/README.md": long}), "")
	if err != nil || !cut || len(got) > maxReadme || !strings.HasPrefix(long, got) {
		t.Fatalf("cut %v len %d %v", cut, len(got), err)
	}
}
