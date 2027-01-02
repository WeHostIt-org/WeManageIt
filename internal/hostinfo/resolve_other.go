//go:build !windows

package hostinfo

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

// resolveIn follows symbolic links in the host path p inside r, as the
// host would see them with r as its root: absolute targets start at r. A
// name that does not exist ends the walk; the rest is kept as given.
func resolveIn(r *os.Root, p string) (string, error) {
	pending := strings.Split(strings.TrimPrefix(path.Clean(p), "/"), "/")
	done := "/"
	for hops := 0; len(pending) > 0; {
		name := pending[0]
		pending = pending[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			done = path.Dir(done)
			continue
		}
		next := path.Join(done, name)
		info, err := r.Lstat(strings.TrimPrefix(next, "/"))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return path.Join(append([]string{next}, pending...)...), nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			done = next
			continue
		}
		if hops++; hops > 40 {
			return "", errors.New("too many links")
		}
		target, err := r.Readlink(strings.TrimPrefix(next, "/"))
		if err != nil {
			return "", err
		}
		target = filepath.ToSlash(target)
		if strings.HasPrefix(target, "/") {
			done = "/"
		}
		pending = append(strings.Split(target, "/"), pending...)
	}
	return done, nil
}

// checkWindows is for agents on Windows.
func checkWindows(string, string) error {
	return errors.New("This computer does not run Windows")
}
