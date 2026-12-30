package docs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Attachment is an image or a file stored with a page.
type Attachment struct {
	ID          string `json:"id"`
	URL         string `json:"url"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	// Kind is image (shown on the page) or file (downloaded).
	Kind   string `json:"kind"`
	Size   int    `json:"size"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	// Optimised says the page shows a copy (smaller, or without the
	// image's metadata); ?original=1 serves the file as uploaded, which
	// may hold where a photo was taken, to people who may edit the page.
	Optimised bool `json:"optimised"`
	// Scan is clean (checked by the malware scanner), unscanned (the
	// scanner could not be reached or the file is larger than it scans,
	// and uploads were allowed anyway), found (a later scan found
	// something; it is not served) or none (no scanner is set).
	Scan string `json:"scan"`
	// Downloadable says the caller may download it: unscanned files only
	// go to the people Docs settings name.
	Downloadable  bool      `json:"downloadable"`
	CreatedByName string    `json:"createdByName"`
	CreatedAt     time.Time `json:"createdAt"`
}

// imageTypes are the images a page may hold, by the type their bytes show
// (never by the name or the type the browser sent). SVG is one only when
// the settings allow it, and only once cleaned (cleanSVG).
var imageTypes = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp", "image/svg+xml": "svg"}

// fileKinds are the files pages may hold besides images, by extension,
// each with the check its bytes must pass. Files are only ever downloaded,
// never shown in the browser, so what they hold cannot run in the app.
var fileKinds = map[string]func([]byte) bool{
	"pdf":        func(b []byte) bool { return bytes.HasPrefix(b, []byte("%PDF-")) },
	"zip":        isZip,
	"docx":       isZip,
	"xlsx":       isZip,
	"pptx":       isZip,
	"odt":        isZip,
	"ods":        isZip,
	"odp":        isZip,
	"gz":         func(b []byte) bool { return bytes.HasPrefix(b, []byte{0x1f, 0x8b}) },
	"7z":         func(b []byte) bool { return bytes.HasPrefix(b, []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c}) },
	"tar":        func(b []byte) bool { return len(b) > 262 && string(b[257:262]) == "ustar" },
	"txt":        isText,
	"md":         isText,
	"csv":        isText,
	"json":       isText,
	"log":        isText,
	"yaml":       isText,
	"xml":        isText,
	"drawio":     isText,
	"excalidraw": isText,
}

// defaultFileTypes are the file types a new workspace accepts.
var defaultFileTypes = []string{"csv", "docx", "json", "log", "md", "ods", "odt", "pdf", "pptx", "txt", "xlsx", "zip"}

func isZip(b []byte) bool { return bytes.HasPrefix(b, []byte("PK\x03\x04")) }

// isText is UTF-8 text without NUL characters.
func isText(b []byte) bool { return utf8.Valid(b) && !bytes.ContainsRune(b, 0) }

// cleanFileTypes checks and sorts the file types settings name.
func cleanFileTypes(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		t = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "."))
		if _, ok := fileKinds[t]; !ok {
			return nil, fmt.Errorf("pages cannot hold .%s files", t)
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out, nil
}

