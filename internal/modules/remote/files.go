package remote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// SFTP sessions (docs/REMOTE-ACCESS.md, "Files"): an SFTP connection opens
// a files session instead of a terminal. It goes through the same gate,
// policies, limits, live checks and ending as a terminal, through the
// connection's Server's agent and the host rules. Its recording is its
// activity log: every folder listed and every file moved, with its path,
// size and SHA-256, never the file itself. Moving files needs the File
// Transfer right of the access policies, within its size limit; blocked
// extensions are refused; with Scan Files, a download is scanned by the
// installation's malware scanner first, and refused when it cannot be.

// Scanner is the installation's malware scanner (docs.Module).
type Scanner interface {
	Scanner(ctx context.Context) (bool, int)
	ScanBytes(ctx context.Context, data []byte) (string, error)
}

// Limits of a files session.
const (
	maxListing   = 1000
	maxPath      = 4096
	scanParallel = 2
)

// scanSlots bounds the memory scanned downloads hold at once.
var scanSlots = make(chan struct{}, scanParallel)

// FileEntry is one entry of a folder listing.
type FileEntry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Dir      bool      `json:"dir"`
	Link     bool      `json:"link,omitempty"`
	Size     int64     `json:"size"`
	Mode     string    `json:"mode"`
	Modified time.Time `json:"modified"`
}

// FileListing is a folder and what it holds, folders first.
type FileListing struct {
	Path      string      `json:"path"`
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated,omitempty"`
	// Rights for the page: whether files may move, the limit and what is
	// blocked.
	Transfer  bool     `json:"transfer"`
	LimitMB   int      `json:"limitMb"`
	Blocked   []string `json:"blocked"`
	Scanned   bool     `json:"scanned"`
	ReadOnly  bool     `json:"readOnly"`
	Recording bool     `json:"recording"`
}

// filesSession is a terminal.Session whose output is the activity log.
type filesSession struct {
	client *ssh.Client
	sftp   *sftp.Client
	t      terminals.RemoteTarget
	log    chan []byte
	done   chan struct{}
	once   sync.Once
	mu     sync.Mutex // one operation at a time
}

var _ terminal.Session = (*filesSession)(nil)

func newFilesSession(client *ssh.Client, t terminals.RemoteTarget) (*filesSession, error) {
	c, err := sftp.NewClient(client, sftp.MaxPacket(32<<10))
	if err != nil {
		client.Close()
		return nil, errors.New("The host does not offer SFTP")
	}
	f := &filesSession{client: client, sftp: c, t: t, log: make(chan []byte, 256), done: make(chan struct{})}
	f.note("Files session opened")
	return f, nil
}

// note adds a line to the activity log, which the recording keeps. It
// waits briefly for the recording to take it rather than drop it.
func (f *filesSession) note(line string) {
	b := []byte(time.Now().UTC().Format("15:04:05") + " " + cleanLine(line) + "\r\n")
	select {
	case f.log <- b:
	case <-f.done:
	case <-time.After(5 * time.Second):
	}
}

func cleanLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == 0x9b {
			return '?'
		}
		return r
	}, s)
}

func (f *filesSession) Read(p []byte) (int, error) {
	select {
	case b := <-f.log:
		return copy(p, b), nil
	case <-f.done:
		return 0, io.EOF
	}
}

// Write drops input: a files session has no keyboard.
func (f *filesSession) Write(p []byte) (int, error) { return len(p), nil }
func (f *filesSession) Resize(int, int) error       { return nil }
func (f *filesSession) ExitCode() int               { return 0 }

func (f *filesSession) Close() error {
	f.once.Do(func() {
		close(f.done)
		f.sftp.Close()
		f.client.Close()
	})
	return nil
}

// cleanPath checks a path the browser sent: printable, bounded, and
// cleaned; relative paths start at the login's home folder.
func cleanPath(p string) (string, error) {
	if p == "" {
		p = "."
	}
	if len(p) > maxPath || strings.ContainsAny(p, "\x00\r\n") {
		return "", errors.New("Enter a path of up to 4096 characters without control characters")
	}
	return path.Clean(p), nil
}

// normalName is a file name as a Windows host or a browser saving it would
// take it: cut at a ":" (an NTFS stream), without trailing dots and spaces,
// in lower case.
func normalName(name string) string {
	name = path.Base(name)
	if i := strings.IndexByte(name, ':'); i >= 0 {
		name = name[:i]
	}
	return strings.ToLower(strings.TrimRight(name, ". "))
}

// oddName reports a name that ends in a dot or a space or holds a ":",
// which hosts and browsers read differently: transfers refuse it.
func oddName(name string) bool {
	name = path.Base(name)
	return strings.ContainsRune(name, ':') || strings.TrimRight(name, ". ") != name
}

// blocked reports whether a file name has an extension the policies block:
// every dot-separated suffix of its normal form counts, so "a.tar.gz"
// matches "gz" and "tar.gz".
func blocked(name string, exts []string) bool {
	n := normalName(name)
	for i := strings.IndexByte(n, '.'); i >= 0; {
		if ext := n[i+1:]; ext != "" && slices.Contains(exts, ext) {
			return true
		}
		j := strings.IndexByte(n[i+1:], '.')
		if j < 0 {
			break
		}
		i += 1 + j
	}
	return false
}

