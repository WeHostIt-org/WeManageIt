package databases

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform/valkey"
)

// ValkeyDetail is what a watched Valkey (or Redis) sample adds to the
// overview's numbers: commands, clients, the slow log, latency events,
// pub/sub and replicas. Like PostgresDetail it is live only: older samples
// in a viewer's history carry none of it, and it is never stored.
type ValkeyDetail struct {
	// Commands are INFO commandstats, busiest first, with the change since
	// the previous reading.
	Commands []Command `json:"commands"`
	// Clients are CLIENT LIST rows (the monitor's own connection left out),
	// at most ClientsMax; ClientsTotal counts them all. ClientsProblem says
	// why there are none (too many to list, or not allowed).
	Clients        []ValkeyClient `json:"clients"`
	ClientsTotal   int            `json:"clientsTotal"`
	ClientsProblem string         `json:"clientsProblem,omitempty"`
	SlowLog        SlowLog        `json:"slowLog"`
	// Latency are LATENCY LATEST's events; empty when latency monitoring is
	// off (latency-monitor-threshold 0) or nothing passed it.
	Latency        []LatencyEvent `json:"latency"`
	LatencyProblem string         `json:"latencyProblem,omitempty"`
	PubSub         PubSub         `json:"pubsub"`
	// Replicas are the replicas connected to this server (a primary).
	Replicas []Replica `json:"replicas"`
}

// Command is one command's statistics since the server started (or
// CONFIG RESETSTAT).
type Command struct {
	Name          string  `json:"name"`
	Calls         float64 `json:"calls"`
	Usec          float64 `json:"usec"`
	UsecPerCall   float64 `json:"usecPerCall"`
	RejectedCalls float64 `json:"rejectedCalls"`
	FailedCalls   float64 `json:"failedCalls"`
	// CallsPerSecond and UsecPerSecond are the change since the previous
	// reading; null for the first and after a reset.
	CallsPerSecond *float64 `json:"callsPerSecond"`
	UsecPerSecond  *float64 `json:"usecPerSecond"`
}

// ValkeyClient is one connection.
type ValkeyClient struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Addr is the client's address and port, shown only to people who may
	// see client addresses (AddrHidden says one was hidden).
	Addr       string `json:"addr,omitempty"`
	AddrHidden bool   `json:"addrHidden,omitempty"`
	User       string `json:"user,omitempty"`
	AgeSeconds int64  `json:"ageSeconds"`
	IdleSecond int64  `json:"idleSeconds"`
	DB         int    `json:"db"`
	// Command is the last command run, such as get or client|list.
	Command string `json:"command"`
	Flags   string `json:"flags"`
	// QueryBuffer, OutputMemory and TotalMemory are bytes.
	QueryBuffer   int64 `json:"queryBuffer"`
	OutputMemory  int64 `json:"outputMemory"`
	TotalMemory   int64 `json:"totalMemory"`
	Subscriptions int64 `json:"subscriptions"`
	// WeManageIt marks connections a WeManageIt opened (names starting
	// with wmi).
	WeManageIt bool `json:"weManageIt,omitempty"`
}

// SlowLog is the recent SLOWLOG entries, newest first.
type SlowLog struct {
	Entries []SlowEntry `json:"entries"`
	// Length is how many entries the server keeps now.
	Length  int64  `json:"length"`
	Problem string `json:"problem,omitempty"`
}

// SlowEntry is one slow command.
type SlowEntry struct {
	ID             int64     `json:"id"`
	At             time.Time `json:"at"`
	DurationMicros int64     `json:"durationMicros"`
	// Command is the command's name; Args its arguments, which hold key
	// names and values: they are masked (ArgsMasked) for people who may not
	// see sensitive data.
	Command      string   `json:"command"`
	Args         []string `json:"args"`
	ArgsMasked   bool     `json:"argsMasked,omitempty"`
	Client       string   `json:"client,omitempty"`
	ClientHidden bool     `json:"clientHidden,omitempty"`
	ClientName   string   `json:"clientName,omitempty"`
}

// LatencyEvent is one LATENCY LATEST event.
type LatencyEvent struct {
	Event    string    `json:"event"`
	At       time.Time `json:"at"`
	LatestMs int64     `json:"latestMs"`
	MaxMs    int64     `json:"maxMs"`
}

// PubSub is the server's publish and subscribe use. Channel names can hold
// names or IDs of people: they are shown only to people who may see
// sensitive data (NamesHidden says they were left out).
type PubSub struct {
	Channels    int64          `json:"channels"`
	Patterns    int64          `json:"patterns"`
	Top         []ChannelCount `json:"top"`
	NamesHidden bool           `json:"namesHidden,omitempty"`
	Problem     string         `json:"problem,omitempty"`
}

