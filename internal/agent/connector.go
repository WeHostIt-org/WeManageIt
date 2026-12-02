package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"wemanageit/internal/fileconnector"
	"wemanageit/internal/terminal"
)

// FileConnectorInfoTask asks which LAN connectors the agent may run and
// its addresses (fileconnector.Describe).
const FileConnectorInfoTask = "file-connector-info"

// connectors are the running LAN connectors, one per protocol: a new
// connection for a protocol replaces the running one.
type connectors struct {
	mu   sync.Mutex
	runs map[string]*connectorRun
}

type connectorRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// openConnector starts a LAN connector (docs/design/file-sharing.md §8):
// only with the -file-connector option for its protocol, on private
// addresses, and listening before Core hears it is ready. The returned
// session is the connection's SFTP to Core.
func (c *Client) openConnector(ctx context.Context, spec terminal.Spec) (terminal.Session, error) {
	if spec.Connector == nil {
		return nil, errors.New("Invalid connector request")
	}
	s := *spec.Connector
	if _, _, err := fileconnector.Check(s, c.config.FileConnector); err != nil {
		return nil, err
	}
	c.conns.mu.Lock()
	if c.conns.runs == nil {
		c.conns.runs = map[string]*connectorRun{}
	}
	old := c.conns.runs[s.Protocol]
	c.conns.mu.Unlock()
	if old != nil {
		old.cancel()
		select {
		case <-old.done:
		case <-time.After(10 * time.Second):
			return nil, errors.New("The previous connector did not stop in time")
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	l, err := fileconnector.Listen(runCtx, s, c.config.FileConnector)
	if err != nil {
		cancel()
		return nil, err
	}
	run := &connectorRun{cancel: cancel, done: make(chan struct{})}
	c.conns.mu.Lock()
	c.conns.runs[s.Protocol] = run
	c.conns.mu.Unlock()
	core, mine := net.Pipe()
	go func() {
		defer close(run.done)
		defer cancel()
		if err := l.Serve(runCtx, mine); err != nil {
			slog.ErrorContext(ctx, "File connector failed", "protocol", s.Protocol, "error", err)
		}
		c.conns.mu.Lock()
		if c.conns.runs[s.Protocol] == run {
			delete(c.conns.runs, s.Protocol)
		}
		c.conns.mu.Unlock()
	}()
	slog.InfoContext(ctx, "File connector listening", "protocol", s.Protocol, "addr", s.Listen, "allow_cidrs", s.AllowCIDRs)
	return pipeSession{core}, nil
}

// pipeSession is the agent's end of the connector's SFTP pipe.
type pipeSession struct{ io.ReadWriteCloser }

func (pipeSession) Resize(int, int) error { return nil }
func (pipeSession) ExitCode() int         { return 0 }

func (c *Client) fileConnectorInfo(out io.Writer) error {
	body, err := json.Marshal(fileconnector.Describe{Protocols: append([]string{}, c.config.FileConnector...), Interfaces: fileconnector.Interfaces()})
	if err != nil {
		return err
	}
	_, err = out.Write(body)
	return err
}
