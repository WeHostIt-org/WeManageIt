package guac

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixturePath is what the browser test (web/tests/remote-graphical.mjs)
// draws: a desktop's output after Core's filter.
var fixturePath = filepath.Join("..", "..", "web", "tests", "fixtures", "guac-desktop.txt")

// TestBrowserFixture runs a desktop's output (a drawn image, clipboard
// text, a file, a credential prompt and a stream index reused while still
// open) through Core's session and filter, and checks it against the file
// the browser test draws, so that test shows what Core lets through.
// WMI_UPDATE_FIXTURES=1 writes the file.
func TestBrowserFixture(t *testing.T) {
	s, g := open(t, Rights{Clipboard: true, ClipboardBytes: 1 << 10, FileTransfer: true, TransferBytes: 1 << 20}, nil)
	s.Write(New("nop").Bytes())
	// The drawn image is a saved PNG (1024x640, one colour), not encoded
	// here: image/png's output changes between Go releases, and the
	// fixture holds its bytes.
	pic, err := os.ReadFile(filepath.Join("testdata", "desktop.png"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(pic)); err != nil || cfg.Width != 1024 || cfg.Height != 640 {
		t.Fatalf("testdata/desktop.png: %+v %v", cfg, err)
	}
	b64 := base64.StdEncoding.EncodeToString(pic)
	var desk strings.Builder
	desk.WriteString(New("size", "0", "1024", "640").String())
	desk.WriteString(New("img", "1", "14", "0", "image/png", "0", "0").String())
	for len(b64) > 0 {
		n := min(len(b64), 8192)
		desk.WriteString(New("blob", "1", b64[:n]).String())
		b64 = b64[n:]
	}
	desk.WriteString(New("end", "1").String())
	desk.WriteString(New("required", "password").String())
	desk.WriteString(New("clipboard", "2", "text/plain").String() + New("blob", "2", base64.StdEncoding.EncodeToString([]byte("hello from the desktop"))).String() + New("end", "2").String())
	desk.WriteString(New("file", "3", "application/octet-stream", "../report.txt").String() + New("blob", "3", base64.StdEncoding.EncodeToString([]byte("report line 1\n"))).String())
	// Index 3 reused before its end: the stale file is dropped.
	desk.WriteString(New("file", "3", "application/octet-stream", "report.txt").String() + New("blob", "3", base64.StdEncoding.EncodeToString([]byte("report line 1\n"))).String() + New("end", "3").String())
	desk.WriteString(New("pipe", "4", "text/plain", "x").String())
	desk.WriteString(New("sync", "1000").String())
	go g.conn.Write([]byte(desk.String()))
	var got strings.Builder
	for !strings.Contains(got.String(), "4.sync,4.1000;") {
		p := make([]byte, 64<<10)
		n, err := s.Read(p)
		if err != nil {
			t.Fatal(err)
		}
		got.Write(p[:n])
	}
	out := got.String()
	if strings.Contains(out, "required") || strings.Contains(out, "pipe") || !strings.Contains(out, "3.img") || strings.Contains(out, "../report") {
		t.Fatalf("filter output %q", out[:min(len(out), 400)])
	}
	if os.Getenv("WMI_UPDATE_FIXTURES") == "1" {
		if err := os.MkdirAll(filepath.Dir(fixturePath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fixturePath, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("%v: run with WMI_UPDATE_FIXTURES=1", err)
	}
	if string(want) != out {
		t.Fatal("web/tests/fixtures/guac-desktop.txt is not what Core's filter gives now: run with WMI_UPDATE_FIXTURES=1")
	}
}
