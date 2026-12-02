package fileshare

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/time/rate"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
)

// ShareFS is one share as one caller may use it (docs/design/file-sharing.md
// §3): every operation is checked against the caller's capabilities, the
// share's hidden-file rule, quota and maximum file size, and recorded in
// Activity (file_transfers) and, for transfers and changes, the audit
// trail. Front ends (the File Share page, links, SFTP, WebDAV, FTPS, the
// LAN connector, Transfer Jobs) use only this.
type ShareFS struct {
	m      *Module
	Access Access
	Caller Caller
	fs     FS
	// LinkID and Who stand for the caller in Activity when a link, not an
	// account, is acting (phase F5).
	LinkID string
	Who    string
	// limits throttle downloads (anonymous sessions).
	limits []*rate.Limiter
}

// OpenShare returns the share as the caller may use it.
func (m *Module) OpenShare(ctx context.Context, a Access, c Caller) (*ShareFS, error) {
	if a.Unavailable != "" {
		return nil, &hostinfo.Error{Status: 409, Message: a.Unavailable}
	}
	backend, err := m.backend(ctx, a.Share)
	if err != nil {
		return nil, err
	}
	return &ShareFS{m: m, Access: a, Caller: c, fs: backend, Who: c.Username}, nil
}

var (
	errDenied   = &hostinfo.Error{Status: 403, Message: "Permission denied"}
	errNotFound = &hostinfo.Error{Status: 404, Message: "No such file or folder"}
	errQuota    = &hostinfo.Error{Status: 507, Message: "The share's quota is full"}
)

// CleanPath checks a path inside a share (§6.4): absolute after cleaning,
// at most 4096 bytes and 255 per name, no control characters; part files
// (uploads in progress) are never reachable by name.
func CleanPath(p string) (string, error) {
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if len(p) > 4096 {
		return "", &hostinfo.Error{Status: 400, Message: "Path is too long"}
	}
	for _, r := range p {
		if r == 0 || unicode.IsControl(r) {
			return "", &hostinfo.Error{Status: 400, Message: "Path contains a control character"}
		}
	}
	clean := path.Clean(p)
	for _, name := range strings.Split(clean, "/") {
		if len(name) > 255 {
			return "", &hostinfo.Error{Status: 400, Message: "A name in the path is longer than 255 bytes"}
		}
		if hostinfo.IsPart(name) || strings.HasPrefix(name, hostinfo.PartPrefix) {
			return "", errNotFound
		}
	}
	return clean, nil
}

// visible checks the share's hidden-file rule for every name in p.
func (s *ShareFS) visible(p string) error {
	if s.Access.Share.ShowHidden {
		return nil
	}
	for _, name := range strings.Split(p, "/") {
		if strings.HasPrefix(name, ".") && name != "." && name != ".." {
			return errNotFound
		}
	}
	return nil
}

func (s *ShareFS) clean(p string) (string, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return "", err
	}
	return clean, s.visible(clean)
}

// Stat describes a path. Upload Only callers see only their own uploads
// and the folders they upload into.
func (s *ShareFS) Stat(ctx context.Context, p string) (Entry, error) {
	clean, err := s.clean(p)
	if err != nil {
		return Entry{}, err
	}
	if !s.Access.Caps.List {
		return Entry{}, errDenied
	}
	e, err := s.fs.Stat(ctx, clean)
	if err != nil {
		return e, err
	}
	if s.Access.Caps.OwnOnly && e.Type != "directory" && !s.ownUpload(ctx, clean) {
		return Entry{}, errNotFound
	}
	return e, nil
}

