package agent

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/version"
	"wemanageit/internal/winps"
)

// windowsFamilies are the fact families of Windows: those of Linux that
// mean the same there, and "windows", its own security settings.
var windowsFamilies = []string{"os", "packages", "users", "groups", "ports", "units", "firewall", "docker", "time", "windows"}

// windowsFacts answers a "facts" task on Windows.
func (c *Client) windowsFacts(ctx context.Context, task agentprotocol.Task) agentprotocol.Facts {
	res := agentprotocol.Facts{Facts: map[string]any{}, Errors: map[string]string{}, AgentVersion: version.Version, Families: windowsFamilies}
	var in agentprotocol.FactsRequest
	if err := json.Unmarshal(task.Body, &in); err != nil {
		res.Errors["request"] = "invalid request"
		return res
	}
	ask := []string{}
	for _, f := range in.Families {
		switch {
		case !slices.Contains(windowsFamilies, f):
			if slices.Contains(factFamilies, f) {
				res.Errors[f] = "Windows does not have this"
			} else {
				res.Errors[f] = "unknown fact family"
			}
		case f == "docker":
			v, err := c.dockerFacts(ctx)
			if err != nil {
				res.Errors[f] = err.Error()
			} else {
				res.Facts[f] = platform.Redact(v)
			}
		case c.needHost() != nil:
			res.Errors[f] = c.needHost().Error()
		case f == "ports":
			l, err := c.windowsListens(ctx)
			if err != nil {
				res.Errors[f] = err.Error()
				continue
			}
			ports := []any{}
			for _, s := range l.Sockets {
				if s.Port >= 49152 {
					// Windows gives its own services another one at each start.
					continue
				}
				ports = append(ports, map[string]any{"proto": s.Proto, "address": s.Address, "port": s.Port, "process": s.Process})
			}
			res.Facts[f] = ports
		default:
			ask = append(ask, f)
		}
	}
	if len(ask) > 0 {
		var out struct {
			Facts  map[string]any
			Errors map[string]string
		}
		ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
		defer cancel()
		if err := winps.Run(ctx, "facts", map[string]any{"families": ask}, &out); err != nil {
			for _, f := range ask {
				res.Errors[f] = err.Error()
			}
			return res
		}
		for f, v := range out.Facts {
			res.Facts[f] = v
		}
		for f, v := range out.Errors {
			res.Errors[f] = v
		}
	}
	if b, _ := json.Marshal(res.Facts); len(b) > maxFacts {
		res.Facts = map[string]any{}
		res.Errors["facts"] = "the facts are larger than 4 MiB"
	}
	return res
}
