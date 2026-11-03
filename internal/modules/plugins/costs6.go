package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// CostSource is one plugin connection whose contributes.costs the Cost
// view reads (docs/COST.md): Every how often, Months how far back the
// first read goes.
type CostSource struct {
	Plugin     string
	Name       string
	Connection string
	Label      string
	Every      time.Duration
	Months     int
}

// CostSources lists every connection of an installed plugin that sends
// cost lines.
func (m *Module) CostSources(ctx context.Context) ([]CostSource, error) {
	list, err := m.Plugins(ctx)
	if err != nil {
		return nil, err
	}
	out := []CostSource{}
	for i := range list {
		p := &list[i]
		if p.Manifest.API < 6 || p.Manifest.Contributes == nil || p.Manifest.Contributes.Costs == nil {
			continue
		}
		c := p.Manifest.Contributes.Costs
		if c.Every() == 0 || c.History() == 0 {
			continue
		}
		conns, err := m.ConnectionIDs(ctx, p)
		if err != nil {
			continue
		}
		names := map[string]string{}
		if p.Manifest.Connection.Multiple {
			named, _, _ := m.Connections(ctx, p)
			for _, n := range named {
				names[n.ID] = n.Name
			}
		}
		for _, conn := range conns {
			label := p.Manifest.Name
			if n := names[conn]; n != "" {
				label += " · " + n
			}
			out = append(out, CostSource{Plugin: p.ID, Name: p.Manifest.Name, Connection: conn, Label: label, Every: c.Every(), Months: c.History()})
		}
	}
	return out, nil
}

// CostLines runs a plugin's contributes.costs handler for one connection
// and month ("2006-01"), unscoped, as Core.
func (m *Module) CostLines(ctx context.Context, plugin, conn, month, cursor string) (json.RawMessage, error) {
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil {
		return nil, err
	}
	if p.Manifest.API < 6 || p.Manifest.Contributes == nil || p.Manifest.Contributes.Costs == nil {
		return nil, errNoCosts
	}
	args := map[string]any{"month": month, "cursor": nil}
	if cursor != "" {
		args["cursor"] = cursor
	}
	return m.runFor(withInvocation(ctx, invocation{Purpose: "costs"}), &p, conn, p.Manifest.Contributes.Costs.Source, args, nil)
}

var errNoCosts = errors.New("This plugin sends no cost data")
