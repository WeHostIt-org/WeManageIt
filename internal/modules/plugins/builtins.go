package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Builtin is a retired plugin whose work Core now does itself (the Proxmox
// Backup Server plugin, built into the Proxmox area). While the plugin is
// not installed, its Flow steps, events and triggers keep working under the
// plugin's names: Core answers them with the built-in instead, so Flows
// and triggers made for the plugin need no change. An installed plugin
// still wins until it is removed.
type Builtin struct {
	// Manifest declares the plugin's events, Flow steps and connection, as
	// the plugin's own manifest did.
	Manifest pluginkit.Manifest
	// Connection finds a built-in connection by ID or name.
	Connection func(ctx context.Context, ref string) (string, error)
	// Webhook answers a request to the plugin's old webhook address for a
	// source and connection; nil answers 404.
	Webhook func(w http.ResponseWriter, r *http.Request, source, connection string)
	// List names the built-in's connections, ID then name.
	List func(ctx context.Context) ([][2]string, error)
	// Call runs one of the plugin's handlers on a connection, for actor.
	Call func(ctx context.Context, actor platform.User, connection, handler string, args map[string]any) (any, error)
	// Handle answers the plugin's call route for a handler on a connection,
	// with the text the caller typed to confirm; nil answers 404.
	Handle func(w http.ResponseWriter, r *http.Request, connection, handler string, args map[string]any, confirmed string)
}

// builtin is the built-in standing in for plugin id, when the plugin is not
// installed.
func (m *Module) builtin(ctx context.Context, id string) (*Builtin, bool) {
	b, ok := m.Builtins[id]
	if !ok || b == nil {
		return nil, false
	}
	if _, _, err := m.Plugin(ctx, id); err == nil {
		return nil, false
	}
	return b, true
}

// builtinInstalled describes a built-in as if it were installed, for the
// Flow step and event lookups.
func builtinInstalled(id string, b *Builtin) *Installed {
	return &Installed{ID: id, Version: "built-in", Tier: TierOfficial, Source: "core", SourceName: "Built into Core", Manifest: b.Manifest, Configured: true}
}

// runBuiltin runs a built-in's handler for a Flow step, and returns its
// result as JSON numbers, as a plugin's would come back.
func runBuiltin(ctx context.Context, b *Builtin, actor platform.User, conn, handler string, args map[string]any) (any, error) {
	res, err := b.Call(ctx, actor, conn, handler, args)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, errors.New("The step's result could not be read")
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errors.New("The step's result could not be read")
	}
	return out, nil
}
