package pluginkit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// api6 is a manifest using API 6's fields; each case below changes it.
const api6 = `{
  "id": "dev.example.cloud", "name": "Cloud", "version": "1.0.0", "publisher": "Example", "summary": "A cloud",
  "category": "cloud", "license": "MIT", "api": 6,
  "connection": {"multiple": true,
    "fields": [
      {"id": "url", "label": "Address", "type": "url"},
      {"id": "token", "label": "Token", "type": "secret"},
      {"id": "regions", "label": "Regions", "type": "select", "multiple": true,
       "options": [{"value": "eu-west-1", "label": "Ireland"}, {"value": "us-east-1", "label": "Virginia"}]},
      {"id": "mode", "label": "Mode", "type": "select", "options": [{"value": "plain", "label": "Plain"}, {"value": "pinned", "label": "Pinned"}]},
      {"id": "mgrs", "label": "Managers", "type": "list", "max": 5, "when": {"mode": "pinned"},
       "fields": [{"id": "url", "label": "Address", "type": "url"}, {"id": "pin", "label": "Certificate", "type": "fingerprint"}]}
    ],
    "scopes": {"label": "Project", "source": "projects"},
    "auth": [{"host": "{url}", "type": "bearer", "token": "{token}"}],
    "share": {"kind": "example", "fields": {"url": "url", "token": "token"}}},
  "egress": ["{url}", "ec2.{regions}.amazonaws.com", "{mgrs[].url} pin {mgrs[].pin}"],
  "handlers": {
    "projects": {"file": "main.ts", "export": "projects", "mode": "read"},
    "servers": {"file": "main.ts", "export": "servers", "mode": "read"},
    "needs": {"file": "main.ts", "export": "needs", "mode": "read"},
    "destroy": {"file": "main.ts", "export": "destroy", "mode": "write", "stepUp": true, "approval": {"approvers": "admins", "when": "needs"}},
    "reboot": {"file": "main.ts", "export": "reboot", "mode": "write", "workspaceRole": "operator"},
    "inventory": {"file": "main.ts", "export": "inventory", "mode": "read"},
    "posture": {"file": "main.ts", "export": "posture", "mode": "read"},
    "bucket": {"file": "main.ts", "export": "bucket", "mode": "write"},
    "scan": {"file": "main.ts", "export": "scan", "mode": "job"}
  },
  "page": {"title": "Cloud", "tabs": [{"id": "servers", "label": "Servers", "sections": [
    {"type": "table", "source": "servers", "key": "id", "columns": [{"key": "name", "label": "Name"}],
     "actions": [{"label": "Destroy", "handler": "destroy", "bind": {"id": "id", "name": "name"}, "danger": true, "confirmText": "{name}"},
                 {"label": "Reboot", "handler": "reboot", "bind": {"id": "id"}, "fields": [{"id": "allow", "label": "Allow", "type": "cidr", "multiple": true}]}]}
  ]}]},
  "contributes": {
    "assets": {"source": "inventory", "interval": "15m", "relations": [{"id": "runs-on", "type": "runs-on"}],
      "types": [{"id": "server", "label": "Cloud server", "category": "compute", "class": "cloud.server", "identifiers": ["ip", "cloud-instance:example", "x-example-id"],
        "facts": [{"key": "state", "label": "State"}], "health": {"key": "state", "map": {"running": "ok"}, "default": "unknown"}}]},
    "provisioners": [{"id": "bucket", "label": "New bucket", "consumers": ["backup-repository"], "kind": "s3", "handler": "bucket"}],
    "imports": [{"id": "legacy", "label": "Legacy monitor", "scan": "scan"}],
    "complianceFacts": [{"family": "dev.example.cloud.exposure", "assetKind": "plugin:dev.example.cloud:server", "handler": "posture",
      "schema": {"type": "object", "properties": {"public": {"type": "boolean"}}, "required": ["public"]}}],
    "complianceChecks": [{"id": "dev.example.cloud.not-public", "assetKind": "plugin:dev.example.cloud:server", "severity": "high", "title": "Servers are not public",
      "facts": ["dev.example.cloud.exposure"], "expr": "!facts.dev.example.cloud.exposure.public", "controls": ["cis-controls-v8 4.4 partial"]}],
    "complianceBenchmarks": [{"id": "dev.example.cloud.basics", "name": "Basics", "assetKind": "plugin:dev.example.cloud:server", "checks": ["dev.example.cloud.not-public"]}]
  }
}`

