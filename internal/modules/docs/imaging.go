package docs

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"sync"
	"time"
)

// Image copies. Every PNG and JPEG image a page shows is a copy without
// its metadata (camera, place and time): large ones scaled down to the
// width settings name, small ones with their metadata blocks taken out and
// their pixels untouched. The upload itself is kept as the original, which
// only people who may edit the page can download.
//
// Decoding is the costly part: an image of a few kilobytes can open to
// hundreds of megabytes of pixels. So the pixels an image opens to are
// counted before it is decoded, an image that would take more than
// maxDecodeBytes is shown without scaling, and decoded bytes across the
// whole server share decodeBudget, with at most two images decoded at a
// time. Scaling reads the decoded pixels in place, row by row, keeping one
// output row of sums, and writes straight into an output no taller than
// maxOutputSide.

const (
	// maxDecodeBytes is the most one image may open to.
	maxDecodeBytes = 192 << 20
	// decodeBudget is the most decoded image bytes the server holds at once.
	decodeBudget = 256 << 20
	// decodeSlots is how many images are decoded at a time.
	decodeSlots = 2
	// maxOutputSide bounds the copy's height (its width is at most the
	// settings' image width).
	maxOutputSide = 8000
)

// budget is a server-wide limit on bytes in use and on how many users
// there are at once. take waits (until ctx ends) for room.
type budget struct {
	mu      sync.Mutex
	cond    *sync.Cond
	limit   int64
	slots   int
	inUse   int64
	running int
	// peak and peakRunning record the most bytes in use and users at once,
	// for tests.
	peak, peakRunning int64
}

func newBudget(limit int64, slots int) *budget {
	b := &budget{limit: limit, slots: slots}
	b.cond = sync.NewCond(&b.mu)
	return b
}

// take reserves n bytes and a slot; it reports false when ctx ended first
// or n can never fit.
func (b *budget) take(ctx context.Context, n int64) bool {
	if n > b.limit {
		return false
	}
	stop := context.AfterFunc(ctx, func() {
		b.mu.Lock()
		b.cond.Broadcast()
		b.mu.Unlock()
	})
	defer stop()
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.inUse+n > b.limit || (b.slots > 0 && b.running >= b.slots) {
		if ctx.Err() != nil {
			return false
		}
		b.cond.Wait()
	}
	b.inUse += n
	b.running++
	b.peak = max(b.peak, b.inUse)
	b.peakRunning = max(b.peakRunning, int64(b.running))
	return true
}

func (b *budget) give(n int64) {
	b.mu.Lock()
	b.inUse -= n
	b.running--
	b.cond.Broadcast()
	b.mu.Unlock()
}

// less gives back n bytes taken with more.
func (b *budget) less(n int64) {
	b.mu.Lock()
	b.inUse -= n
	b.cond.Broadcast()
	b.mu.Unlock()
}

// more reserves n more bytes for a user that already holds some (an upload
// as it arrives), waiting until ctx ends for room; it takes no slot.
func (b *budget) more(ctx context.Context, n int64) bool {
	if n > b.limit {
		return false
	}
	stop := context.AfterFunc(ctx, func() {
		b.mu.Lock()
		b.cond.Broadcast()
		b.mu.Unlock()
	})
	defer stop()
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.inUse+n > b.limit {
		if ctx.Err() != nil {
			return false
		}
		b.cond.Wait()
	}
	b.inUse += n
	b.peak = max(b.peak, b.inUse)
	return true
}

// decoding is the server's budget for decoded images.
var decoding = newBudget(decodeBudget, decodeSlots)

// decodedSize is how many bytes an image opens to, from its header: the
// pixels at the bytes each takes (16-bit samples count twice), a second
// copy for an interlaced PNG (its passes), and for a progressive JPEG the
// coefficients it keeps while decoding (four bytes a sample).
func decodedSize(kind string, data []byte, cfg image.Config) int64 {
	px := int64(cfg.Width) * int64(cfg.Height)
	per := int64(4)
	switch cfg.ColorModel {
	case color.GrayModel:
		per = 1
	case color.Gray16Model:
		per = 2
	case color.RGBA64Model, color.NRGBA64Model:
		per = 8
	case color.YCbCrModel:
		per = 3
	}
	if _, ok := cfg.ColorModel.(color.Palette); ok {
		per = 1
	}
	if kind == "image/jpeg" {
		if jpegProgressive(data) {
			per += 16
		}
		return px * per
	}
	if len(data) > 28 && data[28] == 1 {
		per *= 2
	}
	return px * per
}

// jpegProgressive says whether a JPEG image's frame is progressive (SOF2,
// SOF6, SOF10 or SOF14).
func jpegProgressive(b []byte) bool {
	i := 2
	for i+4 <= len(b) {
		if b[i] != 0xff {
			return true
		}
		marker := b[i+1]
		switch marker {
		case 0xc2, 0xc6, 0xca, 0xce:
			return true
		case 0xc0, 0xc1, 0xc3, 0xc5, 0xc7, 0xc9, 0xcb, 0xcd, 0xcf:
			return false
		case 0xda, 0xd9:
			return true
		}
		size := int(binary.BigEndian.Uint16(b[i+2:]))
		if size < 2 {
			return true
		}
		i += 2 + size
	}
	return true
}

