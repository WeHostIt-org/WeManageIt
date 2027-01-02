//go:build !windows

package agent

import (
	"context"
	"net"
	"time"
)

func dialDocker(ctx context.Context, socket string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
}
