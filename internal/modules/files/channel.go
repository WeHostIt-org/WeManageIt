package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/filechannel"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/fileshare"
	"wemanageit/internal/platform"
)

// channelBackend makes changes through the server's file channel, and
// through host tasks when its agent predates channels. Either way the agent
// applies them with package hostinfo.
type channelBackend struct {
	share *fileshare.Module
	tasks *agentBackend
}

func (b *channelBackend) change(ctx context.Context, action, p string, c hostinfo.Change, content string) (*hostinfo.Entry, error) {
	if action == "write" {
		return b.tasks.change(ctx, action, p, c, content)
	}
	ch, release, err := b.share.Channel(ctx, b.tasks.agent, false)
	if errors.Is(err, filechannel.ErrUnsupported) {
		return b.tasks.change(ctx, action, p, c, content)
	}
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	entry, err := ch.Change(ctx, action, p, c)
	return entry, agentStatus(err)
}

// agentStatus keeps the statuses the Files tab answers with for a host
// error, as for host tasks: anything else from the agent is a 502.
func agentStatus(err error) error {
	var h *hostinfo.Error
	if errors.As(err, &h) && h.Status != 400 && h.Status != 403 && h.Status != 404 && h.Status != 409 && h.Status != 413 {
		return &hostinfo.Error{Status: 502, Message: h.Message}
	}
	return err
}

// extendDeadlines moves a request's read and write deadlines on while a
// transfer runs, so a large file is not cut off by the server's timeouts.
type extendDeadlines struct {
	rc   *http.ResponseController
	last time.Time
}

func (e *extendDeadlines) extend() {
	if now := time.Now(); now.Sub(e.last) > 15*time.Second {
		_ = e.rc.SetReadDeadline(now.Add(2 * time.Minute))
		_ = e.rc.SetWriteDeadline(now.Add(2 * time.Minute))
		e.last = now
	}
}

type extendingReader struct {
	io.Reader
	e *extendDeadlines
}

func (r extendingReader) Read(p []byte) (int, error) { r.e.extend(); return r.Reader.Read(p) }

type extendingWriter struct {
	io.Writer
	e *extendDeadlines
}

func (w extendingWriter) Write(p []byte) (int, error) { w.e.extend(); return w.Writer.Write(p) }

func longBody(w http.ResponseWriter, r *http.Request) io.Reader {
	return extendingReader{r.Body, &extendDeadlines{rc: http.NewResponseController(w)}}
}

// streamWrite stores a PUT content upload through the file channel, with
// no size limit: into a part file, verified and committed with the same
// checks as a host task's write. It reports false, having answered
// nothing, when the agent predates channels.
func (m *Module) streamWrite(w http.ResponseWriter, r *http.Request, tasks *agentBackend, target string) bool {
	q := r.URL.Query()
	p, err := changeable(q.Get("path"))
	if err != nil {
		fail(w, err)
		return true
	}
	_, release, err := m.Share.Channel(r.Context(), tasks.agent, false)
	if errors.Is(err, filechannel.ErrUnsupported) {
		return false
	}
	if err != nil {
		fail(w, err)
		return true
	}
	release()
	c := hostinfo.Change{Mode: q.Get("mode"), Expect: q.Get("expect"), Create: q.Get("create") == "1"}
	action := "files.upload"
	if c.Expect != "" {
		action = "files.edit"
	}
	entry, n, err := m.Share.Stream(r.Context(), tasks.agent, p, c, longBody(w, r))
	err = agentStatus(err)
	m.audit(r, action, target, p, err, map[string]any{"bytes": n})
	if err != nil {
		fail(w, err)
		return true
	}
	platform.JSON(w, 200, Changed{Entry: entry})
	return true
}

