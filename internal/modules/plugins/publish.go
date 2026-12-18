package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"wemanageit/internal/pluginkit"
)

// Publishing through a reverse proxy and mesh evidence (plugin API 13,
// pluginkit/api13.go). Core's Expose step and Network Paths reach the
// plugins through these adapters, so neither knows a proxy or mesh
// product. Core runs every handler here itself; whoever asks Core to
// publish must hold the contribution's right, which the caller checks
// with Right before Publish runs.

// Publisher is an installed reverse proxy plugin with its configured
// connections.
type Publisher struct {
	Plugin      string          `json:"plugin"`
	Name        string          `json:"name"`
	Label       string          `json:"label"`
	Right       string          `json:"right"`
	Connections []ConnectionRef `json:"connections"`
}

// Publishers lists the plugins Core's Expose step may publish through.
func (m *Module) Publishers(ctx context.Context) ([]Publisher, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, err
	}
	out := []Publisher{}
	for _, p := range list {
		x := p.Manifest.Contributes.Publish
		if x == nil || p.Manifest.API < 13 {
			continue
		}
		out = append(out, Publisher{Plugin: p.ID, Name: p.Manifest.Name, Label: x.Label, Right: pluginkit.RightName(p.ID, x.Right), Connections: conns[p.ID]})
	}
	return out, nil
}

// Publish runs one of a publisher's handlers (options, apply or status)
// on one of its configured connections, for Core.
func (m *Module) Publish(ctx context.Context, plugin, conn, which string, args map[string]any) (json.RawMessage, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		p := &list[i]
		x := p.Manifest.Contributes.Publish
		if p.ID != plugin || x == nil || p.Manifest.API < 13 {
			continue
		}
		if !slices.ContainsFunc(conns[p.ID], func(c ConnectionRef) bool { return c.ID == conn }) {
			return nil, errors.New("That connection of the proxy plugin is not configured")
		}
		handler := map[string]string{"options": x.Options, "apply": x.Apply, "status": x.Status}[which]
		if handler == "" {
			return nil, errors.New("The proxy plugin does not report that")
		}
		return m.runFor(ctx, p, conn, handler, args, nil)
	}
	return nil, errors.New("No installed plugin publishes through a proxy under that name")
}

// MeshReport is one mesh plugin connection's evidence, as its handler
// returned it; Network Paths checks it.
type MeshReport struct {
	Source string
	Raw    json.RawMessage
}

// Mesh reads every contributed mesh source. A source that fails is
// reported, and the others still count.
func (m *Module) Mesh(ctx context.Context) ([]MeshReport, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, err
	}
	out := []MeshReport{}
	var failures []string
	for i := range list {
		p := &list[i]
		x := p.Manifest.Contributes.Mesh
		if x == nil || p.Manifest.API < 13 {
			continue
		}
		for _, c := range conns[p.ID] {
			raw, err := m.runFor(ctx, p, c.ID, x.Source, nil, nil)
			if err != nil {
				failures = append(failures, p.Manifest.Name+" ("+c.Name+"): "+err.Error())
				continue
			}
			out = append(out, MeshReport{Source: p.Manifest.Name + " (" + c.Name + ")", Raw: raw})
		}
	}
	if len(failures) > 0 {
		return out, errors.New(strings.Join(failures, "; "))
	}
	return out, nil
}
