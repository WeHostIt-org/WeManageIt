package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// The network inventory (docs/NETWORK-INVENTORY.md): plugins that contribute
// network (API 19) list DHCP leases and keep DNS records.

// NetworkProvider is one plugin connection. ID is <plugin>|<connection>.
type NetworkProvider struct {
	ID, Name    string
	Leases, DNS bool
}

// NetworkLease is an address a DHCP server handed out.
type NetworkLease struct {
	Address string `json:"address"`
	MAC     string `json:"mac"`
	Name    string `json:"name"`
}

// NetworkZone is a DNS zone and its records.
type NetworkZone struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Records []NetworkRecord `json:"records"`
}

// NetworkRecord is one DNS record as the plugin sees it now.
type NetworkRecord struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
}

// NetworkChange adds a record (From is empty), or changes one that still
// holds From.
type NetworkChange struct {
	Zone string `json:"zone"`
	ID   string `json:"id"`
	Type string `json:"type"`
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
	TTL  int    `json:"ttl"`
}

// NetworkResult is what the plugin says about one change, in order.
type NetworkResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

const (
	maxNetworkLeases  = 50000
	maxNetworkZones   = 500
	maxNetworkRecords = 50000
)

var errNoNetwork = errors.New("That plugin connection can no longer be reached")

// NetworkProviders lists every configured instance connection of a plugin
// that contributes network.
func (m *Module) NetworkProviders(ctx context.Context) ([]NetworkProvider, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, err
	}
	out := []NetworkProvider{}
	for i := range list {
		p := &list[i]
		x := p.Manifest.Contributes.Network
		if x == nil || p.Manifest.API < 19 {
			continue
		}
		for _, c := range conns[p.ID] {
			name := x.Label
			if c.Name != "" {
				name += " (" + c.Name + ")"
			}
			out = append(out, NetworkProvider{ID: p.ID + "|" + c.ID, Name: name, Leases: x.Leases != "", DNS: x.Records != ""})
		}
	}
	return out, nil
}

// networkRun runs one of a provider's handlers.
func (m *Module) networkRun(ctx context.Context, provider string, pick func(p *Installed) string, args map[string]any, out any) error {
	plugin, conn, ok := strings.Cut(provider, "|")
	if !ok || plugin == "" {
		return errNoNetwork
	}
	list, conns, err := m.extended(ctx)
	if err != nil {
		return err
	}
	for i := range list {
		p := &list[i]
		if p.ID != plugin || p.Manifest.API < 19 || p.Manifest.Contributes.Network == nil || pick(p) == "" {
			continue
		}
		for _, c := range conns[p.ID] {
			if c.ID != conn {
				continue
			}
			raw, err := m.runContribution(ctx, p, conn, pick(p), "network", args)
			if err != nil {
				return err
			}
			if json.Unmarshal(raw, out) != nil {
				return errors.New(p.Manifest.Name + " answered in a form Core does not read")
			}
			return nil
		}
	}
	return errNoNetwork
}

// NetworkLeases asks a DHCP server's plugin for the leases in use.
func (m *Module) NetworkLeases(ctx context.Context, provider string) ([]NetworkLease, error) {
	var out struct {
		Leases []NetworkLease `json:"leases"`
	}
	if err := m.networkRun(ctx, provider, func(p *Installed) string { return p.Manifest.Contributes.Network.Leases }, map[string]any{}, &out); err != nil {
		return nil, err
	}
	if len(out.Leases) > maxNetworkLeases {
		return nil, errors.New("The plugin listed too many leases")
	}
	return out.Leases, nil
}

// NetworkRecords asks a DNS plugin for its zones and records.
func (m *Module) NetworkRecords(ctx context.Context, provider string) ([]NetworkZone, error) {
	var out struct {
		Zones []NetworkZone `json:"zones"`
	}
	if err := m.networkRun(ctx, provider, func(p *Installed) string { return p.Manifest.Contributes.Network.Records }, map[string]any{}, &out); err != nil {
		return nil, err
	}
	n := 0
	for _, z := range out.Zones {
		n += len(z.Records)
		if len(out.Zones) > maxNetworkZones || n > maxNetworkRecords || z.ID == "" || len(z.ID) > 200 || z.Name == "" || len(z.Name) > 300 {
			return nil, errors.New("The plugin listed records Core cannot use")
		}
		for _, r := range z.Records {
			if len(r.ID) > 200 || len(r.Type) > 20 || len(r.Name) > 300 || len(r.Content) > 5000 {
				return nil, errors.New("The plugin listed records Core cannot use")
			}
		}
	}
	return out.Zones, nil
}

// NetworkApply asks a DNS plugin to make exactly these changes. key is the
// same for every try of one request.
func (m *Module) NetworkApply(ctx context.Context, provider, key string, changes []NetworkChange) ([]NetworkResult, error) {
	var out struct {
		Results []NetworkResult `json:"results"`
	}
	if err := m.networkRun(ctx, provider, func(p *Installed) string { return p.Manifest.Contributes.Network.Apply }, map[string]any{"key": key, "changes": changes}, &out); err != nil {
		return nil, err
	}
	if len(out.Results) > len(changes) {
		return nil, errors.New("The plugin did not say what it changed")
	}
	for i := range out.Results {
		out.Results[i].Error = clipText(out.Results[i].Error)
	}
	return out.Results, nil
}
