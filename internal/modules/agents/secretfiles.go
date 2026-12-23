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

// SecretFiles delivers configuration files into a server's memory, or asks
// what is there (docs/CONFIG-FILES.md).
func (m *Module) SecretFiles(ctx context.Context, id, action string, in agentprotocol.SecretFiles) (out agentprotocol.SecretFilesState, err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.SecretFilesTask, Action: action, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return out, errors.New("This server's agent is too old for configuration files. Upgrade it")
		}
		return out, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return out, err
	}
	if json.Unmarshal(raw, &out) != nil {
		return out, errors.New("The agent's answer could not be read")
	}
	return out, nil
}
