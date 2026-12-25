package server

import (
	"context"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/fleets"
)

// wireHostScripts lets Scripts placed on Server hosts reach their Servers'
// agents (Host Scripts) and resolve Fleet groups to Servers.
func wireHostScripts(actionModule *actions.Module, agentModule *agents.Module, fleetModule *fleets.Module) {
	actionModule.HostAgents = actions.HostAgents{
		State: func(ctx context.Context, id string) actions.HostAgentState {
			s := agentModule.HostScriptState(ctx, id)
			return actions.HostAgentState{Agent: s.Agent, Online: s.Online, Enabled: s.Enabled, Container: s.Container, Personal: s.Personal}
		},
		Run: agentModule.HostScript,
	}
	actionModule.Members = func(ctx context.Context, groupIDs, serverIDs []string) ([]actions.HostMember, error) {
		members, err := fleetModule.Members(ctx, groupIDs, serverIDs)
		out := make([]actions.HostMember, 0, len(members))
		for _, mb := range members {
			out = append(out, actions.HostMember{ID: mb.ID, Name: mb.Name, Kind: mb.Kind})
		}
		return out, err
	}
}
