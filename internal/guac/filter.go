package guac

import (
	"strconv"
	"sync"
)

// Guacamole status codes the filter answers with.
const (
	statusForbidden    = "771" // CLIENT_FORBIDDEN
	statusTooLarge     = "781" // CLIENT_OVERRUN: over a size limit
	statusUnsupported  = "256" // UNSUPPORTED
	clipboardMIMEPlain = "text/plain"
)

// stream is one clipboard copy or file on its way through.
type stream struct {
	kind      string // "clipboard", "file", "audio" or "blocked"
	direction string
	name      string
	bytes     int64
	limit     int64
}

// filter decides, instruction by instruction, what passes between the
// browser and guacd. It lets drawing, keyboard, mouse and touch through,
// and clipboard, files and sound only as the rights allow, within their
// limits. Anything else is dropped: the browser never asks guacd for
// arguments, pipes or other connections, and guacd never asks the browser
// for credentials.
type filter struct {
	rights Rights
	audit  func(Transfer)

	mu   sync.Mutex
	up   map[string]*stream // streams the browser opened, by index
	down map[string]*stream // streams guacd opened, by index
}

func newFilter(r Rights, audit func(Transfer)) *filter {
	return &filter{rights: r, audit: audit, up: map[string]*stream{}, down: map[string]*stream{}}
}

// fromBrowserPass are the opcodes the browser may send as they are.
var fromBrowserPass = map[string]bool{
	"key": true, "mouse": true, "touch": true, "sync": true, "nop": true, "disconnect": true,
}

// fromDesktopPass are the drawing and housekeeping opcodes guacd may send
// as they are.
var fromDesktopPass = map[string]bool{
	"arc": true, "cfill": true, "clip": true, "close": true, "copy": true, "cstroke": true, "cursor": true, "curve": true,
	"dispose": true, "distort": true, "identity": true, "lfill": true, "line": true, "lstroke": true, "move": true,
	"pop": true, "push": true, "rect": true, "reset": true, "set": true, "shade": true, "size": true, "start": true,
	"transfer": true, "transform": true, "img": true, "nop": true, "sync": true, "mouse": true, "disconnect": true,
	"name": true, "msg": true,
}

// fromBrowser filters one instruction from the browser. out goes to guacd;
// reply goes back to the browser.
func (f *filter) fromBrowser(ins Instruction, raw []byte) (out, reply []byte) {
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
	switch ins.Opcode {
	case "size":
		if f.rights.Resize {
			return raw, nil
		}
		return nil, nil
	case "ack":
		// The browser's answer to a stream guacd opened.
		if s := f.down[arg(0)]; s != nil && s.kind != "blocked" {
			return raw, nil
		}
		return nil, nil
	case "clipboard":
		if !f.rights.Clipboard || arg(1) != clipboardMIMEPlain {
			f.up[arg(0)] = &stream{kind: "blocked"}
			f.record(Transfer{Kind: "clipboard", Direction: "upload", Outcome: "failure", Reason: "Clipboard is not allowed here"})
			return nil, New("ack", arg(0), "Clipboard is not allowed", statusForbidden).Bytes()
		}
		f.up[arg(0)] = &stream{kind: "clipboard", direction: "upload", limit: f.rights.ClipboardBytes}
		return raw, nil
	case "file":
		name := clean(arg(2), 120)
		if !f.rights.FileTransfer {
			f.up[arg(0)] = &stream{kind: "blocked"}
			f.record(Transfer{Kind: "file", Direction: "upload", Name: name, Outcome: "failure", Reason: "File transfer is not allowed here"})
			return nil, New("ack", arg(0), "File transfer is not allowed", statusForbidden).Bytes()
		}
		f.up[arg(0)] = &stream{kind: "file", direction: "upload", name: name, limit: f.rights.TransferBytes}
		return raw, nil
	case "put":
		// An upload into a filesystem object (a mapped drive).
		name := clean(arg(3), 120)
		if !f.rights.FileTransfer || !f.rights.Drive {
			f.up[arg(1)] = &stream{kind: "blocked"}
			f.record(Transfer{Kind: "file", Direction: "upload", Name: name, Outcome: "failure", Reason: "File transfer is not allowed here"})
			return nil, New("ack", arg(1), "File transfer is not allowed", statusForbidden).Bytes()
		}
		f.up[arg(1)] = &stream{kind: "file", direction: "upload", name: name, limit: f.rights.TransferBytes}
		return raw, nil
	case "get":
		// Listing or downloading from a mapped drive.
		if f.rights.FileTransfer && f.rights.Drive {
			return raw, nil
		}
		return nil, nil
	case "blob":
		s := f.up[arg(0)]
		if s == nil || s.kind == "blocked" {
			return nil, nil
		}
		s.bytes += decoded(arg(1))
		if s.limit > 0 && s.bytes > s.limit {
			s.kind = "blocked"
			f.record(Transfer{Kind: kindOf(s), Direction: "upload", Name: s.name, Bytes: s.bytes, Outcome: "failure", Reason: "Over the size limit"})
			// guacd drops what it has; the browser stops sending.
			return New("end", arg(0)).Bytes(), New("ack", arg(0), "Over the size limit", statusTooLarge).Bytes()
		}
		return raw, nil
	case "end":
		s := f.up[arg(0)]
		delete(f.up, arg(0))
		if s == nil || s.kind == "blocked" {
			return nil, nil
		}
		f.record(Transfer{Kind: kindOf(s), Direction: "upload", Name: s.name, Bytes: s.bytes, Outcome: "success"})
		return raw, nil
	}
	// audio (a microphone), argv, pipe, nest, select, connect and anything
	// unknown never reach guacd.
	if ins.Opcode == "audio" || ins.Opcode == "pipe" || ins.Opcode == "argv" {
		f.up[arg(0)] = &stream{kind: "blocked"}
		return nil, New("ack", arg(0), "Not allowed", statusForbidden).Bytes()
	}
	return nil, nil
}

