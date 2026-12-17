package docs

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
)

// optimise makes the copy of a large PNG or JPEG image a page shows: at
// most maxWidth wide, turned upright as its camera recorded, and without
// its metadata (camera, place and time), which a re-encoded image does
// not carry. It answers nil when no copy is needed or one cannot be made;
// the page then shows the image as uploaded. GIF (often animated) and
// WebP (no encoder here) are kept as they are.
func optimise(kind string, data []byte, width, height, maxWidth int) []byte {
	if kind != "image/png" && kind != "image/jpeg" {
		return nil
	}
	orient := 1
	if kind == "image/jpeg" {
		orient = jpegOrientation(data)
	}
	// Turned a quarter, the width shown is the stored height.
	shownW := width
	if orient >= 5 {
		shownW = height
	}
	if shownW <= maxWidth && orient == 1 {
		return nil
	}
	if width*height > maxOptimisePixels {
		return nil
	}
	var src image.Image
	var err error
	if kind == "image/png" {
		src, err = png.Decode(bytes.NewReader(data))
	} else {
		src, err = jpeg.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil
	}
	img := shrink(upright(src, orient), maxWidth)
	var out bytes.Buffer
	if kind == "image/png" {
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, img)
	} else {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 85})
	}
	if err != nil {
		return nil
	}
	return out.Bytes()
}

// upright applies an EXIF orientation (1 to 8) to an image.
func upright(src image.Image, orient int) image.Image {
	if orient <= 1 || orient > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if orient >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch orient {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			dst.Set(dx, dy, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

// shrink scales an image down to at most maxWidth wide by averaging the
// pixels each new pixel covers: time in proportion to the image's size.
func shrink(src image.Image, maxWidth int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxWidth {
		return src
	}
	nw := maxWidth
	nh := max(h*nw/w, 1)
	type acc struct{ r, g, b, a, n uint64 }
	sums := make([]acc, nw*nh)
	for y := 0; y < h; y++ {
		ty := y * nh / h
		for x := 0; x < w; x++ {
			tx := x * nw / w
			r, g, bl, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			s := &sums[ty*nw+tx]
			s.r += uint64(r)
			s.g += uint64(g)
			s.b += uint64(bl)
			s.a += uint64(a)
			s.n++
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	for i, s := range sums {
		if s.n == 0 {
			continue
		}
		a := s.a / s.n
		c := color.RGBA64{R: uint16(s.r / s.n), G: uint16(s.g / s.n), B: uint16(s.b / s.n), A: uint16(a)}
		dst.Set(i%nw, i/nw, c)
	}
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
