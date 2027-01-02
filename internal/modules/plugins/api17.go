package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"

	"wemanageit/internal/pluginkit"
)

// syncFlowTemplates brings the Flow templates an API 17 plugin ships
// into the template library, archived (disabled), after it is installed
// or updated. A plugin that ships none archives any it shipped before.
func (m *Module) syncFlowTemplates(ctx context.Context, b *pluginkit.Bundle, actor string, out io.Writer) {
	if m.Host.FlowTemplates == nil {
		return
	}
	files := map[string][]byte{}
	if b.Manifest.API >= 17 && b.Manifest.Contributes != nil {
		for _, t := range b.Manifest.Contributes.FlowTemplates {
			if raw, ok := b.Files[t.File]; ok && len(raw) <= pluginkit.MaxFlowTemplateBytes {
				files[t.ID] = raw
			} else {
				fmt.Fprintf(out, "Flow template %s was skipped: its file is missing or larger than 256 KB.\n", t.ID)
			}
		}
	}
	for _, p := range m.Host.FlowTemplates(context.WithoutCancel(ctx), b.Manifest.ID, b.Manifest.Name, actor, files) {
		fmt.Fprintln(out, p)
	}
	if len(files) > 0 {
		fmt.Fprintf(out, "%d Flow templates were added to the template library, archived: restore one under Flows > Templates to offer it.\n", len(files))
	}
}

// backupState answers backupState.read (API 17): backup coverage of the
// servers named (all when none, at most 200), for an administrator calling
// or background work of an instance connection. backupState.apps (API 24)
// answers it for the containers that run the plugin's own apps only.
func (m *Module) backupState(ctx context.Context, inv invocation, c hostCall, need func(string) error) (any, error) {
	if inv.Plugin.API < 17 {
		return nil, errors.New("backupState.read needs plugin API 17")
	}
	if err := need("backups.read"); err != nil {
		return nil, err
	}
	if inv.Owner != "" {
		return nil, errors.New("backupState.read reads every server's backups, which a workspace's connection may not")
	}
	if err := adminOrBackground(inv, "backupState.read"); err != nil {
		return nil, err
	}
	if c.Fn == "backupState.apps" {
		switch {
		case inv.Plugin.API < 24:
			return nil, errors.New("backupState.apps needs plugin API 24")
		case inv.Plugin.Contributes == nil || len(inv.Plugin.Contributes.Apps) == 0:
			return nil, errors.New("backupState.apps needs contributes.apps")
		case m.Host.AppBackups == nil:
			return nil, errors.New("backupState.apps is unavailable")
		}
		return m.Host.AppBackups(ctx, inv.Plugin.Contributes.Apps)
	}
	var servers []string
	if len(c.Args) > 0 {
		if err := c.arg(0, &servers); err != nil {
			return nil, errors.New("backupState.read takes a list of server IDs")
		}
	}
	if len(servers) > 200 {
		return nil, errors.New("backupState.read takes at most 200 servers")
	}
	if m.Host.BackupState == nil {
		return nil, errors.New("backupState.read is unavailable")
	}
	return m.Host.BackupState(ctx, servers)
}

// adminOrBackground says whether a run may read what only administrators
// see, such as backup coverage, with the host function fn: one an
// administrator calls, or background work Core runs with nobody calling
// (a schedule, a poll, a queued job, or Core's own run for itself). A
// public hook, a run for nobody, a Work form, an event webhook, a login,
// and a console or contribution without a person are refused.
func adminOrBackground(inv invocation, fn string) error {
	switch {
	case inv.Hook != nil || inv.Nobody || inv.Purpose == "work":
		return errors.New(fn + " is not for public requests")
	case inv.Caller != nil:
		if inv.Caller.Role != "admin" {
			return fmt.Errorf("%s needs an administrator; this call is for a %s", fn, inv.Caller.Role)
		}
		return nil
	case inv.Console || inv.Contribution != "" || inv.Login:
		return errors.New(fn + " needs an administrator calling")
	case inv.ForCore, inv.Background == "schedule", inv.Background == "poll", inv.Background == "job":
		return nil
	}
	return errors.New(fn + " needs an administrator calling, or a schedule, poll or job")
}

// InstanceConnections lists a plugin's configured instance connections
// (those no workspace owns), for live search per connection (API 17).
func (m *Module) InstanceConnections(ctx context.Context, plugin string) ([]NamedConnection, error) {
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil {
		return nil, err
	}
	list, _, err := m.Connections(ctx, &p)
	if err != nil {
		return nil, err
	}
	out := []NamedConnection{}
	for _, c := range list {
		if c.Workspace == "" && c.Configured {
			out = append(out, c)
		}
	}
	return out, nil
}

// RunOn runs a read handler on one of a plugin's named connections for
// the person in ctx, as the plugin's page would (API 17 live search).
func (m *Module) RunOn(ctx context.Context, plugin, connection, handler string, args map[string]any) (Result, error) {
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil {
		return Result{}, err
	}
	if h, ok := p.Manifest.Handlers[handler]; !ok || h.Mode != "read" {
		return Result{}, fmt.Errorf("%s has no read handler %q", p.Manifest.Name, handler)
	}
	inv, _ := invocationFrom(ctx)
	inv.Connection = connection
	return m.Run(withInvocation(ctx, inv), plugin, handler, args)
}
