package agent

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestAssistView: whatever the viewer sends, input passes only with control
// and never on the bar, and a clipboard not at all.
func TestAssistView(t *testing.T) {
	pointer := func(mask byte, x, y int) string {
		return string([]byte{5, mask, byte(x >> 8), byte(x), byte(y >> 8), byte(y)})
	}
	const start = "RFB 003.008\n" + "\x02" + "0123456789abcdef" + "\x00"
	const key = "\x04\x01\x00\x00\x00\x00\x00a"
	const update = "\x03\x01\x00\x00\x00\x00\x01\x00\x01\x00"
	const paste = "\x06\x00\x00\x00\x00\x00\x00\x05hello"
	run := func(control bool, in string) (string, error) {
		ours, screen := net.Pipe()
		got := make(chan string)
		go func() { b, _ := io.ReadAll(screen); got <- string(b) }()
		v := &assistView{Conn: ours, control: control}
		v.setBar(box{100, 100, 50, 20})
		// One byte at a time: messages do not come whole.
		var err error
		for i := 0; i < len(in) && err == nil; i++ {
			_, err = v.Write([]byte{in[i]})
		}
		ours.Close()
		return <-got, err
	}
	for name, x := range map[string]struct {
		control  bool
		in, want string
	}{
		"watching":     {false, key + pointer(1, 5, 5) + update + paste + update, update + update},
		"control":      {true, key + pointer(1, 5, 5) + paste + update, key + pointer(1, 5, 5) + update},
		"on the bar":   {true, pointer(0, 5, 5) + pointer(0, 110, 110) + pointer(1, 110, 110) + pointer(0, 110, 110) + key, pointer(0, 5, 5) + key},
		"dragged onto": {true, pointer(1, 5, 5) + pointer(1, 110, 110) + pointer(3, 110, 110) + pointer(0, 110, 110), pointer(1, 5, 5) + pointer(0, 5, 5)},
	} {
		got, err := run(x.control, start+x.in)
		if err != nil || got != start+x.want {
			t.Errorf("%s: %q, %v", name, strings.TrimPrefix(got, start), err)
		}
	}
	for name, in := range map[string]string{
		"file transfer": start + "\x07\x01",
		"no password":   "RFB 003.008\n\x01",
		"not a viewer":  "GET / HTTP/1.1\r\n",
	} {
		if got, err := run(true, in); err == nil {
			t.Errorf("%s was allowed: %q", name, got)
		}
	}
}

// fakeX11 is a display with the bar and at most one other window.
type fakeX11 struct {
	mu           sync.Mutex
	bar, over    uint32
	at           box
	mapped       bool
	stubborn     bool
	raised       int
	text         []string
	send         func([]byte)
	overIsBehind bool
}

func (d *fakeX11) serve(conn net.Conn) {
	defer conn.Close()
	head := make([]byte, 12)
	if _, err := io.ReadFull(conn, head); err != nil {
		return
	}
	if _, err := io.CopyN(io.Discard, conn, int64((le.Uint16(head[6:])+3)/4*4+(le.Uint16(head[8:])+3)/4*4)); err != nil {
		return
	}
	setup := make([]byte, 32+8+8+40)
	le.PutUint32(setup[4:], 0x200000)
	le.PutUint16(setup[16:], 5)
	setup[20], setup[21] = 1, 1
	screen := setup[48:]
	le.PutUint32(screen, 77)
	le.PutUint32(screen[8:], 0xffffff)
	le.PutUint16(screen[20:], 800)
	le.PutUint16(screen[22:], 600)
	_, _ = conn.Write(append([]byte{1, 0, 11, 0, 0, 0, byte(len(setup) / 4), 0}, setup...))
	var wmu sync.Mutex
	d.mu.Lock()
	d.send = func(b []byte) { wmu.Lock(); _, _ = conn.Write(b); wmu.Unlock() }
	d.mu.Unlock()
	for seq := uint16(1); ; seq++ {
		h := make([]byte, 4)
		if _, err := io.ReadFull(conn, h); err != nil {
			return
		}
		b := make([]byte, 4*int(le.Uint16(h[2:]))-4)
		if _, err := io.ReadFull(conn, b); err != nil {
			return
		}
		r := make([]byte, 32)
		r[0] = 1
		le.PutUint16(r[2:], seq)
		d.mu.Lock()
		answer := true
		switch h[0] {
		case x11CreateWindow:
			d.bar, d.at = le.Uint32(b), box{int(int16(le.Uint16(b[8:]))), int(int16(le.Uint16(b[10:]))), int(le.Uint16(b[12:])), int(le.Uint16(b[14:]))}
			answer = false
		case x11MapWindow:
			d.mapped, answer = true, false
		case x11Configure:
			if d.raised++; !d.stubborn {
				d.at.x, d.at.y, d.overIsBehind = int(int32(le.Uint32(b[8:]))), int(int32(le.Uint32(b[12:]))), true
			}
			answer = false
		case x11OpenFont:
			answer = false
			if !strings.HasPrefix(string(b[8:]), "fixed") {
				r[0], r[1], answer = 0, 15, true
			}
		case x11TextExtents:
			if le.Uint32(b) == 0x200000 {
				r[0], r[1] = 0, 7 // the font that did not open
				break
			}
			le.PutUint16(r[8:], 10)
			le.PutUint16(r[10:], 3)
			le.PutUint32(r[16:], uint32(6*(len(b)-4)/2))
		case x11QueryPointer:
			le.PutUint16(r[16:], 790)
			le.PutUint16(r[18:], 300)
		case x11GetAttrs:
			le.PutUint16(r[12:], 1)
			if le.Uint32(b) != d.bar || d.mapped {
				r[26] = 2
			}
			le.PutUint32(r[4:], 3)
			r = append(r, make([]byte, 12)...)
		case x11GetGeometry:
			at := d.at
			if le.Uint32(b) != d.bar {
				at = box{0, 0, 800, 600}
			}
			for i, n := range []int{at.x, at.y, at.w, at.h} {
				le.PutUint16(r[12+2*i:], uint16(n))
			}
		case x11QueryTree:
			list := []uint32{5, d.bar}
			if d.over != 0 && d.overIsBehind {
				list = []uint32{5, d.over, d.bar}
			} else if d.over != 0 {
				list = append(list, d.over)
			}
			le.PutUint16(r[16:], uint16(len(list)))
			le.PutUint32(r[4:], uint32(len(list)))
			r = append(r, words(list...)...)
		case x11ImageText16:
			var s []byte
			for i := range int(h[1]) {
				s = append(s, b[12+2*i+1])
			}
			d.text, answer = append(d.text, string(s)), false
		default:
			answer = false
		}
		send := d.send
		d.mu.Unlock()
		if answer {
			send(r)
		}
	}
}

