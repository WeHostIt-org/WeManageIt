package guac

import (
	"context"
	"encoding/base64"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests began as the RA4 security review's proofs; each now asserts
// the fix.

type auditLog struct {
	mu   sync.Mutex
	list []Transfer
}

func (a *auditLog) add(x Transfer) { a.mu.Lock(); a.list = append(a.list, x); a.mu.Unlock() }
func (a *auditLog) all() []Transfer {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Transfer(nil), a.list...)
}

// An img stream's blobs and end reach the browser and the recording.
func TestReviewImgBlobDropped(t *testing.T) {
	f := newFilter(Rights{}, nil)
	for _, ins := range []Instruction{New("img", "3", "14", "0", "image/png", "0", "0"), New("blob", "3", "iVBORw0KGgo="), New("end", "3")} {
		out, rec, _ := f.fromDesktop(ins, ins.Bytes())
		if string(out) != ins.String() || string(rec) != ins.String() {
			t.Fatalf("%s: out %q rec %q", ins.Opcode, out, rec)
		}
	}
	// After end the index is free: a blob for it is dropped.
	if out, _, _ := f.fromDesktop(New("blob", "3", "AAAA"), nil); out != nil {
		t.Fatal("a blob for an ended img stream passed")
	}
}

// A Core-level test with a fake guacd: img, blob and end go through the
// real session and filter to what the page reads.
func TestImgThroughSession(t *testing.T) {
	s, g := open(t, Rights{}, nil)
	s.Write(New("nop").Bytes())
	want := New("img", "7", "14", "0", "image/png", "10", "20").String() + New("blob", "7", "iVBORw0KGgo=").String() + New("end", "7").String()
	go g.conn.Write([]byte(want + New("sync", "5").String()))
	var got string
	for !strings.Contains(got, "4.sync") {
		buf := make([]byte, 64<<10)
		n, err := s.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got += string(buf[:n])
	}
	if !strings.HasPrefix(got, want) {
		t.Fatalf("page read %q", got)
	}
}

// guacd reuses an index while a stream on it is still open: the stale one
// is replaced, a transfer cut short that way is audited, and the new img
// stream's blobs pass.
func TestStaleIndexReset(t *testing.T) {
	var a auditLog
	f := newFilter(Rights{FileTransfer: true, TransferBytes: 1 << 20}, a.add)
	f.fromDesktop(New("file", "5", "application/octet-stream", "a.txt"), nil)
	f.fromDesktop(New("img", "5", "14", "0", "image/png", "0", "0"), nil)
	blob := New("blob", "5", "AAAA")
	if out, rec, _ := f.fromDesktop(blob, blob.Bytes()); out == nil || rec == nil {
		t.Fatal("img blob on a reused index dropped")
	}
	f.finish()
	cut := false
	for _, x := range a.all() {
		cut = cut || x.Name == "a.txt" && x.Outcome == "failure" && strings.Contains(x.Reason, "reused")
	}
	if !cut {
		t.Fatalf("audit %+v", a.all())
	}
}

// Clipboard text from the desktop never reaches the recording, also when
// its blobs and end arrive in a later chunk than the opener.
func TestReviewClipboardLeaksIntoRecording(t *testing.T) {
	s, g := open(t, Rights{Clipboard: true, ClipboardBytes: 1 << 20}, nil)
	s.Write(New("nop").Bytes())
	secret := base64.StdEncoding.EncodeToString([]byte("P@ssw0rd-from-clipboard"))
	read := func() (string, string) {
		buf := make([]byte, 64<<10)
		n, err := s.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		return string(buf[:n]), string(s.ForRecording(buf[:n]))
	}
	go g.conn.Write([]byte(New("clipboard", "5", "text/plain").String() + New("blob", "5", "YWJj").String()))
	c, r := read()
	for !strings.Contains(c, "YWJj") {
		cc, rr := read()
		c, r = c+cc, r+rr
	}
	time.Sleep(20 * time.Millisecond)
	go g.conn.Write([]byte(New("blob", "5", secret).String() + New("end", "5").String() + New("sync", "1").String()))
	for !strings.Contains(c, "4.sync") {
		cc, rr := read()
		c, r = c+cc, r+rr
	}
	if strings.Contains(r, secret) || strings.Contains(r, "YWJj") || strings.Contains(r, "clipboard") {
		t.Fatalf("clipboard in the recording: %q", r)
	}
	if !strings.Contains(c, secret) {
		t.Fatalf("the browser did not get the clipboard: %q", c)
	}
}

// An upload is audited when it opens, and as cut short when the session
// ends before it does; Close waits for the entries.
func TestReviewUploadWithoutEndUnaudited(t *testing.T) {
	var a auditLog
	f := newFilter(Rights{FileTransfer: true, TransferBytes: 1 << 20, Drive: true}, a.add)
	open := New("file", "1", "application/octet-stream", "payload.exe")
	f.fromBrowser(open, open.Bytes())
	blob := New("blob", "1", base64.StdEncoding.EncodeToString([]byte("MZ....")))
	f.fromBrowser(blob, blob.Bytes())
	f.finish()
	var started, cut bool
	for _, x := range a.all() {
		started = started || x.Name == "payload.exe" && x.Outcome == "started"
		cut = cut || x.Name == "payload.exe" && x.Outcome == "failure" && x.Bytes == 6
	}
	if !started || !cut {
		t.Fatalf("audit %+v", a.all())
	}
}

