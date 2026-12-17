package remote

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"

	"wemanageit/internal/platform"
	"wemanageit/internal/secretscan"
)

// A recording is stored as numbered chunks (remote_recording_chunks). A
// chunk's plain form is a run of events, each
//
//	uvarint  milliseconds since the recording started
//	byte     kind: 'o' output, 'i' input, 'r' resize ("COLSxROWS")
//	uvarint  length, then that many bytes
//
// compressed with gzip and sealed with AES-256-GCM under a key derived
// from Core's master key. The recording's ID and the chunk's number are
// the associated data, so a chunk moved to another place no longer opens.
// Each chunk also carries a MAC (HMAC-SHA256 under a second derived key)
// over the recording, its number, the MAC before it and the sealed bytes:
// the chain. The last MAC is kept on the recording and written to the
// audit trail when the recording ends, so a changed, removed, reordered or
// added chunk is detected (verify).

// event is one recorded event.
type event struct {
	ms   int64
	kind byte
	data []byte
}

// Event kinds.
const (
	kindOutput = 'o'
	kindInput  = 'i'
	kindResize = 'r'
)

// maxChunkPlain caps a chunk's plain size: the flusher writes chunks of
// about flushBytes, and reading refuses anything that unpacks larger, so a
// crafted chunk cannot exhaust memory.
const maxChunkPlain = 4 << 20

func encodeEvents(evs []event) []byte {
	var b bytes.Buffer
	var n [binary.MaxVarintLen64]byte
	for _, e := range evs {
		b.Write(n[:binary.PutUvarint(n[:], uint64(e.ms))])
		b.WriteByte(e.kind)
		b.Write(n[:binary.PutUvarint(n[:], uint64(len(e.data)))])
		b.Write(e.data)
	}
	return b.Bytes()
}

var errChunk = errors.New("the recording's chunk is damaged")

func decodeEvents(b []byte) ([]event, error) {
	var out []event
	r := bytes.NewReader(b)
	for r.Len() > 0 {
		ms, err := binary.ReadUvarint(r)
		if err != nil {
			return nil, errChunk
		}
		kind, err := r.ReadByte()
		if err != nil || kind != kindOutput && kind != kindInput && kind != kindResize {
			return nil, errChunk
		}
		n, err := binary.ReadUvarint(r)
		if err != nil || n > uint64(r.Len()) {
			return nil, errChunk
		}
		data := make([]byte, n)
		if _, err = io.ReadFull(r, data); err != nil {
			return nil, errChunk
		}
		out = append(out, event{ms: int64(ms), kind: kind, data: data})
	}
	return out, nil
}

// sealer seals chunks and links them into the chain.
type sealer struct {
	aead  cipher.AEAD
	chain []byte
}

func newSealer(v *platform.Vault) (*sealer, error) {
	if v == nil {
		return nil, errors.New("no master key")
	}
	block, err := aes.NewCipher(v.Derive("remote.recordings.seal"))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead: aead, chain: v.Derive("remote.recordings.chain")}, nil
}

func chunkAD(recording string, seq int) []byte {
	return []byte("wemanageit:remote.recording\x00" + recording + "\x00" + strconv.Itoa(seq))
}

// seal compresses and seals a chunk's plain bytes.
func (s *sealer) seal(recording string, seq int, plain []byte) ([]byte, error) {
	var z bytes.Buffer
	w, _ := gzip.NewWriterLevel(&z, gzip.BestSpeed)
	if _, err := w.Write(plain); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, z.Bytes(), chunkAD(recording, seq)), nil
}

// open opens and unpacks a sealed chunk.
func (s *sealer) open(recording string, seq int, sealed []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n {
		return nil, errChunk
	}
	z, err := s.aead.Open(nil, sealed[:n], sealed[n:], chunkAD(recording, seq))
	if err != nil {
		return nil, errChunk
	}
	r, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		return nil, errChunk
	}
	plain, err := io.ReadAll(io.LimitReader(r, maxChunkPlain+1))
	if err != nil || len(plain) > maxChunkPlain {
		return nil, errChunk
	}
	return plain, nil
}

