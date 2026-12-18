package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/guac"
	"wemanageit/internal/modules/terminals"
)

// TestCheckRelay: the relay listens only on loopback or private addresses
// and takes guacd's connections from one loopback or private address.
func TestCheckRelay(t *testing.T) {
	ok := GatewaySettings{RelayAddress: "127.0.0.1", SourceAddress: "127.0.0.1", Fingerprint: "AB:" + strings.Repeat("cd", 31)}
	if err := checkRelay(&ok); err != nil || ok.SourceAddress != "127.0.0.1" || ok.Fingerprint != "ab"+strings.Repeat("cd", 31) {
		t.Fatalf("loopback refused: %v %+v", err, ok)
	}
	if empty := (GatewaySettings{}); checkRelay(&empty) != nil {
		t.Fatal("empty settings (the gateway's own network) refused")
	}
	for name, in := range map[string]GatewaySettings{
		"public relay":    {RelayAddress: "203.0.113.7"},
		"every address":   {RelayAddress: "0.0.0.0"},
		"name":            {RelayAddress: "core.example.com"},
		"public source":   {SourceAddress: "198.51.100.4"},
		"a network":       {SourceAddress: "10.0.0.0/8"},
		"every network":   {SourceAddress: "0.0.0.0/0"},
		"not an address":  {SourceAddress: "docker"},
		"metadata relay":  {RelayAddress: "169.254.169.254"},
		"link-local from": {SourceAddress: "169.254.10.1"},
		"short pin":       {Fingerprint: "abcd"},
	} {
		if err := checkRelay(&in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestRelayOneShot: the relay joins one connection from guacd's address to
// the agent's jump and takes no other.
func TestRelayOneShot(t *testing.T) {
	desk, far := net.Pipe()
	dialed := make(chan struct{}, 2)
	rl, err := newRelay("127.0.0.1", "127.0.0.1", func(context.Context) (net.Conn, error) {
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

// TestReviewRelayFirstComerWins (from the RA4 review): a process that
// connects to the relay first from another address than guacd's gets
// nothing, and guacd's own connection still reaches the desktop.
func TestReviewRelayFirstComerWins(t *testing.T) {
	desk, far := net.Pipe()
	defer far.Close()
	rl, err := newRelay("127.0.0.1", "127.0.0.2", func(context.Context) (net.Conn, error) { return desk, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer rl.Close()
	host, port := rl.addr()
	attacker, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	attacker.SetReadDeadline(time.Now().Add(time.Second))
	n, _ := attacker.Read(make([]byte, 12))
	attacker.Close()
	if n > 0 {
		t.Fatal("the first comer got the desktop")
	}
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}, Timeout: time.Second}
	g, err := d.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		t.Skipf("this system cannot connect from 127.0.0.2: %v", err)
	}
	defer g.Close()
	go far.Write([]byte("RFB 003.008\n"))
	buf := make([]byte, 12)
	g.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(g, buf); err != nil || string(buf) != "RFB 003.008\n" {
		t.Fatalf("guacd did not reach the desktop: %q %v", buf, err)
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if rl.refused != 1 {
		t.Fatalf("refused %d", rl.refused)
	}
}

// TestRelayCloseDuringJump: a relay closed while the jump to the desktop
// is being made leaves no connection open.
func TestRelayCloseDuringJump(t *testing.T) {
	desk, far := net.Pipe()
	release := make(chan struct{})
	rl, err := newRelay("127.0.0.1", "127.0.0.1", func(context.Context) (net.Conn, error) { <-release; return desk, nil })
	if err != nil {
		t.Fatal(err)
	}
	host, port := rl.addr()
	c, err := net.Dial("tcp", net.JoinHostPort(host, itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	time.Sleep(100 * time.Millisecond)
	rl.Close()
	close(release)
	far.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := far.Read(make([]byte, 1)); err != io.EOF && err != io.ErrClosedPipe {
		t.Fatalf("the desktop side stayed open: %v", err)
	}
}

// TestDesktopParams: what the rights refuse is also switched off in guacd,
// a drive is mapped only with Drive, in a folder of its own that names its
// end, and RDP uses NLA and checks the certificate unless the connection
// says otherwise.
func TestDesktopParams(t *testing.T) {
	rdp := Connection{Protocol: "rdp"}
	p := desktopParams(rdp, guac.Rights{}, "/tmp/wmi-drive-t1-1")
	for _, k := range []string{"disable-copy", "disable-paste", "disable-audio", "disable-download", "disable-upload"} {
		if p[k] != "true" {
			t.Errorf("%s = %q without the right", k, p[k])
		}
	}
	if p["enable-drive"] != "" || p["enable-audio-input"] != "" || p["enable-printing"] != "" || p["resize-method"] != "" {
		t.Fatalf("extras on by default: %v", p)
	}
	if p["security"] != "nla" || p["ignore-cert"] != "" || p["cert-fingerprints"] != "" || p["cert-tofu"] != "" {
		t.Fatalf("security defaults: %v", p)
	}
	p = desktopParams(rdp, guac.Rights{Clipboard: true, FileTransfer: true, Drive: true, Audio: true, Resize: true}, "/tmp/wmi-drive-t1-1")
	if p["disable-copy"] != "" || p["enable-drive"] != "true" || p["drive-path"] != "/tmp/wmi-drive-t1-1" || p["resize-method"] != "display-update" {
		t.Fatalf("rights not given: %v", p)
	}
	fp := "ab" + strings.Repeat(":ab", 31)
	p = desktopParams(Connection{Protocol: "rdp", RDPSecurity: "tls", Certificate: "pin", Fingerprints: []string{fp}}, guac.Rights{}, "")
	if p["security"] != "tls" || p["cert-fingerprints"] != "sha256:"+fp || p["ignore-cert"] != "" {
		t.Fatalf("pinned: %v", p)
	}
	if p := desktopParams(Connection{Protocol: "rdp", Certificate: "ignore"}, guac.Rights{}, ""); p["ignore-cert"] != "true" {
		t.Fatalf("ignore: %v", p)
	}
	if v := desktopParams(Connection{Protocol: "vnc"}, guac.Rights{}, ""); v["enable-sftp"] != "" || v["enable-audio"] != "" || v["security"] != "" {
		t.Fatalf("vnc extras: %v", v)
	}
	now := time.Unix(1000, 0)
	if d := drivePath("t1", 0, now); d != "/tmp/wmi-drive-t1-"+strconv.FormatInt(now.Add(driveLongest+time.Minute).Unix(), 10) {
		t.Fatalf("drive %s", d)
	}
	if d := drivePath("t1", time.Hour, now); !strings.HasSuffix(d, "-"+strconv.FormatInt(now.Add(61*time.Minute).Unix(), 10)) {
		t.Fatalf("drive %s", d)
	}
}

// TestRDPSecurity: connections default to NLA and checking the
// certificate; pinning needs a fingerprint; other protocols take none.
func TestRDPSecurity(t *testing.T) {
	in := ConnectionInput{Protocol: "rdp"}
	if err := checkRDPSecurity(&in); err != nil || in.RDPSecurity != "nla" || in.Certificate != "verify" {
		t.Fatalf("defaults %v %+v", err, in)
	}
	for _, bad := range []ConnectionInput{
		{Protocol: "rdp", RDPSecurity: "any"},
		{Protocol: "rdp", RDPSecurity: "rdp"},
		{Protocol: "rdp", Certificate: "pin"},
		{Protocol: "rdp", Certificate: "pin", Fingerprints: []string{"xyz"}},
		{Protocol: "rdp", Certificate: "trust"},
		{Protocol: "vnc", Certificate: "ignore"},
	} {
		if err := checkRDPSecurity(&bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	in = ConnectionInput{Protocol: "rdp", Certificate: "pin", Fingerprints: []string{"SHA256:" + strings.Repeat("AB", 32)}}
	if err := checkRDPSecurity(&in); err != nil || in.Fingerprints[0] != "ab"+strings.Repeat(":ab", 31) {
		t.Fatalf("pin %v %+v", err, in)
	}
}

// TestRDPCertificate: Core reads a desktop's certificate the way an RDP
// client starts, for trust on first use.
func TestRDPCertificate(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "desk.example.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	a, b := net.Pipe()
	go func() {
		req := make([]byte, 19)
		if _, err := io.ReadFull(b, req); err != nil {
			return
		}
		b.Write([]byte{0x03, 0x00, 0x00, 0x13, 0x0e, 0xd0, 0x00, 0x00, 0x12, 0x34, 0x00, 0x02, 0x00, 0x08, 0x00, 0x01, 0x00, 0x00, 0x00})
		s := tls.Server(b, &tls.Config{Certificates: []tls.Certificate{cert}})
		s.Handshake()
		s.Close()
	}()
	fp, err := rdpCertificate(context.Background(), a)
	sum := sha256.Sum256(cert.Certificate[0])
	if err != nil || fp != fingerprintOf(sum[:]) {
		t.Fatalf("fingerprint %q %v", fp, err)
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
