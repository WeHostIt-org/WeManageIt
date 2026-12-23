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
	"strings"
	"time"
	"unicode/utf8"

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
	// watchOnly marks what arrived after the recording stopped: watchers
	// still see it, the store does not.
	watchOnly bool
}

// Event kinds.
const (
	kindOutput = 'o'
	kindInput  = 'i'
	kindResize = 'r'
	// kindMarker names who typed next in a shared session (asciicast's
	// marker event); it travels like a resize.
	kindMarker = 'm'
)

// maxChunkPlain caps a chunk's plain size when it is read: anything that
// unpacks larger is refused, so a crafted chunk cannot exhaust memory.
const maxChunkPlain = 4 << 20

// chunkPlain bounds every chunk written, well under maxChunkPlain: the
// flusher splits what it stores into chunks of at most this much.
const chunkPlain = 1 << 20

// eventOverhead bounds an event's encoding beside its data.
const eventOverhead = 2*binary.MaxVarintLen64 + 1

// chunked splits events into runs whose encoding stays within limit,
// cutting an event's data where one alone would not fit.
func chunked(evs []event, limit int) [][]event {
	var out [][]event
	var cur []event
	size := 0
	for _, e := range evs {
		for {
			room := limit - size - eventOverhead
			if len(e.data) <= room {
				cur = append(cur, e)
				size += eventOverhead + len(e.data)
				break
			}
			if room > 0 && e.kind != kindResize && e.kind != kindMarker {
				cur = append(cur, event{ms: e.ms, kind: e.kind, data: e.data[:room], watchOnly: e.watchOnly})
				e.data = e.data[room:]
			}
			out = append(out, cur)
			cur, size = nil, 0
		}
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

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
		if err != nil || kind != kindOutput && kind != kindInput && kind != kindResize && kind != kindMarker {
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

// The purposes of the two derived keys (platform.Vault.Derive).
const (
	sealPurpose  = "remote.recordings.seal"
	chainPurpose = "remote.recordings.chain"
)

func newSealer(seal, chain []byte) (*sealer, error) {
	block, err := aes.NewCipher(seal)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead: aead, chain: chain}, nil
}

// chunkAD is a chunk's associated data: the recording, the chunk's number
// and the session it belongs to (binding), so a chunk opens only in its
// place and only while the session's record is the one it was made for.
func chunkAD(recording string, seq int, bind string) []byte {
	return []byte("wemanageit:remote.recording\x00" + recording + "\x00" + strconv.Itoa(seq) + "\x00" + bind)
}

// binding ties a recording to its session: the session, the person, the
// connection or Server, the target and the start time. Changing any of
// them in the database makes every chunk fail to open.
func binding(session, user, connection, target string, started time.Time) string {
	return strings.Join([]string{session, user, connection, target, strconv.FormatInt(started.UTC().UnixMicro(), 10)}, "\x00")
}

// seal compresses and seals a chunk's plain bytes.
func (s *sealer) seal(recording string, seq int, bind string, plain []byte) ([]byte, error) {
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
	return s.aead.Seal(nonce, nonce, z.Bytes(), chunkAD(recording, seq, bind)), nil
}

// open opens and unpacks a sealed chunk.
func (s *sealer) open(recording string, seq int, bind string, sealed []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n {
		return nil, errChunk
	}
	z, err := s.aead.Open(nil, sealed[:n], sealed[n:], chunkAD(recording, seq, bind))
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
func (s *sealer) link(recording string, seq int, bind string, prev, sealed []byte) []byte {
	h := hmac.New(sha256.New, s.chain)
	h.Write(chunkAD(recording, seq, bind))
	h.Write([]byte{0})
	h.Write(prev)
	sum := sha256.Sum256(sealed)
	h.Write(sum[:])
	return h.Sum(nil)
}

// masker hides secrets in recorded text before it is stored or watched:
// the values of the Credential a connection logged in with, and anything
// the secret scanner finds (secretscan.FindAll, over the whole text with
// no limit on matches). Masked bytes become * so the text keeps its length
// and the events their timing.
type masker struct {
	values [][]byte
	// hold is how many bytes of each stream the flusher keeps back at
	// least, so a secret split between two flushes is still seen whole.
	hold int
}

// minHold covers the secret scanner's patterns.
const minHold = 512

// maxHold caps how much one stream keeps back, an open secret included:
// past it the bytes are let through as they are masked by then.
const maxHold = 32 << 10

// maxHoldAge caps how long the same bytes are kept back when nothing
// follows them.
const maxHoldAge = 10 * time.Second

func (k *masker) add(values ...string) {
	for _, v := range values {
		for _, part := range append([]string{v}, splitLines(v)...) {
			if !maskable(part) {
				continue
			}
			k.values = append(k.values, []byte(part))
			if len(part) > k.hold && len(part) <= maxHold {
				k.hold = len(part)
			}
		}
	}
}

// maskable says whether a Credential value can be masked without hiding
// ordinary text: 6 bytes or more, or 4 or 5 that mix letters with digits
// or symbols (a short word would otherwise be starred wherever it shows).
func maskable(v string) bool {
	if len(v) >= 6 {
		return true
	}
	if len(v) < 4 {
		return false
	}
	letter, other := false, false
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			letter = true
		} else if c > ' ' {
			other = true
		}
	}
	return letter && other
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

// mask hides secrets in b in place and returns the scanner's matches.
func (k *masker) mask(b []byte) []secretscan.Match {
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
	ms := secretscan.FindAll(string(b))
	for _, m := range ms {
		star(b[m.Start:m.End])
	}
	return ms
}

// holdFrom is where a stream's text stops being safe to let through: the
// last keep bytes, a secret the scanner matched up to the end of the text
// (it may go on), and the word still being written at the end (a token
// or key arriving in pieces), whichever starts first, but never more than
// maxHold bytes back.
func (k *masker) holdFrom(text []byte, ms []secretscan.Match) int {
	from := max(0, len(text)-k.keep())
	for _, m := range ms {
		if m.End == len(text) && m.Start < from {
			from = m.Start
		}
	}
	w := len(text)
	for w > 0 && !isSpace(text[w-1]) {
		w--
	}
	if w < from {
		from = w
	}
	return max(from, len(text)-maxHold, 0)
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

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
	// base is subtracted from every time (a part of a recording starts
	// at 0); last keeps times from going back, as input and output are
	// stored apart.
	base, last int64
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
	if e.kind != kindResize && e.kind != kindMarker {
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
	ms := max(e.ms-c.base, c.last, 0)
	c.last = ms
	_, err = fmt.Fprintf(c.w, "[%s, %q, %s]\n", strconv.FormatFloat(float64(ms)/1000, 'f', 3, 64), string(e.kind), text)
	return err
}
