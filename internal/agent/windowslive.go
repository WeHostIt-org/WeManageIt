package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/winps"
)

// liveRefuses says why this computer's own rules keep a live command from
// running, or nil.
func (c *Client) liveRefuses(what string, write bool) *assistRefusal {
	no := func(code, message string) *assistRefusal {
		return &assistRefusal{agentprotocol.DeviceRefused, code, message}
	}
	switch {
	case c.needHost() != nil:
		return no("host-root", "The agent may not read the host. Start it with -host-root")
	case c.personal.Load():
		return no("personal", "This is a personal device")
	case c.workstation() && (what == agentprotocol.LiveProcesses || what == agentprotocol.LiveEvents):
		return no("workstation", "A workstation does not show what somebody does on it")
	case c.workstation() && !slices.Contains([]string{agentprotocol.LiveServices, agentprotocol.LiveTasks, agentprotocol.LiveUsers, agentprotocol.LivePrograms}, what):
		return no("workstation", "A workstation does not have this")
	case what == agentprotocol.LiveUsers && !c.shares(agentprotocol.ShareSessions):
		return no("share", "This workstation does not share who uses it")
	case what == agentprotocol.LivePrograms && !c.shares(agentprotocol.SharePackages):
		return no("share", "This workstation does not share its software")
	case (what == agentprotocol.LiveServices || what == agentprotocol.LiveTasks) && !c.shares(agentprotocol.ShareServices):
		return no("share", "This workstation does not share its services")
	case write && what == agentprotocol.LivePrograms && c.config.OSUpdates:
		return nil
	case write && !c.config.HostScripts && !c.config.Terminal:
		return no("host-scripts", "The agent may not change what runs here. Turn on Host Scripts or Host Terminal in its options")
	}
	return nil
}

// windowsLive answers the live commands.
func (c *Client) windowsLive(ctx context.Context, in agentprotocol.DeviceRequest) (any, error) {
	invalid := errors.New("The request is not a device command")
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	if in.Command == agentprotocol.DeviceLiveRead {
		var q agentprotocol.LiveQuery
		if json.Unmarshal(in.Arguments, &q) != nil || (q.What != agentprotocol.LiveEvents && agentprotocol.LiveActions[q.What] == nil) {
			return nil, invalid
		}
		if no := c.liveRefuses(q.What, false); no != nil {
			return nil, no
		}
		var out agentprotocol.Live
		script := "live"
		if extra(q.What) {
			script = "extra"
		}
		err := winps.Run(ctx, script, q, &out)
		out.Work = c.work.read(q.What)
		return out, err
	}
	var to agentprotocol.LiveChange
	if json.Unmarshal(in.Arguments, &to) != nil || to.Name == "" || !slices.Contains(agentprotocol.LiveActions[to.What], to.Action) {
		return nil, invalid
	}
	if no := c.liveRefuses(to.What, true); no != nil {
		return nil, no
	}
	if extra(to.What) {
		if long(to) {
			return struct{}{}, c.work.start(to)
		}
		return struct{}{}, winps.Run(ctx, "extrachange", to, nil)
	}
	err := winps.Run(ctx, "livechange", struct {
		agentprotocol.LiveChange
		Agent int `json:"agent"`
	}{to, os.Getpid()}, nil)
	return struct{}{}, err
}
