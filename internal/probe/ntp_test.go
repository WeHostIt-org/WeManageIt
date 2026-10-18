package probe

import (
	"encoding/binary"
	"math"
	"net"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ntpTestServer answers SNTP requests with a clock offset, stratum,
// root dispersion (16.16 seconds) and reference ID.
func ntpTestServer(t *testing.T, offset time.Duration, stratum byte, dispersion uint32, refID string) int {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 48 || buf[0]&7 != 3 {
				continue
			}
			resp := make([]byte, 48)
			resp[0] = 4<<3 | 4
			resp[1] = stratum
			binary.BigEndian.PutUint32(resp[8:], dispersion)
			copy(resp[12:16], refID)
			copy(resp[24:32], buf[40:48])
			ntpPutTime(resp[32:], time.Now().Add(offset))
			ntpPutTime(resp[40:], time.Now().Add(offset))
			pc.WriteTo(resp, addr)
		}
	}()
	return pc.LocalAddr().(*net.UDPAddr).Port
}

func TestNTP(t *testing.T) {
	good := ntpTestServer(t, 0, 2, 0x00000100, "GPS\x00") // dispersion 1/256 s ≈ 3.9 ms
	skewed := ntpTestServer(t, 500*time.Millisecond, 3, 0x00008000, "")
	kiss := ntpTestServer(t, 0, 0, 0, "RATE")
	unsynced := ntpTestServer(t, 0, 16, 0, "")
	// offset is the server's clock offset, measured over a real socket;
	// it is checked numerically within a tolerance, since scheduling
	// (and -race) moves it by a few milliseconds.
	tests := []struct {
		name    string
		spec    Spec
		up      bool
		message string
		offset  float64
	}{
		{"synchronised", Spec{Port: good}, true, "offset ", 0},
		{"stats", Spec{Port: good}, true, "stratum 2, root dispersion 3.9 ms", 0},
		{"stratum threshold", Spec{Port: skewed, NTPStratumThreshold: 2}, false, "stratum 3 above 2", 0},
		{"offset threshold", Spec{Port: skewed, NTPTimeOffsetThresholdMs: 100}, false, "offset beyond 100 ms", 0},
		{"dispersion threshold", Spec{Port: skewed, NTPRootDispersionThreshold: 100}, false, "root dispersion beyond 100 ms", 0},
		{"within thresholds", Spec{Port: skewed, NTPStratumThreshold: 3, NTPTimeOffsetThresholdMs: 1000, NTPRootDispersionThreshold: 1000}, true, "offset +", 500},
		{"kiss of death", Spec{Port: kiss}, false, "kiss code RATE", 0},
		{"stratum 16", Spec{Port: unsynced}, false, "unsynchronised", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.spec
			s.Type, s.Hostname = "ntp", "127.0.0.1"
			r := netRun(t, &s, nil)
			if r.Up != tt.up || !strings.Contains(r.Message, tt.message) {
				t.Fatalf("got up=%v %q, want up=%v containing %q", r.Up, r.Message, tt.up, tt.message)
			}
			if tt.message == "offset " || tt.message == "offset +" {
				m := offsetPattern.FindStringSubmatch(r.Message)
				if m == nil {
					t.Fatalf("no offset in %q", r.Message)
				}
				got, _ := strconv.ParseFloat(m[1], 64)
				if math.Abs(got-tt.offset) > 50 {
					t.Fatalf("offset %v ms in %q, want %v ± 50 ms", got, r.Message, tt.offset)
				}
			}
		})
	}
}

var offsetPattern = regexp.MustCompile(`offset ([+-][0-9.]+) ms`)

func TestNTPTimestamps(t *testing.T) {
	for _, want := range []time.Time{
		time.Date(2026, 10, 18, 12, 0, 0, 250_000_000, time.UTC),
		time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC), // NTP era 1
	} {
		b := make([]byte, 8)
		ntpPutTime(b, want)
		if got := ntpTime(b); got.Sub(want).Abs() > time.Microsecond {
			t.Fatalf("ntpTime(ntpPutTime(%v)) = %v", want, got)
		}
	}
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	resp := make([]byte, 48)
	resp[0], resp[1] = 0x24, 1
	ntpPutTime(resp[32:], t1.Add(110*time.Millisecond)) // server is 100 ms ahead, 10 ms each way
	ntpPutTime(resp[40:], t1.Add(111*time.Millisecond))
	rep, err := ntpParse(resp, t1, t1.Add(21*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if (rep.Offset-100*time.Millisecond).Abs() > time.Microsecond || (rep.RTT-20*time.Millisecond).Abs() > time.Microsecond {
		t.Fatalf("offset %v rtt %v, want 100ms and 20ms", rep.Offset, rep.RTT)
	}
}
