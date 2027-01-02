package hostinfo

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
)

// MaxUploadBytes bounds a file written through host management.
const MaxUploadBytes = 64 << 20

// Change describes one change to a host path. Core sends it as the JSON body
// of a signed host task; Path is the task's own path.
type Change struct {
	// Target is the new path of a rename.
	Target string `json:"target,omitempty"`
	// Mode is an octal permission (0644) for chmod, and for a new file or
	// folder. A file that is replaced keeps its mode and owner.
	Mode string `json:"mode,omitempty"`
	// Expect is the SHA-256 (hex) of the file's content when it was opened
	// for editing. A write is refused when the file has changed since.
	Expect string `json:"expect,omitempty"`
	// Create refuses to write over an existing file.
	Create bool `json:"create,omitempty"`
	// Overwrite lets a rename replace an existing target.
	Overwrite bool `json:"overwrite,omitempty"`
	// Recursive lets delete remove a folder with everything in it.
	Recursive bool `json:"recursive,omitempty"`
}

// Changes lists the host actions that change the server; every other host
// action only reads.
var Changes = []string{"write", "mkdir", "rename", "delete", "chmod", FolderWrite}

// IsChange reports whether action changes the server.
func IsChange(action string) bool {
	for _, a := range Changes {
		if a == action {
			return true
		}
	}
	return false
}

// HandleChange applies a change below root. src is the new content of a
// write and is ignored otherwise.
func HandleChange(root, action, p string, c Change, src io.Reader) (*Entry, error) {
	switch action {
	case "write":
		return Write(root, p, c, src)
	case FolderWrite:
		return WriteFolderFile(root, p, c, src)
	case "mkdir":
		return Mkdir(root, p, c)
	case "rename":
		return Rename(root, p, c)
	case "delete":
		return nil, Delete(root, p, c)
	case "chmod":
		return Chmod(root, p, c)
	default:
		return nil, &Error{400, "Unknown host operation"}
	}
}

// changeable resolves a path that may be changed: never the root itself, and
// never the kernel's pseudo-filesystems, where a write changes the running
// system rather than a file, nor a protected path (protect.go).
func changeable(root, p string) (string, string, error) {
	clean, rel, err := relative(p)
	if err != nil {
		return "", "", err
	}
	if clean == "/" {
		return "", "", &Error{400, "The root folder cannot be changed"}
	}
	for _, d := range []string{"/proc", "/sys", "/dev"} {
		if clean == d || strings.HasPrefix(clean, d+"/") {
			return "", "", &Error{400, d + " is a system folder and cannot be changed here"}
		}
	}
	if err := checkProtected(root, clean); err != nil {
		return "", "", err
	}
	return clean, rel, nil
}

func changeError(err error) error {
	switch {
	case errors.Is(err, fs.ErrExist):
		return &Error{409, "A file or folder with that name already exists"}
	case errors.Is(err, syscall.EROFS):
		return &Error{403, "This path is read-only for the agent. A systemd agent can change only the folders its unit makes writable (ReadWritePaths); a container agent needs the host root mounted read-write. See docs/FILES.md."}
	case errors.Is(err, fs.ErrPermission):
		return &Error{403, "The agent cannot change this path"}
	default:
		return fileError(err)
	}
}

func parseMode(s string, fallback fs.FileMode) (fs.FileMode, error) {
	if s == "" {
		return fallback, nil
	}
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil || n > 0o7777 {
		return 0, &Error{400, "Mode must be octal, such as 0644"}
	}
	return fs.FileMode(n&0o777) | modeBits(n), nil
}

// modeBits carries setuid, setgid and sticky from an octal mode into Go's
// mode bits.
func modeBits(n uint64) fs.FileMode {
	var m fs.FileMode
	if n&0o4000 != 0 {
		m |= fs.ModeSetuid
	}
	if n&0o2000 != 0 {
		m |= fs.ModeSetgid
	}
	if n&0o1000 != 0 {
		m |= fs.ModeSticky
	}
	return m
}

