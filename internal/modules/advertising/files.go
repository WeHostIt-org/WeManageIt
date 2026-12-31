package advertising

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	_ "image/gif" // sizes of GIF pictures
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"time"

	"wemanageit/internal/platform"
)

// Files are kept in the database in parts, so a long video is never whole in
// memory and a player can jump within it.
const (
	partBytes  = 1 << 20
	mostImage  = 30 << 20
	mostVideo  = 500 << 20
	mostPixels = 60_000_000
	smallEdge  = 480
)

// File is a stored picture or video.
type File struct {
	id, mime, sha string
	size          int64
	width, height int
}

// mediaTypes are what may be uploaded, told by a file's first bytes, never
// by its name.
func mediaType(head []byte) string {
	has := func(at int, s string) bool { return len(head) >= at+len(s) && string(head[at:at+len(s)]) == s }
	switch {
	case has(0, "\x89PNG\r\n\x1a\n"):
		return "image/png"
	case has(0, "\xff\xd8\xff"):
		return "image/jpeg"
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return "image/gif"
	case has(0, "RIFF") && has(8, "WEBP"):
		return "image/webp"
	case has(0, "RIFF") && has(8, "AVI "):
		return "video/x-msvideo"
	case has(4, "ftypqt  "), has(4, "moov"), has(4, "mdat"), has(4, "wide"):
		return "video/quicktime"
	case has(4, "ftypM4A"):
		return "audio/mp4"
	case has(4, "ftyp"):
		return "video/mp4"
	case has(0, "\x1aE\xdf\xa3"):
		return "video/webm"
	case has(0, "ID3"), has(0, "\xff\xfb"), has(0, "\xff\xf3"):
		return "audio/mpeg"
	case has(0, "RIFF") && has(8, "WAVE"):
		return "audio/wav"
	}
	return ""
}

func kindOf(mime string) string {
	switch {
	case len(mime) > 6 && mime[:6] == "image/":
		return "image"
	case len(mime) > 6 && mime[:6] == "video/":
		return "video"
	case len(mime) > 6 && mime[:6] == "audio/":
		return "audio"
	}
	return ""
}

var fileWords = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp", "video/mp4": "mp4", "video/quicktime": "mov",
	"video/webm": "webm", "video/x-msvideo": "avi", "audio/mpeg": "mp3", "audio/mp4": "m4a", "audio/wav": "wav"}

// room refuses more bytes than the workspace may hold.
func (m *Module) room(ctx context.Context, more int64) error {
	s, err := m.settings(ctx)
	if err != nil {
		return err
	}
	var used int64
	if err = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(size),0)::bigint FROM advertising_files WHERE tenant_id=$1`, owner(ctx)).Scan(&used); err != nil {
		return err
	}
	if used+more > int64(s.StorageMB)<<20 {
		return &refusal{413, "The library is full. Remove pictures and videos, or raise its limit under Rules and Budgets"}
	}
	return nil
}

// store keeps a picture, video or sound, read once, in one transaction.
func (m *Module) store(ctx context.Context, in io.Reader, kinds ...string) (File, error) {
	var f File
	head := make([]byte, 16)
	n, err := io.ReadFull(in, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return f, bad("The file is empty")
	}
	f.id, f.mime = platform.ID(), mediaType(head[:n])
	kind, fits := kindOf(f.mime), false
	for _, k := range kinds {
		fits = fits || k == kind
	}
	if !fits {
		return f, &refusal{415, "Use a PNG, JPEG, WebP or GIF picture, or an MP4, MOV, WebM or AVI video"}
	}
	most := int64(mostVideo)
	if kind == "image" {
		most = mostImage
	}
	if err = m.room(ctx, 1); err != nil {
		return f, err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return f, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err = tx.Exec(ctx, `INSERT INTO advertising_files(id,mime,size,sha256,width,height,created_at,tenant_id) VALUES($1,$2,0,'',0,0,$3,$4)`, f.id, f.mime, m.now(), owner(ctx)); err != nil {
		return f, err
	}
	in = io.MultiReader(bytes.NewReader(head[:n]), in)
	sum := sha256.New()
	first := []byte{}
	for part := 0; ; part++ {
		buf := make([]byte, partBytes)
		n, err := io.ReadFull(in, buf)
		if n > 0 {
			f.size += int64(n)
			if f.size > most {
				return f, &refusal{413, "Pictures may be 30 MB, and videos 500 MB"}
			}
			sum.Write(buf[:n])
			if kind == "image" {
				first = append(first, buf[:n]...)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO advertising_file_parts(file_id,n,data,tenant_id) VALUES($1,$2,$3,$4)`, f.id, part, buf[:n], owner(ctx)); err != nil {
				return f, err
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return f, bad("The upload stopped before its end")
		}
	}
	if err = m.room(ctx, f.size); err != nil {
		return f, err
	}
	if kind == "image" {
		if f.width, f.height, err = sizeOf(first, f.mime); err != nil {
			return f, err
		}
	}
	f.sha = hex.EncodeToString(sum.Sum(nil))
	if _, err = tx.Exec(ctx, `UPDATE advertising_files SET size=$2,sha256=$3,width=$4,height=$5 WHERE id=$1`, f.id, f.size, f.sha, f.width, f.height); err != nil {
		return f, err
	}
	return f, tx.Commit(ctx)
}

