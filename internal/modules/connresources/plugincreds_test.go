package connresources

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/pluginkit"
)

// pluginTypeWith is a plugin credential type with a key field and auth.
func pluginTypeWith(fields []pluginkit.Field, auth ...pluginkit.Auth) Type {
	if fields == nil {
		fields = []pluginkit.Field{{ID: "key", Label: "Key", Type: "secret", Required: true}}
	}
	return PluginCredentialType("dev.example.tickets", pluginkit.CredentialType{ID: "key", Title: "Example Key",
		Fields: fields, Hosts: []string{"api.example.com"}, Auth: auth})
}

func TestPluginCredentialQueryAndBasic(t *testing.T) {
	q := pluginTypeWith(nil, pluginkit.Auth{Type: "query", Name: "auth_token", Value: "{key}"})
	req, _ := http.NewRequest("GET", "https://api.example.com/v1?x=1", nil)
	if err := applyPlugin(q, req, map[string]any{"key": "s3cret"}, pluginkit.Held{}); err != nil || req.URL.Query().Get("auth_token") != "s3cret" || req.URL.Query().Get("x") != "1" {
		t.Fatalf("query: %v %s", err, req.URL)
	}
	b := pluginTypeWith(nil, pluginkit.Auth{Type: "basic", Password: "{key}"})
	req, _ = http.NewRequest("GET", "https://api.example.com/v1", nil)
	if err := applyPlugin(b, req, map[string]any{"key": "s3cret"}, pluginkit.Held{}); err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("Authorization"); got != "Basic "+base64.StdEncoding.EncodeToString([]byte(":s3cret")) {
		t.Fatalf("basic with an empty username: %q", got)
	}
}

func TestPluginCredentialBodyField(t *testing.T) {
	b := pluginTypeWith(nil, pluginkit.Auth{Type: "body", Name: "api_key", Value: "{key}"})
	req, _ := http.NewRequest("POST", "https://api.example.com/subscribe", strings.NewReader("list=abc"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := applyPlugin(b, req, map[string]any{"key": "s3cret"}, pluginkit.Held{}); err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(req.Body); string(body) != "api_key=s3cret&list=abc" {
		t.Fatalf("body: %s", body)
	}
}

func TestPluginOAuth2AddressFromFields(t *testing.T) {
	defer SetPluginTypes(nil)
	halo := PluginCredentialType("dev.example.halo", pluginkit.CredentialType{ID: "app", Title: "HaloPSA App",
		Fields: []pluginkit.Field{{ID: "url", Label: "Address", Type: "url", Required: true}}, Hosts: []string{"{url}"},
		OAuth2: &pluginkit.OAuth2{Grant: "client_credentials", TokenURL: "{url}/auth/token"}})
	shop := PluginCredentialType("dev.example.shopify", pluginkit.CredentialType{ID: "app", Title: "Shopify App",
		Fields: []pluginkit.Field{{ID: "shop", Label: "Shop", Type: "text", Required: true}}, Hosts: []string{"*.myshopify.com"},
		OAuth2: &pluginkit.OAuth2{AuthURL: "https://{shop}.myshopify.com/admin/oauth/authorize", TokenURL: "https://{shop}.myshopify.com/admin/oauth/access_token"}})
	SetPluginTypes([]Type{halo, shop})
	v := pluginValues(halo.Name, map[string]any{"url": "https://acme.halopsa.com/", "clientId": "id"})
	if v["tokenUrl"] != "https://acme.halopsa.com/auth/token" || v["templateError"] != nil {
		t.Fatalf("halopsa: %v", v)
	}
	v = pluginValues(shop.Name, map[string]any{"shop": "acme"})
	if v["authUrl"] != "https://acme.myshopify.com/admin/oauth/authorize" || v["tokenUrl"] != "https://acme.myshopify.com/admin/oauth/access_token" {
		t.Fatalf("shopify: %v", v)
	}
	v = pluginValues(shop.Name, map[string]any{"shop": "evil.example.net/x?"})
	if v["tokenUrl"] != "" || !strings.Contains(fmt.Sprint(v["templateError"]), "host name") {
		t.Fatalf("a shop that is not a host: %v", v)
	}
	if err := checkPluginValues(shop.Name, map[string]any{"shop": "evil.example.net/x?"}); err == nil {
		t.Fatal("saving it is refused")
	}
	if err := checkPluginValues(shop.Name, map[string]any{"shop": "$var:shop"}); err != nil {
		t.Fatalf("a reference is checked when used: %v", err)
	}
	if _, err := (&Module{}).exchange(context.Background(), v, url.Values{}, false); err == nil || !strings.Contains(err.Error(), "Token URL: shop must be a host name") {
		t.Fatalf("exchanging: %v", err)
	}
}

func TestPluginOAuth2ScopesFromFields(t *testing.T) {
	defer SetPluginTypes(nil)
	dv := PluginCredentialType("dev.example.dataverse", pluginkit.CredentialType{ID: "app", Title: "Dataverse App",
		Fields: []pluginkit.Field{{ID: "url", Label: "Environment", Type: "url", Required: true}, {ID: "tenant", Label: "Tenant", Type: "text"}}, Hosts: []string{"{url}"},
		OAuth2: &pluginkit.OAuth2{AuthURL: "https://login.microsoftonline.com/{tenant}/oauth2/v2.0/authorize", TokenURL: "https://login.microsoftonline.com/{tenant}/oauth2/v2.0/token",
			Scopes: []string{"offline_access", "{url}/user_impersonation"}}})
	SetPluginTypes([]Type{dv})
	v := pluginValues(dv.Name, map[string]any{"url": "https://org.crm4.dynamics.com/", "tenant": "contoso.onmicrosoft.com"})
	if v["scopes"] != "offline_access https://org.crm4.dynamics.com/user_impersonation" || v["tokenUrl"] != "https://login.microsoftonline.com/contoso.onmicrosoft.com/oauth2/v2.0/token" {
		t.Fatalf("dataverse: %v", v)
	}
	if e := pluginValues(dv.Name, map[string]any{"url": "not an address", "tenant": "t"})["templateError"]; !strings.Contains(fmt.Sprint(e), "Scopes: url is not an address") {
		t.Fatalf("a scope with a bad address: %v", e)
	}
}

func TestPluginDataCentreHosts(t *testing.T) {
	defer SetPluginTypes(nil)
	zoho := PluginCredentialType("dev.example.zoho", pluginkit.CredentialType{ID: "app", Title: "Zoho App",
		Fields: []pluginkit.Field{{ID: "dc", Label: "Data centre", Type: "select", Options: []pluginkit.Option{{Value: "com"}, {Value: "eu"}}}},
		Hosts:  []string{"www.zohoapis.{dc}"},
		OAuth2: &pluginkit.OAuth2{AuthURL: "https://accounts.zoho.{dc}/oauth/v2/auth", TokenURL: "https://accounts.zoho.{dc}/oauth/v2/token", TokenPrefix: "Zoho-oauthtoken"}})
	SetPluginTypes([]Type{zoho})
	v := pluginValues(zoho.Name, map[string]any{"dc": "eu"})
	if v["allowedHosts"] != "www.zohoapis.eu" || v["tokenUrl"] != "https://accounts.zoho.eu/oauth/v2/token" || v["tokenPrefix"] != "Zoho-oauthtoken" {
		t.Fatalf("zoho: %v", v)
	}
	if v = pluginValues(zoho.Name, map[string]any{"dc": "evil.example"}); v["allowedHosts"] != "" {
		t.Fatalf("a data centre the plugin does not offer: %v", v["allowedHosts"])
	}
}
