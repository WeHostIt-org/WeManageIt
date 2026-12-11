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

// ErrAgentPredatesIDS is an agent too old to read intrusion detection logs
// or change Suricata's rules (FW7).
var ErrAgentPredatesIDS = errors.New("This Server's agent predates intrusion detection; upgrade it")

// IDSRead reads the Suricata and Zeek add-ons' logs on a Server from the
// cursors given. Read-only on the host except for the agent removing its
// own rotated log files.
func (m *Module) IDSRead(ctx context.Context, id string, in agentprotocol.IDSReadRequest) (agentprotocol.IDSRead, error) {
	var res agentprotocol.IDSRead
	err := m.idsTask(ctx, id, agentprotocol.IDSReadTask, in, &res, 60*time.Second, 16<<20)
	return res, err
}

// IDSApply sends a Suricata rule set to a Server's agent, which renders and
// checks it itself and restores the previous rules unless IDSConfirm
// reaches it within the window. suricata-update can take minutes when it
// downloads ET Open again.
func (m *Module) IDSApply(ctx context.Context, id string, in agentprotocol.IDSApplyRequest) (agentprotocol.IDSApplyResult, error) {
	var res agentprotocol.IDSApplyResult
	err := m.idsTask(ctx, id, agentprotocol.IDSApplyTask, in, &res, 6*time.Minute, 1<<20)
	return res, err
}

// IDSConfirm keeps a rule change; IDSRollback restores the rules it
// replaced at once.
func (m *Module) IDSConfirm(ctx context.Context, id string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error) {
	var res agentprotocol.FirewallChangeResult
	err := m.idsTask(ctx, id, agentprotocol.IDSConfirmTask, in, &res, 60*time.Second, 1<<20)
	return res, err
}

func (m *Module) IDSRollback(ctx context.Context, id string, in agentprotocol.FirewallChangeRequest) (agentprotocol.FirewallChangeResult, error) {
	var res agentprotocol.FirewallChangeResult
	err := m.idsTask(ctx, id, agentprotocol.IDSRollbackTask, in, &res, 60*time.Second, 1<<20)
	return res, err
}

func (m *Module) idsTask(ctx context.Context, id, kind string, in, out any, timeout time.Duration, limit int64) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: kind, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return ErrAgentPredatesIDS
		}
		return err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, limit)).Decode(out); err != nil {
		return errors.New("The agent answered in a form Core does not read")
	}
	return nil
}
