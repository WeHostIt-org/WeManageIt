package agent

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/treesync"
)

type entry struct {
	name, body, link string
	mode             int64
	dir              bool
}

func archive(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	w.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": "abc"}})
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0644, Size: int64(len(e.body))}
		switch {
		case e.dir:
			h.Typeflag, h.Size, h.Mode = tar.TypeDir, 0, 0755
		case e.link != "":
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
		default:
			h.Typeflag = tar.TypeReg
			if e.mode != 0 {
				h.Mode = e.mode
			}
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(e.body))
	}
	w.Close()
	return b.Bytes()
}

// TestExtractCheckout covers the archive rules: traversal is skipped, links
// may not leave the checkout, files deleted upstream are removed on the next
// sync and files the scripts made are kept.
func TestExtractCheckout(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	_, files, err := extract(root, bytes.NewReader(archive(t,
		entry{name: "scripts/", dir: true},
		entry{name: "scripts/build.sh", body: "echo hi\n", mode: 0755},
		entry{name: "README.md", body: "readme"},
		entry{name: "old.txt", body: "old"},
		entry{name: "../escape.txt", body: "no"},
		entry{name: "/abs.txt", body: "no"},
		entry{name: manifestFile, body: "forged"},
	)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(files, ",") != "scripts/build.sh,README.md,old.txt" {
		t.Fatalf("files %v", files)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape.txt")); err == nil {
		t.Fatal("traversal escaped the checkout")
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Join(dir, "scripts", "build.sh")); info.Mode().Perm()&0100 == 0 {
			t.Fatal("executable bit lost")
		}
	}
	if _, _, err = extract(root, bytes.NewReader(archive(t, entry{name: "up", link: "../../etc"}))); err == nil || !strings.Contains(err.Error(), "outside its directory") {
		t.Fatalf("escaping link: %v", err)
	}
	if _, _, err = extract(root, bytes.NewReader(archive(t, entry{name: "abs", link: "/etc/passwd"}))); err == nil {
		t.Fatal("absolute link accepted")
	}
}

// TestCheckoutsThroughAgent syncs, updates, runs and removes a checkout on a
// real enrolled agent, with the archive downloaded from Core.
func TestCheckoutsThroughAgent(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh required")
	}
	checkouts := filepath.Join(t.TempDir(), "checkouts")
	ctx, core, client, _ := startAgent(t)
	id := client.identity.ID
	var out bytes.Buffer
	spec := agentprotocol.Checkout{Name: "tools", Repository: "ops", Commit: strings.Repeat("a", 40), Env: map[string]string{"GREETING": "hello"}}
	if err := core.Checkout(ctx, id, "run", spec, "", &out); err == nil || !strings.Contains(err.Error(), "-checkouts") {
		t.Fatalf("disabled checkouts: %v", err)
	}
	client.config.Checkouts = checkouts

	write := func(b []byte) string {
		f := filepath.Join(t.TempDir(), "archive.tar")
		os.WriteFile(f, b, 0600)
		return f
	}
	spec.OnClone = `echo "cloned $WMI_CHECKOUT at $WMI_COMMIT from $WMI_REPOSITORY, $GREETING"; mkdir -p dist; echo built > dist/app`
	spec.OnPull = `echo "pulled $WMI_COMMIT"; test -f dist/app && echo "output kept"`
	first := write(archive(t, entry{name: "build.sh", body: "echo building $1\n", mode: 0755}, entry{name: "gone.txt", body: "x"}))
	if err := core.Checkout(ctx, id, "sync", spec, first, &out); err != nil {
		t.Fatalf("clone: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"Cloned ops at aaaaaaaaaaaa", "(2 files)", "cloned tools at " + spec.Commit + " from ops, hello"} {
		if !strings.Contains(got, want) {
			t.Fatalf("clone output lacks %q:\n%s", want, got)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(checkouts, "tools", "dist", "app")); string(b) != "built\n" {
		t.Fatalf("script output file %q", b)
	}

	out.Reset()
	spec.Commit = strings.Repeat("b", 40)
	second := write(archive(t, entry{name: "build.sh", body: "echo building v2 $1\n", mode: 0755}))
	if err := core.Checkout(ctx, id, "sync", spec, second, &out); err != nil {
		t.Fatalf("pull: %v\n%s", err, out.String())
	}
	got = out.String()
	for _, want := range []string{"Updated", "from aaaaaaaaaaaa to bbbbbbbbbbbb (1 files, 1 removed)", "pulled " + spec.Commit, "output kept"} {
		if !strings.Contains(got, want) {
			t.Fatalf("pull output lacks %q:\n%s", want, got)
		}
	}
	if _, err := os.Stat(filepath.Join(checkouts, "tools", "gone.txt")); err == nil {
		t.Fatal("deleted file kept")
	}

	out.Reset()
	spec.Script = "sh build.sh release && exit 3"
	err := core.Checkout(ctx, id, "run", spec, "", &out)
	if err == nil || !strings.Contains(err.Error(), "status 3") || !strings.Contains(out.String(), "building v2 release") || !strings.Contains(out.String(), "at bbbbbbbbbbbb") {
		t.Fatalf("run: %v\n%s", err, out.String())
	}

	out.Reset()
	if err := core.Checkout(ctx, id, "remove", spec, "", &out); err != nil || !strings.Contains(out.String(), "Removed") {
		t.Fatalf("remove: %v %s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(checkouts, "tools")); err == nil {
		t.Fatal("checkout not removed")
	}
	if err := core.Checkout(ctx, id, "run", spec, "", &out); err == nil || !strings.Contains(err.Error(), "not cloned") {
		t.Fatalf("run after remove: %v", err)
	}
	spec.Name = "../etc"
	if err := core.Checkout(ctx, id, "remove", spec, "", &out); err == nil || !strings.Contains(err.Error(), "Invalid checkout") {
		t.Fatalf("invalid name: %v", err)
	}
}

// extract is the shared checkout extraction with the checkout manifest.
func extract(tree *os.Root, archive io.Reader) (manifest, []string, error) {
	return treesync.Extract(tree, archive, manifestFile)
}
