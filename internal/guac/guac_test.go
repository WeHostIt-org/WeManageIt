package guac

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInstructionRoundTrip(t *testing.T) {
	in := New("clipboard", "1", "text/plain", "héllo, wörld;")
	enc := in.String()
	if enc != "9.clipboard,1.1,10.text/plain,13.héllo, wörld;;" {
		t.Fatalf("encoded %q", enc)
	}
	list, _, err := Split([]byte(enc + New("nop").String()))
	if err != nil || len(list) != 2 || list[0].Args[2] != "héllo, wörld;" || list[1].Opcode != "nop" {
		t.Fatalf("decoded %+v %v", list, err)
	}
}

// TestReaderLimits: input from either side is untrusted: bad lengths,
// oversized elements and too many elements are errors, never guesses.
func TestReaderLimits(t *testing.T) {
	for name, in := range map[string]string{
		"no length":     ".nop;",
		"letter":        "3x.nop;",
		"huge length":   "99999999.x;",
		"over the size": "20000." + strings.Repeat("a", 20000) + ";",
		"bad separator": "3.nop:",
		"truncated":     "4.size,3.12",
	} {
		_, _, err := NewReader(strings.NewReader(in)).Read()
		if err == nil || err == io.EOF {
			t.Errorf("%s: read without error", name)
		}
	}
	many := "1.x" + strings.Repeat(",1.a", MaxElements+1) + ";"
	if _, _, err := NewReader(strings.NewReader(many)).Read(); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too many elements: %v", err)
	}
}

// fakeGuacd answers a handshake and records what Core sent.
type fakeGuacd struct {
	mu   sync.Mutex
	got  []Instruction
	conn net.Conn
}

func (g *fakeGuacd) serve(t *testing.T, args []string, answer Instruction) {
	rd := NewReader(g.conn)
	for {
		ins, _, err := rd.Read()
		if err != nil {
			return
		}
		g.mu.Lock()
		g.got = append(g.got, ins)
		g.mu.Unlock()
		switch ins.Opcode {
		case "select":
			g.conn.Write(New("args", args...).Bytes())
		case "connect":
			g.conn.Write(answer.Bytes())
		}
	}
}

func (g *fakeGuacd) sent(op string) []Instruction {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []Instruction
	for _, i := range g.got {
		if i.Opcode == op {
			out = append(out, i)
		}
	}
	return out
}

