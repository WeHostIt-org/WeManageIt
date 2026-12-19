package guac

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// TestJoinReadOnly: a watcher joins the owner's connection by its ID with
// guacd's read-only argument set and no Credential, sees the drawing, and
// reaches guacd only with frame acknowledgements: keys, the mouse, size,
// clipboard and files are dropped.
func TestJoinReadOnly(t *testing.T) {
	owner, _ := open(t, Rights{Clipboard: true, ClipboardBytes: 1 << 10, FileTransfer: true, TransferBytes: 1 << 20, Resize: true}, nil)
	if owner.ID != "$abc" {
		t.Fatalf("owner's connection ID %q", owner.ID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := Join(ctx, nil, JoinConfig{ID: "rdp"}); err == nil {
		t.Fatal("joined a protocol name")
	}
	// A gateway without read-only is never joined.
	{
		a, b := net.Pipe()
		g := &fakeGuacd{conn: b}
		go g.serve(t, []string{"VERSION_1_5_0", "hostname", "password"}, New("ready", "$abc"))
		if _, err := Join(ctx, a, JoinConfig{ID: "$abc", AttachWithin: 2 * time.Second}); err == nil || !strings.Contains(err.Error(), "read only") {
			t.Fatalf("joined without read-only: %v", err)
		}
		if len(g.sent("connect")) != 0 {
			t.Fatal("connected without read-only")
		}
		a.Close()
	}
	a, b := net.Pipe()
	g := &fakeGuacd{conn: b}
	go g.serve(t, []string{"VERSION_1_5_0", "hostname", "username", "password", "read-only"}, New("ready", "$abc"))
	w, err := Join(ctx, a, JoinConfig{ID: owner.ID, AttachWithin: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if s := g.sent("select"); len(s) != 1 || s[0].Args[0] != "$abc" {
		t.Fatalf("select %+v", s)
	}
	if c := g.sent("connect"); len(c) != 1 || strings.Join(c[0].Args, "|") != "VERSION_1_5_0||||true" {
		t.Fatalf("connect %+v", c)
	}
	if a := g.sent("audio"); len(a) != 1 || len(a[0].Args) != 0 {
		t.Fatalf("audio %+v", a)
	}
	for _, in := range []Instruction{New("nop"), New("key", "65", "1"), New("mouse", "1", "1", "1"), New("size", "1024", "768", "96"),
		New("clipboard", "1", "text/plain"), New("file", "2", "application/octet-stream", "x"), New("sync", "42"), New("disconnect")} {
		if _, err := w.Write(in.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(g.sent("disconnect")) == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	for _, op := range []string{"key", "mouse", "clipboard", "file"} {
		if len(g.sent(op)) != 0 {
			t.Fatalf("%s reached guacd", op)
		}
	}
	if len(g.sent("size")) != 1 || len(g.sent("sync")) != 1 || len(g.sent("disconnect")) != 1 {
		t.Fatalf("size %d sync %d disconnect %d", len(g.sent("size")), len(g.sent("sync")), len(g.sent("disconnect")))
	}
	go g.conn.Write([]byte(New("rect", "0", "0", "0", "10", "10").String() + New("sync", "7").String()))
	p := make([]byte, 64<<10)
	n, err := w.Read(p)
	if err != nil || !strings.Contains(string(p[:n]), "4.rect") {
		t.Fatalf("watcher read %q %v", p[:n], err)
	}
}
