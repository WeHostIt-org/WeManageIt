package agent

import (
	"encoding/binary"
	"errors"
	"net"
	"os"
	"sync"
)

// assistView is Core's one connection to the shared screen. What the other
// side sends passes through here, so that the agreement holds whatever the
// program that serves the screen does: without control no input passes, with
// it none reaches the bar that says the screen is shared, and a clipboard or
// a file never does.
type assistView struct {
	net.Conn
	// hello is what the screen's server said when it was tried.
	hello   []byte
	control bool

	mu    sync.Mutex
	taken bool
	bar   box

	// Of the one writer.
	in     []byte
	skip   int
	state  int
	mask   byte
	placed [4]byte
}

func (v *assistView) Resize(int, int) error { return nil }
func (v *assistView) ExitCode() int         { return 0 }

func (v *assistView) Read(p []byte) (int, error) {
	if len(v.hello) > 0 {
		n := copy(p, v.hello)
		v.hello = v.hello[n:]
		return n, nil
	}
	return v.Conn.Read(p)
}

func (v *assistView) setBar(b box) {
	v.mu.Lock()
	v.bar = b
	v.mu.Unlock()
}

func (v *assistView) onBar(x, y int) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.bar.w > 0 && v.bar.holds(x, y)
}

// take hands the connection out, once.
func (v *assistView) take() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	first := !v.taken
	v.taken = true
	return first
}

var errAssistProtocol = errors.New("The viewer sent something this session does not allow")

// The states before messages: the version, the security type, the answer to
// the password's challenge, and whether to share.
const (
	viewVersion = iota
	viewSecurity
	viewAnswer
	viewInit
	viewMessages
)

func (v *assistView) Write(p []byte) (int, error) {
	v.in = append(v.in, p...)
	var out []byte
	for {
		if v.skip > 0 {
			n := min(v.skip, len(v.in))
			v.in, v.skip = v.in[n:], v.skip-n
		}
		if len(v.in) == 0 {
			break
		}
		n, pass, err := v.next()
		if err != nil {
			_ = v.Conn.Close()
			return 0, err
		}
		if n == 0 {
			break
		}
		out = append(out, pass...)
		if n > len(v.in) {
			v.skip, n = n-len(v.in), len(v.in)
		}
		v.in = v.in[n:]
	}
	v.in = append([]byte(nil), v.in...)
	if len(out) > 0 {
		if _, err := v.Conn.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// next reads what is at the start of in: how long it is, 0 while more must
// come, and what of it goes on to the screen.
func (v *assistView) next() (int, []byte, error) {
	b, be := v.in, binary.BigEndian
	whole := func(n int) (int, []byte, error) {
		if len(b) < n {
			return 0, nil, nil
		}
		return n, b[:n], nil
	}
	step := func(n, to int) (int, []byte, error) {
		n, pass, err := whole(n)
		if n > 0 {
			v.state = to
		}
		return n, pass, err
	}
	switch v.state {
	case viewVersion:
		if len(b) < 12 {
			return 0, nil, nil
		}
		if string(b[:8]) != "RFB 003." || b[11] != '\n' {
			return 0, nil, errAssistProtocol
		}
		if string(b[8:11]) == "003" {
			return step(12, viewAnswer)
		}
		return step(12, viewSecurity)
	case viewSecurity:
		if b[0] != 2 {
			return 0, nil, errAssistProtocol
		}
		return step(1, viewAnswer)
	case viewAnswer:
		return step(16, viewInit)
	case viewInit:
		return step(1, viewMessages)
	}
	drop := func(n int) (int, []byte, error) { return n, nil, nil }
	need := func(n int) bool { return len(b) < n }
	switch b[0] {
	case 0: // pixel format
		return whole(20)
	case 2: // encodings
		if need(4) {
			return 0, nil, nil
		}
		return whole(4 + 4*int(be.Uint16(b[2:])))
	case 3, 150: // updates
		return whole(10)
	case 248: // fence
		if need(9) {
			return 0, nil, nil
		}
		return whole(9 + int(b[8]))
	case 4: // a key
		if !v.control {
			return drop(8)
		}
		return whole(8)
	case 255: // a key with its scan code
		if need(2) {
			return 0, nil, nil
		}
		if b[1] != 0 {
			return 0, nil, errAssistProtocol
		}
		if !v.control {
			return drop(12)
		}
		return whole(12)
	case 5: // the mouse
		if need(6) {
			return 0, nil, nil
		}
		return 6, v.pointer(b[:6]), nil
	case 6: // clipboard
		if need(8) {
			return 0, nil, nil
		}
		n := int(int32(be.Uint32(b[4:])))
		return drop(8 + max(n, -n))
	case 250: // shut down
		return drop(4)
	case 251: // the screen's size
		if need(8) {
			return 0, nil, nil
		}
		return drop(8 + 16*int(b[6]))
	}
	return 0, nil, errAssistProtocol
}

// pointer passes a mouse event on unless it is on the bar. A button held
// from outside may still be let go there.
func (v *assistView) pointer(b []byte) []byte {
	if !v.control {
		return nil
	}
	be := binary.BigEndian
	if v.onBar(int(be.Uint16(b[2:])), int(be.Uint16(b[4:]))) {
		kept := v.mask & b[1]
		if kept == v.mask {
			return nil
		}
		v.mask = kept
		return append([]byte{5, kept}, v.placed[:]...)
	}
	v.mask = b[1]
	copy(v.placed[:], b[2:6])
	return append([]byte(nil), b...)
}

// assistPair makes the one connection to the screen: two ends of a TCP
// connection on the loopback, one for the program that serves it. Nothing
// listens once it returns, so no other program on the computer can connect.
// Replaced in tests.
var assistPair = func() (ours net.Conn, theirs *os.File, err error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	defer l.Close()
	ours, err = net.Dial("tcp", l.Addr().String())
	if err != nil {
		return nil, nil, err
	}
	for range 16 {
		c, err := l.Accept()
		if err != nil {
			break
		}
		if c.RemoteAddr().String() == ours.LocalAddr().String() {
			f, err := c.(*net.TCPConn).File()
			c.Close()
			if err != nil {
				break
			}
			return ours, f, nil
		}
		c.Close()
	}
	ours.Close()
	return nil, nil, errors.New("no connection to the screen")
}