// cleanName keeps a file name's last part, without control characters,
// quotes or slashes, at most 200 characters.
func cleanName(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`"<>/\`, r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	if name == "" || name == "." || name == ".." {
		return "image"
	}
	return name
}

func extOf(name string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
}

// upload stores an image or a file for a page the caller may edit. The body
// is the bytes; name is a query parameter. What it is comes from its bytes
// (images) or its extension and bytes together (files), never from the
// type the browser sent.
func (m *Module) upload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt != nil {
		platform.Error(w, 409, "The page is in the trash; restore it first")
		return
	}
	st := m.settingsOrDefault(ctx)
	name := cleanName(r.URL.Query().Get("name"))
	limit := int64(max(st.MaxImageMB, st.MaxFileMB)) << 20
	if r.ContentLength > limit {
		platform.Error(w, 413, fmt.Sprintf("Attachments are at most %d MB, the limit set in Docs settings", limit>>20))
		return
	}
	// Uploads held in memory at once share a server-wide budget, reserved
	// as the bytes arrive (twice: the copy a page shows is made from them),
	// never by the length a request claims; an upload slower than
	// minUploadRate is ended.
	data, held, err := readUpload(ctx, w, http.MaxBytesReader(w, r.Body, limit+1), limit)
	defer uploads.less(held)
	switch {
	case errors.Is(err, errUploadBusy):
		platform.Error(w, 503, "Docs is receiving many uploads at once; try again shortly")
		return
	case errors.Is(err, errUploadSlow):
		platform.Error(w, 408, "The upload arrived too slowly; try again")
		return
	case err != nil || int64(len(data)) > limit:
		platform.Error(w, 413, fmt.Sprintf("Attachments are at most %d MB, the limit set in Docs settings", limit>>20))
		return
	}
	if len(data) == 0 {
		platform.Error(w, 400, "The file is empty")
		return
	}
	a, display, data, err := m.checkFile(ctx, st, name, data)
	var refused fileRefusal
	if errors.As(err, &refused) {
		if refused.audit != "" {
			platform.Audit(m.DB, r, refused.audit, p.ID, "failure")
		}
		platform.Error(w, refused.status, refused.message)
		return
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	displaySha := ""
	if display != nil {
		d := sha256.Sum256(display)
		displaySha = hex.EncodeToString(d[:])
		a.Optimised = true
	}
	u := platform.CurrentUser(r)
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockSpace(ctx, tx, wd.space.ID); err != nil {
			return err
		}
		var live bool
		if err := tx.QueryRow(ctx, `SELECT deleted_at IS NULL FROM docs_pages WHERE tenant_id=$1 AND id=$2`, t, p.ID).Scan(&live); err != nil {
			return err
		}
		if !live {
			return refuse(409, "The page was moved to the trash meanwhile")
		}
		var onPage, inSpace int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size) FILTER (WHERE page_id=$3),0),COALESCE(sum(size),0) FROM docs_attachments WHERE tenant_id=$1 AND space_id=$2`, t, wd.space.ID, p.ID).Scan(&onPage, &inSpace); err != nil {
			return err
		}
		if onPage+int64(a.Size) > int64(st.MaxPageImagesMB)<<20 {
			return refuse(413, fmt.Sprintf("This page's attachments would pass %d MB, the limit per page set in Docs settings", st.MaxPageImagesMB))
		}
		if inSpace+int64(a.Size) > int64(st.MaxSpaceImagesMB)<<20 {
			return refuse(413, fmt.Sprintf("This space's attachments would pass %d MB, the limit per space set in Docs settings", st.MaxSpaceImagesMB))
		}
		if err := m.fileRoom(ctx, tx, int64(a.Size)); err != nil {
			return err
		}
		// The same bytes are stored once per tenant, however many pages
		// hold them; each attachment still counts in full towards limits.
		if err := putBlob(ctx, tx, t, sha, data); err != nil {
			return err
		}
		if display != nil {
			if err := putBlob(ctx, tx, t, displaySha, display); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO docs_attachments(id,tenant_id,space_id,page_id,name,content_type,size,sha256,kind,display_sha256,width,height,scan,created_by,created_by_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			a.ID, t, wd.space.ID, p.ID, a.Name, a.ContentType, a.Size, sha, a.Kind, displaySha, a.Width, a.Height, a.Scan, u.ID, u.Username)
		return err
	})
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	a.CreatedByName, a.CreatedAt = u.Username, m.now()
	m.audit(r, "docs.attachment.create", p.ID)
	platform.JSON(w, 201, a)
}

func svgNote(st Settings) string {
	if st.SvgImages {
		return ", SVG pictures"
	}
	return ""
}

// fileRefusal is why a file is not taken, with the audit entry a refusal
// needs (empty for none).
type fileRefusal struct {
	status         int
	message, audit string
}

func (e fileRefusal) Error() string { return e.message }