func parse6(t *testing.T, change func(m map[string]any)) *Manifest {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal([]byte(api6), &raw); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(raw)
	}
	b, _ := json.Marshal(raw)
	m, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAPI6Valid(t *testing.T) {
	m := parse6(t, nil)
	if p := m.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("valid API 6 manifest: %v", p)
	}
	if m.Handlers["destroy"].Approval.Approvers != "admins" || m.Handlers["destroy"].Approval.When != "needs" {
		t.Fatalf("approval: %+v", m.Handlers["destroy"].Approval)
	}
	grants := strings.Join(m.Grants(), " ")
	for _, want := range []string{"auth:{url}:bearer", "scopes", "approval:destroy", "assets", "share:example:token=token", "provisioner:bucket", "import:legacy", "compliance:dev.example.cloud.exposure", "compliance:checks"} {
		if !strings.Contains(grants, want) {
			t.Errorf("grants lack %s: %s", want, grants)
		}
	}
	if held := m.HeldFields(); !reflect.DeepEqual(held, map[string]bool{"token": true}) {
		t.Fatalf("held fields: %v", held)
	}
}

func TestAPI6Routes(t *testing.T) {
	m := parse6(t, nil)
	values := map[string]string{
		"url":     "https://api.example.com",
		"regions": `["eu-west-1","us-east-1","ap-south-9"]`,
		"mgrs":    `[{"url":"https://10.0.0.1:8443","pin":"` + strings.Repeat("ab", 32) + `"},{"url":"https://10.0.0.2:8443"},{"url":"nope"}]`,
	}
	var got []string
	for _, r := range m.Routes(values) {
		got = append(got, r.Host+"|"+r.Pin)
	}
	want := []string{"api.example.com|", "ec2.eu-west-1.amazonaws.com|", "ec2.us-east-1.amazonaws.com|", "10.0.0.1:8443|" + strings.Repeat("ab", 32), "10.0.0.2:8443|"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("routes:\n got %v\nwant %v", got, want)
	}
	if urls := m.NamedURLs(values); len(urls) != 4 {
		t.Fatalf("named urls: %v", urls)
	}
	// A single select's value works too.
	values["regions"] = "eu-west-1"
	if hosts := m.Hosts(values); !strings.Contains(strings.Join(hosts, ","), "ec2.eu-west-1.amazonaws.com") {
		t.Fatalf("single region: %v", hosts)
	}
}

