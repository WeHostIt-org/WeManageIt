package pluginkit

import (
	"strings"
	"testing"
)

// oauthWith makes the example credential type an OAuth2 client with
// fields and oauth2 settings.
func oauthWith(fields []any, oauth map[string]any) func(map[string]any) {
	return func(m map[string]any) {
		c := m["credentials"].([]any)[0].(map[string]any)
		delete(c, "auth")
		c["fields"] = fields
		c["oauth2"] = oauth
	}
}

func TestOAuth2AddressTemplates(t *testing.T) {
	url := map[string]any{"id": "url", "label": "Address", "type": "url"}
	shop := textField("shop")
	halo := oauthWith([]any{url}, map[string]any{"authUrl": "{url}/auth/authorize", "tokenUrl": "{url}/auth/token"})
	if p := credProblems(t, halo); p != "" {
		t.Fatalf("halopsa: %s", p)
	}
	shopify := oauthWith([]any{shop}, map[string]any{"authUrl": "https://{shop}.myshopify.com/admin/oauth/authorize",
		"tokenUrl": "https://{shop}.myshopify.com/admin/oauth/access_token"})
	if p := credProblems(t, shopify); p != "" {
		t.Fatalf("shopify: %s", p)
	}
	for want, oauth := range map[string]map[string]any{
		"which is not a field of the credential": {"authUrl": "https://{nope}.example.com/a", "tokenUrl": "https://a.example.com/t"},
		"a secret":                               {"authUrl": "https://a.example.com/a", "tokenUrl": "https://{key}.example.com/t"},
		"a url field starts an address":          {"authUrl": "https://a.example.com/{url}", "tokenUrl": "https://a.example.com/t"},
		"is an absolute https address":           {"authUrl": "http://{shop}.example.com/a", "tokenUrl": "https://a.example.com/t"},
	} {
		if p := credProblems(t, oauthWith([]any{url, shop, secretField("key")}, oauth)); !strings.Contains(p, want) {
			t.Errorf("%s: %s", want, p)
		}
	}
}

func TestExpandField(t *testing.T) {
	values := map[string]string{"url": "https://acme.halopsa.com/", "shop": "acme-store", "dc": "eu", "bad": "evil.com/x", "env": "org.crm4.dynamics.com"}
	urls := []string{"url"}
	for tmpl, want := range map[string]string{
		"{url}/auth/token": "https://acme.halopsa.com/auth/token",
		"https://{shop}.myshopify.com/admin/oauth/access_token": "https://acme-store.myshopify.com/admin/oauth/access_token",
		"https://accounts.zoho.{dc}/oauth/v2/token":             "https://accounts.zoho.eu/oauth/v2/token",
		"https://{env}/user_impersonation":                      "https://org.crm4.dynamics.com/user_impersonation",
	} {
		if got, err := ExpandField(tmpl, values, urls); err != nil || got != want {
			t.Errorf("%s: %q %v", tmpl, got, err)
		}
	}
	for _, tmpl := range []string{"https://{bad}.example.com/t", "https://{missing}.example.com/t", "https://a.example.com/{url}"} {
		if _, err := ExpandField(tmpl, values, urls); err == nil {
			t.Errorf("%s: a value that is not a host", tmpl)
		}
	}
	if _, err := ExpandField("{url}/t", map[string]string{"url": "https://user:pw@a.example.com"}, urls); err == nil {
		t.Error("an address with credentials")
	}
}

func TestOAuth2ScopeTemplates(t *testing.T) {
	url := map[string]any{"id": "url", "label": "Environment", "type": "url"}
	ok := oauthWith([]any{url}, map[string]any{"authUrl": "https://login.example.com/a", "tokenUrl": "https://login.example.com/t",
		"scopes": []any{"offline_access", "{url}/user_impersonation"}})
	if p := credProblems(t, ok); p != "" {
		t.Fatalf("dataverse: %s", p)
	}
	for want, scope := range map[string]string{
		"which is not a field of the credential": "https://{env}/user_impersonation",
		"a url field starts a scope":             "api://{url}",
		"a secret":                               "{key}.read",
		"holds a space":                          "a b",
	} {
		bad := oauthWith([]any{url, secretField("key")}, map[string]any{"authUrl": "https://login.example.com/a", "tokenUrl": "https://login.example.com/t", "scopes": []any{scope}})
		if p := credProblems(t, bad); !strings.Contains(p, want) {
			t.Errorf("%s: %s", want, p)
		}
	}
}

