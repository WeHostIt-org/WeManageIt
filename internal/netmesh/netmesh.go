// Package netmesh measures the network between servers for Network Quality
// (docs/NETWORK-QUALITY.md): rounds of ICMP echo, TCP connect or UDP echo
// probes, the UDP echo responder they talk to, and the path to an address.
// Agents run it; it sends no content, only padding.
package netmesh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"syscall"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/netguard"
)

// Refused says why an address is never probed, or "": this machine
// itself, link-local, multicast and broadcast addresses, and cloud
// metadata endpoints. Core checks what people enter, and the agent checks
// again every address it is about to probe, after resolving names.
func Refused(a netip.Addr) string {
	a = a.WithZone("").Unmap()
	switch {
	case !a.IsValid() || a.IsUnspecified():
		return "is not an address"
	case netguard.IsMetadata(a):
		return "is a cloud metadata address"
	case a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		return "is a multicast or broadcast address"
	case netguard.IsLoopback(a):
		return "is a loopback address"
	case netguard.IsLocal(a):
		return "is a link-local address"
	}
	return ""
}

// Spec is one round to run.
type Spec struct {
	Method      string
	Address     netip.Addr
	Port        int
	Count, Size int
	// Timeout is the wait for each answer, Gap the time between packets.
	Timeout, Gap time.Duration
	// Group and Key sign UDP echo requests.
	Group string
	Key   []byte
}

// Measure runs one round and returns the round-trip times of the packets
// that were answered, in the order sent. An error means nothing could be
// measured, not that nothing answered.
func Measure(ctx context.Context, s Spec) ([]time.Duration, error) {
	if why := Refused(s.Address); why != "" {
		return nil, fmt.Errorf("%s %s", s.Address, why)
	}
	switch s.Method {
	case agentprotocol.NetMeshICMP:
		return measureICMP(ctx, s)
	case agentprotocol.NetMeshTCP:
		return measureTCP(ctx, s)
	case agentprotocol.NetMeshUDP:
		return measureUDP(ctx, s)
	}
	return nil, errors.New("unknown probe method " + s.Method)
}

// measureTCP times connections to a port. A refused connection is an
// answer too: the packet reached the host and came back.
func measureTCP(ctx context.Context, s Spec) ([]time.Duration, error) {
	target := net.JoinHostPort(s.Address.String(), strconv.Itoa(s.Port))
	var out []time.Duration
	for i := 0; i < s.Count; i++ {
		if i > 0 && !pause(ctx, s.Gap) {
			return out, ctx.Err()
		}
		d := netguard.Guard(&net.Dialer{Timeout: s.Timeout, KeepAlive: -1})
		start := time.Now()
		conn, err := d.DialContext(ctx, "tcp", target)
		took := time.Since(start)
		if err == nil {
			conn.Close()
		}
		if err == nil || errors.Is(err, syscall.ECONNREFUSED) || refusedByHost(err) {
			out = append(out, took)
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
	}
	return out, nil
}

// pause waits between packets; false when ctx ended.
func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Summarize turns a round's answers into what Core keeps.
func Summarize(link string, at time.Time, sent int, rtts []time.Duration) agentprotocol.NetMeshRound {
	r := agentprotocol.NetMeshRound{Link: link, At: at.UTC(), Sent: sent, Received: len(rtts)}
	if len(rtts) == 0 {
		return r
	}
	us := make([]int, len(rtts))
	sum, moved := 0, 0
	for i, d := range rtts {
		us[i] = int(d / time.Microsecond)
		sum += us[i]
		if i > 0 {
			moved += abs(us[i] - us[i-1])
		}
	}
	// Jitter is the mean change between consecutive answers.
	if len(us) > 1 {
		r.JitterUs = moved / (len(us) - 1)
	}
	slices.Sort(us)
	r.MinUs, r.MaxUs, r.AvgUs = us[0], us[len(us)-1], sum/len(us)
	r.P50Us, r.P95Us = Percentile(us, 50), Percentile(us, 95)
	return r
}

// Percentile is the nearest-rank percentile of sorted values.
func Percentile(sorted []int, p int) int {
	if len(sorted) == 0 {
		return 0
	}
	rank := (p*len(sorted) + 99) / 100
	return sorted[min(max(rank, 1), len(sorted))-1]
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
