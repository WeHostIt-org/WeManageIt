package pluginkit

import "strings"

// Plugin API 14 lets a reverse proxy and a mesh VPN feed Core's Network
// Paths without Core knowing either product:
//
//   - contributes.publish: Core's Expose step (on a Proxmox guest and in
//     its create wizard) publishes an app through the plugin. Options
//     (read) lists the auth providers, groups and target modes the proxy
//     offers; Apply (write) creates the resource and its target, or
//     updates the one named by resourceId, and returns what it made;
//     Remove (write) takes a resource away; Status (read, optional) says
//     whether the tunnel agent picked the change up, by resourceId or
//     hostname. Right is the plugin right the person needs: Core checks
//     it, with its own rights, before it runs Apply or Remove, and Core
//     alone runs the handlers: no call route, Flow or page reaches them.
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
	Remove  string `json:"remove"`
	Status  string `json:"status,omitempty"`
}

// Mesh is a mesh VPN's peers, routes and groups for Network Paths.
type Mesh struct {
	Source string `json:"source"`
}

// api14Problems checks what API 14 adds.
func (m *Manifest) api14Problems(handler func(where, name, mode string), bad func(string, ...any)) {
	c := m.Contributes
	if c == nil || c.Publish == nil && c.Mesh == nil {
		return
	}
	if m.API < 14 {
		bad("contributes.publish and contributes.mesh need api 14")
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
		handler("contributes.publish remove", p.Remove, "write")
		if p.Status != "" {
			handler("contributes.publish status", p.Status, "read")
		}
	}
	if c.Mesh != nil {
		handler("contributes.mesh", c.Mesh.Source, "read")
	}
}

// CoreContribution says which contribution a handler serves ("publish"
// or "mesh" of API 14, "siteRoute" of API 17, "network" of API 22, "secretRotator" of API 23, "signOn" of API 24, "cutover" of API 12), or "": such a handler runs only when Core itself
// runs it for that contribution.
func (m *Manifest) CoreContribution(handler string) string {
	if m.siteRouteHandler(handler) {
		return "siteRoute"
	}
	if m.networkHandler(handler) {
		return "network"
	}
	if m.secretRotatorHandler(handler) {
		return "secretRotator"
	}
	if m.signOnHandler(handler) {
		return "signOn"
	}
	c := m.Contributes
	if x := cutoverOf(m); x != nil && handler != "" && (handler == x.Records || handler == x.Apply || handler == x.Maintenance) {
		return "cutover"
	}
	if c == nil || handler == "" || m.API < 14 {
		return ""
	}
	if p := c.Publish; p != nil && (handler == p.Options || handler == p.Apply || handler == p.Remove || handler == p.Status) {
		return "publish"
	}
	if c.Mesh != nil && handler == c.Mesh.Source {
		return "mesh"
	}
	return ""
}

// grants14 lists what API 14 adds for consent: publishing through the
// plugin (publish) and reporting a mesh to Network Paths (mesh). The web's
// Marketplace lists the same (grants.ts, grants.parity.json).
func (m *Manifest) grants14() []string {
	out := []string{}
	c := m.Contributes
	if c == nil || m.API < 14 {
		return out
	}
	if c.Publish != nil {
		out = append(out, "publish")
	}
	if c.Mesh != nil {
		out = append(out, "mesh")
	}
	return out
}

// cutoverOf is the manifest's cutover contribution (API 12), or nil.
func cutoverOf(m *Manifest) *Cutover {
	if m.API < 12 || m.Contributes == nil {
		return nil
	}
	return m.Contributes.Cutover
}
