package hostinfo

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// finalPath is the path that Windows itself gives an open file or folder:
// with its long names, and without links and junctions.
func finalPath(f *os.File) (string, error) {
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
	if err != nil {
		return "", err
	}
	if p := drivePath(windows.UTF16ToString(buf[:n]) + `\`); p != "" {
		// drivePath lowers the case, which Windows ignores.
		return p, nil
	}
	return "", errors.New("the path is not on a drive")
}

// resolveIn is where the host path p leads, as a path on its own drive. A
// name that does not exist ends the walk; the rest is kept as given.
func resolveIn(r *os.Root, p string) (string, error) {
	p = path.Clean(p)
	rest := ""
	for {
		rel := strings.TrimPrefix(p, "/")
		if rel == "" {
			rel = "."
		}
		f, err := r.Open(rel)
		if err == nil {
			defer f.Close()
			final, err := finalPath(f)
			if err != nil {
				return "", err
			}
			_, on, _ := strings.Cut(strings.TrimPrefix(final, "/"), "/")
			return path.Join("/", on, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) || p == "/" {
			return "", err
		}
		// A link to nowhere is not a name that is free.
		if _, err := r.Lstat(rel); err == nil {
			return "", errors.New("a link leads nowhere")
		}
		rest = path.Join(path.Base(p), rest)
		p = path.Dir(p)
	}
}

// checkWindows is checkProtected for a drive.
func checkWindows(root, clean string) error {
	if err := CheckWindowsPath(clean); err != nil {
		return err
	}
	drive := drivePath(filepath.Clean(root) + `\`)
	system := drivePath(os.Getenv("SystemDrive") + `\`)
	if system == "" {
		system = "/c"
	}
	r, err := open(root)
	if err != nil {
		return err
	}
	defer r.Close()
	parent, err := resolveIn(r, path.Dir(clean))
	if err != nil {
		return &Error{403, "The agent cannot check where " + clean + " leads, so it does not change it"}
	}
	if err := shortName(r, clean); err != nil {
		return err
	}
	protectMu.RLock()
	defer protectMu.RUnlock()
	for _, c := range []string{clean, path.Join(parent, path.Base(clean))} {
		if s := windowsProtectedBy(path.Join(drive, c), system, protectExtra); s != "" {
			return &Error{403, clean + " is, contains or leads to " + s + ", which the agent never changes: a change there could run programs as the system"}
		}
	}
	return nil
}

// shortName refuses an old 8.3 name (PROGRA~1), which stands for another.
func shortName(r *os.Root, clean string) error {
	name := path.Base(clean)
	if !strings.Contains(name, "~") {
		return nil
	}
	if _, err := r.Lstat(strings.TrimPrefix(clean, "/")); err != nil {
		return nil
	}
	dir := strings.TrimPrefix(path.Dir(clean), "/")
	if dir == "" {
		dir = "."
	}
	f, err := r.Open(dir)
	if err != nil {
		return fileError(err)
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return fileError(err)
	}
	for _, n := range names {
		if strings.EqualFold(n, name) {
			return nil
		}
	}
	return &Error{400, name + " is a short name for another; use the full one"}
}
