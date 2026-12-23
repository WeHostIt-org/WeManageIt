package cli

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/appmanifest"
)

// TestCatalogFiles makes a signed catalog the way a repository's CI does,
// without an instance.
func TestCatalogFiles(t *testing.T) {
	dir := t.TempDir()
	raw, err := fs.ReadFile(appmanifest.OfficialFS(), "apps/linkding/app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "apps", "linkding")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "app.yaml"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		var out, errs bytes.Buffer
		c := &CLI{Stdout: &out, Stderr: &errs}
		err := c.catalog(context.Background(), args)
		return out.String() + errs.String(), err
	}
	if out, err := run("lint", dir); err != nil {
		t.Fatalf("lint: %v\n%s", err, out)
	}
	if out, err := run("index", dir, "--name", "Example"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	key := filepath.Join(t.TempDir(), "key")
	out, err := run("keygen", "--out", key)
	if err != nil {
		t.Fatal(err)
	}
	_, public, _ := strings.Cut(out, "Public key: ")
	public = strings.TrimSpace(public)
	private, _ := os.ReadFile(key)
	if len(private) == 0 || strings.Contains(out, strings.TrimSpace(string(private))) {
		t.Fatal("the private key was printed or not written")
	}
	if _, err := run("keygen", "--out", key); err == nil {
		t.Fatal("an existing key was replaced")
	}
	if out, err := run("sign", dir, "--key", key); err != nil {
		t.Fatalf("sign: %v\n%s", err, out)
	}
	get := func(name string, _ int64) ([]byte, error) { return os.ReadFile(filepath.Join(dir, name)) }
	index, apps, skipped, err := appmanifest.Load(get, public)
	if err != nil || index.Name != "Example" || len(apps) != 1 || len(skipped) != 0 {
		t.Fatalf("the signed catalog did not load: %v, %d apps, %v", err, len(apps), skipped)
	}
	// The serial grows with a change and only with one, so a job may
	// compare what it built.
	written := func() string {
		b, _ := os.ReadFile(filepath.Join(dir, appmanifest.IndexFile))
		return string(b)
	}
	first := written()
	if out, err := run("index", dir); err != nil || written() != first || index.Serial != 1 {
		t.Fatalf("an unchanged catalog has another index: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(app, "app.yaml"), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("index", dir); err != nil || !strings.Contains(out, "serial 2") || !strings.Contains(written(), "serial: 2") {
		t.Fatalf("a changed catalog: %v\n%s", err, out)
	}
	if _, err := run("index", dir, "--serial", "2"); err == nil {
		t.Fatal("a serial was used again")
	}
	if err := os.WriteFile(filepath.Join(app, "app.yaml"), []byte("id: linkding\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("lint", dir); err == nil {
		t.Fatalf("a broken manifest passed:\n%s", out)
	}
}
