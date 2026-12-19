package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"testing"

	"wemanageit/internal/agentprotocol"
)

func TestDrillReach(t *testing.T) {
	var mu sync.Mutex
	dialled := []string{}
	c := &Client{reachDial: func(_ context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		dialled = append(dialled, address)
		mu.Unlock()
		if address == "10.0.0.11:5432" {
			a, b := net.Pipe()
			_ = b.Close()
			return a, nil
		}
		return nil, errors.New("refused")
	}}
	body, _ := json.Marshal(agentprotocol.DrillReachRequest{Targets: []agentprotocol.ReachTarget{
		{Address: "10.0.0.11", Port: 5432}, {Address: "10.0.0.12", Port: 22},
		{Address: "127.0.0.1", Port: 5432}, {Address: "db.example.com", Port: 5432}, {Address: "10.0.0.13", Port: 0},
	}})
	res := c.drillReach(context.Background(), agentprotocol.Task{Kind: agentprotocol.DrillReachTask, Body: body})
	if res.State != "ok" || res.Checked != 2 || len(res.Reachable) != 1 || res.Reachable[0].Address != "10.0.0.11" || len(res.Skipped) != 3 {
		t.Fatalf("result %+v", res)
	}
	// Names, loopback and bad ports are never dialled.
	if len(dialled) != 2 {
		t.Fatalf("dialled %v", dialled)
	}
	many := make([]agentprotocol.ReachTarget, agentprotocol.MaxReachTargets+1)
	body, _ = json.Marshal(agentprotocol.DrillReachRequest{Targets: many})
	if res := c.drillReach(context.Background(), agentprotocol.Task{Body: body}); res.State != "error" {
		t.Fatalf("too many: %+v", res)
	}
}
