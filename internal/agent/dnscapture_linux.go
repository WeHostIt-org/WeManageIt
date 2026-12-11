//go:build linux

package agent

import (
	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// dnsFilter keeps UDP packets from port 53, IPv4 (not fragments) or IPv6,
// and drops everything else in the kernel; kept packets are cut to dnsSnap
// bytes. The socket is a datagram packet socket, so a packet starts at its
// IP header and the protocol comes from the packet's metadata.
var dnsFilter = []bpf.Instruction{
	bpf.LoadExtension{Num: bpf.ExtProto},                                // 0: A = EtherType
	bpf.JumpIf{Cond: bpf.JumpEqual, Val: 0x0800, SkipFalse: 7},          // 1: IPv4? else 9
	bpf.LoadAbsolute{Off: 9, Size: 1},                                   // 2: protocol
	bpf.JumpIf{Cond: bpf.JumpEqual, Val: 17, SkipFalse: 11},             // 3: UDP? else reject
	bpf.LoadAbsolute{Off: 6, Size: 2},                                   // 4: flags and fragment offset
	bpf.JumpIf{Cond: bpf.JumpBitsSet, Val: 0x3fff, SkipTrue: 9},         // 5: a fragment: reject
	bpf.LoadMemShift{Off: 0},                                            // 6: X = header length
	bpf.LoadIndirect{Off: 0, Size: 2},                                   // 7: source port
	bpf.JumpIf{Cond: bpf.JumpEqual, Val: 53, SkipTrue: 5, SkipFalse: 6}, // 8: 53? accept : reject
	bpf.JumpIf{Cond: bpf.JumpEqual, Val: 0x86dd, SkipFalse: 5},          // 9: IPv6? else reject
	bpf.LoadAbsolute{Off: 6, Size: 1},                                   // 10: next header
	bpf.JumpIf{Cond: bpf.JumpEqual, Val: 17, SkipFalse: 3},              // 11: UDP? else reject
	bpf.LoadAbsolute{Off: 40, Size: 2},                                  // 12: source port
	bpf.JumpIf{Cond: bpf.JumpEqual, Val: 53, SkipFalse: 1},              // 13: 53? accept : reject
	bpf.RetConstant{Val: dnsSnap},                                       // 14: accept
	bpf.RetConstant{Val: 0},                                             // 15: reject
}

type packetCapture struct{ fd int }

// openDNSCapture opens a packet socket on every interface of the agent's
// network namespace with dnsFilter attached. It needs CAP_NET_RAW.
func openDNSCapture() (dnsCapture, error) {
	prog, err := bpf.Assemble(dnsFilter)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, int(htons(unix.ETH_P_ALL)))
	if err != nil {
		return nil, err
	}
	filter := make([]unix.SockFilter, len(prog))
	for i, p := range prog {
		filter[i] = unix.SockFilter{Code: p.Op, Jt: p.Jt, Jf: p.Jf, K: p.K}
	}
	if err = unix.SetsockoptSockFprog(fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}); err != nil {
		unix.Close(fd)
		return nil, err
	}
	// A small buffer: under a flood the kernel drops answers, not the agent.
	_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF, 256<<10)
	if err = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 1}); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return &packetCapture{fd: fd}, nil
}

func (p *packetCapture) Read(buf []byte) (int, error) {
	n, _, err := unix.Recvfrom(p.fd, buf, 0)
	return n, err
}

func (p *packetCapture) Close() error { return unix.Close(p.fd) }

func htons(v uint16) uint16 { return v<<8 | v>>8 }
