package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// WakeOnLAN asks a server's agent to send a Wake-on-LAN packet for mac on its
// own networks, and answers the broadcast addresses it went to.
func (m *Module) WakeOnLAN(ctx context.Context, id, mac string) ([]string, error) {
	body, _ := json.Marshal(agentprotocol.Wake{MAC: mac})
	res, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.WakeTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return nil, errors.New("This server's agent predates Wake-on-LAN; upgrade it")
		}
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<10))
	if err != nil {
		return nil, err
	}
	var out agentprotocol.WakeResult
	if json.Unmarshal(b, &out) != nil {
		return nil, errors.New("The agent sent an invalid Wake-on-LAN answer")
	}
	return out.Sent, nil
}
