package inventory

import (
	"context"
	"strings"
)

// Nearby lists the assets within depth steps (1 to 4) of the named ones,
// over every relationship in either direction, by asset key and by
// asset:<ID>, with how many steps away each is: 0 for the named ones
// themselves. Keys may be asset:<ID>. It reads as the system, for ranking
// only: the caller decides what a person may see of what it finds.
func (m *Module) Nearby(ctx context.Context, keys []string, depth int) (map[string]int, error) {
	s, err := m.graph(ctx)
	if err != nil {
		return nil, err
	}
	distance := map[string]int{}
	var frontier []string
	for _, k := range keys {
		id, ok := strings.CutPrefix(k, "asset:")
		if !ok {
			if id, err = m.Resolve(ctx, k); err != nil {
				return nil, err
			}
		}
		if id = s.canon(id); s.nodes[id] == nil {
			continue
		}
		if _, seen := distance[id]; !seen {
			distance[id] = 0
			frontier = append(frontier, id)
		}
	}
	for d := 1; d <= min(max(depth, 1), 4) && len(frontier) > 0; d++ {
		var next []string
		for _, x := range frontier {
			for _, links := range [][]link{s.out[x], s.in[x]} {
				for _, l := range links {
					if _, seen := distance[l.other]; !seen && s.nodes[l.other] != nil {
						distance[l.other] = d
						next = append(next, l.other)
					}
				}
			}
		}
		frontier = next
	}
	out := make(map[string]int, 2*len(distance))
	if len(distance) == 0 {
		return out, nil
	}
	// The facets merged into an asset are as near as it is.
	for id, n := range s.nodes {
		if d, ok := distance[s.canon(id)]; ok {
			out[n.key], out["asset:"+id] = d, d
		}
	}
	return out, nil
}
