package docs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
	sum := sha256.Sum256(data)
	u := platform.CurrentUser(r)
	a := Attachment{ID: platform.ID(), Name: cleanName(r.URL.Query().Get("name")), ContentType: kind, Size: len(data)}
	a.URL = "/api/docs/attachments/" + a.ID
	if _, err := m.DB.Exec(ctx, `INSERT INTO docs_attachments(id,tenant_id,space_id,page_id,name,content_type,size,sha256,data,created_by,created_by_name) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		a.ID, tenantOf(ctx), wd.space.ID, p.ID, a.Name, a.ContentType, a.Size, hex.EncodeToString(sum[:]), data, u.ID, u.Username); err != nil {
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
	var page, name, kind string
	var data []byte
	err := m.DB.QueryRow(ctx, `SELECT page_id::text,name,content_type,data FROM docs_attachments WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), id).Scan(&page, &name, &kind, &data)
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