// agentDownload streams a file from an agent-managed server: through the
// file channel without a size limit, or as a host task's read (8 MiB) when
// the agent predates channels. Browsing's switch (Host Management) is
// enough, as for reading a file. Audited as host.download.
func (m *Module) agentDownload(w http.ResponseWriter, r *http.Request) {
	env, agent, ok := m.agentEnv(w, r)
	if !ok {
		return
	}
	s, err := m.settings(r.Context(), env.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load file settings")
		return
	}
	if !s.HostManagement {
		platform.Error(w, 403, "Host management is disabled for this environment")
		return
	}
	p, err := hostinfo.CleanPath(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	outcome := "failed"
	defer func() { platform.Audit(m.DB, r, "host.download", env.ID+":"+p, outcome) }()
	var ch *filechannel.Client
	release := func() {}
	err = filechannel.ErrUnsupported
	if m.Share != nil {
		ch, release, err = m.Share.Channel(r.Context(), agent, true)
	}
	if errors.Is(err, filechannel.ErrUnsupported) {
		if m.downloadByTask(w, r, agent, p) {
			outcome = "success"
		}
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	defer release()
	f, err := ch.Open(p)
	if err != nil {
		fail(w, agentStatus(filechannel.HostError(err)))
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		fail(w, agentStatus(filechannel.HostError(err)))
		return
	}
	if serveFile(w, f, path.Base(p), info.Size()) {
		outcome = "success"
	}
}

// maxUnsized bounds a download whose file reports no size (pseudo-files
// under /proc and /sys), which is sent without Content-Length.
const maxUnsized = 64 << 20

// serveFile sends src, a file Stat reported size bytes for, as an
// attachment. A file with a size is sent as that many bytes, as it stood
// when the download started, also when it grows meanwhile (a log); one that
// shrinks fails. A file of size 0 may be a pseudo-file whose content has no
// size: it is streamed without Content-Length, up to maxUnsized.
func serveFile(w http.ResponseWriter, src io.WriterTo, name string, size int64) bool {
	unsized := size <= 0
	if unsized {
		size = maxUnsized
		attachment(w, name, -1)
	} else {
		attachment(w, name, size)
	}
	out := &cappedWriter{w: extendingWriter{w, &extendDeadlines{rc: http.NewResponseController(w)}}, left: size}
	n, err := src.WriteTo(out)
	switch {
	case errors.Is(err, errCapped):
		// Grown since: the size it had was sent. Unsized: cut off.
		return !unsized
	case err != nil:
		return false
	default:
		return unsized || n == size
	}
}

var errCapped = errors.New("download reached its size")

// cappedWriter writes at most left bytes, then stops the copy with
// errCapped.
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

func attachment(w http.ResponseWriter, name string, size int64) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", sanitize(name), extValue(name)))
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
}

// extValue encodes a header parameter value as RFC 5987 (ext-value):
// every byte but attr-char is percent-encoded.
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

// downloadByTask is the download for agents without the file channel: a
// host task's read, at most hostinfo.MaxFileBytes.
func (m *Module) downloadByTask(w http.ResponseWriter, r *http.Request, agent, p string) bool {
	if m.Environments.AgentHost == nil {
		platform.Error(w, 502, "Agent transport unavailable")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	res, err := m.Environments.AgentHost(ctx, agent, "read", p)
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			platform.Error(w, 502, "Upgrade this server's agent to use host management")
			return false
		}
		platform.Error(w, 502, err.Error())
		return false
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 12<<20))
	if err != nil {
		platform.Error(w, 502, "Host request interrupted")
		return false
	}
	if res.StatusCode != 200 {
		status := res.StatusCode
		if status != 400 && status != 403 && status != 404 {
			status = 502
		}
		platform.Error(w, status, decodeMessage(b, "Host request failed"))
		return false
	}
	var file hostinfo.File
	if json.Unmarshal(b, &file) != nil {
		platform.Error(w, 502, "Invalid agent response")
		return false
	}
	attachment(w, path.Base(p), int64(len(file.Content)))
	_, err = w.Write(file.Content)
	return err == nil
}

