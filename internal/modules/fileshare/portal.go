package fileshare

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
)

// RegisterPortal adds the File Share page's API (/files-api/…) to mux,
// which the server wraps in session authentication. Every handler checks
// the caller's grants itself: the File Share page is for anyone with a
// grant, Share Users included.
func (m *Module) RegisterPortal(mux *http.ServeMux) {
	mux.HandleFunc("GET /files-api/me", m.portalMe)
	mux.HandleFunc("GET /files-api/shares/{slug}/list", m.portalList)
	mux.HandleFunc("GET /files-api/shares/{slug}/download", m.portalDownload)
	mux.HandleFunc("GET /files-api/shares/{slug}/zip", m.portalZip)
	mux.HandleFunc("POST /files-api/shares/{slug}/change", m.portalChange)
	mux.HandleFunc("POST /files-api/shares/{slug}/uploads", m.portalUploadStart)
	mux.HandleFunc("PATCH /files-api/uploads/{id}", m.portalUploadPiece)
	mux.HandleFunc("POST /files-api/uploads/{id}/commit", m.portalUploadCommit)
	mux.HandleFunc("DELETE /files-api/uploads/{id}", m.portalUploadAbort)
	mux.HandleFunc("GET /files-api/shares/{slug}/links", m.portalLinks)
	mux.HandleFunc("POST /files-api/shares/{slug}/links", m.portalCreateLink)
	mux.HandleFunc("POST /files-api/shares/{slug}/links/{link}/revoke", m.portalRevokeLink)
	mux.HandleFunc("GET /files-api/access", m.myAccess)
	mux.HandleFunc("POST /files-api/access", m.addMyAccess)
	mux.HandleFunc("POST /files-api/access/{secret}/revoke", m.revokeMyAccess)
	mux.HandleFunc("/files-api/", func(w http.ResponseWriter, r *http.Request) { platform.Error(w, 404, "Route not found") })
}

// callerOf is the signed-in person on the File Share page.
func callerOf(r *http.Request, protocol string) Caller {
	u := platform.CurrentUser(r)
	addr, _ := netip.ParseAddr(platform.ClientIP(r))
	return Caller{UserID: u.ID, Username: u.Username, Protocol: protocol, Addr: addr}
}

// PortalMe is the File Share page's start: the account and its shares.
type PortalMe struct {
	User struct {
		ID          string `json:"id"`
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Kind        string `json:"kind"`
	} `json:"user"`
	Shares []PortalShare `json:"shares"`
	// Title and HelpText come from the File Share page settings.
	Title    string `json:"title"`
	HelpText string `json:"helpText"`
	// Manage says whether the account manages shares in the main app (File
	// sharing management, or a Manage grant), for its File Sharing pages.
	Manage bool `json:"manage"`
	// Connect lists the file programs the account's shares allow, with
	// where they listen (My Access).
	Connect []Connect `json:"connect"`
}

// PortalShare is a share on the File Share page: never its server or
// folder, which are the administrator's business.
type PortalShare struct {
	Slug        string     `json:"slug"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Level       string     `json:"level"`
	Caps        Caps       `json:"caps"`
	Expires     *time.Time `json:"expires"`
	UsedBytes   int64      `json:"usedBytes"`
	QuotaBytes  *int64     `json:"quotaBytes"`
	Protocols   []string   `json:"protocols"`
	Unavailable string     `json:"unavailable,omitempty"`
	Uploaded    int        `json:"uploadedToday"`
}

func portalShare(a Access) PortalShare {
	return PortalShare{Slug: a.Share.Slug, Name: a.Share.Name, Description: a.Share.Description, Level: a.Level, Caps: a.Caps, Expires: a.Expires,
		UsedBytes: a.Share.UsedBytes, QuotaBytes: a.Share.QuotaBytes, Protocols: a.Share.Protocols, Unavailable: a.Unavailable}
}

func (m *Module) portalMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	var me PortalMe
	if err := m.DB.QueryRow(ctx, `SELECT id::text,username,coalesce(display_name,''),kind FROM users WHERE id::text=$1`, u.ID).Scan(&me.User.ID, &me.User.Username, &me.User.DisplayName, &me.User.Kind); err != nil {
		platform.Error(w, 401, "Please sign in")
		return
	}
	m.applyPending(ctx)
	me.Title = "File Share"
	m.pageSettings(ctx, &me)
	list, err := m.Accessible(ctx, callerOf(r, "web"))
	if err != nil {
		fail(w, err)
		return
	}
	me.Shares = []PortalShare{}
	me.Manage = m.manager(r)
	for _, a := range list {
		ps := portalShare(a)
		if a.Level == "manage" {
			me.Manage = true
		}
		if a.Caps.OwnOnly {
			_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM file_transfers WHERE share_id=$1 AND user_id::text=$2 AND action='upload' AND outcome='success' AND at>now()-interval '24 hours'`, a.Share.ID, u.ID).Scan(&ps.Uploaded)
		}
		me.Shares = append(me.Shares, ps)
	}
	me.Connect = m.connect(r, me.Shares)
	platform.JSON(w, 200, me)
}

