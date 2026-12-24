package recovery

import (
	"context"

	"wemanageit/internal/platform/tenant"
)

// Standings are the last collected facts judged now, by inventory asset
// ID, for Readiness (docs/READINESS.md). They are read as the system and
// name the parts and policies involved: whoever shows them decides what a
// person may see. The map is empty before the first collection.
func (m *Module) Standings(ctx context.Context) (map[string]Judged, error) {
	t := int64(tenant.Of(ctx))
	f, ok, err := m.loadFacts(ctx, t)
	if err != nil || !ok {
		return map[string]Judged{}, err
	}
	s, err := m.settings(ctx, m.DB, t)
	if err != nil {
		return nil, err
	}
	objs, err := m.objectives(ctx, t)
	if err != nil {
		return nil, err
	}
	out := map[string]Judged{}
	for _, sf := range f.Services {
		if sf.AssetID == "" {
			continue
		}
		var o *Objective
		if x, ok := objs[sf.Key]; ok {
			o = &x
		}
		out[sf.AssetID] = Judge(sf, o, s.rules(), f.CollectedAt, m.now())
	}
	return out, nil
}
