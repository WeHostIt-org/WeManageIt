package connresources

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/pluginkit"
)

// Plugin credential types (plugin API 7, docs/design/plugin-api-7.md):
// installed plugins add credential types, named plugin:<plugin>:<id>, that
// are listed and used like the built-in ones. The plugin fixes the hosts
// each is sent to and how; people fill in only the fields it asks for.
// The plugins module keeps the list current with SetPluginTypes.

// PluginAuth is how Core adds a plugin credential type to requests.
type PluginAuth struct {
	// Hosts are the allowed hosts: a host, *.domain, or {field} for the
	// host of one of the credential's url fields.
	Hosts []string
	// Auth are the credential's auth entries, applied in order, their
	// values templates over the credential's fields; none for OAuth2.
	Auth []pluginkit.Auth
	// OAuth2 are the provider settings the plugin fixes (grant, authUrl,
	// tokenUrl, scopes, authParams, clientAuth, pkce); authUrl and
	// tokenUrl may be templates over the credential's fields.
	OAuth2 map[string]any
	// URLFields are the credential's url fields, which may start a
	// template.
	URLFields []string
	// HostChoices are, for a host built from select fields (Zoho's
	// www.zohoapis.{dc}), the hosts it may be.
	HostChoices map[string][]string
}

// templated are the OAuth2 settings filled in from a credential's fields.
var templated = []string{"authUrl", "tokenUrl"}

var pluginTypes atomic.Pointer[[]Type]

// SetPluginTypes replaces the credential types plugins add.
func SetPluginTypes(ts []Type) {
	for i := range ts {
		ts[i].Credential = true
	}
	pluginTypes.Store(&ts)
}

// PluginTypes are the credential types plugins add.
func PluginTypes() []Type {
	if p := pluginTypes.Load(); p != nil {
		return *p
	}
	return nil
}

func pluginType(name string) (Type, bool) {
	if !strings.HasPrefix(name, "plugin:") {
		return Type{}, false
	}
	for _, t := range PluginTypes() {
		if t.Name == name {
			return t, true
		}
	}
	return Type{}, false
}

// credentialKind is the built-in kind a credential type behaves as:
// oauth2 for a plugin's OAuth2 client, plugin for its other types.
func credentialKind(name string) string {
	t, ok := pluginType(name)
	switch {
	case !ok:
		return name
	case t.Auth != nil && t.Auth.OAuth2 != nil:
		return "oauth2"
	}
	return "plugin"
}

// PluginCredentialType turns a plugin's credential type into Core's.
func PluginCredentialType(plugin string, c pluginkit.CredentialType) Type {
	order, required := []string{}, []string{}
	props := map[string]*actions.Schema{}
	for _, f := range c.Fields {
		s := &actions.Schema{Type: "string", Title: f.Label, Description: f.Hint, Default: f.Default}
		switch f.Type {
		case "secret":
			s = secret(f.Label, f.Hint)
		case "number":
			s.Type = "number"
		case "boolean":
			s.Type = "boolean"
		case "select":
			for _, o := range f.Options {
				s.Enum = append(s.Enum, o.Value)
			}
		}
		order = append(order, f.ID)
		props[f.ID] = s
		if f.Required {
			required = append(required, f.ID)
		}
	}
	auth := &PluginAuth{Hosts: c.Hosts, HostChoices: map[string][]string{}}
	fields := map[string]pluginkit.Field{}
	for _, f := range c.Fields {
		fields[f.ID] = f
		if f.Type == "url" {
			auth.URLFields = append(auth.URLFields, f.ID)
		}
	}
	for _, h := range c.Hosts {
		if choices := pluginkit.HostChoices(h, fields); strings.Contains(h, "{") && choices != nil {
			auth.HostChoices[h] = choices
		}
	}
	if o := c.OAuth2; o != nil {
		grant := o.Grant
		if grant == "" {
			grant = "authorization_code"
		}
		pkce := o.PKCE == nil || *o.PKCE
		clientAuth := o.ClientAuth
		if clientAuth == "" {
			clientAuth = "header"
		}
		auth.OAuth2 = map[string]any{"grant": grant, "authUrl": o.AuthURL, "tokenUrl": o.TokenURL, "scopes": strings.Join(o.Scopes, " "),
			"authParams": o.AuthParams, "clientAuth": clientAuth, "pkce": pkce, "tokenPrefix": o.TokenPrefix,
			"tokenHeader": o.TokenHeader, "tokenParams": tokenParams(o.TokenParams)}
		order = append(order, "clientId", "clientSecret")
		props["clientId"] = str("Client ID", "")
		props["clientSecret"] = secret("Client secret", "Leave empty for public clients that use PKCE.")
		required = append(required, "clientId")
	} else {
		auth.Auth = c.Auth
	}
	return Type{Name: pluginkit.CredentialTypeName(plugin, c.ID), Title: c.Title, Description: c.Description, Plugin: plugin, Kind: map[bool]string{true: "oauth2", false: "plugin"}[c.OAuth2 != nil],
		Schema: object(order, required, props), Builtin: true, Credential: true, Version: 1, Auth: auth}
}

