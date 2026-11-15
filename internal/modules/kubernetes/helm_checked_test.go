package kubernetes

import (
	buf "bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstalledManifest checks the part of a checked render Helm is handed
// to install (security record 17, H-8): hooks and crds/ CRDs are Helm's to
// handle, everything else is kept as rendered.
func TestInstalledManifest(t *testing.T) {
	render := `---
# Source: app/crds/widgets.yaml
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: widgets.example.com
---
# Source: app/templates/crds/gadgets.yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: gadgets
---
# Source: app/templates/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
---
# Source: app/templates/migrate.yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: migrate
  annotations:
    "helm.sh/hook": pre-upgrade
`
	out, hooks := installedManifest(render)
	if !hooks {
		t.Fatal("hook not seen")
	}
	if strings.Contains(out, "widgets.example.com") || strings.Contains(out, "migrate") {
		t.Fatalf("hook or crds/ CRD kept:\n%s", out)
	}
	if !strings.Contains(out, "name: web") || !strings.Contains(out, "name: gadgets") || strings.Count(out, "---\n") != 2 {
		t.Fatalf("resources lost:\n%s", out)
	}
	if _, hooks := installedManifest("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a}\n"); hooks {
		t.Fatal("no hooks expected")
	}
}

// TestPostRender checks that the post-renderer hands Helm the checked
// manifest, whatever Helm rendered itself.
func TestPostRender(t *testing.T) {
	checked := filepath.Join(t.TempDir(), "checked.yaml")
	os.WriteFile(checked, []byte("---\nkind: ConfigMap\n"), 0o600)
	var out buf.Buffer
	if code := PostRender([]string{checked}, strings.NewReader("---\nkind: ClusterRoleBinding\n"), &out); code != 0 || out.String() != "---\nkind: ConfigMap\n" {
		t.Fatalf("post-render %d %q", code, out.String())
	}
	if code := PostRender([]string{filepath.Join(t.TempDir(), "missing")}, strings.NewReader(""), &out); code == 0 {
		t.Fatal("missing manifest accepted")
	}
	if code := PostRender(nil, strings.NewReader(""), &out); code == 0 {
		t.Fatal("no arguments accepted")
	}
}
