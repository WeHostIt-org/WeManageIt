package docs

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
)

// Image metadata. Photos carry EXIF and XMP blocks with the camera, the
// time and often the place they were taken; PNG images carry text chunks
// and eXIf. stripMetadata takes every such block out without decoding the
// pixels, in time proportional to the file's size, and keeps only what
// the image needs to be drawn as it was: colour profile, transparency,
// and the EXIF orientation, written back as a block holding nothing else.

// stripMetadata is a PNG or JPEG image without its metadata, or the image
// unchanged when it cannot be read as one.
func stripMetadata(kind string, data []byte) []byte {
	switch kind {
	case "image/jpeg":
		if out, ok := stripJPEG(data); ok {
			return out
		}
	case "image/png":
		if out, ok := stripPNG(data); ok {
			return out
		}
	}
	return data
}

// orientationTIFF is a TIFF header whose only entry is the orientation.
func orientationTIFF(orient int) []byte {
	t := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01")
	t = append(t, 0x01, 0x12, 0x00, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, byte(orient), 0x00, 0x00)
	return append(t, 0, 0, 0, 0)
}

func jpegOrientationSegment(orient int) []byte {
	body := append([]byte("Exif\x00\x00"), orientationTIFF(orient)...)
	seg := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(body)+2))
	return append(seg, body...)
}

// withOrientation gives a freshly encoded image (which has no metadata) the
// orientation its original had.
func withOrientation(kind string, data []byte, orient int) []byte {
	if orient <= 1 || orient > 8 {
		return data
	}
	switch kind {
	case "image/jpeg":
		if len(data) < 2 {
			return data
		}
		out := append([]byte{}, data[:2]...)
		out = append(out, jpegOrientationSegment(orient)...)
		return append(out, data[2:]...)
	case "image/png":
		return pngWithChunkBeforeIDAT(data, pngChunk("eXIf", orientationTIFF(orient)))
	}
	return data
}

// jpegKeep says which marker segments before the image data stay: the
// frame, tables, restart interval, JFIF (APP0), colour profile (APP2
// ICC_PROFILE) and Adobe colour transform (APP14). EXIF, XMP, comments
// and every other application block go.
func jpegKeep(marker byte, seg []byte) bool {
	switch {
	case marker == 0xe0:
		return bytes.HasPrefix(seg, []byte("JFIF\x00")) || bytes.HasPrefix(seg, []byte("JFXX\x00"))
	case marker == 0xe2:
		return bytes.HasPrefix(seg, []byte("ICC_PROFILE\x00"))
	case marker == 0xee:
		return bytes.HasPrefix(seg, []byte("Adobe"))
	case marker >= 0xe0 && marker <= 0xef, marker == 0xfe:
		return false
	}
	return true
}

// stripJPEG walks a JPEG image's segments and its scans to the end of the
// image, dropping metadata segments wherever they are, and anything after
// the end of the image (phones append further images there, with their
// own metadata).
func stripJPEG(b []byte) ([]byte, bool) {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return nil, false
	}
	orient := jpegOrientation(b)
	out := make([]byte, 0, len(b))
	out = append(out, 0xff, 0xd8)
	if orient > 1 {
		out = append(out, jpegOrientationSegment(orient)...)
	}
	i := 2
	for i < len(b) {
		// A marker: 0xff, any fill 0xff bytes, then its code.
		if b[i] != 0xff {
			return nil, false
		}
		for i < len(b) && b[i] == 0xff {
			i++
		}
		if i >= len(b) {
			return nil, false
		}
		marker := b[i]
		i++
		switch {
		case marker == 0xd9:
			return append(out, 0xff, 0xd9), true
		case marker >= 0xd0 && marker <= 0xd7, marker == 0x01:
			out = append(out, 0xff, marker)
			continue
		}
		if i+2 > len(b) {
			return nil, false
		}
		size := int(binary.BigEndian.Uint16(b[i:]))
		if size < 2 || i+size > len(b) {
			return nil, false
		}
		seg := b[i+2 : i+size]
		if jpegKeep(marker, seg) {
			out = append(out, 0xff, marker)
			out = append(out, b[i:i+size]...)
		}
		i += size
		if marker != 0xda {
			continue
		}
		// Entropy-coded data runs to the next marker that is not a stuffed
		// 0xff00 or a restart.
		start := i
		for i < len(b) {
			if b[i] == 0xff && i+1 < len(b) {
				next := b[i+1]
				if next == 0x00 || (next >= 0xd0 && next <= 0xd7) {
					i += 2
					continue
				}
				if next == 0xff {
					i++
					continue
				}
				break
			}
			i++
		}
		out = append(out, b[start:i]...)
	}
	return nil, false
}

// pngKeep are the chunks a PNG image keeps: what it needs to be drawn
// (including animation and colour). Text, eXIf, time and every chunk not
// listed go.
var pngKeep = map[string]bool{
	"IHDR": true, "PLTE": true, "IDAT": true, "IEND": true, "tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true,
	"iCCP": true, "sBIT": true, "pHYs": true, "bKGD": true, "hIST": true, "acTL": true, "fcTL": true, "fdAT": true,
	"cICP": true, "mDCV": true, "cLLi": true, "cLLI": true,
}

func pngChunk(typ string, data []byte) []byte {
	out := make([]byte, 4, 12+len(data))
	binary.BigEndian.PutUint32(out, uint32(len(data)))
	out = append(out, typ...)
	out = append(out, data...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[4:]))
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// stripPNG keeps a PNG image's drawing chunks up to IEND; an eXIf
// orientation is kept as an eXIf chunk holding only that.
func stripPNG(b []byte) ([]byte, bool) {
	if !bytes.HasPrefix(b, pngSignature) {
		return nil, false
	}
	out := make([]byte, 0, len(b))
	out = append(out, pngSignature...)
	orient := 1
	i := len(pngSignature)
	for i+12 <= len(b) {
		n := int(binary.BigEndian.Uint32(b[i:]))
		if n < 0 || n > len(b)-i-12 {
			return nil, false
		}
		typ := string(b[i+4 : i+8])
		chunk := b[i : i+12+n]
		if typ == "eXIf" {
			orient = tiffOrientation(b[i+8 : i+8+n])
		}
		if typ == "IDAT" && orient > 1 {
			out = append(out, pngChunk("eXIf", orientationTIFF(orient))...)
			orient = 1
		}
		if pngKeep[typ] {
			out = append(out, chunk...)
		}
		i += 12 + n
		if typ == "IEND" {
			return out, true
		}
	}
	return nil, false
}

// pngWithChunkBeforeIDAT puts a chunk just before an image's first IDAT.
func pngWithChunkBeforeIDAT(b, chunk []byte) []byte {
	i := len(pngSignature)
	for i+12 <= len(b) {
		n := int(binary.BigEndian.Uint32(b[i:]))
		if n > len(b)-i-12 {
			return b
		}
		if string(b[i+4:i+8]) == "IDAT" {
			out := append([]byte{}, b[:i]...)
			out = append(out, chunk...)
			return append(out, b[i:]...)
		}
		i += 12 + n
	}
	return b
}