// pageSettings fills the File Share page's title and help text (phase F4
// adds the settings).
var pageSettingsHook func(ctx context.Context, m *Module, me *PortalMe)

func (m *Module) pageSettings(ctx context.Context, me *PortalMe) {
	if pageSettingsHook != nil {
		pageSettingsHook(ctx, m, me)
	}
}

// portalShareFS opens the share named in the path for the caller.
func (m *Module) portalShareFS(w http.ResponseWriter, r *http.Request) (*ShareFS, bool) {
	c := callerOf(r, "web")
	a, err := m.AccessTo(r.Context(), c, r.PathValue("slug"))
	if err != nil {
		fail(w, err)
		return nil, false
	}
	s, err := m.OpenShare(r.Context(), a, c)
	if err != nil {
		fail(w, err)
		return nil, false
	}
	return s, true
}

// Listing is a folder of a share on the File Share page.
type Listing struct {
	Path    string      `json:"path"`
	Entries []Entry     `json:"entries"`
	Share   PortalShare `json:"share"`
}

func (m *Module) portalList(w http.ResponseWriter, r *http.Request) {
	s, ok := m.portalShareFS(w, r)
	if !ok {
		return
	}
	p, err := CleanPath(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	entries, err := s.List(r.Context(), p)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, Listing{Path: p, Entries: entries, Share: portalShare(s.Access)})
}

// attachment sets the headers of a download: always an attachment, never
// sniffed, never cached, so an uploaded page never runs on Core's origin.
func attachment(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", asciiName(name), extValue(name)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
}

func asciiName(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c < 0x20 || c > 0x7e || c == '"' || c == '\\' {
			b.WriteByte('_')
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func extValue(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// byteRange parses a single "bytes=a-b" range of a file of size bytes.
func byteRange(h string, size int64) (start, length int64, ok bool) {
	spec, found := strings.CutPrefix(h, "bytes=")
	if !found || strings.Contains(spec, ",") {
		return 0, 0, false
	}
	a, b, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, false
	}
	switch {
	case a == "":
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		n = min(n, size)
		return size - n, n, true
	default:
		s, err := strconv.ParseInt(a, 10, 64)
		if err != nil || s < 0 || s >= size {
			return 0, 0, false
		}
		e := size - 1
		if b != "" {
			if e, err = strconv.ParseInt(b, 10, 64); err != nil || e < s {
				return 0, 0, false
			}
			e = min(e, size-1)
		}
		return s, e - s + 1, true
	}
}

// ServeDownload sends a file of a share as an attachment, a single Range
// when asked, and records the download with how much was sent.
func (s *ShareFS) ServeDownload(w http.ResponseWriter, r *http.Request, p string) {
	ctx := r.Context()
	f, size, clean, err := s.Open(ctx, p)
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	attachment(w, path.Base(clean))
	w.Header().Set("Accept-Ranges", "bytes")
	start, length := int64(0), size
	status := 200
	if h := r.Header.Get("Range"); h != "" {
		if a, n, ok := byteRange(h, size); ok {
			start, length, status = a, n, 206
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", a, a+n-1, size))
		} else if size > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			platform.Error(w, 416, "Range not satisfiable")
			return
		}
	}
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		s.Record(ctx, "download", clean, 0, "failed: "+err.Error())
		return
	}
	out := &cappedWriter{w: extending(w), left: length}
	n, err := f.WriteTo(out)
	if errors.Is(err, errCapped) {
		err = nil
	}
	result := "success"
	switch {
	case err != nil:
		result = "partial: " + err.Error()
	case n < length:
		result = "partial: the file shrank"
	case status == 206:
		result = "success"
	}
	s.Record(ctx, "download", clean, n, result)
}

