package ingest

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// A minimal protobuf wire-format reader and writer. Only the four wire types
// in use today are understood (varint 0, fixed64 1, length-delimited 2,
// fixed32 5); the deprecated group types fail decoding. Unknown fields are
// skipped, so newer senders that add fields keep working.

const (
	wtVarint  = 0
	wtFixed64 = 1
	wtBytes   = 2
	wtFixed32 = 5
)

// maxNesting bounds recursion into nested AnyValue arrays and maps.
const maxNesting = 32

var errPB = errors.New("ingest: malformed protobuf")

type pbDec struct{ b []byte }

func (d *pbDec) more() bool { return len(d.b) > 0 }

func (d *pbDec) uvarint() (uint64, error) {
	var x uint64
	var s uint
	for i := 0; i < len(d.b); i++ {
		if i == 10 {
			return 0, errPB
		}
		c := d.b[i]
		if c < 0x80 {
			if i == 9 && c > 1 {
				return 0, errPB
			}
			d.b = d.b[i+1:]
			return x | uint64(c)<<s, nil
		}
		x |= uint64(c&0x7f) << s
		s += 7
	}
	return 0, errPB
}

// key reads a field tag.
func (d *pbDec) key() (field, wt int, err error) {
	v, err := d.uvarint()
	if err != nil {
		return 0, 0, err
	}
	f := v >> 3
	if f == 0 || f > 1<<29-1 {
		return 0, 0, fmt.Errorf("%w: field number %d", errPB, f)
	}
	return int(f), int(v & 7), nil
}

func wantWT(got, want int) error {
	if got != want {
		return fmt.Errorf("%w: wire type %d, want %d", errPB, got, want)
	}
	return nil
}

// u64 reads a varint field (uint64, int64, int32, uint32, bool, enum).
func (d *pbDec) u64(wt int) (uint64, error) {
	if err := wantWT(wt, wtVarint); err != nil {
		return 0, err
	}
	return d.uvarint()
}

// sint32 reads a zigzag-encoded varint.
func (d *pbDec) sint32(wt int) (int32, error) {
	v, err := d.u64(wt)
	if err != nil {
		return 0, err
	}
	return int32(int64(v>>1) ^ -int64(v&1)), nil
}

func (d *pbDec) rawFixed64() (uint64, error) {
	if len(d.b) < 8 {
		return 0, errPB
	}
	v := binary.LittleEndian.Uint64(d.b)
	d.b = d.b[8:]
	return v, nil
}

// fix64 reads a fixed64, sfixed64 or double field's bits.
func (d *pbDec) fix64(wt int) (uint64, error) {
	if err := wantWT(wt, wtFixed64); err != nil {
		return 0, err
	}
	return d.rawFixed64()
}

func (d *pbDec) double(wt int) (float64, error) {
	v, err := d.fix64(wt)
	return math.Float64frombits(v), err
}

func (d *pbDec) fix32(wt int) (uint32, error) {
	if err := wantWT(wt, wtFixed32); err != nil {
		return 0, err
	}
	if len(d.b) < 4 {
		return 0, errPB
	}
	v := binary.LittleEndian.Uint32(d.b)
	d.b = d.b[4:]
	return v, nil
}

func (d *pbDec) bytes(wt int) ([]byte, error) {
	if err := wantWT(wt, wtBytes); err != nil {
		return nil, err
	}
	n, err := d.uvarint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(d.b)) {
		return nil, errPB
	}
	v := d.b[:n:n]
	d.b = d.b[n:]
	return v, nil
}

func (d *pbDec) str(wt int) (string, error) {
	b, err := d.bytes(wt)
	return string(b), err
}

// skip passes over a field of the given wire type.
func (d *pbDec) skip(wt int) error {
	switch wt {
	case wtVarint:
		_, err := d.uvarint()
		return err
	case wtFixed64:
		_, err := d.rawFixed64()
		return err
	case wtBytes:
		_, err := d.bytes(wt)
		return err
	case wtFixed32:
		_, err := d.fix32(wt)
		return err
	}
	return fmt.Errorf("%w: unsupported wire type %d", errPB, wt)
}

// packedFixed64 appends a repeated fixed64/double field, packed or not.
func (d *pbDec) packedFixed64(wt int, dst []uint64) ([]uint64, error) {
	if wt == wtFixed64 {
		v, err := d.rawFixed64()
		return append(dst, v), err
	}
	b, err := d.bytes(wt)
	if err != nil {
		return dst, err
	}
	if len(b)%8 != 0 {
		return dst, errPB
	}
	for i := 0; i < len(b); i += 8 {
		dst = append(dst, binary.LittleEndian.Uint64(b[i:]))
	}
	return dst, nil
}

// packedVarint appends a repeated varint field, packed or not.
func (d *pbDec) packedVarint(wt int, dst []uint64) ([]uint64, error) {
	if wt == wtVarint {
		v, err := d.uvarint()
		return append(dst, v), err
	}
	b, err := d.bytes(wt)
	if err != nil {
		return dst, err
	}
	sub := pbDec{b}
	for sub.more() {
		v, err := sub.uvarint()
		if err != nil {
			return dst, err
		}
		dst = append(dst, v)
	}
	return dst, nil
}

// pbEnc writes protobuf wire format. Fields are always written, even when
// they hold the zero value, which decoders accept.
type pbEnc struct{ b []byte }

func (e *pbEnc) uvarint(v uint64) { e.b = binary.AppendUvarint(e.b, v) }

func (e *pbEnc) key(field, wt int) { e.uvarint(uint64(field)<<3 | uint64(wt)) }

func (e *pbEnc) varintField(field int, v uint64) {
	e.key(field, wtVarint)
	e.uvarint(v)
}

func (e *pbEnc) sint32Field(field int, v int32) {
	e.varintField(field, uint64(uint32((v<<1)^(v>>31))))
}

func (e *pbEnc) fixed64Field(field int, v uint64) {
	e.key(field, wtFixed64)
	e.b = binary.LittleEndian.AppendUint64(e.b, v)
}

func (e *pbEnc) doubleField(field int, v float64) { e.fixed64Field(field, math.Float64bits(v)) }

func (e *pbEnc) fixed32Field(field int, v uint32) {
	e.key(field, wtFixed32)
	e.b = binary.LittleEndian.AppendUint32(e.b, v)
}

func (e *pbEnc) bytesField(field int, v []byte) {
	e.key(field, wtBytes)
	e.uvarint(uint64(len(v)))
	e.b = append(e.b, v...)
}

func (e *pbEnc) stringField(field int, v string) {
	e.key(field, wtBytes)
	e.uvarint(uint64(len(v)))
	e.b = append(e.b, v...)
}

// msg writes a nested message built by fn.
func (e *pbEnc) msg(field int, fn func(*pbEnc)) {
	var sub pbEnc
	fn(&sub)
	e.bytesField(field, sub.b)
}
