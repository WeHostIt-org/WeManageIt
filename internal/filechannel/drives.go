package filechannel

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"

	"wemanageit/internal/hostinfo"
)

// drives serves a Windows computer: the top folder lists its drives, and
// /C/Users is on the first of them. Each drive is a host root of its own.
type drives struct {
	readOnly bool
	list     func() []string
	root     func(letter string) string
	mu       sync.Mutex
	open     map[string]*handlers
}

func newDrives(readOnly bool, list func() []string, root func(string) string) *drives {
	return &drives{readOnly: readOnly, list: list, root: root, open: map[string]*handlers{}}
}

var errDrives = &hostinfo.Error{Status: 400, Message: "This is the list of drives; open one first"}

// cutDrive separates /C/Users into C and /Users; the letter is empty for
// any other path.
func cutDrive(p string) (letter, rest string) {
	first, rest, _ := strings.Cut(strings.TrimPrefix(path.Clean("/"+p), "/"), "/")
	first = strings.ToUpper(first)
	if len(first) != 1 || first[0] < 'A' || first[0] > 'Z' {
		return "", ""
	}
	return first, "/" + rest
}

// at is the drive that p is on, and p there.
func (d *drives) at(p string) (*handlers, string, error) {
	clean, err := hostinfo.CleanPath(p)
	if err != nil {
		return nil, "", err
	}
	if clean == "/" {
		return nil, "", errDrives
	}
	letter, rest := cutDrive(clean)
	if letter == "" || !slices.Contains(d.list(), letter) {
		return nil, "", &hostinfo.Error{Status: 404, Message: "This computer has no such drive"}
	}
	if err := hostinfo.CheckWindowsPath(rest); err != nil {
		return nil, "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	h := d.open[letter]
	if h == nil {
		dir := d.root(letter)
		r, err := hostinfo.OpenRoot(dir)
		if err != nil {
			return nil, "", &hostinfo.Error{Status: 503, Message: "Drive " + letter + " cannot be opened now"}
		}
		h = &handlers{hostRoot: dir, root: r, base: "/", share: r, readOnly: d.readOnly}
		d.open[letter] = h
	}
	return h, rest, nil
}

func (d *drives) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, h := range d.open {
		h.close()
	}
	d.open = map[string]*handlers{}
}

// on is r with its paths on their drive; both must be on the same one.
func (d *drives) on(r *sftp.Request) (*handlers, *sftp.Request, error) {
	h, p, err := d.at(r.Filepath)
	if err != nil {
		return nil, nil, fail(err)
	}
	to := &sftp.Request{Method: r.Method, Filepath: p, Flags: r.Flags, Attrs: r.Attrs, Target: r.Target}
	if r.Target != "" && (r.Method == "Rename" || r.Method == "PosixRename") {
		other, target, err := d.at(r.Target)
		if err != nil {
			return nil, nil, fail(err)
		}
		if other != h {
			return nil, nil, fail(errAcross)
		}
		to.Target = target
	}
	return h, to, nil
}

var errAcross = &hostinfo.Error{Status: 400, Message: "Files are not moved from one drive to another; copy them and delete the old ones"}

func (d *drives) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	h, to, err := d.on(r)
	if err != nil {
		return nil, err
	}
	return h.Fileread(to)
}

func (d *drives) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	h, to, err := d.on(r)
	if err != nil {
		return nil, err
	}
	return h.Filewrite(to)
}

func (d *drives) Filecmd(r *sftp.Request) error {
	h, to, err := d.on(r)
	if err != nil {
		return err
	}
	if r.Method == "Setstat" {
		return fail(errRights)
	}
	return h.Filecmd(to)
}

var errRights = &hostinfo.Error{Status: 400, Message: "Windows has access lists instead of these permissions; change them on the computer"}

func (d *drives) PosixRename(r *sftp.Request) error {
	h, to, err := d.on(r)
	if err != nil {
		return err
	}
	return h.PosixRename(to)
}

// drive is a drive in the list of them.
type drive string

func (d drive) Name() string       { return string(d) }
func (d drive) Size() int64        { return 0 }
func (d drive) Mode() fs.FileMode  { return fs.ModeDir | 0o755 }
func (d drive) ModTime() time.Time { return time.Time{} }
func (d drive) IsDir() bool        { return true }
func (d drive) Sys() any           { return nil }

func (d *drives) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	if path.Clean("/"+r.Filepath) == "/" {
		if r.Method != "List" {
			return lister{drive("/")}, nil
		}
		out := lister{}
		for _, l := range d.list() {
			out = append(out, drive(l))
		}
		return out, nil
	}
	h, to, err := d.on(r)
	if err != nil {
		return nil, err
	}
	return h.Filelist(to)
}

func (d *drives) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	if path.Clean("/"+r.Filepath) == "/" {
		return lister{drive("/")}, nil
	}
	h, to, err := d.on(r)
	if err != nil {
		return nil, err
	}
	return h.Lstat(to)
}

func (d *drives) Readlink(p string) (string, error) {
	h, to, err := d.at(p)
	if err != nil {
		return "", fail(err)
	}
	return h.Readlink(to)
}

func (d *drives) RealPath(p string) (string, error) {
	return (*handlers)(nil).RealPath(p)
}

func (d *drives) extended(name string, body []byte) Reply {
	var req Request
	if json.Unmarshal(body, &req) != nil {
		return Reply{Status: 400, Message: "Invalid file channel request"}
	}
	refuse := func(err error) Reply {
		if h, ok := err.(*hostinfo.Error); ok {
			return Reply{Status: h.Status, Message: h.Message}
		}
		return Reply{Status: 500, Message: "The agent could not complete the request"}
	}
	if req.Action == "chmod" {
		return refuse(errRights)
	}
	var h *handlers
	for _, p := range []*string{&req.Path, &req.Part, &req.Change.Target} {
		if *p == "" {
			continue
		}
		on, rest, err := d.at(*p)
		if err != nil {
			return refuse(err)
		}
		if h != nil && h != on {
			return refuse(errAcross)
		}
		h, *p = on, rest
	}
	if h == nil {
		return refuse(errDrives)
	}
	to, err := json.Marshal(req)
	if err != nil {
		return refuse(err)
	}
	return h.extended(name, to)
}

var (
	_ served                    = (*drives)(nil)
	_ served                    = (*handlers)(nil)
	_ sftp.LstatFileLister      = (*drives)(nil)
	_ sftp.ReadlinkFileLister   = (*drives)(nil)
	_ sftp.RealPathFileLister   = (*drives)(nil)
	_ sftp.PosixRenameFileCmder = (*drives)(nil)
	_ os.FileInfo               = drive("")
)
