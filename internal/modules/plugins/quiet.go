package plugins

import (
	"context"
	"encoding/json"
	"errors"
)

// QuietSource is one connection of a plugin that contributes quietTimes.
type QuietSource struct {
	Plugin, Connection, Name string
}

// QuietSources lists the configured instance connections (never a
// workspace's own) that say when Servers are to be left alone.
func (m *Module) QuietSources(ctx context.Context) ([]QuietSource, error) {
	list, err := m.Plugins(ctx)
	if err != nil {
		return nil, err
	}
	out := []QuietSource{}
	for i := range list {
		p := &list[i]
		if p.Manifest.QuietTimes() == "" {
			continue
		}
		if !p.Manifest.Connection.Multiple {
			if p.Configured {
				out = append(out, QuietSource{Plugin: p.ID, Name: p.Manifest.Name})
			}
			continue
		}
		named, _, err := m.Connections(ctx, p)
		if err != nil {
			return nil, err
		}
		for _, x := range named {
			if x.Configured && x.Workspace == "" {
				out = append(out, QuietSource{Plugin: p.ID, Connection: x.ID, Name: p.Manifest.Name + " (" + x.Name + ")"})
			}
		}
	}
	return out, nil
}

// QuietTimes asks a connection of QuietSources when Servers are to be left
// alone.
func (m *Module) QuietTimes(ctx context.Context, plugin, connection string) (json.RawMessage, error) {
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil {
		return nil, err
	}
	source := p.Manifest.QuietTimes()
	if source == "" {
		return nil, errors.New(p.Manifest.Name + " has no quiet times")
	}
	return m.runFor(withInvocation(ctx, invocation{Purpose: "quiet times"}), &p, connection, source, nil, nil)
}
