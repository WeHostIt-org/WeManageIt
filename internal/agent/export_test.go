package agent

import (
	"context"
	"net"
	"net/netip"
)

// SetJumpNetworkForTest sends jumps the guard allowed to dial instead of
// the network (so a test host on loopback can stand in for one on the
// server's network), and sets the server's own addresses. It returns a
// function that restores both.
func SetJumpNetworkForTest(dial func(ctx context.Context, address string) (net.Conn, error), self []netip.Addr) (restore func()) {
	oldDial, oldSelf := jumpDial, jumpSelf
	jumpDial = dial
	jumpSelf = func(context.Context, *Client) []netip.Addr { return self }
	return func() { jumpDial, jumpSelf = oldDial, oldSelf }
}