// ChannelCount is a channel and its subscribers.
type ChannelCount struct {
	Channel     string `json:"channel"`
	Subscribers int64  `json:"subscribers"`
}

// Replica is a replica connected to this primary.
type Replica struct {
	Name       string   `json:"name"`
	Addr       string   `json:"addr,omitempty"`
	AddrHidden bool     `json:"addrHidden,omitempty"`
	State      string   `json:"state"`
	Offset     float64  `json:"offset"`
	LagBytes   *float64 `json:"lagBytes"`
	LagSeconds *float64 `json:"lagSeconds"`
}

// Limits of the live Valkey view.
const (
	ClientsMax = 200
	// clientsListMax is the most connections CLIENT LIST is run for: past
	// it the reply grows too large to read every second.
	clientsListMax = 1000
	slowLogMax     = 32
	channelsShown  = 50
	// channelsListMax is the most channels PUBSUB CHANNELS is run for.
	channelsListMax = 1000
)

type valkeyReader struct {
	client *valkey.Client
	engine string
	// cmdPrev is the previous commandstats reading by command, and when.
	cmdPrev   map[string][2]float64
	cmdPrevAt time.Time
	now       func() time.Time
}

func (v *valkeyReader) close() { _ = v.client.Close() }

// Gauges and counters read from INFO.
var (
	valkeyGauges = []string{"connected_clients", "blocked_clients", "maxclients", "used_memory", "used_memory_rss", "used_memory_peak", "maxmemory",
		"mem_fragmentation_ratio", "instantaneous_ops_per_sec", "instantaneous_input_kbps", "instantaneous_output_kbps", "connected_slaves",
		"master_repl_offset", "rdb_changes_since_last_save", "rdb_last_save_time", "rdb_bgsave_in_progress", "aof_rewrite_in_progress",
		"master_last_io_seconds_ago", "master_link_down_since_seconds", "pubsub_channels", "pubsub_patterns", "latest_fork_usec"}
	valkeyCounters = []string{"total_commands_processed", "total_net_input_bytes", "total_net_output_bytes", "keyspace_hits", "keyspace_misses",
		"evicted_keys", "expired_keys", "rejected_connections", "total_connections_received", "total_error_replies"}
	valkeyInfo = []string{"maxmemory_policy", "aof_enabled", "rdb_last_bgsave_status", "aof_last_write_status", "aof_last_bgrewrite_status",
		"master_link_status", "redis_mode", "server_mode", "mem_allocator"}
)

// valkeyGrant is the ACL change that gives a monitoring user every command
// the live view runs.
func valkeyGrant() string { return "ACL SETUSER <user> " + valkey.MonitorACL }

