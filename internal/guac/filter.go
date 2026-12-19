package guac

import (
	"strconv"
	"sync"
)

// Guacamole status codes the filter answers with.
const (
	statusForbidden    = "771" // CLIENT_FORBIDDEN
	statusTooLarge     = "781" // CLIENT_OVERRUN: over a size limit
	statusBadRequest   = "768" // CLIENT_BAD_REQUEST
	clipboardMIMEPlain = "text/plain"
)

// maxStreamIndex is the highest stream index either side may use: guacd
// and the browser client keep far fewer open at once.
const maxStreamIndex = 63

// streamIndex accepts only canonical decimal indexes 0 to 63: "01" and
// "1" would be one stream to guacd (which reads them as numbers) and two
// to a filter keyed by text.
func streamIndex(s string) (string, bool) {
	if s == "" || len(s) > 2 || len(s) > 1 && s[0] == '0' {
		return "", false
	}
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > maxStreamIndex {
		return "", false
	}
	return s, true
}

// stream is one open stream: an image being drawn, a clipboard copy, a
// file or sound on its way through.
type stream struct {
	kind      string // "img", "clipboard", "file", "audio" or "blocked"
	direction string
	name      string
	bytes     int64
	limit     int64
}

// transfer reports whether a stream carries clipboard text or a file,
// which the audit trail records.
func (s *stream) transfer() bool { return s.kind == "clipboard" || s.kind == "file" }

// filter decides, instruction by instruction, what passes between the
// browser and guacd, and in the same pass what a recording may keep. It
// lets drawing, keyboard, mouse and touch through, and clipboard, files
// and sound only as the rights allow, within their limits. Anything else
// is dropped: the browser never asks guacd for arguments, pipes or other
// connections, and guacd never asks the browser for credentials.
//
// Every transfer is audited when it opens, and again when it ends, is
// refused or is cut short; the entries go through a queue that Close
// flushes, so none is lost when the session ends.
type filter struct {
	rights Rights
	audit  func(Transfer)
	// readOnly drops everything a watcher's browser sends but the
	// housekeeping guacd needs: frame acknowledgements, answers to its
	// image streams, keep-alives and leaving.
	readOnly bool

	mu   sync.Mutex
	up   map[string]*stream // streams the browser opened, by index
	down map[string]*stream // streams guacd opened, by index

	qmu     sync.Mutex
	queue   []Transfer
	wake    chan struct{}
	stopped chan struct{}
	closed  bool
}

func newFilter(r Rights, audit func(Transfer)) *filter {
	f := &filter{rights: r, audit: audit, up: map[string]*stream{}, down: map[string]*stream{}, wake: make(chan struct{}, 1), stopped: make(chan struct{})}
	if audit != nil {
		go f.drain()
	} else {
		close(f.stopped)
	}
	return f
}

// fromBrowserPass are the opcodes the browser may send as they are.
var fromBrowserPass = map[string]bool{
	"key": true, "mouse": true, "touch": true, "sync": true, "nop": true, "disconnect": true,
}

// readOnlyPass are the opcodes a watcher's browser may send; ack still
// passes only for streams guacd opened.
var readOnlyPass = map[string]bool{"sync": true, "nop": true, "disconnect": true, "ack": true}

// fromDesktopPass are the drawing and housekeeping opcodes guacd may send
// as they are; a recording keeps them.
var fromDesktopPass = map[string]bool{
	"arc": true, "cfill": true, "clip": true, "close": true, "copy": true, "cstroke": true, "cursor": true, "curve": true,
	"dispose": true, "distort": true, "identity": true, "lfill": true, "line": true, "lstroke": true, "move": true,
	"pop": true, "push": true, "rect": true, "reset": true, "set": true, "shade": true, "size": true, "start": true,
	"transfer": true, "transform": true, "nop": true, "sync": true, "mouse": true, "disconnect": true,
	"name": true, "msg": true,
}

// openers are the instructions that open a stream from the browser, with
// the position of their stream index.
var browserOpeners = map[string]int{"clipboard": 0, "file": 0, "put": 1, "audio": 0, "pipe": 0, "argv": 0}

