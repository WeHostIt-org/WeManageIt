package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// ErrAgentPredatesDrills is an agent too old for recovery drill sandboxes
// and reachability checks.
var ErrAgentPredatesDrills = errors.New("This Server's agent predates recovery drill sandboxes; upgrade it")

// DrillSandbox makes, reads or removes a recovery drill's internal network
// and sandbox container on a Docker host, through its agent.
func (m *Module) DrillSandbox(ctx context.Context, id string, in agentprotocol.DrillSandboxRequest) (agentprotocol.DrillSandboxResult, error) {
	var res agentprotocol.DrillSandboxResult
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.DrillSandboxTask, Body: body, Deadline: time.Now().Add(110 * time.Second)})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, ErrAgentPredatesDrills
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// DrillReach asks a recovery drill's Server which production endpoints it
// can open a connection to, through its agent.
func (m *Module) DrillReach(ctx context.Context, id string, in agentprotocol.DrillReachRequest) (agentprotocol.DrillReachResult, error) {
	var res agentprotocol.DrillReachResult
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.DrillReachTask, Body: body, Deadline: time.Now().Add(80 * time.Second)})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, ErrAgentPredatesDrills
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// ServerPeerAddresses are the addresses the Servers' agents last connected
// to Core from, directly (not through a proxy).
func (m *Module) ServerPeerAddresses(ctx context.Context, ids []string) map[string]string {
	out := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,host(peer_address) FROM agents WHERE id::text=ANY($1) AND peer_address IS NOT NULL AND NOT revoked`, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, addr string
		if rows.Scan(&id, &addr) == nil {
			out[id] = addr
		}
	}
	return out
}