func entryOf(r *os.Root, rel string) *Entry {
	info, err := r.Lstat(rel)
	if err != nil {
		return nil
	}
	e := &Entry{Name: info.Name(), Type: "other", Size: info.Size(), Mode: info.Mode().String(), Modified: info.ModTime().UTC()}
	switch {
	case info.IsDir():
		e.Type = "directory"
	case info.Mode().IsRegular():
		e.Type = "file"
	case info.Mode()&fs.ModeSymlink != 0:
		e.Type = "symlink"
		e.Target, _ = r.Readlink(rel)
	}
	return e
}

// Write replaces or creates a regular file with src, at most MaxUploadBytes.
// The content goes to a temporary file in the same folder that is renamed
// into place, so a failed or interrupted write never leaves a partial file;
// a replaced file keeps its mode and owner.
func Write(root, p string, c Change, src io.Reader) (*Entry, error) {
	_, rel, err := changeable(root, p)
	if err != nil {
		return nil, err
	}
	r, err := open(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return writeIn(r, rel, c, src)
}

// writeIn writes rel in r as Write says.
func writeIn(r *os.Root, rel string, c Change, src io.Reader) (*Entry, error) {
	mode, existing, err := writeTarget(r, rel, c)
	if err != nil {
		return nil, err
	}
	var suffix [6]byte
	_, _ = rand.Read(suffix[:])
	tmp := path.Join(path.Dir(rel), "."+path.Base(rel)+".wmi-"+hex.EncodeToString(suffix[:]))
	f, err := openNoFollow(r, tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, changeError(err)
	}
	done := false
	defer func() {
		_ = f.Close()
		if !done {
			_ = r.Remove(tmp)
		}
	}()
	n, err := io.Copy(f, io.LimitReader(src, MaxUploadBytes+1))
	if err != nil {
		return nil, changeError(err)
	}
	if n > MaxUploadBytes {
		return nil, &Error{400, fmt.Sprintf("File exceeds the %d MiB upload limit", MaxUploadBytes>>20)}
	}
	if err = place(r, f, tmp, rel, mode, existing); err != nil {
		return nil, err
	}
	done = true
	return entryOf(r, rel), nil
}

// writeTarget checks that rel may be written as c asks (a regular file or
// nothing; not there for Create; unchanged since it was opened for Expect)
// and returns the mode the new content gets and the file it replaces.
func writeTarget(r *os.Root, rel string, c Change) (fs.FileMode, fs.FileInfo, error) {
	mode, err := parseMode(c.Mode, 0o644)
	if err != nil {
		return 0, nil, err
	}
	existing, err := r.Stat(rel)
	switch {
	case err == nil:
		if !existing.Mode().IsRegular() {
			return 0, nil, &Error{400, "Only regular files can be written"}
		}
		if c.Create {
			return 0, nil, changeError(fs.ErrExist)
		}
		if c.Expect != "" {
			got, err := digest(r, rel)
			if err != nil {
				return 0, nil, changeError(err)
			}
			if got != c.Expect {
				return 0, nil, &Error{409, "The file changed since it was opened. Reload it before saving."}
			}
		}
		mode = existing.Mode().Perm() | existing.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)
		return mode, existing, nil
	case errors.Is(err, fs.ErrNotExist):
		if c.Expect != "" {
			return 0, nil, &Error{409, "The file was deleted since it was opened"}
		}
		return mode, nil, nil
	default:
		return 0, nil, changeError(err)
	}
}

