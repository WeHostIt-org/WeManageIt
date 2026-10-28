package treesync

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func archive(t *testing.T, files map[string]string) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for name, body := range files {
		_ = w.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = w.Write([]byte(body))
	}
	_ = w.Close()
	return bytes.NewReader(buf.Bytes())
}

// TestSyncInPlace writes a commit into a directory a Stack already runs
// in: tracked files are rewritten in place, everything else stays, and a
// conflict stops it before anything is written.
func TestSyncInPlace(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		_ = os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0750)
		_ = os.WriteFile(filepath.Join(dir, name), []byte(body), 0640)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "<missing>"
		}
		return string(b)
	}
	// What Komodo left: its checkout, the data its containers made, and the
	// environment it wrote.
	write("app/compose.yaml", "old compose")
	write("app/data/db.sqlite", "precious")
	write("app/.env", "PASSWORD=secret")
	write("app/conf/site.conf", "old conf")
	before, _ := os.Stat(filepath.Join(dir, "app/conf/site.conf"))
	tree, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	r, err := SyncInPlace(tree, ".wmi-project.json", "c1", archive(t, map[string]string{"app/compose.yaml": "new compose", "app/conf/site.conf": "new conf", "README.md": "readme"}))
	if err != nil {
		t.Fatal(err)
	}
	if !r.Created || r.Files != 3 {
		t.Fatalf("result %+v", r)
	}
	if read("app/compose.yaml") != "new compose" || read("app/conf/site.conf") != "new conf" || read("app/data/db.sqlite") != "precious" || read("app/.env") != "PASSWORD=secret" {
		t.Fatal("tracked files not updated, or untracked files changed")
	}
	// In place: a container bind-mounting the file sees the new content.
	after, _ := os.Stat(filepath.Join(dir, "app/conf/site.conf"))
	if !os.SameFile(before, after) {
		t.Fatal("a tracked file was replaced instead of rewritten")
	}
	// The next commit drops README.md: only files a previous commit wrote go.
	write("notes.txt", "mine")
	r, err = SyncInPlace(tree, ".wmi-project.json", "c2", archive(t, map[string]string{"app/compose.yaml": "newer", "app/conf/site.conf": "new conf"}))
	if err != nil || r.Removed != 1 || read("README.md") != "<missing>" || read("notes.txt") != "mine" || read("app/data/db.sqlite") != "precious" {
		t.Fatalf("second sync %+v %v", r, err)
	}
	// A tracked file where the directory holds a directory stops the sync
	// before it writes anything.
	_, err = SyncInPlace(tree, ".wmi-project.json", "c3", archive(t, map[string]string{"app/compose.yaml": "c3", "app/data": "a file now"}))
	if err == nil || !strings.Contains(err.Error(), "app/data is a directory") {
		t.Fatalf("conflict: %v", err)
	}
	if read("app/compose.yaml") != "newer" || read("app/data/db.sqlite") != "precious" {
		t.Fatal("a refused sync changed files")
	}
	// A path through a file stops it too.
	_, err = SyncInPlace(tree, ".wmi-project.json", "c4", archive(t, map[string]string{"notes.txt/inner": "x"}))
	if err == nil || !strings.Contains(err.Error(), "notes.txt is a file") {
		t.Fatalf("path through a file: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".wmi-staging") {
			t.Fatalf("staging left behind: %v", entries)
		}
	}
}
