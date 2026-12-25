package agent

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// The bar that says the screen is shared. The dialogs people have cannot be
// kept on top, so the agent draws this one itself, as the person at the
// computer, with the X11 protocol: no window manager may move, cover or
// minimise it, it puts itself back when something does, and when that does
// not help it ends, and the sharing with it. It says where it is on standard
// output, so that the agent keeps the other side's mouse away from it.

// AssistBarCommand is the argument that makes the agent's program the bar.
const AssistBarCommand = "assist-bar"

// AssistBarMain shows two lines of text until the person clicks Stop Sharing.
func AssistBarMain(args []string) int {
	if len(args) != 2 {
		return 2
	}
	if err := assistBar(context.Background(), os.Getenv("DISPLAY"), args, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "The bar could not stay on the screen:", err)
		return 3
	}
	return 0
}

const (
	x11CreateWindow = 1
	x11GetAttrs     = 3
	x11MapWindow    = 8
	x11Configure    = 12
	x11GetGeometry  = 14
	x11QueryTree    = 15
	x11QueryPointer = 38
	x11OpenFont     = 45
	x11TextExtents  = 48
	x11CreateGC     = 55
	x11FillRect     = 70
	x11ImageText16  = 77
)

// barMisses is how much trouble the bar puts up with: a check that finds it
// covered or moved counts two, a good one takes one back.
const barMisses = 20

// x11 is one connection to a display.
type x11 struct {
	conn          net.Conn
	seq           uint16
	packets       chan []byte
	waiting       [][]byte
	nextID        uint32
	root          uint32
	white, black  uint32
	width, height int
}

func x11Dial(display string) (*x11, error) {
	if !displayName.MatchString(display) {
		return nil, errors.New("no display")
	}
	number, screen, _ := strings.Cut(strings.TrimPrefix(display, ":"), ".")
	at, _ := strconv.Atoi(screen)
	last := errors.New("the display does not answer")
	for _, cookie := range append(x11Cookies(number), nil) {
		var conn net.Conn
		var err error
		for _, path := range []string{"/tmp/.X11-unix/X" + number, "@/tmp/.X11-unix/X" + number} {
			if conn, err = net.DialTimeout("unix", path, 5*time.Second); err == nil {
				break
			}
		}
		if err != nil {
			return nil, err
		}
		x, err := x11Open(conn, cookie, at)
		if err == nil {
			return x, nil
		}
		conn.Close()
		last = err
	}
	return nil, last
}

// x11Cookies are the display's keys in the person's authority file.
func x11Cookies(number string) [][]byte {
	file := os.Getenv("XAUTHORITY")
	if file == "" {
		home, _ := os.UserHomeDir()
		file = filepath.Join(home, ".Xauthority")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 1<<20))
	var out [][]byte
	for len(b) > 2 {
		b = b[2:] // The address family: another host's key is refused, no more.
		var part [4][]byte
		for i := range part {
			if len(b) < 2 {
				return out
			}
			n := int(binary.BigEndian.Uint16(b))
			if len(b) < 2+n {
				return out
			}
			part[i], b = b[2:2+n], b[2+n:]
		}
		if (len(part[1]) == 0 || string(part[1]) == number) && string(part[2]) == "MIT-MAGIC-COOKIE-1" && len(out) < 8 {
			out = append(out, part[3])
		}
	}
	return out
}

func pad4(b []byte) []byte { return append(b, make([]byte, (4-len(b)%4)%4)...) }

var le = binary.LittleEndian