// pluginValues adds what a plugin type fixes to a credential's values: its
// allowed hosts, and its OAuth2 provider's settings.
func pluginValues(kind string, v map[string]any) map[string]any {
	t, ok := pluginType(kind)
	if !ok || t.Auth == nil {
		return v
	}
	out := make(map[string]any, len(v)+8)
	for k, x := range v {
		out[k] = x
	}
	for k, x := range t.Auth.OAuth2 {
		out[k] = x
	}
	if t.Auth.OAuth2 != nil {
		values := map[string]string{}
		for k, x := range v {
			if s, ok := x.(string); ok {
				values[k] = s
			}
		}
		// A tenant's or data centre's addresses, from the credential's
		// fields; a value that is not a host leaves the address empty,
		// and templateError says why.
		if s, _ := out["scopes"].(string); strings.Contains(s, "{") {
			// Each scope on its own, so a url field may start one
			// (Dataverse's {url}/user_impersonation).
			scopes := strings.Fields(s)
			for i, sc := range scopes {
				filled, err := pluginkit.ExpandField(sc, values, t.Auth.URLFields)
				if err != nil {
					out["templateError"] = "Scopes: " + err.Error()
					filled = ""
				}
				scopes[i] = filled
			}
			out["scopes"] = strings.Join(scopes, " ")
		}
		for _, k := range templated {
			s, _ := out[k].(string)
			if !strings.Contains(s, "{") {
				continue
			}
			filled, err := pluginkit.ExpandField(s, values, t.Auth.URLFields)
			if err != nil {
				out[k] = ""
				out["templateError"] = map[string]string{"authUrl": "Authorization URL", "tokenUrl": "Token URL"}[k] + ": " + err.Error()
				continue
			}
			out[k] = filled
		}
	}
	hosts := []string{}
	for _, h := range t.Auth.Hosts {
		if choices, ok := t.Auth.HostChoices[h]; ok {
			// A data centre's host: only one of the choices the plugin
			// declared.
			values := map[string]string{}
			for k, x := range v {
				values[k] = fmt.Sprint(x)
			}
			if host := strings.ToLower(pluginkit.Expand(h, values)); slices.Contains(choices, host) {
				hosts = append(hosts, host)
			}
			continue
		}
		if field, ok := strings.CutPrefix(h, "{"); ok {
			if host := pluginkit.URLHost(fmt.Sprint(v[strings.TrimSuffix(field, "}")])); host != "" {
				hosts = append(hosts, strings.ToLower(host))
			}
			continue
		}
		hosts = append(hosts, strings.ToLower(h))
	}
	out["allowedHosts"] = strings.Join(hosts, ",")
	return out
}

// checkPluginValues checks, when a plugin credential is saved, that its
// fields fill in the plugin's addresses; values that are references are
// checked when used.
func checkPluginValues(kind string, v map[string]any) error {
	for _, x := range v {
		if s, ok := x.(string); ok && isReference(s) {
			return nil
		}
	}
	if e := text(pluginValues(kind, v), "templateError"); e != "" {
		return errors.New(e)
	}
	return nil
}

// applyPlugin adds a plugin credential's auth entries to a request.
func applyPlugin(t Type, req *http.Request, v map[string]any, held pluginkit.Held) error {
	if t.Auth == nil || len(t.Auth.Auth) == 0 {
		return fmt.Errorf("%s has no way to be sent", t.Title)
	}
	values := map[string]string{}
	for k, x := range v {
		if x != nil {
			values[k] = fmt.Sprint(x)
		}
	}
	for _, a := range t.Auth.Auth {
		if a.Type == "header" && slices.Contains(reservedHeaders, http.CanonicalHeaderKey(a.Name)) {
			return fmt.Errorf("a credential cannot set the %s header", a.Name)
		}
	}
	if err := pluginkit.ApplyCredential(req, t.Auth.Auth, values, held); err != nil {
		return fmt.Errorf("%s: %w", t.Title, err)
	}
	return nil
}

// tokenParams writes a plugin type's fixed token request fields as a
// query string, read back by exchange.
func tokenParams(p map[string]string) string {
	q := url.Values{}
	for k, v := range p {
		q.Set(k, v)
	}
	return q.Encode()
}
