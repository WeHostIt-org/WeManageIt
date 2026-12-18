package agent

import (
	"errors"
	"io"
	"strings"
	"time"
)

// Intrusion detection files (FW7) live in directories another program
// writes: the Suricata and Zeek add-ons write their logs and Suricata's
// merged rules as root or their own user inside a container. Whoever runs
// as that user could put a symlink, a hard link, a FIFO or a device where
// the agent expects a log, or swap a directory for a link between a check
// and a use. So the agent (root on the host) reaches these files only
// through an idsDir: every directory below the host root is opened one
// component at a time without following a symlink (openat with O_NOFOLLOW
// on Linux), files are opened relative to that handle with O_NOFOLLOW and
// O_NONBLOCK and kept only when fstat says they are regular files with one
// link, on the directory's device, owned by root or the directory's owner,
// and files are removed with unlinkat on the handle after the same checks.
// Names are only ever the agent's own patterns, never a path.

// idsStat is what the agent checks of a file.
type idsStat struct {
	regular, dir bool
	size         int64
	ino, dev     uint64
	nlink        uint64
	uid, gid     int64
	perm         uint32
	mtime        time.Time
}

var (
	errIDSName  = errors.New("not a plain file name")
	errIDSKind  = errors.New("not a regular file the agent may use")
	errIDSLarge = errors.New("file too large")
)

// idsNameOK accepts a single path component without separators, dots
// only names, control characters or glob characters.
func idsNameOK(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 200 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x21 || c == 0x7f || c == '/' || c == '\\' || c == '*' || c == '?' || c == '[' || c == ']' {
			return false
		}
	}
	return true
}

// idsSegments splits a relative directory into names, refusing anything
// but plain names.
func idsSegments(rel string) ([]string, error) {
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return nil, nil
	}
	segs := strings.Split(rel, "/")
	for _, s := range segs {
		if !idsNameOK(s) {
			return nil, errIDSName
		}
	}
	return segs, nil
}

// fileOK is the check every file read or removed passes: a regular file
// with one link, on the directory's device and owned by root or the
// directory's owner.
func (d *idsDir) fileOK(st idsStat) bool {
	return st.regular && st.nlink == 1 && st.dev == d.st.dev && (st.uid == 0 || st.uid == d.st.uid)
}

// readFile reads a whole file of at most max bytes.
func (d *idsDir) readFile(name string, max int64) ([]byte, error) {
	f, st, err := d.openFile(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st.size > max {
		return nil, errIDSLarge
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errIDSLarge
	}
	return b, nil
}
