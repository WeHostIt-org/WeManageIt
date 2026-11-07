// Package valkeytest is an in-memory fake of the Valkey commands Core uses,
// for tests: AUTH (with or without a username), PING, CLIENT SETNAME and
// LIST, INFO, the rate limit script, SELECT, the string commands GET, MGET,
// SET (EX, PX, NX, XX), DEL, INCR, INCRBY, EXPIRE, TTL, KEYS and SCAN,
// PUBLISH, SUBSCRIBE and PSUBSCRIBE.
package valkeytest

import (
	"bufio"
	"fmt"
	"net"
	"path"
	"sort"
	"strconv"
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
	// Username, when set, is the only user AUTH accepts with the password,
	// as AUTH username password.
	Username string

	ln     net.Listener
	mu     sync.Mutex
	conns  map[net.Conn]*client
	hits   map[string][]time.Time
	data   map[int]map[string]entry
	closed bool
	// Commands counts the commands served, by name.
	Commands map[string]int
}

type entry struct {
	value   string
	expires time.Time
}

type client struct {
	name     string
	db       int
	subs     map[string]bool
	patterns map[string]bool
	writes   sync.Mutex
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
	s := &Server{Addr: ln.Addr().String(), Password: password, ln: ln, conns: map[net.Conn]*client{}, hits: map[string][]time.Time{},
		data: map[int]map[string]entry{}, Commands: map[string]int{}}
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
		cl := &client{subs: map[string]bool{}, patterns: map[string]bool{}}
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
			if (s.Username == "" && len(args) == 2 && args[1] == s.Password) || (len(args) == 3 && args[1] == cmpOr(s.Username, "default") && args[2] == s.Password) {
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
		case "SUBSCRIBE", "PSUBSCRIBE":
			for _, ch := range args[1:] {
				s.mu.Lock()
				if cmd == "SUBSCRIBE" {
					cl.subs[ch] = true
				} else {
					cl.patterns[ch] = true
				}
				count := len(cl.subs) + len(cl.patterns)
				s.mu.Unlock()
				if !reply([]any{strings.ToLower(cmd), ch, count}) {
					return
				}
			}
			continue
		case "SELECT", "GET", "SET", "DEL", "INCR", "INCRBY", "EXPIRE", "TTL", "KEYS", "SCAN", "MGET":
			out = s.serveData(cl, args)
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
	type delivery struct {
		c   net.Conn
		msg []any
	}
	s.mu.Lock()
	var to []delivery
	for c, cl := range s.conns {
		if cl.subs[channel] {
			to = append(to, delivery{c, []any{"message", channel, message}})
		}
		for p := range cl.patterns {
			if ok, _ := path.Match(p, channel); ok {
				to = append(to, delivery{c, []any{"pmessage", p, channel, message}})
			}
		}
	}
	s.mu.Unlock()
	for _, d := range to {
		s.mu.Lock()
		cl := s.conns[d.c]
		s.mu.Unlock()
		if cl == nil {
			continue
		}
		cl.writes.Lock()
		_ = valkey.WriteValue(d.c, d.msg)
		cl.writes.Unlock()
	}
	return len(to)
}

// Set stores a value in database 0, for tests that seed the fake.
func (s *Server) Set(key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.db(0)[key] = entry{value: value}
}

// db is a database's keys; s.mu is held.
func (s *Server) db(n int) map[string]entry {
	if s.data[n] == nil {
		s.data[n] = map[string]entry{}
	}
	return s.data[n]
}

// serveData serves SELECT and the string commands.
func (s *Server) serveData(cl *client, args []string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	cmd := strings.ToUpper(args[0])
	db := s.db(cl.db)
	now := time.Now()
	for k, e := range db {
		if !e.expires.IsZero() && now.After(e.expires) {
			delete(db, k)
		}
	}
	wrong := valkey.Error("ERR wrong number of arguments for '" + strings.ToLower(cmd) + "' command")
	switch cmd {
	case "SELECT":
		n, err := strconv.Atoi(cmdArg(args, 1))
		if err != nil || len(args) != 2 || n < 0 || n > 15 {
			return valkey.Error("ERR DB index is out of range")
		}
		cl.db = n
		return valkey.Status("OK")
	case "GET":
		if len(args) != 2 {
			return wrong
		}
		if e, ok := db[args[1]]; ok {
			return e.value
		}
		return nil
	case "SET":
		if len(args) < 3 {
			return wrong
		}
		e, exists := db[args[1]]
		next := entry{value: args[2]}
		for i := 3; i < len(args); i++ {
			switch strings.ToUpper(args[i]) {
			case "NX":
				if exists {
					return nil
				}
			case "XX":
				if !exists {
					return nil
				}
			case "KEEPTTL":
				next.expires = e.expires
			case "EX", "PX":
				n, err := strconv.ParseInt(cmdArg(args, i+1), 10, 64)
				if err != nil || n <= 0 {
					return valkey.Error("ERR invalid expire time in 'set' command")
				}
				unit := time.Second
				if strings.EqualFold(args[i], "PX") {
					unit = time.Millisecond
				}
				next.expires = now.Add(time.Duration(n) * unit)
				i++
			default:
				return valkey.Error("ERR syntax error")
			}
		}
		db[args[1]] = next
		return valkey.Status("OK")
	case "DEL":
		if len(args) < 2 {
			return wrong
		}
		n := 0
		for _, k := range args[1:] {
			if _, ok := db[k]; ok {
				delete(db, k)
				n++
			}
		}
		return n
	case "INCR", "INCRBY":
		by := int64(1)
		if cmd == "INCRBY" {
			var err error
			if by, err = strconv.ParseInt(cmdArg(args, 2), 10, 64); err != nil || len(args) != 3 {
				return valkey.Error("ERR value is not an integer or out of range")
			}
		} else if len(args) != 2 {
			return wrong
		}
		e := db[args[1]]
		cur := int64(0)
		if e.value != "" {
			var err error
			if cur, err = strconv.ParseInt(e.value, 10, 64); err != nil {
				return valkey.Error("ERR value is not an integer or out of range")
			}
		}
		e.value = strconv.FormatInt(cur+by, 10)
		db[args[1]] = e
		return cur + by
	case "EXPIRE":
		n, err := strconv.ParseInt(cmdArg(args, 2), 10, 64)
		if err != nil || len(args) != 3 {
			return valkey.Error("ERR value is not an integer or out of range")
		}
		e, ok := db[args[1]]
		if !ok {
			return 0
		}
		e.expires = now.Add(time.Duration(n) * time.Second)
		db[args[1]] = e
		return 1
	case "TTL":
		e, ok := db[cmdArg(args, 1)]
		switch {
		case !ok:
			return -2
		case e.expires.IsZero():
			return -1
		}
		return int64(e.expires.Sub(now).Round(time.Second) / time.Second)
	case "KEYS":
		if len(args) != 2 {
			return wrong
		}
		return anyList(matching(db, args[1]))
	case "SCAN":
		// The cursor is an offset into the sorted keys.
		cursor, err := strconv.Atoi(cmdArg(args, 1))
		if err != nil || cursor < 0 {
			return valkey.Error("ERR invalid cursor")
		}
		pattern, count := "*", 10
		for i := 2; i+1 < len(args); i += 2 {
			switch strings.ToUpper(args[i]) {
			case "MATCH":
				pattern = args[i+1]
			case "COUNT":
				if count, err = strconv.Atoi(args[i+1]); err != nil || count < 1 {
					return valkey.Error("ERR syntax error")
				}
			default:
				return valkey.Error("ERR syntax error")
			}
		}
		keys := matching(db, pattern)
		end := min(cursor+count, len(keys))
		next := "0"
		if end < len(keys) {
			next = strconv.Itoa(end)
		}
		return []any{next, anyList(keys[min(cursor, len(keys)):end])}
	case "MGET":
		if len(args) < 2 {
			return wrong
		}
		out := make([]any, len(args)-1)
		for i, k := range args[1:] {
			if e, ok := db[k]; ok {
				out[i] = e.value
			}
		}
		return out
	}
	return valkey.Error("ERR unknown command")
}

// matching lists a database's keys that match a pattern, sorted.
func matching(db map[string]entry, pattern string) []string {
	out := []string{}
	for k := range db {
		if ok, _ := path.Match(pattern, k); ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func anyList(keys []string) []any {
	out := make([]any, len(keys))
	for i, k := range keys {
		out[i] = k
	}
	return out
}

func cmdArg(args []string, i int) string {
	if i < len(args) {
		return args[i]
	}
	return ""
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
