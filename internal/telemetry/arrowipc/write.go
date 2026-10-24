// Package arrowipc encodes query result frames as Apache Arrow IPC streams
// for the browser, with a small hand-written FlatBuffers builder (core does
// not depend on the Arrow Go library).
//
// # Container ("wmi-frames")
//
// A response carries several frames, and an Arrow IPC stream holds one
// schema, so frames are wrapped in a container. All integers are little
// endian, and every stream starts on an 8-byte boundary so a browser can
// read it without copying:
//
//	header:  "WMIF" | version byte (1) | 3 reserved zero bytes
//	frame*:  uint32 stream length | uint32 reserved (0) | Arrow IPC stream
//
// The container ends at end of input. Each stream is a complete Arrow IPC
// stream (format version V5): a Schema message, one RecordBatch message
// (also for zero rows) and the end-of-stream marker 0xFFFFFFFF 0x00000000.
//
// # Frame mapping (mirrors Grafana's Arrow frames)
//
// One Arrow field per frame field, all nullable (nil values are nulls):
//
//	time    -> Timestamp(MILLISECOND, "UTC") (int64 ms)
//	number  -> FloatingPoint(DOUBLE)
//	string  -> Utf8
//	boolean -> Bool
//	other   -> Utf8 holding the value as JSON
//
// Field custom_metadata: "name" (display name), "type" (our FieldType),
// "labels" (JSON object, when present), "config" (JSON, when present).
// Schema custom_metadata: "name", "refId" and "meta" (JSON of FrameMeta).
// Utf8 columns use int32 offsets, so a column's string data is limited to
// 2 GiB.
//
// Verified against the apache-arrow npm package, version 21.2.0 (the web app
// pins the same version): it reads every stream written here with correct
// schemas, metadata and values, and ReadStream reads streams it writes.
package arrowipc

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"wemanageit/internal/telemetry/model"
)

// Magic and Version open a wmi-frames container.
const (
	Magic   = "WMIF"
	Version = 1
)

// Arrow enum values (Schema.fbs, Message.fbs).
const (
	metadataV5 = 4

	headerSchema      = 1
	headerDictionary  = 2
	headerRecordBatch = 3

	typeInt           = 2
	typeFloatingPoint = 3
	typeUtf8          = 5
	typeBool          = 6
	typeTimestamp     = 10

	unitSecond      = 0
	unitMillisecond = 1
	unitMicrosecond = 2
	unitNanosecond  = 3

	precisionHalf   = 0
	precisionSingle = 1
	precisionDouble = 2
)

var eos = []byte{0xFF, 0xFF, 0xFF, 0xFF, 0, 0, 0, 0}

// WriteFrames writes frames as a wmi-frames container.
func WriteFrames(w io.Writer, frames []model.Frame) error {
	if _, err := w.Write([]byte{'W', 'M', 'I', 'F', Version, 0, 0, 0}); err != nil {
		return err
	}
	var buf bytes.Buffer
	for i := range frames {
		buf.Reset()
		if err := WriteStream(&buf, frames[i]); err != nil {
			return fmt.Errorf("frame %d: %w", i, err)
		}
		if buf.Len() > math.MaxUint32 {
			return fmt.Errorf("frame %d: stream of %d bytes exceeds 4 GiB", i, buf.Len())
		}
		var hdr [8]byte
		binary.LittleEndian.PutUint32(hdr[:], uint32(buf.Len()))
		if _, err := w.Write(hdr[:]); err != nil {
			return err
		}
		if _, err := w.Write(buf.Bytes()); err != nil {
			return err
		}
	}
	return nil
}

// column is one encoded Arrow array.
type column struct {
	typ     uint8
	nulls   int
	buffers [][]byte
}

// WriteStream writes one frame as a plain Arrow IPC stream.
func WriteStream(w io.Writer, f model.Frame) error {
	n := f.Len()
	cols := make([]column, len(f.Fields))
	for i := range f.Fields {
		fd := &f.Fields[i]
		if len(fd.Values) != n {
			return fmt.Errorf("field %q has %d values, want %d", fd.Name, len(fd.Values), n)
		}
		c, err := encodeColumn(fd)
		if err != nil {
			return fmt.Errorf("field %q: %w", fd.Name, err)
		}
		cols[i] = c
	}
	schema, err := schemaMessage(f, cols)
	if err != nil {
		return err
	}
	if err := writeMessage(w, schema, nil); err != nil {
		return err
	}
	if err := writeMessage(w, batchMessage(n, cols), cols); err != nil {
		return err
	}
	_, err = w.Write(eos)
	return err
}

func pad8(n int) int { return (n + 7) &^ 7 }

