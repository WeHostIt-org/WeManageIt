package remote

import (
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/guac"
	"wemanageit/internal/modules/terminals"
)

// TestCheckRelay: the relay listens only on loopback or private addresses
// and takes guacd's connections only from a narrow private network.
func TestCheckRelay(t *testing.T) {
	ok := GatewaySettings{RelayAddress: "127.0.0.1", SourceNetwork: "127.0.0.1"}
	if err := checkRelay(&ok); err != nil || ok.SourceNetwork != "127.0.0.1/32" {
		t.Fatalf("loopback refused: %v %+v", err, ok)
	}
	for name, in := range map[string]GatewaySettings{
		"public relay":    {RelayAddress: "203.0.113.7", SourceNetwork: "127.0.0.1/32"},
		"every address":   {RelayAddress: "0.0.0.0", SourceNetwork: "127.0.0.1/32"},
		"name":            {RelayAddress: "core.example.com", SourceNetwork: "127.0.0.1/32"},
		"public network":  {RelayAddress: "127.0.0.1", SourceNetwork: "198.51.100.0/24"},
		"too wide":        {RelayAddress: "127.0.0.1", SourceNetwork: "10.0.0.0/7"},
		"every network":   {RelayAddress: "127.0.0.1", SourceNetwork: "0.0.0.0/0"},
		"not a network":   {RelayAddress: "127.0.0.1", SourceNetwork: "docker"},
		"metadata relay":  {RelayAddress: "169.254.169.254", SourceNetwork: "127.0.0.1/32"},
		"link-local from": {RelayAddress: "127.0.0.1", SourceNetwork: "169.254.0.0/16"},
	} {
		if err := checkRelay(&in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestRelayOneShot: the relay joins one connection from the gateway's
// network to the agent's jump, refuses others and closes after.
func TestRelayOneShot(t *testing.T) {
	desk, far := net.Pipe()
	dialed := make(chan struct{}, 2)
	rl, err := newRelay(GatewaySettings{RelayAddress: "127.0.0.1", SourceNetwork: "127.0.0.1/32"}, func(context.Context) (net.Conn, error) {
		dialed <- struct{}{}
		return desk, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rl.Close()
	host, port := rl.addr()
	c, err := net.Dial("tcp", net.JoinHostPort(host, itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go c.Write([]byte("hello"))
	buf := make([]byte, 5)
	far.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(far, buf); err != nil || string(buf) != "hello" {
		t.Fatalf("relay did not join: %q %v", buf, err)
	}
	// A second connection is never accepted.
	if c2, err := net.DialTimeout("tcp", net.JoinHostPort(host, itoa(port)), time.Second); err == nil {
		c2.SetReadDeadline(time.Now().Add(time.Second))
		if n, _ := c2.Read(make([]byte, 1)); n > 0 {
			t.Fatal("a second connection got through")
		}
		c2.Close()
	}
	if len(dialed) != 1 {
		t.Fatalf("dialed %d times", len(dialed))
	}
}

// TestRelayRefusesOutsiders: a connection from outside the network is
// closed without reaching the desktop.
func TestRelayRefusesOutsiders(t *testing.T) {
	called := false
	rl, err := newRelay(GatewaySettings{RelayAddress: "127.0.0.1", SourceNetwork: "10.9.0.0/16"}, func(context.Context) (net.Conn, error) {
		called = true
		return nil, io.EOF
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rl.Close()
	host, port := rl.addr()
	c, err := net.Dial("tcp", net.JoinHostPort(host, itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, rerr := c.Read(make([]byte, 1))
	c.Close()
	if rerr == nil || called {
		t.Fatalf("outsider reached the desktop: %v %v", rerr, called)
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if rl.refused != 1 {
		t.Fatalf("refused %d", rl.refused)
	}
}

// TestDesktopParams: what the rights refuse is also switched off in guacd,
// and a drive is mapped only with Drive.
func TestDesktopParams(t *testing.T) {
	p := desktopParams("rdp", guac.Rights{}, "t1")
	for _, k := range []string{"disable-copy", "disable-paste", "disable-audio", "disable-download", "disable-upload"} {
		if p[k] != "true" {
			t.Errorf("%s = %q without the right", k, p[k])
		}
	}
	if p["enable-drive"] != "" || p["enable-audio-input"] != "" || p["enable-printing"] != "" || p["resize-method"] != "" {
		t.Fatalf("extras on by default: %v", p)
	}
	p = desktopParams("rdp", guac.Rights{Clipboard: true, FileTransfer: true, Drive: true, Audio: true, Resize: true}, "t1")
	if p["disable-copy"] != "" || p["enable-drive"] != "true" || !strings.HasPrefix(p["drive-path"], "/tmp/wmi-drive-") || p["resize-method"] != "display-update" {
		t.Fatalf("rights not given: %v", p)
	}
	if v := desktopParams("vnc", guac.Rights{}, "t1"); v["enable-sftp"] != "" || v["enable-audio"] != "" {
		t.Fatalf("vnc extras: %v", v)
	}
}

// TestGraphicalRights: audio and a drive need every policy that applies to
// allow them, a drive needs file transfer, and one fixed size wins.
func TestGraphicalRights(t *testing.T) {
	c := Connection{ID: "c1", Protocol: "rdp"}
	who := []string{"user:u1"}
	a := Policy{Name: "a", Enabled: true, Principals: who, Audio: true, Drive: true, FileTransfer: true, TransferMB: 5}
	b := Policy{Name: "b", Enabled: true, Principals: who, Audio: false, Drive: true, FileTransfer: true, TransferMB: 9, FixedSize: true}
	got := combine([]Policy{a, b}, who, c, nil, time.Now())
	if got.Audio || !got.Drive || !got.FixedSize || got.TransferMB != 5 {
		t.Fatalf("combined %+v", got)
	}
	a.FileTransfer, a.TransferMB = false, 0
	if got := combine([]Policy{a}, who, c, nil, time.Now()); got.Drive {
		t.Fatal("a drive without file transfer")
	}
	if got := combine(nil, who, c, nil, time.Now()); got.Audio || got.Drive || got.Clipboard || got.FixedSize {
		t.Fatalf("defaults %+v", got)
	}
	tg := target(c, verdict{Controls: Controls{Clipboard: true, ClipboardKB: 4, FixedSize: true}})
	if !tg.Clipboard || tg.ClipboardKB != 4 || tg.Resize {
		t.Fatalf("target %+v", tg)
	}
	if !terminals.Graphical("rdp") || !terminals.Graphical("vnc") || terminals.Graphical("ssh") || !Launchable("vnc") {
		t.Fatal("graphical protocols")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
