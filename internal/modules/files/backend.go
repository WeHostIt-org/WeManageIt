package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/hostinfo"
)

// backend changes files on one server. content, for a write, is a local file
// holding the new content.
type backend interface {
	change(ctx context.Context, action, p string, c hostinfo.Change, content string) (*hostinfo.Entry, error)
}

// agentBackend sends changes to an agent as signed host tasks.
type agentBackend struct {
	change_    func(ctx context.Context, id, action, path string, change hostinfo.Change, content string) (*http.Response, error)
	agent, env string
}

func (a *agentBackend) change(ctx context.Context, action, p string, c hostinfo.Change, content string) (*hostinfo.Entry, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res, err := a.change_(ctx, a.agent, action, p, c, content)
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return nil, &hostinfo.Error{Status: 502, Message: "Upgrade this server's agent to change files"}
		}
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, errors.New("Host request interrupted")
	}
	if res.StatusCode != 200 {
		msg := decodeMessage(b, "Host request failed")
		// An agent from before file changes answers its own host actions only.
		if msg == "Unknown host operation" {
			return nil, &hostinfo.Error{Status: 502, Message: "Upgrade this server's agent to change files"}
		}
		status := res.StatusCode
		if status != 400 && status != 403 && status != 404 && status != 409 {
			status = 502
		}
		return nil, &hostinfo.Error{Status: status, Message: msg}
	}
	var out struct{ Entry *hostinfo.Entry }
	if json.Unmarshal(b, &out) != nil {
		return nil, errors.New("Invalid agent response")
	}
	return out.Entry, nil
}

// sftpBackend works on an SSH Server over one SFTP session.
type sftpBackend struct {
	ssh *ssh.Client
	c   *sftp.Client
	// done replaces closing the session (tests share one).
	done func()
}

func newSFTP(cl *ssh.Client) (*sftpBackend, error) {
	c, err := sftp.NewClient(cl)
	if err != nil {
		cl.Close()
		return nil, fmt.Errorf("The server refused SFTP: %w", err)
	}
	return &sftpBackend{ssh: cl, c: c}, nil
}

func (s *sftpBackend) close() {
	if s.done != nil {
		s.done()
		return
	}
	s.c.Close()
	if s.ssh != nil {
		s.ssh.Close()
	}
}

func sftpError(err error, verb string) error {
	var h *hostinfo.Error
	var se *sftp.StatusError
	switch {
	case errors.As(err, &h):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return &hostinfo.Error{Status: 404, Message: "Path not found"}
	case errors.Is(err, fs.ErrPermission):
		return &hostinfo.Error{Status: 403, Message: "The SSH user cannot " + verb + " this path"}
	case errors.Is(err, fs.ErrExist):
		return &hostinfo.Error{Status: 409, Message: "A file or folder with that name already exists"}
	case errors.As(err, &se):
		return &hostinfo.Error{Status: 400, Message: "The server refused: " + se.Error()}
	}
	return err
}

func entryOf(name string, info fs.FileInfo) hostinfo.Entry {
	e := hostinfo.Entry{Name: name, Type: "other", Size: info.Size(), Mode: info.Mode().String(), Modified: info.ModTime().UTC()}
	switch {
	case info.IsDir():
		e.Type = "directory"
	case info.Mode().IsRegular():
		e.Type = "file"
	case info.Mode()&fs.ModeSymlink != 0:
		e.Type = "symlink"
	}
	return e
}

func (s *sftpBackend) entry(p string) *hostinfo.Entry {
	info, err := s.c.Lstat(p)
	if err != nil {
		return nil
	}
	e := entryOf(path.Base(p), info)
	if e.Type == "symlink" {
		e.Target, _ = s.c.ReadLink(p)
	}
	return &e
}

