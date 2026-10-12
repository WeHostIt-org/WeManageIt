package pangolintest

import (
	"net/url"
	"strings"
	"testing"
)

// TestContract checks the contract checker against Pangolin 1.24.0's
// published routes and schemas.
func TestContract(t *testing.T) {
	q := func(s string) url.Values { v, _ := url.ParseQuery(s); return v }
	for _, tc := range []struct {
		method, path, query, body, want string
	}{
		{"GET", "/org/acme/sites", "pageSize=1", "", ""},
		{"GET", "/org/acme/resources", "pageSize=1", "", ""},
		{"GET", "/org/acme/roles", "limit=1", "", `has no query parameter "limit"`},
		{"GET", "/org/acme/teleport", "", "", "no GET /org/acme/teleport"},
		{"PATCH", "/target/1", "", "{}", "no PATCH /target/1"},
		{"GET", "/org/acme/sites", "", `{"x":1}`, "takes no body"},
		{"POST", "/target/10", "", `{"enabled":false}`, "body.siteId is required; body.ip is required"},
		{"POST", "/target/10", "", `{"siteId":1,"ip":"web","port":80,"enabled":false}`, ""},
		{"POST", "/target/10", "", `{"siteId":1,"ip":"web","port":70000}`, "body.port is above 65535"},
		{"POST", "/target/10", "", `{"siteId":0,"ip":"web"}`, "body.siteId is below 0"},
		{"POST", "/target/10", "", `{"siteId":1.5,"ip":"web"}`, "body.siteId must be an integer"},
		{"PUT", "/public-resource/1/target", "", `{"siteId":1,"ip":"web","port":80,"mode":"gopher"}`, "body.mode is gopher, not one of"},
		{"PUT", "/public-resource/1/target", "", `{"siteId":1,"ip":"web","port":80,"method":null}`, ""},
		{"PUT", "/org/acme/public-resource", "", `{"name":"Shop","domainId":"d1","subdomain":"shop","mode":"http"}`, ""},
		{"PUT", "/org/acme/public-resource", "", `{"name":"DB","proxyPort":5432,"mode":"tcp"}`, ""},
		{"PUT", "/org/acme/public-resource", "", `{"name":"DB","mode":"tcp"}`, "matches none of its alternatives"},
		// allOf: fields of either branch, nothing else.
		{"POST", "/public-resource/1", "", `{"name":"Shop","sso":true,"proxyPort":5432}`, ""},
		{"POST", "/public-resource/1", "", `{"name":"Shop","mode":"http"}`, `has no field "mode"`},
		{"PUT", "/org/acme/site", "", `{"name":"Edge","type":"newt","newtId":"n","secret":"s","address":"100.89.128.4"}`, ""},
		{"PUT", "/org/acme/site", "", `{"name":"Edge","type":"ssh"}`, "body.type is ssh"},
		{"PUT", "/org/acme/blueprint", "", `{}`, "body.blueprint is required"},
	} {
		got := checkContract(tc.method, tc.path, q(tc.query), []byte(tc.body))
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s %s?%s %s: %q, want %q", tc.method, tc.path, tc.query, tc.body, got, tc.want)
		}
	}
}