func open(t *testing.T, r Rights, audit func(Transfer)) (*Session, *fakeGuacd) {
	t.Helper()
	a, b := net.Pipe()
	g := &fakeGuacd{conn: b}
	go g.serve(t, []string{"VERSION_1_5_0", "hostname", "port", "username", "password", "disable-copy"}, New("ready", "$abc"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := Open(ctx, a, Config{Protocol: "rdp", Rights: r, Audit: audit, AttachWithin: 2 * time.Second,
		Params: map[string]string{"hostname": "127.0.0.1", "port": "40000", "username": "ops", "password": "s3cret-pass", "disable-copy": "true"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, g
}

// TestHandshake: Core answers guacd's arguments in their order, with the
// Credential's values, and the browser never sees them.
func TestHandshake(t *testing.T) {
	s, g := open(t, Rights{}, nil)
	c := g.sent("connect")
	if len(c) != 1 || strings.Join(c[0].Args, "|") != "VERSION_1_5_0|127.0.0.1|40000|ops|s3cret-pass|true" {
		t.Fatalf("connect %+v", c)
	}
	// Nothing is read before the browser sends its first instruction.
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 32<<10)
		n, _ := s.Read(buf)
		got <- string(buf[:n])
	}()
	select {
	case out := <-got:
		t.Fatalf("read %q before the browser attached", out)
	case <-time.After(100 * time.Millisecond):
	}
	s.Write(New("nop").Bytes())
	g.conn.Write([]byte(New("required", "password").String() + New("size", "0", "1024", "768").String()))
	out := <-got
	if strings.Contains(out, "required") || strings.Contains(out, "s3cret") || !strings.Contains(out, "4.size") {
		t.Fatalf("browser saw %q", out)
	}
}

// TestHandshakeError: guacd's own error text is not passed on.
func TestHandshakeError(t *testing.T) {
	a, b := net.Pipe()
	g := &fakeGuacd{conn: b}
	go g.serve(t, []string{"VERSION_1_5_0", "hostname"}, New("error", "Login failed for ops with s3cret-pass", "769"))
	_, err := Open(context.Background(), a, Config{Protocol: "vnc", Params: map[string]string{}})
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("error %v", err)
	}
}

// TestFilterRights: clipboard and file transfer are separate rights, off
// by default, with size limits and audit entries; microphones, pipes and
// argument changes never pass.
func TestFilterRights(t *testing.T) {
	var mu sync.Mutex
	var audited []Transfer
	audit := func(x Transfer) { mu.Lock(); audited = append(audited, x); mu.Unlock() }
	f := newFilter(Rights{}, audit)
	pass := func(ins Instruction) bool { out, _ := f.fromBrowser(ins, ins.Bytes()); return len(out) > 0 }
	for _, ins := range []Instruction{New("clipboard", "1", "text/plain"), New("file", "2", "text/plain", "a.txt"), New("audio", "3", "audio/L16"),
		New("pipe", "4", "text/plain", "x"), New("argv", "5", "text/plain", "password"), New("size", "800", "600"), New("connect", "x")} {
		if pass(ins) {
			t.Errorf("%s passed without the right", ins.Opcode)
		}
	}
	if !pass(New("key", "65", "1")) || !pass(New("mouse", "1", "1", "1")) {
		t.Fatal("input was dropped")
	}
	// Downloads, clipboard text and sound from the desktop without rights.
	for _, ins := range []Instruction{New("clipboard", "7", "text/plain"), New("file", "8", "application/octet-stream", "../../etc/passwd"), New("audio", "9", "audio/L16"), New("required", "password")} {
		out, _, _ := f.fromDesktop(ins, ins.Bytes())
		if len(out) > 0 {
			t.Errorf("%s from the desktop passed without the right", ins.Opcode)
		}
	}

	// With the rights, within the limits.
	f.finish()
	f = newFilter(Rights{Clipboard: true, ClipboardBytes: 8, FileTransfer: true, TransferBytes: 1 << 20, Resize: true}, audit)
	if out, _ := f.fromBrowser(New("clipboard", "1", "text/plain"), New("clipboard", "1", "text/plain").Bytes()); out == nil {
		t.Fatal("clipboard refused with the right")
	}
	big := base64.StdEncoding.EncodeToString([]byte("more than eight bytes"))
	out, reply := f.fromBrowser(New("blob", "1", big), nil)
	if out != nil || !strings.Contains(string(reply), "781") {
		t.Fatalf("over the clipboard limit: %q %q", out, reply)
	}
	if out, _ := f.fromBrowser(New("blob", "1", "YQ=="), nil); out != nil {
		t.Fatal("a stopped stream went on")
	}
	ins := New("file", "8", "application/octet-stream", "../../etc/passwd\x00")
	out, _, _ = f.fromDesktop(ins, ins.Bytes())
	if !strings.HasSuffix(string(out), ",17..._.._etc_passwd_;") {
		t.Fatalf("file name not cleaned: %q", out)
	}
	f.fromDesktop(New("blob", "8", "YWJj"), nil)
	f.fromDesktop(New("end", "8"), nil)
	if !pass(New("size", "800", "600")) {
		t.Fatal("resize refused with the right")
	}
	f.finish()
	mu.Lock()
	defer mu.Unlock()
	var sawRefused, sawLimit, sawDownload bool
	for _, a := range audited {
		sawRefused = sawRefused || a.Outcome == "failure" && a.Reason == "Clipboard is not allowed here"
		sawLimit = sawLimit || strings.HasPrefix(a.Reason, "Over the size limit")
		sawDownload = sawDownload || a.Direction == "download" && a.Outcome == "success" && a.Bytes == 3 && !strings.Contains(a.Name, "/")
	}
	if !sawRefused || !sawLimit || !sawDownload {
		t.Fatalf("audit %+v", audited)
	}
}

// TestErrorRewritten: an error from guacd reaches the browser with a
// fixed text.
func TestErrorRewritten(t *testing.T) {
	f := newFilter(Rights{}, nil)
	out, _, _ := f.fromDesktop(New("error", "Authentication failure for admin:hunter2", "769"), nil)
	if strings.Contains(string(out), "hunter2") || !strings.Contains(string(out), "769") {
		t.Fatalf("error %q", out)
	}
}

// TestRecordable: recordings keep the drawing, images included, never
// clipboard text or files, decided as each chunk is filtered.
func TestRecordable(t *testing.T) {
	s, g := open(t, Rights{Clipboard: true, ClipboardBytes: 1024}, nil)
	s.Write(New("nop").Bytes())
	secret := base64.StdEncoding.EncodeToString([]byte("secret text"))
	go g.conn.Write([]byte(New("img", "3", "14", "0", "image/png", "0", "0").String() + New("blob", "3", "iVBORw0K").String() + New("end", "3").String() +
		New("clipboard", "4", "text/plain").String() + New("blob", "4", secret).String() + New("end", "4").String() + New("sync", "123").String()))
	var shown, kept string
	for !strings.Contains(shown, "4.sync") {
		buf := make([]byte, 64<<10)
		n, err := s.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		shown += string(buf[:n])
		kept += string(s.ForRecording(buf[:n]))
	}
	if !strings.Contains(kept, "3.img") || !strings.Contains(kept, "iVBORw0K") || !strings.Contains(kept, "3.end,1.3;") || !strings.Contains(kept, "4.sync") {
		t.Fatalf("drawing dropped: %q", kept)
	}
	if strings.Contains(kept, "clipboard") || strings.Contains(kept, secret) {
		t.Fatalf("clipboard recorded: %q", kept)
	}
	if !strings.Contains(shown, secret) {
		t.Fatalf("the browser did not get the clipboard: %q", shown)
	}
}

// TestNobodyAttached: a session nobody opens in the browser ends.
func TestNobodyAttached(t *testing.T) {
	s, _ := open(t, Rights{}, nil)
	s.within = 50 * time.Millisecond
	n, err := s.Read(make([]byte, 64))
	if n != 0 || err != io.EOF || s.Reason() == "" {
		t.Fatalf("read %d %v %q", n, err, s.Reason())
	}
}