// checkFile decides what a file is from its bytes (images) or its
// extension and bytes together (files), within the settings' limits, and
// has the malware scanner check it. It answers the attachment to store
// (without ID or page), the copy pages show (nil when none), and the bytes
// to keep (a cleaned SVG); a refusal is a fileRefusal. Uploads and imports
// both take files through it.
func (m *Module) checkFile(ctx context.Context, st Settings, name string, data []byte) (Attachment, []byte, []byte, error) {
	a := Attachment{ID: platform.ID(), Name: name, Scan: "none"}
	a.URL = "/api/docs/attachments/" + a.ID
	var display []byte
	kind := http.DetectContentType(data)
	switch {
	case imageTypes[kind] != "" && kind != "image/svg+xml":
		if len(data) > st.MaxImageMB<<20 {
			return a, nil, nil, fileRefusal{413, fmt.Sprintf("Images are at most %d MB, the limit set in Docs settings", st.MaxImageMB), ""}
		}
		// The size an image opens to, read from its header: a small file
		// can open to an image too large for any browser.
		width, height, err := imageSize(kind, data)
		if err != nil || width <= 0 || height <= 0 {
			return a, nil, nil, fileRefusal{415, "The image could not be read", ""}
		}
		if width > maxImageSide || height > maxImageSide || width*height > maxImagePixels {
			return a, nil, nil, fileRefusal{413, fmt.Sprintf("Images are at most %d by %d pixels and %d megapixels", maxImageSide, maxImageSide, maxImagePixels/1000000), ""}
		}
		a.Kind, a.ContentType, a.Width, a.Height = "image", kind, width, height
		// Every PNG and JPEG is shown from a copy without its metadata
		// (scaled down too when large and optimising is on).
		display = displayCopy(ctx, kind, data, st.OptimiseImages, st.MaxImageWidth)
	case extOf(name) == "svg":
		if !st.SvgImages {
			return a, nil, nil, fileRefusal{415, "SVG pictures are turned off in Docs settings", ""}
		}
		if len(data) > st.MaxImageMB<<20 {
			return a, nil, nil, fileRefusal{413, fmt.Sprintf("Images are at most %d MB, the limit set in Docs settings", st.MaxImageMB), ""}
		}
		clean, err := cleanSVG(data)
		if err != nil {
			return a, nil, nil, fileRefusal{415, "The SVG picture could not be read: " + err.Error(), ""}
		}
		a.Kind, a.ContentType, data = "image", "image/svg+xml", clean
	default:
		ext := extOf(name)
		check := fileKinds[ext]
		allowed := false
		for _, t := range st.FileTypes {
			allowed = allowed || t == ext
		}
		if check == nil || !allowed {
			return a, nil, nil, fileRefusal{415, "Pages take PNG, JPEG, GIF and WebP images" + svgNote(st) + " and these files: " + strings.Join(st.FileTypes, ", "), ""}
		}
		if !check(data) {
			return a, nil, nil, fileRefusal{415, fmt.Sprintf("The file's contents are not a .%s file", ext), ""}
		}
		if len(data) > st.MaxFileMB<<20 {
			return a, nil, nil, fileRefusal{413, fmt.Sprintf("Files are at most %d MB, the limit set in Docs settings", st.MaxFileMB), ""}
		}
		a.Kind, a.ContentType = "file", "application/octet-stream"
	}
	a.Size = len(data)
	addr, scanMax, serr := m.scanner(ctx)
	if serr != nil && st.ScannerRequired {
		// Scanning is required and whether there is a scanner cannot be
		// read: refused, never taken unscanned.
		return a, nil, nil, fileRefusal{503, "The malware scanner setting could not be read, and Docs settings require every file to be checked; try again later", "docs.attachment.scan"}
	}
	if serr != nil {
		a.Scan = "unscanned"
	}
	if addr != "" {
		var found string
		var err error
		if len(data) > scanMax<<20 {
			err = errScanTooLarge
		} else {
			found, err = scanBytes(ctx, addr, data)
		}
		switch {
		case errors.Is(err, errScanTooLarge) && st.ScannerRequired:
			return a, nil, nil, fileRefusal{413, fmt.Sprintf("The malware scanner checks files of at most %d MB, and Docs settings require every file to be checked", scanMax), ""}
		case err != nil && st.ScannerRequired:
			return a, nil, nil, fileRefusal{503, "The malware scanner could not be reached, and Docs settings require it; try again later", "docs.attachment.scan"}
		case err != nil:
			a.Scan = "unscanned"
		case found != "":
			return a, nil, nil, fileRefusal{422, "The malware scanner refused this file", "docs.attachment.refuse"}
		default:
			a.Scan = "clean"
		}
	}
	return a, display, data, nil
}

