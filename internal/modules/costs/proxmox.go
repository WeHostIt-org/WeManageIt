package costs

import (
	"context"
	"strings"
	"time"
)

// ProxmoxNodeCosts is each node's cost for a month from the manual costs
// that target a node of a Proxmox cluster ("<cluster>/<node>"), in the
// reporting currency's micro-units, for the Proxmox cost view. A cost
// whose currency has no rate is left out.
func (m *Module) ProxmoxNodeCosts(ctx context.Context, cluster string, month time.Time) (map[string]int64, string, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return nil, "", err
	}
	month = monthStart(month)
	rates, err := m.ratesFor(ctx, month, m.now(), s.Overrides)
	if err != nil {
		return nil, "", err
	}
	list, err := m.manualCosts(ctx)
	if err != nil {
		return nil, "", err
	}
	out := map[string]int64{}
	for _, c := range list {
		node, ok := strings.CutPrefix(c.Target, cluster+"/")
		if c.TargetKind != "proxmox-node" || !ok || node == "" {
			continue
		}
		v, ok := rates.convert(c.monthly(month), c.Currency, s.Currency)
		if !ok {
			continue
		}
		out[node] += v
	}
	return out, s.Currency, nil
}
