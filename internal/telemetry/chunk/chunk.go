// Package chunk packs a series' samples into Gorilla-compressed chunks:
// delta-of-delta timestamps and XOR-encoded floats (Facebook's Gorilla
// paper, as Prometheus does), about 1.3–2 bytes a sample for regular
// scrapes.
package chunk

import (
	"encoding/binary"
	"errors"
	"math"
	"math/bits"

	"wemanageit/internal/telemetry/model"
)

// ErrCorrupt is returned for data that does not decode.
var ErrCorrupt = errors.New("chunk: corrupt data")

// ErrOrder is returned when a sample is not after the previous one.
var ErrOrder = errors.New("chunk: samples out of order")

type bitWriter struct {
	b     []byte
	count uint8 // free bits in the last byte
}

func (w *bitWriter) bit(on bool) {
	if w.count == 0 {
		w.b = append(w.b, 0)
		w.count = 8
	}
	if on {
		w.b[len(w.b)-1] |= 1 << (w.count - 1)
	}
	w.count--
}

func (w *bitWriter) bits(u uint64, n int) {
	for n > 0 {
		if w.count == 0 {
			w.b = append(w.b, 0)
			w.count = 8
		}
		take := int(w.count)
		if take > n {
			take = n
		}
		shift := n - take
		v := byte((u >> uint(shift)) & ((1 << uint(take)) - 1))
		w.b[len(w.b)-1] |= v << (w.count - uint8(take))
		w.count -= uint8(take)
		n -= take
	}
}

type bitReader struct {
	b   []byte
	pos int // bit position
}

func (r *bitReader) bit() (bool, error) {
	if r.pos >= len(r.b)*8 {
		return false, ErrCorrupt
	}
	v := r.b[r.pos/8]&(1<<(7-uint(r.pos%8))) != 0
	r.pos++
	return v, nil
}

func (r *bitReader) bits(n int) (uint64, error) {
	if r.pos+n > len(r.b)*8 {
		return 0, ErrCorrupt
	}
	var u uint64
	for n > 0 {
		off := r.pos % 8
		avail := 8 - off
		take := avail
		if take > n {
			take = n
		}
		cur := uint64(r.b[r.pos/8]>>(uint(avail-take))) & ((1 << uint(take)) - 1)
		u = u<<uint(take) | cur
		r.pos += take
		n -= take
	}
	return u, nil
}

// Encoder appends samples to a chunk.
type Encoder struct {
	w        bitWriter
	n        int
	t, delta int64
	v        uint64
	leading  uint8
	trailing uint8
}

// NewEncoder starts an empty chunk.
func NewEncoder() *Encoder { return &Encoder{leading: 0xff} }

// Append adds a sample; timestamps must strictly increase.
func (e *Encoder) Append(t int64, v float64) error {
	vb := math.Float64bits(v)
	switch e.n {
	case 0:
		var buf [binary.MaxVarintLen64]byte
		k := binary.PutVarint(buf[:], t)
		for _, c := range buf[:k] {
			e.w.bits(uint64(c), 8)
		}
		e.w.bits(vb, 64)
	case 1:
		if t <= e.t {
			return ErrOrder
		}
		d := t - e.t
		var buf [binary.MaxVarintLen64]byte
		k := binary.PutUvarint(buf[:], uint64(d))
		for _, c := range buf[:k] {
			e.w.bits(uint64(c), 8)
		}
		e.value(vb)
		e.delta = d
	default:
		if t <= e.t {
			return ErrOrder
		}
		d := t - e.t
		dod := d - e.delta
		switch {
		case dod == 0:
			e.w.bit(false)
		case -8191 <= dod && dod <= 8192:
			e.w.bits(0b10, 2)
			e.w.bits(uint64(dod)&(1<<14-1), 14)
		case -65535 <= dod && dod <= 65536:
			e.w.bits(0b110, 3)
			e.w.bits(uint64(dod)&(1<<17-1), 17)
		case -524287 <= dod && dod <= 524288:
			e.w.bits(0b1110, 4)
			e.w.bits(uint64(dod)&(1<<20-1), 20)
		default:
			e.w.bits(0b1111, 4)
			e.w.bits(uint64(dod), 64)
		}
		e.value(vb)
		e.delta = d
	}
	e.t, e.v = t, vb
	e.n++
	return nil
}

func (e *Encoder) value(vb uint64) {
	x := vb ^ e.v
	if x == 0 {
		e.w.bit(false)
		return
	}
	e.w.bit(true)
	lead := uint8(bits.LeadingZeros64(x))
	trail := uint8(bits.TrailingZeros64(x))
	if lead >= 32 {
		lead = 31
	}
	if e.leading != 0xff && lead >= e.leading && trail >= e.trailing {
		e.w.bit(false)
		e.w.bits(x>>e.trailing, 64-int(e.leading)-int(e.trailing))
		return
	}
	e.leading, e.trailing = lead, trail
	e.w.bit(true)
	e.w.bits(uint64(lead), 5)
	sig := 64 - lead - trail
	// 64 significant bits are written as 0 (it cannot otherwise occur).
	e.w.bits(uint64(sig)&63, 6)
	e.w.bits(x>>trail, int(sig))
}

