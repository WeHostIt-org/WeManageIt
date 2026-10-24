package plugins

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"wemanageit/internal/platform"
)

// Plugin connections as Core data sources (API 6, item 18; Observability
// §7.5). A manifest's connection.share offers named fields of its
// connections to one kind of Core data source. Core opens a shared field
// only here, at query time, for a data source an administrator linked to
// the connection; every opening is audited, and the value never leaves
// the consumer's process. Removing the share, the field, the connection or
// the plugin breaks the link at once, since each call checks them again.

// SharedConnection is a connection a user may link a data source to.
type SharedConnection struct {
	PluginID string `json:"pluginId"`
	ConnID   string `json:"connId"`
	Name     string `json:"name"`
}

// userContext is ctx acting as an active user, by ID.
func (m *Module) userContext(ctx context.Context, userID string) (context.Context, error) {
	var u platform.User
	if err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		return nil, errors.New("There is no such active account")
	}
	return platform.WithUser(ctx, u), nil
}

// CanUseConnection reports whether a user may use a plugin connection:
// an instance administrator, or an administrator of the connection's
// workspace while the plugin is enabled there (items 1 and 2).
func (m *Module) CanUseConnection(ctx context.Context, userID, pluginID, connID string) bool {
	uctx, err := m.userContext(ctx, userID)
	if err != nil {
		return false
	}
	p, _, err := m.Plugin(uctx, pluginID)
	if err != nil {
		return false
	}
	if p.Manifest.Connection.Multiple == (connID == "") {
		return false
	}
	if p.Manifest.Connection.Multiple {
		if _, configured, err := m.connectionValues(uctx, &p, connID); err != nil || !configured {
			return false
		}
	} else if !p.Configured {
		return false
	}
	_, err = m.authorize(uctx, &p, connID, "", "admin")
	return err == nil
}

// SharedConnections lists the connections a user may link a data source
// of kind to: those of plugins whose share offers that kind.
func (m *Module) SharedConnections(ctx context.Context, userID, kind string) []SharedConnection {
	out := []SharedConnection{}
	list, err := m.Plugins(ctx)
	if err != nil {
		return out
	}
	for i := range list {
		p := &list[i]
		s := p.Manifest.Connection.Share
		if p.Manifest.API < 6 || s == nil || s.Kind != kind {
			continue
		}
		refs, err := m.connectionRefs(ctx, p)
		if err != nil {
			continue
		}
		for _, c := range refs {
			if m.CanUseConnection(ctx, userID, p.ID, c.ID) {
				out = append(out, SharedConnection{PluginID: p.ID, ConnID: c.ID, Name: p.Manifest.Name + ": " + c.Name})
			}
		}
	}
	return out
}

// SharedSecret opens one shared field of a connection for a data source
// of kind: the share must be declared for that kind and list the field, a
// data source of that kind must be linked to the connection (Links), and
// the plugin must be installed and, for a workspace's connection, enabled
// there. Every opening is audited, without the value.
func (m *Module) SharedSecret(ctx context.Context, pluginID, connID, kind, field string) (string, error) {
	return m.openShared(ctx, pluginID, connID, kind, field, "")
}

// ConnectionSecret is SharedSecret for the kind the plugin shares, as
// Observability's Module.PluginSecret calls it; purpose names the data
// source, for the audit record.
func (m *Module) ConnectionSecret(ctx context.Context, pluginID, connID, field, purpose string) (string, error) {
	return m.openShared(ctx, pluginID, connID, "", field, purpose)
}

var errNotShared = errors.New("This plugin connection is not shared with data sources")

func (m *Module) openShared(ctx context.Context, pluginID, connID, kind, field, purpose string) (string, error) {
	p, values, err := m.Plugin(ctx, pluginID)
	if err != nil {
		return "", err
	}
	s := p.Manifest.Connection.Share
	if p.Manifest.API < 6 || s == nil || (kind != "" && s.Kind != kind) {
		return "", errNotShared
	}
	source, ok := s.Fields[field]
	if !ok {
		return "", fmt.Errorf("%s does not share %q", p.Manifest.Name, field)
	}
	if p.Manifest.Connection.Multiple {
		if values, _, err = m.connectionValues(ctx, &p, connID); err != nil {
			return "", err
		}
	}
	inv := invocation{Connection: connID}
	if err := m.placeRun(ctx, &p, &inv); err != nil {
		return "", err
	}
	if m.Links == nil || !m.Links(ctx, s.Kind, pluginID, connID) {
		return "", errors.New("No data source is linked to this plugin connection")
	}
	e := &egressFor{Plugin: &p, Connection: connID, Values: values}
	resolved, err := m.resolved(ctx, e)
	if err != nil {
		return "", err
	}
	outcome := "success; " + s.Kind + "." + field
	if purpose != "" {
		outcome += " for " + purpose
	}
	if err := platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "core", Action: "plugin.connection.secret", Resource: pluginID + "/" + connID, Outcome: outcome}); err != nil {
		// No record, no secret.
		return "", errors.New("Could not record the use of the plugin's credential")
	}
	return resolved[source], nil
}

// listShared answers GET /api/plugins/shared-connections?kind=: the
// connections the caller may link a data source of that kind to.
func (m *Module) listShared(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind == "" {
		platform.Error(w, 400, "Name the data source kind")
		return
	}
	platform.JSON(w, 200, m.SharedConnections(r.Context(), platform.CurrentUser(r).ID, kind))
}