func (v *valkeyReader) read(ctx context.Context, opt readOptions) (*Sample, error) {
	// INFO all has every section the page shows, commandstats and
	// errorstats included; it reads no keys.
	raw, err := v.client.Monitor(ctx, "INFO", "all")
	if err != nil {
		if noPerm(err) {
			return &Sample{Engine: v.engine, Missing: []Missing{{What: "INFO, which every reading needs", Grant: valkeyGrant()}}}, fmt.Errorf("the login may not run INFO: %w", err)
		}
		return nil, err
	}
	text, _ := raw.(string)
	info := valkey.Info(text)
	s := valkeySample(v.engine, info)
	if !opt.Detail {
		return s, nil
	}
	now := time.Now
	if v.now != nil {
		now = v.now
	}
	d := &ValkeyDetail{Commands: v.commands(info, now()), Clients: []ValkeyClient{}, Latency: []LatencyEvent{}, Replicas: replicas(info)}
	d.SlowLog.Entries = []SlowEntry{}
	d.PubSub = PubSub{Channels: int64(s.Gauges["pubsub_channels"]), Patterns: int64(s.Gauges["pubsub_patterns"]), Top: []ChannelCount{}}
	missing := false
	refused := func(err error) string {
		if noPerm(err) {
			missing = true
			return "The login may not run this command."
		}
		return "Could not read: " + scrub(err)
	}
	// Each part is optional: one the login may not run, or one that fails,
	// says so and leaves the rest. A connection error ends the reading.
	part := func(err error) error {
		var e valkey.Error
		if err == nil || errors.As(err, &e) {
			return nil
		}
		return err
	}
	if n := int(s.Gauges["connected_clients"]); n > clientsListMax {
		d.ClientsTotal, d.ClientsProblem = n, fmt.Sprintf("%d connections are too many to list every few seconds; the list is shown up to %d.", n, clientsListMax)
	} else {
		raw, err := v.client.Monitor(ctx, "CLIENT", "LIST")
		if err := part(err); err != nil {
			return nil, err
		}
		if err != nil {
			d.ClientsProblem = refused(err)
		} else {
			text, _ := raw.(string)
			d.Clients, d.ClientsTotal = clientList(text)
		}
	}
	if raw, err := v.client.Monitor(ctx, "SLOWLOG", "GET", strconv.Itoa(slowLogMax)); part(err) != nil {
		return nil, err
	} else if err != nil {
		d.SlowLog.Problem = refused(err)
	} else {
		d.SlowLog.Entries = slowEntries(raw)
		if n, err := v.client.Monitor(ctx, "SLOWLOG", "LEN"); err == nil {
			d.SlowLog.Length, _ = n.(int64)
		} else if part(err) != nil {
			return nil, err
		}
	}
	if raw, err := v.client.Monitor(ctx, "LATENCY", "LATEST"); part(err) != nil {
		return nil, err
	} else if err != nil {
		d.LatencyProblem = refused(err)
	} else {
		d.Latency = latencyEvents(raw)
	}
	if d.PubSub.Channels > 0 && d.PubSub.Channels <= channelsListMax {
		raw, err := v.client.Monitor(ctx, "PUBSUB", "CHANNELS")
		if part(err) != nil {
			return nil, err
		}
		if err != nil {
			d.PubSub.Problem = refused(err)
		} else if names := stringList(raw); len(names) > 0 {
			sort.Strings(names)
			if len(names) > channelsShown {
				names = names[:channelsShown]
			}
			raw, err := v.client.Monitor(ctx, append([]string{"PUBSUB", "NUMSUB"}, names...)...)
			if part(err) != nil {
				return nil, err
			}
			if err != nil {
				d.PubSub.Problem = refused(err)
			} else {
				d.PubSub.Top = channelCounts(raw)
			}
		}
	} else if d.PubSub.Channels > channelsListMax {
		d.PubSub.Problem = fmt.Sprintf("%d channels are too many to list every few seconds.", d.PubSub.Channels)
	}
	if missing {
		s.Missing = append(s.Missing, Missing{What: "Some of the clients, slow log, latency or pub/sub commands", Grant: valkeyGrant()})
	}
	s.Valkey = d
	return s, nil
}

// forViewer is the detail as one viewer may see it: without raw text,
// slow log arguments become ? and channel names are left out; without
// addresses, clients', slow entries' and replicas' addresses are hidden.
func (d *ValkeyDetail) forViewer(raw, addresses bool) *ValkeyDetail {
	c := *d
	c.Clients = make([]ValkeyClient, len(d.Clients))
	for i, x := range d.Clients {
		if !addresses && x.Addr != "" {
			x.Addr, x.AddrHidden = "", true
		}
		c.Clients[i] = x
	}
	c.SlowLog.Entries = make([]SlowEntry, len(d.SlowLog.Entries))
	for i, x := range d.SlowLog.Entries {
		if !raw && len(x.Args) > 0 {
			masked := make([]string, len(x.Args))
			for n := range masked {
				masked[n] = "?"
			}
			x.Args, x.ArgsMasked = masked, true
		}
		if !addresses && x.Client != "" {
			x.Client, x.ClientHidden = "", true
		}
		c.SlowLog.Entries[i] = x
	}
	c.Replicas = make([]Replica, len(d.Replicas))
	for i, x := range d.Replicas {
		if !addresses && x.Addr != "" {
			x.Addr, x.AddrHidden = "", true
		}
		c.Replicas[i] = x
	}
	if !raw && len(d.PubSub.Top) > 0 {
		c.PubSub.Top, c.PubSub.NamesHidden = []ChannelCount{}, true
	}
	return &c
}

func noPerm(err error) bool {
	var refused valkey.Error
	return errors.As(err, &refused) && strings.HasPrefix(string(refused), "NOPERM")
}

