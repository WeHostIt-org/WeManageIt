package server

import (
	"bufio"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"
)

// Sniff serves HTTPS and plain HTTP on one listener. Each connection's first
// byte decides: a TLS handshake record (0x16) is served with config, anything
// else as plain HTTP, which Core answers with a redirect to HTTPS (see
// PlainHTTP). So an old http:// bookmark, or a client that guessed the wrong
// scheme, gets a redirect instead of a protocol error.
//
// Connections are classified in their own goroutines, so a client that never
// sends anything cannot hold up others.
func Sniff(l net.Listener, config *tls.Config) net.Listener {
	s := &sniffer{Listener: l, config: config, conns: make(chan net.Conn), done: make(chan struct{})}
	go s.accept()
	return s
}

// sniffTimeout bounds how long a new connection may stay silent.
var sniffTimeout = 10 * time.Second

type sniffer struct {
	net.Listener
	config *tls.Config
	conns  chan net.Conn
	done   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	err    error
}

func (s *sniffer) accept() {
	for {
		c, err := s.Listener.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			s.mu.Lock()
			s.err = err
			s.mu.Unlock()
			s.Close()
			return
		}
		go s.classify(c)
	}
}

func (s *sniffer) classify(c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(sniffTimeout))
	r := bufio.NewReader(c)
	first, err := r.Peek(1)
	_ = c.SetReadDeadline(time.Time{})
	if err != nil {
		c.Close()
		return
	}
	var out net.Conn = &peeked{Conn: c, r: r}
	if first[0] == 0x16 {
		out = tls.Server(out, s.config)
	}
	select {
	case s.conns <- out:
	case <-s.done:
		c.Close()
	}
}

func (s *sniffer) Accept() (net.Conn, error) {
	select {
	case c := <-s.conns:
		return c, nil
	case <-s.done:
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.err != nil {
			return nil, s.err
		}
		return nil, net.ErrClosed
	}
}

func (s *sniffer) Close() error {
	var err error
	s.once.Do(func() {
		close(s.done)
		err = s.Listener.Close()
	})
	return err
}

// peeked is a connection whose first bytes were read ahead.
type peeked struct {
	net.Conn
	r *bufio.Reader
}

func (p *peeked) Read(b []byte) (int, error) { return p.r.Read(b) }
