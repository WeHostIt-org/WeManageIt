package terminals

import (
	"context"
	"io"

	"github.com/coder/websocket"
)

// watchDesktop carries a read-only join of a graphical session (the
// feed's Desktop) to a watcher's socket until either ends: the desktop's
// drawing out, and the watcher's frame acknowledgements in, which the
// join filters down to those alone.
func watchDesktop(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, d io.ReadWriteCloser) {
	defer d.Close()
	go func() {
		defer cancel()
		for {
			kind, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if kind != websocket.MessageBinary {
				continue
			}
			if _, err := d.Write(data); err != nil {
				return
			}
		}
	}()
	go func() {
		<-ctx.Done()
		d.Close()
	}()
	buf := make([]byte, 64<<10)
	for {
		n, err := d.Read(buf)
		if n > 0 && conn.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
			return
		}
		if err != nil {
			return
		}
	}
}
