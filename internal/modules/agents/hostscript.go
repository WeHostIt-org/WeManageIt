package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// HostScriptAgent is what Core knows about a Server's agent for Host
// Scripts: whether it is enrolled and connected, and whether it reports
// the host-scripts option and runs outside a container.
type HostScriptAgent struct {
	// Agent is false for a Server without an agent (or a revoked one).
	Agent bool
	// Online is whether it is connected now.
	Online bool
	// Enabled is whether it reports the host-scripts option.
	Enabled bool
	// Container is whether it runs in a container, where it refuses Host
	// Scripts (they would run in its container, not on the host).
	Container bool
	// Personal is whether it is a personal device, or Core cannot tell.
	Personal bool
}

// HostScriptState reads a Server's agent for Host Scripts.
func (m *Module) HostScriptState(ctx context.Context, id string) HostScriptAgent {
	var s HostScriptAgent
	var revoked bool
	var options []string
	var container string
	err := m.DB.QueryRow(ctx, `SELECT revoked,options,container,NOT revoked AND last_seen>now()-CASE WHEN mode='async' THEN make_interval(secs => checkin_seconds*2+60) ELSE interval '60 seconds' END
 FROM agents WHERE id::text=$1`, id).Scan(&revoked, &options, &container, &s.Online)
	if err != nil || revoked {
		return HostScriptAgent{}
	}
	s.Agent = true
	s.Enabled = slices.Contains(options, "host-scripts")
	s.Container = container != "" && container != "none"
	personal, err := m.personal(ctx, id)
	s.Personal = personal || err != nil
	return s
}

// HostScript runs a script on a Server's host through its agent and calls
// event for each line of its answer (output while it runs, then exit). It
// returns the agent's refusal, or an error when the answer ends without an
// exit event.
func (m *Module) HostScript(ctx context.Context, id string, spec agentprotocol.HostScript, event func(agentprotocol.HostScriptEvent)) error {
	body, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.HostScriptTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This Server's agent predates Host Scripts; upgrade it and start it with -host-scripts")
		}
		return err
	}
	defer response.Body.Close()
	lines := bufio.NewScanner(response.Body)
	// An output event carries at most the agent's read size, base64 encoded.
	lines.Buffer(make([]byte, 0, 64<<10), 64<<20)
	exited := false
	for lines.Scan() {
		var e agentprotocol.HostScriptEvent
		if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
			return errors.New("The agent answered in a form Core does not read")
		}
		event(e)
		if e.Event == "exit" {
			exited = true
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	if !exited {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("The agent stopped answering before the script ended")
	}
	return nil
}