// Session.Close flushes the audit of open transfers before it returns.
func TestCloseFlushesAudit(t *testing.T) {
	var a auditLog
	s, _ := open(t, Rights{Clipboard: true, ClipboardBytes: 64}, a.add)
	s.Write(New("clipboard", "2", "text/plain").Bytes())
	s.Close()
	got := a.all()
	if len(got) != 2 || got[0].Outcome != "started" || got[1].Outcome != "failure" {
		t.Fatalf("audit %+v", got)
	}
}

// An upload over the limit is aborted: guacd is never told it ended.
func TestOverLimitUploadAborted(t *testing.T) {
	var a auditLog
	f := newFilter(Rights{FileTransfer: true, TransferBytes: 4}, a.add)
	open := New("file", "1", "application/octet-stream", "big.bin")
	f.fromBrowser(open, open.Bytes())
	blob := New("blob", "1", base64.StdEncoding.EncodeToString([]byte("123456")))
	out, reply := f.fromBrowser(blob, blob.Bytes())
	if out != nil || !strings.Contains(string(reply), "781") {
		t.Fatalf("out %q reply %q", out, reply)
	}
	if out, _ := f.fromBrowser(New("end", "1"), New("end", "1").Bytes()); out != nil {
		t.Fatalf("end of an aborted upload reached guacd: %q", out)
	}
	f.finish()
	stopped := false
	for _, x := range a.all() {
		stopped = stopped || x.Outcome == "failure" && strings.Contains(x.Reason, "stopped")
		if x.Outcome == "success" {
			t.Fatalf("aborted upload audited as success: %+v", x)
		}
	}
	if !stopped {
		t.Fatalf("audit %+v", a.all())
	}
}

// Stream indexes are canonical decimals 0 to 63, both ways, and a second
// opener for an open index is refused.
func TestReviewStreamIndexNotCanonical(t *testing.T) {
	f := newFilter(Rights{Clipboard: true, ClipboardBytes: 8}, nil)
	n := 0
	for _, idx := range []string{"1", "01", "001", "0001", "64", "-1", "+1", " 1"} {
		o := New("clipboard", idx, "text/plain")
		if out, _ := f.fromBrowser(o, o.Bytes()); out != nil {
			b := New("blob", idx, base64.StdEncoding.EncodeToString([]byte("12345678")))
			if out, _ := f.fromBrowser(b, b.Bytes()); out != nil {
				n += 8
			}
		}
	}
	if n != 8 {
		t.Fatalf("bytes passed across aliases of stream 1: %d", n)
	}
	o := New("clipboard", "1", "text/plain")
	if out, reply := f.fromBrowser(o, o.Bytes()); out != nil || !strings.Contains(string(reply), "768") {
		t.Fatalf("second opener: %q %q", out, reply)
	}
	for _, idx := range []string{"01", "64"} {
		ins := New("img", idx, "14", "0", "image/png", "0", "0")
		if out, _, _ := f.fromDesktop(ins, ins.Bytes()); out != nil {
			t.Fatalf("guacd index %q passed", idx)
		}
	}
	if _, ok := streamIndex("63"); !ok {
		t.Fatal("63 refused")
	}
}

// Writes from several goroutines reach guacd whole.
func TestWriteSerialised(t *testing.T) {
	s, g := open(t, Rights{}, nil)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				s.Write(New("key", "65", "1").Bytes())
			}
		}()
	}
	wg.Wait()
	deadline := time.Now().Add(2 * time.Second)
	for len(g.sent("key")) < 400 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := len(g.sent("key")); n != 400 || s.Reason() != "" {
		t.Fatalf("guacd got %d keys, reason %q", n, s.Reason())
	}
}

// Open has a deadline of its own when the caller sets none.
func TestOpenDeadline(t *testing.T) {
	old := openTimeout
	openTimeout = 100 * time.Millisecond
	defer func() { openTimeout = old }()
	a, b := net.Pipe()
	defer b.Close()
	go func() {
		buf := make([]byte, 1024)
		for {
			if _, err := b.Read(buf); err != nil {
				return
			}
		}
	}()
	start := time.Now()
	_, err := Open(context.Background(), a, Config{Protocol: "rdp"})
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("open %v after %s", err, time.Since(start))
	}
}

// A refusal reaches the browser while guacd sends nothing.
func TestReplyWhileDesktopQuiet(t *testing.T) {
	s, _ := open(t, Rights{}, nil)
	s.Write([]byte(New("nop").String() + New("clipboard", "1", "text/plain").String()))
	got := make(chan string, 1)
	go func() {
		buf := make([]byte, 64<<10)
		n, _ := s.Read(buf)
		got <- string(buf[:n])
	}()
	select {
	case out := <-got:
		if !strings.Contains(out, "Clipboard is not allowed") {
			t.Fatalf("read %q", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the refusal waited for guacd")
	}
}