func (s *sftpBackend) list(p string) (*hostinfo.Listing, error) {
	clean, err := hostinfo.CleanPath(p)
	if err != nil {
		return nil, err
	}
	infos, err := s.c.ReadDir(clean)
	if err != nil {
		return nil, sftpError(err, "read")
	}
	out := &hostinfo.Listing{Path: clean, Entries: []hostinfo.Entry{}}
	if len(infos) > hostinfo.MaxEntries {
		sort.Slice(infos, func(i, j int) bool { return infos[i].Name() < infos[j].Name() })
		infos, out.Truncated = infos[:hostinfo.MaxEntries], true
	}
	for _, info := range infos {
		e := entryOf(info.Name(), info)
		if e.Type == "symlink" {
			e.Target, _ = s.c.ReadLink(path.Join(clean, info.Name()))
		}
		out.Entries = append(out.Entries, e)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if (a.Type == "directory") != (b.Type == "directory") {
			return a.Type == "directory"
		}
		return a.Name < b.Name
	})
	return out, nil
}

// open opens a regular file for reading, at most limit bytes.
func (s *sftpBackend) open(p string, limit int64) (*sftp.File, fs.FileInfo, string, error) {
	clean, err := hostinfo.CleanPath(p)
	if err != nil {
		return nil, nil, "", err
	}
	f, err := s.c.Open(clean)
	if err != nil {
		return nil, nil, "", sftpError(err, "read")
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, "", sftpError(err, "read")
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, "", &hostinfo.Error{Status: 400, Message: "Only regular files can be downloaded"}
	}
	if info.Size() > limit {
		f.Close()
		return nil, nil, "", &hostinfo.Error{Status: 400, Message: fmt.Sprintf("File exceeds the %d MiB download limit", limit>>20)}
	}
	return f, info, clean, nil
}

// read reads a file for the editor, at most hostinfo.MaxFileBytes.
func (s *sftpBackend) read(p string) (*hostinfo.File, error) {
	f, info, clean, err := s.open(p, hostinfo.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, hostinfo.MaxFileBytes+1))
	if err != nil {
		return nil, sftpError(err, "read")
	}
	if len(content) > hostinfo.MaxFileBytes {
		return nil, &hostinfo.Error{Status: 400, Message: fmt.Sprintf("File exceeds the %d MiB download limit", hostinfo.MaxFileBytes>>20)}
	}
	sum := sha256.Sum256(content)
	return &hostinfo.File{Path: clean, Name: path.Base(clean), Size: int64(len(content)), Modified: info.ModTime().UTC(), SHA256: hex.EncodeToString(sum[:]), Content: content}, nil
}

func changeable(p string) (string, error) {
	clean, err := hostinfo.CleanPath(p)
	if err != nil {
		return "", err
	}
	if clean == "/" {
		return "", &hostinfo.Error{Status: 400, Message: "The root folder cannot be changed"}
	}
	return clean, nil
}

func mode(s string, fallback fs.FileMode) (fs.FileMode, error) {
	if s == "" {
		return fallback, nil
	}
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil || n > 0o7777 {
		return 0, &hostinfo.Error{Status: 400, Message: "Mode must be octal, such as 0644"}
	}
	return fs.FileMode(n & 0o777), nil
}

