package probe

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

func TestPingPackets(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		req, err := pingEcho(v6, 0x1234, 7, 56)
		if err != nil {
			t.Fatal(err)
		}
		if len(req) != 8+56 {
			t.Fatalf("echo request is %d bytes, want 64", len(req))
		}
		proto, replyType := 1, icmp.Type(ipv4.ICMPTypeEchoReply)
		if v6 {
			proto, replyType = 58, ipv6.ICMPTypeEchoReply
		}
		m, err := icmp.ParseMessage(proto, req)
		if err != nil {
			t.Fatal(err)
		}
		if e := m.Body.(*icmp.Echo); e.ID != 0x1234 || e.Seq != 7 || len(e.Data) != 56 {
			t.Fatalf("echo = %+v", e)
		}
		reply := func(id, seq int) []byte {
			b, _ := (&icmp.Message{Type: replyType, Body: &icmp.Echo{ID: id, Seq: seq}}).Marshal(nil)
			return b
		}
		for _, tt := range []struct {
			b       []byte
			checkID bool
			want    bool
		}{
			{reply(0x1234, 7), true, true},
			{reply(0x9999, 7), true, false},
			{reply(0x9999, 7), false, true}, // unprivileged: the kernel owns the ID
			{reply(0x1234, 8), true, false},
			{req, true, false}, // our own request, not a reply
		} {
			if got := pingMatch(tt.b, v6, 0x1234, 7, tt.checkID); got != tt.want {
				t.Fatalf("v6=%v pingMatch(%x, checkID=%v) = %v, want %v", v6, tt.b, tt.checkID, got, tt.want)
			}
		}
	}
}

func TestPingSummary(t *testing.T) {
	r := pingSummary(3, []time.Duration{10 * time.Millisecond, 12 * time.Millisecond, 14 * time.Millisecond})
	if !r.Up || r.Message != "3/3 replies, avg 12 ms" || r.Latency != 12*time.Millisecond {
		t.Fatalf("got %+v", r)
	}
	r = pingSummary(3, []time.Duration{400 * time.Microsecond})
	if !r.Up || r.Message != "1/3 replies, avg 0.4 ms" {
		t.Fatalf("got %+v", r)
	}
	if r = pingSummary(2, nil); r.Up || r.Message != "0/2 replies" {
		t.Fatalf("got %+v", r)
	}
}

func TestPingValidate(t *testing.T) {
	for _, tt := range []struct {
		spec Spec
		err  string
	}{
		{Spec{}, "hostname is required"},
		{Spec{Hostname: "h", PingCount: 101}, "ping count"},
		{Spec{Hostname: "h", PacketSize: 70000}, "packet size"},
		{Spec{Hostname: "h", IPFamily: "5"}, "IP family"},
		{Spec{Hostname: "h", PingCount: 3, PacketSize: 64, IPFamily: "4"}, ""},
	} {
		s := tt.spec
		s.Type = "ping"
		err := Validate(&s)
		if (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Fatalf("Validate(%+v) = %v, want %q", tt.spec, err, tt.err)
		}
	}
}

func TestPingLoopback(t *testing.T) {
	pc, _, err := pingListen(false)
	if err != nil {
		t.Skipf("ICMP sockets are not permitted here: %v", err)
	}
	pc.Close()
	old := pingInterval
	pingInterval = 10 * time.Millisecond
	defer func() { pingInterval = old }()
	r := netRun(t, &Spec{Type: "ping", Hostname: "127.0.0.1", PingCount: 2}, nil)
	if !r.Up || !strings.HasPrefix(r.Message, "2/2 replies") {
		t.Fatalf("got up=%v %q", r.Up, r.Message)
	}
}
