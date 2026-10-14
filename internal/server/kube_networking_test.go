package server

import (
	"strings"
	"testing"
)

// TestKubernetesNetworking covers Services and Ingresses from forms and
// the cluster's networking rules: allowed ingress classes, per-namespace
// availability, administrator-only Ingress and blocked load balancers.
func TestKubernetesNetworking(t *testing.T) {
	f := newInfraFixture(t, "kubenet", nil)
	k := newKubeAPI(f)
	k.PutJSON(
		`{"apiVersion":"networking.k8s.io/v1","kind":"IngressClass","metadata":{"name":"nginx","annotations":{"ingressclass.kubernetes.io/is-default-class":"true"}},"spec":{"controller":"k8s.io/ingress-nginx"}}`,
		`{"apiVersion":"networking.k8s.io/v1","kind":"IngressClass","metadata":{"name":"traefik"},"spec":{"controller":"traefik.io/ingress-controller"}}`,
		`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"internal"}}`,
	)
	cluster := f.addCluster("net", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	dev := f.user("net-dev", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "net-dev" {
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop", "internal"}}, 200)
		}
	}

	// Services: validation, creation, the form round trip and changes.
	svc := map[string]any{"name": "web", "type": "ClusterIP", "selector": map[string]string{"app": "web"}, "ports": []map[string]any{{"name": "http", "port": 80, "targetPort": "8080"}, {"name": "metrics", "port": 9090, "targetPort": "metrics"}}}
	f.call(dev, "POST", base+"/namespaces/shop/services", map[string]any{"name": "web", "ports": []map[string]any{{"port": 70000}}}, 400)
	f.call(dev, "POST", base+"/namespaces/shop/services", map[string]any{"name": "web", "ports": []map[string]any{{"port": 80}, {"port": 81}}}, 400)
	f.call(dev, "POST", base+"/namespaces/shop/services", map[string]any{"name": "web", "type": "ClusterIP", "ports": []map[string]any{{"port": 80, "nodePort": 30080}}}, 400)
	f.call(dev, "POST", base+"/namespaces/default/services", svc, 403)
	f.call(dev, "POST", base+"/namespaces/shop/services", svc, 200)
	f.call(dev, "POST", base+"/namespaces/shop/services", svc, 409)
	got := k.Get("v1", "Service", "shop", "web")["spec"].(map[string]any)
	ports := got["ports"].([]any)
	if ports[0].(map[string]any)["targetPort"].(float64) != 8080 || ports[1].(map[string]any)["targetPort"] != "metrics" || got["selector"].(map[string]any)["app"] != "web" {
		t.Fatalf("service %+v", got)
	}
	var form struct {
		Service struct {
			Type  string
			Ports []struct {
				Name, TargetPort string
				Port             int
			}
		}
	}
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/services/web", nil, 200), &form)
	if form.Service.Type != "ClusterIP" || len(form.Service.Ports) != 2 || form.Service.Ports[0].TargetPort != "8080" {
		t.Fatalf("form %+v", form)
	}
	svc["type"] = "NodePort"
	svc["ports"] = []map[string]any{{"name": "http", "port": 80, "targetPort": "8080", "nodePort": 30080}}
	f.call(dev, "PUT", base+"/namespaces/shop/services/web", svc, 200)
	f.call(dev, "PUT", base+"/namespaces/shop/services/missing", svc, 404)
	f.call(dev, "POST", base+"/namespaces/shop/services", map[string]any{"name": "db", "type": "ExternalName", "externalName": "db.example.com"}, 200)

	// Ingress: routes and TLS, with the cluster default class.
	ing := map[string]any{"name": "web", "rules": []map[string]any{{"host": "shop.example.com", "path": "/", "service": "web", "port": "80"}, {"host": "shop.example.com", "path": "/api", "service": "api", "port": "http"}},
		"tls": []map[string]any{{"hosts": []string{"shop.example.com"}, "secret": "shop-tls"}}}
	f.call(dev, "POST", base+"/namespaces/shop/ingresses", map[string]any{"name": "web", "rules": []map[string]any{{"host": "bad host", "service": "web", "port": "80"}}}, 400)
	f.call(dev, "POST", base+"/namespaces/shop/ingresses", ing, 200)
	rules := k.Get("networking.k8s.io/v1", "Ingress", "shop", "web")["spec"].(map[string]any)["rules"].([]any)
	if len(rules) != 1 || len(rules[0].(map[string]any)["http"].(map[string]any)["paths"].([]any)) != 2 {
		t.Fatalf("rules %+v", rules)
	}
	var iform struct {
		Ingress struct {
			Rules []struct{ Host, Path, Service, Port string }
			TLS   []struct{ Secret string }
		}
	}
	f.decode(f.call(dev, "GET", base+"/namespaces/shop/ingresses/web", nil, 200), &iform)
	if len(iform.Ingress.Rules) != 2 || iform.Ingress.Rules[1].Port != "http" || iform.Ingress.TLS[0].Secret != "shop-tls" {
		t.Fatalf("ingress form %+v", iform)
	}

	// Rules: only traefik, nothing in internal, no load balancers.
	var m struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"ingressClasses": []string{"Bad Class"}, "version": m.Settings.Version}, 400)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"ingressClasses": []string{"traefik"}, "ingressNamespaces": map[string][]string{"internal": {}}, "blockLoadBalancers": true, "version": m.Settings.Version}, 200)
	var classes []struct {
		Name             string
		Default, Allowed bool
	}
	f.decode(f.call(dev, "GET", base+"/ingressclasses", nil, 200), &classes)
	if len(classes) != 2 || !classes[0].Default || classes[0].Allowed || !classes[1].Allowed {
		t.Fatalf("classes %+v", classes)
	}
	if msg := string(f.call(dev, "PUT", base+"/namespaces/shop/ingresses/web", ing, 409)); !strings.Contains(msg, "cluster default class") && !strings.Contains(msg, "nginx") {
		t.Fatal(msg)
	}
	ing["class"] = "traefik"
	f.call(dev, "PUT", base+"/namespaces/shop/ingresses/web", ing, 200)
	if msg := string(f.call(dev, "POST", base+"/namespaces/internal/ingresses", ing, 409)); !strings.Contains(msg, "not available in namespace internal") {
		t.Fatal(msg)
	}
	// The same rules hold for YAML.
	f.call(dev, "POST", base+"/apply", map[string]any{"yaml": "apiVersion: networking.k8s.io/v1\nkind: Ingress\nmetadata: {name: x, namespace: shop}\nspec:\n  ingressClassName: nginx\n  rules: [{host: x.example.com}]\n"}, 409)
	lb := map[string]any{"name": "public", "type": "LoadBalancer", "selector": map[string]string{"app": "web"}, "ports": []map[string]any{{"port": 443}}}
	if msg := string(f.call(dev, "POST", base+"/namespaces/shop/services", lb, 409)); !strings.Contains(msg, "load balancers are not allowed") {
		t.Fatal(msg)
	}
	// Cluster administrators are not bound by load balancer rules.
	f.call(f.admin, "POST", base+"/namespaces/shop/services", lb, 200)

	// Ingress kept to administrators.
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"ingressAdminOnly": true, "version": m.Settings.Version}, 200)
	if msg := string(f.call(dev, "PUT", base+"/namespaces/shop/ingresses/web", ing, 409)); !strings.Contains(msg, "only cluster administrators") {
		t.Fatal(msg)
	}
	f.call(f.admin, "PUT", base+"/namespaces/shop/ingresses/web", ing, 200)
}
