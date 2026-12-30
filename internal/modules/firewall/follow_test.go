package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// TestFollow: a page that looks at a Server has its agent send the changes;
// they are kept as they come, nothing is polled meanwhile, and it ends when
// nobody looks any more.
func TestFollow(t *testing.T) {
	f := newFixture(t)
	f.state = baseState()
	f.state.Rules[0].Packets = 1
	admin := platform.User{ID: platform.ID(), Username: "ada", Role: "admin"}
	path := "/api/environments/" + f.env + "/firewall?live=1&max=1"
	look := func() HostView {
		t.Helper()
		code, body := (&rulesFixture{fixture: f}).as(admin, "GET", path, nil)
		if code != 200 {
			t.Fatalf("%d %s", code, body)
		}
		var v HostView
		if err := json.Unmarshal(body, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	frames, ended := make(chan agentprotocol.FirewallFrame), make(chan error, 1)
	taken := make(chan struct{})
	starts := 0
	f.m.WatchState = func(ctx context.Context, agent string, in agentprotocol.FirewallWatchRequest, frame func(agentprotocol.FirewallFrame) error) error {
		starts++
		for {
			select {
			case x := <-frames:
				err := frame(x)
				if err != nil {
					ended <- err
				}
				taken <- struct{}{}
				if err != nil {
					return err
				}
			case <-ctx.Done():
				ended <- ctx.Err()
				return ctx.Err()
			}
		}
	}
	send := func(x agentprotocol.FirewallFrame) { x.At, x.Every = f.m.now(), 4; frames <- x; <-taken }
	look() // the first look reads it
	reads := f.reads
	st := f.state
	look()
	send(agentprotocol.FirewallFrame{State: &st, Events: []agentprotocol.FirewallEvent{{At: f.m.now(), Action: "block", Source: "203.0.113.9"}}, LogCursor: "c|1|5", LogSource: "var/log/ufw.log"})
	f.advance(4 * time.Second)
	send(agentprotocol.FirewallFrame{Counters: []agentprotocol.FirewallCounter{{Rule: 0, Packets: 9, Bytes: 90}, {Rule: 999}}})
	v := look()
	if v.RuleList[0].Packets != 9 || v.CheckedAt == nil || !v.CheckedAt.Equal(f.m.now().UTC()) || v.StaleReason != "" || starts != 1 {
		t.Fatalf("%+v, %d starts", v.HostSummary, starts)
	}
	// The digest and rules of the state are kept beside the counters, and
	// the log's place is the agent's.
	var cursor string
	var events int
	_ = f.m.DB.QueryRow(f.ctx, `SELECT log_cursor,(SELECT count(*) FROM sec_events WHERE host(src_ip)='203.0.113.9' AND rule='') FROM fw_hosts`).Scan(&cursor, &events)
	if cursor != "c|1|5" || events != 1 {
		t.Fatalf("cursor %q, %d events", cursor, events)
	}
	// While followed nothing is polled, and a read asked for by hand leaves
	// the log to the agent.
	if f.reads != reads {
		t.Fatalf("%d reads beside it", f.reads-reads)
	}
	tg, _ := f.m.targetOf(f.ctx, f.env)
	_ = f.m.read(f.ctx, tg)
	if in := f.asked[len(f.asked)-1]; in.Logs {
		t.Fatal("the log was read twice")
	}
	// Nobody looks any more.
	f.advance(wantedFor + time.Second)
	send(agentprotocol.FirewallFrame{})
	if err := <-ended; !errors.Is(err, errUnwanted) {
		t.Fatal(err)
	}
	for f.m.followed(f.ctx, f.env) || f.m.follows.Load() != 0 {
		time.Sleep(time.Millisecond)
	}
	// An agent that cannot is not asked again for a while, and is polled.
	f.m.WatchState = func(context.Context, string, agentprotocol.FirewallWatchRequest, func(agentprotocol.FirewallFrame) error) error {
		starts++
		return errors.New("This Server's agent predates firewall reads; upgrade it")
	}
	look()
	for f.m.follows.Load() != 0 || f.m.followed(f.ctx, f.env) {
		time.Sleep(time.Millisecond)
	}
	reads = f.reads
	for range 3 {
		f.advance(2 * time.Second)
		look()
	}
	if starts != 2 || f.reads < reads+3 {
		t.Fatalf("%d starts, %d reads", starts, f.reads-reads)
	}
}