func (d *fakeX11) do(change func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change()
}

// click is a press and a release at a place on the bar, moved by a drag.
func (d *fakeX11) click(x, y, toX, toY int) {
	d.mu.Lock()
	at, send := d.at, d.send
	d.mu.Unlock()
	event := func(kind byte, x, y int) {
		b := make([]byte, 32)
		b[0], b[1] = kind, 1
		for i, n := range []int{at.x + x, at.y + y, x, y} {
			binary.LittleEndian.PutUint16(b[20+2*i:], uint16(n))
		}
		send(b)
	}
	event(4, x, y)
	if x != toX || y != toY {
		event(6, toX, toY)
	}
	event(5, toX, toY)
}

func TestAssistBar(t *testing.T) {
	start := func(t *testing.T) (*fakeX11, *lines, chan error) {
		t.Helper()
		d := &fakeX11{}
		ours, theirs := net.Pipe()
		go d.serve(theirs)
		x, err := x11Open(ours, []byte("0123456789abcdef"), 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ours.Close() })
		out, done := &lines{}, make(chan error, 1)
		go func() { done <- x.bar(context.Background(), []string{"Ana sees your screen", "Until 15:04"}, out) }()
		until(t, func() bool { return out.last() != "" })
		return d, out, done
	}
	wait := func(t *testing.T, done chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(time.Minute):
			t.Fatal("the bar is still there")
			return nil
		}
	}
	t.Run("stop", func(t *testing.T) {
		d, out, done := start(t)
		// Two lines and a button, where the mouse is, on the screen.
		if out.last() != "shown 548 271 252 58" {
			t.Fatal(out.last())
		}
		d.do(func() {
			if strings.Join(d.text, "|") != "Ana sees your screen|Until 15:04|Stop Sharing" {
				t.Error(d.text)
			}
		})
		d.click(20, 20, 0, 20) // Dragged to the left by the text.
		until(t, func() bool { return strings.HasPrefix(out.last(), "shown 528 271 ") })
		d.click(240-10, 20, 240-10, 20)
		if err := wait(t, done); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("covered", func(t *testing.T) {
		d, _, done := start(t)
		d.do(func() { d.over = 6 })
		until(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.raised == 1 })
		select {
		case err := <-done:
			t.Fatal("ended although it is on top again:", err)
		case <-time.After(700 * time.Millisecond):
		}
		d.do(func() { d.stubborn, d.overIsBehind = true, false })
		if err := wait(t, done); err == nil {
			t.Fatal("covered for good, and no error")
		}
	})
	t.Run("moved", func(t *testing.T) {
		d, _, done := start(t)
		d.do(func() { d.at.x = 790 })
		until(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.at.x == 548 })
		d.do(func() { d.at.y, d.stubborn = 599, true })
		if err := wait(t, done); err == nil {
			t.Fatal("moved away for good, and no error")
		}
	})
	t.Run("hidden", func(t *testing.T) {
		d, _, done := start(t)
		d.do(func() { d.mapped = false })
		if err := wait(t, done); err == nil {
			t.Fatal("hidden, and no error")
		}
	})
}

func until(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(time.Minute); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it did not happen")
		}
	}
}

// lines keeps what is written to it.
type lines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lines) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	all := strings.Split(strings.TrimSpace(l.b.String()), "\n")
	return all[len(all)-1]
}

// TestAssistBarDisplay shows the bar on a real X11 display for a moment.
func TestAssistBarDisplay(t *testing.T) {
	display := os.Getenv("WMI_TEST_DISPLAY")
	if display == "" {
		t.Skip("WMI_TEST_DISPLAY names no display")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := &lines{}
	if err := assistBar(ctx, display, []string{"Ana sees your screen", "Until 15:04"}, out); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	t.Log(out.b.String())
	if !strings.HasPrefix(out.last(), "shown ") {
		t.Fatal("the bar did not say where it is")
	}
}
