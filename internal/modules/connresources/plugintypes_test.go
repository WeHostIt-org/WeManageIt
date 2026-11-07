package connresources

import (
	"net/http"
	"testing"

	"wemanageit/internal/pluginkit"
)

func TestPluginCredentialTypes(t *testing.T) {
	defer SetPluginTypes(nil)
	key := PluginCredentialType("dev.example.tickets", pluginkit.CredentialType{ID: "apiKey", Title: "Example API Key",
		Fields: []pluginkit.Field{{ID: "url", Label: "Address", Type: "url"}, {ID: "key", Label: "Key", Type: "secret", Required: true}},
		Hosts:  []string{"{url}", "api.example.com"}, Auth: []pluginkit.Auth{{Type: "header", Name: "X-API-Key", Value: "Token {key}"}}})
	app := PluginCredentialType("dev.example.tickets", pluginkit.CredentialType{ID: "app", Title: "Example App",
		Hosts: []string{"api.example.com"}, OAuth2: &pluginkit.OAuth2{Grant: "client_credentials", TokenURL: "https://auth.example.com/token", Scopes: []string{"a", "b"}}})
	SetPluginTypes([]Type{key, app})
	if !IsCredentialType("plugin:dev.example.tickets:apiKey") || IsCredentialType("plugin:dev.example.tickets:nope") {
		t.Fatal("plugin types are credential types")
	}
	if credentialKind(key.Name) != "plugin" || credentialKind(app.Name) != "oauth2" || credentialKind("api_key") != "api_key" {
		t.Fatal("kinds")
	}
	if _, ok := builtin(app.Name); !ok {
		t.Fatal("typeOf finds plugin types")
	}
	if got := SecretFields(key.Schema); len(got) != 1 || got[0] != "key" {
		t.Fatalf("secret fields: %v", got)
	}
	v := pluginValues(key.Name, map[string]any{"url": "https://tickets.example.org:8443/x", "key": "s3cret"})
	if v["allowedHosts"] != "tickets.example.org:8443,api.example.com" {
		t.Fatalf("hosts: %v", v["allowedHosts"])
	}
	if hosts, err := ParseHosts(v["allowedHosts"].(string)); err != nil || len(hosts) != 2 {
		t.Fatalf("parse hosts: %v %v", hosts, err)
	}
	req, _ := http.NewRequest("GET", "https://api.example.com/v1", nil)
	if err := applyPlugin(key, req, v, pluginkit.Held{}); err != nil || req.Header.Get("X-API-Key") != "Token s3cret" {
		t.Fatalf("header: %v %q", err, req.Header.Get("X-API-Key"))
	}
	o := pluginValues(app.Name, map[string]any{"clientId": "id"})
	if o["grant"] != "client_credentials" || o["tokenUrl"] != "https://auth.example.com/token" || o["scopes"] != "a b" || o["clientId"] != "id" {
		t.Fatalf("oauth2 values: %v", o)
	}
	if status(credentialKind(app.Name), o, state{}) != "ready" {
		t.Fatal("client credentials are ready")
	}
	if pluginValues("api_key", map[string]any{"x": 1})["allowedHosts"] != nil {
		t.Fatal("built-in values are unchanged")
	}
}
