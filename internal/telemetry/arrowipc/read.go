package arrowipc

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"

	"wemanageit/internal/telemetry/model"
)

// Limits on what the reader accepts from one message.
const (
	maxMetadata = 64 << 20
	maxBody     = 16 << 30
)

// ReadFrames reads a wmi-frames container written by WriteFrames.
func ReadFrames(r io.Reader) ([]model.Frame, error) {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, fmt.Errorf("arrowipc: container header: %w", err)
	}
	if string(hdr[:4]) != Magic {
		return nil, errors.New("arrowipc: not a wmi-frames container")
	}
	if hdr[4] != Version {
		return nil, fmt.Errorf("arrowipc: unsupported container version %d", hdr[4])
	}
	frames := []model.Frame{}
	for i := 0; ; i++ {
		_, err := io.ReadFull(r, hdr[:])
		if err == io.EOF {
			return frames, nil
		}
		if err != nil {
			return nil, fmt.Errorf("arrowipc: frame %d length: %w", i, err)
		}
		lr := &io.LimitedReader{R: r, N: int64(binary.LittleEndian.Uint32(hdr[:]))}
		f, err := ReadStream(lr)
		if err != nil {
			return nil, fmt.Errorf("frame %d: %w", i, err)
		}
		if lr.N != 0 {
			return nil, fmt.Errorf("arrowipc: frame %d: %d trailing bytes", i, lr.N)
		}
		frames = append(frames, f)
	}
}

// ReadStream reads one plain Arrow IPC stream into a frame. It accepts the
// streams WriteStream writes and plain streams from other Arrow writers
// whose columns are Timestamp, Int, FloatingPoint, Utf8 or Bool; record
// batches are concatenated.
func ReadStream(r io.Reader) (f model.Frame, err error) {
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(runtime.Error); !ok {
				panic(p)
			}
			err = fmt.Errorf("arrowipc: corrupt message: %v", p)
		}
	}()
	meta, _, err := readMessage(r)
	if err != nil {
		return f, err
	}
	if meta == nil {
		return f, errors.New("arrowipc: stream has no schema")
	}
	msg := rootTable(meta)
	if msg.u8(1, 0) != headerSchema {
		return f, errors.New("arrowipc: stream does not start with a schema")
	}
	schema, _ := msg.table(2)
	specs, err := decodeSchema(schema, &f)
	if err != nil {
		return f, err
	}
	for {
		meta, body, err := readMessage(r)
		if err != nil {
			return f, err
		}
		if meta == nil {
			return f, nil
		}
		msg := rootTable(meta)
		switch msg.u8(1, 0) {
		case headerRecordBatch:
			rb, _ := msg.table(2)
			if err := decodeBatch(rb, body, specs, &f); err != nil {
				return f, err
			}
		case headerDictionary:
			return f, errors.New("arrowipc: dictionary-encoded columns are not supported")
		default:
			return f, fmt.Errorf("arrowipc: unexpected message type %d", msg.u8(1, 0))
		}
	}
}

