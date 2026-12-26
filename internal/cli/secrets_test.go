package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSecretsCommands reads metadata, uses and rotations with GET only.
func TestSecretsCommands(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("%s %s changes something", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.String() {
		case "/api/secrets":
			w.Write([]byte(`{"items":[{"id":"a","name":"DB_PASSWORD","sourceLabel":"Shared Configuration","owner":"ops","uses":2,"tracked":true,"changedAt":"2026-01-02T08:00:00Z","findings":[{"kind":"stale","text":"Not changed for 200 days"}]},{"id":"b","name":"deploy","sourceLabel":"API Key","tracked":false,"findings":[]}]}`))
		case "/api/secrets/usages", "/api/secrets/usages?server=e1":
			w.Write([]byte(`[{"secretId":"a","secretName":"DB_PASSWORD","usage":{"kind":"stack","name":"shop","server":"web-1","redeploy":true}},{"secretId":"c","secretName":"OTHER","usage":{"kind":"flow","name":"nightly"}}]`))
		case "/api/secret-rotations":
			w.Write([]byte(`[{"id":"r","secretName":"DB_PASSWORD","trigger":"scheduled","state":"rolled_back","message":"shop reports unhealthy","createdAt":"2026-01-02T08:00:00Z"}]`))
		case "/api/secret-access":
			w.Write([]byte(`[{"id":"g","secretName":"DB_PASSWORD","principalKind":"group","principalName":"Web Team","rights":["bind"],"appliesKind":"host_group","appliesName":"edge","state":"active"}]`))
		case "/api/secret-exposures":
			w.Write([]byte(`{"items":[{"secretName":"DB_PASSWORD","kind":"git","place":"shop","detail":".env:3","bound":false,"firstSeen":"2026-01-02T08:00:00Z"}]}`))
		case "/api/secret-commits":
			w.Write([]byte(`{"enabled":true,"items":[{"repository":"shop","path":"prod/.env","line":3,"kindLabel":"Password or secret value","commit":"0123456789abcdef0123456789abcdef01234567","status":"false_positive","foundAt":"2026-01-02T08:00:00Z"}]}`))
		case "/api/config-trees":
			w.Write([]byte(`[{"path":"shop/production","version":4,"files":2,"assignments":1,"updatedAt":"2026-01-02T08:00:00Z","updatedBy":"admin","archivedAt":null}]`))
		case "/api/config-assignments":
			w.Write([]byte(`[{"folder":"shop","treePath":"shop/production","endedAt":null,"deliveries":[{"server":"web-1","state":"failed","message":"The secret DB_PASSWORD does not exist"}]},{"folder":"gone","treePath":"old","endedAt":"2026-01-02T08:00:00Z","deliveries":[{"server":"web-2","state":"delivered"}]}]`))
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"}
	for _, tc := range []struct {
		args      []string
		want, not string
		code      int
	}{
		{[]string{"list"}, "not tracked", "", 0},
		{[]string{"list", "--finding", "any"}, "Not changed for 200 days", "deploy", 0},
		{[]string{"list", "--finding", "weak"}, "FINDINGS", "DB_PASSWORD", 0},
		{[]string{"usage", "DB_PASSWORD", "--server", "e1"}, "redeploy", "OTHER", 0},
		{[]string{"rotations"}, "rolled back", "", 0},
		{[]string{"rotations", "OTHER", "--json"}, "[]", "DB_PASSWORD", 0},
		{[]string{"access", "DB_PASSWORD"}, "host group edge", "", 0},
		{[]string{"exposures"}, "written there", "", 0},
		{[]string{"commits"}, "prod/.env:3", "0123456789abcdef", 0},
		{[]string{"commits", "--json"}, `"status": "false_positive"`, "", 0},
		{[]string{"files"}, "shop/production", "", 0},
		{[]string{"deliveries"}, "does not exist", "web-2", 0},
		{[]string{"deliveries", "other", "--json"}, "[]", "web-1", 0},
		{[]string{"rotate"}, "usage: wmi secrets", "", 1},
	} {
		var out bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, Getenv: func(k string) string { return env[k] }}
		code := c.Run(context.Background(), append([]string{"secrets"}, tc.args...))
		if (code != 0) != (tc.code != 0) || !strings.Contains(out.String(), tc.want) || tc.not != "" && strings.Contains(out.String(), tc.not) {
			t.Errorf("%v: exit %d:\n%s", tc.args, code, out.String())
		}
	}
}
