package agent

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"

	"wemanageit/internal/terminal"
)

// TestJumpGuard: the agent refuses jumps unless -jump is on, only to its
// ports and networks, and never to itself, link-local, multicast or cloud
// metadata addresses, also when a name resolves to them.
func TestJumpGuard(t *testing.T) {
	var dialed []string
	oldResolve, oldDial := jumpResolver, jumpDial
	defer func() { jumpResolver, jumpDial = oldResolve, oldDial }()
	jumpResolver = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "inside.example":
			return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
		case "sneaky.example":
			return []netip.Addr{netip.MustParseAddr("169.254.169.254"), netip.MustParseAddr("127.0.0.1")}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host}
	}
	jumpDial = func(_ context.Context, address string) (net.Conn, error) {
		dialed = append(dialed, address)
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}
	oldSelf := jumpSelf
	defer func() { jumpSelf = oldSelf }()
	jumpSelf = func(context.Context, *Client) []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("10.0.0.2"), netip.MustParseAddr("172.17.0.1")}
	}
	off := &Client{}
	if _, err := off.openJump(context.Background(), terminal.Spec{Mode: JumpMode, Host: "10.0.0.5", Port: 22}); err == nil || !strings.Contains(err.Error(), "-jump") {
		t.Fatalf("jump without -jump: %v", err)
	}
	c := &Client{config: Config{Jump: true}}
	for _, refused := range []terminal.Spec{
		{Host: "127.0.0.1", Port: 22}, {Host: "::1", Port: 22}, {Host: "0.0.0.0", Port: 22}, {Host: "169.254.169.254", Port: 22},
		{Host: "fe80::1", Port: 22}, {Host: "::ffff:127.0.0.1", Port: 22}, {Host: "224.0.0.1", Port: 22}, {Host: "100.100.100.200", Port: 22},
		{Host: "sneaky.example", Port: 22}, {Host: "10.0.0.5", Port: 3389}, {Host: "a b", Port: 22}, {Host: "user@10.0.0.5", Port: 22},
		{Host: "", Port: 22}, {Host: "missing.example", Port: 22},
		// Its own addresses and Docker gateways, IPv4 in IPv6 forms, Azure
		// metadata, and public addresses without -jump-networks.
		{Host: "10.0.0.2", Port: 22}, {Host: "172.17.0.1", Port: 22}, {Host: "::10.0.0.5", Port: 22}, {Host: "::ffff:0:a00:5", Port: 22},
		{Host: "168.63.129.16", Port: 22}, {Host: "8.8.8.8", Port: 22}, {Host: "2001:4860::8888", Port: 22}, {Host: "64:ff9b::a00:5", Port: 22},
	} {
		refused.Mode = JumpMode
		if s, err := c.openJump(context.Background(), refused); err == nil {
			s.Close()
			t.Errorf("jump to %s:%d allowed", refused.Host, refused.Port)
		}
	}
	if len(dialed) != 0 {
		t.Fatalf("refused jumps dialed %v", dialed)
	}
	s, err := c.openJump(context.Background(), terminal.Spec{Mode: JumpMode, Host: "inside.example", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if len(dialed) != 1 || dialed[0] != "10.0.0.5:22" {
		t.Fatalf("dialed %v, want the resolved address", dialed)
	}
	// -jump-networks and -jump-ports narrow it.
	c.config.JumpNetworks, _ = ParseJumpNetworks("192.168.1.0/24, 10.0.0.9, 203.0.113.0/24, 10.0.0.2")
	c.config.JumpPorts = []int{2222}
	if _, err = c.openJump(context.Background(), terminal.Spec{Mode: JumpMode, Host: "10.0.0.5", Port: 2222}); err == nil {
		t.Fatal("jump outside -jump-networks allowed")
	}
	if _, err = c.openJump(context.Background(), terminal.Spec{Mode: JumpMode, Host: "192.168.1.20", Port: 22}); err == nil {
		t.Fatal("jump outside -jump-ports allowed")
	}
	if s, err = c.openJump(context.Background(), terminal.Spec{Mode: JumpMode, Host: "10.0.0.9", Port: 2222}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// A public network named in -jump-networks is reachable; its own address
	// never is, even when named.
	if s, err = c.openJump(context.Background(), terminal.Spec{Mode: JumpMode, Host: "203.0.113.7", Port: 2222}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err = c.openJump(context.Background(), terminal.Spec{Mode: JumpMode, Host: "10.0.0.2", Port: 2222}); err == nil {
		t.Fatal("jump to its own address allowed")
	}
	if _, err = ParseJumpNetworks("10.0.0.0/33"); err == nil {
		t.Fatal("invalid network accepted")
	}
	if got := (Config{Jump: true}).Options(); !strings.Contains(strings.Join(got, ","), "jump") {
		t.Fatalf("options %v do not name jump", got)
	}
}
