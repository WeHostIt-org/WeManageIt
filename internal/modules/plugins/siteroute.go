package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// Routes for Docs public sites (plugin API 17, pluginkit/siteroute.go):
// Docs reaches the plugins through these adapters, so it knows no proxy or
// DNS product. Core runs both handlers itself (runContribution), only for
// a name a site proved, and only on an instance connection.

// SiteRouter is one plugin connection that can route a site's host name.
// ID is "<plugin>|<connection>", what Docs stores.
type SiteRouter struct {
	ID         string `json:"id"`
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Name       string `json:"name"`
	Label      string `json:"label"`
	// Caches and Protects say what the plugin can do in front of the site
	// (API 24).
	Caches   bool `json:"caches"`
	Protects bool `json:"protects"`
}

// SiteRouteOptions are what the provider does in front of a site.
type SiteRouteOptions struct{ Cache, Protect bool }

// SiteRouteMade is what a plugin's apply handler answers: what it made,
// for remove, and a short note for the page.
type SiteRouteMade struct {
	ID   string `json:"id"`
	Note string `json:"note"`
}

var errNoSiteRouter = errors.New("That plugin connection can no longer route a site's host name")

// siteRouters lists every configured instance connection (never a
// workspace's own) of a plugin that contributes siteRoute, with its
// plugin.
func (m *Module) siteRouters(ctx context.Context) ([]SiteRouter, map[string]*Installed, error) {
	list, err := m.Plugins(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := []SiteRouter{}
	of := map[string]*Installed{}
	for i := range list {
		p := &list[i]
		c := p.Manifest.Contributes
		if p.Manifest.API < 17 || c == nil || c.SiteRoute == nil {
			continue
		}
		add := func(conn, name string) {
			id := p.ID + "|" + conn
			label := p.Manifest.Name
			if name != "" && name != p.Manifest.Name {
				label += " (" + name + ")"
			}
			out = append(out, SiteRouter{ID: id, Plugin: p.ID, Connection: conn, Name: label, Label: c.SiteRoute.Label,
				Caches: c.SiteRoute.Purge != "", Protects: c.SiteRoute.Protect})
			of[id] = p
		}
		if p.Manifest.Connection.Multiple {
			named, _, err := m.Connections(ctx, p)
			if err != nil {
				return nil, nil, err
			}
			for _, x := range named {
				if x.Configured && x.Workspace == "" {
					add(x.ID, x.Name)
				}
			}
		} else if p.Configured {
			add("", "")
		}
	}
	return out, of, nil
}

// SiteRouters lists the connections Docs may route sites through.
func (m *Module) SiteRouters(ctx context.Context) ([]SiteRouter, error) {
	out, _, err := m.siteRouters(ctx)
	return out, err
}

// siteRouterOf finds a router's plugin and connection.
func (m *Module) siteRouterOf(ctx context.Context, id string) (*Installed, string, error) {
	list, of, err := m.siteRouters(ctx)
	if err != nil {
		return nil, "", err
	}
	i := slices.IndexFunc(list, func(r SiteRouter) bool { return r.ID == id })
	if i < 0 {
		return nil, "", errNoSiteRouter
	}
	return of[id], list[i].Connection, nil
}

// SiteRouteApply asks a router to send host to target. key is the same
// for the same site and host, so the plugin can update what it made.
func (m *Module) SiteRouteApply(ctx context.Context, router, key, host, target string, opts SiteRouteOptions) (SiteRouteMade, error) {
	p, conn, err := m.siteRouterOf(ctx, router)
	if err != nil {
		return SiteRouteMade{}, err
	}
	args := map[string]any{"key": key, "host": host, "target": target}
	if p.Manifest.Contributes.SiteRoute.Purge != "" {
		args["cache"] = opts.Cache
	}
	if p.Manifest.Contributes.SiteRoute.Protect {
		args["protect"] = opts.Protect
	}
	raw, err := m.runContribution(ctx, p, conn, p.Manifest.Contributes.SiteRoute.Apply, "siteRoute", args)
	if err != nil {
		return SiteRouteMade{}, err
	}
	var out SiteRouteMade
	if err := json.Unmarshal(raw, &out); err != nil || out.ID == "" || len(out.ID) > 200 || !utf8.ValidString(out.ID) {
		return SiteRouteMade{}, errors.New(p.Manifest.Name + " did not say what it made")
	}
	out.Note = clipNote(out.Note)
	return out, nil
}

// SiteRouteRemove asks a router to take away what it made for key.
func (m *Module) SiteRouteRemove(ctx context.Context, router, key, host, id string) error {
	p, conn, err := m.siteRouterOf(ctx, router)
	if err != nil {
		return err
	}
	_, err = m.runContribution(ctx, p, conn, p.Manifest.Contributes.SiteRoute.Remove, "siteRoute", map[string]any{"key": key, "host": host, "id": id})
	return err
}

// SiteRoutePurge asks a router to clear what its cache holds for host.
func (m *Module) SiteRoutePurge(ctx context.Context, router, key, host, id string) error {
	p, conn, err := m.siteRouterOf(ctx, router)
	if err != nil {
		return err
	}
	purge := p.Manifest.Contributes.SiteRoute.Purge
	if purge == "" {
		return errors.New(p.Manifest.Name + " cannot clear a cache")
	}
	_, err = m.runContribution(ctx, p, conn, purge, "siteRoute", map[string]any{"key": key, "host": host, "id": id})
	return err
}

func clipNote(s string) string {
	s = strings.TrimSpace(s)
	for len(s) > 300 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}
