package arrowipc

import "encoding/binary"

// builder is a minimal FlatBuffers builder. Like the reference
// implementation it fills its buffer back to front: an object's "offset" is
// its distance from the end of the finished buffer. Tables, vectors and
// strings must be finished before the table that references them starts.
type builder struct {
	buf      []byte // used bytes are buf[head:]
	head     int
	minalign int
	vtable   []int // field offsets of the table being built (0 = absent)
	objEnd   int
}

func newBuilder(size int) *builder {
	return &builder{buf: make([]byte, size), head: size, minalign: 1}
}

func (b *builder) offset() int { return len(b.buf) - b.head }

func (b *builder) ensure(n int) {
	if b.head >= n {
		return
	}
	used := len(b.buf) - b.head
	nb := make([]byte, 2*len(b.buf)+n)
	copy(nb[len(nb)-used:], b.buf[b.head:])
	b.head = len(nb) - used
	b.buf = nb
}

func (b *builder) pad(n int) {
	b.ensure(n)
	for i := 0; i < n; i++ {
		b.head--
		b.buf[b.head] = 0
	}
}

// prep aligns so that an element of size bytes, written after additional
// more bytes, lands on a size-byte boundary.
func (b *builder) prep(size, additional int) {
	if size > b.minalign {
		b.minalign = size
	}
	b.pad(-(b.offset() + additional) & (size - 1))
}

func (b *builder) putU8(v uint8) {
	b.ensure(1)
	b.head--
	b.buf[b.head] = v
}

func (b *builder) putU16(v uint16) {
	b.ensure(2)
	b.head -= 2
	binary.LittleEndian.PutUint16(b.buf[b.head:], v)
}

func (b *builder) putU32(v uint32) {
	b.ensure(4)
	b.head -= 4
	binary.LittleEndian.PutUint32(b.buf[b.head:], v)
}

func (b *builder) putU64(v uint64) {
	b.ensure(8)
	b.head -= 8
	binary.LittleEndian.PutUint64(b.buf[b.head:], v)
}

// uoffset writes a reference to the object at off.
func (b *builder) uoffset(off int) {
	b.prep(4, 0)
	b.putU32(uint32(b.offset() - off + 4))
}

func (b *builder) str(s string) int {
	b.prep(4, len(s)+1)
	b.putU8(0)
	b.ensure(len(s))
	b.head -= len(s)
	copy(b.buf[b.head:], s)
	b.putU32(uint32(len(s)))
	return b.offset()
}

func (b *builder) startVector(elemSize, n, align int) {
	b.prep(4, elemSize*n)
	b.prep(align, elemSize*n)
}

func (b *builder) endVector(n int) int {
	b.putU32(uint32(n))
	return b.offset()
}

// offsets writes a vector of references.
func (b *builder) offsets(offs []int) int {
	b.startVector(4, len(offs), 4)
	for i := len(offs) - 1; i >= 0; i-- {
		b.uoffset(offs[i])
	}
	return b.endVector(len(offs))
}

// struct128s writes a vector of structs made of two int64s (Arrow's
// FieldNode and Buffer).
func (b *builder) struct128s(pairs [][2]int64) int {
	b.startVector(16, len(pairs), 8)
	for i := len(pairs) - 1; i >= 0; i-- {
		b.prep(8, 16)
		b.putU64(uint64(pairs[i][1]))
		b.putU64(uint64(pairs[i][0]))
	}
	return b.endVector(len(pairs))
}

func (b *builder) start(numFields int) {
	b.vtable = make([]int, numFields)
	b.objEnd = b.offset()
}

func (b *builder) slot(i int) { b.vtable[i] = b.offset() }

func (b *builder) addOffset(i, off int) {
	b.uoffset(off)
	b.slot(i)
}

func (b *builder) addU8(i int, v uint8) {
	b.prep(1, 0)
	b.putU8(v)
	b.slot(i)
}

func (b *builder) addI16(i int, v int16) {
	b.prep(2, 0)
	b.putU16(uint16(v))
	b.slot(i)
}