// sizeOf is a picture's width and height. One that does not say is refused.
func sizeOf(b []byte, mime string) (int, int, error) {
	w, h := 0, 0
	if mime == "image/webp" {
		w, h = webpSize(b)
	} else if c, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil {
		w, h = c.Width, c.Height
	}
	if w < 1 || h < 1 || w > 30000 || h > 30000 {
		return 0, 0, &refusal{415, "This picture cannot be read. Save it again as PNG or JPEG"}
	}
	return w, h, nil
}

func webpSize(b []byte) (int, int) {
	if len(b) < 30 {
		return 0, 0
	}
	switch string(b[12:16]) {
	case "VP8 ":
		return int(binary.LittleEndian.Uint16(b[26:]) & 0x3fff), int(binary.LittleEndian.Uint16(b[28:]) & 0x3fff)
	case "VP8L":
		v := binary.LittleEndian.Uint32(b[21:])
		return int(v&0x3fff) + 1, int(v>>14&0x3fff) + 1
	case "VP8X":
		return (int(b[24]) | int(b[25])<<8 | int(b[26])<<16) + 1, (int(b[27]) | int(b[28])<<8 | int(b[29])<<16) + 1
	}
	return 0, 0
}

// opened decodes a picture Go can read; nil for one it cannot (WebP) or
// that is too large to open.
func opened(b []byte, mime string) image.Image {
	if mime == "image/webp" {
		return nil
	}
	if c, _, err := image.DecodeConfig(bytes.NewReader(b)); err != nil || c.Width*c.Height > mostPixels {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	return img
}

// smaller is the picture as a JPEG of at most edge pixels a side, on white.
func smaller(img image.Image, edge int) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > edge || h > edge {
		if w >= h {
			w, h = edge, max(1, h*edge/b.Dx())
		} else {
			w, h = max(1, w*edge/b.Dy()), edge
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+(y+1)*b.Dy()/h
		for x := range w {
			x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+(x+1)*b.Dx()/w
			// At most 4 by 4 samples a pixel keep this quick.
			sx, sy := max(1, (x1-x0)/4), max(1, (y1-y0)/4)
			var r, g, bl, a, n uint64
			for yy := y0; yy < max(y1, y0+1); yy += sy {
				for xx := x0; xx < max(x1, x0+1); xx += sx {
					cr, cg, cb, ca := img.At(xx, yy).RGBA()
					r, g, bl, a, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca), n+1
				}
			}
			white := 0xffff - a/n
			out.SetRGBA(x, y, color.RGBA{uint8((r/n + white) >> 8), uint8((g/n + white) >> 8), uint8((bl/n + white) >> 8), 255})
		}
	}
	var buf bytes.Buffer
	if jpeg.Encode(&buf, out, &jpeg.Options{Quality: 82}) != nil {
		return nil
	}
	return buf.Bytes()
}

