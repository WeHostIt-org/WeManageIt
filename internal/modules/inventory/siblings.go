package inventory

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// AssetInfo describes an asset for other features (Compliance's Describe,
// Incidents' AssetsFor): its name, kind, owner, project, stage,
// criticality and tags.
type AssetInfo struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	OwnerGroup  string `json:"ownerGroup"`
	Project     string `json:"project"`
	ProjectName string `json:"projectName"`
	Stage       string `json:"stage"`
	Criticality int    `json:"criticality"`
	// EffectiveCriticality includes what depends on the asset (§4.5).
	EffectiveCriticality int      `json:"effectiveCriticality"`
	Tags                 []string `json:"tags"`
}

// ErrUnknownAsset is returned for keys the inventory does not know.
var ErrUnknownAsset = errors.New("unknown asset")

// Describe describes one asset by key (aliases accepted). Effective owner
// and project are given when the asset has none of its own.
func (m *Module) Describe(ctx context.Context, key string) (AssetInfo, error) {
	out, err := m.AssetsFor(ctx, []string{key})
	if err != nil {
		return AssetInfo{}, err
	}
	a, ok := out[key]
	if !ok {
		return AssetInfo{}, ErrUnknownAsset
	}
	return a, nil
}

// AssetsFor describes several assets, keyed by the keys asked for; keys
// the inventory does not know are left out.
func (m *Module) AssetsFor(ctx context.Context, keys []string) (map[string]AssetInfo, error) {
	s, err := m.graph(ctx)
	if err != nil {
		return nil, err
	}
	meta := m.loadMeta(ctx)
	projects := m.names(ctx, `SELECT id::text,name FROM inventory_projects`)
	out := map[string]AssetInfo{}
	for _, key := range keys {
		// An asset ID works as well as a key (Incidents' AssetsByID).
		id := key
		if s.nodes[id] == nil {
			id = s.byKey[key]
		}
		if id == "" {
			id = s.byKey[aliasKey(key)]
		}
		if id == "" {
			id, _ = m.Resolve(ctx, key)
		}
		if id == "" || s.nodes[id] == nil {
			continue
		}
		id = s.canon(id)
		n := s.nodes[id]
		a := s.attrs[id]
		d := &ctxData{s: s, meta: meta}
		info := AssetInfo{ID: id, Key: n.key, Kind: n.kind, Name: n.name, OwnerGroup: s.effOwner[id], Project: s.effProject[id], Stage: a.stage,
			Criticality: a.criticality, EffectiveCriticality: s.effCrit[id], Tags: d.tags(n)}
		if info.Stage == "" {
			info.Stage = stageFromTags(info.Tags)
		}
		info.ProjectName = projects[info.Project]
		out[key] = info
	}
	return out, nil
}

// ServicesOf lists the service assets an asset (by ID or key) is part of,
// for Incidents.
func (m *Module) ServicesOf(ctx context.Context, idOrKey string) ([]string, error) {
	s, err := m.graph(ctx)
	if err != nil {
		return nil, err
	}
	n := s.nodes[idOrKey]
	if n == nil {
		if id := s.byKey[idOrKey]; id != "" {
			n = s.nodes[id]
		}
	}
	if n == nil {
		return []string{}, nil
	}
	kind, id, _ := strings.Cut(n.key, ":")
	return m.ServicesFor(ctx, kind, id)
}

// ImpactFor computes an impact in process, as POST /api/inventory/impact
// does, with the viewer's visibility (hidden assets counted, not named).
func (m *Module) ImpactFor(r *http.Request, targets []string, op string) (Impact, error) {
	ctx := r.Context()
	s, err := m.graph(ctx)
	if err != nil {
		return Impact{}, err
	}
	vis, err := m.visibleCanon(ctx, m.viewerFor(r), s)
	if err != nil {
		return Impact{}, err
	}
	var readable []string
	for _, id := range s.resolveTargets(targets) {
		if vis.has(id) {
			readable = append(readable, id)
		}
	}
	if len(readable) == 0 {
		return Impact{}, ErrUnknownAsset
	}
	return m.computeImpact(ctx, s, readable, op, vis)
}
