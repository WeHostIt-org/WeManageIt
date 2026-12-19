package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"time"

	"wemanageit/internal/agentprotocol"
)

// wakeNetworks lists the IPv4 networks of this server's interfaces that
// are up, not loopback and can broadcast; tests replace it.
var wakeNetworks = func() []netip.Prefix {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if p, err := netip.ParsePrefix(n.String()); err == nil && p.Addr().Is4() {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// wakeSend sends one packet to address:9; tests replace it. Go's UDP
// sockets may broadcast.
var wakeSend = func(ctx context.Context, address string, packet []byte) error {
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "udp4", net.JoinHostPort(address, "9"))
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = conn.Write(packet)
	return err
}

// magicPacket is six 0xFF bytes and the MAC address sixteen times.
func magicPacket(mac net.HardwareAddr) []byte {
	p := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		p = append(p, 0xff)
	}
	for i := 0; i < 16; i++ {
		p = append(p, mac...)
	}
	return p
}

// broadcastOf is the directed broadcast address of an IPv4 network.
func broadcastOf(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]) | host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// wakeTargets are where a magic packet goes: the broadcast address of each
// private network this server is on (not /31 or /32 networks), and the
// limited broadcast. Nothing else: Core cannot name an address, so the
// task never sends traffic off the server's own networks.
func wakeTargets(networks []netip.Prefix) []string {
	out := []string{}
	for _, p := range networks {
		if !p.Addr().IsPrivate() || p.Bits() > 30 {
			continue
		}
		b := broadcastOf(p).String()
		if !contains(out, b) {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		return out
	}
	return append(out, "255.255.255.255")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// checkWakeMAC accepts a unicast, non-zero six-byte MAC address.
func checkWakeMAC(s string) (net.HardwareAddr, error) {
	mac, err := net.ParseMAC(s)
	if err != nil || len(mac) != 6 {
		return nil, errors.New("Enter the machine's MAC address as six pairs of hex digits")
	}
	if mac[0]&1 == 1 {
		return nil, errors.New("A multicast or broadcast MAC address cannot be woken")
	}
	zero := true
	for _, b := range mac {
		zero = zero && b == 0
	}
	if zero {
		return nil, errors.New("Enter the machine's own MAC address, not zeros")
	}
	return mac, nil
}

// wake answers a WakeTask. It needs -jump: waking a machine is reaching
// the server's network for Remote Access, which the bastion option allows.
func (c *Client) wake(ctx context.Context, task agentprotocol.Task, out *resultWriter) error {
	if !c.config.Jump {
		return errors.New("Wake-on-LAN is disabled on this server. Restart the agent with -jump to let it reach machines on its network.")
	}
	var in agentprotocol.Wake
	if json.Unmarshal(task.Body, &in) != nil {
		return errors.New("Invalid Wake-on-LAN request")
	}
	mac, err := checkWakeMAC(in.MAC)
	if err != nil {
		return err
	}
	targets := wakeTargets(wakeNetworks())
	if len(targets) == 0 {
		return errors.New("This server is on no private IPv4 network to send a Wake-on-LAN packet on")
	}
	packet := magicPacket(mac)
	res := agentprotocol.WakeResult{Sent: []string{}}
	for _, t := range targets {
		if wakeSend(ctx, t, packet) == nil {
			res.Sent = append(res.Sent, t)
		}
	}
	if len(res.Sent) == 0 {
		return errors.New("The agent could not send the Wake-on-LAN packet on any network")
	}
	b, _ := json.Marshal(res)
	out.header.Set("Content-Type", "application/json")
	_, err = out.Write(b)
	return err
}
