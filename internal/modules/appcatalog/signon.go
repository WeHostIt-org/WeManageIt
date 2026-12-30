package appcatalog

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// SignOnOption registers the app with an identity provider.
type SignOnOption struct {
	// Provider is one of the wiring's providers; "" leaves the registering
	// to the administrator.
	Provider string `json:"provider"`
}

// SignOnRequest is the application an identity provider is to register.
// Key stays the same for an installation.
type SignOnRequest struct {
	Key, Name, Slug, URL string
	RedirectURIs         []string
}

// Client is the OpenID Connect client an identity provider made. It is
// kept sealed with the app's other secrets.
type Client struct {
	Provider     string `json:"provider"`
	ID           string `json:"id"`
	Issuer       string `json:"issuer"`
	Discovery    string `json:"discovery"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	Note         string `json:"note"`
}

// SignOnView is what an installed app's page shows of its client.
type SignOnView struct {
	Provider  string `json:"provider"`
	Issuer    string `json:"issuer"`
	Discovery string `json:"discovery"`
	ClientID  string `json:"clientId"`
}

// unregistered stands in for the client while an install is reviewed.
var unregistered = Client{Issuer: "https://sign-on.invalid/", Discovery: "https://sign-on.invalid/.well-known/openid-configuration", ClientID: "registered-at-install", ClientSecret: "registered-at-install"}

// registrable says an identity provider can register the app.
func registrable(a *appmanifest.Manifest) bool {
	return a.SSO != nil && a.SSO.Protocol == "oidc" && len(a.SSO.RedirectURIs) > 0
}

// filled puts a client into the variables the manifest names for it.
func filled(a *appmanifest.Manifest, values map[string]string, c Client) map[string]string {
	out := maps.Clone(values)
	if out == nil {
		out = map[string]string{}
	}
	if a.SSO == nil || a.SSO.Fills == nil {
		return out
	}
	f := a.SSO.Fills
	for name, v := range map[string]string{f.Enabled: "true", f.Issuer: c.Issuer, f.Discovery: c.Discovery, f.ClientID: c.ClientID, f.ClientSecret: c.ClientSecret} {
		if name != "" {
			out[name] = v
		}
	}
	return out
}

// redirects are the addresses the identity provider may send people back to.
func redirects(a *appmanifest.Manifest, address string) []string {
	out := []string{}
	for _, x := range a.SSO.RedirectURIs {
		out = append(out, strings.ReplaceAll(x, "${APP_URL}", address))
	}
	return out
}

func (m *Module) provider(ctx context.Context, id string) (Provider, bool, error) {
	if m.Providers == nil {
		return Provider{}, false, nil
	}
	l, err := m.Providers(ctx)
	if err != nil {
		return Provider{}, false, err
	}
	n := slices.IndexFunc(l, func(p Provider) bool { return p.ID == id })
	if n < 0 {
		return Provider{}, false, nil
	}
	return l[n], true, nil
}

// planSignOn checks and describes registering the app.
func (m *Module) planSignOn(ctx context.Context, v *platform.Review, b built, in *InstallInput) {
	id := in.Options.SSO.Provider
	if id == "" {
		return
	}
	refuse := func(why string) { v.Check("Single Sign-On", platform.CheckUnmet, why) }
	if !registrable(b.manifest) {
		refuse(b.manifest.Name + " cannot be registered with an identity provider from here")
		return
	}
	if in.Options.Domain.Mode == "none" && in.Options.Address == "" {
		refuse("Enter the server's address or a domain: the identity provider sends people back to it")
		return
	}
	p, there, err := m.provider(ctx, id)
	if err != nil || !there {
		refuse("That identity provider connection is no longer there")
		return
	}
	v.Change(platform.ReviewChange{Name: monitorName(b.manifest, in.Name), Kind: "Sign-On Application", Effect: "create", Detail: "With the redirect address " + strings.Join(redirects(b.manifest, b.url), " and "), Where: p.Name})
	if b.manifest.SSO.Fills == nil {
		v.Effect("You enter the client in the app yourself afterwards. " + b.manifest.SSO.Note)
	}
}

// signOn registers the app with its identity provider, or updates what was
// registered, and puts the client into the app's settings. The provider
// gives the same client for the same installation, so this can run again.
func (m *Module) signOn(ctx context.Context, x *run) error {
	i := x.i
	if i.options.SSO.Provider == "" {
		return nil
	}
	ref := i.step("sso").Ref
	fail := func(err error) error {
		fmt.Fprintf(x.out, "%s: %s\n", stepLabels["sso"], err)
		i.mark("sso", "failed", err.Error(), ref)
		return errors.Join(err, m.save(ctx, i))
	}
	if !registrable(i.manifest) {
		return fail(errors.New(i.manifest.Name + " " + i.manifest.Version + " no longer says how it is registered"))
	}
	p, there, err := m.provider(ctx, i.options.SSO.Provider)
	if err != nil {
		return fail(err)
	}
	if !there || m.SignOn == nil {
		return fail(errors.New("The identity provider connection is gone"))
	}
	c, err := m.SignOn(ctx, p.ID, SignOnRequest{Key: "app:" + i.id, Name: monitorName(i.manifest, i.name), Slug: i.name, URL: i.url, RedirectURIs: redirects(i.manifest, i.url)})
	if err != nil {
		return fail(err)
	}
	c.Provider, ref = p.Name, c.ID
	b, err := build(i.id, i.name, i.manifest, filled(i.manifest, i.sealed.Values, c), i.options)
	if err != nil {
		return fail(err)
	}
	// The provider's answer is not something anyone reviewed: it may fill in
	// settings, never add to what the app asks for.
	if len(b.inspection.Unaccepted(ids(i.dangers()))) > 0 {
		return fail(errors.New("The identity provider's answer would give the app rights nobody accepted"))
	}
	i.sealed.Values, i.sealed.Rendered, i.sealed.SSO = b.values, b.rendered, &c
	if m.Jobs != nil {
		m.Jobs.Mask(ctx, jobs.ExecutionID(ctx), i.secrets()...)
	}
	detail := "Registered with " + p.Name + ". " + c.Note
	if i.manifest.SSO.Fills == nil {
		detail = "Registered with " + p.Name + ". Enter the client in the app: its ID and issuer are under Settings, and Show Secrets shows its secret. " + i.manifest.SSO.Note + " " + c.Note
	}
	fmt.Fprintf(x.out, "%s: registered with %s\n", stepLabels["sso"], p.Name)
	i.mark("sso", "done", strings.TrimSpace(detail), ref)
	return m.save(ctx, i)
}

// signOff takes away the application signOn registered. A provider that is
// no longer connected cannot hold up an uninstall.
func (m *Module) signOff(ctx context.Context, x *run) error {
	i := x.i
	n := slices.IndexFunc(i.steps, func(s Step) bool { return s.Key == "sso" })
	if i.options.SSO.Provider == "" || n < 0 || (i.steps[n].State != "done" && i.steps[n].State != "failed") {
		return nil
	}
	ref := i.steps[n].Ref
	p, there, err := m.provider(ctx, i.options.SSO.Provider)
	if err != nil {
		return fmt.Errorf("%s: %w", stepLabels["sso"], err)
	}
	if !there || m.SignOff == nil {
		i.mark("sso", "skipped", "The identity provider connection is gone, so an application registered there stays", "")
		return nil
	}
	if err := m.SignOff(ctx, p.ID, "app:"+i.id, ref); err != nil && ref != "" {
		return fmt.Errorf("%s: %w", stepLabels["sso"], err)
	} else if err != nil {
		// Nothing is known to have been made.
		fmt.Fprintf(x.out, "%s: %s\n", stepLabels["sso"], err)
	}
	i.sealed.SSO = nil
	i.mark("sso", "skipped", "Removed", "")
	return nil
}
