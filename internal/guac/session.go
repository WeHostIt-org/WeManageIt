package guac

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Rights are what a session may do beyond seeing and using the desktop,
// from the access policies (docs/REMOTE-ACCESS.md, "Graphical sessions").
// Everything is off unless allowed.
type Rights struct {
	// Clipboard text both ways, at most ClipboardBytes per copy.
	Clipboard      bool
	ClipboardBytes int64
	// FileTransfer: uploads and downloads, at most TransferBytes per file.
	FileTransfer  bool
	TransferBytes int64
	// Drive maps a drive the desktop sees (RDP), for file transfer.
	Drive bool
	// Audio plays the desktop's sound in the browser. Microphones are never
	// passed on.
	Audio bool
	// Resize lets the browser change the desktop's size.
	Resize bool
}

// Transfer is one clipboard copy or file the session passed or refused,
// for the audit trail. Name is cleaned; nothing of the content is kept.
type Transfer struct {
	Kind      string // "clipboard" or "file"
	Direction string // "upload" (browser to desktop) or "download"
	Name      string
	Bytes     int64
	Outcome   string // "success" or "failure"
	Reason    string
}

// Config opens a session: the protocol, the connection's values for guacd
// (with the Credential's, which never leave Core and guacd) and the rights.
type Config struct {
	Protocol string // "rdp" or "vnc"
	Params   map[string]string
	Rights   Rights
	Width    int
	Height   int
	Timezone string
	// Audit records each transfer; called outside any lock.
	Audit func(Transfer)
	// AttachWithin ends a session nobody opened in the browser.
	AttachWithin time.Duration
}

// Session is a graphical session through guacd, as a byte stream of
// Guacamole instructions: Read gives what the browser may see, Write takes
// what the browser sends. Both directions are filtered (Filter).
type Session struct {
	conn net.Conn
	rd   *Reader
	f    *filter

	wmu      sync.Mutex // guards writes to guacd
	attached chan struct{}
	once     sync.Once
	pending  bytes.Buffer // to the browser, from the filter's replies
	pmu      sync.Mutex
	inbuf    []byte // a partial instruction from the browser
	closed   chan struct{}
	cmu      sync.Mutex
	err      string
	within   time.Duration
}