// displayCopy is the copy of an image a page shows: scaled down when wider
// than maxWidth (and optimise is on), otherwise the image without its
// metadata. It answers nil when the upload can be shown as it is.
func displayCopy(ctx context.Context, kind string, data []byte, optimise bool, maxWidth int) []byte {
	if kind != "image/png" && kind != "image/jpeg" {
		return nil
	}
	if optimise {
		if out := scaled(ctx, kind, data, maxWidth); out != nil {
			return out
		}
	}
	clean := stripMetadata(kind, data)
	if bytes.Equal(clean, data) {
		return nil
	}
	return clean
}

// scaled is the image at most maxWidth wide as shown (after its EXIF
// orientation), or nil when it is narrow enough or too large to decode.
// The orientation is carried to the copy as its only metadata.
func scaled(ctx context.Context, kind string, data []byte, maxWidth int) []byte {
	var cfg image.Config
	var err error
	orient := 1
	if kind == "image/png" {
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	} else {
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
		orient = jpegOrientation(data)
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil
	}
	// Turned a quarter, the width shown is the stored height.
	shownW := cfg.Width
	if orient >= 5 {
		shownW = cfg.Height
	}
	if shownW <= maxWidth {
		return nil
	}
	nw, nh := outputSize(cfg.Width, cfg.Height, shownW, maxWidth)
	if nw < 1 || nh < 1 || nw > maxOutputSide || nh > maxOutputSide {
		return nil
	}
	need := decodedSize(kind, data, cfg) + int64(nw)*int64(nh)*4
	if need > maxDecodeBytes {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if !decoding.take(ctx, need) {
		return nil
	}
	defer decoding.give(need)
	var src image.Image
	if kind == "image/png" {
		src, err = png.Decode(bytes.NewReader(data))
	} else {
		src, err = jpeg.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil
	}
	img := shrink(src, nw, nh)
	if img == nil {
		return nil
	}
	src = nil
	var out bytes.Buffer
	if kind == "image/png" {
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, img)
	} else {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 85})
	}
	if err != nil {
		return nil
	}
	if orient != 1 {
		return withOrientation(kind, out.Bytes(), orient)
	}
	return out.Bytes()
}

// outputSize scales stored width w and height h so the shown width
// (shownW) becomes maxWidth.
func outputSize(w, h, shownW, maxWidth int) (int, int) {
	nw := int(int64(w) * int64(maxWidth) / int64(shownW))
	nh := int(int64(h) * int64(maxWidth) / int64(shownW))
	return max(nw, 1), max(nh, 1)
}

// rowReader reads one source row into r, g, b, a sums (16-bit values)
// without boxing a colour per pixel.
type rowReader func(y int, add func(x int, r, g, b, a uint32))