// valkeySample reads an INFO reply.
func valkeySample(engine string, info map[string]string) *Sample {
	s := &Sample{Engine: engine, Gauges: map[string]float64{}, Info: map[string]string{}, counters: map[string]float64{}}
	if ver := info["valkey_version"]; ver != "" {
		s.Engine, s.Version = "valkey", ver
	} else {
		s.Version = info["redis_version"]
	}
	s.Role = info["role"]
	s.UptimeSeconds, _ = strconv.ParseInt(info["uptime_in_seconds"], 10, 64)
	for _, k := range valkeyGauges {
		if f, err := strconv.ParseFloat(info[k], 64); err == nil {
			s.Gauges[k] = f
		}
	}
	for _, k := range valkeyCounters {
		if f, err := strconv.ParseFloat(info[k], 64); err == nil {
			s.counters[k] = f
		}
	}
	// The running network totals are shown as well as their rates.
	for _, k := range []string{"total_net_input_bytes", "total_net_output_bytes"} {
		if f, ok := s.counters[k]; ok {
			s.Gauges[k] = f
		}
	}
	// Writes refused because memory is full (noeviction) are OOM error
	// replies (errorstats, Redis 6.2 and later).
	if v, ok := info["errorstat_OOM"]; ok {
		if f, ok := fields(v)["count"]; ok {
			s.counters["oom_rejections"] = f
		}
	} else if _, ok := info["total_error_replies"]; ok {
		s.counters["oom_rejections"] = 0
	}
	keys, expires := 0.0, 0.0
	for k, val := range info {
		if !strings.HasPrefix(k, "db") {
			continue
		}
		if _, err := strconv.Atoi(k[2:]); err != nil {
			continue
		}
		f := fields(val)
		keys += f["keys"]
		expires += f["expires"]
	}
	s.Gauges["keys"] = keys
	s.Gauges["keys_with_expiry"] = expires
	for _, k := range valkeyInfo {
		if val, ok := info[k]; ok {
			s.Info[k] = val
		}
	}
	// Replication lag on a primary: how far the furthest replica's offset
	// is behind this server's.
	if s.Role == "master" {
		lag := 0.0
		for _, r := range replicas(info) {
			if r.LagBytes != nil && *r.LagBytes > lag {
				lag = *r.LagBytes
			}
		}
		s.Gauges["replication_lag_bytes"] = lag
	}
	if max := s.Gauges["maxmemory"]; max > 0 {
		s.Gauges["memory_used_ratio"] = s.Gauges["used_memory"] / max
	}
	return s
}

// fields reads "a=1,b=2" into numbers; values that are not are left out.
func fields(v string) map[string]float64 {
	out := map[string]float64{}
	for _, part := range strings.Split(v, ",") {
		name, n, _ := strings.Cut(part, "=")
		if f, err := strconv.ParseFloat(n, 64); err == nil {
			out[name] = f
		}
	}
	return out
}

// valkeyDerived adds the rates that combine counters.
func valkeyDerived(s *Sample) {
	s.Rates["hit_ratio"] = ratio(s.Rates["keyspace_hits"], s.Rates["keyspace_misses"])
}