var errCapped = errors.New("download reached its size")

type cappedWriter struct {
	w    io.Writer
	left int64
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	over := int64(len(p)) > c.left
	if over {
		p = p[:c.left]
	}
	n, err := c.w.Write(p)
	c.left -= int64(n)
	if err == nil && over {
		err = errCapped
	}
	return n, err
}

// extending moves a response's write deadline on while a long transfer
// runs.
func extending(w http.ResponseWriter) io.Writer {
	return &deadlineWriter{w: w, rc: http.NewResponseController(w)}
}

type deadlineWriter struct {
	w    io.Writer
	rc   *http.ResponseController
	last time.Time
}

func (d *deadlineWriter) Write(p []byte) (int, error) {
	if now := time.Now(); now.Sub(d.last) > 15*time.Second {
		_ = d.rc.SetWriteDeadline(now.Add(2 * time.Minute))
		_ = d.rc.SetReadDeadline(now.Add(2 * time.Minute))
		d.last = now
	}
	return d.w.Write(p)
}

type deadlineReader struct {
	r    io.Reader
	rc   *http.ResponseController
	last time.Time
}

func (d *deadlineReader) Read(p []byte) (int, error) {
	if now := time.Now(); now.Sub(d.last) > 15*time.Second {
		_ = d.rc.SetReadDeadline(now.Add(2 * time.Minute))
		_ = d.rc.SetWriteDeadline(now.Add(2 * time.Minute))
		d.last = now
	}
	return d.r.Read(p)
}

func (m *Module) portalDownload(w http.ResponseWriter, r *http.Request) {
	s, ok := m.portalShareFS(w, r)
	if !ok {
		return
	}
	s.ServeDownload(w, r, r.URL.Query().Get("path"))
}

// Zip limits: a folder download stops at these (§16.2).
const (
	maxZipBytes   = 10 << 30
	maxZipEntries = 100_000
)

