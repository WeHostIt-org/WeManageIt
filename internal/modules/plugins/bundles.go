package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"wemanageit/internal/pluginkit"
)

// Each call used to write the plugin's files to a new directory, so Deno
// compiled every TypeScript file again and its cache grew with every
// call. Now a bundle is extracted once, into a directory named by the
// hash of its files and of Core's wrapper, and Deno's cache hits.

// bundleRoot is where extracted bundles live.
func (m *Module) bundleRoot() string {
	if m.BundleDir != "" {
		return m.BundleDir
	}
	return filepath.Join(os.TempDir(), "wemanageit-plugin-bundles")
}

// bundleDir returns the directory holding the bundle's files and the
// wrapper, extracting them on first use. A directory others could write
// to is never trusted: then each call gets a fresh copy, as before.
func (m *Module) bundleDir(b *pluginkit.Bundle) (string, error) {
	return m.bundleDirIn(m.bundleRoot(), b)
}

// bundleDirIn is bundleDir under another root, such as the one runs as
// nobody use (runtime_sandbox.go).
func (m *Module) bundleDirIn(root string, b *pluginkit.Bundle) (string, error) {
	h := sha256.New()
	io.WriteString(h, wrapper)
	names := make([]string, 0, len(b.Files))
	for name := range b.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(h, "\x00%s\x00%d\x00", name, len(b.Files[name]))
		h.Write(b.Files[name])
	}
	sum := hex.EncodeToString(h.Sum(nil))[:40]
	if err := os.MkdirAll(root, 0o700); err != nil || !private(root) {
		return m.extractOnce(b)
	}
	dir := filepath.Join(root, sum)
	// The wrapper is written last, so its presence means the copy is
	// complete.
	if _, err := os.Stat(filepath.Join(dir, wrapperFile)); err == nil {
		now := time.Now()
		_ = os.Chtimes(dir, now, now)
		return dir, nil
	}
	tmp, err := os.MkdirTemp(root, ".extract-*")
	if err != nil {
		return "", err
	}
	if err = extract(tmp, b); err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	if err = os.Rename(tmp, dir); err != nil {
		// Another call extracted it first.
		os.RemoveAll(tmp)
		if _, statErr := os.Stat(filepath.Join(dir, wrapperFile)); statErr != nil {
			return "", err
		}
	}
	return dir, nil
}

// extractOnce is the fallback: a directory for one call, removed when
// the process's temporary files are.
func (m *Module) extractOnce(b *pluginkit.Bundle) (string, error) {
	dir, err := os.MkdirTemp("", "wmi-plugin-code-*")
	if err != nil {
		return "", err
	}
	time.AfterFunc(time.Hour, func() { os.RemoveAll(dir) })
	return dir, extract(dir, b)
}

func extract(dir string, b *pluginkit.Bundle) error {
	for name, body := range b.Files {
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(target, body, 0o600); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, wrapperFile), []byte(wrapper), 0o600)
}

// private says whether only Core's user can change root: on Unix it is a
// real directory without group or other write access. Windows temporary
// directories are per user.
func private(root string) bool {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode().Perm()&0o022 == 0
}

// pruneBundles removes extracted bundles no call used for a week.
func (m *Module) pruneBundles() {
	root := m.bundleRoot()
	entries, err := os.ReadDir(root)
	if err != nil || !private(root) {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && e.IsDir() && time.Since(info.ModTime()) > 7*24*time.Hour {
			os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}
