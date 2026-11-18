package fileconnector

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	nfsc "github.com/willscott/go-nfs-client/nfs"
	"github.com/willscott/go-nfs-client/nfs/rpc"
)

func TestChecks(t *testing.T) {
	for _, a := range []string{"10.1.2.3", "172.20.0.1", "192.168.1.1", "fd00::1"} {
		if !Private(netip.MustParseAddr(a)) {
			t.Errorf("%s not private", a)
		}
	}
	for _, a := range []string{"0.0.0.0", "::", "127.0.0.1", "8.8.8.8", "100.64.0.1", "169.254.1.1", "fe80::1", "2001:db8::1", "224.0.0.1"} {
		if Private(netip.MustParseAddr(a)) {
			t.Errorf("%s private", a)
		}
	}
	for p, want := range map[string]bool{"10.0.0.0/8": true, "10.20.0.0/22": true, "172.16.0.0/12": true, "172.0.0.0/8": false, "0.0.0.0/0": false, "192.168.0.0/15": false, "fd12::/64": true, "::/0": false, "100.64.0.0/10": false} {
		if PrivatePrefix(netip.MustParsePrefix(p)) != want {
			t.Errorf("%s: want %v", p, want)
		}
	}
	good := Spec{Protocol: "nfs", Listen: []string{"10.0.0.5:2049"}, AllowCIDRs: []string{"10.0.0.0/24"}}
	if _, _, err := Check(good, nil); !errors.Is(err, ErrOptionMissing) {
		t.Fatalf("option: %v", err)
	}
	if _, _, err := Check(good, []string{"nfs"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Spec{
		{Protocol: "smb", Listen: good.Listen, AllowCIDRs: good.AllowCIDRs},
		{Protocol: "nfs", Listen: []string{"0.0.0.0:2049"}, AllowCIDRs: good.AllowCIDRs},
		{Protocol: "nfs", Listen: []string{"81.2.69.142:2049"}, AllowCIDRs: good.AllowCIDRs},
		{Protocol: "nfs", Listen: []string{":2049"}, AllowCIDRs: good.AllowCIDRs},
		{Protocol: "nfs", Listen: good.Listen, AllowCIDRs: []string{"0.0.0.0/0"}},
		{Protocol: "nfs", Listen: good.Listen},
		{Protocol: "nfs", AllowCIDRs: good.AllowCIDRs},
	} {
		if _, _, err := Check(bad, []string{"nfs", "smb"}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, err := Enabled("smb"); err == nil {
		t.Error("smb enabled")
	}
	if e, err := Enabled(" NFS "); err != nil || len(e) != 1 {
		t.Errorf("%v %v", e, err)
	}
}

// memServer is Core's side for the test: an in-memory SFTP tree.
func memServer(t *testing.T) io.ReadWriteCloser {
	a, b := net.Pipe()
	h := sftp.InMemHandler()
	srv := sftp.NewRequestServer(b, h)
	go srv.Serve()
	t.Cleanup(func() { srv.Close() })
	// Seed through a client of its own.
	c1, c2 := net.Pipe()
	seed := sftp.NewRequestServer(c2, h)
	go seed.Serve()
	cl, err := sftp.NewClientPipe(c1, c1)
	if err != nil {
		t.Fatal(err)
	}
	cl.Mkdir("/reports")
	f, _ := cl.Create("/reports/q3.txt")
	f.Write([]byte(strings.Repeat("quarterly ", 20000)))
	f.Close()
	cl.Close()
	return a
}

func freeLoopback(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func TestNFSConnector(t *testing.T) {
	testLoopback = true
	defer func() { testLoopback = false }()
	addr := freeLoopback(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Spec{Protocol: "nfs", Listen: []string{addr}, AllowCIDRs: []string{"127.0.0.0/8"}, UID: 1500, GID: 1500}, []string{"nfs"}, memServer(t))
	}()
	var c *rpc.Client
	var err error
	for i := 0; i < 50; i++ {
		if c, err = rpc.DialTCP("tcp", addr, false); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var mounter nfsc.Mount
	mounter.Client = c
	target, err := mounter.Mount("/", rpc.AuthNull)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := target.ReadDirPlus("/reports")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !strings.Contains(strings.Join(names, ","), "q3.txt") {
		t.Fatalf("listing %v", names)
	}
	attr, err := target.Getattr("/reports/q3.txt")
	if err != nil || attr.UID != 1500 || attr.Mode()&0o222 != 0 {
		t.Fatalf("attr %+v %v", attr, err)
	}
	f, err := target.Open("/reports/q3.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil || len(data) != 200000 || !strings.HasPrefix(string(data), "quarterly quarterly") {
		t.Fatalf("read %d %v", len(data), err)
	}
	// Read-only: every change is refused.
	if _, err := target.Create("/reports/new.txt", 0o644); err == nil {
		t.Fatal("create allowed")
	}
	if err := target.Remove("/reports/q3.txt"); err == nil {
		t.Fatal("remove allowed")
	}
	if _, err := target.Mkdir("/x", 0o755); err == nil {
		t.Fatal("mkdir allowed")
	}
	if _, _, err := target.Lookup("/../../etc/passwd"); err == nil {
		t.Fatal("escaped")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}
	if _, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		t.Fatal("still listening")
	}
}

// A client outside the allowed networks is closed before a byte is read.
func TestNFSConnectorAllowlist(t *testing.T) {
	testLoopback = true
	defer func() { testLoopback = false }()
	addr := freeLoopback(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Run(ctx, Spec{Protocol: "nfs", Listen: []string{addr}, AllowCIDRs: []string{"10.0.0.0/8"}}, []string{"nfs"}, memServer(t))
	var conn net.Conn
	var err error
	for i := 0; i < 50; i++ {
		if conn, err = net.Dial("tcp", addr); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, errors.ErrUnsupported) {
		t.Fatal("not closed")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatal("connection held open")
	}
}

// Core going away stops the connector.
func TestNFSConnectorCoreGone(t *testing.T) {
	testLoopback = true
	defer func() { testLoopback = false }()
	addr := freeLoopback(t)
	a, b := net.Pipe()
	srv := sftp.NewRequestServer(b, sftp.InMemHandler())
	go srv.Serve()
	done := make(chan error, 1)
	go func() {
		done <- Run(context.Background(), Spec{Protocol: "nfs", Listen: []string{addr}, AllowCIDRs: []string{"127.0.0.0/8"}}, []string{"nfs"}, a)
	}()
	time.Sleep(300 * time.Millisecond)
	srv.Close()
	b.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop when Core went away")
	}
}
