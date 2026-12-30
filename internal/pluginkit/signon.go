package pluginkit

import "strings"

// SignOn (plugin API 24) lets an identity provider register an application
// Core sets up, so an administrator does not make its OpenID Connect client
// by hand (docs/PLUGINS.md, "Single sign-on for apps"). Core names no
// provider: any plugin that contributes signOn is offered under Single
// Sign-On when an app of the App catalog is installed, once per configured
// instance connection.
//
//   - Apply, a write handler, gets {key, name, slug, url, redirectUris}.
//     It makes an application and an OpenID Connect client, or updates the
//     ones it made before for the same key, and answers {id, issuer,
//     clientId, clientSecret, discovery, note}. The same key keeps its
//     client.
//   - Remove, a write handler, gets {key, id} and takes away what Apply
//     made for that key, and nothing else.
//
// Core alone runs both, after an administrator chose the connection: no
// call route, Flow, schedule or page reaches them (ContributionHandlers).
type SignOn struct {
	Label  string `json:"label"`
	Apply  string `json:"apply"`
	Remove string `json:"remove"`
}

// SignOn is the plugin's signOn contribution, nil for an older API.
func (m *Manifest) SignOn() *SignOn {
	if m.API < 24 || m.Contributes == nil {
		return nil
	}
	return m.Contributes.SignOn
}

// signOnProblems checks contributes.signOn.
func (m *Manifest) signOnProblems(handler func(where, name, mode string), bad func(string, ...any)) {
	if m.Contributes == nil || m.Contributes.SignOn == nil {
		return
	}
	x := m.Contributes.SignOn
	if m.API < 24 {
		bad("contributes.signOn needs api 24")
	}
	if l := strings.TrimSpace(x.Label); l == "" || len(l) > 40 {
		bad("contributes.signOn: label is required, up to 40 characters")
	}
	handler("contributes.signOn apply", x.Apply, "write")
	handler("contributes.signOn remove", x.Remove, "write")
	if x.Apply != "" && x.Apply == x.Remove {
		bad("contributes.signOn: apply and remove are different handlers")
	}
}

// signOnHandler says h is one of contributes.signOn's handlers.
func (m *Manifest) signOnHandler(h string) bool {
	x := m.SignOn()
	return x != nil && h != "" && (h == x.Apply || h == x.Remove)
}

// grants24 names what API 24 asks consent for: registering applications
// with the identity provider, and reading who a service desk's customers
// are.
func (m *Manifest) grants24() []string {
	var out []string
	if m.SignOn() != nil {
		out = append(out, "sign-on")
	}
	if m.WorkCustomer() != nil {
		out = append(out, "work-customer")
	}
	return out
}