func TestAPI6Problems(t *testing.T) {
	files := map[string]bool{"main.ts": true}
	cases := []struct {
		name   string
		change func(m map[string]any)
		want   string
	}{
		{"api 5 refuses API 6 fields", func(m map[string]any) { m["api"] = 5; m["category"] = "other" }, "need api 6"},
		{"cloud category needs api 6", func(m map[string]any) { m["api"] = 5 }, "category cloud needs api 6"},
		{"scopes need several connections", func(m map[string]any) { conn(m)["multiple"] = false }, "keeps several connections"},
		{"auth host must be egress", func(m map[string]any) { auth(m)["host"] = "other.example.com" }, "must be an egress target"},
		{"bearer names a secret", func(m map[string]any) { auth(m)["token"] = "{url}" }, "must be a secret field"},
		{"unknown auth type", func(m map[string]any) { auth(m)["type"] = "magic" }, "type is bearer"},
		{"oauth token url on egress", func(m map[string]any) {
			a := auth(m)
			a["type"], a["tokenUrl"], a["clientId"], a["clientSecret"] = "oauth2-client-credentials", "https://elsewhere.example/token", "{url}", "{token}"
			delete(a, "token")
		}, "tokenUrl is an https address on an egress host"},
		{"approval on a read", func(m map[string]any) { handler(m, "servers")["approval"] = "required" }, "approval is for write and job handlers"},
		{"approvers", func(m map[string]any) { handler(m, "destroy")["approval"] = map[string]any{"approvers": "everyone"} }, "approvers are admins"},
		{"operators cannot step up", func(m map[string]any) { handler(m, "destroy")["workspaceRole"] = "operator" }, "for workspace administrators"},
		{"step-up handler as a schedule", func(m map[string]any) {
			m["schedules"] = []any{map[string]any{"handler": "scan", "every": "1h"}}
			handler(m, "scan")["stepUp"] = true
		}, `handler "scan": it needs step-up or approval, so it cannot be used by a schedule`},
		{"step-up handler as the scope source", func(m map[string]any) { handler(m, "projects")["stepUp"] = true }, "cannot be used by connection scopes"},
		{"step-up handler as a live search type", func(m map[string]any) {
			contributes(m)["search"] = []any{map[string]any{"type": "peers", "label": "Peers", "mode": "live", "handler": "scan"}}
			handler(m, "scan")["stepUp"] = true
		}, `cannot be used by live search type peers`},
		{"list item pin from another list", func(m map[string]any) { m["egress"] = []any{"{url}", "{mgrs[].url} pin {other[].pin}"} }, "pin must name a fingerprint field of the same list"},
		{"list target must be a url", func(m map[string]any) { m["egress"] = []any{"{url}", "{mgrs[].pin}"} }, "must name a url field of a connection list"},
		{"pattern option is a label", func(m map[string]any) {
			f := conn(m)["fields"].([]any)[2].(map[string]any)
			f["options"] = []any{map[string]any{"value": "EU West", "label": "x"}}
		}, "is not a DNS label"},
		{"pattern on a text field", func(m map[string]any) { m["egress"] = []any{"{url}", "x.{token}.example.com"} }, "must name a select field"},
		{"pattern is not pinned", func(m map[string]any) { m["egress"] = []any{"{url}", "x.{regions}.example.com pin {mgrs[].pin}"} }, "not pinned"},
		{"connection list max", func(m map[string]any) { conn(m)["fields"].([]any)[4].(map[string]any)["max"] = 50 }, "up to 10 items"},
		{"cidr in the connection", func(m map[string]any) {
			conn(m)["fields"] = append(conn(m)["fields"].([]any), map[string]any{"id": "net", "label": "Net", "type": "cidr"})
		}, "cidr fields need api 6, and belong in dialogs"},
		{"confirmText on every use", func(m map[string]any) {
			tab := m["page"].(map[string]any)["tabs"].([]any)[0].(map[string]any)
			sec := tab["sections"].([]any)[0].(map[string]any)
			sec["toolbar"] = []any{map[string]any{"label": "Destroy all", "handler": "destroy"}}
		}, "every action and form using it asks its confirmText"},
		{"asset identifier scheme", func(m map[string]any) {
			types(m)["identifiers"] = []any{"magic"}
		}, `identifier scheme "magic"`},
		{"asset health key", func(m map[string]any) { types(m)["health"] = map[string]any{"key": "nope"} }, "health key"},
		{"share pin field type", func(m map[string]any) {
			conn(m)["share"] = map[string]any{"kind": "example", "fields": map[string]any{"pin": "token"}}
		}, "pin shares a fingerprint field"},
		{"share list field", func(m map[string]any) {
			conn(m)["share"] = map[string]any{"kind": "example", "fields": map[string]any{"token": "mgrs"}}
		}, "must name a connection field (not a list)"},
		{"provisioner consumer", func(m map[string]any) {
			contributes(m)["provisioners"].([]any)[0].(map[string]any)["consumers"] = []any{"anything"}
		}, `consumer "anything"`},
		{"import scan is a job", func(m map[string]any) {
			contributes(m)["imports"].([]any)[0].(map[string]any)["scan"] = "servers"
		}, `handler "servers" must be a job handler`},
		{"fact family prefix", func(m map[string]any) {
			contributes(m)["complianceFacts"].([]any)[0].(map[string]any)["family"] = "other.exposure"
		}, "named dev.example.cloud.<name>"},
		{"fact schema", func(m map[string]any) {
			contributes(m)["complianceFacts"].([]any)[0].(map[string]any)["schema"] = map[string]any{"$ref": "#/x"}
		}, `schema: "$ref" is not supported`},
		{"check reads its own facts", func(m map[string]any) {
			contributes(m)["complianceChecks"].([]any)[0].(map[string]any)["facts"] = []any{"other.public"}
		}, `fact "other.public" is not one of the plugin's own fact families`},
		{"check controls", func(m map[string]any) {
			contributes(m)["complianceChecks"].([]any)[0].(map[string]any)["controls"] = []any{"just text here please"}
		}, "<framework> <control> [direct|partial]"},
		{"benchmark checks", func(m map[string]any) {
			contributes(m)["complianceBenchmarks"].([]any)[0].(map[string]any)["checks"] = []any{"nope"}
		}, `check "nope" is not declared`},
		{"auth when on a secret", func(m map[string]any) { auth(m)["when"] = map[string]any{"token": "x"} }, "when names a connection field that is not a secret"},
		{"two credentials need when", func(m map[string]any) {
			conn(m)["auth"] = append(conn(m)["auth"].([]any), map[string]any{"host": "{url}", "type": "bearer", "token": "{token}"})
		}, "unless every entry for it has a when"},
		{"token url map covers options", func(m map[string]any) {
			m["egress"] = append(m["egress"].([]any), "auth.example.com")
			conn(m)["auth"] = []any{map[string]any{"host": "{url}", "type": "oauth2-client-credentials", "clientId": "{url}", "clientSecret": "{token}",
				"tokenUrl": map[string]any{"field": "mode", "map": map[string]any{"plain": "https://auth.example.com/token"}}}}
		}, `tokenUrl maps no address for option "pinned"`},
		{"hujson needs api 6", func(m map[string]any) {
			m["api"] = 5
			m["category"] = "other"
			m["page"].(map[string]any)["tabs"].([]any)[0].(map[string]any)["sections"] = []any{map[string]any{"type": "form", "handler": "reboot",
				"fields": []any{map[string]any{"id": "policy", "label": "Policy", "type": "code", "language": "hujson"}}}}
		}, "language hujson needs api 6"},
		{"timestamped webhook needs a header", func(m map[string]any) {
			m["events"] = []any{map[string]any{"id": "changed", "label": "Changed"}}
			m["sources"] = []any{map[string]any{"id": "hook", "webhook": map[string]any{"handler": "reboot", "verify": "timestamped-hmac-sha256"}}}
		}, "timestamped-hmac-sha256 needs the header"},
		{"webhook encoding", func(m map[string]any) {
			m["events"] = []any{map[string]any{"id": "changed", "label": "Changed"}}
			m["sources"] = []any{map[string]any{"id": "hook", "webhook": map[string]any{"handler": "reboot", "verify": "hmac-sha256", "header": "X-Sig", "encoding": "base32"}}}
		}, "encoding is hex or base64"},
	}
	for _, c := range cases {
		m := parse6(t, c.change)
		p := strings.Join(m.Problems(files), "\n")
		if !strings.Contains(p, c.want) {
			t.Errorf("%s: want %q in\n%s", c.name, c.want, p)
		}
	}
}