func x11Open(conn net.Conn, cookie []byte, screen int) (*x11, error) {
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	name := ""
	if cookie != nil {
		name = "MIT-MAGIC-COOKIE-1"
	}
	hello := []byte{'l', 0, 11, 0, 0, 0}
	hello = le.AppendUint16(hello, uint16(len(name)))
	hello = le.AppendUint16(hello, uint16(len(cookie)))
	hello = append(hello, 0, 0)
	hello = append(hello, pad4([]byte(name))...)
	hello = append(hello, pad4(append([]byte{}, cookie...))...)
	if _, err := conn.Write(hello); err != nil {
		return nil, err
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(conn, head); err != nil {
		return nil, err
	}
	b := make([]byte, 4*int(le.Uint16(head[6:])))
	if _, err := io.ReadFull(conn, b); err != nil {
		return nil, err
	}
	if head[0] != 1 || len(b) < 32 {
		return nil, errors.New("the display refused the connection")
	}
	x := &x11{conn: conn, nextID: le.Uint32(b[4:]), packets: make(chan []byte, 64)}
	at := 32 + (int(le.Uint16(b[16:]))+3)/4*4 + 8*int(b[21])
	for i := 0; i < int(b[20]); i++ {
		if at+40 > len(b) {
			break
		}
		s := b[at:]
		if i == 0 || i == screen {
			x.root, x.white, x.black = le.Uint32(s), le.Uint32(s[8:]), le.Uint32(s[12:])
			x.width, x.height = int(le.Uint16(s[20:])), int(le.Uint16(s[22:]))
		}
		at += 40
		for range int(s[39]) {
			if at+8 > len(b) {
				break
			}
			at += 8 + 24*int(le.Uint16(b[at+2:]))
		}
	}
	if x.root == 0 {
		return nil, errors.New("the display has no screen")
	}
	_ = conn.SetDeadline(time.Time{})
	go x.read()
	return x, nil
}

func (x *x11) read() {
	defer close(x.packets)
	r := bufio.NewReader(x.conn)
	for {
		b := make([]byte, 32)
		if _, err := io.ReadFull(r, b); err != nil {
			return
		}
		if b[0] == 1 || b[0]&127 == 35 {
			more := le.Uint32(b[4:])
			if more > 1<<20 {
				return
			}
			b = append(b, make([]byte, 4*more)...)
			if _, err := io.ReadFull(r, b[32:]); err != nil {
				return
			}
		}
		x.packets <- b
	}
}

func (x *x11) id() uint32 { x.nextID++; return x.nextID - 1 }

// send writes a request: its opcode, the byte after it, and its body.
func (x *x11) send(op, detail byte, body []byte) error {
	body = pad4(body)
	b := append(le.AppendUint16([]byte{op, detail}, uint16(1+len(body)/4)), body...)
	x.seq++
	_ = x.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := x.conn.Write(b)
	return err
}

var errX11Refused = errors.New("the display refused a request")

// ask sends a request and waits for its reply. Events meanwhile are kept.
func (x *x11) ask(op, detail byte, body []byte) ([]byte, error) {
	if err := x.send(op, detail, body); err != nil {
		return nil, err
	}
	late := time.NewTimer(5 * time.Second)
	defer late.Stop()
	for {
		select {
		case b, ok := <-x.packets:
			switch {
			case !ok:
				return nil, io.ErrUnexpectedEOF
			case b[0] > 1:
				x.waiting = append(x.waiting, b)
			case le.Uint16(b[2:]) != x.seq:
			case b[0] == 0:
				return nil, errX11Refused
			default:
				return b, nil
			}
		case <-late.C:
			return nil, errors.New("the display does not answer")
		}
	}
}

func words(v ...uint32) []byte {
	b := make([]byte, 0, 4*len(v))
	for _, n := range v {
		b = le.AppendUint32(b, n)
	}
	return b
}

func shorts(v ...int) []byte {
	b := make([]byte, 0, 2*len(v))
	for _, n := range v {
		b = le.AppendUint16(b, uint16(int16(n)))
	}
	return b
}

func join(parts ...[]byte) (out []byte) {
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// char2b is text as the protocol has it, without what needs two units.
func char2b(s string) []byte {
	var out []byte
	for _, r := range s {
		if utf16.RuneLen(r) != 1 {
			r = '?'
		}
		out = append(out, byte(r>>8), byte(r))
	}
	return out[:min(len(out), 2*200)]
}

type box struct{ x, y, w, h int }

func (b box) holds(x, y int) bool { return x >= b.x && y >= b.y && x < b.x+b.w && y < b.y+b.h }
func (b box) meets(o box) bool {
	return b.x < o.x+o.w && o.x < b.x+b.w && b.y < o.y+o.h && o.y < b.y+b.h
}

// within moves b into a screen of w by h.
func (b box) within(w, h int) box {
	b.x, b.y = max(0, min(b.x, w-b.w)), max(0, min(b.y, h-b.h))
	return b
}

func (x *x11) geometry(id uint32) (box, error) {
	g, err := x.ask(x11GetGeometry, 0, words(id))
	if err != nil {
		return box{}, err
	}
	at := func(i int) int { return int(int16(le.Uint16(g[i:]))) }
	return box{at(12), at(14), int(le.Uint16(g[16:])), int(le.Uint16(g[18:]))}, nil
}

// seen reports whether a window is on the screen and shows something.
func (x *x11) seen(id uint32) (bool, error) {
	a, err := x.ask(x11GetAttrs, 0, words(id))
	if err != nil {
		return false, err
	}
	return a[26] == 2 && le.Uint16(a[12:]) == 1, nil
}

// extents are the ascent, descent and width of text in a font.
func (x *x11) extents(font uint32, text string) (up, down, width int, err error) {
	t := char2b(text)
	r, err := x.ask(x11TextExtents, byte(len(t)/2%2), join(words(font), t))
	if err != nil {
		return 0, 0, 0, err
	}
	return int(int16(le.Uint16(r[8:]))), int(int16(le.Uint16(r[10:]))), int(int32(le.Uint32(r[16:]))), nil
}

// place puts the bar where at says, above everything.
func (x *x11) place(id uint32, at box) error {
	return x.send(x11Configure, 0, join(words(id), shorts(1|2|0x40, 0), words(uint32(int32(at.x)), uint32(int32(at.y)), 0)))
}

func assistBar(ctx context.Context, display string, lines []string, out io.Writer) error {
	x, err := x11Dial(display)
	if err != nil {
		return err
	}
	defer x.conn.Close()
	return x.bar(ctx, lines, out)
}

func (x *x11) bar(ctx context.Context, lines []string, out io.Writer) error {
	const button, space = "Stop Sharing", 12
	font := uint32(0)
	var up, down, buttonWidth int
	var err error
	for _, name := range []string{"-misc-fixed-medium-r-normal--18-*-*-*-*-*-iso10646-1", "fixed"} {
		font = x.id()
		if err = x.send(x11OpenFont, 0, join(words(font), shorts(len(name), 0), []byte(name))); err != nil {
			return err
		}
		if up, down, buttonWidth, err = x.extents(font, button); err == nil {
			break
		}
	}
	if err != nil {
		return err
	}
	widest := 0
	for _, l := range lines {
		_, _, n, err := x.extents(font, l)
		if err != nil {
			return err
		}
		widest = max(widest, n)
	}
	line := up + down + 4
	stop := box{0, space, buttonWidth + 2*space, len(lines) * line}
	at := box{0, 0, min(widest+3*space+stop.w, x.width), stop.h + 2*space}
	stop.x = at.w - space - stop.w
	// Where the mouse is, the person just looked.
	p, err := x.ask(x11QueryPointer, 0, words(x.root))
	if err != nil {
		return err
	}
	at.x, at.y = int(int16(le.Uint16(p[16:])))-at.w/2, int(int16(le.Uint16(p[18:])))-at.h/2
	at = at.within(x.width, x.height)

	id, text, inverse := x.id(), x.id(), x.id()
	const events = 1<<2 | 1<<3 | 1<<8 | 1<<15 | 1<<17 // buttons, dragging, drawing, structure
	if err = x.send(x11CreateWindow, 0, join(words(id, x.root), shorts(at.x, at.y, at.w, at.h, 0, 1), words(0, 0x2|0x200|0x800, x.black, 1, events))); err == nil {
		err = x.send(x11CreateGC, 0, join(words(text, id, 0x4|0x8|0x4000), words(x.white, x.black, font)))
	}
	if err == nil {
		err = x.send(x11CreateGC, 0, join(words(inverse, id, 0x4|0x8|0x4000), words(x.black, x.white, font)))
	}
	if err == nil {
		err = x.send(x11MapWindow, 0, words(id))
	}
	if err != nil {
		return err
	}
	draw := func() error {
		write := func(gc uint32, left, base int, s string) error {
			t := char2b(s)
			return x.send(x11ImageText16, byte(len(t)/2), join(words(id, gc), shorts(left, base), t))
		}
		for i, l := range lines {
			if err := write(text, space, space+i*line+up+2, l); err != nil {
				return err
			}
		}
		// Over text that is longer than the screen is wide.
		if err := x.send(x11FillRect, 0, join(words(id, text), shorts(stop.x, stop.y, stop.w, stop.h))); err != nil {
			return err
		}
		return write(inverse, stop.x+space, stop.y+(stop.h-up-down)/2+up, button)
	}
	say := func() error {
		_, err := fmt.Fprintf(out, "shown %d %d %d %d\n", at.x, at.y, at.w, at.h)
		return err
	}
	misses, checks := 0, 0
	check := func() error {
		shown, err := x.seen(id)
		if err != nil {
			return err
		}
		if !shown {
			return errors.New("it was hidden")
		}
		now, err := x.geometry(id)
		if err != nil {
			return err
		}
		bad := now != at
		tree, err := x.ask(x11QueryTree, 0, words(x.root))
		if err != nil {
			return err
		}
		// From the bottom to the top.
		above := false
		for i := range min(int(le.Uint16(tree[16:])), (len(tree)-32)/4) {
			other := le.Uint32(tree[32+4*i:])
			if other == id {
				above = true
				continue
			}
			if !above || bad {
				continue
			}
			// A window that is gone by now is refused, and covers nothing.
			if shown, err := x.seen(other); err != nil && !errors.Is(err, errX11Refused) {
				return err
			} else if !shown {
				continue
			}
			where, err := x.geometry(other)
			if err != nil && !errors.Is(err, errX11Refused) {
				return err
			}
			bad = err == nil && where.meets(at)
		}
		if !bad {
			misses = max(0, misses-1)
		} else if misses += 2; misses >= barMisses {
			return errors.New("something keeps covering or moving it")
		} else if err = x.place(id, at); err != nil {
			return err
		}
		if checks++; checks%4 == 1 {
			return say()
		}
		return nil
	}
	if err = draw(); err == nil {
		err = check()
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	held, onStop := false, false
	var grip [2]int
	for err == nil {
		var b []byte
		if len(x.waiting) > 0 {
			b, x.waiting = x.waiting[0], x.waiting[1:]
		} else {
			ok := true
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-tick.C:
				err = check()
				continue
			case b, ok = <-x.packets:
			}
			if !ok {
				return io.ErrUnexpectedEOF
			}
		}
		n := func(i int) int { return int(int16(le.Uint16(b[i:]))) }
		switch b[0] & 127 {
		case 4:
			if b[1] == 1 {
				onStop = stop.holds(n(24), n(26))
				held, grip = !onStop, [2]int{n(24), n(26)}
			}
		case 5:
			if b[1] == 1 {
				if onStop && stop.holds(n(24), n(26)) {
					return nil
				}
				held, onStop = false, false
			}
		case 6:
			if held {
				// The agent hears of the new place first.
				at.x, at.y = n(20)-grip[0], n(22)-grip[1]
				at = at.within(x.width, x.height)
				if err = say(); err == nil {
					err = x.place(id, at)
				}
			}
		case 12:
			err = draw()
		case 17, 18:
			return errors.New("it was hidden")
		}
	}
	return err
}
