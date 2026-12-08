package valkey

import (
	"context"
	"sync/atomic"
)

// Pool spreads commands over several connections, for callers that run
// many at once (the state cache); each connection still runs one command
// at a time.
type Pool struct {
	clients []*Client
	next    atomic.Uint32
}

// NewPool returns a pool of size connections (at least 1); they connect on
// their first command.
func NewPool(opts Options, size int) *Pool {
	p := &Pool{clients: make([]*Client, max(size, 1))}
	for i := range p.clients {
		p.clients[i] = New(opts)
	}
	return p
}

// Do runs one command on the next connection.
func (p *Pool) Do(ctx context.Context, args ...string) (any, error) {
	c := p.clients[int(p.next.Add(1))%len(p.clients)]
	return c.Do(ctx, args...)
}

// Close drops every connection.
func (p *Pool) Close() error {
	for _, c := range p.clients {
		c.Close()
	}
	return nil
}
