package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// ErrAgentPredatesNetwork is an agent too old to report how it is connected.
var ErrAgentPredatesNetwork = errors.New("This Server's agent predates network discovery; upgrade it")

// NetworkFacts reads a server's interfaces, routes and neighbours through
// its agent, read-only.
func (m *Module) NetworkFacts(ctx context.Context, id string) (agentprotocol.NetworkFacts, error) {
	var res agentprotocol.NetworkFacts
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.NetworkFactsTask})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, ErrAgentPredatesNetwork
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}
