package pluginkit

import "strings"

// SiteRoute (plugin API 17) lets a reverse proxy or DNS host send a Docs
// public site's own host name to WeManageIt, so an administrator does not
// make that route by hand (docs/DOCS-WORKSPACE.md#public-sites). Core names no
// provider: any plugin that contributes siteRoute is offered under
// Route Through, once per configured instance connection.
//
//   - Apply, a write handler, gets {key, host, target}: host is a name the
//     site proved with its TXT record, target the http(s) address the
//     route sends readers to (an administrator chose it). It makes the
//     route or record for host, or updates the one it made before for the
//     same key, and answers {id, note}: id names what it made, for Remove.
//
//   - Remove, a write handler, gets {key, host, id} and takes away what
//     Apply made for that key, and nothing else.
//
//   - Purge (API 24, optional), a write handler, gets {key, host, id} and
//     clears everything the provider's shared cache holds for host. With
//     it, an administrator may have the site cached there: Apply then gets
//     cache: true, and makes the provider cache what the site marks with
//     CDN-Cache-Control for host, and nothing else.
//
//   - Protect (API 24, optional) says Apply understands protect: true: it
//     puts the provider's bot check and rate limit in front of host. Both
//     go when Apply is run without them, and with Remove.
//
// Core alone runs them, only for a verified host name of an online site
// of a Public space, after an administrator chose the connection: no call
// route, Flow, schedule or page reaches them (ContributionHandlers).
type SiteRoute struct {
	Label  string `json:"label"`
	Apply  string `json:"apply"`
	Remove string `json:"remove"`
	// Purge and Protect need API 24.
	Purge   string `json:"purge,omitempty"`
	Protect bool   `json:"protect,omitempty"`
}

// siteRouteProblems checks contributes.siteRoute.
func (m *Manifest) siteRouteProblems(handler func(where, name, mode string), bad func(string, ...any)) {
	if m.Contributes == nil || m.Contributes.SiteRoute == nil {
		return
	}
	x := m.Contributes.SiteRoute
	if m.API < 17 {
		bad("contributes.siteRoute needs api 17")
	}
	if l := strings.TrimSpace(x.Label); l == "" || len(l) > 40 {
		bad("contributes.siteRoute: label is required, up to 40 characters")
	}
	handler("contributes.siteRoute apply", x.Apply, "write")
	handler("contributes.siteRoute remove", x.Remove, "write")
	if x.Apply != "" && x.Apply == x.Remove {
		bad("contributes.siteRoute: apply and remove are different handlers")
	}
	if (x.Purge != "" || x.Protect) && m.API < 24 {
		bad("contributes.siteRoute: purge and protect need api 24")
	}
	if x.Purge != "" {
		handler("contributes.siteRoute purge", x.Purge, "write")
		if x.Purge == x.Apply || x.Purge == x.Remove {
			bad("contributes.siteRoute: purge is a handler of its own")
		}
	}
}

// siteRouteHandler says h is one of contributes.siteRoute's handlers.
func (m *Manifest) siteRouteHandler(h string) bool {
	if m.API < 17 || m.Contributes == nil || m.Contributes.SiteRoute == nil || h == "" {
		return false
	}
	x := m.Contributes.SiteRoute
	return h == x.Apply || h == x.Remove || h == x.Purge
}
