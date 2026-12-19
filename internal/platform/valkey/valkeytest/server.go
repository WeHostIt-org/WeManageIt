// Package valkeytest is an in-memory fake of the Valkey commands Core uses,
// for tests: AUTH (with or without a username), PING, CLIENT SETNAME and
// LIST, INFO (and INFO all), the rate limit, count and mark scripts, SELECT, the string
// commands GET, MGET, SET (EX, PX, NX, XX), MSET, DEL, INCR, INCRBY, EXPIRE,
// PEXPIRE, TTL, KEYS and SCAN (COUNT is how many keys a call looks at, as in
// Valkey, so a call may return none), the set commands SADD, SREM, SMEMBERS
// and SCARD, PUBLISH, SUBSCRIBE and PSUBSCRIBE, and the monitoring
// commands SLOWLOG GET and LEN, LATENCY LATEST and PUBSUB CHANNELS, NUMSUB
// and NUMPAT.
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
	total    int
	slow     []any
	slowID   int64
	latency  []any
	// Refuse lists commands ("SLOWLOG", "CLIENT LIST") answered with NOPERM,
	// as for a user whose ACL leaves them out.
	Refuse map[string]bool
	// Extra lines are added to INFO's reply, such as "evicted_keys:3".
	Extra []string
}

// Slow adds a slow log entry, as a command slower than the threshold would.
func (s *Server) Slow(micros int64, client, name string, args ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.slowID++
	list := make([]any, len(args))
	for i, a := range args {
		list[i] = a
	}
	s.slow = append([]any{[]any{s.slowID, time.Now().Unix(), micros, list, client, name}}, s.slow...)
}

// Latency adds a LATENCY LATEST event.
func (s *Server) Latency(event string, latestMs, maxMs int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latency = append(s.latency, []any{event, time.Now().Unix(), latestMs, maxMs})
}

func (s *Server) refused(args []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := strings.ToUpper(args[0])
	if len(args) > 1 && s.Refuse[name+" "+strings.ToUpper(args[1])] {
		return true
	}
	return s.Refuse[name]
}

// info is INFO's reply; all adds commandstats and errorstats, as INFO all
// does.
func (s *Server) info(all bool) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, channels, patterns := len(s.conns), map[string]bool{}, 0
	for _, c := range s.conns {
		for ch := range c.subs {
			channels[ch] = true
		}
		patterns += len(c.patterns)
	}
	keys := 0
	for _, db := range s.data {
		keys += len(db)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Server\r\nredis_version:7.2.4\r\nvalkey_version:9.1.3\r\nserver_mode:standalone\r\nuptime_in_seconds:42\r\n# Clients\r\nconnected_clients:%d\r\nblocked_clients:0\r\nmaxclients:10000\r\n", n)
	b.WriteString("# Memory\r\nused_memory:1048576\r\nused_memory_human:1.00M\r\nused_memory_rss:4194304\r\nused_memory_peak:2097152\r\nmaxmemory:268435456\r\nmaxmemory_human:256.00M\r\nmaxmemory_policy:noeviction\r\nmem_fragmentation_ratio:4.00\r\n")
	b.WriteString("# Persistence\r\nrdb_changes_since_last_save:3\r\nrdb_bgsave_in_progress:0\r\nrdb_last_save_time:1800000000\r\nrdb_last_bgsave_status:ok\r\naof_enabled:1\r\naof_rewrite_in_progress:0\r\naof_last_bgrewrite_status:ok\r\naof_last_write_status:ok\r\n")
	fmt.Fprintf(&b, "# Stats\r\ntotal_connections_received:%d\r\ntotal_commands_processed:%d\r\ninstantaneous_ops_per_sec:12\r\ntotal_net_input_bytes:%d\r\ntotal_net_output_bytes:%d\r\ninstantaneous_input_kbps:0.50\r\ninstantaneous_output_kbps:1.25\r\nrejected_connections:0\r\nexpired_keys:0\r\nevicted_keys:0\r\nkeyspace_hits:%d\r\nkeyspace_misses:%d\r\npubsub_channels:%d\r\npubsub_patterns:%d\r\ntotal_error_replies:0\r\n",
		n, s.total, s.total*40, s.total*90, s.Commands["GET"], s.Commands["MGET"], len(channels), patterns)
	b.WriteString("# Replication\r\nrole:master\r\nconnected_slaves:0\r\nmaster_repl_offset:0\r\n")
	if all {
		b.WriteString("# Commandstats\r\n")
		names := make([]string, 0, len(s.Commands))
		for c := range s.Commands {
			names = append(names, c)
		}
		sort.Strings(names)
		for _, c := range names {
			calls := s.Commands[c]
			fmt.Fprintf(&b, "cmdstat_%s:calls=%d,usec=%d,usec_per_call=%.2f,rejected_calls=0,failed_calls=0\r\n", strings.ToLower(c), calls, calls*3, 3.0)
		}
		b.WriteString("# Errorstats\r\n")
	}
	if keys > 0 {
		fmt.Fprintf(&b, "# Keyspace\r\ndb0:keys=%d,expires=0,avg_ttl=0\r\n", keys)
	}
	for _, l := range s.Extra {
		b.WriteString(l + "\r\n")
	}
	return b.String()
}

