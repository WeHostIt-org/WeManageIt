package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

func init() {
	Register("ntp", checkNTP)
	RegisterValidator("ntp", func(s *Spec) error {
		if err := need("hostname", s.Hostname); err != nil {
			return err
		}
		if s.NTPStratumThreshold < 0 || s.NTPStratumThreshold > 15 {
			return errors.New("stratum threshold must be between 1 and 15")
		}
		if s.NTPTimeOffsetThresholdMs < 0 || s.NTPRootDispersionThreshold < 0 {
			return errors.New("NTP thresholds cannot be negative")
		}
		return validPort(s.Port)
	})
}

// ntpEpoch is the NTP era 0 start, 1900-01-01.
var ntpEpoch = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)

// ntpReply is what one SNTP exchange measured.
type ntpReply struct {
	Leap           byte
	Stratum        byte
	RefID          [4]byte
	Offset         time.Duration
	RTT            time.Duration
	RootDelay      time.Duration
	RootDispersion time.Duration
}

// checkNTP sends one SNTPv4 client request and checks the server's
// stratum, clock offset and root dispersion against the thresholds.
func checkNTP(ctx context.Context, s *Spec, env *Env) Result {
	conn, err := env.dial(ctx, s.network("udp"), s.hostPort(123))
	if err != nil {
		return fail("%s", netErrText(err))
	}
	defer conn.Close()
	setConnDeadline(ctx, conn)

	req := make([]byte, 48)
	req[0] = 0<<6 | 4<<3 | 3 // no leap warning, version 4, client
	t1 := env.now()
	// The server echoes the transmit time as the reply's originate time,
	// which matches the reply to this request.
	ntpPutTime(req[40:], t1)
	if _, err := conn.Write(req); err != nil {
		return fail("%s", netErrText(err))
	}
	buf := make([]byte, 512)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return fail("no answer from NTP server: %s", netErrText(err))
		}
		t4 := env.now()
		if n < 48 || string(buf[24:32]) != string(req[40:48]) {
			continue // not the reply to this request
		}
		rep, err := ntpParse(buf[:n], t1, t4)
		if err != nil {
			return fail("%v", err)
		}
		r := ntpJudge(s, rep)
		r.Latency = rep.RTT
		return r
	}
}

// ntpParse reads a server reply to a request sent at t1 and received at t4.
func ntpParse(b []byte, t1, t4 time.Time) (*ntpReply, error) {
	if len(b) < 48 {
		return nil, errors.New("NTP reply too short")
	}
	if mode := b[0] & 7; mode != 4 && mode != 5 {
		return nil, fmt.Errorf("NTP reply has mode %d, not server", mode)
	}
	rep := &ntpReply{Leap: b[0] >> 6, Stratum: b[1]}
	copy(rep.RefID[:], b[12:16])
	rep.RootDelay = ntpShort(b[4:8])
	rep.RootDispersion = ntpShort(b[8:12])
	t2 := ntpTime(b[32:40])
	t3 := ntpTime(b[40:48])
	rep.Offset = (t2.Sub(t1) + t3.Sub(t4)) / 2
	rep.RTT = t4.Sub(t1) - t3.Sub(t2)
	if rep.RTT < 0 {
		rep.RTT = 0
	}
	return rep, nil
}

// ntpJudge applies the thresholds to a reply.
func ntpJudge(s *Spec, rep *ntpReply) Result {
	stats := fmt.Sprintf("offset %s, stratum %d, root dispersion %s",
		ntpSigned(rep.Offset), rep.Stratum, msLabel(rep.RootDispersion))
	switch {
	case rep.Stratum == 0:
		code := strings.TrimRight(string(rep.RefID[:]), "\x00")
		if code != "" {
			return fail("server is unsynchronised (kiss code %s)", code)
		}
		return fail("server is unsynchronised (stratum 0)")
	case rep.Stratum >= 16 || rep.Leap == 3:
		return fail("server is unsynchronised: %s", stats)
	case s.NTPStratumThreshold > 0 && int(rep.Stratum) > s.NTPStratumThreshold:
		return fail("stratum %d above %d: %s", rep.Stratum, s.NTPStratumThreshold, stats)
	case s.NTPTimeOffsetThresholdMs > 0 && math.Abs(float64(rep.Offset)/float64(time.Millisecond)) > s.NTPTimeOffsetThresholdMs:
		return fail("offset beyond %g ms: %s", s.NTPTimeOffsetThresholdMs, stats)
	case s.NTPRootDispersionThreshold > 0 && float64(rep.RootDispersion)/float64(time.Millisecond) > s.NTPRootDispersionThreshold:
		return fail("root dispersion beyond %g ms: %s", s.NTPRootDispersionThreshold, stats)
	}
	return ok("%s", stats)
}

func ntpSigned(d time.Duration) string {
	// Offsets that round to zero read +0.0, never -0.0.
	if d <= -50*time.Microsecond {
		return "-" + msLabel(-d)
	}
	return "+" + msLabel(max(d, -d))
}

// ntpTime decodes a 64-bit NTP timestamp. Timestamps before 1968 are taken
// as NTP era 1 (after 2036).
func ntpTime(b []byte) time.Time {
	sec := binary.BigEndian.Uint32(b)
	frac := binary.BigEndian.Uint32(b[4:])
	base := ntpEpoch
	if sec&0x80000000 == 0 {
		base = base.Add(time.Duration(1<<32) * time.Second)
	}
	return base.Add(time.Duration(sec)*time.Second + time.Duration((uint64(frac)*uint64(time.Second))>>32))
}

// ntpPutTime encodes t as a 64-bit NTP timestamp.
func ntpPutTime(b []byte, t time.Time) {
	d := t.Sub(ntpEpoch)
	if d >= time.Duration(1<<32)*time.Second {
		d -= time.Duration(1<<32) * time.Second
	}
	sec := uint64(d / time.Second)
	frac := (uint64(d%time.Second) << 32) / uint64(time.Second)
	binary.BigEndian.PutUint32(b, uint32(sec))
	binary.BigEndian.PutUint32(b[4:], uint32(frac))
}

// ntpShort decodes a 32-bit 16.16 NTP duration.
func ntpShort(b []byte) time.Duration {
	v := binary.BigEndian.Uint32(b)
	return time.Duration((uint64(v) * uint64(time.Second)) >> 16)
}