// fromDesktop filters one instruction from guacd. out goes to the browser;
// reply goes back to guacd.
func (f *filter) fromDesktop(ins Instruction, raw []byte) (out, reply []byte) {
	if fromDesktopPass[ins.Opcode] {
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
	switch ins.Opcode {
	case "error":
		// A fixed text: guacd's own message stays in Core.
		code := arg(1)
		if _, err := strconv.Atoi(code); err != nil {
			code = "512"
		}
		return New("error", statusText(ins.Args), code).Bytes(), nil
	case "ack":
		// guacd's answer to a stream the browser opened.
		if s := f.up[arg(0)]; s != nil && s.kind != "blocked" {
			return raw, nil
		}
		return nil, nil
	case "clipboard":
		if !f.rights.Clipboard || arg(1) != clipboardMIMEPlain {
			f.down[arg(0)] = &stream{kind: "blocked"}
			return nil, New("ack", arg(0), "Clipboard is not allowed", statusForbidden).Bytes()
		}
		f.down[arg(0)] = &stream{kind: "clipboard", direction: "download", limit: f.rights.ClipboardBytes}
		return raw, nil
	case "file":
		name := clean(arg(2), 120)
		if !f.rights.FileTransfer {
			f.down[arg(0)] = &stream{kind: "blocked"}
			f.record(Transfer{Kind: "file", Direction: "download", Name: name, Outcome: "failure", Reason: "File transfer is not allowed here"})
			return nil, New("ack", arg(0), "File transfer is not allowed", statusForbidden).Bytes()
		}
		f.down[arg(0)] = &stream{kind: "file", direction: "download", name: name, limit: f.rights.TransferBytes}
		// The name the browser sees is the cleaned one.
		return New("file", arg(0), arg(1), name).Bytes(), nil
	case "audio":
		if !f.rights.Audio {
			f.down[arg(0)] = &stream{kind: "blocked"}
			return nil, New("ack", arg(0), "Sound is not allowed", statusForbidden).Bytes()
		}
		f.down[arg(0)] = &stream{kind: "audio", direction: "download"}
		return raw, nil
	case "filesystem":
		if f.rights.FileTransfer && f.rights.Drive {
			return New("filesystem", arg(0), clean(arg(1), 80)).Bytes(), nil
		}
		return nil, nil
	case "body":
		// A drive listing or file the browser asked for with get.
		if !f.rights.FileTransfer || !f.rights.Drive {
			return nil, New("ack", arg(1), "File transfer is not allowed", statusForbidden).Bytes()
		}
		f.down[arg(1)] = &stream{kind: "file", direction: "download", name: clean(arg(3), 120), limit: f.rights.TransferBytes}
		return raw, nil
	case "blob":
		s := f.down[arg(0)]
		if s == nil || s.kind == "blocked" {
			return nil, nil
		}
		s.bytes += decoded(arg(1))
		if s.limit > 0 && s.bytes > s.limit {
			s.kind = "blocked"
			f.record(Transfer{Kind: kindOf(s), Direction: "download", Name: s.name, Bytes: s.bytes, Outcome: "failure", Reason: "Over the size limit"})
			// The browser drops what it has; guacd stops sending.
			return New("wmi-abort", arg(0), "Over the size limit").Bytes(), New("ack", arg(0), "Over the size limit", statusTooLarge).Bytes()
		}
		return raw, nil
	case "end":
		s := f.down[arg(0)]
		delete(f.down, arg(0))
		if s == nil || s.kind == "blocked" {
			return nil, nil
		}
		if s.kind != "audio" {
			f.record(Transfer{Kind: kindOf(s), Direction: "download", Name: s.name, Bytes: s.bytes, Outcome: "success"})
		}
		return raw, nil
	}
	// required (a request for credentials), argv, pipe, nest and anything
	// unknown never reach the browser.
	if ins.Opcode == "pipe" || ins.Opcode == "argv" {
		f.down[arg(0)] = &stream{kind: "blocked"}
		return nil, New("ack", arg(0), "Not allowed", statusForbidden).Bytes()
	}
	return nil, nil
}

// recordable keeps of a chunk of output the drawing only: clipboard, file
// and sound streams are left out of recordings.
func (f *filter) recordable(p []byte) []byte {
	list, raws, err := Split(p)
	if err != nil {
		return nil
	}
	keep := make([]byte, 0, len(p))
	streams := map[string]bool{}
	for n, ins := range list {
		switch ins.Opcode {
		case "clipboard", "file", "audio", "body", "filesystem", "wmi-abort":
			if len(ins.Args) > 1 && ins.Opcode == "body" {
				streams[ins.Args[1]] = true
			} else if len(ins.Args) > 0 {
				streams[ins.Args[0]] = true
			}
			continue
		case "blob", "end":
			if len(ins.Args) > 0 && streams[ins.Args[0]] {
				continue
			}
			if len(ins.Args) > 0 && f.isTransfer(ins.Args[0]) {
				continue
			}
		}
		keep = append(keep, raws[n]...)
	}
	return keep
}

// isTransfer reports whether an open stream from guacd carries clipboard
// text, a file or sound.
func (f *filter) isTransfer(index string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.down[index]
	return s != nil
}

func (f *filter) record(t Transfer) {
	if f.audit == nil {
		return
	}
	go f.audit(t)
}

func kindOf(s *stream) string {
	if s.kind == "clipboard" {
		return "clipboard"
	}
	return "file"
}
