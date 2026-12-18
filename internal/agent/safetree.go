package agent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// removeRestored removes a directory the agent restored or unpacked into.
// Restored trees hold whatever the snapshot held: read-only directories,
// symbolic links to anywhere (absolute or relative), hard links to files
// outside. So it never follows a link and never changes a file: it only
// makes the tree's own directories writable, opening each one without
// following links and only on the file system the directory itself is on,
// then removes the tree without following links either (os.RemoveAll does
// not). A directory on another file system (something mounted inside) is
// left alone and the tree is not removed: removing it would reach into
// what is mounted there.
func removeRestored(dir string) error {
	root, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !root.IsDir() {
		return errors.New(dir + " is not a directory")
	}
	dev, ok := deviceOf(root)
	var mounted error
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d == nil {
			return nil
		}
		// Links, devices, sockets and plain files are never touched: only
		// directories need to be writable for their entries to go.
		if !d.IsDir() {
			return nil
		}
		if ok {
			if info, err := os.Lstat(p); err == nil {
				if other, ok := deviceOf(info); ok && other != dev {
					mounted = errors.New(p + " is on another file system, so the restored tree was left in place")
					return filepath.SkipDir
				}
			}
		}
		_ = makeDirWritable(p, dev, ok)
		return nil
	})
	if mounted != nil {
		return mounted
	}
	return os.RemoveAll(dir)
}

// insideWithoutLinks reports whether p is root or a directory under it
// reached without passing a link: what restored data holds is never
// followed out of the tree.
func insideWithoutLinks(root, p string) bool {
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || len(rel) > 2 && rel[:3] == ".."+string(filepath.Separator) {
		return false
	}
	real, err := filepath.EvalSymlinks(p)
	return err == nil && real == filepath.Join(base, rel)
}

// restoreTestPrefix names the agent's restore test directories.
const restoreTestPrefix = "restore-test-"

// sweepRestoreTests removes restore test directories an earlier test left
// in the agent's state directory: only directories with the agent's own
// prefix, owned by the agent's user, not links, and older than minAge (a
// test running now is younger). Each goes as removeRestored removes it.
func sweepRestoreTests(stateDir string, minAge time.Duration) []string {
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		return nil
	}
	removed := []string{}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), restoreTestPrefix) || e.Type()&fs.ModeSymlink != 0 || !e.IsDir() {
			continue
		}
		p := filepath.Join(stateDir, e.Name())
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() || time.Since(info.ModTime()) < minAge || !ownedBySelf(info) {
			continue
		}
		if removeRestored(p) == nil {
			removed = append(removed, p)
		}
	}
	return removed
}
