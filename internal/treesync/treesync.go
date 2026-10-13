// Package treesync writes a repository's tar archive into a directory and
// keeps it in step across commits: files are rewritten in place (so a file
// bind-mounted into a container sees the new content), files deleted
// upstream are removed, and files created there by scripts or containers
// are kept. A manifest in the directory records the commit and the files it
// came with. Every operation goes through os.Root, so neither ".." nor
// symbolic links can write outside the directory.
package treesync

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// Manifest records a directory's commit and the files it came with.
type Manifest struct {
	Commit string
	Files  []string
}

// Archive limits: total extracted bytes and entries.
const (
	MaxBytes   = 2 << 30
	MaxEntries = 200000
)

// Extract writes a tar archive into tree, returning the previous manifest
// (read from manifestName) and the regular files and links written.
func Extract(tree *os.Root, archive io.Reader, manifestName string) (Manifest, []string, error) {
	var old Manifest
	if raw, err := tree.ReadFile(manifestName); err == nil {
		_ = json.Unmarshal(raw, &old)
	}
	files := []string{}
	var total int64
	reader := tar.NewReader(archive)
	for entries := 0; ; entries++ {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return old, nil, fmt.Errorf("Could not read the repository archive: %w", err)
		}
		if entries > MaxEntries {
			return old, nil, errors.New("The repository has too many files")
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := path.Clean(strings.TrimPrefix(header.Name, "./"))
		if name == "." || path.IsAbs(header.Name) || name == ".." || strings.HasPrefix(name, "../") || name == manifestName {
			continue
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err = tree.MkdirAll(name, 0750); err != nil {
				return old, nil, err
			}
		case tar.TypeReg:
			total += header.Size
			if total > MaxBytes {
				return old, nil, errors.New("The repository is larger than 2 GiB")
			}
			if err = tree.MkdirAll(path.Dir(name), 0750); err != nil {
				return old, nil, err
			}
			// Replace rather than write through whatever is there now.
			if info, err := tree.Lstat(name); err == nil && !info.Mode().IsRegular() {
				_ = tree.RemoveAll(name)
			}
			mode := fs.FileMode(0640)
			if header.Mode&0111 != 0 {
				mode = 0750
			}
			f, err := tree.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return old, nil, err
			}
			_, err = io.Copy(f, io.LimitReader(reader, header.Size))
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return old, nil, err
			}
			_ = tree.Chmod(name, mode)
			files = append(files, name)
		case tar.TypeSymlink:
			target := header.Linkname
			resolved := path.Clean(path.Join(path.Dir(name), target))
			if path.IsAbs(target) || resolved == ".." || strings.HasPrefix(resolved, "../") {
				return old, nil, fmt.Errorf("The repository links %s outside its directory", name)
			}
			if err = tree.MkdirAll(path.Dir(name), 0750); err != nil {
				return old, nil, err
			}
			_ = tree.RemoveAll(name)
			if err = tree.Symlink(target, name); err != nil {
				return old, nil, err
			}
			files = append(files, name)
		}
	}
	return old, files, nil
}

// Result describes one Sync.
type Result struct {
	// Created is set when the directory did not exist before.
	Created   bool
	OldCommit string
	Files     int
	Removed   int
}

// Sync brings root/name to the archive's commit: it creates the directory
// when needed, extracts the archive, removes files the previous commit had
// and this one does not, and records the new manifest.
func Sync(root *os.Root, name, manifestName, commit string, archive io.Reader) (Result, error) {
	var r Result
	if _, err := root.Lstat(name); err != nil {
		if err = root.MkdirAll(name, 0750); err != nil {
			return r, err
		}
		r.Created = true
	}
	tree, err := root.OpenRoot(name)
	if err != nil {
		return r, err
	}
	defer tree.Close()
	old, files, err := Extract(tree, archive, manifestName)
	if err != nil {
		return r, err
	}
	for _, f := range old.Files {
		if !slices.Contains(files, f) && tree.Remove(f) == nil {
			r.Removed++
		}
	}
	state, _ := json.Marshal(Manifest{Commit: commit, Files: files})
	if err = tree.WriteFile(manifestName, state, 0640); err != nil {
		return r, err
	}
	r.OldCommit, r.Files = old.Commit, len(files)
	return r, nil
}