func (s *sftpBackend) change(_ context.Context, action, p string, c hostinfo.Change, content string) (*hostinfo.Entry, error) {
	clean, err := changeable(p)
	if err != nil {
		return nil, err
	}
	switch action {
	case "write":
		return s.write(clean, c, content)
	case "mkdir":
		m, err := mode(c.Mode, 0o755)
		if err != nil {
			return nil, err
		}
		if err = s.c.Mkdir(clean); err != nil {
			if _, serr := s.c.Lstat(clean); serr == nil {
				return nil, sftpError(fs.ErrExist, "change")
			}
			return nil, sftpError(err, "change")
		}
		_ = s.c.Chmod(clean, m)
		return s.entry(clean), nil
	case "rename":
		target, err := changeable(c.Target)
		if err != nil {
			return nil, err
		}
		if target == clean {
			return nil, &hostinfo.Error{Status: 400, Message: "The new path is the same as the old one"}
		}
		if strings.HasPrefix(target, clean+"/") {
			return nil, &hostinfo.Error{Status: 400, Message: "A folder cannot be moved into itself"}
		}
		if _, err = s.c.Lstat(clean); err != nil {
			return nil, sftpError(err, "change")
		}
		if _, err = s.c.Lstat(target); err == nil && !c.Overwrite {
			return nil, sftpError(fs.ErrExist, "change")
		}
		if c.Overwrite {
			err = s.c.PosixRename(clean, target)
		} else {
			err = s.c.Rename(clean, target)
		}
		if err != nil {
			return nil, sftpError(err, "change")
		}
		return s.entry(target), nil
	case "delete":
		info, err := s.c.Lstat(clean)
		if err != nil {
			return nil, sftpError(err, "change")
		}
		switch {
		case info.IsDir() && c.Recursive:
			err = s.c.RemoveAll(clean)
		case info.IsDir():
			if names, rerr := s.c.ReadDir(clean); rerr == nil && len(names) > 0 {
				return nil, &hostinfo.Error{Status: 409, Message: "The folder is not empty"}
			}
			err = s.c.RemoveDirectory(clean)
		default:
			err = s.c.Remove(clean)
		}
		return nil, sftpError(err, "change")
	case "chmod":
		if c.Mode == "" {
			return nil, &hostinfo.Error{Status: 400, Message: "Mode is required"}
		}
		m, err := mode(c.Mode, 0)
		if err != nil {
			return nil, err
		}
		info, err := s.c.Lstat(clean)
		if err != nil {
			return nil, sftpError(err, "change")
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, &hostinfo.Error{Status: 400, Message: "A link's permissions cannot be changed"}
		}
		if err = s.c.Chmod(clean, m); err != nil {
			return nil, sftpError(err, "change")
		}
		return s.entry(clean), nil
	}
	return nil, &hostinfo.Error{Status: 400, Message: "Unknown file operation"}
}

// write puts content in place as hostinfo.Write does: a temporary file in
// the same folder renamed over the old one, keeping its mode.
func (s *sftpBackend) write(clean string, c hostinfo.Change, content string) (*hostinfo.Entry, error) {
	m, err := mode(c.Mode, 0o644)
	if err != nil {
		return nil, err
	}
	existing, err := s.c.Stat(clean)
	switch {
	case err == nil:
		if !existing.Mode().IsRegular() {
			return nil, &hostinfo.Error{Status: 400, Message: "Only regular files can be written"}
		}
		if c.Create {
			return nil, sftpError(fs.ErrExist, "change")
		}
		if c.Expect != "" {
			got, err := s.digest(clean)
			if err != nil {
				return nil, sftpError(err, "read")
			}
			if got != c.Expect {
				return nil, &hostinfo.Error{Status: 409, Message: "The file changed since it was opened. Reload it before saving."}
			}
		}
		m = existing.Mode().Perm()
	case errors.Is(err, fs.ErrNotExist):
		if c.Expect != "" {
			return nil, &hostinfo.Error{Status: 409, Message: "The file was deleted since it was opened"}
		}
	default:
		return nil, sftpError(err, "read")
	}
	src, err := os.Open(content)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	var suffix [6]byte
	_, _ = rand.Read(suffix[:])
	tmp := path.Join(path.Dir(clean), "."+path.Base(clean)+".wmi-"+hex.EncodeToString(suffix[:]))
	f, err := s.c.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return nil, sftpError(err, "change")
	}
	done := false
	defer func() {
		if !done {
			_ = s.c.Remove(tmp)
		}
	}()
	_, err = io.Copy(f, src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, sftpError(err, "change")
	}
	_ = s.c.Chmod(tmp, m)
	if existing != nil {
		err = s.c.PosixRename(tmp, clean)
	} else {
		err = s.c.Rename(tmp, clean)
	}
	if err != nil {
		return nil, sftpError(err, "change")
	}
	done = true
	return s.entry(clean), nil
}

func (s *sftpBackend) digest(p string) (string, error) {
	f, err := s.c.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, io.LimitReader(f, hostinfo.MaxUploadBytes+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
