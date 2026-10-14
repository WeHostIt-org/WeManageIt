package kubernetes

import (
	"strings"
	"testing"
)

func TestGitOnly(t *testing.T) {
	user := Access{Grants: []Grant{{Role: "user", Namespaces: []string{}}}, Settings: ClusterSettings{CodeOnly: CodeOnly{Enabled: true, Namespaces: []string{"shop"}}}}
	admin := user
	admin.Admin = true
	for _, via := range []string{"form", "editor", "url", "helm", "template", "custom", "kubectl"} {
		if err := user.gitOnly(via, "shop"); err == nil || !strings.Contains(err.Error(), "Namespace shop deploys from Git only") {
			t.Fatalf("%s in shop: %v", via, err)
		}
		if err := user.gitOnly(via, "other"); err != nil {
			t.Fatalf("%s outside the namespaces: %v", via, err)
		}
		if err := admin.gitOnly(via, "shop"); err != nil {
			t.Fatalf("administrator held: %v", err)
		}
	}
	admin.Settings.CodeOnly.Admins = true
	if admin.gitOnly("form", "shop") == nil {
		t.Fatal("administrators not held when asked")
	}
	user.Settings.CodeOnly = CodeOnly{Enabled: true, Editor: true, URLs: true, Templates: true}
	for via, allowed := range map[string]bool{"editor": true, "url": true, "custom": true, "template": false, "form": false, "helm": false} {
		if err := user.gitOnly(via, "anywhere"); (err == nil) != allowed {
			t.Fatalf("%s: %v", via, err)
		}
	}
	if err := user.gitOnly("template", "x"); !strings.Contains(err.Error(), "own templates") {
		t.Fatalf("template words: %v", err)
	}
	if err := user.gitOnly("form", ""); err == nil || !strings.Contains(err.Error(), "This cluster") {
		t.Fatalf("cluster-scoped: %v", err)
	}
	for path, gated := range map[string]bool{
		"/apis/apps/v1/namespaces/shop/deployments":              true,
		"/api/v1/namespaces/shop/services/web":                   true,
		"/api/v1/namespaces/shop/configmaps/site":                false,
		"/api/v1/namespaces/shop/secrets":                        false,
		"/apis/apps/v1/namespaces/shop/deployments/web/scale":    false,
		"/api/v1/namespaces/shop/pods/web-1/exec":                false,
		"/apis/authorization.k8s.io/v1/selfsubjectaccessreviews": false,
		"/apis/rbac.authorization.k8s.io/v1/clusterroles":        true,
	} {
		if gitOnlyPath("PATCH", path) != gated {
			t.Fatalf("%s gated %v", path, !gated)
		}
	}
	if gitOnlyPath("DELETE", "/apis/apps/v1/namespaces/shop/deployments/web") {
		t.Fatal("deletes are allowed")
	}
}
