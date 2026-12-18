package pluginkit

import "strings"

// Plugin API 13 lets a reverse proxy and a mesh VPN feed Core's Network
// Paths without Core knowing either product:
//
//   - contributes.publish: Core's Expose step (on a Proxmox guest and in
//     its create wizard) publishes an app through the plugin. Options
//     (read) lists the auth providers, groups and target modes the proxy
//     offers; Apply (write) creates the resource and its target and
//     returns what it made; Status (read, optional) says whether the
//     tunnel agent picked the change up. Right is the plugin right the
//     person needs: Core checks it, with its own rights, before it runs
//     Apply, and Core alone runs the three handlers.
//   - contributes.mesh: Source (read) returns the mesh's peers, routes and
//     groups, with how many access rules each has and when a route was
//     last used, for Network Paths' mesh findings and mesh links.
//
// Both run for Core only, so none of their handlers may need a person.

// Publish is a reverse proxy Core's Expose step publishes through.
type Publish struct {
	Label   string `json:"label"`
	Right   string `json:"right"`
	Options string `json:"options"`
	Apply   string `json:"apply"`
	Status  string `json:"status,omitempty"`
}

// Mesh is a mesh VPN's peers, routes and groups for Network Paths.
type Mesh struct {
	Source string `json:"source"`
}

// api13Problems checks what API 13 adds.
func (m *Manifest) api13Problems(handler func(where, name, mode string), bad func(string, ...any)) {
	c := m.Contributes
	if c == nil || c.Publish == nil && c.Mesh == nil {
		return
	}
	if m.API < 13 {
		bad("contributes.publish and contributes.mesh need api 13")
	}
	if p := c.Publish; p != nil {
		if l := strings.TrimSpace(p.Label); l == "" || len(l) > 40 {
			bad("contributes.publish: label is required, up to 40 characters")
		}
		if _, ok := m.RightOf(p.Right); !ok {
			bad("contributes.publish: right names one of the plugin's rights, which a person needs to publish")
		}
		handler("contributes.publish options", p.Options, "read")
		handler("contributes.publish apply", p.Apply, "write")
		if p.Status != "" {
			handler("contributes.publish status", p.Status, "read")
		}
	}
	if c.Mesh != nil {
		handler("contributes.mesh", c.Mesh.Source, "read")
	}
}
