package probe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"wemanageit/internal/netguard"
)

var errPrivateEndpoint = errors.New("private address blocked: mark the endpoint internal to check it")

// GuardedDial connects like the uptime checks do: never to a cloud
// metadata endpoint, and to private addresses only when allowPrivate (an
// endpoint an administrator marked internal, or one an internal source
// such as an ingress names). The check runs on the address actually
// dialed, after name resolution.
func GuardedDial(ctx context.Context, network, address string, allowPrivate bool) (net.Conn, error) {
	d := netguard.Guard(&net.Dialer{Timeout: 10 * time.Second, Control: func(network, address string, _ syscall.RawConn) error {
		if strings.HasPrefix(network, "unix") {
			return errors.New("unix sockets are not endpoints")
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return err
		}
		ip = ip.Unmap()
		if IsMetadata(ip) {
			return errMetadata
		}
		if !allowPrivate && IsPrivate(ip) {
			return errPrivateEndpoint
		}
		return nil
	}})
	return d.DialContext(ctx, network, address)
}
