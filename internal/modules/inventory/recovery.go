package inventory

import (
	"context"

	"wemanageit/internal/platform"
)

// RecoveryAsset is a present asset as Recovery reads it
// (internal/modules/recovery): its identity, the permission that guards it
// and the site, stage and criticality set on it.
type RecoveryAsset struct {
	ID, Key, Kind, Name, Ref string
	PermKind, PermID, Scope  string
	Site, Stage              string
	Criticality              int
}

// RecoveryEdge is an active relationship between two present assets, by
// their keys.
type RecoveryEdge struct {
	From, To, Type string
}

// RecoveryGraph is one tenant's present assets and the active edges
// among them. Collected is false until a collection has finished, so an
// empty inventory reads as not known rather than as nothing to protect.
type RecoveryGraph struct {
	Assets    []RecoveryAsset
	Edges     []RecoveryEdge
	Collected bool
}

// RecoveryGraph reads a tenant's graph for Recovery, without filtering
// by person: Recovery decides what each person sees with Readable. It
// reads each table once, so its cost grows with the number of assets.
func (m *Module) RecoveryGraph(ctx context.Context, tenantID int64) (RecoveryGraph, error) {
	g := RecoveryGraph{Assets: []RecoveryAsset{}, Edges: []RecoveryEdge{}}
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_sources WHERE last_finished IS NOT NULL AND tenant_id=$1)`, tenantID).Scan(&g.Collected); err != nil {
		return g, err
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.key,a.kind,a.name,a.source_ref,a.perm_kind,a.perm_id,a.scope,COALESCE(t.site,''),COALESCE(t.stage,''),COALESCE(t.criticality,0)
 FROM inventory_assets a LEFT JOIN inventory_attributes t ON t.asset_id=a.id AND t.tenant_id=a.tenant_id
 WHERE a.state='present' AND a.tenant_id=$1 ORDER BY a.key`, tenantID)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var a RecoveryAsset
		var crit int16
		if err := rows.Scan(&a.ID, &a.Key, &a.Kind, &a.Name, &a.Ref, &a.PermKind, &a.PermID, &a.Scope, &a.Site, &a.Stage, &crit); err != nil {
			rows.Close()
			return g, err
		}
		a.Criticality = int(crit)
		g.Assets = append(g.Assets, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return g, err
	}
	rows, err = m.DB.Query(ctx, `SELECT f.key,t.key,e.type FROM inventory_edges e
 JOIN inventory_assets f ON f.id=e.from_id AND f.state='present' JOIN inventory_assets t ON t.id=e.to_id AND t.state='present'
 WHERE e.state='active' AND e.tenant_id=$1 AND e.type IN ('runs-on','part-of','depends-on','stores-on') ORDER BY 1,2,3`, tenantID)
	if err != nil {
		return g, err
	}
	defer rows.Close()
	for rows.Next() {
		var e RecoveryEdge
		if err := rows.Scan(&e.From, &e.To, &e.Type); err != nil {
			return g, err
		}
		g.Edges = append(g.Edges, e)
	}
	return g, rows.Err()
}

// ReadableBy decides, for one person, which assets they may read, as the
// inventory's own lists do. It computes what they may see once; nothing
// is readable when that fails.
func (m *Module) ReadableBy(ctx context.Context, u platform.User) func(assetID string) bool {
	vis, err := m.visible(ctx, m.viewerOf(ctx, u))
	if err != nil {
		return func(string) bool { return false }
	}
	return vis.has
}