// filesFor finds the caller's own files session, or answers.
func (m *Module) filesFor(w http.ResponseWriter, r *http.Request) (*filesSession, func(), bool) {
	if m.Backend == nil {
		platform.Error(w, 404, "Session not found")
		return nil, nil, false
	}
	b, touch, ok := m.Backend(r.PathValue("terminal"), person(r).ID)
	f, isFiles := b.(*filesSession)
	if !ok || !isFiles {
		platform.Error(w, 404, "Session not found")
		return nil, nil, false
	}
	touch()
	return f, touch, true
}

func (m *Module) listFiles(w http.ResponseWriter, r *http.Request) {
	f, _, ok := m.filesFor(w, r)
	if !ok {
		return
	}
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !path.IsAbs(p) {
		if wd, err := f.sftp.Getwd(); err == nil {
			p = path.Join(wd, p)
		}
	}
	list, err := f.sftp.ReadDir(p)
	if err != nil {
		f.note("List " + p + ": refused by the host")
		platform.Error(w, 404, "The folder cannot be read")
		return
	}
	out := FileListing{Path: p, Entries: []FileEntry{}, Transfer: f.t.FileTransfer, LimitMB: f.t.TransferMB, Blocked: f.t.BlockedExtensions, Scanned: f.t.ScanDownloads,
		ReadOnly: !f.t.FileTransfer}
	if out.Blocked == nil {
		out.Blocked = []string{}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].IsDir() != list[j].IsDir() {
			return list[i].IsDir()
		}
		return strings.ToLower(list[i].Name()) < strings.ToLower(list[j].Name())
	})
	for i, e := range list {
		if i >= maxListing {
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, FileEntry{Name: cleanLine(e.Name()), Path: path.Join(p, e.Name()), Dir: e.IsDir(), Link: e.Mode()&os.ModeSymlink != 0,
			Size: e.Size(), Mode: e.Mode().String(), Modified: e.ModTime().UTC()})
	}
	f.note(fmt.Sprintf("List %s (%d entries)", p, len(out.Entries)))
	platform.JSON(w, 200, out)
}

// transferAudit writes remote.session.file for a files session.
func (m *Module) fileAudit(r *http.Request, f *filesSession, direction, p string, size int64, sum, outcome, reason string) {
	d := map[string]any{"connection": f.t.ID, "terminal": r.PathValue("terminal"), "direction": direction, "path": p, "bytes": size, "protocol": "sftp"}
	if sum != "" {
		d["sha256"] = sum
	}
	if reason != "" {
		d["reason"] = reason
	}
	m.audit(r, "remote.session.file", "remote-connection:"+f.t.ID, outcome, d)
	line := fmt.Sprintf("%s %s: %d bytes", map[string]string{"download": "Download", "upload": "Upload"}[direction], p, size)
	if sum != "" {
		line += ", SHA-256 " + sum
	}
	if outcome != "success" {
		line += ", refused: " + reason
	}
	f.note(line)
}

func (m *Module) downloadFile(w http.ResponseWriter, r *http.Request) {
	f, touch, ok := m.filesFor(w, r)
	if !ok {
		return
	}
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	refuse := func(status int, reason string) {
		m.fileAudit(r, f, "download", p, 0, "", "failure", reason)
		platform.Error(w, status, reason)
	}
	if !f.t.FileTransfer {
		refuse(403, "No access policy allows file transfer here")
		return
	}
	if oddName(p) {
		refuse(400, errOddName)
		return
	}
	if blocked(p, f.t.BlockedExtensions) {
		refuse(403, "An access policy blocks files of this type")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	st, err := f.sftp.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		refuse(404, "The file cannot be read")
		return
	}
	limit := int64(f.t.TransferMB) << 20
	if st.Size() > limit {
		refuse(413, fmt.Sprintf("The file is larger than the %d MB limit", f.t.TransferMB))
		return
	}
	src, err := f.sftp.Open(p)
	if err != nil {
		refuse(404, "The file cannot be read")
		return
	}
	defer src.Close()
	name := cleanLine(path.Base(p))
	header := func(size int64) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+strings.ReplaceAll(urlPathEscape(name), "'", "%27"))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	if f.t.ScanDownloads {
		// Scanned first, whole, in a bounded number of slots.
		if m.Scanner == nil {
			refuse(503, "Files must be scanned here, and no malware scanner is set up")
			return
		}
		on, maxMB := m.Scanner.Scanner(r.Context())
		if !on {
			refuse(503, "Files must be scanned here, and no malware scanner is set up")
			return
		}
		// The scanner's limit is in MB; a file larger than it, or than the
		// transfer limit, is refused before anything is read, and no more
		// than that is ever held.
		capBytes := min(limit, scanCap(maxMB))
		if st.Size() > capBytes {
			refuse(413, "The file is larger than the malware scanner checks")
			return
		}
		select {
		case scanSlots <- struct{}{}:
		case <-r.Context().Done():
			m.fileAudit(r, f, "download", p, 0, "", "failure", "Abandoned while waiting for the malware scanner")
			return
		}
		defer func() { <-scanSlots }()
		data, err := io.ReadAll(io.LimitReader(src, capBytes+1))
		if err != nil || int64(len(data)) > capBytes {
			refuse(502, "The file could not be read whole within the scanner's limit")
			return
		}
		touch()
		found, err := m.Scanner.ScanBytes(r.Context(), data)
		switch {
		case err != nil:
			refuse(503, "The malware scanner could not check the file")
			return
		case found != "":
			refuse(403, "The malware scanner found "+cleanLine(found))
			return
		}
		sum := sha256.Sum256(data)
		header(int64(len(data)))
		_, _ = w.Write(data)
		m.fileAudit(r, f, "download", p, int64(len(data)), hex.EncodeToString(sum[:]), "success", "")
		return
	}
	header(st.Size())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(src, st.Size()))
	if err != nil || n != st.Size() {
		m.fileAudit(r, f, "download", p, n, "", "failure", "The download was cut short")
		return
	}
	m.fileAudit(r, f, "download", p, n, hex.EncodeToString(h.Sum(nil)), "success", "")
}

func urlPathEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (m *Module) uploadFile(w http.ResponseWriter, r *http.Request) {
	f, touch, ok := m.filesFor(w, r)
	if !ok {
		return
	}
	p, err := cleanPath(r.URL.Query().Get("path"))
	if err != nil || p == "." || p == "/" {
		platform.Error(w, 400, "Enter the path of the file to write")
		return
	}
	refuse := func(status int, reason string, size int64) {
		m.fileAudit(r, f, "upload", p, size, "", "failure", reason)
		platform.Error(w, status, reason)
	}
	if !f.t.FileTransfer {
		refuse(403, "No access policy allows file transfer here", 0)
		return
	}
	if oddName(p) {
		refuse(400, errOddName, 0)
		return
	}
	if blocked(p, f.t.BlockedExtensions) {
		refuse(403, "An access policy blocks files of this type", 0)
		return
	}
	limit := int64(f.t.TransferMB) << 20
	if r.ContentLength > limit {
		refuse(413, fmt.Sprintf("The file is larger than the %d MB limit", f.t.TransferMB), r.ContentLength)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// A new file is written in place, refused when the name exists. An
	// overwrite goes to a temporary name beside it and replaces the file
	// only once it arrived whole, so a failed upload never destroys it.
	overwrite := r.URL.Query().Get("overwrite") == "true"
	write := p
	if overwrite {
		write = path.Join(path.Dir(p), ".wmi-upload-"+randomName()+".tmp")
	}
	dst, err := f.sftp.OpenFile(write, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		refuse(409, "The host refused to write the file (it may exist already)", 0)
		return
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(r.Body, limit+1))
	cerr := dst.Close()
	touch()
	if n > limit {
		_ = f.sftp.Remove(write)
		refuse(413, fmt.Sprintf("The file is larger than the %d MB limit; what arrived was removed", f.t.TransferMB), n)
		return
	}
	if err != nil || cerr != nil {
		_ = f.sftp.Remove(write)
		refuse(502, "The upload was cut short; what arrived was removed", n)
		return
	}
	if overwrite {
		if err := f.sftp.PosixRename(write, p); err != nil {
			_ = f.sftp.Remove(write)
			refuse(502, "The host could not replace the file; it is unchanged", n)
			return
		}
	}
	sum := hex.EncodeToString(h.Sum(nil))
	m.fileAudit(r, f, "upload", p, n, sum, "success", "")
	platform.JSON(w, 200, map[string]any{"path": p, "bytes": n, "sha256": sum})
}

// NewFolderInput names a folder to make in a files session.
type NewFolderInput struct {
	Path string `json:"path"`
}

func (m *Module) makeFolder(w http.ResponseWriter, r *http.Request) {
	f, _, ok := m.filesFor(w, r)
	if !ok {
		return
	}
	var in NewFolderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := cleanPath(in.Path)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !f.t.FileTransfer {
		platform.Error(w, 403, "No access policy allows file transfer here")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.sftp.Mkdir(p); err != nil {
		f.note("New folder " + p + ": refused by the host")
		platform.Error(w, 409, "The host refused to make the folder")
		return
	}
	f.note("New folder " + p)
	m.audit(r, "remote.session.folder", "remote-connection:"+f.t.ID, "success", map[string]any{"terminal": r.PathValue("terminal"), "path": p})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// errOddName refuses a name hosts and browsers read differently.
const errOddName = "Names that end in a dot or a space, or hold a \":\", cannot be transferred"

// scanCap is the most of a file held for the malware scanner, in bytes,
// from its limit in MB (25 MB when it names none).
func scanCap(maxMB int) int64 {
	if maxMB <= 0 {
		maxMB = 25
	}
	return int64(maxMB) << 20
}

// randomName is a fresh name for a temporary file.
func randomName() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
