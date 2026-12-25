package plugins

import (
	"context"

	"wemanageit/internal/pluginkit"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

// consumer makes a plugin's connection the consumer of the shared values it
// names: its version and bundle are its code, and the connection's other
// fields say which service it talks to.
func consumer(ctx context.Context, p *pluginkit.Manifest, connection string, values map[string]string) context.Context {
	open := map[string]string{}
	for _, f := range p.Connection.Fields {
		v := values[f.ID]
		if f.Type == "secret" && v != "" && !secretref.Is(v) {
			v = "set"
		}
		open[f.ID] = v
	}
	return sharedvalues.WithConsumer(ctx, sharedvalues.Consumer{Kind: "plugin", ID: p.ID + "/" + connection, Name: p.Name,
		Print: sharedvalues.Print(p.ID, p.Version, p.Code(), open)})
}
