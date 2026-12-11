package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// ErrAgentPredatesFIM is an agent too old to scan files for integrity.
var ErrAgentPredatesFIM = errors.New("This Server's agent predates file integrity monitoring; upgrade it")

// FIMScan reads a Server's files for integrity monitoring through its
// agent, read-only: metadata and hashes, never contents.
func (m *Module) FIMScan(ctx context.Context, id string, in agentprotocol.FIMScanRequest) (agentprotocol.FIMScan, error) {
	var res agentprotocol.FIMScan
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.FIMScanTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, ErrAgentPredatesFIM
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}
