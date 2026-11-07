package flows

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

func (m *Module) registerBinary(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flow-runs/{job}/files/{file}", m.runFile)
	mux.HandleFunc("GET /api/flows/{id}/pinned-files/{file}", m.pinnedFile)
	mux.HandleFunc("POST /api/flows/{id}/pinned-files", m.pinFile)
	mux.HandleFunc("POST /api/flows/settings/binary/test", m.testBinaryStore)
}

// runFile serves a file a run's items carry.
func (m *Module) runFile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var ok bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM flow_binary_refs WHERE job_id::text=$1 AND file_id::text=$2)`, r.PathValue("job"), r.PathValue("file")).Scan(&ok)
	if !ok {
		platform.Error(w, 404, "The run has no such file")
		return
	}
	m.serveFile(w, r, r.PathValue("file"))
}

// pinnedFile serves a file in a Flow's pinned data.
func (m *Module) pinnedFile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, err := m.load(r.Context(), "", r.PathValue("id")); err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	var ok bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM flow_binary_refs WHERE flow_id::text=$1 AND file_id::text=$2)`, r.PathValue("id"), r.PathValue("file")).Scan(&ok)
	if !ok {
		platform.Error(w, 404, "The Flow has no such pinned file")
		return
	}
	m.serveFile(w, r, r.PathValue("file"))
}

// inlineTypes are the types previews show as they are; text-like types
// are shown as plain text, and everything else is only downloaded.
var inlineTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "application/pdf": true}

// previewKind is how node details can show a type: image, pdf, audio,
// video, text, or "" (download only). SVG and HTML are text, never
// rendered.
func previewKind(t string) string {
	switch {
	case t == "application/pdf":
		return "pdf"
	case inlineTypes[t]:
		return "image"
	case strings.HasPrefix(t, "audio/"):
		return "audio"
	case strings.HasPrefix(t, "video/"):
		return "video"
	case strings.HasPrefix(t, "text/"), t == "application/json", t == "application/xml", t == "application/x-ndjson", t == "application/yaml",
		t == "application/x-yaml", t == "application/javascript", t == "application/sql", t == "image/svg+xml", strings.HasSuffix(t, "+json"), strings.HasSuffix(t, "+xml"):
		return "text"
	}
	return ""
}

// serveFile sends a stored file: as a download, or with ?inline=1 as a
// preview its kind allows. Files never run with the app's origin: the
// response is sandboxed and not sniffed, and text is always text/plain.
func (m *Module) serveFile(w http.ResponseWriter, r *http.Request, id string) {
	f, err := m.binaryFile(r.Context(), id, "")
	if err != nil {
		platform.Error(w, 404, "No such file")
		return
	}
	rc, err := m.openBinary(r.Context(), f)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	defer rc.Close()
	kind := previewKind(f.MimeType)
	inline := r.URL.Query().Get("inline") == "1" && kind != ""
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=300")
	h.Set("X-WMI-Content-Type", f.MimeType)
	disposition := "attachment"
	switch {
	case !inline:
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Security-Policy", "sandbox")
	case kind == "text":
		disposition = "inline"
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	case kind == "pdf":
		// The browser's PDF viewer does not run in a sandboxed document;
		// the type is fixed and nothing else may load.
		disposition = "inline"
		h.Set("Content-Type", "application/pdf")
		h.Set("Content-Security-Policy", "default-src 'none'; object-src 'self'; plugin-types application/pdf")
	default:
		disposition = "inline"
		h.Set("Content-Type", f.MimeType)
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	name := f.FileName
	if name == "" {
		name = "file"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	h.Set("Content-Length", strconv.FormatInt(f.Size, 10))
	_, _ = io.Copy(w, rc)
}

// pinFile uploads a file for a Flow's pinned data: the multipart field
// file. The reference it returns goes into an item's binary.
func (m *Module) pinFile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	limit := m.settings(r.Context()).Binary.maxFile()
	r.Body = http.MaxBytesReader(w, r.Body, limit+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		platform.Error(w, 400, "Send the file as multipart form data, in the field file")
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			platform.Error(w, 400, "Send the file as multipart form data, in the field file")
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		ref, err := m.writeBinary(r.Context(), f.WorkspaceID, "", nil, part, part.FileName(), part.Header.Get("Content-Type"))
		part.Close()
		var mbe *http.MaxBytesError
		if errors.Is(err, ErrBinaryLimit) || errors.As(err, &mbe) {
			platform.Error(w, 413, "The file is over the "+mib(limit)+" limit for one file")
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not store the file")
			return
		}
		m.referBinary(r.Context(), f.WorkspaceID, "", f.ID, []string{ref.ID})
		platform.Audit(m.DB, r, "flow.pin_file", f.ID, "success")
		platform.JSON(w, 200, ref)
		return
	}
}

// testBinaryStore writes, reads back and removes a small file in a store.
func (m *Module) testBinaryStore(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in BinarySettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := m.checkStore(ctx, in); err != nil {
		platform.JSON(w, 200, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	platform.JSON(w, 200, map[string]any{"ok": true, "message": "Wrote, read back and removed a test file"})
}
