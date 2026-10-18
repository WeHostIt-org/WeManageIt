package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/pluginkit"
)

// pluginContainment lets vulnerability mitigations restrict access through
// a plugin that contributes containment, such as Pangolin, while they last.
type pluginContainment struct{ m *plugins.Module }

func (p pluginContainment) Validate(ctx context.Context, spec json.RawMessage) error {
	return p.m.ValidateContainment(ctx, spec)
}

func (p pluginContainment) Apply(ctx context.Context, exceptionID string, spec json.RawMessage, until time.Time) error {
	return p.m.ApplyContainment(ctx, exceptionID, spec, until)
}

func (p pluginContainment) Release(ctx context.Context, exceptionID, reason string) error {
	return p.m.ReleaseContainment(ctx, exceptionID, reason)
}

// pluginApps tells vulnerability fixes about the apps plugins manage (such
// as Mailcow) and the images plugins run, and applies their releases and
// versions.
type pluginApps struct{ m *plugins.Module }

func (p pluginApps) Apps(ctx context.Context) ([]vulnerabilities.AppSpec, error) {
	list, err := p.m.Apps(ctx)
	out := []vulnerabilities.AppSpec{}
	for _, a := range list {
		out = append(out, vulnerabilities.AppSpec{Plugin: a.Plugin, PluginName: a.PluginName, Connection: a.Connection, ID: a.Spec.ID, Label: a.Spec.Label,
			Project: a.Spec.Project, Images: a.Spec.Images, Update: a.Spec.Update != ""})
	}
	return out, err
}

func (p pluginApps) contribution(ctx context.Context, a vulnerabilities.AppSpec) (plugins.AppContribution, error) {
	list, err := p.m.Apps(ctx)
	if err != nil {
		return plugins.AppContribution{}, err
	}
	for _, c := range list {
		if c.Plugin == a.Plugin && c.Connection == a.Connection && c.Spec.ID == a.ID {
			return c, nil
		}
	}
	return plugins.AppContribution{}, errors.New(a.Label + " is no longer managed by an installed plugin")
}

func (p pluginApps) Releases(ctx context.Context, a vulnerabilities.AppSpec, environmentID, project string, services map[string]string) (string, []vulnerabilities.AppRelease, error) {
	c, err := p.contribution(ctx, a)
	if err != nil {
		return "", nil, err
	}
	r, err := p.m.Releases(ctx, c, environmentID, project, services)
	out := []vulnerabilities.AppRelease{}
	for _, x := range r.Releases {
		out = append(out, vulnerabilities.AppRelease{Version: x.Version, Date: x.Date, Security: x.Security, URL: x.URL, Notes: x.Notes, Images: x.Images})
	}
	return r.Version, out, err
}

func (p pluginApps) PrepareAppUpdate(ctx context.Context, a vulnerabilities.AppSpec, environmentID, project, version string) (jobs.Prepared, error) {
	c, err := p.contribution(ctx, a)
	if err != nil {
		return jobs.Prepared{}, err
	}
	return p.m.PrepareAppUpdate(ctx, c, environmentID, project, version)
}

func (p pluginApps) Images(ctx context.Context) ([]vulnerabilities.PluginImages, error) {
	list, err := p.m.Images(ctx)
	out := []vulnerabilities.PluginImages{}
	byService := func(images []pluginkit.PluginImage) map[string]string {
		m := map[string]string{}
		for _, i := range images {
			m[i.Service] = i.Reference
		}
		return m
	}
	for _, x := range list {
		item := vulnerabilities.PluginImages{Plugin: x.Plugin, Name: x.Name, Version: x.Version, Images: byService(x.Images)}
		if x.Offer != nil {
			item.Offer = &vulnerabilities.PluginOffer{Version: x.Offer.Version, Digest: x.Offer.Digest, Source: x.Offer.Source, Images: byService(x.Offer.Images)}
		}
		out = append(out, item)
	}
	return out, err
}

func (p pluginApps) PrepareCatalogUpdate(ctx context.Context, plugin, source, version, digest, actor string) (jobs.Prepared, error) {
	return p.m.PrepareCatalogUpdate(ctx, plugins.InstallInput{Source: source, ID: plugin, Version: version, Digest: digest}, actor)
}
