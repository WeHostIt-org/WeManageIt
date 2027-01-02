package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Work extensions (plugin API 16, and customer context of API 24). Work checks the person may use the
// project, that an administrator granted the plugin the kind and that the
// project shows plugin extensions, and gives the arguments; these
// adapters find the handler and run it. A plugin with several
// connections runs with its first configured one.

// ErrNoWorkExtension says the plugin does not add that Work extension.
var ErrNoWorkExtension = errors.New("This plugin does not add that Work extension")

// workSource finds the handler of a plugin's Work extension of kind
// (fieldType, cardBadges, gadget, requestForm, customer) and id, with the
// connection it runs on.
func (m *Module) workSource(ctx context.Context, plugin, kind, id string) (*Installed, string, string, error) {
	list, _, err := m.extended(ctx)
	if err != nil {
		return nil, "", "", err
	}
	for i := range list {
		p := &list[i]
		if p.ID != plugin || p.Manifest.API < 16 {
			continue
		}
		c := p.Manifest.Contributes
		source := ""
		switch kind {
		case "fieldType":
			for _, f := range c.WorkFieldTypes {
				if f.ID == id {
					source = f.Validate
				}
			}
		case "cardBadges":
			if c.WorkCardBadges != nil {
				source = c.WorkCardBadges.Source
			}
		case "gadget":
			for _, g := range c.WorkGadgets {
				if g.ID == id {
					source = g.Source
				}
			}
		case "customer":
			if x := p.Manifest.WorkCustomer(); x != nil {
				source = x.Source
			}
		case "requestForm":
			for _, f := range c.WorkRequestForms {
				if f.ID == id {
					source = f.Validate
				}
			}
		}
		if source == "" {
			break
		}
		conn, err := m.workConnection(ctx, p)
		if err != nil {
			return nil, "", "", err
		}
		return p, source, conn, nil
	}
	return nil, "", "", ErrNoWorkExtension
}

// ErrNoWorkConnection says a plugin has no instance connection for Work.
var ErrNoWorkConnection = errors.New("This plugin has no instance connection set up for Work")

// workConnection is the connection Work extensions run on: the plugin's
// own connection, or its first configured instance connection. A
// workspace's connection is never used: Work spans workspaces.
func (m *Module) workConnection(ctx context.Context, p *Installed) (string, error) {
	refs, err := m.instanceConnections(ctx, p)
	if err != nil {
		return "", err
	}
	if len(refs) == 0 {
		return "", ErrNoWorkConnection
	}
	return refs[0].ID, nil
}

// instanceConnections are a plugin's configured connections without the
// ones that belong to a workspace.
func (m *Module) instanceConnections(ctx context.Context, p *Installed) ([]ConnectionRef, error) {
	refs := []ConnectionRef{}
	if !p.Manifest.Connection.Multiple {
		if p.Configured {
			refs = append(refs, ConnectionRef{Name: p.Manifest.Name})
		}
		return refs, nil
	}
	named, _, err := m.Connections(ctx, p)
	if err != nil {
		return nil, err
	}
	for _, c := range named {
		if c.Configured && c.Workspace == "" {
			refs = append(refs, ConnectionRef{ID: c.ID, Name: c.Name})
		}
	}
	return refs, nil
}

// WorkCall runs a Work extension's handler for the person of r (or, with
// r nil, for Core with no caller, as the support portal does) and answers
// its result.
func (m *Module) WorkCall(ctx context.Context, r *http.Request, plugin, kind, id string, args map[string]any) (json.RawMessage, error) {
	p, source, conn, err := m.workSource(ctx, plugin, kind, id)
	if err != nil {
		return nil, err
	}
	inv := invocation{Connection: conn, Nobody: true, Purpose: "work"}
	if r != nil {
		u := platform.CurrentUser(r)
		inv = invocation{Connection: conn, Caller: &Caller{ID: u.ID, Username: u.Username, Role: u.Role}}
	} else {
		// Customers are not staff: the run acts for nobody.
		ctx = platform.WithUser(ctx, platform.User{})
	}
	res, err := m.Run(withInvocation(ctx, inv), p.ID, source, args)
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	return res.Result, nil
}

// WorkView draws a Work gadget or customer context for the person of r, as panels are drawn.
func (m *Module) WorkView(w http.ResponseWriter, r *http.Request, plugin, kind, id string, args map[string]any) {
	p, source, conn, err := m.workSource(r.Context(), plugin, kind, id)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	m.panel(w, r, p, source, conn, args)
}

// WorkForm is a plugin's request form: its label and fields.
func (m *Module) WorkForm(ctx context.Context, plugin, id string) (string, []pluginkit.Field, error) {
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil || p.Manifest.API < 16 || p.Manifest.Contributes == nil {
		return "", nil, ErrNoWorkExtension
	}
	for _, f := range p.Manifest.Contributes.WorkRequestForms {
		if f.ID == id {
			return f.Label, f.Fields, nil
		}
	}
	return "", nil, ErrNoWorkExtension
}
