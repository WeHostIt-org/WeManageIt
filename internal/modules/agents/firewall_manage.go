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

// ErrAgentPredatesFirewallChanges is an agent too old to change its host
// firewall (FW5).
var ErrAgentPredatesFirewallChanges = errors.New("This Server's agent predates firewall changes; upgrade it")

// FirewallApply sends a rule set to a Server's agent, which checks it
// again, saves the table it replaces and restores that table by itself
// unless FirewallConfirm reaches it within the window.
func (m *Module) FirewallApply(ctx context.Context, id string, in agentprotocol.FirewallApplyRequest) (agentprotocol.FirewallApplyResult, error) {
	var res agentprotocol.FirewallApplyResult
	err := m.firewallTask(ctx, id, agentprotocol.FirewallApplyTask, in, &res)
	return res, err
}

// FirewallConfirm keeps a change; FirewallRollback restores the table it
// replaced at once.
func (m *Module) FirewallConfirm(ctx context.Context, id string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error) {
	var res agentprotocol.FirewallChangeResult
	err := m.firewallTask(ctx, id, agentprotocol.FirewallConfirmTask, in, &res)
	return res, err
}

func (m *Module) FirewallRollback(ctx context.Context, id string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error) {
	var res agentprotocol.FirewallChangeResult
	err := m.firewallTask(ctx, id, agentprotocol.FirewallRollbackTask, in, &res)
	return res, err
}

func (m *Module) firewallTask(ctx context.Context, id, kind string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: kind, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return ErrAgentPredatesFirewallChanges
		}
		return err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(out); err != nil {
		return errors.New("The agent answered in a form Core does not read")
	}
	return nil
}
