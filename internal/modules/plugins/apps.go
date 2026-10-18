package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/pluginkit"
)

// AppContribution is an app a plugin manages (API 5), on one of its
// connections.
type AppContribution struct {
	Plugin         string
	PluginName     string
	Connection     string
	ConnectionName string
	Spec           pluginkit.App
}

// Apps lists the apps installed plugins manage, per connection.
func (m *Module) Apps(ctx context.Context) ([]AppContribution, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, err
	}
	out := []AppContribution{}
	for i := range list {
		p := &list[i]
		if p.Manifest.API < 5 {
			continue
		}
		for _, a := range p.Manifest.Contributes.Apps {
			for _, c := range conns[p.ID] {
				out = append(out, AppContribution{p.ID, p.Manifest.Name, c.ID, c.Name, a})
			}
		}
	}
	return out, nil
}

// AppRelease is a release of an app, with the image each of its services
// runs.
type AppRelease struct {
	Version  string            `json:"version"`
	Date     string            `json:"date"`
	Security bool              `json:"security"`
	URL      string            `json:"url"`
	Notes    string            `json:"notes"`
	Images   map[string]string `json:"images"`
}

// AppReleases is what an app's plugin says: the version running and the
// releases it knows.
type AppReleases struct {
	Version  string       `json:"version"`
	Releases []AppRelease `json:"releases"`
}

// Releases asks an app's plugin which version runs in a Compose project
// and which releases exist.
func (m *Module) Releases(ctx context.Context, a AppContribution, environmentID, project string, services map[string]string) (AppReleases, error) {
	p, _, err := m.Plugin(ctx, a.Plugin)
	if err != nil {
		return AppReleases{}, errors.New("The plugin is no longer installed")
	}
	raw, err := m.runFor(ctx, &p, a.Connection, a.Spec.Releases, map[string]any{"environmentId": environmentID, "project": project, "services": services}, nil)
	if err != nil {
		return AppReleases{}, err
	}
	var out AppReleases
	if err = json.Unmarshal(raw, &out); err != nil {
		return AppReleases{}, errors.New(p.Manifest.Name + " did not say which releases exist")
	}
	if len(out.Releases) > 100 {
		out.Releases = out.Releases[:100]
	}
	return out, nil
}

// PrepareAppUpdate prepares an app's update step for a release, as a
// plugin.job Execution with {target, version, environmentId}.
func (m *Module) PrepareAppUpdate(ctx context.Context, a AppContribution, environmentID, project, version string) (jobs.Prepared, error) {
	p, _, err := m.Plugin(ctx, a.Plugin)
	if err != nil || p.Manifest.Contributes == nil {
		return jobs.Prepared{}, errors.New("The plugin is no longer installed")
	}
	for _, s := range p.Manifest.Contributes.ProcedureSteps {
		if s.ID == a.Spec.Update {
			return jobs.Prepare("plugin.job", "plugin:"+p.ID, p.Manifest.Name+": "+s.Label+" "+version,
				jobPayload{Plugin: p.ID, Handler: s.Run, Args: map[string]any{"target": project, "version": version, "environmentId": environmentID}, Connection: a.Connection})
		}
	}
	return jobs.Prepared{}, fmt.Errorf("%s has no update step %q", p.Manifest.Name, a.Spec.Update)
}

// PluginImages are the images an installed plugin's deployment runs, and
// those of the newest version its catalog offers.
type PluginImages struct {
	Plugin  string
	Name    string
	Version string
	Images  []pluginkit.PluginImage
	// Offer is the newest catalog version, when it is newer.
	Offer *OfferImages
}

// OfferImages is a catalog version of a plugin and the images it runs.
type OfferImages struct {
	Version string
	Digest  string
	Source  string
	Images  []pluginkit.PluginImage
}

// Images lists installed plugins that declare their images, with newer
// catalog versions.
func (m *Module) Images(ctx context.Context) ([]PluginImages, error) {
	installed, err := m.Plugins(ctx)
	if err != nil {
		return nil, err
	}
	offers, _, _, err := m.Offers(ctx)
	if err != nil {
		return nil, err
	}
	out := []PluginImages{}
	for _, p := range installed {
		if p.Manifest.API < 5 || p.Manifest.Contributes == nil || len(p.Manifest.Contributes.Images) == 0 {
			continue
		}
		item := PluginImages{Plugin: p.ID, Name: p.Manifest.Name, Version: p.Version, Images: p.Manifest.Contributes.Images}
		for _, o := range offers {
			if o.Manifest.ID != p.ID || pluginkit.CompareVersions(o.Manifest.Version, p.Version) <= 0 || o.Manifest.Contributes == nil {
				continue
			}
			if item.Offer == nil || pluginkit.CompareVersions(o.Manifest.Version, item.Offer.Version) > 0 {
				item.Offer = &OfferImages{o.Manifest.Version, o.Digest, o.Source, o.Manifest.Contributes.Images}
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// PrepareCatalogUpdate prepares the plugin.install Execution that updates
// a plugin to a catalog version, which must still be the one reviewed.
func (m *Module) PrepareCatalogUpdate(ctx context.Context, in InstallInput, actor string) (jobs.Prepared, error) {
	offers, _, _, err := m.Offers(ctx)
	if err != nil {
		return jobs.Prepared{}, err
	}
	for i := range offers {
		o := &offers[i]
		if o.Source != in.Source || o.Manifest.ID != in.ID {
			continue
		}
		if o.Manifest.Version != in.Version || o.Digest != in.Digest {
			return jobs.Prepared{}, errors.New("The catalog changed since the plan was made; make it again")
		}
		if _, err = m.operations(o.Manifest.Operations()); err != nil {
			return jobs.Prepared{}, err
		}
		p := installPayload{InstallInput: in, Actor: actor, Tier: o.Tier, SourceName: o.SourceName}
		if o.entry != nil {
			base, _ := url.Parse(o.catalogURL)
			ref, _ := url.Parse(o.entry.Bundle)
			p.Bundle, p.SHA256 = base.ResolveReference(ref).String(), o.entry.SHA256
		}
		return jobs.Prepare("plugin.install", "plugin:"+in.ID, "Install "+in.ID+" "+in.Version, p)
	}
	return jobs.Prepared{}, errors.New("This plugin version is no longer offered")
}
