package netmesh

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"math"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/netguard"
)

// UDP echo: a fixed header, padded to the round's size.
//
//	magic (5) | kind (1) | group (16) | round (8) | sequence (4) | HMAC-SHA-256 (16) | padding
//
// The round is the time it began, in nanoseconds. The responder answers only
// requests signed with the key of a group in its plan, begun within
// echoFresh by its own clock, with an answer of the same size. So it is
// silent to scanners, a recorded request is soon worthless, and it cannot
// amplify anything.
const (
	echoMagic   = "WMIE1"
	echoRequest = 1
	echoReply   = 2
	echoSigned  = 5 + 1 + 16 + 8 + 4
	echoHeader  = echoSigned + 16
	// echoPerSecond bounds the answers of one responder.
	echoPerSecond = 2000
	// echoPerSource bounds those to one address, which a replayed request
	// may have made up.
	echoPerSource = 200
	echoFresh     = 30 * time.Second
)

// fresh says whether a round began just now.
func fresh(round uint64, now time.Time) bool {
	return round <= math.MaxInt64 && now.Sub(time.Unix(0, int64(round))).Abs() <= echoFresh
}

func echoPacket(kind byte, group uuid.UUID, round uint64, seq uint32, size int, key []byte) []byte {
	b := make([]byte, max(size, echoHeader))
	copy(b, echoMagic)
	b[5] = kind
	copy(b[6:], group[:])
	binary.BigEndian.PutUint64(b[22:], round)
	binary.BigEndian.PutUint32(b[30:], seq)
	mac := hmac.New(sha256.New, key)
	mac.Write(b[:echoSigned])
	copy(b[echoSigned:], mac.Sum(nil)[:16])
	return b
}

// echoParse checks a packet of a kind; key returns a group's key.
func echoParse(b []byte, kind byte, key func(uuid.UUID) []byte) (group uuid.UUID, round uint64, seq uint32, ok bool) {
	if len(b) < echoHeader || string(b[:5]) != echoMagic || b[5] != kind {
		return
	}
	copy(group[:], b[6:22])
	k := key(group)
	if len(k) == 0 {
		return
	}
	mac := hmac.New(sha256.New, k)
	mac.Write(b[:echoSigned])
	if subtle.ConstantTimeCompare(mac.Sum(nil)[:16], b[echoSigned:echoHeader]) != 1 {
		return
	}
	return group, binary.BigEndian.Uint64(b[22:]), binary.BigEndian.Uint32(b[30:]), true
}

// measureUDP sends a round to a responder and reads the answers as they
// come, so a slow answer does not hold back the next packet.
func measureUDP(ctx context.Context, s Spec) ([]time.Duration, error) {
	group, err := uuid.Parse(s.Group)
	if err != nil {
		return nil, err
	}
	conn, err := netguard.Guard(&net.Dialer{}).DialContext(ctx, "udp", netip.AddrPortFrom(s.Address, uint16(s.Port)).String())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	round := uint64(time.Now().UnixNano())
	sent := make([]time.Time, s.Count)
	got := make([]time.Duration, s.Count)
	var mu sync.Mutex
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for left := s.Count; left > 0; {
			n, err := conn.Read(buf)
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return
			}
			if err != nil {
				// A closed port answers with an ICMP error: keep reading
				// until the deadline.
				if ctx.Err() != nil || !pause(ctx, 10*time.Millisecond) {
					return
				}
				continue
			}
			at := time.Now()
			_, r, seq, ok := echoParse(buf[:n], echoReply, func(uuid.UUID) []byte { return s.Key })
			if !ok || r != round || int(seq) >= s.Count {
				continue
			}
			mu.Lock()
			if took := at.Sub(sent[seq]); got[seq] == 0 && !sent[seq].IsZero() && took <= s.Timeout {
				got[seq] = max(took, time.Microsecond)
				left--
			}
			mu.Unlock()
		}
	}()
	_ = conn.SetReadDeadline(time.Now().Add(time.Duration(s.Count-1)*s.Gap + s.Timeout + time.Second))
	for i := 0; i < s.Count; i++ {
		if i > 0 && !pause(ctx, s.Gap) {
			break
		}
		p := echoPacket(echoRequest, group, round, uint32(i), s.Size, s.Key)
		mu.Lock()
		sent[i] = time.Now()
		mu.Unlock()
		_, _ = conn.Write(p)
	}
	_ = conn.SetReadDeadline(time.Now().Add(s.Timeout))
	<-done
	mu.Lock()
	defer mu.Unlock()
	var out []time.Duration
	for _, d := range got {
		if d > 0 {
			out = append(out, d)
		}
	}
	return out, ctx.Err()
}

// Responder answers signed UDP echo requests.
type Responder struct {
	conn *net.UDPConn
	mu   sync.RWMutex
	keys map[uuid.UUID][]byte
}

// Listen opens a responder on a port (0 picks one, for tests).
func Listen(port int) (*Responder, error) {
	if err := netguard.Refused(); err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
	if err != nil {
		return nil, err
	}
	return &Responder{conn: conn, keys: map[uuid.UUID][]byte{}}, nil
}

// Port is the port it answers on.
func (r *Responder) Port() int { return r.conn.LocalAddr().(*net.UDPAddr).Port }

// SetKeys replaces the groups it answers.
func (r *Responder) SetKeys(keys map[string][]byte) {
	next := map[uuid.UUID][]byte{}
	for g, k := range keys {
		if id, err := uuid.Parse(g); err == nil && len(k) >= 16 {
			next[id] = k
		}
	}
	r.mu.Lock()
	r.keys = next
	r.mu.Unlock()
}

func (r *Responder) key(g uuid.UUID) []byte {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.keys[g]
}

// Serve answers until ctx ends.
func (r *Responder) Serve(ctx context.Context) {
	stop := context.AfterFunc(ctx, func() { r.conn.Close() })
	defer stop()
	defer r.conn.Close()
	buf := make([]byte, 2048)
	second, answered, sources := time.Now(), 0, map[netip.Addr]int{}
	for {
		n, peer, err := r.conn.ReadFromUDPAddrPort(buf)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// An ICMP error for an earlier answer, on some systems.
			if !pause(ctx, 10*time.Millisecond) {
				return
			}
			continue
		}
		if now := time.Now(); now.Sub(second) >= time.Second {
			second, answered = now, 0
			clear(sources)
		}
		if answered >= echoPerSecond {
			continue
		}
		group, round, seq, ok := echoParse(buf[:n], echoRequest, r.key)
		if !ok || !fresh(round, time.Now()) || sources[peer.Addr()] >= echoPerSource {
			continue
		}
		answered++
		sources[peer.Addr()]++
		_, _ = r.conn.WriteToUDPAddrPort(echoPacket(echoReply, group, round, seq, n, r.key(group)), peer)
	}
}