func TestDataCentreHostsAndTokenPrefix(t *testing.T) {
	dc := map[string]any{"id": "dc", "label": "Data centre", "type": "select", "options": []any{
		map[string]any{"value": "com", "label": "United States"}, map[string]any{"value": "eu", "label": "Europe"}}}
	zoho := func(hosts []any, egress []any, prefix string) func(map[string]any) {
		return func(m map[string]any) {
			m["egress"] = egress
			oauthWith([]any{dc}, map[string]any{"authUrl": "https://accounts.zoho.{dc}/oauth/v2/auth", "tokenUrl": "https://accounts.zoho.{dc}/oauth/v2/token",
				"tokenPrefix": prefix})(m)
			m["credentials"].([]any)[0].(map[string]any)["hosts"] = hosts
		}
	}
	egress := []any{"www.zohoapis.com", "www.zohoapis.eu", "api.example.com", "{url}"}
	if p := credProblems(t, zoho([]any{"www.zohoapis.{dc}"}, egress, "Zoho-oauthtoken")); p != "" {
		t.Fatalf("zoho: %s", p)
	}
	if p := credProblems(t, zoho([]any{"www.zohoapis.{dc}"}, egress[1:], "")); !strings.Contains(p, `choice "www.zohoapis.com" must also be in egress`) {
		t.Errorf("every choice in egress: %s", p)
	}
	if p := credProblems(t, zoho([]any{"{key}.example.com"}, egress, "")); !strings.Contains(p, "uses select fields") {
		t.Errorf("a host from a text field: %s", p)
	}
	if p := credProblems(t, zoho([]any{"www.zohoapis.{dc}"}, egress, "Zoho oauthtoken")); !strings.Contains(p, "tokenPrefix is a word") {
		t.Errorf("a prefix with a space: %s", p)
	}
	f := map[string]Field{"dc": {ID: "dc", Type: "select", Options: []Option{{Value: "com"}, {Value: "eu"}}}, "t": {ID: "t", Type: "text"}}
	if got := HostChoices("www.zohoapis.{dc}", f); len(got) != 2 || got[1] != "www.zohoapis.eu" {
		t.Fatalf("choices: %v", got)
	}
	if HostChoices("{t}.example.com", f) != nil {
		t.Fatal("a text field has no choices")
	}
}

func TestOAuth2TokenHeaderAndParams(t *testing.T) {
	shop := oauthWith([]any{textField("shop")}, map[string]any{"authUrl": "https://{shop}.myshopify.com/admin/oauth/authorize",
		"tokenUrl": "https://{shop}.myshopify.com/admin/oauth/access_token", "tokenHeader": "X-Shopify-Access-Token",
		"tokenParams": map[string]any{"expiring": "1"}})
	if p := credProblems(t, shop); p != "" {
		t.Fatalf("shopify: %s", p)
	}
	for want, extra := range map[string]map[string]any{
		"tokenHeader is a header name": {"tokenHeader": "Cookie"},
		"a header name of letters":     {"tokenHeader": "X Token"},
		"Core sets this field":         {"tokenParams": map[string]any{"grant_type": "password"}},
		"without {field}s":             {"tokenParams": map[string]any{"shop": "{shop}"}},
		"of letters, digits, hyphens":  {"tokenParams": map[string]any{"a b": "1"}},
	} {
		oauth := map[string]any{"authUrl": "https://a.example.com/a", "tokenUrl": "https://a.example.com/t"}
		for k, v := range extra {
			oauth[k] = v
		}
		if p := credProblems(t, oauthWith([]any{textField("shop")}, oauth)); !strings.Contains(p, want) {
			t.Errorf("%s: %s", want, p)
		}
	}
}