// ServeZip streams a folder of a share as a zip, up to maxZipBytes of
// content and maxZipEntries entries; hidden and part files stay out.
func (s *ShareFS) ServeZip(w http.ResponseWriter, r *http.Request, p string) {
	ctx := r.Context()
	clean, err := s.clean(p)
	if err != nil {
		fail(w, err)
		return
	}
	if !s.Access.Caps.Download {
		s.Refused(ctx, "download", clean, "level does not allow downloads")
		fail(w, errDenied)
		return
	}
	if e, err := s.fs.Stat(ctx, clean); err != nil || e.Type != "directory" {
		if err == nil {
			err = &hostinfo.Error{Status: 400, Message: "Only folders download as a zip"}
		}
		fail(w, err)
		return
	}
	name := path.Base(clean)
	if clean == "/" {
		name = s.Access.Share.Slug
	}
	attachment(w, name+".zip")
	w.Header().Set("Content-Type", "application/zip")
	zw := zip.NewWriter(extending(w))
	var total int64
	entries := 0
	result := "success"
	var walk func(dir, prefix string) error
	walk = func(dir, prefix string) error {
		list, err := s.List(ctx, dir)
		if err != nil {
			return err
		}
		for _, e := range list {
			if entries++; entries > maxZipEntries {
				return fmt.Errorf("stopped at %d entries", maxZipEntries)
			}
			full := path.Join(dir, e.Name)
			switch e.Type {
			case "directory":
				if _, err := zw.Create(prefix + e.Name + "/"); err != nil {
					return err
				}
				if err := walk(full, prefix+e.Name+"/"); err != nil {
					return err
				}
			case "file":
				if total+e.Size > maxZipBytes {
					return fmt.Errorf("stopped at the 10 GiB folder download limit")
				}
				f, _, err := s.fs.Open(ctx, full)
				if err != nil {
					continue
				}
				hw, err := zw.CreateHeader(&zip.FileHeader{Name: prefix + e.Name, Method: zip.Deflate, Modified: e.Modified})
				if err == nil {
					var n int64
					n, err = io.Copy(hw, io.LimitReader(f, e.Size))
					total += n
				}
				f.Close()
				if err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(clean, ""); err != nil {
		result = "partial: " + err.Error()
	}
	_ = zw.Close()
	s.Record(ctx, "download", clean+" (zip)", total, result)
}

func (m *Module) portalZip(w http.ResponseWriter, r *http.Request) {
	s, ok := m.portalShareFS(w, r)
	if !ok {
		return
	}
	s.ServeZip(w, r, r.URL.Query().Get("path"))
}

// ChangeInput is a change on the File Share page.
type ChangeInput struct {
	Action    string `json:"action"` // mkdir, rename, move, delete
	Path      string `json:"path"`
	Target    string `json:"target"`
	Recursive bool   `json:"recursive"`
}

func (m *Module) portalChange(w http.ResponseWriter, r *http.Request) {
	s, ok := m.portalShareFS(w, r)
	if !ok {
		return
	}
	var in ChangeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var err error
	switch in.Action {
	case "mkdir":
		err = s.Mkdir(ctx, in.Path)
	case "rename", "move":
		err = s.Rename(ctx, in.Path, in.Target, false)
	case "delete":
		err = s.Remove(ctx, in.Path, in.Recursive)
	default:
		err = badRequest("action must be mkdir, rename, move or delete")
	}
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// PortalUploadInput starts or resumes an upload into a share. Replace
// replaces an existing file (Read and Write); without it an existing name
// is refused with 409 and the page offers to keep both or skip.
type PortalUploadInput struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Replace bool   `json:"replace"`
}

func (s *ShareFS) place() (place, error) {
	a, ok := s.fs.(*agentFS)
	if !ok {
		return place{}, &hostinfo.Error{Status: 501, Message: "Resumable uploads are not available for this share; use a protocol"}
	}
	return place{agent: a.agent, root: a.root, env: s.Access.Share.EnvironmentID, share: s.Access.Share.ID}, nil
}

// StartUpload begins, or resumes, a resumable upload into the share.
func (s *ShareFS) StartUpload(ctx context.Context, owner string, in PortalUploadInput) (Upload, error) {
	clean, err := s.clean(in.Path)
	if err != nil {
		return Upload{}, err
	}
	if !s.Access.Caps.Create {
		s.Refused(ctx, "upload", clean, "level does not allow uploads")
		return Upload{}, errDenied
	}
	if in.Size < 0 {
		return Upload{}, badRequest("Size must not be negative")
	}
	var replaced int64
	if e, err := s.fs.Stat(ctx, clean); err == nil {
		if e.Type == "directory" || !in.Replace || !s.Access.Caps.Modify {
			return Upload{}, &hostinfo.Error{Status: 409, Message: "A file or folder with that name already exists"}
		}
		replaced = e.Size
	}
	limit, err := s.uploadLimit(ctx, replaced)
	if err != nil {
		return Upload{}, err
	}
	if in.Size > limit {
		if mf := s.Access.Share.MaxFileBytes; mf != nil && in.Size > *mf {
			return Upload{}, &hostinfo.Error{Status: 413, Message: fmt.Sprintf("The file is larger than the share's maximum of %d bytes", *mf)}
		}
		s.Refused(ctx, "upload", clean, "over quota")
		return Upload{}, errQuota
	}
	pl, err := s.place()
	if err != nil {
		return Upload{}, err
	}
	up, err := s.m.startUpload(ctx, pl, owner, clean, in.Size, UploadOptions{Create: !in.Replace})
	return up, err
}

// uploadShare finds the share of an upload the caller started, and opens
// it for the caller again, so a grant revoked meanwhile stops the upload.
func (m *Module) uploadShare(w http.ResponseWriter, r *http.Request) (*ShareFS, string, bool) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	id := r.PathValue("id")
	var slug string
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT s.slug FROM file_upload_parts p JOIN file_shares s ON s.id=p.share_id WHERE p.id=$1 AND p.user_id::text=$2`, id, u.ID).Scan(&slug) != nil {
		platform.Error(w, 404, "Upload not found; start it again")
		return nil, "", false
	}
	c := callerOf(r, "web")
	a, err := m.AccessTo(ctx, c, slug)
	if err != nil {
		fail(w, err)
		return nil, "", false
	}
	s, err := m.OpenShare(ctx, a, c)
	if err != nil {
		fail(w, err)
		return nil, "", false
	}
	if !s.Access.Caps.Create {
		fail(w, errDenied)
		return nil, "", false
	}
	return s, id, true
}

func uploadError(w http.ResponseWriter, err error) {
	var off *Offset
	if errors.As(err, &off) {
		platform.JSON(w, 409, map[string]any{"error": off.Error(), "received": off.Received})
		return
	}
	fail(w, err)
}

func (m *Module) portalUploadStart(w http.ResponseWriter, r *http.Request) {
	s, ok := m.portalShareFS(w, r)
	if !ok {
		return
	}
	var in PortalUploadInput
	if !platform.Decode(w, r, &in) {
		return
	}
	up, err := s.StartUpload(r.Context(), s.Caller.UserID, in)
	if err != nil {
		uploadError(w, err)
		return
	}
	platform.JSON(w, 200, up)
}

func (m *Module) portalUploadPiece(w http.ResponseWriter, r *http.Request) {
	s, id, ok := m.uploadShare(w, r)
	if !ok {
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		platform.Error(w, 400, "offset (the bytes already sent) is required")
		return
	}
	pl, err := s.place()
	if err != nil {
		fail(w, err)
		return
	}
	body := &deadlineReader{r: r.Body, rc: http.NewResponseController(w)}
	up, err := m.writeUpload(r.Context(), pl, s.Caller.UserID, id, offset, r.ContentLength, body)
	if err != nil {
		uploadError(w, err)
		return
	}
	platform.JSON(w, 200, up)
}

// UploadCommitInput finishes an upload; SHA256 (hex), when sent, must
// match what Core received.
type UploadCommitInput struct {
	SHA256 string `json:"sha256,omitempty"`
}

func (m *Module) portalUploadCommit(w http.ResponseWriter, r *http.Request) {
	s, id, ok := m.uploadShare(w, r)
	if !ok {
		return
	}
	var in UploadCommitInput
	if !platform.Decode(w, r, &in) {
		return
	}
	pl, err := s.place()
	if err != nil {
		fail(w, err)
		return
	}
	ctx := r.Context()
	var target string
	_ = m.DB.QueryRow(ctx, `SELECT path FROM file_upload_parts WHERE id=$1`, id).Scan(&target)
	var replaced int64
	if e, err := s.fs.Stat(ctx, target); err == nil && e.Type == "file" {
		replaced = e.Size
	}
	entry, up, err := m.commitUpload(ctx, pl, s.Caller.UserID, id, in.SHA256)
	var off *Offset
	if up.Path != "" && !errors.As(err, &off) {
		if err == nil {
			m.addUsage(ctx, s.Access.Share.ID, up.Size-replaced)
		}
		s.Record(ctx, "upload", up.Path, up.Size, outcome(err))
	}
	if err != nil {
		uploadError(w, err)
		return
	}
	out := Entry{Name: path.Base(up.Path), Type: "file", Size: up.Size}
	if entry != nil {
		out = Entry{Name: entry.Name, Type: entry.Type, Size: entry.Size, Modified: entry.Modified}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) portalUploadAbort(w http.ResponseWriter, r *http.Request) {
	s, id, ok := m.uploadShare(w, r)
	if !ok {
		return
	}
	pl, err := s.place()
	if err != nil {
		fail(w, err)
		return
	}
	if err := m.abortUpload(r.Context(), pl, s.Caller.UserID, id); err != nil {
		uploadError(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
