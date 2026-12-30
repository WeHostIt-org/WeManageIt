package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"wemanageit/internal/pluginkit"
)

// Single sign-on for apps (plugin API 24, pluginkit/signon.go): the App
// catalog reaches identity providers through these adapters, so it knows no
// product. Core runs both handlers itself (runContribution), only on an
// instance connection an administrator chose.

// SignOnProvider is one plugin connection that can register an application.
// ID is "<plugin>|<connection>", what the App catalog stores.
type SignOnProvider struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Label string `json:"label"`
}

// SignOnRequest is the application to register. Key is the same for the
// same app, so the plugin can update what it made.
type SignOnRequest struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Slug         string   `json:"slug"`
	URL          string   `json:"url"`
	RedirectURIs []string `json:"redirectUris"`
}

// SignOnMade is the OpenID Connect client a plugin's apply handler made.
type SignOnMade struct {
	ID           string `json:"id"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	Discovery    string `json:"discovery"`
	Note         string `json:"note"`
}

// ErrNoSignOn says the chosen connection cannot register applications now.
var ErrNoSignOn = errors.New("That identity provider connection can no longer register applications")

// signOnProviders lists every configured instance connection (never a
// workspace's own) of a plugin that contributes signOn, with its plugin.
func (m *Module) signOnProviders(ctx context.Context) ([]SignOnProvider, map[string]*Installed, error) {
	list, err := m.Plugins(ctx)
	if err != nil {
		return nil, nil, err
	}
	out, of := []SignOnProvider{}, map[string]*Installed{}
	for i := range list {
		p := &list[i]
		c := p.Manifest.SignOn()
		if c == nil {
			continue
		}
		add := func(conn, name string) {
			id, label := p.ID+"|"+conn, p.Manifest.Name
			if name != "" && name != p.Manifest.Name {
				label += " (" + name + ")"
			}
			out = append(out, SignOnProvider{ID: id, Name: label, Label: c.Label})
			of[id] = p
		}
		if !p.Manifest.Connection.Multiple {
			if p.Configured {
				add("", "")
			}
			continue
		}
		named, _, err := m.Connections(ctx, p)
		if err != nil {
			return nil, nil, err
		}
		for _, x := range named {
			if x.Configured && x.Workspace == "" {
				add(x.ID, x.Name)
			}
		}
	}
	return out, of, nil
}

// SignOnProviders lists the connections apps may be registered with.
func (m *Module) SignOnProviders(ctx context.Context) ([]SignOnProvider, error) {
	out, _, err := m.signOnProviders(ctx)
	return out, err
}

// signOnOf finds a provider's plugin, its handlers and its connection.
func (m *Module) signOnOf(ctx context.Context, id string) (*Installed, *pluginkit.SignOn, string, error) {
	_, of, err := m.signOnProviders(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	p := of[id]
	if p == nil {
		return nil, nil, "", ErrNoSignOn
	}
	return p, p.Manifest.SignOn(), strings.TrimPrefix(id, p.ID+"|"), nil
}

// SignOnApply asks a provider to register an application, or to update the
// one it made for the same key.
func (m *Module) SignOnApply(ctx context.Context, provider string, in SignOnRequest) (SignOnMade, error) {
	p, c, conn, err := m.signOnOf(ctx, provider)
	if err != nil {
		return SignOnMade{}, err
	}
	raw, err := m.runContribution(ctx, p, conn, c.Apply, "signOn", map[string]any{"key": in.Key, "name": in.Name, "slug": in.Slug, "url": in.URL, "redirectUris": in.RedirectURIs})
	if err != nil {
		return SignOnMade{}, err
	}
	var out SignOnMade
	if json.Unmarshal(raw, &out) != nil || !out.valid() {
		return SignOnMade{}, errors.New(p.Manifest.Name + " did not answer with a complete client")
	}
	if out.Discovery == "" {
		out.Discovery = strings.TrimSuffix(out.Issuer, "/") + "/.well-known/openid-configuration"
	}
	out.Note = clipNote(out.Note)
	return out, nil
}

// valid refuses an answer that is not a client: its values go into an app's
// settings.
func (s SignOnMade) valid() bool {
	plain := func(v string, limit int) bool {
		return v != "" && len(v) <= limit && utf8.ValidString(v) && !strings.ContainsFunc(v, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
	}
	web := func(v string) bool {
		u, err := url.Parse(v)
		return plain(v, 500) && err == nil && slices.Contains([]string{"https", "http"}, u.Scheme) && u.Host != "" && u.User == nil
	}
	return plain(s.ID, 200) && plain(s.ClientID, 300) && plain(s.ClientSecret, 1000) && web(s.Issuer) && (s.Discovery == "" || web(s.Discovery))
}

// SignOnRemove asks a provider to take away what it made for key.
func (m *Module) SignOnRemove(ctx context.Context, provider, key, id string) error {
	p, c, conn, err := m.signOnOf(ctx, provider)
	if err != nil {
		return err
	}
	_, err = m.runContribution(ctx, p, conn, c.Remove, "signOn", map[string]any{"key": key, "id": id})
	return err
}
