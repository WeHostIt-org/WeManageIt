package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Work extensions (plugin API 14). Work checks the person may use the
// project, that an administrator granted the plugin the kind and that the
// project shows plugin extensions, and gives the arguments; these
// adapters find the handler and run it. A plugin with several
// connections runs with its first configured one.

// ErrNoWorkExtension says the plugin does not add that Work extension.
var ErrNoWorkExtension = errors.New("This plugin does not add that Work extension")

// workSource finds the handler of a plugin's Work extension of kind
// (fieldType, cardBadges, gadget, requestForm) and id, with the
// connection it runs on.
func (m *Module) workSource(ctx context.Context, plugin, kind, id string) (*Installed, string, string, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, "", "", err
	}
	for i := range list {
		p := &list[i]
		if p.ID != plugin || p.Manifest.API < 14 {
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
		conn := ""
		if refs := conns[p.ID]; len(refs) > 0 {
			conn = refs[0].ID
		}
		return p, source, conn, nil
	}
	return nil, "", "", ErrNoWorkExtension
}

// WorkCall runs a Work extension's handler for the person of r (or, with
// r nil, for Core with no caller, as the support portal does) and answers
// its result.
func (m *Module) WorkCall(ctx context.Context, r *http.Request, plugin, kind, id string, args map[string]any) (json.RawMessage, error) {
	p, source, conn, err := m.workSource(ctx, plugin, kind, id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return m.runFor(ctx, p, conn, source, args, nil)
	}
	u := platform.CurrentUser(r)
	res, err := m.Run(withInvocation(ctx, invocation{Connection: conn, Caller: &Caller{ID: u.ID, Username: u.Username, Role: u.Role}}), p.ID, source, args)
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	return res.Result, nil
}

// WorkView draws a Work gadget for the person of r, as panels are drawn.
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
	if err != nil || p.Manifest.API < 14 || p.Manifest.Contributes == nil {
		return "", nil, ErrNoWorkExtension
	}
	for _, f := range p.Manifest.Contributes.WorkRequestForms {
		if f.ID == id {
			return f.Label, f.Fields, nil
		}
	}
	return "", nil, ErrNoWorkExtension
}
