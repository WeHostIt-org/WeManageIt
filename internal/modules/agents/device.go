package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// ErrAgentPredatesDevices is an agent too old for device commands.
var ErrAgentPredatesDevices = errors.New("This Server's agent predates device management; upgrade it")

// maxDeviceAnswer bounds a device's answer: an inventory with 20000 packages
// stays well below it.
const maxDeviceAnswer = 8 << 20

// Device asks an agent one typed device command (agentprotocol.DeviceTask)
// and returns its answer, whatever its state. An agent that speaks an older
// schema is asked again with that one.
func (m *Module) Device(ctx context.Context, id, command string, args any) (agentprotocol.DeviceResponse, error) {
	var none agentprotocol.DeviceResponse
	raw, err := json.Marshal(args)
	if err != nil {
		return none, err
	}
	if args == nil {
		raw = nil
	}
	schema := agentprotocol.DeviceSchema
	for {
		body, err := json.Marshal(agentprotocol.DeviceRequest{Schema: schema, Command: command, Arguments: raw})
		if err != nil {
			return none, err
		}
		res, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.DeviceTask, Body: body})
		if err != nil {
			if strings.Contains(err.Error(), "Unknown agent operation") {
				return none, ErrAgentPredatesDevices
			}
			return none, err
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, maxDeviceAnswer+1))
		res.Body.Close()
		if err != nil {
			return none, err
		}
		var out agentprotocol.DeviceResponse
		if len(b) > maxDeviceAnswer || json.Unmarshal(b, &out) != nil || out.State == "" {
			return none, errors.New("The agent answered in a form Core does not read")
		}
		if out.State == agentprotocol.DeviceUnsupported && out.Code == "schema" {
			if out.Schema < 1 || out.Schema >= schema {
				return none, fmt.Errorf("The agent speaks version %d of the device commands, and Core cannot", out.Schema)
			}
			schema = out.Schema
			continue
		}
		return out, nil
	}
}