// link is a chunk's MAC: it covers the recording, the chunk's number, the
// MAC before it and the sealed bytes.
func (s *sealer) link(recording string, seq int, prev, sealed []byte) []byte {
	h := hmac.New(sha256.New, s.chain)
	h.Write(chunkAD(recording, seq))
	h.Write([]byte{0})
	h.Write(prev)
	sum := sha256.Sum256(sealed)
	h.Write(sum[:])
	return h.Sum(nil)
}

// masker hides secrets in recorded text before it is stored: the values
// of the Credential a connection logged in with, and anything the secret
// scanner finds (the masker logs and search use). Masked bytes become *
// so the text keeps its length and the events their timing.
type masker struct {
	values [][]byte
	// hold is how many bytes of each stream the flusher keeps back, so a
	// secret split between two flushes is still seen whole.
	hold int
}

// minHold covers the secret scanner's patterns.
const minHold = 512

// maxHold caps how much one stream keeps back.
const maxHold = 16 << 10

func (k *masker) add(values ...string) {
	for _, v := range values {
		for _, part := range append([]string{v}, splitLines(v)...) {
			if len(part) < 6 {
				continue
			}
			k.values = append(k.values, []byte(part))
			if len(part) > k.hold && len(part) <= maxHold {
				k.hold = len(part)
			}
		}
	}
}

func splitLines(s string) []string {
	var out []string
	for _, l := range bytes.Split([]byte(s), []byte("\n")) {
		l = bytes.TrimSpace(l)
		if len(l) >= 16 {
			out = append(out, string(l))
		}
	}
	if len(out) == 1 {
		return nil
	}
	return out
}

func (k *masker) keep() int { return max(k.hold, minHold) }

// mask hides secrets in b in place.
func (k *masker) mask(b []byte) {
	for _, v := range k.values {
		for from := 0; ; {
			i := bytes.Index(b[from:], v)
			if i < 0 {
				break
			}
			star(b[from+i : from+i+len(v)])
			from += i + len(v)
		}
	}
	text := string(b)
	off := 0
	// MaskWith reports each finding in order; its position in b is found
	// from the last one, as the replacement keeps lengths.
	secretscan.MaskWith(text, func(_ secretscan.Match, value string) string {
		if i := bytes.Index(b[off:], []byte(value)); i >= 0 {
			star(b[off+i : off+i+len(value)])
			off += i + len(value)
		}
		return value
	})
}

func star(b []byte) {
	for i := range b {
		b[i] = '*'
	}
}

// castWriter writes events as an asciicast v2 stream: a JSON header, then
// one JSON array per event. Bytes are turned into text per stream, with a
// UTF-8 sequence cut between two events carried to the next.
type castWriter struct {
	w     io.Writer
	carry map[byte][]byte
	input bool
}

func newCastWriter(w io.Writer, header map[string]any, input bool) (*castWriter, error) {
	b, err := json.Marshal(header)
	if err != nil {
		return nil, err
	}
	if _, err = w.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	return &castWriter{w: w, carry: map[byte][]byte{}, input: input}, nil
}

func (c *castWriter) write(e event) error {
	data := e.data
	if e.kind != kindResize {
		if e.kind == kindInput && !c.input {
			return nil
		}
		data = append(c.carry[e.kind], data...)
		cut := len(data)
		// Keep back an unfinished UTF-8 sequence at the end.
		for i := len(data) - 1; i >= 0 && i >= len(data)-3; i-- {
			if utf8.RuneStart(data[i]) {
				if !utf8.FullRune(data[i:]) {
					cut = i
				}
				break
			}
		}
		c.carry[e.kind] = append([]byte(nil), data[cut:]...)
		data = data[:cut]
		if len(data) == 0 {
			return nil
		}
	}
	text, err := json.Marshal(string(data))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(c.w, "[%s, %q, %s]\n", strconv.FormatFloat(float64(e.ms)/1000, 'f', 3, 64), string(e.kind), text)
	return err
}