// List lists a folder: without part files, without hidden files unless
// the share shows them, and for Upload Only only what the caller uploaded
// in the last 24 hours.
func (s *ShareFS) List(ctx context.Context, p string) ([]Entry, error) {
	clean, err := s.clean(p)
	if err != nil {
		return nil, err
	}
	if !s.Access.Caps.List {
		return nil, errDenied
	}
	entries, err := s.fs.List(ctx, clean)
	if err != nil {
		return nil, err
	}
	var own map[string]bool
	if s.Access.Caps.OwnOnly {
		own = s.ownUploads(ctx, clean)
	}
	out := entries[:0]
	for _, e := range entries {
		if hostinfo.IsPart(e.Name) || strings.HasPrefix(e.Name, hostinfo.PartPrefix) {
			continue
		}
		if !s.Access.Share.ShowHidden && strings.HasPrefix(e.Name, ".") {
			continue
		}
		if own != nil && !own[e.Name] {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// ownUploads names the files the caller uploaded into folder p of this
// share in the last 24 hours.
func (s *ShareFS) ownUploads(ctx context.Context, p string) map[string]bool {
	out := map[string]bool{}
	rows, err := s.m.DB.Query(ctx, `SELECT path FROM file_transfers WHERE share_id=$1 AND action='upload' AND outcome='success' AND at>now()-interval '24 hours'
 AND (($2<>'' AND user_id::text=$2) OR ($3<>'' AND session=$3 AND user_id IS NULL))`, s.Access.Share.ID, s.Caller.UserID, s.ownSession())
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var f string
		if rows.Scan(&f) == nil && path.Dir(f) == p {
			out[path.Base(f)] = true
		}
	}
	return out
}

// ownSession is what ties a link visitor's uploads to their visit.
func (s *ShareFS) ownSession() string {
	if s.Caller.UserID == "" {
		return s.Caller.Session
	}
	return ""
}

func (s *ShareFS) ownUpload(ctx context.Context, p string) bool {
	return s.ownUploads(ctx, path.Dir(p))[path.Base(p)]
}

// Open opens a file to download. Recording the download is the caller's,
// with Done, once it knows how much was sent.
func (s *ShareFS) Open(ctx context.Context, p string) (File, int64, string, error) {
	clean, err := s.clean(p)
	if err != nil {
		return nil, 0, clean, err
	}
	if !s.Access.Caps.Download {
		s.Refused(ctx, "download", clean, "level does not allow downloads")
		return nil, 0, clean, errDenied
	}
	f, size, err := s.fs.Open(ctx, clean)
	if err == nil && len(s.limits) > 0 {
		f = &throttled{File: f, ctx: ctx, limits: s.limits}
	}
	return f, size, clean, err
}

// Upload is an upload through a ShareFS: quota and maximum file size are
// enforced while it is written; Commit records it.
type ShareUpload struct {
	s        *ShareFS
	u        Writer
	path     string
	replaced int64
	written  atomic.Int64
	limit    int64
	mu       sync.Mutex
	failed   error
}

// Create starts an upload to p. size is the file's size when known (-1
// otherwise), refused at once when over quota or the maximum file size.
// Upload Only callers and opts.Exclusive never replace a file.
func (s *ShareFS) Create(ctx context.Context, p string, size int64, opts CreateOptions) (*ShareUpload, error) {
	clean, err := s.clean(p)
	if err != nil {
		return nil, err
	}
	if clean == "/" {
		return nil, &hostinfo.Error{Status: 400, Message: "The share's folder itself cannot be written"}
	}
	caps := s.Access.Caps
	if !caps.Create {
		s.Refused(ctx, "upload", clean, "level does not allow uploads")
		return nil, errDenied
	}
	var replaced int64
	if existing, err := s.fs.Stat(ctx, clean); err == nil {
		if existing.Type == "directory" {
			return nil, &hostinfo.Error{Status: 409, Message: "A folder with that name already exists"}
		}
		if !caps.Modify || opts.Exclusive {
			if !caps.Modify && !opts.Exclusive {
				s.Refused(ctx, "upload", clean, "level does not allow replacing files")
			}
			return nil, &hostinfo.Error{Status: 409, Message: "A file with that name already exists"}
		}
		replaced = existing.Size
	}
	opts.Exclusive = opts.Exclusive || !caps.Modify
	limit, err := s.uploadLimit(ctx, replaced)
	if err != nil {
		return nil, err
	}
	if size >= 0 && size > limit {
		if mf := s.Access.Share.MaxFileBytes; mf != nil && size > *mf {
			return nil, &hostinfo.Error{Status: 413, Message: fmt.Sprintf("The file is larger than the share's maximum of %d bytes", *mf)}
		}
		s.Refused(ctx, "upload", clean, "over quota")
		return nil, errQuota
	}
	u, err := s.fs.Create(ctx, clean, opts)
	if err != nil {
		return nil, err
	}
	return &ShareUpload{s: s, u: u, path: clean, replaced: replaced, limit: limit}, nil
}

// uploadLimit is how many bytes one upload may write: the room left in
// the quota (plus the size of a file it replaces) and the maximum file
// size, whichever is smaller.
func (s *ShareFS) uploadLimit(ctx context.Context, replaced int64) (int64, error) {
	limit := int64(1) << 62
	sh := s.Access.Share
	if sh.MaxFileBytes != nil {
		limit = *sh.MaxFileBytes
	}
	if sh.QuotaBytes != nil {
		var used int64
		if err := s.m.DB.QueryRow(ctx, `SELECT used_bytes FROM file_shares WHERE id=$1`, sh.ID).Scan(&used); err != nil {
			return 0, err
		}
		room := *sh.QuotaBytes - used + replaced
		if room <= 0 {
			return 0, errQuota
		}
		limit = min(limit, room)
	}
	return limit, nil
}

// WriteAt writes at an offset, refusing anything past the upload's limit.
func (u *ShareUpload) WriteAt(b []byte, off int64) (int, error) {
	end := off + int64(len(b))
	if end > u.limit {
		u.mu.Lock()
		u.failed = errQuota
		if mf := u.s.Access.Share.MaxFileBytes; mf != nil && end > *mf {
			u.failed = &hostinfo.Error{Status: 413, Message: "The file is larger than the share's maximum file size"}
		}
		u.mu.Unlock()
		return 0, u.failed
	}
	n, err := u.u.WriteAt(b, off)
	for {
		cur := u.written.Load()
		if off+int64(n) <= cur || u.written.CompareAndSwap(cur, off+int64(n)) {
			break
		}
	}
	return n, err
}

// Written is the size written so far (the furthest byte).
func (u *ShareUpload) Written() int64 { return u.written.Load() }

// Path is the upload's target.
func (u *ShareUpload) Path() string { return u.path }

// Commit puts the upload in place, counts it against the quota and
// records it.
func (u *ShareUpload) Commit(ctx context.Context) (Entry, error) {
	u.mu.Lock()
	failed := u.failed
	u.mu.Unlock()
	if failed != nil {
		u.u.Abort()
		u.s.Record(ctx, "upload", u.path, u.Written(), "refused: "+failed.Error())
		return Entry{}, failed
	}
	e, err := u.u.Commit(ctx)
	if err != nil {
		u.s.Record(ctx, "upload", u.path, u.Written(), "failed: "+err.Error())
		return e, err
	}
	u.s.m.addUsage(ctx, u.s.Access.Share.ID, e.Size-u.replaced)
	u.s.Record(ctx, "upload", u.path, e.Size, "success")
	return e, nil
}

// Abort drops the upload; interrupted is recorded as a partial transfer.
func (u *ShareUpload) Abort(ctx context.Context, why string) {
	u.u.Abort()
	if why != "" {
		u.s.Record(ctx, "upload", u.path, u.Written(), "partial: "+why)
	}
}

// Mkdir makes a folder.
func (s *ShareFS) Mkdir(ctx context.Context, p string) error {
	clean, err := s.clean(p)
	if err != nil {
		return err
	}
	if !s.Access.Caps.Modify {
		s.Refused(ctx, "mkdir", clean, "level does not allow changes")
		return errDenied
	}
	err = s.fs.Mkdir(ctx, clean)
	s.Record(ctx, "mkdir", clean, 0, outcome(err))
	return err
}

// Rename moves a file or folder inside the share.
func (s *ShareFS) Rename(ctx context.Context, from, to string, overwrite bool) error {
	src, err := s.clean(from)
	if err != nil {
		return err
	}
	dst, err := s.clean(to)
	if err != nil {
		return err
	}
	if !s.Access.Caps.Modify {
		s.Refused(ctx, "rename", src, "level does not allow changes")
		return errDenied
	}
	if src == "/" || dst == "/" {
		return &hostinfo.Error{Status: 400, Message: "The share's folder itself cannot be moved"}
	}
	err = s.fs.Rename(ctx, src, dst, overwrite)
	s.Record(ctx, "rename", src+" → "+dst, 0, outcome(err))
	return err
}

// Remove deletes a file, or a folder (recursive for one that is not
// empty).
func (s *ShareFS) Remove(ctx context.Context, p string, recursive bool) error {
	clean, err := s.clean(p)
	if err != nil {
		return err
	}
	if !s.Access.Caps.Modify {
		s.Refused(ctx, "delete", clean, "level does not allow changes")
		return errDenied
	}
	if clean == "/" {
		return &hostinfo.Error{Status: 400, Message: "The share's folder itself cannot be deleted"}
	}
	e, statErr := s.fs.Stat(ctx, clean)
	err = s.fs.Remove(ctx, clean, recursive)
	s.Record(ctx, "delete", clean, e.Size, outcome(err))
	if err == nil {
		if statErr == nil && e.Type == "file" {
			s.m.addUsage(ctx, s.Access.Share.ID, -e.Size)
		} else if e.Type == "directory" {
			go s.m.rescan(context.WithoutCancel(ctx), s.Access.Share.ID)
		}
	}
	return err
}

func outcome(err error) string {
	if err == nil {
		return "success"
	}
	return "failed: " + err.Error()
}

// Refused records a refusal in Activity (not the audit trail: refusals
// on the wire are generic, here they are specific).
func (s *ShareFS) Refused(ctx context.Context, action, p, why string) {
	s.Record(ctx, action, p, 0, "refused: "+why)
}

// auditActions are recorded in the audit trail too: one entry per file at
// the end of the transfer (§16.4). Listings are not audited.
var auditActions = map[string]bool{"download": true, "upload": true, "mkdir": true, "rename": true, "delete": true}

// Record writes one transfer or change to Activity, and to the audit
// trail when it is a transfer or change that happened or failed.
func (s *ShareFS) Record(ctx context.Context, action, p string, bytes int64, result string) {
	s.m.record(ctx, Transfer{ShareID: s.Access.Share.ID, UserID: s.Caller.UserID, LinkID: s.LinkID, Who: s.Who, Protocol: s.Caller.Protocol,
		Action: action, Path: p, Bytes: bytes, Outcome: result, Addr: s.Caller.Addr.String(), Session: s.Caller.Session})
}

// Transfer is one row of Activity.
type Transfer struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	ShareID  string    `json:"shareId"`
	UserID   string    `json:"userId,omitempty"`
	LinkID   string    `json:"linkId,omitempty"`
	Who      string    `json:"who"`
	Protocol string    `json:"protocol"`
	Action   string    `json:"action"`
	Path     string    `json:"path"`
	Bytes    int64     `json:"bytes"`
	Outcome  string    `json:"outcome"`
	Addr     string    `json:"address"`
	Session  string    `json:"session"`
	Detail   string    `json:"detail,omitempty"`
}

func (m *Module) record(ctx context.Context, t Transfer) {
	ctx = context.WithoutCancel(ctx)
	addr := any(nil)
	if t.Addr != "" && t.Addr != "invalid IP" {
		addr = t.Addr
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO file_transfers(share_id,user_id,link_id,protocol,action,path,bytes,outcome,client_ip,session,who,detail) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		nullable(t.ShareID), nullable(t.UserID), nullable(t.LinkID), t.Protocol, t.Action, t.Path, t.Bytes, t.Outcome, addr, t.Session, t.Who, t.Detail); err != nil {
		slog.ErrorContext(ctx, "File Sharing activity: recording failed", "error", err)
	}
	if !auditActions[t.Action] || strings.HasPrefix(t.Outcome, "refused") {
		return
	}
	category := "change"
	if t.Action == "download" || t.Action == "upload" {
		category = "access"
	}
	result := t.Outcome
	if result != "success" && !strings.HasPrefix(result, "partial") {
		result = "failed"
	}
	if err := platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: t.Who, ActorID: t.UserID, Action: "fileshare." + t.Action, Resource: t.ShareID + ":" + t.Path,
		Outcome: result, Category: category, Address: t.Addr,
		Details: map[string]any{"bytes": t.Bytes, "protocol": t.Protocol, "session": t.Session, "link": t.LinkID, "result": t.Outcome}}); err != nil {
		slog.ErrorContext(ctx, "File Sharing audit: writing failed", "error", err)
	}
}

