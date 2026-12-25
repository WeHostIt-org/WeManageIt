package errortracking

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
)

// This file reads requests as they arrive. Of a request only its events are
// held, together at most maxEvent bytes; a session, an attachment or a
// replay sent along is read past, a piece at a time.
const (
	// maxPacked is the largest request as it is sent, and maxRead how much
	// of it, unpacked, is read past at most.
	maxPacked = 4 << 20
	maxRead   = 8 << 20
	// maxHeader is the longest line that describes an envelope or an item.
	maxHeader = 16 << 10
	// readFor is how long a sender may take: it holds a place meanwhile.
	readFor = 20 * time.Second
)

var (
	errEventSize = errors.New("An event is at most 1 MiB")
	errSize      = errors.New("A request is at most 4 MiB, and 8 MiB unpacked")
	errPacking   = errors.New("Send the body as it is, or packed with gzip, deflate or zstd")
	errBody      = errors.New("The body could not be read")
)

// capped refuses to read more than left bytes, where io.LimitReader would
// make a cut body look whole.
type capped struct {
	in   io.Reader
	left int
}

func (c *capped) Read(p []byte) (int, error) {
	if c.left <= 0 {
		var one [1]byte
		if n, err := c.in.Read(one[:]); n == 0 {
			return 0, err
		}
		return 0, errSize
	}
	n, err := c.in.Read(p[:min(len(p), c.left)])
	c.left -= n
	return n, err
}

// readBody reads the events of a request.
func readBody(w http.ResponseWriter, r *http.Request, envelope bool) (id string, events [][]byte, err error) {
	var in io.Reader = http.MaxBytesReader(w, r.Body, maxPacked)
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))) {
	case "", "identity":
	case "gzip":
		in, err = gzip.NewReader(in)
	case "deflate":
		in, err = zlib.NewReader(in)
	case "zstd":
		var z *zstd.Decoder
		if z, err = zstd.NewReader(in, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxWindow(4<<20), zstd.WithDecoderMaxMemory(maxRead)); err == nil {
			defer z.Close()
			in = z
		}
	default:
		return "", nil, errPacking
	}
	if err == nil {
		b := bufio.NewReaderSize(&capped{in, maxRead}, maxHeader)
		if envelope {
			id, events, err = readEnvelope(b)
		} else {
			var one []byte
			one, err = io.ReadAll(io.LimitReader(b, maxEvent+1))
			if events = [][]byte{one}; len(one) > maxEvent {
				err = errEventSize
			}
		}
	}
	var big *http.MaxBytesError
	var bad envelopeError
	switch {
	case err == nil:
		return id, events, nil
	case errors.As(err, &big):
		return "", nil, errSize
	case errors.Is(err, errSize), errors.Is(err, errEventSize), errors.As(err, &bad):
		return "", nil, err
	}
	return "", nil, errBody
}

// envelopeError says what is wrong with an envelope.
type envelopeError string

func (e envelopeError) Error() string { return string(e) }

// readEnvelope reads an envelope: a line of JSON, then for each item a line
// of JSON and its payload, of the length it gives or up to the end of the
// line. It answers the payloads of the events.
func readEnvelope(b *bufio.Reader) (id string, events [][]byte, err error) {
	// header reads a line; end is set with the last one.
	header := func() (l []byte, end bool, err error) {
		l, err = b.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return nil, false, errSize
		}
		if errors.Is(err, io.EOF) {
			return l, true, nil
		}
		return l, false, err
	}
	var head struct {
		ID string `json:"event_id"`
	}
	l, end, err := header()
	if err != nil {
		return "", nil, err
	}
	if json.Unmarshal(l, &head) != nil {
		return "", nil, envelopeError("The envelope's header is not valid JSON")
	}
	held := 0
	for items := 0; !end; {
		if l, end, err = header(); err != nil {
			return "", nil, err
		}
		if len(strings.TrimSpace(string(l))) == 0 {
			continue
		}
		if items++; items > 100 {
			return "", nil, envelopeError("The envelope has too many items")
		}
		var h struct {
			Type   string `json:"type"`
			Length *int   `json:"length"`
		}
		if json.Unmarshal(l, &h) != nil || h.Type == "" {
			return "", nil, envelopeError("An item's header is not valid JSON")
		}
		var keep []byte
		event := h.Type == "event"
		if h.Length != nil {
			switch {
			case *h.Length < 0:
				return "", nil, envelopeError("An item is shorter than its length")
			case event && held+*h.Length > maxEvent:
				return "", nil, errEventSize
			case event:
				keep, err = io.ReadAll(io.LimitReader(b, int64(*h.Length)))
				if err == nil && len(keep) < *h.Length {
					err = io.EOF
				}
			default:
				_, err = io.CopyN(io.Discard, b, int64(*h.Length))
			}
			if errors.Is(err, io.EOF) {
				return "", nil, envelopeError("An item is shorter than its length")
			}
			if err != nil {
				return "", nil, err
			}
			if next, _ := b.Peek(1); len(next) == 1 && next[0] == '\n' {
				_, _ = b.Discard(1)
			}
		} else {
			for more := true; more; {
				l, err = b.ReadSlice('\n')
				more = errors.Is(err, bufio.ErrBufferFull)
				if end = errors.Is(err, io.EOF); err != nil && !more && !end {
					return "", nil, err
				}
				if event {
					if keep = append(keep, l...); held+len(keep) > maxEvent+1 {
						return "", nil, errEventSize
					}
				}
			}
		}
		if event {
			keep = bytes.TrimSuffix(keep, []byte{'\n'})
			held += len(keep)
			events = append(events, keep)
		}
	}
	return head.ID, events, nil
}

// maxValues is how many values an event may have. Read as JSON, a value of
// two bytes takes a hundred, so many small ones would take far more memory
// than the event's size says.
const maxValues = 100_000

func tooManyValues(raw []byte) bool {
	n, quoted := 0, false
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && (c == ',' || c == '[' || c == '{'):
			n++
		}
	}
	return n > maxValues
}
