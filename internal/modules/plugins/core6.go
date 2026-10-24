package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"wemanageit/internal/pluginkit"
)

// API 6 contributions Core's own modules consume: assets and relations
// for the service map's inventory (item 5), and fact collectors and check
// bundles for Compliance (item 51). The consumers live in their own
// modules and reach this one through the interfaces below, wired by the
// server, so neither imports the other.

// AssetIntake is the inventory's plugin intake
// (inventory.ValidateContribution, RegisterPlugin and UnregisterPlugin
// behind an adapter). Contributions travel as JSON in the inventory's
// PluginContribution shape: {plugin, types, relations, interval}, the
// interval in nanoseconds; collect returns one PluginReport page as JSON.
type AssetIntake interface {
	ValidateAssets(contribution json.RawMessage) error
	RegisterAssets(contribution json.RawMessage, connection string, collect func(ctx context.Context, cursor string) (json.RawMessage, error)) error
	UnregisterAssets(ctx context.Context, plugin, connection string)
}

// ComplianceCheck type-checks a plugin's compliance checks (their CEL) at
// install; the compliance module provides it.
type ComplianceCheck func(m *pluginkit.Manifest) error

// assetContribution is a manifest's contributes.assets in the inventory's
// PluginContribution shape.
func assetContribution(mf *pluginkit.Manifest) (json.RawMessage, bool) {
	if mf.API < 6 || mf.Contributes == nil || mf.Contributes.Assets == nil {
		return nil, false
	}
	a := mf.Contributes.Assets
	relations := a.Relations
	if relations == nil {
		relations = []pluginkit.AssetRelation{}
	}
	raw, _ := json.Marshal(map[string]any{"plugin": mf.ID, "types": a.Types, "relations": relations, "interval": a.Every()})
	return raw, true
}

// validateCore asks Core's consumers to check what a manifest contributes
// to them, at install.
func (m *Module) validateCore(mf *pluginkit.Manifest) error {
	if c, ok := assetContribution(mf); ok && m.Host.Assets != nil {
		if err := m.Host.Assets.ValidateAssets(c); err != nil {
			return fmt.Errorf("The plugin's assets are not valid: %v; nothing was installed", err)
		}
	}
	if mf.Contributes != nil && len(mf.Contributes.ComplianceChecks) > 0 && m.Host.ComplianceCheck != nil {
		if err := m.Host.ComplianceCheck(mf); err != nil {
			return fmt.Errorf("The plugin's compliance checks are not valid: %v; nothing was installed", err)
		}
	}
	return nil
}

// registered remembers which plugin connections the inventory collects,
// by plugin@version/connection.
var registered sync.Map

// registerAssets registers a connection's asset collection with the
// inventory, once per plugin version; the inventory runs it on the
// declared interval.
func (m *Module) registerAssets(p *Installed, conn string) {
	c, ok := assetContribution(&p.Manifest)
	if !ok || m.Host.Assets == nil {
		return
	}
	key := p.ID + "@" + p.Version + "/" + conn
	if _, done := registered.LoadOrStore(key, true); done {
		return
	}
	plugin, source := p.ID, p.Manifest.Contributes.Assets.Source
	collect := func(ctx context.Context, cursor string) (json.RawMessage, error) {
		cur, _, err := m.Plugin(ctx, plugin)
		if err != nil {
			return nil, err
		}
		args := map[string]any{"cursor": nil}
		if cursor != "" {
			args["cursor"] = cursor
		}
		return m.runFor(withInvocation(ctx, invocation{Purpose: "inventory"}), &cur, conn, source, args, nil)
	}
	if err := m.Host.Assets.RegisterAssets(c, conn, collect); err != nil {
		registered.Delete(key)
	}
}

// unregisterAssets stops the inventory collecting a connection ("" with
// all of them gone: every connection the module registered).
func (m *Module) unregisterAssets(ctx context.Context, plugin, conn string) {
	if m.Host.Assets == nil {
		return
	}
	registered.Range(func(k, _ any) bool {
		key := k.(string)
		id, rest, _ := strings.Cut(key, "@")
		_, c, _ := strings.Cut(rest, "/")
		if id == plugin && (conn == "*" || c == conn) {
			registered.Delete(key)
			m.Host.Assets.UnregisterAssets(ctx, plugin, c)
		}
		return true
	})
}

// ComplianceFacts runs a plugin's fact handler for one asset, for the
// compliance module: {assetKey} for each of the plugin's connections in
// turn until one answers a value, which must match the family's schema and
// size; values under secret-looking keys are redacted.
func (m *Module) ComplianceFacts(ctx context.Context, plugin, family, assetKey string) (any, error) {
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil {
		return nil, err
	}
	f, ok := p.Manifest.ComplianceFactFamily(family)
	if !ok || p.Manifest.API < 6 {
		return nil, fmt.Errorf("%s declares no fact family %q", p.Manifest.Name, family)
	}
	if len(assetKey) > 500 {
		return nil, errors.New("The asset key is too long")
	}
	conns, err := m.ConnectionIDs(ctx, &p)
	if err != nil {
		return nil, err
	}
	var failures []string
	for _, conn := range conns {
		raw, err := m.runFor(withInvocation(ctx, invocation{Purpose: "compliance"}), &p, conn, f.Handler, map[string]any{"assetKey": assetKey}, nil)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if len(raw) > f.Limit() {
			return nil, fmt.Errorf("The fact is larger than %d bytes", f.Limit())
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, errors.New("The fact is not JSON")
		}
		if err := pluginkit.ValidateValue(f.Schema, v); err != nil {
			return nil, fmt.Errorf("The fact does not match its schema: %v", err)
		}
		return redactFact(v), nil
	}
	if len(failures) > 0 {
		return nil, errors.New(strings.Join(failures, "; "))
	}
	return nil, nil
}

// redactFact hides values under keys that look like secrets, as agent
// facts are.
func redactFact(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if secretish.MatchString(k) {
				x[k] = "[redacted]"
			} else {
				x[k] = redactFact(e)
			}
		}
	case []any:
		for i, e := range x {
			x[i] = redactFact(e)
		}
	}
	return v
}

// unregisterWorkspace stops the inventory collecting a workspace's
// connections of a plugin, when the plugin is disabled there.
func (m *Module) unregisterWorkspace(ctx context.Context, plugin, ws string) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM plugin_connections WHERE plugin=$1 AND workspace_id::text=$2`, plugin, ws)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		m.unregisterAssets(ctx, plugin, id)
	}
}
