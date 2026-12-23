package pluginkit

import (
	"slices"
	"strconv"
	"strings"
)

// Plugin API 18 adds contributes.secretRotators: ways to rotate a secret of
// Secrets Management that a provider issues, such as an API token
// (docs/PLUGINS.md, "Rotating provider tokens"). The provider makes the
// value, so the old and the new one both work until Core revokes one.
//
//   - Check, a read handler, gets {settings, value} and fails unless the
//     provider takes value.
//   - Create, a write handler, gets {settings, value}, signs in with value
//     and answers {value}: a new token with the same rights. The old one
//     keeps working.
//   - Revoke, a write handler, gets {settings, value, with}, signs in with
//     the token "with" and ends the token value. One that is already gone
//     is not an error.
//
// Core alone runs them, for nobody and without a connection. They reach
// only Hosts and the addresses in settings marked egress.

// SecretRotator is one way to rotate a provider's token.
type SecretRotator struct {
	ID          string                 `json:"id"`
	Label       string                 `json:"label"`
	Description string                 `json:"description,omitempty"`
	Settings    []SecretRotatorSetting `json:"settings,omitempty"`
	// Hosts are the provider's fixed hosts, each also in egress.
	Hosts  []string `json:"hosts,omitempty"`
	Check  string   `json:"check"`
	Create string   `json:"create"`
	Revoke string   `json:"revoke"`
}

// SecretRotatorSetting is a setting of a rotation policy. It is never a
// secret. Egress marks an https address the handlers may reach.
type SecretRotatorSetting struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Hint     string `json:"hint,omitempty"`
	Required bool   `json:"required,omitempty"`
	Egress   bool   `json:"egress,omitempty"`
}

// SecretRotators are the plugin's, none for an older API.
func (m *Manifest) SecretRotators() []SecretRotator {
	if m.API < 18 || m.Contributes == nil {
		return nil
	}
	return m.Contributes.SecretRotators
}

func (m *Manifest) secretRotatorHandler(h string) bool {
	return h != "" && slices.ContainsFunc(m.SecretRotators(), func(r SecretRotator) bool { return h == r.Check || h == r.Create || h == r.Revoke })
}

func (m *Manifest) api18Problems(handler func(where, name, mode string), bad func(string, ...any)) {
	if m.Contributes == nil || len(m.Contributes.SecretRotators) == 0 {
		return
	}
	if m.API < 18 {
		bad("contributes.secretRotators needs api 18")
	}
	if len(m.Contributes.SecretRotators) > 20 {
		bad("contributes.secretRotators: up to 20")
	}
	ids := map[string]bool{}
	for _, r := range m.Contributes.SecretRotators {
		w := "secret rotator " + strconv.Quote(r.ID)
		if !notifyIDKey.MatchString(r.ID) || ids[r.ID] {
			bad("%s: ids are unique, start with a lowercase letter and use letters, digits and hyphens", w)
		}
		ids[r.ID] = true
		if l := strings.TrimSpace(r.Label); l == "" || len(l) > 60 || len(r.Description) > 300 {
			bad("%s: label is required, up to 60 characters; description up to 300", w)
		}
		handler(w+" check", r.Check, "read")
		handler(w+" create", r.Create, "write")
		handler(w+" revoke", r.Revoke, "write")
		if r.Create != "" && r.Create == r.Revoke {
			bad("%s: create and revoke are different handlers", w)
		}
		reaches := len(r.Hosts) > 0
		for _, h := range r.Hosts {
			if !validHost(h) || !contains(m.Egress, h) {
				bad("%s: host %q is a fixed host that egress lists too", w, h)
			}
		}
		if len(r.Settings) > 12 {
			bad("%s: up to 12 settings", w)
		}
		seen := map[string]bool{}
		for _, s := range r.Settings {
			if !namePattern.MatchString(s.Name) || len(s.Name) > 40 || seen[s.Name] || strings.TrimSpace(s.Label) == "" || len(s.Label) > 60 {
				bad("%s setting %q: unique names of letters and digits, with a label up to 60 characters", w, s.Name)
			}
			seen[s.Name] = true
			if s.Egress && !s.Required {
				bad("%s setting %q: an egress setting is required", w, s.Name)
			}
			reaches = reaches || s.Egress
		}
		if !reaches {
			bad("%s: name the provider's hosts, or mark the setting holding its address egress", w)
		}
	}
}

// grants18 names what API 18 asks consent for: each rotator, which gets
// the secrets it rotates.
func (m *Manifest) grants18() []string {
	out := []string{}
	for _, r := range m.SecretRotators() {
		out = append(out, "secret-rotator:"+r.ID)
	}
	return out
}