func writeMessage(w io.Writer, meta []byte, cols []column) error {
	ml := pad8(len(meta))
	out := make([]byte, 8+ml)
	binary.LittleEndian.PutUint32(out, 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(out[4:], uint32(ml))
	copy(out[8:], meta)
	if _, err := w.Write(out); err != nil {
		return err
	}
	var zeros [8]byte
	for _, c := range cols {
		for _, b := range c.buffers {
			if _, err := w.Write(b); err != nil {
				return err
			}
			if p := pad8(len(b)) - len(b); p > 0 {
				if _, err := w.Write(zeros[:p]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type bitmap struct {
	b     []byte
	nulls int
}

func newBitmap(n int) bitmap { return bitmap{b: make([]byte, (n+7)/8)} }

func (m *bitmap) set(i int, ok bool) {
	if ok {
		m.b[i>>3] |= 1 << (i & 7)
	} else {
		m.nulls++
	}
}

// validity is the validity buffer: empty when nothing is null.
func (m *bitmap) validity() []byte {
	if m.nulls == 0 {
		return nil
	}
	return m.b
}

func encodeColumn(fd *model.Field) (column, error) {
	n := len(fd.Values)
	valid := newBitmap(n)
	switch fd.Type {
	case model.FieldTime:
		data := make([]byte, 8*n)
		for i, v := range fd.Values {
			ms, ok, err := toMillis(v)
			if err != nil {
				return column{}, fmt.Errorf("row %d: %w", i, err)
			}
			valid.set(i, ok)
			binary.LittleEndian.PutUint64(data[8*i:], uint64(ms))
		}
		return column{typ: typeTimestamp, nulls: valid.nulls, buffers: [][]byte{valid.validity(), data}}, nil
	case model.FieldNumber:
		data := make([]byte, 8*n)
		for i, v := range fd.Values {
			f, ok, err := toFloat(v)
			if err != nil {
				return column{}, fmt.Errorf("row %d: %w", i, err)
			}
			valid.set(i, ok)
			binary.LittleEndian.PutUint64(data[8*i:], math.Float64bits(f))
		}
		return column{typ: typeFloatingPoint, nulls: valid.nulls, buffers: [][]byte{valid.validity(), data}}, nil
	case model.FieldBoolean:
		vals := newBitmap(n)
		for i, v := range fd.Values {
			switch x := v.(type) {
			case nil:
				valid.set(i, false)
			case bool:
				valid.set(i, true)
				if x {
					vals.set(i, true)
				}
			case *bool:
				valid.set(i, x != nil)
				if x != nil && *x {
					vals.set(i, true)
				}
			default:
				return column{}, fmt.Errorf("row %d: %T is not a boolean", i, v)
			}
		}
		return column{typ: typeBool, nulls: valid.nulls, buffers: [][]byte{valid.validity(), vals.b}}, nil
	case model.FieldString, model.FieldOther, "":
		offsets := make([]byte, 4*(n+1))
		var data []byte
		for i, v := range fd.Values {
			s, ok, err := toText(v, fd.Type == model.FieldOther)
			if err != nil {
				return column{}, fmt.Errorf("row %d: %w", i, err)
			}
			valid.set(i, ok)
			data = append(data, s...)
			if len(data) > math.MaxInt32 {
				return column{}, errors.New("string data exceeds 2 GiB (Arrow Utf8 int32 offsets)")
			}
			binary.LittleEndian.PutUint32(offsets[4*(i+1):], uint32(len(data)))
		}
		if data == nil {
			data = []byte{}
		}
		return column{typ: typeUtf8, nulls: valid.nulls, buffers: [][]byte{valid.validity(), offsets, data}}, nil
	}
	return column{}, fmt.Errorf("unknown field type %q", fd.Type)
}

func toMillis(v any) (int64, bool, error) {
	switch x := v.(type) {
	case nil:
		return 0, false, nil
	case int64:
		return x, true, nil
	case *int64:
		if x == nil {
			return 0, false, nil
		}
		return *x, true, nil
	case int:
		return int64(x), true, nil
	case int32:
		return int64(x), true, nil
	case uint32:
		return int64(x), true, nil
	case float64:
		return int64(x), true, nil
	case time.Time:
		return x.UnixMilli(), true, nil
	case json.Number:
		i, err := x.Int64()
		return i, err == nil, err
	}
	return 0, false, fmt.Errorf("%T is not a time", v)
}

func toFloat(v any) (float64, bool, error) {
	switch x := v.(type) {
	case nil:
		return 0, false, nil
	case float64:
		return x, true, nil
	case *float64:
		if x == nil {
			return 0, false, nil
		}
		return *x, true, nil
	case float32:
		return float64(x), true, nil
	case int:
		return float64(x), true, nil
	case int64:
		return float64(x), true, nil
	case int32:
		return float64(x), true, nil
	case uint64:
		return float64(x), true, nil
	case uint32:
		return float64(x), true, nil
	case json.Number:
		f, err := x.Float64()
		return f, err == nil, err
	}
	return 0, false, fmt.Errorf("%T is not a number", v)
}

func toText(v any, asJSON bool) (string, bool, error) {
	if v == nil {
		return "", false, nil
	}
	if asJSON {
		b, err := json.Marshal(v)
		if err != nil {
			return "", false, err
		}
		return string(b), true, nil
	}
	switch x := v.(type) {
	case string:
		return x, true, nil
	case *string:
		if x == nil {
			return "", false, nil
		}
		return *x, true, nil
	case []byte:
		return string(x), true, nil
	case fmt.Stringer:
		return x.String(), true, nil
	}
	return "", false, fmt.Errorf("%T is not a string", v)
}

func keyValues(b *builder, kv [][2]string) int {
	offs := make([]int, 0, len(kv))
	for _, p := range kv {
		k, v := b.str(p[0]), b.str(p[1])
		b.start(2)
		b.addOffset(0, k)
		b.addOffset(1, v)
		offs = append(offs, b.end())
	}
	return b.offsets(offs)
}

func jsonString(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func schemaMessage(f model.Frame, cols []column) ([]byte, error) {
	b := newBuilder(1024)
	fields := make([]int, len(f.Fields))
	for i := range f.Fields {
		fd := &f.Fields[i]
		md := [][2]string{{"name", fd.Name}, {"type", string(fd.Type)}}
		if fd.Type == "" {
			md[1][1] = string(model.FieldString)
		}
		if len(fd.Labels) > 0 {
			s, err := jsonString(fd.Labels)
			if err != nil {
				return nil, err
			}
			md = append(md, [2]string{"labels", s})
		}
		if len(fd.Config) > 0 {
			s, err := jsonString(fd.Config)
			if err != nil {
				return nil, fmt.Errorf("field %q config: %w", fd.Name, err)
			}
			md = append(md, [2]string{"config", s})
		}
		name := b.str(fd.Name)
		var typ int
		switch cols[i].typ {
		case typeTimestamp:
			tz := b.str("UTC")
			b.start(2)
			b.addOffset(1, tz)
			b.addI16(0, unitMillisecond)
			typ = b.end()
		case typeFloatingPoint:
			b.start(1)
			b.addI16(0, precisionDouble)
			typ = b.end()
		default: // Utf8, Bool: empty tables
			b.start(0)
			typ = b.end()
		}
		children := b.offsets(nil)
		meta := keyValues(b, md)
		b.start(7)
		b.addOffset(0, name)
		b.addOffset(3, typ)
		b.addOffset(5, children)
		b.addOffset(6, meta)
		b.addU8(1, 1) // nullable
		b.addU8(2, cols[i].typ)
		fields[i] = b.end()
	}
	fv := b.offsets(fields)
	meta, err := jsonString(f.Meta)
	if err != nil {
		return nil, fmt.Errorf("frame meta: %w", err)
	}
	smd := keyValues(b, [][2]string{{"name", f.Name}, {"refId", f.RefID}, {"meta", meta}})
	b.start(4)
	b.addOffset(1, fv)
	b.addOffset(2, smd)
	b.addI16(0, 0) // little endian
	schema := b.end()
	return finishMessage(b, headerSchema, schema, 0), nil
}

func batchMessage(n int, cols []column) []byte {
	b := newBuilder(256)
	var nodes, bufs [][2]int64
	off := 0
	for _, c := range cols {
		nodes = append(nodes, [2]int64{int64(n), int64(c.nulls)})
		for _, buf := range c.buffers {
			bufs = append(bufs, [2]int64{int64(off), int64(len(buf))})
			off += pad8(len(buf))
		}
	}
	bv := b.struct128s(bufs)
	nv := b.struct128s(nodes)
	b.start(3)
	b.addI64(0, int64(n))
	b.addOffset(1, nv)
	b.addOffset(2, bv)
	rb := b.end()
	return finishMessage(b, headerRecordBatch, rb, int64(off))
}

func finishMessage(b *builder, headerType uint8, header int, bodyLen int64) []byte {
	b.start(5)
	b.addI64(3, bodyLen)
	b.addOffset(2, header)
	b.addI16(0, metadataV5)
	b.addU8(1, headerType)
	return b.finish(b.end())
}
