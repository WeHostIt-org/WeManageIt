package terminal

import (
	"errors"
	"net"
	"strconv"
	"time"

	"wemanageit/internal/netguard"
)

// tunnel is a "tcp" session: bytes to and from a loopback port.
type tunnel struct{ net.Conn }

func (t tunnel) Resize(int, int) error { return nil }
func (t tunnel) ExitCode() int         { return 0 }

// Tunnel connects to port on this machine's loopback interface only, for
// Core's SSH client (SSH Login) or a service only reachable here.
func Tunnel(port int) (Session, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("Choose a port from 1 to 65535")
	}
	var last error
	for _, host := range []string{"127.0.0.1", "::1"} {
		c, err := netguard.Guard(&net.Dialer{Timeout: 10 * time.Second}).Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err == nil {
			return tunnel{c}, nil
		}
		last = err
	}
	return nil, errors.New("Nothing listens on loopback port " + strconv.Itoa(port) + ": " + last.Error())
}