func TestAPI6Helpers(t *testing.T) {
	for v, ok := range map[string]bool{"10.0.0.0/24": true, "2001:db8::/32": true, "192.0.2.7": true, "0.0.0.0/0": false, "::/0": false, "10.0.0.0/33": false, "web": false} {
		if err := CheckCIDR(v, false); (err == nil) != ok {
			t.Errorf("CheckCIDR(%q): %v", v, err)
		}
	}
	if CheckCIDR("0.0.0.0/0", true) != nil {
		t.Error("allowAll takes every address")
	}
	m := parse6(t, nil)
	if err := m.CheckConfirmed("destroy", map[string]any{"name": "web-1"}, "web-1"); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckConfirmed("destroy", map[string]any{"name": "web-1"}, "web-2"); err == nil || !strings.Contains(err.Error(), `"web-1"`) {
		t.Fatalf("wrong confirmation: %v", err)
	}
	if err := m.CheckConfirmed("destroy", map[string]any{}, ""); err == nil {
		t.Fatal("an empty bound value never confirms")
	}
	if m.CheckConfirmed("reboot", nil, "") != nil {
		t.Fatal("reboot asks nothing")
	}
	if got := Expand("Token {token}", map[string]string{"token": "s3cret"}); got != "Token s3cret" {
		t.Fatal(got)
	}
	var a Approval
	if err := json.Unmarshal([]byte(`"maybe"`), &a); err == nil {
		t.Fatal("approval is required or an object")
	}
	if err := json.Unmarshal([]byte(`{"approvers":"group:ops","extra":1}`), &a); err == nil {
		t.Fatal("unknown approval fields are refused")
	}
}

func conn(m map[string]any) map[string]any { return m["connection"].(map[string]any) }
func auth(m map[string]any) map[string]any {
	return conn(m)["auth"].([]any)[0].(map[string]any)
}
func handler(m map[string]any, name string) map[string]any {
	return m["handlers"].(map[string]any)[name].(map[string]any)
}
func contributes(m map[string]any) map[string]any { return m["contributes"].(map[string]any) }
func types(m map[string]any) map[string]any {
	return contributes(m)["assets"].(map[string]any)["types"].([]any)[0].(map[string]any)
}
