package flows

import (
	"bytes"
	"context"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestBinaryDataMovesToANewMasterKey: stored files are readable at every
// point of a replacement and of the way back, the old key opens none
// afterwards, and one that is damaged keeps nothing back.
func TestBinaryDataMovesToANewMasterKey(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "flows_rekey_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `CREATE TABLE flow_runs(job_id uuid PRIMARY KEY);`+schemaBinary); err != nil {
		t.Fatal(err)
	}
	first, second := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	vault, _ := platform.NewVault(first)
	m := &Module{DB: db, Vault: vault, BinaryDir: t.TempDir(), testSettings: &Settings{}}
	set := func(k platform.Keys) {
		t.Helper()
		if err := vault.SetKeys(k); err != nil {
			t.Fatal(err)
		}
	}
	const ws = "00000000-0000-4000-8000-000000000001"
	files := map[string][]byte{"empty": {}, "small": []byte("hello"), "large": bytes.Repeat([]byte("0123456789abcdef"), 20000), "exact": make([]byte, binChunk*2)}
	refs := map[string]BinaryRef{}
	write := func(name string) {
		t.Helper()
		ref, err := m.writeBinary(ctx, ws, "", nil, bytes.NewReader(files[name]), name, "text/plain")
		if err != nil {
			t.Fatal(err)
		}
		refs[name] = ref
	}
	readable := func(when string) {
		t.Helper()
		for name, ref := range refs {
			if b, _, err := m.readBinary(ctx, ref, ws, 1<<30); err != nil || !bytes.Equal(b, files[name]) {
				t.Fatalf("%s: %s does not read: %v", when, name, err)
			}
		}
	}
	rekey := func(dry bool, want int) {
		t.Helper()
		if n, err := m.RekeyBinary(ctx, dry); err != nil || n != want {
			t.Fatalf("left %d, not %d: %v", n, want, err)
		}
	}
	stored := func() (out []string) {
		_ = filepath.WalkDir(m.BinaryDir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				out = append(out, p)
			}
			return nil
		})
		return out
	}
	for name := range files {
		write(name)
	}
	running := platform.Keys{Master: second, Data: first, Partner: first}
	set(running)
	readable("started")
	// New content is under the new key, and the same content is found.
	files["later"] = []byte("written while it runs")
	write("later")
	write("small")
	rekey(true, 4)
	rekey(false, 0)
	rekey(true, 0)
	readable("moved")
	if n := len(stored()); n != 5 {
		t.Fatalf("%d stored files", n)
	}
	// And back.
	set(platform.Keys{Master: first, Data: first, Partner: second})
	readable("going back")
	rekey(false, 0)
	set(platform.Keys{Master: first, Data: first})
	readable("back")

	// One damaged file does not stop a replacement, and stays damaged.
	f, err := m.binaryFile(ctx, refs["exact"].ID, ws)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(localBackend{dir: m.BinaryDir}.path(f.blob), []byte("WMIB\x01 not any more"), 0600); err != nil {
		t.Fatal(err)
	}
	set(running)
	rekey(false, 0)
	rekey(true, 0)
	set(platform.Keys{Master: second, Data: first, Retired: [][]byte{first}})
	if _, _, err = m.readBinary(ctx, refs["exact"], ws, 1<<30); err == nil {
		t.Fatal("a damaged file reads")
	}
	delete(refs, "exact")
	readable("committed")
	// Whoever has the old key and the disk reads nothing.
	old, _ := platform.NewVault(first)
	for _, p := range stored() {
		r, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		d, err := newDecReader(r, old.Derive(binDataPurpose))
		if err == nil {
			if _, err = d.Read(make([]byte, 16)); err == nil {
				t.Fatal("a stored file opens with the old key")
			}
		}
		r.Close()
	}
}
