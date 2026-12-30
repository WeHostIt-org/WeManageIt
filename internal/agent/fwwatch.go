package agent

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// The pace of a watch (tests shorten it).
var (
	fwWatchTick  = time.Second
	fwWatchRead  = agentprotocol.FirewallCounterSeconds * time.Second
	fwWatchQuiet = 200 * time.Millisecond
)

// fwWatchShare is the most of the time a watch spends reading: a read that
// takes long makes the next one later.
const fwWatchShare = 10

// firewallWatch answers a FirewallWatchTask: it reads the firewall like
// firewallState, and writes a frame when something changed. The kernel says
// when the nftables ruleset changed (which includes UFW's, firewalld's and
// iptables' over nftables); what it cannot say is found by the next read.
func (c *Client) firewallWatch(ctx context.Context, task agentprotocol.Task, out io.Writer) error {
	var in agentprotocol.FirewallWatchRequest
	if len(task.Body) > 4096 || len(task.Body) > 0 && json.Unmarshal(task.Body, &in) != nil {
		in = agentprotocol.FirewallWatchRequest{}
	}
	if in.Seconds <= 0 || in.Seconds > agentprotocol.FirewallWatchSeconds {
		in.Seconds = agentprotocol.FirewallWatchSeconds
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(in.Seconds)*time.Second)
	defer cancel()
	changed := make(chan struct{}, 1)
	if c.config.HostRoot != "" {
		go watchRuleset(ctx, changed)
	}
	read := func() agentprotocol.FirewallState {
		return c.firewallState(ctx, agentprotocol.Task{Kind: agentprotocol.FirewallStateTask})
	}
	logs := func(cursor string) ([]agentprotocol.FirewallEvent, string, string, int) {
		return c.firewallLogs(cursor, firewallMaxEvents)
	}
	if !in.Logs || c.config.HostRoot == "" {
		logs = nil
	}
	return watchFirewall(ctx, out, read, logs, c.firewallLogSize, in.LogCursor, changed)
}

// firewallLogSize is the size of the firewall log a cursor is in, so
// nothing is read while it does not grow.
func (c *Client) firewallLogSize(cursor string) int64 {
	file, _, _ := strings.Cut(cursor, "|")
	if file == "" {
		return 0
	}
	st, err := os.Stat(filepath.Join(c.config.HostRoot, filepath.FromSlash(file)))
	if err != nil {
		return 0
	}
	return st.Size()
}

func watchFirewall(ctx context.Context, out io.Writer, read func() agentprotocol.FirewallState, logs func(cursor string) ([]agentprotocol.FirewallEvent, string, string, int),
	logSize func(cursor string) int64, cursor string, changed <-chan struct{}) error {
	enc := json.NewEncoder(out)
	var last agentprotocol.FirewallState
	var managed string
	every := fwWatchRead
	look := func(f *agentprotocol.FirewallFrame) {
		st := read()
		own, _ := json.Marshal(st.Managed)
		if st.State != last.State || st.Message != last.Message || st.Digest != last.Digest || string(own) != managed || len(st.Rules) != len(last.Rules) {
			f.State = &st
		} else {
			for i, r := range st.Rules {
				if r.Packets != last.Rules[i].Packets || r.Bytes != last.Rules[i].Bytes {
					f.Counters = append(f.Counters, agentprotocol.FirewallCounter{Rule: i, Packets: r.Packets, Bytes: r.Bytes})
				}
			}
		}
		last, managed = st, string(own)
		f.Took = st.TookMillis
		every = max(fwWatchRead, time.Duration(st.TookMillis)*time.Millisecond*fwWatchShare)
	}
	size := int64(-1)
	lines := func(f *agentprotocol.FirewallFrame) {
		if logs == nil {
			return
		}
		if n := logSize(cursor); cursor != "" && n == size {
			return
		} else {
			size = n
		}
		f.Events, f.LogCursor, f.LogSource, f.Dropped = logs(cursor)
		cursor = f.LogCursor
	}
	send := func(f agentprotocol.FirewallFrame) error {
		f.At, f.Every = time.Now().UTC(), int((every+time.Second-1)/time.Second)
		return enc.Encode(f)
	}
	var first agentprotocol.FirewallFrame
	look(&first)
	lines(&first)
	if err := send(first); err != nil {
		return err
	}
	if last.State != agentprotocol.FirewallOK {
		return nil // nothing to watch; Core asks again later
	}
	next := time.Now().Add(every)
	tick := time.NewTicker(fwWatchTick)
	defer tick.Stop()
	for {
		var f agentprotocol.FirewallFrame
		now := false
		select {
		case <-ctx.Done():
			return nil
		case _, ok := <-changed:
			if !ok {
				changed = nil // the kernel does not say; reads still find it
				continue
			}
			// A reload changes much at once: read when it is quiet.
			for quiet := time.NewTimer(fwWatchQuiet); ; {
				select {
				case <-changed:
					continue
				case <-ctx.Done():
				case <-quiet.C:
				}
				break
			}
			now = true
		case <-tick.C:
		}
		due := !time.Now().Before(next)
		if now || due {
			look(&f)
			next = time.Now().Add(every)
		}
		lines(&f)
		if f.State == nil && len(f.Counters) == 0 && len(f.Events) == 0 && f.Dropped == 0 && !due {
			continue
		}
		if ctx.Err() != nil {
			return nil
		}
		if err := send(f); err != nil {
			return err
		}
	}
}
