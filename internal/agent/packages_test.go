package agent

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestPackages sends only package database files from -host-root, and never
// follows links out of it.
func TestPackages(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0700)
		os.WriteFile(filepath.Join(root, name), []byte(content), 0600)
	}
	write("etc/os-release", "ID=debian\n")
	write("var/lib/dpkg/status", "Package: bash\nVersion: 5.2\n\n")
	write("var/lib/dpkg/status.d/app", "Package: app\nVersion: 1\n\n")
	write("etc/shadow", "secret")
	os.WriteFile(filepath.Join(outside, "installed"), []byte("outside"), 0600)
	os.MkdirAll(filepath.Join(root, "lib/apk/db"), 0700)
	if err := os.Symlink(filepath.Join(outside, "installed"), filepath.Join(root, "lib/apk/db/installed")); err != nil {
		t.Log("no symbolic links here: ", err)
	}
	c := &Client{config: Config{HostRoot: root}}
	var out bytes.Buffer
	if err := c.packages(&out); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	tr := tar.NewReader(&out)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		files[h.Name] = string(b)
	}
	names := []string{}
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"etc/os-release", "var/lib/dpkg/status", "var/lib/dpkg/status.d/app"}) || !strings.Contains(files["var/lib/dpkg/status"], "bash") {
		t.Fatalf("archive %v", names)
	}
	if err := (&Client{}).packages(&out); err == nil || !strings.Contains(err.Error(), "-host-root") {
		t.Fatalf("without -host-root: %v", err)
	}
}