// Open does the Guacamole handshake on conn, already connected to guacd:
// it selects the protocol, answers guacd's arguments from cfg.Params and
// waits for ready. A value guacd asks for that Params does not hold is
// sent empty.
func Open(ctx context.Context, conn net.Conn, cfg Config) (*Session, error) {
	if cfg.Protocol != "rdp" && cfg.Protocol != "vnc" {
		return nil, errors.New("guac: only RDP and VNC")
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	rd := NewReader(conn)
	send := func(i Instruction) error {
		_, err := conn.Write(i.Bytes())
		return err
	}
	if err := send(New("select", cfg.Protocol)); err != nil {
		return nil, fmt.Errorf("guac: could not reach the gateway: %w", err)
	}
	args, _, err := rd.Read()
	if err != nil {
		return nil, fmt.Errorf("guac: the gateway did not answer: %w", err)
	}
	if args.Opcode != "args" {
		return nil, fmt.Errorf("guac: the gateway answered %q instead of its arguments", clean(args.Opcode, 32))
	}
	w, h := cfg.Width, cfg.Height
	if w < 320 || w > 8192 || h < 200 || h > 8192 {
		w, h = 1280, 800
	}
	tz := cfg.Timezone
	if tz == "" {
		tz = "UTC"
	}
	audio := []string{}
	if cfg.Rights.Audio {
		audio = []string{"audio/L16", "audio/L8"}
	}
	for _, i := range []Instruction{
		New("size", strconv.Itoa(w), strconv.Itoa(h), "96"),
		New("audio", audio...),
		New("video"),
		New("image", "image/png", "image/jpeg", "image/webp"),
		New("timezone", tz),
	} {
		if err := send(i); err != nil {
			return nil, err
		}
	}
	values := make([]string, len(args.Args))
	for n, name := range args.Args {
		if n == 0 && strings.HasPrefix(name, "VERSION_") {
			values[n] = name
			continue
		}
		values[n] = cfg.Params[name]
	}
	if err := send(New("connect", values...)); err != nil {
		return nil, err
	}
	ready, _, err := rd.Read()
	if err != nil {
		return nil, fmt.Errorf("guac: the gateway did not open the desktop: %w", err)
	}
	if ready.Opcode == "error" {
		return nil, fmt.Errorf("guac: the gateway refused the desktop: %s", statusText(ready.Args))
	}
	if ready.Opcode != "ready" {
		return nil, fmt.Errorf("guac: the gateway answered %q instead of ready", clean(ready.Opcode, 32))
	}
	_ = conn.SetDeadline(time.Time{})
	within := cfg.AttachWithin
	if within <= 0 {
		within = time.Minute
	}
	s := &Session{conn: conn, rd: rd, f: newFilter(cfg.Rights, cfg.Audit), attached: make(chan struct{}), closed: make(chan struct{}), within: within}
	return s, nil
}

// Read returns the next instructions the browser may see, whole. It waits
// until the browser has sent its first instruction, so nothing of the
// desktop is drawn for nobody.
func (s *Session) Read(p []byte) (int, error) {
	select {
	case <-s.attached:
	case <-s.closed:
		return 0, io.EOF
	case <-time.After(s.within):
		s.fail("Nobody opened the desktop in time")
		return 0, io.EOF
	}
	for {
		s.pmu.Lock()
		if s.pending.Len() > 0 {
			n, _ := s.pending.Read(p)
			s.pmu.Unlock()
			return n, nil
		}
		s.pmu.Unlock()
		ins, raw, err := s.rd.Read()
		if err != nil {
			if errors.Is(err, ErrTooLarge) {
				s.fail("The desktop sent an instruction over the size limit")
			}
			return 0, io.EOF
		}
		out, reply := s.f.fromDesktop(ins, raw)
		if reply != nil {
			s.toDesktop(reply)
		}
		if len(out) == 0 {
			continue
		}
		s.pmu.Lock()
		s.pending.Write(out)
		// More whole instructions already here go in the same chunk, so
		// the browser and the recording get them together.
		for s.rd.r.Buffered() > 0 && s.pending.Len() < len(p)-MaxInstruction {
			ins, raw, err := s.rd.Read()
			if err != nil {
				break
			}
			out, reply := s.f.fromDesktop(ins, raw)
			if reply != nil {
				s.pmu.Unlock()
				s.toDesktop(reply)
				s.pmu.Lock()
			}
			s.pending.Write(out)
		}
		n, _ := s.pending.Read(p)
		s.pmu.Unlock()
		return n, nil
	}
}

// Write takes instructions from the browser. They may arrive split across
// writes; a partial one waits for the rest, within MaxInstruction.
func (s *Session) Write(p []byte) (int, error) {
	s.once.Do(func() { close(s.attached) })
	s.inbuf = append(s.inbuf, p...)
	if len(s.inbuf) > 2*MaxInstruction {
		s.fail("The browser sent an instruction over the size limit")
		return 0, ErrTooLarge
	}
	end := bytes.LastIndexByte(s.inbuf, ';')
	if end < 0 {
		return len(p), nil
	}
	list, raws, err := Split(s.inbuf[:end+1])
	if err != nil {
		// A ';' inside a value: wait for more unless it is plainly bad.
		if errors.Is(err, ErrTooLarge) || len(list) == 0 && !errors.Is(err, io.ErrUnexpectedEOF) {
			s.fail("The browser sent an instruction Core could not read")
			return 0, err
		}
	}
	used := 0
	for n, ins := range list {
		used += len(raws[n])
		out, reply := s.f.fromBrowser(ins, raws[n])
		if reply != nil {
			s.pmu.Lock()
			s.pending.Write(reply)
			s.pmu.Unlock()
		}
		if len(out) > 0 {
			if err := s.toDesktop(out); err != nil {
				return 0, err
			}
		}
	}
	s.inbuf = append([]byte(nil), s.inbuf[used:]...)
	return len(p), nil
}

func (s *Session) toDesktop(p []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	_, err := s.conn.Write(p)
	return err
}

// Resize does nothing: the browser asks for a size with a size
// instruction, which the rights allow or drop.
func (s *Session) Resize(int, int) error { return nil }

// Close ends the session: guacd is told to disconnect.
func (s *Session) Close() error {
	s.cmu.Lock()
	select {
	case <-s.closed:
		s.cmu.Unlock()
		return nil
	default:
		close(s.closed)
	}
	s.cmu.Unlock()
	_ = s.toDesktop(New("disconnect").Bytes())
	return s.conn.Close()
}

// ExitCode is 0: a desktop has no exit status.
func (s *Session) ExitCode() int { return 0 }

// Reason is why the session ended early, or "".
func (s *Session) Reason() string {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	return s.err
}

func (s *Session) fail(reason string) {
	s.cmu.Lock()
	if s.err == "" {
		s.err = reason
	}
	s.cmu.Unlock()
	_ = s.conn.Close()
}

// ForRecording keeps of a chunk of output what a recording may hold: the
// drawing, never clipboard text, files or sound.
func (s *Session) ForRecording(p []byte) []byte { return s.f.recordable(p) }

// statusText is a fixed text for a Guacamole status code: the gateway's
// own message is not passed on, as it may name what the browser must not
// see.
func statusText(args []string) string {
	code := 0
	if len(args) > 1 {
		code, _ = strconv.Atoi(args[1])
	}
	// Guacamole status codes: 0x02xx are the server's and the desktop's,
	// 0x03xx the client's.
	switch {
	case code == 0x0207 || code == 0x0208 || code == 0x0203:
		return "the desktop could not be reached"
	case code == 0x0301 || code == 0x0303:
		return "the desktop refused the sign-in"
	case code == 0x020B:
		return "the desktop ended the session"
	case code == 0x0202 || code == 0x020A:
		return "the desktop did not answer in time"
	case code == 0x0209:
		return "another session took over the desktop"
	case code >= 0x0300 && code < 0x0400:
		return "the request was refused"
	}
	return "the gateway reported an error"
}

// clean keeps printable characters of an untrusted text, at most max runes.
func clean(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= max {
			break
		}
		if unicode.IsPrint(r) && r != '/' && r != '\\' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
		n++
	}
	return strings.TrimSpace(b.String())
}

// decoded is how many bytes a base64 blob holds.
func decoded(b64 string) int64 {
	n := base64.StdEncoding.DecodedLen(len(b64))
	return int64(n - strings.Count(b64[max(0, len(b64)-2):], "="))
}
