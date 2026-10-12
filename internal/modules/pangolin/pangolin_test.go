package pangolin

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestMatchWorkloads(t *testing.T) {
	list := []Container{
		{Name: "shop-web-1", Project: "shop", Service: "web", State: "running", IPs: []string{"172.20.0.5"}, Ports: []Port{{Private: 80}}},
		{Name: "shop-web-2", Project: "shop", Service: "web", State: "running", IPs: []string{"172.20.0.6"}, Ports: []Port{{Private: 80}}},
		{Name: "admin", State: "running", IPs: []string{"172.20.0.9"}},
		{Name: "billing", State: "running", Ports: []Port{{Private: 8080, Public: 18080}}},
		{Name: "a", State: "running", Ports: []Port{{Private: 443, Public: 8443}}},
		{Name: "b", State: "running", Ports: []Port{{Private: 8443, Public: 8443}}},
		{Name: "old", State: "exited", Ports: []Port{{Private: 80, Public: 9000}}},
		{Name: "other", Project: "other", Service: "web", State: "running", Ports: []Port{{Private: 80}}},
	}
	render := func(c []Candidate) string {
		out := []string{}
		for _, x := range c {
			out = append(out, x.Kind+" "+x.Resource+" ("+x.Via+")")
		}
		return strings.Join(out, ", ")
	}
	for _, tc := range []struct {
		ip   string
		port int
		want string
	}{
		{"shop-web-1", 80, "container shop-web-1 (container name)"},
		{"SHOP-WEB-1", 80, "container shop-web-1 (container name)"},
		{"shop-web-1", 81, ""},
		// Two projects with a "web" service are both candidates.
		{"web", 80, "service other/web (Compose service name), service shop/web (Compose service name)"},
		{"172.20.0.6", 80, "container shop-web-2 (container address)"},
		// Undeclared ports: the name or address alone fits.
		{"172.20.0.9", 9000, "container admin (container address)"},
		{"127.0.0.1", 18080, "container billing (published port 18080)"},
		{"host.docker.internal", 18080, "container billing (published port 18080)"},
		{"127.0.0.1", 8443, "container a (published port 8443), container b (published port 8443)"},
		// Stopped containers never match.
		{"old", 80, ""},
		{"127.0.0.1", 9000, ""},
		{"10.0.0.1", 80, ""},
	} {
		if got := render(match(list, tc.ip, tc.port)); got != tc.want {
			t.Errorf("%s:%d: %q, want %q", tc.ip, tc.port, got, tc.want)
		}
	}
}

func TestFromDocker(t *testing.T) {
	var rows []map[string]any
	json.Unmarshal([]byte(`[{"Names":["/shop-web-1"],"Image":"shop/web:2","ImageID":"sha256:x","State":"running","Status":"Up 3 minutes (healthy)",
	 "Labels":{"com.docker.compose.project":"shop","com.docker.compose.service":"web","pangolin.public-resources.shop.name":"Shop","other":"x"},
	 "Ports":[{"PrivatePort":80,"Type":"tcp"},{"PrivatePort":80,"Type":"tcp"},{"PrivatePort":443,"PublicPort":8443,"Type":"tcp"}],
	 "NetworkSettings":{"Networks":{"shop_default":{"IPAddress":"172.20.0.5"},"edge":{"IPAddress":""}}}},
	 {"Names":["/db"],"State":"running","Status":"Up 1 minute (health: starting)"},{"Names":["/x"],"State":"exited","Status":"Exited (1)"}]`), &rows)
	got := FromDocker(rows)
	c := got[0]
	if c.Name != "shop-web-1" || c.Project != "shop" || c.Service != "web" || c.Health != "healthy" || len(c.Ports) != 2 ||
		strings.Join(c.Networks, ",") != "edge,shop_default" || strings.Join(c.IPs, ",") != "172.20.0.5" || len(c.Labels) != 1 {
		t.Fatalf("%+v", c)
	}
	if got[1].Health != "starting" || got[2].Health != "" {
		t.Fatalf("health %q %q", got[1].Health, got[2].Health)
	}
}

func TestLabelKeys(t *testing.T) {
	public, private := labelKeys(map[string]string{
		"pangolin.public-resources.shop.name":            "Shop",
		"pangolin.public-resources.shop.targets[0].port": "80",
		"pangolin.public-resources.api.full-domain":      "api.example.com",
		"pangolin.private-resources.db.destination":      "db",
		"pangolin.public-resources.bad_key!.name":        "x",
		"traefik.http.routers.shop.rule":                 "Host(`x`)",
		"pangolin.sites.home.docker-socket-enabled":      "true",
		"pangolin.private-resources.db.tcp-ports":        "5432",
	})
	if strings.Join(public, ",") != "api,shop" || strings.Join(private, ",") != "db" {
		t.Fatalf("public %v private %v", public, private)
	}
}