// readMessage reads one encapsulated message; nil metadata means end of
// stream (marker or end of input).
func readMessage(r io.Reader) ([]byte, []byte, error) {
	var word [4]byte
	if _, err := io.ReadFull(r, word[:]); err != nil {
		if err == io.EOF {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("arrowipc: message prefix: %w", err)
	}
	size := binary.LittleEndian.Uint32(word[:])
	if size == 0xFFFFFFFF {
		if _, err := io.ReadFull(r, word[:]); err != nil {
			return nil, nil, fmt.Errorf("arrowipc: message length: %w", err)
		}
		size = binary.LittleEndian.Uint32(word[:])
	}
	if size == 0 {
		return nil, nil, nil
	}
	if size > maxMetadata {
		return nil, nil, fmt.Errorf("arrowipc: metadata of %d bytes is too large", size)
	}
	meta, err := readN(r, int64(size))
	if err != nil {
		return nil, nil, fmt.Errorf("arrowipc: message metadata: %w", err)
	}
	bodyLen := rootTable(meta).i64(3, 0)
	if bodyLen < 0 || bodyLen > maxBody {
		return nil, nil, fmt.Errorf("arrowipc: invalid body length %d", bodyLen)
	}
	body, err := readN(r, bodyLen)
	if err != nil {
		return nil, nil, fmt.Errorf("arrowipc: message body: %w", err)
	}
	return meta, body, nil
}

// readN reads exactly n bytes, growing its buffer as data arrives so that a
// corrupt length cannot force a huge allocation up front.
func readN(r io.Reader, n int64) ([]byte, error) {
	var buf bytes.Buffer
	if n <= 1<<20 {
		buf.Grow(int(n))
	}
	if _, err := io.CopyN(&buf, r, n); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return buf.Bytes(), nil
}

// colSpec is what the batch decoder needs to know about a column.
type colSpec struct {
	typ     uint8
	ftype   model.FieldType
	unitMul float64 // timestamp unit to milliseconds
	bits    int     // Int bit width, FloatingPoint 16/32/64
	signed  bool
	asJSON  bool
}

func keyValueMap(t table, slot int) map[string]string {
	start, n := t.vector(slot, 4)
	m := make(map[string]string, n)
	for j := 0; j < n; j++ {
		kv := t.tableAt(start, j)
		m[kv.str(0)] = kv.str(1)
	}
	return m
}

func decodeSchema(s table, f *model.Frame) ([]colSpec, error) {
	smd := keyValueMap(s, 2)
	f.Name, f.RefID = smd["name"], smd["refId"]
	if m := smd["meta"]; m != "" {
		if err := json.Unmarshal([]byte(m), &f.Meta); err != nil {
			return nil, fmt.Errorf("arrowipc: frame meta: %w", err)
		}
	}
	start, n := s.vector(1, 4)
	specs := make([]colSpec, n)
	f.Fields = make([]model.Field, n)
	for i := 0; i < n; i++ {
		af := s.tableAt(start, i)
		md := keyValueMap(af, 6)
		fd := model.Field{Name: af.str(0), Values: []any{}}
		if v, ok := md["name"]; ok {
			fd.Name = v
		}
		if l := md["labels"]; l != "" {
			if err := json.Unmarshal([]byte(l), &fd.Labels); err != nil {
				return nil, fmt.Errorf("arrowipc: field %q labels: %w", fd.Name, err)
			}
		}
		if c := md["config"]; c != "" {
			if err := json.Unmarshal([]byte(c), &fd.Config); err != nil {
				return nil, fmt.Errorf("arrowipc: field %q config: %w", fd.Name, err)
			}
		}
		if _, n := af.vector(5, 4); n > 0 {
			return nil, fmt.Errorf("arrowipc: field %q: nested types are not supported", fd.Name)
		}
		if _, ok := af.table(4); ok {
			return nil, fmt.Errorf("arrowipc: field %q: dictionary encoding is not supported", fd.Name)
		}
		sp := colSpec{typ: af.u8(2, 0)}
		tt, _ := af.table(3)
		switch sp.typ {
		case typeTimestamp:
			sp.ftype = model.FieldTime
			switch tt.i16(0, unitSecond) {
			case unitSecond:
				sp.unitMul = 1000
			case unitMillisecond:
				sp.unitMul = 1
			case unitMicrosecond:
				sp.unitMul = 1e-3
			case unitNanosecond:
				sp.unitMul = 1e-6
			}
		case typeFloatingPoint:
			sp.ftype = model.FieldNumber
			switch tt.i16(0, precisionHalf) {
			case precisionSingle:
				sp.bits = 32
			case precisionDouble:
				sp.bits = 64
			default:
				return nil, fmt.Errorf("arrowipc: field %q: half floats are not supported", fd.Name)
			}
		case typeInt:
			sp.ftype = model.FieldNumber
			sp.bits = int(tt.i32(0, 0))
			sp.signed = tt.u8(1, 0) != 0
			if sp.bits != 8 && sp.bits != 16 && sp.bits != 32 && sp.bits != 64 {
				return nil, fmt.Errorf("arrowipc: field %q: bad int width %d", fd.Name, sp.bits)
			}
		case typeUtf8:
			sp.ftype = model.FieldString
		case typeBool:
			sp.ftype = model.FieldBoolean
		default:
			return nil, fmt.Errorf("arrowipc: field %q: unsupported Arrow type %d", fd.Name, sp.typ)
		}
		if t, ok := md["type"]; ok {
			switch model.FieldType(t) {
			case model.FieldOther:
				if sp.typ != typeUtf8 {
					return nil, fmt.Errorf("arrowipc: field %q: other must be Utf8", fd.Name)
				}
				sp.asJSON = true
				sp.ftype = model.FieldOther
			case model.FieldTime:
				if sp.typ == typeInt {
					sp.ftype, sp.unitMul = model.FieldTime, 1
				}
			}
		}
		fd.Type = sp.ftype
		specs[i] = sp
		f.Fields[i] = fd
	}
	return specs, nil
}

func decodeBatch(rb table, body []byte, specs []colSpec, f *model.Frame) error {
	if _, ok := rb.table(3); ok {
		return errors.New("arrowipc: compressed record batches are not supported")
	}
	n := rb.i64(0, 0)
	nodeStart, nodes := rb.vector(1, 16)
	bufStart, nbufs := rb.vector(2, 16)
	if nodes != len(specs) {
		return fmt.Errorf("arrowipc: record batch has %d nodes for %d fields", nodes, len(specs))
	}
	nextBuf := 0
	buffer := func() ([]byte, error) {
		if nextBuf >= nbufs {
			return nil, errors.New("arrowipc: record batch has too few buffers")
		}
		p := bufStart + 16*nextBuf
		nextBuf++
		off, ln := rb.i64At(p), rb.i64At(p+8)
		if off < 0 || ln < 0 || off+ln > int64(len(body)) {
			return nil, errors.New("arrowipc: buffer outside the message body")
		}
		return body[off : off+ln], nil
	}
	for i, sp := range specs {
		length := rb.i64At(nodeStart + 16*i)
		nulls := rb.i64At(nodeStart + 16*i + 8)
		if length != n || length < 0 {
			return fmt.Errorf("arrowipc: column %d has %d rows, batch has %d", i, length, n)
		}
		// Every supported layout needs at least one bit of body per row.
		if length > 8*int64(len(body)) {
			return fmt.Errorf("arrowipc: column %d: %d rows do not fit the body", i, length)
		}
		rows := int(length)
		validity, err := buffer()
		if err != nil {
			return err
		}
		if nulls > 0 && len(validity) < (rows+7)/8 {
			return fmt.Errorf("arrowipc: column %d validity bitmap is short", i)
		}
		valid := func(j int) bool { return nulls == 0 || validity[j>>3]&(1<<(j&7)) != 0 }
		data, err := buffer()
		if err != nil {
			return err
		}
		vals := make([]any, rows)
		switch sp.typ {
		case typeTimestamp, typeInt, typeFloatingPoint:
			width := 8
			if sp.typ != typeTimestamp {
				width = sp.bits / 8
			}
			if len(data) < width*rows {
				return fmt.Errorf("arrowipc: column %d data is short", i)
			}
			for j := 0; j < rows; j++ {
				if !valid(j) {
					continue
				}
				vals[j] = numeric(sp, data[j*width:])
			}
		case typeBool:
			if len(data) < (rows+7)/8 {
				return fmt.Errorf("arrowipc: column %d data is short", i)
			}
			for j := 0; j < rows; j++ {
				if valid(j) {
					vals[j] = data[j>>3]&(1<<(j&7)) != 0
				}
			}
		case typeUtf8:
			strs, err := buffer()
			if err != nil {
				return err
			}
			if rows > 0 && len(data) < 4*(rows+1) {
				return fmt.Errorf("arrowipc: column %d offsets are short", i)
			}
			for j := 0; j < rows; j++ {
				if !valid(j) {
					continue
				}
				a := int(int32(binary.LittleEndian.Uint32(data[4*j:])))
				b := int(int32(binary.LittleEndian.Uint32(data[4*j+4:])))
				if a < 0 || b < a || b > len(strs) {
					return fmt.Errorf("arrowipc: column %d row %d has bad offsets", i, j)
				}
				s := string(strs[a:b])
				if !sp.asJSON {
					vals[j] = s
					continue
				}
				var v any
				if err := json.Unmarshal([]byte(s), &v); err != nil {
					return fmt.Errorf("arrowipc: column %d row %d: %w", i, j, err)
				}
				vals[j] = v
			}
		}
		f.Fields[i].Values = append(f.Fields[i].Values, vals...)
	}
	return nil
}

func numeric(sp colSpec, b []byte) any {
	var i int64
	var u uint64
	switch {
	case sp.typ == typeFloatingPoint && sp.bits == 32:
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))
	case sp.typ == typeFloatingPoint:
		return math.Float64frombits(binary.LittleEndian.Uint64(b))
	case sp.typ == typeTimestamp:
		i = int64(binary.LittleEndian.Uint64(b))
	default:
		switch sp.bits {
		case 8:
			u, i = uint64(b[0]), int64(int8(b[0]))
		case 16:
			v := binary.LittleEndian.Uint16(b)
			u, i = uint64(v), int64(int16(v))
		case 32:
			v := binary.LittleEndian.Uint32(b)
			u, i = uint64(v), int64(int32(v))
		default:
			u = binary.LittleEndian.Uint64(b)
			i = int64(u)
		}
	}
	if sp.ftype == model.FieldTime {
		switch sp.unitMul {
		case 1:
			return i
		case 1000:
			return i * 1000
		}
		d := int64(math.Round(1 / sp.unitMul))
		q := i / d
		if i%d < 0 {
			q--
		}
		return q
	}
	if !sp.signed && sp.typ == typeInt {
		return float64(u)
	}
	return float64(i)
}