// storeFile keeps a checked file on a page, within the page's and the
// space's limits, in tx.
func (m *Module) storeFile(ctx context.Context, tx pgx.Tx, st Settings, space, page string, a *Attachment, data, display []byte, userID, userName string) error {
	t := tenantOf(ctx)
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	displaySha := ""
	if display != nil {
		d := sha256.Sum256(display)
		displaySha = hex.EncodeToString(d[:])
		a.Optimised = true
	}
	var onPage, inSpace int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size) FILTER (WHERE page_id=$3),0),COALESCE(sum(size),0) FROM docs_attachments WHERE tenant_id=$1 AND space_id=$2`, t, space, page).Scan(&onPage, &inSpace); err != nil {
		return err
	}
	if onPage+int64(a.Size) > int64(st.MaxPageImagesMB)<<20 {
		return refuse(413, fmt.Sprintf("This page's attachments would pass %d MB, the limit per page set in Docs settings", st.MaxPageImagesMB))
	}
	if inSpace+int64(a.Size) > int64(st.MaxSpaceImagesMB)<<20 {
		return refuse(413, fmt.Sprintf("This space's attachments would pass %d MB, the limit per space set in Docs settings", st.MaxSpaceImagesMB))
	}
	if err := m.fileRoom(ctx, tx, int64(a.Size)); err != nil {
		return err
	}
	if err := putBlob(ctx, tx, t, sha, data); err != nil {
		return err
	}
	if display != nil {
		if err := putBlob(ctx, tx, t, displaySha, display); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO docs_attachments(id,tenant_id,space_id,page_id,name,content_type,size,sha256,kind,display_sha256,width,height,scan,created_by,created_by_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		a.ID, t, space, page, a.Name, a.ContentType, a.Size, sha, a.Kind, displaySha, a.Width, a.Height, a.Scan, userID, userName)
	return err
}

func putBlob(ctx context.Context, tx pgx.Tx, t int64, sha string, data []byte) error {
	_, err := tx.Exec(ctx, `INSERT INTO docs_blobs(tenant_id,sha256,size,data) VALUES($1,$2,$3,$4) ON CONFLICT(tenant_id,sha256) DO NOTHING`, t, sha, len(data), data)
	return err
}

// attachments lists a page's images and files for people who may read it.
func (m *Module) attachments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	v := m.viewer(r)
	level := wd.level(p.ID)
	readers := m.settingsOrDefault(ctx).UnscannedDownload == "readers"
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,content_type,kind,size,width,height,display_sha256<>'',scan,created_by,created_by_name,created_at FROM docs_attachments WHERE tenant_id=$1 AND page_id=$2 ORDER BY created_at,id LIMIT 1000`, tenantOf(ctx), p.ID)
	if err != nil {
		fail(w, err, "Attachments")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Attachment, error) {
		var a Attachment
		var by string
		err := row.Scan(&a.ID, &a.Name, &a.ContentType, &a.Kind, &a.Size, &a.Width, &a.Height, &a.Optimised, &a.Scan, &by, &a.CreatedByName, &a.CreatedAt)
		a.URL = "/api/docs/attachments/" + a.ID
		a.Downloadable = mayDownload(a.Scan, by, v.UserID, level, readers)
		return a, err
	})
	if err != nil {
		fail(w, err, "Attachments")
		return
	}
	platform.JSON(w, 200, out)
}

