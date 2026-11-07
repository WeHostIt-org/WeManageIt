package connresources

import (
	"encoding/base64"
	"net/http"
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
	if err := applyPlugin(q, req, map[string]any{"key": "s3cret"}); err != nil || req.URL.Query().Get("auth_token") != "s3cret" || req.URL.Query().Get("x") != "1" {
		t.Fatalf("query: %v %s", err, req.URL)
	}
	b := pluginTypeWith(nil, pluginkit.Auth{Type: "basic", Password: "{key}"})
	req, _ = http.NewRequest("GET", "https://api.example.com/v1", nil)
	if err := applyPlugin(b, req, map[string]any{"key": "s3cret"}); err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("Authorization"); got != "Basic "+base64.StdEncoding.EncodeToString([]byte(":s3cret")) {
		t.Fatalf("basic with an empty username: %q", got)
	}
}
