package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/snmp"
)

// ReadSNMP asks a server's agent to read a device on its network once.
func (m *Module) ReadSNMP(ctx context.Context, id string, d snmp.Device) (snmp.Reading, error) {
	var out snmp.Reading
	body, err := json.Marshal(d)
	if err != nil {
		return out, err
	}
	res, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.SNMPReadTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return out, errors.New("This server's agent predates SNMP devices; upgrade it")
		}
		return out, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return out, err
	}
	if json.Unmarshal(b, &out) != nil {
		return out, errors.New("The agent sent an invalid SNMP answer")
	}
	return out, nil
}
