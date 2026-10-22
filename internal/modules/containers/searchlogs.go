package containers

import (
	"context"
	"errors"
)

// TailLines reads a container's latest log lines, each led by Docker's RFC
// 3339 timestamp, for search. Callers check the person's access to the
// container's logs first.
func (m *Module) TailLines(ctx context.Context, environmentID, container string, tail int) ([]string, error) {
	e, c, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	engine, err := NewEngine(ctx, e, c, m.agentTransport())
	if err != nil {
		return nil, err
	}
	lines, err := ReadLogs(ctx, engine, container, LogOptions{Tail: max(1, min(tail, 10000)), Stream: "both", Timestamps: true})
	if err != nil {
		return nil, err
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Text
		if l.At != "" {
			out[i] = l.At + " " + l.Text
		}
	}
	return out, nil
}