// addUsage adjusts a share's counted usage by a write WeManageIt made.
func (m *Module) addUsage(ctx context.Context, share string, delta int64) {
	if delta == 0 {
		return
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE file_shares SET used_bytes=greatest(0,used_bytes+$2) WHERE id=$1`, share, delta)
}

// rescan measures a share's usage on its server.
func (m *Module) rescan(ctx context.Context, share string) error {
	s, err := m.Get(ctx, share)
	if err != nil || s.State != "active" || s.Source == "remote" || !s.HostManagement {
		return err
	}
	b, err := m.backend(ctx, s)
	if err != nil {
		return err
	}
	a, ok := b.(*agentFS)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	size, _, err := a.usage(ctx)
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `UPDATE file_shares SET used_bytes=$2,used_at=now() WHERE id=$1`, share, size)
	return err
}

// scanAll measures every active share on a server, at most once an hour
// each, and prunes Activity older than 90 days.
func (m *Module) scanAll(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM file_transfers WHERE at<now()-interval '90 days'`)
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM file_shares WHERE state='active' AND source<>'remote' AND (used_at IS NULL OR used_at<now()-interval '1 hour') ORDER BY used_at NULLS FIRST LIMIT 200`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if err := m.rescan(ctx, id); err != nil && !errors.Is(err, context.Canceled) {
			slog.ErrorContext(ctx, "File Sharing usage scan failed", "share_id", id, "error", err)
		}
	}
}