// pixels reads the decoded image's own buffer for the types the PNG and
// JPEG decoders make; nil for any other.
func pixels(src image.Image) rowReader {
	b := src.Bounds()
	switch s := src.(type) {
	case *image.YCbCr:
		return func(y int, add func(int, uint32, uint32, uint32, uint32)) {
			for x := 0; x < b.Dx(); x++ {
				yi := s.YOffset(b.Min.X+x, b.Min.Y+y)
				ci := s.COffset(b.Min.X+x, b.Min.Y+y)
				r, g, bl := color.YCbCrToRGB(s.Y[yi], s.Cb[ci], s.Cr[ci])
				add(x, uint32(r)*0x101, uint32(g)*0x101, uint32(bl)*0x101, 0xffff)
			}
		}
	case *image.Gray:
		return func(y int, add func(int, uint32, uint32, uint32, uint32)) {
			row := s.Pix[y*s.Stride:]
			for x := 0; x < b.Dx(); x++ {
				v := uint32(row[x]) * 0x101
				add(x, v, v, v, 0xffff)
			}
		}
	case *image.Gray16:
		return func(y int, add func(int, uint32, uint32, uint32, uint32)) {
			row := s.Pix[y*s.Stride:]
			for x := 0; x < b.Dx(); x++ {
				v := uint32(row[2*x])<<8 | uint32(row[2*x+1])
				add(x, v, v, v, 0xffff)
			}
		}
	case *image.NRGBA:
		return func(y int, add func(int, uint32, uint32, uint32, uint32)) {
			row := s.Pix[y*s.Stride:]
			for x := 0; x < b.Dx(); x++ {
				p := row[4*x : 4*x+4]
				add(x, uint32(p[0])*0x101, uint32(p[1])*0x101, uint32(p[2])*0x101, uint32(p[3])*0x101)
			}
		}
	case *image.RGBA:
		return func(y int, add func(int, uint32, uint32, uint32, uint32)) {
			row := s.Pix[y*s.Stride:]
			for x := 0; x < b.Dx(); x++ {
				p := row[4*x : 4*x+4]
				add(x, uint32(p[0])*0x101, uint32(p[1])*0x101, uint32(p[2])*0x101, uint32(p[3])*0x101)
			}
		}
	case *image.NRGBA64:
		return func(y int, add func(int, uint32, uint32, uint32, uint32)) {
			row := s.Pix[y*s.Stride:]
			for x := 0; x < b.Dx(); x++ {
				p := row[8*x : 8*x+8]
				add(x, uint32(p[0])<<8|uint32(p[1]), uint32(p[2])<<8|uint32(p[3]), uint32(p[4])<<8|uint32(p[5]), uint32(p[6])<<8|uint32(p[7]))
			}
		}
	case *image.RGBA64:
		return func(y int, add func(int, uint32, uint32, uint32, uint32)) {
			row := s.Pix[y*s.Stride:]
			for x := 0; x < b.Dx(); x++ {
				p := row[8*x : 8*x+8]
				add(x, uint32(p[0])<<8|uint32(p[1]), uint32(p[2])<<8|uint32(p[3]), uint32(p[4])<<8|uint32(p[5]), uint32(p[6])<<8|uint32(p[7]))
			}
		}
	case *image.Paletted:
		var pal [256][4]uint32
		for i, c := range s.Palette {
			if i < 256 {
				r, g, bl, a := c.RGBA()
				pal[i] = [4]uint32{r, g, bl, a}
			}
		}
		return func(y int, add func(int, uint32, uint32, uint32, uint32)) {
			row := s.Pix[y*s.Stride:]
			for x := 0; x < b.Dx(); x++ {
				p := pal[row[x]]
				add(x, p[0], p[1], p[2], p[3])
			}
		}
	case *image.CMYK:
		return func(y int, add func(int, uint32, uint32, uint32, uint32)) {
			row := s.Pix[y*s.Stride:]
			for x := 0; x < b.Dx(); x++ {
				p := row[4*x : 4*x+4]
				r, g, bl := color.CMYKToRGB(p[0], p[1], p[2], p[3])
				add(x, uint32(r)*0x101, uint32(g)*0x101, uint32(bl)*0x101, 0xffff)
			}
		}
	}
	return nil
}

// shrink scales src down to nw by nh by averaging the source pixels each
// output pixel covers. It keeps sums for one output row only and writes
// into the output as each row is finished; nil for an image type it does
// not read.
func shrink(src image.Image, nw, nh int) *image.NRGBA {
	read := pixels(src)
	if read == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	type acc struct{ r, g, b, a, n uint64 }
	sums := make([]acc, nw)
	// Which output column each source column falls in, worked out once.
	col := make([]int32, w)
	for x := range col {
		col[x] = int32(int64(x) * int64(nw) / int64(w))
	}
	flush := func(ty int) {
		row := dst.Pix[ty*dst.Stride:]
		for i := range sums {
			s := &sums[i]
			if s.n > 0 {
				row[4*i] = uint8(s.r / s.n >> 8)
				row[4*i+1] = uint8(s.g / s.n >> 8)
				row[4*i+2] = uint8(s.b / s.n >> 8)
				row[4*i+3] = uint8(s.a / s.n >> 8)
			}
			*s = acc{}
		}
	}
	add := func(x int, r, g, bl, a uint32) {
		s := &sums[col[x]]
		s.r += uint64(r)
		s.g += uint64(g)
		s.b += uint64(bl)
		s.a += uint64(a)
		s.n++
	}
	cur := 0
	for y := 0; y < h; y++ {
		ty := int(int64(y) * int64(nh) / int64(h))
		if ty != cur {
			flush(cur)
			cur = ty
		}
		read(y, add)
	}
	flush(cur)
	return dst
}

// jpegOrientation reads the EXIF orientation of a JPEG image (1, upright,
// when it has none), walking its markers up to the first image data.
func jpegOrientation(b []byte) int {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return 1
	}
	i := 2
	for i+4 <= len(b) {
		if b[i] != 0xff {
			return 1
		}
		marker := b[i+1]
		if marker == 0xda || marker == 0xd9 {
			return 1
		}
		size := int(binary.BigEndian.Uint16(b[i+2:]))
		if size < 2 || i+2+size > len(b) {
			return 1
		}
		seg := b[i+4 : i+2+size]
		if marker == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return tiffOrientation(seg[6:])
		}
		i += 2 + size
	}
	return 1
}

// tiffOrientation reads tag 0x0112 of a TIFF header's first directory.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	off := int(order.Uint32(t[4:]))
	if off < 8 || off+2 > len(t) {
		return 1
	}
	n := int(order.Uint16(t[off:]))
	for k := 0; k < n && k < 512; k++ {
		e := off + 2 + k*12
		if e+12 > len(t) {
			return 1
		}
		if order.Uint16(t[e:]) == 0x0112 {
			if v := int(order.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}