// place gives the finished temporary file f (named tmp) the owner of the
// file it replaces and its mode, through the descriptor, closes it and
// renames it over rel. A name swapped for a link or another file meanwhile
// gets no owner or mode from the agent, and the rename is reported as failed
// when what arrived at rel is not f.
func place(r *os.Root, f *os.File, tmp, rel string, mode fs.FileMode, existing fs.FileInfo) error {
	if existing != nil {
		// Before the mode: changing the owner clears set-id bits.
		if err := keepOwner(r, f, rel, existing); err != nil {
			return err
		}
	}
	if err := f.Chmod(mode); err != nil {
		return changeError(err)
	}
	placed, err := f.Stat()
	if err != nil {
		return changeError(err)
	}
	if err = f.Close(); err != nil {
		return changeError(err)
	}
	if err = r.Rename(tmp, rel); err != nil {
		return changeError(err)
	}
	if now, err := r.Lstat(rel); err != nil || !os.SameFile(placed, now) {
		return &Error{409, "The file was replaced by something else while it was put in place"}
	}
	return nil
}

// errLink refuses a link where a file the agent wrote must be.
var errLink = &Error{400, "An upload part must be a regular file, not a link"}

// OpenPart opens a part file in r without following a link (also one
// within the root): it must be a regular file the agent owns, with no
// other link. The file channel writes resumed uploads through it.
func OpenPart(r *os.Root, rel string, flag int) (*os.File, error) {
	f, err := openNoFollow(r, rel, flag, 0o600)
	if err != nil {
		return nil, changeError(err)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, changeError(err)
	}
	if !info.Mode().IsRegular() || !soleOwn(info) {
		f.Close()
		return nil, &Error{400, "An upload part must be a regular file of the agent's own, with no other link"}
	}
	return f, nil
}