// fromBrowser filters one instruction from the browser. out goes to guacd;
// reply goes back to the browser.
func (f *filter) fromBrowser(ins Instruction, raw []byte) (out, reply []byte) {
	if f.readOnly && !readOnlyPass[ins.Opcode] {
		return nil, nil
	}
	if fromBrowserPass[ins.Opcode] {
		return raw, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	arg := func(n int) string {
		if n < len(ins.Args) {
			return ins.Args[n]
		}
		return ""
	}
	if pos, opens := browserOpeners[ins.Opcode]; opens {
		idx, ok := streamIndex(arg(pos))
		if !ok {
			return nil, nil
		}
		if s := f.up[idx]; s != nil && s.kind != "blocked" {
			// A second opener for a stream still open is refused; the open
			// one goes on.
			return nil, New("ack", idx, "The stream is already open", statusBadRequest).Bytes()
		}
		delete(f.up, idx)
		switch ins.Opcode {
		case "clipboard":
			if !f.rights.Clipboard || arg(1) != clipboardMIMEPlain {
				f.record(Transfer{Kind: "clipboard", Direction: "upload", Outcome: "failure", Reason: "Clipboard is not allowed here"})
				return nil, New("ack", idx, "Clipboard is not allowed", statusForbidden).Bytes()
			}
			f.open(f.up, idx, &stream{kind: "clipboard", direction: "upload", limit: f.rights.ClipboardBytes})
			return raw, nil
		case "file":
			name := clean(arg(2), 120)
			if !f.rights.FileTransfer {
				f.record(Transfer{Kind: "file", Direction: "upload", Name: name, Outcome: "failure", Reason: "File transfer is not allowed here"})
				return nil, New("ack", idx, "File transfer is not allowed", statusForbidden).Bytes()
			}
			f.open(f.up, idx, &stream{kind: "file", direction: "upload", name: name, limit: f.rights.TransferBytes})
			return raw, nil
		case "put":
			// An upload into a filesystem object (a mapped drive).
			name := clean(arg(3), 120)
			if !f.rights.FileTransfer || !f.rights.Drive {
				f.record(Transfer{Kind: "file", Direction: "upload", Name: name, Outcome: "failure", Reason: "File transfer is not allowed here"})
				return nil, New("ack", idx, "File transfer is not allowed", statusForbidden).Bytes()
			}
			f.open(f.up, idx, &stream{kind: "file", direction: "upload", name: name, limit: f.rights.TransferBytes})
			return raw, nil
		}
		// audio (a microphone), argv and pipe never reach guacd.
		return nil, New("ack", idx, "Not allowed", statusForbidden).Bytes()
	}
	switch ins.Opcode {
	case "size":
		if f.rights.Resize {
			return raw, nil
		}
		return nil, nil
	case "ack":
		// The browser's answer to a stream guacd opened.
		if idx, ok := streamIndex(arg(0)); ok {
			if s := f.down[idx]; s != nil && s.kind != "blocked" {
				return raw, nil
			}
		}
		return nil, nil
	case "get":
		// Listing or downloading from a mapped drive.
		if f.rights.FileTransfer && f.rights.Drive {
			return raw, nil
		}
		return nil, nil
	case "blob":
		idx, ok := streamIndex(arg(0))
		if !ok {
			return nil, nil
		}
		s := f.up[idx]
		if s == nil || s.kind == "blocked" {
			return nil, nil
		}
		s.bytes += decoded(arg(1))
		if s.limit > 0 && s.bytes > s.limit {
			// Aborted, not finished: guacd is not told the upload ended, so
			// it never completes it. What already arrived may remain in the
			// session's drive folder until the session ends.
			kind := kindOf(s)
			s.kind = "blocked"
			f.record(Transfer{Kind: kind, Direction: "upload", Name: s.name, Bytes: s.bytes, Outcome: "failure", Reason: "Over the size limit; the upload was stopped"})
			return nil, New("ack", idx, "Over the size limit", statusTooLarge).Bytes()
		}
		return raw, nil
	case "end":
		idx, ok := streamIndex(arg(0))
		if !ok {
			return nil, nil
		}
		s := f.up[idx]
		delete(f.up, idx)
		if s == nil || s.kind == "blocked" {
			return nil, nil
		}
		f.record(Transfer{Kind: kindOf(s), Direction: "upload", Name: s.name, Bytes: s.bytes, Outcome: "success"})
		return raw, nil
	}
	// nest, select, connect and anything unknown never reach guacd.
	return nil, nil
}

// fromDesktop filters one instruction from guacd. out goes to the browser,
// rec is what a recording may keep of it (the drawing only), and reply
// goes back to guacd.
func (f *filter) fromDesktop(ins Instruction, raw []byte) (out, rec, reply []byte) {
	if fromDesktopPass[ins.Opcode] {
		return raw, raw, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	arg := func(n int) string {
		if n < len(ins.Args) {
			return ins.Args[n]
		}
		return ""
	}
	// The stream an instruction opens or uses, by its position.
	pos := 0
	if ins.Opcode == "body" {
		pos = 1
	}
	switch ins.Opcode {
	case "error":
		// A fixed text: guacd's own message stays in Core.
		code := arg(1)
		if _, err := strconv.Atoi(code); err != nil {
			code = "512"
		}
		return New("error", statusText(ins.Args), code).Bytes(), nil, nil
	case "ack":
		// guacd's answer to a stream the browser opened.
		if idx, ok := streamIndex(arg(0)); ok {
			if s := f.up[idx]; s != nil && s.kind != "blocked" {
				return raw, nil, nil
			}
		}
		return nil, nil, nil
	case "img", "clipboard", "file", "audio", "body", "pipe", "argv", "video":
		idx, ok := streamIndex(arg(pos))
		if !ok {
			return nil, nil, nil
		}
		// guacd reuses an index once its stream ended; one still open is
		// replaced, and a transfer cut short that way is audited.
		f.replace(idx)
		switch ins.Opcode {
		case "img":
			f.down[idx] = &stream{kind: "img"}
			return raw, raw, nil
		case "clipboard":
			if !f.rights.Clipboard || arg(1) != clipboardMIMEPlain {
				f.down[idx] = &stream{kind: "blocked"}
				f.record(Transfer{Kind: "clipboard", Direction: "download", Outcome: "failure", Reason: "Clipboard is not allowed here"})
				return nil, nil, New("ack", idx, "Clipboard is not allowed", statusForbidden).Bytes()
			}
			f.open(f.down, idx, &stream{kind: "clipboard", direction: "download", limit: f.rights.ClipboardBytes})
			return raw, nil, nil
		case "file":
			name := clean(arg(2), 120)
			if !f.rights.FileTransfer {
				f.down[idx] = &stream{kind: "blocked"}
				f.record(Transfer{Kind: "file", Direction: "download", Name: name, Outcome: "failure", Reason: "File transfer is not allowed here"})
				return nil, nil, New("ack", idx, "File transfer is not allowed", statusForbidden).Bytes()
			}
			f.open(f.down, idx, &stream{kind: "file", direction: "download", name: name, limit: f.rights.TransferBytes})
			// The name the browser sees is the cleaned one.
			return New("file", idx, arg(1), name).Bytes(), nil, nil
		case "audio":
			if !f.rights.Audio {
				f.down[idx] = &stream{kind: "blocked"}
				return nil, nil, New("ack", idx, "Sound is not allowed", statusForbidden).Bytes()
			}
			f.down[idx] = &stream{kind: "audio", direction: "download"}
			return raw, nil, nil
		case "body":
			// A drive listing or file the browser asked for with get.
			if !f.rights.FileTransfer || !f.rights.Drive {
				f.down[idx] = &stream{kind: "blocked"}
				return nil, nil, New("ack", idx, "File transfer is not allowed", statusForbidden).Bytes()
			}
			f.open(f.down, idx, &stream{kind: "file", direction: "download", name: clean(arg(3), 120), limit: f.rights.TransferBytes})
			return raw, nil, nil
		}
		// pipe, argv and video never reach the browser.
		f.down[idx] = &stream{kind: "blocked"}
		return nil, nil, New("ack", idx, "Not allowed", statusForbidden).Bytes()
	case "filesystem":
		if f.rights.FileTransfer && f.rights.Drive {
			return New("filesystem", arg(0), clean(arg(1), 80)).Bytes(), nil, nil
		}
		return nil, nil, nil
	case "blob":
		idx, ok := streamIndex(arg(0))
		if !ok {
			return nil, nil, nil
		}
		s := f.down[idx]
		switch {
		case s == nil || s.kind == "blocked":
			return nil, nil, nil
		case s.kind == "img":
			return raw, raw, nil
		case s.kind == "audio":
			return raw, nil, nil
		}
		s.bytes += decoded(arg(1))
		if s.limit > 0 && s.bytes > s.limit {
			kind := kindOf(s)
			s.kind = "blocked"
			f.record(Transfer{Kind: kind, Direction: "download", Name: s.name, Bytes: s.bytes, Outcome: "failure", Reason: "Over the size limit"})
			// The browser drops what it has; guacd stops sending.
			return New("wmi-abort", idx, "Over the size limit").Bytes(), nil, New("ack", idx, "Over the size limit", statusTooLarge).Bytes()
		}
		return raw, nil, nil
	case "end":
		idx, ok := streamIndex(arg(0))
		if !ok {
			return nil, nil, nil
		}
		s := f.down[idx]
		delete(f.down, idx)
		switch {
		case s == nil || s.kind == "blocked":
			return nil, nil, nil
		case s.kind == "img":
			return raw, raw, nil
		case s.transfer():
			f.record(Transfer{Kind: kindOf(s), Direction: "download", Name: s.name, Bytes: s.bytes, Outcome: "success"})
		}
		return raw, nil, nil
	}
	// required (a request for credentials), nest and anything unknown never
	// reach the browser.
	return nil, nil, nil
}

// open registers a transfer stream and audits that it started.
func (f *filter) open(m map[string]*stream, idx string, s *stream) {
	m[idx] = s
	if s.transfer() {
		f.record(Transfer{Kind: kindOf(s), Direction: s.direction, Name: s.name, Outcome: "started"})
	}
}

// replace drops a stream guacd opened that is still open at idx, auditing
// a transfer cut short.
func (f *filter) replace(idx string) {
	if s := f.down[idx]; s != nil {
		if s.transfer() {
			f.record(Transfer{Kind: kindOf(s), Direction: s.direction, Name: s.name, Bytes: s.bytes, Outcome: "failure", Reason: "The desktop reused the stream before it ended"})
		}
		delete(f.down, idx)
	}
}

// finish audits every transfer still open as cut short and flushes the
// audit queue: the session is ending. It waits for the entries to be
// written.
func (f *filter) finish() {
	f.mu.Lock()
	for _, m := range []map[string]*stream{f.up, f.down} {
		for idx, s := range m {
			if s.transfer() {
				f.record(Transfer{Kind: kindOf(s), Direction: s.direction, Name: s.name, Bytes: s.bytes, Outcome: "failure", Reason: "The session ended before the transfer finished"})
			}
			delete(m, idx)
		}
	}
	f.mu.Unlock()
	f.qmu.Lock()
	if !f.closed {
		f.closed = true
		select {
		case f.wake <- struct{}{}:
		default:
		}
	}
	f.qmu.Unlock()
	<-f.stopped
}

// record queues an audit entry; drain writes them in order.
func (f *filter) record(t Transfer) {
	if f.audit == nil {
		return
	}
	f.qmu.Lock()
	f.queue = append(f.queue, t)
	f.qmu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// drain writes queued audit entries until the session finished and the
// queue is empty.
func (f *filter) drain() {
	defer close(f.stopped)
	for {
		<-f.wake
		for {
			f.qmu.Lock()
			list := f.queue
			f.queue = nil
			closed := f.closed
			f.qmu.Unlock()
			for _, t := range list {
				f.audit(t)
			}
			if len(list) == 0 {
				if closed {
					return
				}
				break
			}
		}
	}
}

func kindOf(s *stream) string {
	if s.kind == "clipboard" {
		return "clipboard"
	}
	return "file"
}