func (b *builder) addI32(i int, v int32) {
	b.prep(4, 0)
	b.putU32(uint32(v))
	b.slot(i)
}

func (b *builder) addI64(i int, v int64) {
	b.prep(8, 0)
	b.putU64(uint64(v))
	b.slot(i)
}

// end finishes the table: an soffset to its vtable, written just before it.
func (b *builder) end() int {
	b.prep(4, 0)
	b.putU32(0)
	obj := b.offset()
	n := len(b.vtable)
	for n > 0 && b.vtable[n-1] == 0 {
		n--
	}
	for i := n - 1; i >= 0; i-- {
		o := 0
		if b.vtable[i] != 0 {
			o = obj - b.vtable[i]
		}
		b.putU16(uint16(o))
	}
	b.putU16(uint16(obj - b.objEnd))
	b.putU16(uint16((n + 2) * 2))
	vt := b.offset()
	binary.LittleEndian.PutUint32(b.buf[len(b.buf)-obj:], uint32(int32(vt-obj)))
	b.vtable = nil
	return obj
}

// finish writes the root reference and returns the buffer.
func (b *builder) finish(root int) []byte {
	b.prep(b.minalign, 4)
	b.uoffset(root)
	return b.buf[b.head:]
}

// table reads a FlatBuffers table. Out-of-range reads panic; the decoders
// recover and report a corrupt message.
type table struct {
	b []byte
	p int
}

func u16(b []byte, p int) int { return int(binary.LittleEndian.Uint16(b[p:])) }
func u32(b []byte, p int) int { return int(binary.LittleEndian.Uint32(b[p:])) }

func rootTable(b []byte) table { return table{b, u32(b, 0)} }

// field returns the absolute position of field i, or 0 when absent.
func (t table) field(i int) int {
	vt := t.p - int(int32(binary.LittleEndian.Uint32(t.b[t.p:])))
	if 4+2*i+2 > u16(t.b, vt) {
		return 0
	}
	o := u16(t.b, vt+4+2*i)
	if o == 0 {
		return 0
	}
	return t.p + o
}

func (t table) u8(i int, def uint8) uint8 {
	if p := t.field(i); p != 0 {
		return t.b[p]
	}
	return def
}

func (t table) i16(i int, def int16) int16 {
	if p := t.field(i); p != 0 {
		return int16(binary.LittleEndian.Uint16(t.b[p:]))
	}
	return def
}

func (t table) i32(i int, def int32) int32 {
	if p := t.field(i); p != 0 {
		return int32(binary.LittleEndian.Uint32(t.b[p:]))
	}
	return def
}

func (t table) i64(i int, def int64) int64 {
	if p := t.field(i); p != 0 {
		return int64(binary.LittleEndian.Uint64(t.b[p:]))
	}
	return def
}

func (t table) deref(i int) int {
	p := t.field(i)
	if p == 0 {
		return 0
	}
	return p + u32(t.b, p)
}

func (t table) str(i int) string {
	p := t.deref(i)
	if p == 0 {
		return ""
	}
	n := u32(t.b, p)
	return string(t.b[p+4 : p+4+n])
}

func (t table) table(i int) (table, bool) {
	p := t.deref(i)
	return table{t.b, p}, p != 0
}

// vector returns the position of the first element and the length of a
// vector of elem-byte elements, panicking if it overruns the buffer.
func (t table) vector(i, elem int) (int, int) {
	p := t.deref(i)
	if p == 0 {
		return 0, 0
	}
	n := u32(t.b, p)
	_ = t.b[p+4 : p+4+n*elem]
	return p + 4, n
}

// tableAt reads element j of a vector of tables starting at start.
func (t table) tableAt(start, j int) table {
	q := start + 4*j
	return table{t.b, q + u32(t.b, q)}
}

// i64At reads an int64 at absolute position p.
func (t table) i64At(p int) int64 { return int64(binary.LittleEndian.Uint64(t.b[p:])) }