// shaped cuts a picture to an aspect ratio around its middle, when it is
// more than a little off: image models offer few shapes.
func shaped(b []byte, mime string, wide, high int) ([]byte, string) {
	img := opened(b, mime)
	if img == nil || wide < 1 || high < 1 {
		return b, mime
	}
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	if x := w * high * 100 / (h * wide); x >= 97 && x <= 103 {
		return b, mime
	}
	if w*high > h*wide {
		w = h * wide / high
	} else {
		h = w * high / wide
	}
	cut, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok || w < 1 || h < 1 {
		return b, mime
	}
	x, y := r.Min.X+(r.Dx()-w)/2, r.Min.Y+(r.Dy()-h)/2
	var out bytes.Buffer
	if png.Encode(&out, cut.SubImage(image.Rect(x, y, x+w, y+h))) != nil {
		return b, mime
	}
	return out.Bytes(), "image/png"
}

// bytesOf reads a whole file of at most limit bytes.
func (m *Module) bytesOf(ctx context.Context, id string, limit int64) ([]byte, string, error) {
	r, f, err := m.openFile(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if f.size > limit {
		return nil, "", &refusal{413, "This file is too large for that"}
	}
	b, err := io.ReadAll(r)
	return b, f.mime, err
}

// fileReader reads a stored file from any place in it, one part at a time.
type fileReader struct {
	ctx  context.Context
	m    *Module
	id   string
	size int64
	at   int64
	part int64
	buf  []byte
}

func (m *Module) openFile(ctx context.Context, id string) (*fileReader, File, error) {
	f := File{id: id}
	if err := m.DB.QueryRow(ctx, `SELECT mime,size,sha256,width,height FROM advertising_files WHERE id::text=$1 AND tenant_id=$2`, id, owner(ctx)).Scan(&f.mime, &f.size, &f.sha, &f.width, &f.height); err != nil {
		return nil, f, err
	}
	return &fileReader{ctx: ctx, m: m, id: id, size: f.size, part: -1}, f, nil
}

func (r *fileReader) Read(b []byte) (int, error) {
	if r.at >= r.size {
		return 0, io.EOF
	}
	if p := r.at / partBytes; p != r.part {
		r.buf = nil
		if err := r.m.DB.QueryRow(r.ctx, `SELECT data FROM advertising_file_parts WHERE file_id::text=$1 AND n=$2`, r.id, p).Scan(&r.buf); err != nil {
			return 0, err
		}
		r.part = p
	}
	n := copy(b, r.buf[min(r.at%partBytes, int64(len(r.buf))):])
	if n == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	r.at += int64(n)
	return n, nil
}

func (r *fileReader) Seek(to int64, from int) (int64, error) {
	switch from {
	case io.SeekCurrent:
		to += r.at
	case io.SeekEnd:
		to += r.size
	}
	if to < 0 {
		return 0, errors.New("before the start")
	}
	r.at = to
	return to, nil
}

// serve answers with a file, whole or in the ranges a player asks for. It is
// never run as a page: its type is what its bytes showed, and it is boxed in.
func (m *Module) serve(w http.ResponseWriter, r *http.Request, id, name string, download bool) error {
	f, info, err := m.openFile(r.Context(), id)
	if err != nil {
		return err
	}
	// A long video is sent for as long as someone watches it.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	h := w.Header()
	h.Set("Content-Type", info.mime)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400, immutable")
	h.Set("ETag", `"`+info.sha+`"`)
	how := "inline"
	if download {
		how = "attachment"
	}
	h.Set("Content-Disposition", how+"; filename*=UTF-8''"+url.PathEscape(name+"."+fileWords[info.mime]))
	http.ServeContent(w, r, "", time.Time{}, f)
	return nil
}