func (s *Server) slowlog(args []string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case len(args) == 3 && strings.EqualFold(args[1], "GET"):
		n, err := strconv.Atoi(args[2])
		if err != nil {
			return valkey.Error("ERR value is not an integer or out of range")
		}
		return append([]any{}, s.slow[:min(n, len(s.slow))]...)
	case len(args) == 2 && strings.EqualFold(args[1], "LEN"):
		return len(s.slow)
	}
	return valkey.Error("ERR unknown subcommand")
}

func (s *Server) pubsub(args []string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	counts, patterns := map[string]int{}, 0
	for _, c := range s.conns {
		for ch := range c.subs {
			counts[ch]++
		}
		patterns += len(c.patterns)
	}
	switch strings.ToUpper(cmdArg(args, 1)) {
	case "CHANNELS":
		names := make([]string, 0, len(counts))
		for ch := range counts {
			names = append(names, ch)
		}
		sort.Strings(names)
		return anyList(names)
	case "NUMSUB":
		out := []any{}
		for _, ch := range args[2:] {
			out = append(out, ch, counts[ch])
		}
		return out
	case "NUMPAT":
		return patterns
	}
	return valkey.Error("ERR unknown subcommand")
}

type entry struct {
	value   string
	set     map[string]bool // a set's members (SADD); nil for a string
	expires time.Time
}

type client struct {
	name     string
	last     string
	since    time.Time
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
		cl := &client{subs: map[string]bool{}, patterns: map[string]bool{}, since: time.Now()}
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
		s.total++
		if cmd != "CLIENT" {
			cl.last = strings.ToLower(cmd)
		}
		s.mu.Unlock()
		if !authed && cmd != "AUTH" {
			reply(valkey.Error("NOAUTH Authentication required."))
			continue
		}
		if s.refused(args) {
			reply(valkey.Error("NOPERM User default has no permissions to run the '" + strings.ToLower(args[0]) + "' command"))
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
					cmd := o.last
					if o == cl {
						cmd = "client|list"
					}
					fmt.Fprintf(&b, "id=%d addr=127.0.0.1:%d laddr=127.0.0.1:6379 fd=8 name=%s age=%d idle=0 flags=N db=%d sub=%d psub=%d qbuf=0 omem=0 tot-mem=1946 cmd=%s user=default\n",
						i, 40000+i, o.name, int(time.Since(o.since).Seconds()), o.db, len(o.subs), len(o.patterns), cmpOr(cmd, "NULL"))
				}
				s.mu.Unlock()
				out = b.String()
			default:
				out = valkey.Error("ERR unknown subcommand")
			}
		case "INFO":
			out = s.info(len(args) > 1 && (strings.EqualFold(args[1], "all") || strings.EqualFold(args[1], "everything")))
		case "SLOWLOG":
			out = s.slowlog(args)
		case "LATENCY":
			if len(args) == 2 && strings.EqualFold(args[1], "LATEST") {
				s.mu.Lock()
				list := append([]any{}, s.latency...)
				s.mu.Unlock()
				out = list
			} else {
				out = valkey.Error("ERR unknown subcommand")
			}
		case "PUBSUB":
			out = s.pubsub(args)
		case "EVAL":
			if len(args) > 1 && (args[1] == valkey.CountScript || args[1] == valkey.MarkScript) {
				out = s.script(cl, args)
				break
			}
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
		case "SELECT", "GET", "SET", "DEL", "INCR", "INCRBY", "EXPIRE", "PEXPIRE", "TTL", "KEYS", "SCAN", "MGET", "MSET", "SADD", "SREM", "SMEMBERS", "SCARD":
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

