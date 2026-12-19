package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
)

// drillReach answers a DrillReachTask: which production endpoints a
// connection opens to from this Server. Nothing is sent on a connection.
func (c *Client) drillReach(ctx context.Context, task agentprotocol.Task) agentprotocol.DrillReachResult {
	out := agentprotocol.DrillReachResult{State: "ok", Reachable: []agentprotocol.ReachTarget{}, Skipped: []agentprotocol.ReachTarget{}}
	var in agentprotocol.DrillReachRequest
	if len(task.Body) == 0 || len(task.Body) > 64<<10 || json.Unmarshal(task.Body, &in) != nil || len(in.Targets) > agentprotocol.MaxReachTargets {
		out.State, out.Message = "error", "Invalid request"
		return out
	}
	dial := c.reachDial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 2 * time.Second}).DialContext
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, t := range in.Targets {
		a, err := netip.ParseAddr(t.Address)
		if err != nil || t.Port < 1 || t.Port > 65535 || a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() {
			out.Skipped = append(out.Skipped, t)
			continue
		}
		out.Checked++
		wg.Add(1)
		slots <- struct{}{}
		go func(t agentprotocol.ReachTarget, a netip.Addr) {
			defer func() { <-slots; wg.Done() }()
			dctx, done := context.WithTimeout(ctx, 2*time.Second)
			defer done()
			conn, err := dial(dctx, "tcp", net.JoinHostPort(a.Unmap().String(), strconv.Itoa(t.Port)))
			if err != nil {
				return
			}
			_ = conn.Close()
			mu.Lock()
			out.Reachable = append(out.Reachable, t)
			mu.Unlock()
		}(t, a)
	}
	wg.Wait()
	return out
}
