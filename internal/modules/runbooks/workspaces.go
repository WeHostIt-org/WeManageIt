package runbooks

import (
	"context"

	"wemanageit/internal/pluginkit"
	"wemanageit/internal/sections"
)

// place fills in the workspaces Runbooks belong to, from what they are
// linked to: a workspace itself, Servers and Stacks, the kind of an asset,
// and the workspace of an alert type. A Runbook for an alert is one for the
// incidents it opens, so it belongs to Incidents too.
func (m *Module) place(ctx context.Context, list []*Runbook) {
	kinds, assets := map[string]string{}, []string{}
	for _, b := range list {
		for _, l := range b.Links {
			if l.Kind == "asset" {
				assets = append(assets, l.Ref)
			}
		}
	}
	var inventory bool
	if len(assets) > 0 && m.DB.QueryRow(ctx, `SELECT to_regclass('inventory_assets') IS NOT NULL`).Scan(&inventory) == nil && inventory {
		if rows, err := m.DB.Query(ctx, `SELECT id::text,kind FROM inventory_assets WHERE id::text=ANY($1)`, assets); err == nil {
			for rows.Next() {
				var id, kind string
				if rows.Scan(&id, &kind) == nil {
					kinds[id] = kind
				}
			}
			rows.Close()
		}
	}
	for _, b := range list {
		has := map[string]bool{}
		for _, l := range b.Links {
			switch l.Kind {
			case "workspace":
				has[l.Ref] = true
			case "environment", "stack":
				has["infrastructure"] = true
			case "asset":
				has[sections.WorkspaceOfResource(kinds[l.Ref])] = true
			case "alert-type":
				has[sections.WorkspaceOfAlert(l.Ref)], has["incidents"] = true, true
			case "alerter":
				has["incidents"] = true
			}
		}
		b.Workspaces = []string{}
		for _, id := range pluginkit.Areas {
			if has[id] {
				b.Workspaces = append(b.Workspaces, id)
			}
		}
	}
}
