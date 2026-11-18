// Package filechannel is the streaming file channel between Core and an
// agent (docs/design/file-sharing.md §7): SFTP carried over the signed
// WebSocket the agent opens back to Core for a "files" terminal task. The
// agent serves it with pkg/sftp's RequestServer over os.Root (server.go);
// Core uses pkg/sftp's client (client.go). A few WeManageIt extended
// requests (change, commit, hash, abort) travel beside the SFTP packets on
// the same stream; every change they make goes through package hostinfo,
// the functions the host task path calls.
package filechannel

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"wemanageit/internal/hostinfo"
)

// Mode is the terminal mode of a file channel.
const Mode = "files"

// Extended request names, answered by the agent itself.
const (
	// ExtChange makes a change other than a write (mkdir, rename, delete,
	// chmod) with hostinfo.HandleChange.
	ExtChange = "wmi-change@wemanageit"
	// ExtCommit puts a finished part file in place (hostinfo.Commit).
	ExtCommit = "wmi-commit@wemanageit"
	// ExtHash is the SHA-256 of a range of a file (hostinfo.Hash).
	ExtHash = "wmi-hash@wemanageit"
	// ExtAbort removes an abandoned part file (hostinfo.RemovePart).
	ExtAbort = "wmi-abort@wemanageit"
	// ExtUsage counts the bytes and entries below a path (a share's quota
	// scan), without following links, up to MaxUsageEntries entries.
	ExtUsage = "wmi-usage@wemanageit"
)

// MaxUsageEntries bounds a usage scan; Reply.Truncated says it stopped.
const MaxUsageEntries = 1_000_000

// ErrUnsupported is returned when an agent cannot open a file channel
// because it predates them; callers fall back to the host task path.
var ErrUnsupported = errors.New("This server's agent predates the file channel")

// ErrAgentTooOld is returned when an agent cannot serve a share's folder
// because it predates File Sharing.
var ErrAgentTooOld = errors.New("Upgrade this server's agent to share files")

// Request is an extended request's JSON body.
type Request struct {
	// Action is a change's action: mkdir, rename, delete or chmod.
	Action string          `json:"action,omitempty"`
	Path   string          `json:"path,omitempty"`
	Part   string          `json:"part,omitempty"`
	Change hostinfo.Change `json:"change"`
	// Offset and Length bound a hash; a negative Length hashes to the end.
	Offset int64 `json:"offset,omitempty"`
	Length int64 `json:"length,omitempty"`
}

// Reply is an extended request's JSON answer. Status (with Message) is
// set when the request failed: the host error's HTTP-style status.
type Reply struct {
	Status  int             `json:"status,omitempty"`
	Message string          `json:"message,omitempty"`
	Entry   *hostinfo.Entry `json:"entry,omitempty"`
	SHA256  string          `json:"sha256,omitempty"`
	Size    int64           `json:"size,omitempty"`
	// Entries and Truncated answer a usage scan.
	Entries   int64 `json:"entries,omitempty"`
	Truncated bool  `json:"truncated,omitempty"`
}

// SFTP packet types this package reads.
const (
	fxpStatus        = 101
	fxpExtended      = 200
	fxpExtendedReply = 201
)

// maxPacket bounds one packet; pkg/sftp's own limit is 256 KiB.
const maxPacket = 1 << 20

// ownID marks the request IDs Core uses for its own extended requests, so
// their answers are told apart from the SFTP client's.
const ownID = 1 << 31

var errPacket = errors.New("Invalid file channel packet")

// readPacket reads one whole packet, its length prefix included.
func readPacket(r *bufio.Reader) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n < 5 || n > maxPacket {
		return nil, errPacket
	}
	pkt := make([]byte, 4+n)
	copy(pkt, head[:])
	if _, err := io.ReadFull(r, pkt[4:]); err != nil {
		return nil, err
	}
	return pkt, nil
}

// framer collects a byte stream into whole packets and hands each to emit,
// which must not keep the slice. pkg/sftp writes a packet's header and
// payload separately; emit sees them together, so packets from different
// writers are never interleaved on the channel.
type framer struct {
	buf  []byte
	emit func([]byte) error
}

func (f *framer) Write(p []byte) (int, error) {
	f.buf = append(f.buf, p...)
	for len(f.buf) >= 4 {
		n := binary.BigEndian.Uint32(f.buf)
		if n < 5 || n > maxPacket {
			return 0, errPacket
		}
		if len(f.buf) < 4+int(n) {
			break
		}
		if err := f.emit(f.buf[:4+n]); err != nil {
			return 0, err
		}
		f.buf = f.buf[4+n:]
	}
	if len(f.buf) == 0 {
		f.buf = f.buf[:0:0]
	}
	return len(p), nil
}

func putString(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
	return append(b, s...)
}

// packet frames a body (type, then fields) with its length.
func packet(body []byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...)
}

// extendedRequest is an SSH_FXP_EXTENDED packet with a JSON body.
func extendedRequest(id uint32, name string, body []byte) []byte {
	b := binary.BigEndian.AppendUint32([]byte{fxpExtended}, id)
	b = putString(b, name)
	return packet(putString(b, string(body)))
}

// extendedReply is an SSH_FXP_EXTENDED_REPLY packet with a JSON body.
func extendedReply(id uint32, body []byte) []byte {
	b := binary.BigEndian.AppendUint32([]byte{fxpExtendedReply}, id)
	return packet(putString(b, string(body)))
}

func getString(b []byte) (string, []byte, bool) {
	if len(b) < 4 {
		return "", nil, false
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(n) > uint64(len(b)-4) {
		return "", nil, false
	}
	return string(b[4 : 4+n]), b[4+n:], true
}

// parseExtended returns an extended request's ID, name and body when the
// packet is one of WeManageIt's own.
func parseExtended(pkt []byte) (uint32, string, []byte, bool) {
	if len(pkt) < 9 || pkt[4] != fxpExtended {
		return 0, "", nil, false
	}
	id := binary.BigEndian.Uint32(pkt[5:])
	name, rest, ok := getString(pkt[9:])
	if !ok || !strings.HasPrefix(name, "wmi-") || !strings.HasSuffix(name, "@wemanageit") {
		return 0, "", nil, false
	}
	body, _, ok := getString(rest)
	if !ok {
		return 0, "", nil, false
	}
	return id, name, []byte(body), true
}

// answerID returns the request ID of a status or extended reply packet
// that answers one of Core's own requests.
func answerID(pkt []byte) (uint32, bool) {
	if len(pkt) < 9 || (pkt[4] != fxpStatus && pkt[4] != fxpExtendedReply) {
		return 0, false
	}
	id := binary.BigEndian.Uint32(pkt[5:])
	return id, id&ownID != 0
}

// decodeAnswer turns an answer packet into a Reply.
func decodeAnswer(pkt []byte) (Reply, error) {
	var r Reply
	if pkt[4] == fxpStatus {
		// An agent that does not know the request answers with a status.
		msg := "The server's agent does not support this file channel request"
		if len(pkt) >= 13 {
			if m, _, ok := getString(pkt[13:]); ok && m != "" {
				msg += ": " + m
			}
		}
		return r, errors.New(msg)
	}
	body, _, ok := getString(pkt[9:])
	if !ok || json.Unmarshal([]byte(body), &r) != nil {
		return r, errPacket
	}
	return r, nil
}
