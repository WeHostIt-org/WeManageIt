package connresources

import (
	"fmt"
	"net/http"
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
	// Auth is the credential's bearer, header, basic or query entry, its
	// values templates over the credential's fields; nil for OAuth2.
	Auth *pluginkit.Auth
	// OAuth2 are the provider settings the plugin fixes (grant, authUrl,
	// tokenUrl, scopes, authParams, clientAuth, pkce).
	OAuth2 map[string]any
}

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
	auth := &PluginAuth{Hosts: c.Hosts}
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
			"authParams": o.AuthParams, "clientAuth": clientAuth, "pkce": pkce}
		order = append(order, "clientId", "clientSecret")
		props["clientId"] = str("Client ID", "")
		props["clientSecret"] = secret("Client secret", "Leave empty for public clients that use PKCE.")
		required = append(required, "clientId")
	} else if len(c.Auth) > 0 {
		a := c.Auth[0]
		auth.Auth = &a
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
	hosts := []string{}
	for _, h := range t.Auth.Hosts {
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

// applyPlugin adds a plugin credential's bearer, header, basic or query
// value to a request.
func applyPlugin(t Type, req *http.Request, v map[string]any) error {
	if t.Auth == nil || t.Auth.Auth == nil {
		return fmt.Errorf("%s has no way to be sent", t.Title)
	}
	values := map[string]string{}
	for k, x := range v {
		if x != nil {
			values[k] = fmt.Sprint(x)
		}
	}
	a := t.Auth.Auth
	x := func(s string) string { return pluginkit.Expand(s, values) }
	switch a.Type {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+x(a.Token))
	case "header":
		if slices.Contains(reservedHeaders, http.CanonicalHeaderKey(a.Name)) {
			return fmt.Errorf("a credential cannot set the %s header", a.Name)
		}
		req.Header.Set(a.Name, x(a.Value))
	case "basic":
		req.SetBasicAuth(x(a.Username), x(a.Password))
	case "query":
		q := req.URL.Query()
		q.Set(a.Name, x(a.Value))
		req.URL.RawQuery = q.Encode()
	default:
		return fmt.Errorf("%s: %s is not a way to send a credential", t.Title, a.Type)
	}
	return nil
}
