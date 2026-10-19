//go:build !probe_lean

package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeA2S answers Source engine queries (info, players, rules) on UDP.
func fakeA2S(t *testing.T) int {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	h := []byte{0xff, 0xff, 0xff, 0xff}
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			d := buf[:n]
			if n < 5 || !bytes.Equal(d[:4], h) {
				continue
			}
			var r []byte
			switch d[4] {
			case 'T':
				r = append(append([]byte{}, h...), 'I', 0x11)
				r = append(r, "Fake Server\x00de_dust2\x00cstrike\x00CS\x00"...)
				r = binary.LittleEndian.AppendUint16(r, 240)
				r = append(r, 3, 24, 0, 'd', 'l', 0, 0)
				r = append(r, "1.0\x00\x00"...)
			case 'U', 'V':
				switch {
				case n < 9 || bytes.Equal(d[5:9], h):
					r = append(append([]byte{}, h...), 'A', 1, 2, 3, 4)
				case d[4] == 'U':
					r = append(append([]byte{}, h...), 'D', 0)
				default:
					r = append(append([]byte{}, h...), 'E', 0, 0)
				}
			default:
				continue
			}
			pc.WriteTo(r, addr)
		}
	}()
	return pc.LocalAddr().(*net.UDPAddr).Port
}

func TestGameDig(t *testing.T) {
	deno := os.Getenv("DENO_BIN")
	if deno == "" {
		t.Skip("DENO_BIN is not set")
	}
	port := fakeA2S(t)
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	quiet := silent.LocalAddr().(*net.UDPAddr).Port
	tests := []struct {
		name string
		spec Spec
		up   bool
		msg  string
	}{
		{"given port", Spec{Hostname: "127.0.0.1", Port: port, GamedigGivenPortOnly: true}, true, "Fake Server, map de_dust2, 3/24 players"},
		{"any port", Spec{Hostname: "127.0.0.1", Port: port}, true, "Fake Server, map de_dust2, 3/24 players"},
		{"host name", Spec{Hostname: "localhost", Port: port, GamedigGivenPortOnly: true}, true, "Fake Server, map de_dust2, 3/24 players"},
		{"no answer", Spec{Hostname: "127.0.0.1", Port: quiet, GamedigGivenPortOnly: true, TimeoutMs: 4000}, false, "Timed out"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.spec
			s.Type, s.Game = "gamedig", "css"
			if err := Validate(&s); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			r := Run(context.Background(), &s, &Env{Deno: deno})
			if r.Up != tt.up || !strings.Contains(r.Message, tt.msg) {
				t.Fatalf("got up=%v %q, want up=%v containing %q", r.Up, r.Message, tt.up, tt.msg)
			}
		})
	}
}

func TestGameDigSettings(t *testing.T) {
	r := Run(context.Background(), &Spec{Type: "gamedig", Game: "css", Hostname: "127.0.0.1"}, &Env{})
	if r.Up || r.Message != "GameDig needs Deno on this server" {
		t.Fatalf("without Deno: up=%v %q", r.Up, r.Message)
	}
	for _, s := range []Spec{
		{Type: "gamedig", Hostname: "x"},
		{Type: "gamedig", Game: "css"},
		{Type: "gamedig", Game: "css --allow-all", Hostname: "x"},
		{Type: "gamedig", Game: "css", Hostname: "a,b"},
		{Type: "gamedig", Game: "css", Hostname: "-x"},
	} {
		if Validate(&s) == nil {
			t.Fatalf("Validate(%+v) passed", s)
		}
	}
	allow := []struct {
		host  string
		ips   []string
		port  int
		given bool
		want  string
	}{
		{"10.0.0.1", []string{"10.0.0.1"}, 27015, true, "0.0.0.0:0,10.0.0.1:27015"},
		{"10.0.0.1", []string{"10.0.0.1"}, 27015, false, "0.0.0.0:0,10.0.0.1"},
		{"mc.example.com", []string{"10.0.0.1", "2001:db8::1"}, 25565, true, "0.0.0.0:0,mc.example.com,10.0.0.1:25565,[2001:db8::1]:25565"},
	}
	for _, a := range allow {
		if got := gamedigAllowNet(a.host, a.ips, a.port, a.given); got != a.want {
			t.Fatalf("gamedigAllowNet(%q, %v, %d, %v) = %q, want %q", a.host, a.ips, a.port, a.given, got, a.want)
		}
	}
	if len(gamedigBundle) > 4<<20 {
		t.Fatalf("bundle is %d bytes", len(gamedigBundle))
	}
}

// TestGameDigModule rewrites the bundle when a temp cleaner removed it.
func TestGameDigModule(t *testing.T) {
	p, err := gamedigModule(&Env{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(p)); err != nil {
		t.Fatal(err)
	}
	p2, err := gamedigModule(&Env{})
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(p2); err != nil || fi.Size() == 0 {
		t.Fatalf("bundle not rewritten: %v", err)
	}
}

// TestGameDigEnv passes Deno only the variables it needs.
func TestGameDigEnv(t *testing.T) {
	t.Setenv("WEMANAGEIT_SECRET_TEST", "hunter2")
	t.Setenv("DENO_DIR", "/tmp/deno-cache")
	env := gamedigEnv()
	for _, kv := range env {
		if strings.HasPrefix(kv, "WEMANAGEIT_SECRET_TEST=") {
			t.Fatalf("secret passed to Deno: %v", env)
		}
	}
	for _, want := range []string{"DENO_DIR=/tmp/deno-cache", "NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1"} {
		if !slices.Contains(env, want) {
			t.Fatalf("env %v lacks %s", env, want)
		}
	}
}

// TestGameDigSlots fails a check that cannot get a slot in time.
func TestGameDigSlots(t *testing.T) {
	n := cap(gamedigSlots)
	if n < 4 {
		t.Fatalf("%d slots, want at least 4", n)
	}
	for range n {
		gamedigSlots <- struct{}{}
	}
	defer func() {
		for range n {
			<-gamedigSlots
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	s := Spec{Type: "gamedig", Game: "css", Hostname: "127.0.0.1", Port: 27015}
	r := checkGameDig(ctx, &s, &Env{Deno: "deno-not-run"})
	if r.Up || r.Message != "timed out waiting for a free GameDig slot" {
		t.Fatalf("got up=%v %q", r.Up, r.Message)
	}
}