// commands reads commandstats, busiest first, with the change since the
// previous reading.
func (v *valkeyReader) commands(info map[string]string, now time.Time) []Command {
	out := []Command{}
	next := map[string][2]float64{}
	for k, val := range info {
		name, ok := strings.CutPrefix(k, "cmdstat_")
		if !ok {
			continue
		}
		f := fields(val)
		c := Command{Name: name, Calls: f["calls"], Usec: f["usec"], UsecPerCall: f["usec_per_call"], RejectedCalls: f["rejected_calls"], FailedCalls: f["failed_calls"]}
		next[name] = [2]float64{c.Calls, c.Usec}
		if before, ok := v.cmdPrev[name]; ok && !v.cmdPrevAt.IsZero() {
			if dt := now.Sub(v.cmdPrevAt).Seconds(); dt > 0 && c.Calls >= before[0] && c.Usec >= before[1] {
				calls, usec := (c.Calls-before[0])/dt, (c.Usec-before[1])/dt
				c.CallsPerSecond, c.UsecPerSecond = &calls, &usec
			}
		}
		out = append(out, c)
	}
	v.cmdPrev, v.cmdPrevAt = next, now
	sort.Slice(out, func(i, j int) bool {
		if out[i].Usec != out[j].Usec {
			return out[i].Usec > out[j].Usec
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > 300 {
		out = out[:300]
	}
	return out
}

// replicas reads the slaveN lines of INFO replication.
func replicas(info map[string]string) []Replica {
	out := []Replica{}
	master, _ := strconv.ParseFloat(info["master_repl_offset"], 64)
	for i := 0; i < 64; i++ {
		line, ok := info["slave"+strconv.Itoa(i)]
		if !ok {
			continue
		}
		r := Replica{Name: "Replica " + strconv.Itoa(i+1)}
		var ip, port string
		for _, part := range strings.Split(line, ",") {
			k, val, _ := strings.Cut(part, "=")
			switch k {
			case "ip":
				ip = val
			case "port":
				port = val
			case "state":
				r.State = val
			case "offset":
				r.Offset, _ = strconv.ParseFloat(val, 64)
				lag := max(master-r.Offset, 0)
				r.LagBytes = &lag
			case "lag":
				if f, err := strconv.ParseFloat(val, 64); err == nil {
					r.LagSeconds = &f
				}
			}
		}
		if ip != "" {
			r.Addr = ip + ":" + port
		}
		out = append(out, r)
	}
	return out
}

// clientList reads CLIENT LIST, leaving out the monitor's own connection;
// it keeps ClientsMax, WeManageIt's own first, then by name and ID.
func clientList(raw string) ([]ValkeyClient, int) {
	out := []ValkeyClient{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var c ValkeyClient
		for _, f := range strings.Fields(line) {
			k, val, _ := strings.Cut(f, "=")
			n, _ := strconv.ParseInt(val, 10, 64)
			switch k {
			case "id":
				c.ID = val
			case "addr":
				c.Addr = val
			case "name":
				c.Name = val
			case "user":
				c.User = val
			case "age":
				c.AgeSeconds = n
			case "idle":
				c.IdleSecond = n
			case "db":
				c.DB = int(n)
			case "cmd":
				c.Command = val
			case "flags":
				c.Flags = val
			case "qbuf":
				c.QueryBuffer = n
			case "omem":
				c.OutputMemory = n
			case "tot-mem":
				c.TotalMemory = n
			case "sub", "psub", "ssub":
				c.Subscriptions += n
			}
		}
		if c.Name == monitorClientName && strings.EqualFold(c.Command, "client|list") {
			continue
		}
		c.WeManageIt = strings.HasPrefix(strings.ToLower(c.Name), "wmi")
		out = append(out, c)
	}
	total := len(out)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].WeManageIt != out[j].WeManageIt {
			return out[i].WeManageIt
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		a, _ := strconv.ParseInt(out[i].ID, 10, 64)
		b, _ := strconv.ParseInt(out[j].ID, 10, 64)
		return a < b
	})
	if len(out) > ClientsMax {
		out = out[:ClientsMax]
	}
	return out, total
}

// slowEntries reads SLOWLOG GET: id, time, microseconds, arguments and,
// since Redis 4, the client's address and name.
func slowEntries(raw any) []SlowEntry {
	out := []SlowEntry{}
	list, _ := raw.([]any)
	for _, item := range list {
		e, _ := item.([]any)
		if len(e) < 4 {
			continue
		}
		var x SlowEntry
		x.ID, _ = e[0].(int64)
		ts, _ := e[1].(int64)
		x.At = time.Unix(ts, 0).UTC()
		x.DurationMicros, _ = e[2].(int64)
		args := stringList(e[3])
		if len(args) > 0 {
			x.Command = strings.ToLower(args[0])
			x.Args = args[1:]
		}
		if x.Args == nil {
			x.Args = []string{}
		}
		if len(e) >= 6 {
			x.Client, _ = e[4].(string)
			x.ClientName, _ = e[5].(string)
		}
		out = append(out, x)
	}
	return out
}

// latencyEvents reads LATENCY LATEST: event, time, latest and maximum
// milliseconds (Valkey 8.1 adds more fields after them).
func latencyEvents(raw any) []LatencyEvent {
	out := []LatencyEvent{}
	list, _ := raw.([]any)
	for _, item := range list {
		e, _ := item.([]any)
		if len(e) < 4 {
			continue
		}
		var x LatencyEvent
		x.Event, _ = e[0].(string)
		ts, _ := e[1].(int64)
		x.At = time.Unix(ts, 0).UTC()
		x.LatestMs, _ = e[2].(int64)
		x.MaxMs, _ = e[3].(int64)
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// channelCounts reads PUBSUB NUMSUB: channel, count, channel, count.
func channelCounts(raw any) []ChannelCount {
	out := []ChannelCount{}
	list, _ := raw.([]any)
	for i := 0; i+1 < len(list); i += 2 {
		name, _ := list[i].(string)
		n, _ := list[i+1].(int64)
		out = append(out, ChannelCount{Channel: name, Subscribers: n})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Subscribers > out[j].Subscribers })
	return out
}

// stringList reads an array reply of strings.
func stringList(raw any) []string {
	list, _ := raw.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		switch v := x.(type) {
		case string:
			out = append(out, v)
		case int64:
			out = append(out, strconv.FormatInt(v, 10))
		}
	}
	return out
}
