package plugins

import (
	"context"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Guarded actions (plugin API 11, pluginkit/api11.go). A write or job
// handler that changes another system can ask Core to check, before it
// runs, that:
//
//   - the kind of action is turned on for the connection (enabledBy, a
//     boolean connection field, off until an administrator turns it on);
//   - the caller holds the plugin's right for it (right);
//   - a bulk call stays within its cap (bulk);
//   - the Change Calendar allows a change now (change).
//
// The checks run when the call is made and again when an approved call
// finally runs, since a switch, a right or a freeze may change while it
// waits. Each call's audit entry names the inputs the handler lists
// (audit), so it records what was changed as well as who changed it.

// guard runs a handler's API 11 checks for a call by u on a connection;
// values are the plugin's own connection values, used when it has only
// one connection.
func (m *Module) guard(ctx context.Context, p *Installed, handler string, h pluginkit.Handler, conn string, values map[string]string, args map[string]any, u platform.User) error {
	if p.Manifest.API < 11 || !h.Guarded() {
		return nil
	}
	label := h.Label
	if label == "" {
		label = handler
	}
	if h.EnabledBy != "" {
		if p.Manifest.Connection.Multiple {
			v, _, err := m.connectionValues(ctx, p, conn)
			if err != nil {
				return refuse(400, "%s", err.Error())
			}
			values = v
		}
		if strings.TrimSpace(values[h.EnabledBy]) != "true" {
			field := h.EnabledBy
			for _, f := range p.Manifest.Connection.Fields {
				if f.ID == h.EnabledBy {
					field = f.Label
				}
			}
			return refuse(403, "%s is off for this connection. An administrator turns on %s in the connection's settings.", label, field)
		}
	}
	if h.Right != "" {
		r, _ := p.Manifest.RightOf(h.Right)
		if m.Host.HoldsRight == nil || !m.Host.HoldsRight(ctx, u.ID, pluginkit.RightName(p.ID, h.Right)) {
			return refuse(403, "%s needs the %s right (%s)", label, r.Label, pluginkit.RightName(p.ID, h.Right))
		}
	}
	if err := h.CheckBulk(args); err != nil {
		return refuse(400, "%s", err.Error())
	}
	if h.Change {
		if m.Host.ChangeGate == nil {
			return refuse(503, "The Change Calendar is unavailable, so %s cannot run", label)
		}
		what := p.Manifest.Name + ": " + label
		if d := h.AuditDetail(args); d != "" {
			what += " (" + d + ")"
		}
		if err := m.Host.ChangeGate(ctx, u, "plugin."+p.ID+"."+handler, truncate(what, 300), nil); err != nil {
			return refuse(409, "The Change Calendar does not allow this now: %s", err.Error())
		}
	}
	return nil
}

// auditResource is a call's audit resource: plugin/handler, then the
// inputs the handler names for the audit trail.
func auditResource(plugin, handler string, h pluginkit.Handler, args map[string]any) string {
	out := plugin + "/" + handler
	if d := h.AuditDetail(args); d != "" {
		out += " " + d
	}
	return truncate(out, 500)
}

// switchChanges names the connection's boolean fields an edit turned on or
// off, for its audit entry: so turning on an action's switch (enabledBy)
// or an address's private switch (API 10) says who did it and when.
func switchChanges(fields []pluginkit.Field, old, values map[string]string) string {
	var on, off []string
	for _, f := range fields {
		if f.Type != "boolean" {
			continue
		}
		was, is := old[f.ID] == "true", values[f.ID] == "true"
		switch {
		case is && !was:
			on = append(on, f.ID)
		case was && !is:
			off = append(off, f.ID)
		}
	}
	out := ""
	if len(on) > 0 {
		out += "; turned on " + strings.Join(on, ", ")
	}
	if len(off) > 0 {
		out += "; turned off " + strings.Join(off, ", ")
	}
	return out
}

// PluginRight is a right an installed plugin declares, as Core's rights
// list shows it.
type PluginRight struct {
	Name, Label, Description string
}

// DeclaredRights lists the rights installed plugins declare (API 11), for
// role templates and the rights catalog.
func (m *Module) DeclaredRights(ctx context.Context) []PluginRight {
	list, err := m.Plugins(ctx)
	if err != nil {
		return nil
	}
	var out []PluginRight
	for _, p := range list {
		if p.Manifest.API < 11 {
			continue
		}
		for _, r := range p.Manifest.Rights {
			out = append(out, PluginRight{Name: pluginkit.RightName(p.ID, r.ID), Label: p.Manifest.Name + ": " + r.Label, Description: r.Description})
		}
	}
	return out
}
