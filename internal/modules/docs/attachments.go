package docs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Attachment is an image pasted or dropped into a page.
type Attachment struct {
	ID          string `json:"id"`
	URL         string `json:"url"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Size        int    `json:"size"`
}

// imageTypes are the images a page may hold, by the type their bytes show
// (never by the name or the type the browser sent). SVG is not one: it can
// carry script.
var imageTypes = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp"}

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

// upload stores an image for a page the caller may edit. The body is the
// image's bytes; name is a query parameter.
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
	limit := int64(m.settingsOrDefault(ctx).MaxImageMB) << 20
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		platform.Error(w, 413, fmt.Sprintf("Images are at most %d MB, the limit set in Docs settings", limit>>20))
		return
	}
	if len(data) == 0 {
		platform.Error(w, 400, "The image is empty")
		return
	}
	kind := http.DetectContentType(data)
	if _, ok := imageTypes[kind]; !ok {
		platform.Error(w, 415, "Pages take PNG, JPEG, GIF and WebP images")
		return
	}
	// The size an image opens to, read from its header: a small file can
	// open to an image too large for any browser.
	width, height, err := imageSize(kind, data)
	if err != nil || width <= 0 || height <= 0 {
		platform.Error(w, 415, "The image could not be read")
		return
	}
	if width > maxImageSide || height > maxImageSide || width*height > maxImagePixels {
		platform.Error(w, 413, fmt.Sprintf("Images are at most %d by %d pixels and %d megapixels", maxImageSide, maxImageSide, maxImagePixels/1000000))
		return
	}
	st := m.settingsOrDefault(ctx)
	sum := sha256.Sum256(data)
	u := platform.CurrentUser(r)
	a := Attachment{ID: platform.ID(), Name: cleanName(r.URL.Query().Get("name")), ContentType: kind, Size: len(data)}
	a.URL = "/api/docs/attachments/" + a.ID
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockSpace(ctx, tx, wd.space.ID); err != nil {
			return err
		}
		var onPage, inSpace int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size) FILTER (WHERE page_id=$3),0),COALESCE(sum(size),0) FROM docs_attachments WHERE tenant_id=$1 AND space_id=$2`, t, wd.space.ID, p.ID).Scan(&onPage, &inSpace); err != nil {
			return err
		}
		if onPage+int64(len(data)) > int64(st.MaxPageImagesMB)<<20 {
			return refuse(413, fmt.Sprintf("This page's images would pass %d MB, the limit per page set in Docs settings", st.MaxPageImagesMB))
		}
		if inSpace+int64(len(data)) > int64(st.MaxSpaceImagesMB)<<20 {
			return refuse(413, fmt.Sprintf("This space's images would pass %d MB, the limit per space set in Docs settings", st.MaxSpaceImagesMB))
		}
		_, err := tx.Exec(ctx, `INSERT INTO docs_attachments(id,tenant_id,space_id,page_id,name,content_type,size,sha256,data,created_by,created_by_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			a.ID, t, wd.space.ID, p.ID, a.Name, a.ContentType, a.Size, hex.EncodeToString(sum[:]), data, u.ID, u.Username)
		return err
	})
	if err != nil {
		fail(w, err, "Image")
		return
	}
	platform.Audit(m.DB, r, "docs.attachment.create", p.ID, "success")
	platform.JSON(w, 201, a)
}

// attachment serves an image to people who may read its page. It is
// served as the image type its bytes showed when stored, never sniffed,
// and sandboxed, so even a browser opening it directly runs nothing.
func (m *Module) attachment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Image not found")
		return
	}
	// Rights first: the image's bytes are read only for people who may
	// read its page.
	var page string
	err := m.DB.QueryRow(ctx, `SELECT page_id::text FROM docs_attachments WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), id).Scan(&page)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Image not found")
		return
	}
	if err != nil {
		fail(w, err, "Image")
		return
	}
	if _, _, err := m.pageWorld(ctx, m.viewer(r), page, View); err != nil {
		platform.Error(w, 404, "Image not found")
		return
	}
	var name, kind string
	var data []byte
	if err := m.DB.QueryRow(ctx, `SELECT name,content_type,data FROM docs_attachments WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), id).Scan(&name, &kind, &data); err != nil {
		fail(w, err, "Image")
		return
	}
	if _, ok := imageTypes[kind]; !ok {
		platform.Error(w, 404, "Image not found")
		return
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=300")
	h.Set("Content-Disposition", "inline; filename=\"image."+imageTypes[kind]+"\"; filename*=UTF-8''"+url.PathEscape(name))
	_, _ = w.Write(data)
}

const (
	maxImageSide   = 20000
	maxImagePixels = 40000000
)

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
