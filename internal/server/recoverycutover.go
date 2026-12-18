package server

import (
	"context"

	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/probe"
)

// recoveryCutover gives Recovery's cutover and maintenance steps (RO5) the
// plugins that contribute cutover handlers (plugin API 12). Core names no
// DNS or proxy product: whatever plugin is installed and configured
// switches the traffic.
type recoveryCutover struct{ m *plugins.Module }

func wireRecoveryCutover(m *recovery.Module, p *plugins.Module) {
	if p != nil {
		m.Cutover = recoveryCutover{m: p}
	}
	m.Lookup = probe.LookupDNS
}

func (c recoveryCutover) Providers(ctx context.Context) ([]recovery.CutoverProvider, error) {
	list, err := c.m.CutoverProviders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]recovery.CutoverProvider, 0, len(list))
	for _, p := range list {
		out = append(out, recovery.CutoverProvider{ID: p.ID, Name: p.Name, Label: p.Label, Maintenance: p.Maintenance})
	}
	return out, nil
}

func (c recoveryCutover) Records(ctx context.Context, provider string) ([]recovery.CutoverZone, error) {
	zones, err := c.m.CutoverRecords(ctx, provider)
	if err != nil {
		return nil, err
	}
	out := make([]recovery.CutoverZone, 0, len(zones))
	for _, z := range zones {
		rz := recovery.CutoverZone{ID: z.ID, Name: z.Name, Records: make([]recovery.CutoverRecord, 0, len(z.Records))}
		for _, r := range z.Records {
			rz.Records = append(rz.Records, recovery.CutoverRecord{ID: r.ID, Type: r.Type, Name: r.Name, Content: r.Content, TTL: r.TTL, Outside: r.Outside})
		}
		out = append(out, rz)
	}
	return out, nil
}

func changesFor(in []recovery.CutoverChange) []plugins.CutoverChange {
	out := make([]plugins.CutoverChange, 0, len(in))
	for _, c := range in {
		out = append(out, plugins.CutoverChange{Zone: c.Zone, ID: c.ID, Type: c.Type, Name: c.Name, From: c.From, To: c.To, TTL: c.TTL})
	}
	return out
}

func (c recoveryCutover) Apply(ctx context.Context, provider, key string, changes []recovery.CutoverChange) ([]recovery.CutoverResult, error) {
	res, err := c.m.CutoverApply(ctx, provider, key, changesFor(changes))
	if err != nil {
		return nil, err
	}
	out := make([]recovery.CutoverResult, 0, len(res))
	for _, r := range res {
		out = append(out, recovery.CutoverResult{Zone: r.Zone, ID: r.ID, OK: r.OK, Content: r.Content, TTL: r.TTL, Error: r.Error})
	}
	return out, nil
}

func (c recoveryCutover) Maintenance(ctx context.Context, provider, key string, on bool, records []recovery.CutoverChange) error {
	return c.m.CutoverMaintenance(ctx, provider, key, on, changesFor(records))
}