// UploadInput starts or resumes a resumable upload.
type UploadInput struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	// Create refuses to replace an existing file (409).
	Create bool `json:"create,omitempty"`
	// Mode is a new file's octal mode; a replaced file keeps its own.
	Mode string `json:"mode,omitempty"`
}

// UploadCommit finishes an upload; SHA256 (hex), when sent, must match
// what Core received.
type UploadCommit struct {
	SHA256 string `json:"sha256,omitempty"`
}

// uploadBackend checks both switches and that the agent has channels.
func (m *Module) uploadBackend(w http.ResponseWriter, r *http.Request) (*channelBackend, string, bool) {
	be, target, ok := m.agentBackend(w, r)
	if !ok {
		return nil, "", false
	}
	cb, ok := be.(*channelBackend)
	if !ok {
		platform.Error(w, 501, "Resumable uploads are not available on this Core; upload the file in one piece")
		return nil, "", false
	}
	return cb, target, true
}

func uploadFail(w http.ResponseWriter, err error) {
	var off *fileshare.Offset
	switch {
	case errors.As(err, &off):
		platform.JSON(w, 409, map[string]any{"error": off.Error(), "received": off.Received})
	case errors.Is(err, filechannel.ErrUnsupported):
		platform.Error(w, 501, "This server's agent predates resumable uploads; upload the file in one piece, or upgrade the agent")
	default:
		fail(w, agentStatus(err))
	}
}

func (m *Module) uploadStart(w http.ResponseWriter, r *http.Request) {
	cb, _, ok := m.uploadBackend(w, r)
	if !ok {
		return
	}
	var in UploadInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := changeable(in.Path)
	if err != nil {
		fail(w, err)
		return
	}
	up, err := m.Share.StartUpload(r.Context(), cb.tasks.agent, cb.tasks.env, platform.CurrentUser(r).ID, p, in.Size, fileshare.UploadOptions{Create: in.Create, Mode: in.Mode})
	if err != nil {
		uploadFail(w, err)
		return
	}
	platform.JSON(w, 200, up)
}

func (m *Module) uploadPiece(w http.ResponseWriter, r *http.Request) {
	cb, _, ok := m.uploadBackend(w, r)
	if !ok {
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		platform.Error(w, 400, "offset (the bytes already sent) is required")
		return
	}
	up, err := m.Share.WriteUpload(r.Context(), cb.tasks.agent, cb.tasks.env, platform.CurrentUser(r).ID, r.PathValue("upload"), offset, r.ContentLength, longBody(w, r))
	if err != nil {
		uploadFail(w, err)
		return
	}
	platform.JSON(w, 200, up)
}

func (m *Module) uploadCommit(w http.ResponseWriter, r *http.Request) {
	cb, target, ok := m.uploadBackend(w, r)
	if !ok {
		return
	}
	var in UploadCommit
	if !platform.Decode(w, r, &in) {
		return
	}
	entry, up, err := m.Share.CommitUpload(r.Context(), cb.tasks.agent, cb.tasks.env, platform.CurrentUser(r).ID, r.PathValue("upload"), in.SHA256)
	var off *fileshare.Offset
	if up.Path != "" && !errors.As(err, &off) {
		m.audit(r, "files.upload", target, up.Path, agentStatus(err), map[string]any{"bytes": up.Size, "resumable": true})
	}
	if err != nil {
		uploadFail(w, err)
		return
	}
	platform.JSON(w, 200, Changed{Entry: entry})
}

// uploadAbort ends a cancelled upload: the part file is removed from the
// server at once instead of after a day. Needs the same switches as the
// upload; an upload already gone is not an error.
func (m *Module) uploadAbort(w http.ResponseWriter, r *http.Request) {
	cb, _, ok := m.uploadBackend(w, r)
	if !ok {
		return
	}
	if err := m.Share.AbortUpload(r.Context(), cb.tasks.agent, cb.tasks.env, platform.CurrentUser(r).ID, r.PathValue("upload")); err != nil {
		uploadFail(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
