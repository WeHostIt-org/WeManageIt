package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"wemanageit/internal/platform"
)

// Alert and event fields for Incidents (API 6, item 4): an alert or event
// may name the server it is about by identifier, the plugin's own asset,
// the asset that probably caused it, its scope and labels. Core resolves
// the identifier itself and puts the rest in the alert's details, where
// incident rules and labelMatchers read them. Plugins may also report that
// someone acknowledged their alert in the service (Zabbix).

// AssetRef names a plugin's own asset.
type AssetRef struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// ResourceRef names the Core server an alert is about: by ID, or by an
// identifier Core resolves (hostname:, fqdn:, ip:).
type ResourceRef struct {
	EnvironmentID string `json:"environmentId,omitempty"`
	Identifier    string `json:"identifier,omitempty"`
}

// incidentFields are the API 6 fields of an alert or event.
type incidentFields struct {
	Resource *ResourceRef      `json:"resource,omitempty"`
	Asset    *AssetRef         `json:"asset,omitempty"`
	Cause    *AssetRef         `json:"cause,omitempty"`
	Scope    string            `json:"scope,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
}

var (
	alertLabel  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,63}$`)
	identScheme = regexp.MustCompile(`^(hostname|fqdn|ip|environment):.{1,253}$`)
)

// place resolves an alert's API 6 fields into its environment and details.
// A workspace's connection never attaches alerts to Core's servers: its
// data comes from the workspace, which might name a server it cannot see,
// so the identifier stays in the details only.
func (m *Module) place(ctx context.Context, inv invocation, f incidentFields, a *Alert) error {
	if a.Details == nil {
		a.Details = map[string]string{}
	}
	if inv.Plugin.API < 6 {
		return nil
	}
	conn := inv.Connection
	a.Details["plugin.connection"] = conn
	scope := f.Scope
	if scope == "" && inv.Scope != nil {
		scope = inv.Scope.ID
	}
	if scope != "" {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plugin_scopes WHERE plugin=$1 AND connection=$2 AND scope=$3)`, inv.Plugin.ID, conn, scope).Scan(&ok)
		if !ok {
			return fmt.Errorf("scope %q is not one of the connection's", scope)
		}
		a.Details["plugin.scope"] = scope
	}
	if ws := m.recordWorkspace(ctx, inv.Plugin.ID, conn, scope); ws != "" {
		a.Details["plugin.workspace"] = ws
	}
	for name, ref := range map[string]*AssetRef{"plugin.asset": f.Asset, "plugin.cause": f.Cause} {
		if ref == nil {
			continue
		}
		if !tabID.MatchString(ref.Type) || ref.ID == "" || len(ref.ID) > 200 {
			return fmt.Errorf("%s names an asset as {type, id}", strings.TrimPrefix(name, "plugin."))
		}
		a.Details[name] = ref.Type + "/" + ref.ID
	}
	if len(f.Labels) > 32 {
		return errors.New("up to 32 labels")
	}
	keys := make([]string, 0, len(f.Labels))
	for k := range f.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := f.Labels[k]
		if !alertLabel.MatchString(k) || len(v) > 256 || strings.HasPrefix(k, "plugin.") || strings.HasPrefix(k, "wmi") {
			return fmt.Errorf("label %q: keys up to 64 characters (not plugin.* or wmi*), values up to 256", k)
		}
		a.Details["label."+k] = v
	}
	if inv.Owner != "" {
		// See above: a workspace's alert stays off Core's servers.
		if a.EnvironmentID != "" {
			a.Details["plugin.server"] = a.EnvironmentID
		}
		a.EnvironmentID = ""
		if f.Resource != nil && f.Resource.Identifier != "" {
			a.Details["plugin.identifier"] = f.Resource.Identifier
		}
		return nil
	}
	if r := f.Resource; r != nil {
		switch {
		case r.EnvironmentID != "":
			a.EnvironmentID = r.EnvironmentID
		case r.Identifier != "":
			if !identScheme.MatchString(r.Identifier) {
				return errors.New("resource identifier is hostname:, fqdn:, ip: or environment: and a value")
			}
			a.Details["plugin.identifier"] = r.Identifier
			if m.Host.ResolveServer != nil {
				if env, err := m.Host.ResolveServer(ctx, r.Identifier); err == nil && env != "" {
					a.EnvironmentID = env
				}
			}
		}
	}
	return nil
}

var tabID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// raiseFields reads an alerts.raise argument's API 6 fields.
func raiseFields(raw json.RawMessage) incidentFields {
	var f incidentFields
	_ = json.Unmarshal(raw, &f)
	return f
}

// acknowledge records that someone acknowledged (or no longer does) one
// of the plugin's alerts in its service, and tells Incidents.
func (m *Module) acknowledge(ctx context.Context, inv invocation, key string, raw json.RawMessage, ack bool) error {
	var in struct {
		Actor   string `json:"actor"`
		Message string `json:"message"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &in); err != nil {
			return errors.New("alerts.acknowledge takes {actor, message}")
		}
	}
	if key == "" || len(key) > 200 || len(in.Actor) > 120 || len(in.Message) > 2000 {
		return errors.New("alerts.acknowledge needs the alert's key, an actor up to 120 characters and a message up to 2000")
	}
	actor := inv.Plugin.Name
	if in.Actor != "" {
		actor += ":" + in.Actor
	}
	action := "plugin.alert.acknowledge"
	if !ack {
		action = "plugin.alert.unacknowledge"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, Action: action, Resource: alertKey(inv.Plugin.ID, key), Outcome: "external",
		Details: map[string]any{"message": in.Message}})
	if m.Host.Acknowledge == nil {
		return nil
	}
	return m.Host.Acknowledge(ctx, alertKey(inv.Plugin.ID, key), actor, in.Message, ack)
}
