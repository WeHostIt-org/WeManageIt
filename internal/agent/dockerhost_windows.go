package agent

import (
	"context"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
)

// dialDocker reaches Docker through its named pipe, which LocalSystem may
// open. A plain socket works too, for an engine set up to offer one.
func dialDocker(ctx context.Context, socket string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if pipe(socket) {
		return winio.DialPipeContext(ctx, socket)
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", socket)
}
