package pluginkit

import "strings"

// WorkCustomer (plugin API 24) shows agents what another system knows about
// the customer of a service desk request: services, servers, billing status
// and past tickets (docs/PLUGINS.md, "Customer context"). A billing plugin
// finds the customer by the address on their account.
//
// Source, a read handler, gets {customer: {email, name, organisation},
// summary, issueKey, projectKey}: never the description, comments or
// fields. It answers {blocks, assets}: blocks as a panel's, and assets,
// identifiers ("scheme:value") of the inventory assets this request is
// about. It runs in two places, each only where an administrator granted
// the plugin customer context in Work Settings:
//
//   - for an agent who may edit the request and opens it, who sees blocks;
//   - for Core with no caller when a request arrives, to link its assets.
type WorkCustomer struct {
	Label  string `json:"label"`
	Source string `json:"source"`
}

// WorkCustomer is the plugin's workCustomer contribution, nil for an older
// API.
func (m *Manifest) WorkCustomer() *WorkCustomer {
	if m.API < 24 || m.Contributes == nil {
		return nil
	}
	return m.Contributes.WorkCustomer
}

// workCustomerProblems checks contributes.workCustomer.
func (m *Manifest) workCustomerProblems(handler func(where, name, mode string), bad func(string, ...any)) {
	if m.Contributes == nil || m.Contributes.WorkCustomer == nil {
		return
	}
	if m.API < 24 {
		bad("contributes.workCustomer needs api 24")
	}
	if l := strings.TrimSpace(m.Contributes.WorkCustomer.Label); l == "" || len(l) > 40 {
		bad("contributes.workCustomer: label is required, up to 40 characters")
	}
	handler("contributes.workCustomer", m.Contributes.WorkCustomer.Source, "read")
}
