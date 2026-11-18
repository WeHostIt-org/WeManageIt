package server

import (
	"context"
	"encoding/json"

	"wemanageit/internal/modules/notify"
	"wemanageit/internal/modules/plugins"
)

// notifyPlugins gives Notifications the installed plugins' contributions
// and runs their handlers (plugin API 8).
type notifyPlugins struct{ m *plugins.Module }

func (n notifyPlugins) NotifyPlugins(ctx context.Context) ([]notify.Plugin, error) {
	list, err := n.m.NotifyPlugins(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]notify.Plugin, 0, len(list))
	for _, p := range list {
		out = append(out, notify.Plugin{ID: p.ID, Name: p.Name, Publisher: p.Publisher, Version: p.Version, Notify: p.Notify, Setup: p.Setup})
	}
	return out, nil
}

func (n notifyPlugins) RunNotify(ctx context.Context, run notify.PluginRun) (json.RawMessage, error) {
	return n.m.RunNotify(ctx, plugins.NotifyRun{Plugin: run.Plugin, Handler: run.Handler, Args: run.Args, Hosts: run.Hosts, Secrets: run.Secrets})
}