// Count is the number of samples appended.
func (e *Encoder) Count() int { return e.n }

// Bytes returns the encoded chunk: a 2-byte sample count, then the bits.
func (e *Encoder) Bytes() []byte {
	out := make([]byte, 2+len(e.w.b))
	binary.BigEndian.PutUint16(out, uint16(e.n))
	copy(out[2:], e.w.b)
	return out
}

// Encode packs samples in time order into one chunk (at most 65535).
func Encode(samples []model.Sample) ([]byte, error) {
	if len(samples) > 65535 {
		return nil, errors.New("chunk: too many samples")
	}
	e := NewEncoder()
	for _, s := range samples {
		if err := e.Append(s.T, s.V); err != nil {
			return nil, err
		}
	}
	return e.Bytes(), nil
}

// Decode returns every sample of a chunk.
func Decode(data []byte) ([]model.Sample, error) {
	return DecodeRange(data, math.MinInt64, math.MaxInt64)
}

// DecodeRange returns the samples with from <= t <= to.
func DecodeRange(data []byte, from, to int64) ([]model.Sample, error) {
	if len(data) < 2 {
		return nil, ErrCorrupt
	}
	n := int(binary.BigEndian.Uint16(data))
	r := &bitReader{b: data[2:]}
	out := make([]model.Sample, 0, n)
	var t, delta int64
	var v uint64
	var leading, trailing uint8
	readByte := func() (byte, error) {
		u, err := r.bits(8)
		return byte(u), err
	}
	for i := 0; i < n; i++ {
		switch i {
		case 0:
			x, err := readVarint(readByte)
			if err != nil {
				return nil, err
			}
			t = x
			u, err := r.bits(64)
			if err != nil {
				return nil, err
			}
			v = u
		case 1:
			d, err := readUvarint(readByte)
			if err != nil {
				return nil, err
			}
			delta = int64(d)
			t += delta
			if v, leading, trailing, err = readValue(r, v, leading, trailing); err != nil {
				return nil, err
			}
		default:
			var dod int64
			var sz int
			for k := 0; k < 4; k++ {
				b, err := r.bit()
				if err != nil {
					return nil, err
				}
				if !b {
					break
				}
				sz++
			}
			switch sz {
			case 0:
			case 1, 2, 3:
				w := []int{0, 14, 17, 20}[sz]
				u, err := r.bits(w)
				if err != nil {
					return nil, err
				}
				// Two's complement in w bits; the top value is positive,
				// as written (ranges are [-(2^(w-1)-1), 2^(w-1)]).
				dod = int64(u)
				if u > 1<<(uint(w)-1) {
					dod -= int64(1) << uint(w)
				}
			case 4:
				u, err := r.bits(64)
				if err != nil {
					return nil, err
				}
				dod = int64(u)
			}
			delta += dod
			t += delta
			var err error
			if v, leading, trailing, err = readValue(r, v, leading, trailing); err != nil {
				return nil, err
			}
		}
		if t > to {
			break
		}
		if t >= from {
			out = append(out, model.Sample{T: t, V: math.Float64frombits(v)})
		}
	}
	return out, nil
}

func readValue(r *bitReader, v uint64, leading, trailing uint8) (uint64, uint8, uint8, error) {
	b, err := r.bit()
	if err != nil {
		return 0, 0, 0, err
	}
	if !b {
		return v, leading, trailing, nil
	}
	b, err = r.bit()
	if err != nil {
		return 0, 0, 0, err
	}
	if b {
		l, err := r.bits(5)
		if err != nil {
			return 0, 0, 0, err
		}
		s, err := r.bits(6)
		if err != nil {
			return 0, 0, 0, err
		}
		if s == 0 {
			s = 64
		}
		leading = uint8(l)
		trailing = 64 - leading - uint8(s)
	}
	sig := 64 - int(leading) - int(trailing)
	x, err := r.bits(sig)
	if err != nil {
		return 0, 0, 0, err
	}
	return v ^ (x << trailing), leading, trailing, nil
}

func readUvarint(next func() (byte, error)) (uint64, error) {
	var x uint64
	var s uint
	for i := 0; i < binary.MaxVarintLen64; i++ {
		b, err := next()
		if err != nil {
			return 0, err
		}
		if b < 0x80 {
			return x | uint64(b)<<s, nil
		}
		x |= uint64(b&0x7f) << s
		s += 7
	}
	return 0, ErrCorrupt
}

func readVarint(next func() (byte, error)) (int64, error) {
	ux, err := readUvarint(next)
	x := int64(ux >> 1)
	if ux&1 != 0 {
		x = ^x
	}
	return x, err
}
