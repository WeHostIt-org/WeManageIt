package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// steamTestServer answers A2S_INFO after a challenge round.
func steamTestServer(t *testing.T) int {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	challenge := []byte{0x11, 0x22, 0x33, 0x44}
	go func() {
		buf := make([]byte, 1400)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			req := buf[:n]
			base := steamInfoRequest(nil)
			if !bytes.HasPrefix(req, base) {
				continue
			}
			if !bytes.Equal(req[len(base):], challenge) {
				pc.WriteTo(append([]byte{0xff, 0xff, 0xff, 0xff, 'A'}, challenge...), addr)
				continue
			}
			var b bytes.Buffer
			b.Write([]byte{0xff, 0xff, 0xff, 0xff, 'I', 17})
			b.WriteString("My Server\x00de_dust2\x00csgo\x00Counter-Strike\x00")
			binary.Write(&b, binary.LittleEndian, uint16(730))
			b.Write([]byte{12, 24, 0, 'd', 'l', 0, 1})
			pc.WriteTo(b.Bytes(), addr)
		}
	}()
	return pc.LocalAddr().(*net.UDPAddr).Port
}

func TestSteamA2S(t *testing.T) {
	port := steamTestServer(t)
	r := netRun(t, &Spec{Type: "steam", Hostname: "127.0.0.1", Port: port}, nil)
	if !r.Up || r.Message != "My Server, map de_dust2, 12/24 players" {
		t.Fatalf("got up=%v %q", r.Up, r.Message)
	}
}

func TestSteamParseGoldSrc(t *testing.T) {
	b := []byte("m127.0.0.1:27015\x00Old Server\x00crossfire\x00valve\x00Half-Life\x00\x03\x10\x2f")
	info, err := steamParseInfo(b)
	if err != nil || info != (steamInfo{Name: "Old Server", Map: "crossfire", Players: 3, MaxPlayers: 16}) {
		t.Fatalf("steamParseInfo = %+v, %v", info, err)
	}
	if _, err := steamParseInfo([]byte("I\x11name\x00map")); err == nil {
		t.Fatal("truncated answer parsed")
	}
}

func TestSteamAPI(t *testing.T) {
	var gotFilter, gotKey string
	listed := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/IGameServersService/GetServerList/v1/" {
			http.NotFound(w, r)
			return
		}
		gotFilter, gotKey = r.URL.Query().Get("filter"), r.URL.Query().Get("key")
		if gotKey != "secret-key" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !listed {
			fmt.Fprint(w, `{"response":{}}`)
			return
		}
		fmt.Fprint(w, `{"response":{"servers":[{"addr":"127.0.0.1:27016","name":"Listed","map":"cp_badlands","players":5,"max_players":24}]}}`)
	}))
	defer srv.Close()
	old := steamAPIBase
	steamAPIBase = srv.URL
	defer func() { steamAPIBase = old }()

	s := &Spec{Type: "steam", Hostname: "127.0.0.1", Port: 27016, SteamAPIKey: "secret-key"}
	r := netRun(t, s, nil)
	if !r.Up || r.Message != "Listed, map cp_badlands, 5/24 players" {
		t.Fatalf("got up=%v %q", r.Up, r.Message)
	}
	if gotFilter != `addr\127.0.0.1:27016` {
		t.Fatalf("filter = %q", gotFilter)
	}
	listed = false
	if r = netRun(t, s, nil); r.Up || r.Message != "server is not listed by Steam" {
		t.Fatalf("got up=%v %q", r.Up, r.Message)
	}
	s.SteamAPIKey = "wrong-key"
	if r = netRun(t, s, nil); r.Up || !strings.Contains(r.Message, "check the API key") {
		t.Fatalf("got up=%v %q", r.Up, r.Message)
	}
	srv.Close()
	if r = netRun(t, s, nil); r.Up || strings.Contains(r.Message, "wrong-key") {
		t.Fatalf("got up=%v %q, want down without the key", r.Up, r.Message)
	}
}
