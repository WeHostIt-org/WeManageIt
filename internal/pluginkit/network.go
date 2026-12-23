package pluginkit

import "strings"

// Network (plugin API 18) lets the network inventory read a DHCP server's
// leases and keep DNS records in step with the plan
// (docs/NETWORK-INVENTORY.md). Core names no provider.
//
//   - Leases, a read handler, answers {leases: [{address, mac, name}]}: the
//     addresses in use now.
//   - Records, a read handler, answers {zones: [{id, name, records: [{id,
//     type, name, content, ttl}]}]}: the zones it keeps, forward and
//     reverse. Names are whole names without a trailing dot.
//   - Apply, a write handler, gets {key, changes: [{zone, id, type, name,
//     from, to, ttl}]} and answers {results: [{ok, error}]} in the same
//     order. An empty from adds a record; otherwise it changes the record
//     only while it still holds from. It never deletes.
//
// Leases, or Records with Apply, are needed; both are allowed. Core alone
// runs them (ContributionHandlers), on instance connections, and Apply only
// for changes an administrator asked for and, by default, another approved.
type Network struct {
	Label   string `json:"label"`
	Leases  string `json:"leases,omitempty"`
	Records string `json:"records,omitempty"`
	Apply   string `json:"apply,omitempty"`
}

// networkProblems checks contributes.network.
func (m *Manifest) networkProblems(handler func(where, name, mode string), bad func(string, ...any)) {
	if m.Contributes == nil || m.Contributes.Network == nil {
		return
	}
	x := m.Contributes.Network
	if m.API < 18 {
		bad("contributes.network needs api 18")
	}
	if l := strings.TrimSpace(x.Label); l == "" || len(l) > 40 {
		bad("contributes.network: label is required, up to 40 characters")
	}
	if x.Leases == "" && x.Records == "" {
		bad("contributes.network: name leases, or records and apply")
	}
	if (x.Records == "") != (x.Apply == "") {
		bad("contributes.network: records and apply go together")
	}
	if x.Leases != "" {
		handler("contributes.network leases", x.Leases, "read")
	}
	if x.Records != "" {
		handler("contributes.network records", x.Records, "read")
	}
	if x.Apply != "" {
		handler("contributes.network apply", x.Apply, "write")
	}
}

// networkHandler says h is one of contributes.network's handlers.
func (m *Manifest) networkHandler(h string) bool {
	if m.API < 18 || m.Contributes == nil || m.Contributes.Network == nil || h == "" {
		return false
	}
	x := m.Contributes.Network
	return h == x.Leases || h == x.Records || h == x.Apply
}

// grants18 names what API 18 asks consent for: listing DHCP leases, and
// changing DNS records for the network inventory.
func (m *Manifest) grants18() []string {
	out := []string{}
	if m.API < 18 || m.Contributes == nil || m.Contributes.Network == nil {
		return out
	}
	if m.Contributes.Network.Leases != "" {
		out = append(out, "network:leases")
	}
	if m.Contributes.Network.Apply != "" {
		out = append(out, "network:dns")
	}
	return out
}