// attachment serves an attachment to people who may read its page. Images
// are served as the type their bytes showed when stored, never sniffed, and
// sandboxed, so even a browser opening one directly runs nothing; files
// are always downloads.
func (m *Module) attachment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Attachment not found")
		return
	}
	// Rights first: the bytes are read only for people who may read the
	// page.
	var page, name, kind, contentType, sha, displaySha, scan, by string
	err := m.DB.QueryRow(ctx, `SELECT page_id::text,name,kind,content_type,sha256,display_sha256,scan,created_by FROM docs_attachments WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), id).Scan(&page, &name, &kind, &contentType, &sha, &displaySha, &scan, &by)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Attachment not found")
		return
	}
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	v := m.viewer(r)
	wd, _, err := m.pageWorld(ctx, v, page, View)
	if err != nil {
		platform.Error(w, 404, "Attachment not found")
		return
	}
	level := wd.level(page)
	if !mayDownload(scan, by, v.UserID, level, m.settingsOrDefault(ctx).UnscannedDownload == "readers") {
		if scan == "found" {
			platform.Error(w, 403, "The malware scanner found something in this file, so it is not served")
		} else {
			platform.Error(w, 403, "The malware scanner has not checked this file; only the person who added it and the page's administrators may download it")
		}
		return
	}
	want := sha
	if displaySha != "" {
		want = displaySha
		// The upload as it was may hold where a photo was taken: it goes to
		// people who may edit the page only.
		if r.URL.Query().Get("original") == "1" {
			if level < Edit {
				platform.Error(w, 403, "Only people who may edit the page download the original")
				return
			}
			want = sha
		}
	}
	var data []byte
	err = m.DB.QueryRow(ctx, `SELECT data FROM docs_blobs WHERE tenant_id=$1 AND sha256=$2`, tenantOf(ctx), want).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		// Stored before DW2, with the attachment itself.
		err = m.DB.QueryRow(ctx, `SELECT data FROM docs_attachments WHERE tenant_id=$1 AND id=$2 AND data IS NOT NULL`, tenantOf(ctx), id).Scan(&data)
	}
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", "private, max-age=300")
	if kind == "file" || imageTypes[contentType] == "" {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", "attachment; filename=\"download\"; filename*=UTF-8''"+url.PathEscape(name))
	} else {
		if want == displaySha && displaySha != "" {
			contentType = http.DetectContentType(data)
		}
		h.Set("Content-Type", contentType)
		h.Set("Content-Disposition", "inline; filename=\"image."+imageTypes[contentType]+"\"; filename*=UTF-8''"+url.PathEscape(name))
	}
	_, _ = w.Write(data)
}

const (
	maxImageSide   = 20000
	maxImagePixels = 40000000
	// uploadBudget is the most upload bytes the server holds in memory at
	// once; an upload waits at most uploadWait for room.
	uploadBudget = 512 << 20
	uploadWait   = 15 * time.Second
)

// uploads is the server's budget for uploads held in memory.
var uploads = newBudget(uploadBudget, 0)

// An upload reserves room in steps of uploadStep bytes as they arrive,
// and must arrive at minUploadRate bytes a second at least, after
// uploadGrace.
var (
	uploadStep    int64 = 256 << 10
	minUploadRate       = 16 << 10
	uploadGrace         = 10 * time.Second
)

var (
	errUploadBusy = errors.New("upload budget full")
	errUploadSlow = errors.New("upload too slow")
)

// readUpload reads an upload of at most limit bytes (one more is read, to
// tell when it is larger), reserving the upload budget as the bytes
// arrive. held is what it reserved, to give back whatever the outcome.
func readUpload(ctx context.Context, w http.ResponseWriter, body io.Reader, limit int64) (data []byte, held int64, err error) {
	rc := http.NewResponseController(w)
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	start := time.Now()
	var buf bytes.Buffer
	chunk := make([]byte, 32<<10)
	for {
		if int64(buf.Len()) > limit {
			return nil, held, errors.New("too large")
		}
		if need := 2 * int64(buf.Len()+len(chunk)); need > held {
			step := 2 * uploadStep
			wait, cancel := context.WithTimeout(ctx, uploadWait)
			ok := uploads.more(wait, step)
			cancel()
			if !ok {
				return nil, held, errUploadBusy
			}
			held += step
		}
		deadline := start.Add(uploadGrace + time.Duration(float64(buf.Len()+len(chunk))/float64(minUploadRate)*float64(time.Second)))
		_ = rc.SetReadDeadline(deadline)
		n, rerr := body.Read(chunk)
		buf.Write(chunk[:n])
		if time.Now().After(deadline) {
			return nil, held, errUploadSlow
		}
		if rerr == io.EOF {
			return buf.Bytes(), held, nil
		}
		if rerr != nil {
			var ne net.Error
			if errors.As(rerr, &ne) && ne.Timeout() {
				return nil, held, errUploadSlow
			}
			return nil, held, rerr
		}
	}
}

// mayDownload decides who may download an attachment of a page they may
// read: never one a scan found something in; an unscanned one only the
// person who added it and the page's administrators, unless Docs settings
// let every reader.
func mayDownload(scan, by, user string, level Level, readers bool) bool {
	switch scan {
	case "found":
		return false
	case "unscanned":
		return readers || (by != "" && by == user) || level >= Admin
	}
	return true
}

// imageSize reads an image's width and height from its header, without
// decoding its pixels.
func imageSize(kind string, data []byte) (int, int, error) {
	var cfg image.Config
	var err error
	switch kind {
	case "image/png":
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case "image/jpeg":
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
	case "image/gif":
		cfg, err = gif.DecodeConfig(bytes.NewReader(data))
	case "image/webp":
		return webpSize(data)
	default:
		return 0, 0, errors.New("not an image")
	}
	return cfg.Width, cfg.Height, err
}

// webpSize reads a WebP image's canvas size from its first chunk (lossy
// VP8, lossless VP8L or extended VP8X).
func webpSize(b []byte) (int, int, error) {
	bad := errors.New("not a WebP image")
	if len(b) < 30 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, bad
	}
	le16 := func(i int) int { return int(b[i]) | int(b[i+1])<<8 }
	le24 := func(i int) int { return int(b[i]) | int(b[i+1])<<8 | int(b[i+2])<<16 }
	switch string(b[12:16]) {
	case "VP8 ":
		if b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, bad
		}
		return le16(26) & 0x3fff, le16(28) & 0x3fff, nil
	case "VP8L":
		if b[20] != 0x2f {
			return 0, 0, bad
		}
		bits := uint32(b[21]) | uint32(b[22])<<8 | uint32(b[23])<<16 | uint32(b[24])<<24
		return int(bits&0x3fff) + 1, int(bits>>14&0x3fff) + 1, nil
	case "VP8X":
		return le24(24) + 1, le24(27) + 1, nil
	}
	return 0, 0, bad
}

// fileRoom refuses a file that would take a tenant past the storage its
// platform allows it (the docs_files limit). Uploads of one tenant to
// different spaces take turns here, so two at once cannot both pass.
func (m *Module) fileRoom(ctx context.Context, tx pgx.Tx, size int64) error {
	id := tenant.Of(ctx)
	if id == tenant.Platform || m.FileLimit == nil {
		return nil
	}
	most := m.FileLimit(ctx, id)
	if most == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('wmi.docs.files:'||$1::bigint::text,0))`, int64(id)); err != nil {
		return err
	}
	var kept int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size),0)::bigint FROM docs_attachments WHERE tenant_id=$1`, int64(id)).Scan(&kept); err != nil {
		return err
	}
	if kept+size > *most {
		return refuse(413, "This file would pass the storage for Docs files your tenant has. Remove some files, or ask your provider for more")
	}
	return nil
}
