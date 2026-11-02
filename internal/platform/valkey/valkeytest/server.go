// Package valkeytest is an in-memory fake of the Valkey commands Core uses,
// for tests: AUTH, PING, CLIENT SETNAME and LIST, INFO, the rate limit
// script, PUBLISH and SUBSCRIBE.
package valkeytest

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform/valkey"
)

// Server is a fake Valkey server.
type Server struct {
	Addr     string
	Password string

	ln     net.Listener
	mu     sync.Mutex
	conns  map[net.Conn]*client
	hits   map[string][]time.Time
	closed bool
	// Commands counts the commands served, by name.
	Commands map[string]int
}

type client struct {
	name   string
	subs   map[string]bool
	writes sync.Mutex
}

// Start serves on a loopback port until the test ends.
func Start(t testing.TB, password string) *Server {
	t.Helper()
	s, err := Listen("127.0.0.1:0", password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// Listen serves on addr until Close.
func Listen(addr, password string) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &Server{Addr: ln.Addr().String(), Password: password, ln: ln, conns: map[net.Conn]*client{}, hits: map[string][]time.Time{}, Commands: map[string]int{}}
	go s.accept()
	return s, nil
}

// Close stops the server and drops every connection, as if it went away.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.ln.Close()
}

// Count is how many times a command was served.
func (s *Server) Count(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Commands[strings.ToUpper(name)]
}

func (s *Server) accept() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			c.Close()
			return
		}
		cl := &client{subs: map[string]bool{}}
		s.conns[c] = cl
		s.mu.Unlock()
		go s.serve(c, cl)
	}
}

func (s *Server) serve(c net.Conn, cl *client) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
		c.Close()
	}()
	r := bufio.NewReader(c)
	authed := s.Password == ""
	reply := func(v any) bool {
		cl.writes.Lock()
		defer cl.writes.Unlock()
		return valkey.WriteValue(c, v) == nil
	}
	for {
		v, err := valkey.ReadValue(r)
		if err != nil {
			return
		}
		parts, _ := v.([]any)
		if len(parts) == 0 {
			return
		}
		args := make([]string, len(parts))
		for i, p := range parts {
			args[i], _ = p.(string)
		}
		cmd := strings.ToUpper(args[0])
		s.mu.Lock()
		s.Commands[cmd]++
		s.mu.Unlock()
		if !authed && cmd != "AUTH" {
			reply(valkey.Error("NOAUTH Authentication required."))
			continue
		}
		var out any
		switch cmd {
		case "AUTH":
			if len(args) == 2 && args[1] == s.Password {
				authed, out = true, valkey.Status("OK")
			} else {
				out = valkey.Error("WRONGPASS invalid username-password pair or user is disabled.")
			}
		case "PING":
			out = valkey.Status("PONG")
		case "CLIENT":
			switch {
			case len(args) == 3 && strings.EqualFold(args[1], "SETNAME"):
				s.mu.Lock()
				cl.name = args[2]
				s.mu.Unlock()
				out = valkey.Status("OK")
			case len(args) >= 2 && strings.EqualFold(args[1], "LIST"):
				var b strings.Builder
				s.mu.Lock()
				i := 0
				for _, o := range s.conns {
					i++
					fmt.Fprintf(&b, "id=%d addr=127.0.0.1:1 name=%s db=0\n", i, o.name)
				}
				s.mu.Unlock()
				out = b.String()
			default:
				out = valkey.Error("ERR unknown subcommand")
			}
		case "INFO":
			s.mu.Lock()
			n := len(s.conns)
			s.mu.Unlock()
			out = fmt.Sprintf("# Server\r\nvalkey_version:9.1.3\r\nuptime_in_seconds:42\r\n# Clients\r\nconnected_clients:%d\r\n# Memory\r\nused_memory:1048576\r\nused_memory_human:1.00M\r\nmaxmemory:268435456\r\nmaxmemory_human:256.00M\r\nmaxmemory_policy:noeviction\r\n# Persistence\r\naof_enabled:1\r\n", n)
		case "EVAL":
			if len(args) != 7 || args[1] != valkey.LimitScript {
				out = valkey.Error("ERR unsupported script")
				break
			}
			var window, max int
			fmt.Sscan(args[4], &window)
			fmt.Sscan(args[5], &max)
			out = s.limit(args[3], max, time.Duration(window)*time.Millisecond)
		case "PUBLISH":
			if len(args) != 3 {
				out = valkey.Error("ERR wrong number of arguments")
				break
			}
			out = s.publish(args[1], args[2])
		case "SUBSCRIBE":
			for _, ch := range args[1:] {
				s.mu.Lock()
				cl.subs[ch] = true
				count := len(cl.subs)
				s.mu.Unlock()
				if !reply([]any{"subscribe", ch, count}) {
					return
				}
			}
			continue
		default:
			out = valkey.Error("ERR unknown command '" + args[0] + "'")
		}
		if !reply(out) {
			return
		}
	}
}

func (s *Server) limit(key string, max int, window time.Duration) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	kept := []time.Time{}
	for _, t := range s.hits[key] {
		if now.Sub(t) < window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= max {
		s.hits[key] = kept
		return 1
	}
	s.hits[key] = append(kept, now)
	return 0
}

func (s *Server) publish(channel, message string) int {
	s.mu.Lock()
	var to []net.Conn
	for c, cl := range s.conns {
		if cl.subs[channel] {
			to = append(to, c)
		}
	}
	s.mu.Unlock()
	for _, c := range to {
		s.mu.Lock()
		cl := s.conns[c]
		s.mu.Unlock()
		if cl == nil {
			continue
		}
		cl.writes.Lock()
		_ = valkey.WriteValue(c, []any{"message", channel, message})
		cl.writes.Unlock()
	}
	return len(to)
}
