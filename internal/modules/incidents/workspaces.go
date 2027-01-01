package incidents

import (
	"context"

	"wemanageit/internal/pluginkit"
	"wemanageit/internal/sections"
)

// An incident belongs to every workspace it has a stored link to
// (docs/INCIDENTS.md, "In Other Workspaces"): the one it was declared in,
// those of the resources it names and of its alerts, and Security & Access
// for findings and compliance.

// placedIn is the condition that incident i belongs to a workspace, with
// its seven parameters numbered from $11; the first is the workspace, and
// "" is all of them.
func (m *Module) placedIn(ctx context.Context) string {
	kinds := `x.kind=ANY($12::text[])`
	if m.inventoried(ctx) {
		kinds = `CASE WHEN x.kind='asset' THEN EXISTS(SELECT 1 FROM inventory_assets ia WHERE ia.id=x.asset_id AND ia.kind=ANY($12::text[])) ELSE ` + kinds + ` END`
	}
	return `($11='' OR i.made_in=$11 OR i.source=ANY($13::text[])
 OR EXISTS(SELECT 1 FROM incident_resources x WHERE x.incident_id=i.id AND ` + kinds + `)
 OR EXISTS(SELECT 1 FROM incident_signals s JOIN alerts a ON a.id=s.alert_id WHERE s.incident_id=i.id AND ` + sections.Match{}.SQL("a.type", 14) + `))`
}

func placeArgs(workspace string) []any {
	return append([]any{workspace, sections.ResourcesIn(workspace), sections.SourcesIn(workspace)}, sections.AlertsIn(workspace).Args()...)
}

// inventoried says whether ctx may ask the inventory what an asset is; a
// tenant's incidents name none.
func (m *Module) inventoried(ctx context.Context) bool {
	var ok bool
	return !inTenant(ctx) && m.DB.QueryRow(ctx, `SELECT to_regclass('inventory_assets') IS NOT NULL`).Scan(&ok) == nil && ok
}

// place fills in the workspaces of incidents, as placedIn finds them.
func (m *Module) place(ctx context.Context, list []*Incident) error {
	if len(list) == 0 {
		return nil
	}
	ids, assets := []string{}, []string{}
	for _, i := range list {
		ids = append(ids, i.ID)
		for _, r := range i.Resources {
			if r.Kind == "asset" {
				assets = append(assets, r.AssetID)
			}
		}
	}
	read := func(sql string, ids []string, each func(id, value string)) error {
		rows, err := m.DB.Query(ctx, sql, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, value string
			if err = rows.Scan(&id, &value); err != nil {
				return err
			}
			each(id, value)
		}
		return rows.Err()
	}
	types, kinds := map[string][]string{}, map[string]string{}
	if err := read(`SELECT DISTINCT s.incident_id::text,a.type FROM incident_signals s JOIN alerts a ON a.id=s.alert_id WHERE s.incident_id=ANY($1::uuid[])`, ids,
		func(id, t string) { types[id] = append(types[id], t) }); err != nil {
		return err
	}
	if len(assets) > 0 && m.inventoried(ctx) {
		if err := read(`SELECT id::text,kind FROM inventory_assets WHERE id::text=ANY($1)`, assets, func(id, kind string) { kinds[id] = kind }); err != nil {
			return err
		}
	}
	for _, i := range list {
		has := map[string]bool{i.MadeIn: true, sections.WorkspaceOfSource(i.Source): true}
		for _, r := range i.Resources {
			kind := r.Kind
			if kind == "asset" && kinds[r.AssetID] != "" {
				kind = kinds[r.AssetID]
			}
			has[sections.WorkspaceOfResource(kind)] = true
		}
		for _, t := range types[i.ID] {
			has[sections.WorkspaceOfAlert(t)] = true
		}
		i.Workspaces = []string{}
		for _, id := range pluginkit.Areas {
			if has[id] {
				i.Workspaces = append(i.Workspaces, id)
			}
		}
	}
	return nil
}