// OpenRead opens rel in r to read a regular file. The type is checked
// before the open, so devices are not opened, and again on the descriptor,
// which is opened without blocking, so a FIFO swapped in cannot hang the
// reader. Pseudo-files under /proc and /sys are regular files and stay
// readable; FIFOs, sockets and devices are refused.
func OpenRead(r *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	if info, err := r.Stat(rel); err != nil {
		return nil, nil, err
	} else if !info.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}
	f, err := r.OpenFile(rel, readFlag, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errNotRegular
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

var errNotRegular = &Error{400, "Only regular files can be read"}

// PartPrefix starts the name of a part file: an upload in progress, kept
// hidden beside its target until Commit renames it into place (the file
// channel; docs/design/file-sharing.md §7).
const PartPrefix = ".wmi-part-"

// IsPart reports whether a file name is a part file's: PartPrefix and 8 to
// 64 letters, digits or dashes.
func IsPart(name string) bool {
	id, ok := strings.CutPrefix(name, PartPrefix)
	if !ok || len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// Changeable checks that p may be changed under the host root, with the
// rules every change here follows (never the root itself, never the
// kernel's pseudo-filesystems, never a protected path, also through links),
// and returns its clean form and its path relative to the host root. The
// file channel calls it for every change it makes.
func Changeable(root, p string) (clean, rel string, err error) {
	return changeable(root, p)
}

// partOf checks a part file's path: changeable, named as a part file and,
// when target is set, in the same folder as target (both relative).
func partOf(root, part, target string) (string, error) {
	_, rel, err := changeable(root, part)
	if err != nil {
		return "", err
	}
	if !IsPart(path.Base(rel)) {
		return "", &Error{400, "Not an upload part file"}
	}
	if target != "" && path.Dir(rel) != path.Dir(target) {
		return "", &Error{400, "An upload part must be in the same folder as its file"}
	}
	return rel, nil
}

// Commit puts a finished part file, written beside p, in place of p, with
// the checks and guarantees of Write: c.Create refuses to replace a file,
// c.Expect refuses a file changed since it was opened, and a replaced file
// keeps its mode and owner. The part must be a regular file of the agent's
// own with a single link; a link named as one is refused, never followed,
// and mode and owner are set through its descriptor.
func Commit(root, part, p string, c Change) (*Entry, error) {
	_, rel, err := changeable(root, p)
	if err != nil {
		return nil, err
	}
	partRel, err := partOf(root, part, rel)
	if err != nil {
		return nil, err
	}
	r, err := open(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, err := OpenPart(r, partRel, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	mode, existing, err := writeTarget(r, rel, c)
	if err != nil {
		return nil, err
	}
	if err = place(r, f, partRel, rel, mode, existing); err != nil {
		return nil, err
	}
	return entryOf(r, rel), nil
}

// RemovePart removes an abandoned part file: only a file named as one,
// never a folder, and a link itself rather than what it points to.
func RemovePart(root, part string) error {
	partRel, err := partOf(root, part, "")
	if err != nil {
		return err
	}
	r, err := open(root)
	if err != nil {
		return err
	}
	defer r.Close()
	info, err := r.Lstat(partRel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return changeError(err)
	}
	if info.IsDir() {
		return &Error{400, "An upload part must be a regular file"}
	}
	if err = r.Remove(partRel); err != nil {
		return changeError(err)
	}
	return nil
}

func digest(r *os.Root, rel string) (string, error) {
	f, _, err := OpenRead(r, rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, io.LimitReader(f, MaxUploadBytes+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Mkdir creates one folder; its parent must exist.
func Mkdir(root, p string, c Change) (*Entry, error) {
	_, rel, err := changeable(root, p)
	if err != nil {
		return nil, err
	}
	mode, err := parseMode(c.Mode, 0o755)
	if err != nil {
		return nil, err
	}
	r, err := open(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if err = r.Mkdir(rel, mode); err != nil {
		return nil, changeError(err)
	}
	return entryOf(r, rel), nil
}

// Rename moves a file, folder or link to c.Target, which must not exist
// unless c.Overwrite is set.
func Rename(root, p string, c Change) (*Entry, error) {
	_, rel, err := changeable(root, p)
	if err != nil {
		return nil, err
	}
	_, target, err := changeable(root, c.Target)
	if err != nil {
		return nil, err
	}
	if rel == target {
		return nil, &Error{400, "The new path is the same as the old one"}
	}
	if strings.HasPrefix(target, rel+"/") {
		return nil, &Error{400, "A folder cannot be moved into itself"}
	}
	r, err := open(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if _, err = r.Lstat(rel); err != nil {
		return nil, changeError(err)
	}
	if _, err = r.Lstat(target); err == nil && !c.Overwrite {
		return nil, changeError(fs.ErrExist)
	}
	if err = r.Rename(rel, target); err != nil {
		return nil, changeError(err)
	}
	return entryOf(r, target), nil
}

// Delete removes a file or link, or a folder: an empty one, or with
// everything in it when c.Recursive is set. A link is removed, never what it
// points to.
func Delete(root, p string, c Change) error {
	_, rel, err := changeable(root, p)
	if err != nil {
		return err
	}
	r, err := open(root)
	if err != nil {
		return err
	}
	defer r.Close()
	info, err := r.Lstat(rel)
	if err != nil {
		return changeError(err)
	}
	if info.IsDir() && c.Recursive {
		err = r.RemoveAll(rel)
	} else {
		err = r.Remove(rel)
	}
	if err != nil && info.IsDir() && !c.Recursive {
		if entries, rerr := readNames(r, rel); rerr == nil && entries > 0 {
			return &Error{409, "The folder is not empty"}
		}
	}
	if err != nil {
		return changeError(err)
	}
	return nil
}

func readNames(r *os.Root, rel string) (int, error) {
	f, err := r.Open(rel)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	names, err := f.Readdirnames(1)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	return len(names), nil
}

// Chmod sets a file's or folder's permissions; links are refused.
func Chmod(root, p string, c Change) (*Entry, error) {
	_, rel, err := changeable(root, p)
	if err != nil {
		return nil, err
	}
	if c.Mode == "" {
		return nil, &Error{400, "Mode is required"}
	}
	mode, err := parseMode(c.Mode, 0)
	if err != nil {
		return nil, err
	}
	r, err := open(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	info, err := r.Lstat(rel)
	if err != nil {
		return nil, changeError(err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, &Error{400, "A link's permissions cannot be changed"}
	}
	if err = r.Chmod(rel, mode); err != nil {
		return nil, changeError(err)
	}
	return entryOf(r, rel), nil
}