func TestComponentRole(t *testing.T) {
	for image, want := range map[string]string{
		"fosrl/pangolin:1.24.0":                        "pangolin",
		"docker.io/fosrl/gerbil:1.2.1":                 "gerbil",
		"traefik:v3.4":                                 "traefik",
		"docker.io/library/traefik:latest":             "traefik",
		"fosrl/newt@sha256:" + strings.Repeat("a", 64): "connector",
		"fosrl/pangolin":                               "pangolin",
		"nginx:1.27":                                   "",
		"registry.example.com:5000/fosrl/pangolin:1":   "",
	} {
		if got := componentRole(image); got != want {
			t.Errorf("%s: %q, want %q", image, got, want)
		}
	}
}

func TestParseBlueprint(t *testing.T) {
	b, err := ParseBlueprint("public-resources:\n  shop:\n    name: Shop\n  api:\n    name: API\nprivate-resources:\n  db:\n    destination: db\n")
	if err != nil || strings.Join(b.Keys("public-resources"), ",") != "api,shop" || b.entry("private-resources", "db")["destination"] != "db" {
		t.Fatalf("%v %+v", err, b)
	}
	for content, want := range map[string]string{
		"":                                   "empty",
		"routes:\n  x: {}\n":                 "Unknown blueprint section",
		"public-resources: [a]\n":            "must map identifiers",
		"public-resources:\n  bad_key: {}\n": "not a valid identifier",
		"public-resources:\n  shop: 1\n":     "must be a mapping",
		"public-resources: {\n":              "not valid YAML",
	} {
		if _, err := ParseBlueprint(content); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", content, err, want)
		}
	}
}

func TestRedact(t *testing.T) {
	got := redact(map[string]any{"actor": "dave", "apiKey": "k", "nested": map[string]any{"Password": "p", "ip": "203.0.113.9"}, "list": []any{map[string]any{"token": "t"}}})
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), `"k"`) || strings.Contains(string(b), `"p"`) || strings.Contains(string(b), `"t"`) || !strings.Contains(string(b), "203.0.113.9") || !strings.Contains(string(b), "dave") {
		t.Fatalf("%s", b)
	}
}

func TestClassifyAndExplain(t *testing.T) {
	for _, tc := range []struct {
		err   error
		state string
	}{
		{&APIError{Status: 403, Path: "/x", Message: "Key does not have permission perform this action"}, "denied"},
		{&APIError{Status: 403, Path: "/x", Message: "This feature requires an Enterprise license"}, "edition"},
		{&APIError{Status: 404, Path: "/x"}, "unsupported"},
		{&APIError{Status: 500, Path: "/x", Message: "boom"}, "failed"},
		{errors.New("dial tcp: refused"), "failed"},
	} {
		if state, _ := classify(tc.err); state != tc.state {
			t.Errorf("%v: %s, want %s", tc.err, state, tc.state)
		}
	}
	plain := errors.New("dial tcp: refused")
	if Explain("Publishing", plain) != plain {
		t.Fatal("a connection error should pass through")
	}
	p := Profile{Capabilities: []Capability{{Name: "publish", State: "unchecked"}, {Name: "sites", State: "denied", Detail: "The key may not use /org/x/sites"}}}
	if p.Require("publish", "Publishing") != nil || p.Require("missing", "x") != nil {
		t.Fatal("unchecked or unknown capabilities refused")
	}
	if err := p.Require("sites", "Reading sites"); err == nil || !strings.Contains(err.Error(), "Organization → API Keys") {
		t.Fatalf("%v", err)
	}
}

func TestAPIBase(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.example.com":         "https://api.example.com/v1",
		"https://api.example.com/v1/":     "https://api.example.com/v1",
		" https://api.pangolin.net/v1 ":   "https://api.pangolin.net/v1",
		"https://example.com/pangolin":    "https://example.com/pangolin/v1",
		"https://example.com/pangolin/v1": "https://example.com/pangolin/v1",
	} {
		if got, err := apiBase(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"http://api.example.com", "https://user:pw@api.example.com", "https://api.example.com/v1?x=1", "api.example.com"} {
		if _, err := apiBase(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
