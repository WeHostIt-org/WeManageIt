package flows

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/platform/tenant"
)

// TestTenantNodes: a node type works in a tenant only when it is on the
// list, and what a listed node cannot do there is refused.
func TestTenantNodes(t *testing.T) {
	in := tenant.With(context.Background(), 7)
	for name := range nodeTypes {
		g := &Graph{Nodes: []Node{{ID: "a", Name: "A", Type: name, Parameters: map[string]any{"auth": "none"}}}}
		if err := checkTenantGraph(in, g); (err == nil) != tenantNodes[name] {
			t.Errorf("%s: %v", name, err)
		}
		if err := checkTenantGraph(context.Background(), g); err != nil {
			t.Errorf("%s on the platform: %v", name, err)
		}
	}
	for name := range tenantNodes {
		if nodeTypes[name] == nil {
			t.Errorf("%s does not exist", name)
		}
	}
	if err := checkTenantGraph(in, &Graph{Nodes: []Node{{Type: "some.new.node"}}}); err == nil {
		t.Error("an unknown node was taken")
	}
	for why, n := range map[string]Node{
		"another language": {Type: "core.code", Parameters: map[string]any{"mode": "python"}},
		"a credential":     {Type: "core.http", Parameters: map[string]any{"authentication": "credential"}},
		"a file":           {Type: "core.http", Parameters: map[string]any{"bodyType": "multipart"}},
		"a route token":    {Type: "trigger.webhook", Parameters: map[string]any{"auth": "token"}},
	} {
		if err := checkTenantGraph(in, &Graph{Nodes: []Node{n}}); err == nil {
			t.Errorf("%s was taken", why)
		}
	}
}

func headerNode(rawURL, header string) *Node {
	return &Node{ID: "h", Name: "H", Type: "core.http", Parameters: map[string]any{"url": rawURL,
		"headers": []any{map[string]any{"name": "Authorization", "value": header}}}}
}

// TestTenantSecretHeaders: a Secret goes only to the host the editor wrote
// out, over https, and never along with a redirect to another.
func TestTenantSecretHeaders(t *testing.T) {
	for _, bad := range [][2]string{
		{"http://api.example.com/", "Bearer ${secret:KEY}"},
		{"https://{{ $json.host }}/", "Bearer ${secret:KEY}"},
		{"https://api.example.com.{{ $json.x }}/", "Bearer ${secret:KEY}"},
		{"https://api.example.com@evil.example/", "Bearer ${secret:KEY}"},
		{"{{ $json.url }}", "${secret:KEY}"},
		{"https://api.example.com/", "{{ $json.a }} ${secret:KEY}"},
	} {
		if checkSecretHeaders(headerNode(bad[0], bad[1])) == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	got, elsewhere := "", false
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere = true }))
	defer other.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, other.URL, http.StatusFound)
			return
		}
		got = r.Header.Get("Authorization")
	}))
	defer srv.Close()
	m := &Module{Tenants: TenantGate{Secret: func(_ context.Context, id tenant.ID, name string) (string, error) {
		if id != 7 || name != "KEY" {
			t.Errorf("asked for %s of %v", name, id)
		}
		return "s3cret-value", nil
	}}}
	in := tenant.With(context.Background(), 7)
	send := func(node *Node, to string) error {
		c := &NodeCall{r: &graphRun{m: m, store: &graphStore{}}, Node: node}
		u, _ := url.Parse(to)
		req := (&http.Request{Method: "GET", URL: u, Header: http.Header{}}).WithContext(in)
		client, err := c.withSecretHeaders(in, srv.Client(), req)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	node := headerNode(srv.URL+"/{{ $json.path }}", "Bearer ${secret:KEY}")
	if err := send(node, srv.URL+"/here"); err != nil || got != "Bearer s3cret-value" {
		t.Fatalf("%v, sent %q", err, got)
	}
	if err := send(node, srv.URL+"/away"); err == nil || !strings.Contains(err.Error(), "another host") || elsewhere {
		t.Errorf("redirect: %v, followed %v", err, elsewhere)
	}
	if err := send(node, other.URL); err == nil || elsewhere {
		t.Errorf("another host: %v", err)
	}
}