// script runs CountScript or MarkScript as Valkey would, in one step.
func (s *Server) script(cl *client, args []string) any {
	if args[1] == valkey.CountScript {
		if len(args) != 6 {
			return valkey.Error("ERR wrong number of arguments")
		}
		n := s.serveData(cl, []string{"INCRBY", args[3], args[4]})
		if _, ok := n.(int64); ok {
			s.serveData(cl, []string{"EXPIRE", args[3], args[5]})
		}
		return n
	}
	if len(args) != 7 {
		return valkey.Error("ERR wrong number of arguments")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	db := s.db(cl.db)
	seq, err := strconv.ParseInt(args[4], 10, 64)
	ms, err2 := strconv.ParseInt(args[6], 10, 64)
	if err != nil || err2 != nil {
		return valkey.Error("ERR value is not an integer")
	}
	if e, ok := db[args[3]]; ok && (e.expires.IsZero() || time.Now().Before(e.expires)) {
		if head, _, found := strings.Cut(e.value, "."); found {
			if cur, err := strconv.ParseInt(head, 10, 64); err == nil && cur >= seq {
				return int64(0)
			}
		}
	}
	db[args[3]] = entry{value: args[4] + "." + args[5], expires: time.Now().Add(time.Duration(ms) * time.Millisecond)}
	return int64(1)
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
	case "EXPIRE", "PEXPIRE":
		n, err := strconv.ParseInt(cmdArg(args, 2), 10, 64)
		if err != nil || len(args) != 3 {
			return valkey.Error("ERR value is not an integer or out of range")
		}
		e, ok := db[args[1]]
		if !ok {
			return 0
		}
		unit := time.Second
		if cmd == "PEXPIRE" {
			unit = time.Millisecond
		}
		e.expires = now.Add(time.Duration(n) * unit)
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
		// As in Valkey, COUNT is how many keys one call looks at, not how
		// many it returns: a call may return none of the matching keys and
		// a cursor to go on with.
		all := matching(db, "*")
		end := min(cursor+count, len(all))
		next := "0"
		if end < len(all) {
			next = strconv.Itoa(end)
		}
		found := []string{}
		for _, k := range all[min(cursor, len(all)):end] {
			if ok, _ := path.Match(pattern, k); ok {
				found = append(found, k)
			}
		}
		return []any{next, anyList(found)}
	case "MSET":
		if len(args) < 3 || len(args)%2 != 1 {
			return wrong
		}
		for i := 1; i < len(args); i += 2 {
			db[args[i]] = entry{value: args[i+1]}
		}
		return valkey.Status("OK")
	case "SADD", "SREM":
		if len(args) < 3 {
			return wrong
		}
		e := db[args[1]]
		if e.set == nil {
			if e.value != "" {
				return valkey.Error("WRONGTYPE Operation against a key holding the wrong kind of value")
			}
			e.set = map[string]bool{}
		}
		n := int64(0)
		for _, m := range args[2:] {
			if cmd == "SADD" && !e.set[m] {
				e.set[m] = true
				n++
			} else if cmd == "SREM" && e.set[m] {
				delete(e.set, m)
				n++
			}
		}
		if len(e.set) == 0 {
			delete(db, args[1])
		} else {
			db[args[1]] = e
		}
		return n
	case "SMEMBERS":
		if len(args) != 2 {
			return wrong
		}
		members := []string{}
		for m := range db[args[1]].set {
			members = append(members, m)
		}
		sort.Strings(members)
		return anyList(members)
	case "SCARD":
		if len(args) != 2 {
			return wrong
		}
		return int64(len(db[args[1]].set))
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
