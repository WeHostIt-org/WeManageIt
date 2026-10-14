package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/modules/kubernetes/kubefake"
)

// TestKubernetesPolicies covers Pod Security levels and their evaluation,
// the admission rules on WeManageIt's own writes, policy definitions on
// both engines with reconciling (drift, disabling, removal), and
// installing and removing Gatekeeper.
func TestKubernetesPolicies(t *testing.T) {
	f := newInfraFixture(t, "kubepolicy", nil)
	k := newKubeAPI(f)
	k.PutJSON(
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"root","namespace":"shop"},"spec":{"containers":[{"name":"app","image":"nginx:1.27","securityContext":{"privileged":true}}]},"status":{"phase":"Running"}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"plain","namespace":"shop"},"spec":{"containers":[{"name":"app","image":"nginx:1.27"}]},"status":{"phase":"Running"}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"tight","namespace":"shop"},"spec":{"securityContext":{"runAsNonRoot":true,"seccompProfile":{"type":"RuntimeDefault"}},"containers":[{"name":"app","image":"nginx:1.27","securityContext":{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]}}}]},"status":{"phase":"Running"}}`,
	)
	cluster := f.addCluster("policy", k)
	base := "/api/environments/" + cluster + "/kubernetes"

	// Pod Security: which running pods each level refuses.
	var view struct {
		Namespaces []struct {
			Name                       string
			Pods, Baseline, Restricted int
			Enforce                    string
			Findings                   []struct {
				Pod, Level string
				Issues     []string
			}
		}
	}
	f.decode(f.call(f.admin, "GET", base+"/podsecurity", nil, 200), &view)
	found := false
	for _, n := range view.Namespaces {
		if n.Name == "shop" {
			found = true
			if n.Pods != 3 || n.Baseline != 1 || n.Restricted != 2 || len(n.Findings) != 2 || !strings.Contains(strings.Join(n.Findings[0].Issues, ";")+strings.Join(n.Findings[1].Issues, ";"), "privileged") {
				t.Fatalf("shop pod security %+v", n)
			}
		}
	}
	if !found {
		t.Fatal("shop missing")
	}
	f.call(f.admin, "PUT", base+"/namespaces/shop/podsecurity", map[string]string{"enforce": "strict"}, 400)
	f.call(f.admin, "PUT", base+"/namespaces/shop/podsecurity", map[string]string{"enforce": "restricted", "warn": "restricted"}, 200)
	ns := k.Get("v1", "Namespace", "", "shop")
	if l, _ := ns["metadata"].(map[string]any)["labels"].(map[string]any); l["pod-security.kubernetes.io/enforce"] != "restricted" || l["pod-security.kubernetes.io/enforce-version"] != "latest" {
		t.Fatalf("namespace labels %v", ns["metadata"])
	}

	// WeManageIt refuses workloads that break the enforced level, with
	// the reason, instead of letting their pods fail later.
	deploy := func(ns, image, extra string) string {
		return "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\n  namespace: " + ns + "\nspec:\n  selector:\n    matchLabels: {app: web}\n  template:\n    metadata:\n      labels: {app: web}\n    spec:\n      containers:\n      - name: web\n        image: " + image + "\n" + extra
	}
	limits := "        resources:\n          limits: {cpu: 500m, memory: 256Mi}\n"
	body := string(f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": deploy("shop", "nginx:1.27", ""), "dryRun": true}, 409))
	if !strings.Contains(body, "restricted Pod Security level of namespace shop") || !strings.Contains(body, "allowPrivilegeEscalation") {
		t.Fatalf("pod security refusal: %s", body)
	}

	// Admission rules.
	var acc struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &acc)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"registries": []string{"bad registry"}, "version": acc.Settings.Version}, 400)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"podSecurity": "baseline", "requireLimits": true, "blockLatest": true, "registries": []string{"ghcr.io/acme"}, "version": acc.Settings.Version}, 200)
	for image, want := range map[string]string{"ghcr.io/acme/web": "version tag", "ghcr.io/acme/web:latest": "version tag", "nginx:1.27": "allowed registry", "ghcr.io/other/web:1.0": "allowed registry"} {
		if body := string(f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": deploy("default", image, limits), "dryRun": true}, 409)); !strings.Contains(body, want) {
			t.Fatalf("%s: %s", image, body)
		}
	}
	if body := string(f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": deploy("default", "ghcr.io/acme/web:1.0", ""), "dryRun": true}, 409)); !strings.Contains(body, "limits") {
		t.Fatalf("limits: %s", body)
	}
	f.call(f.admin, "POST", base+"/apply", map[string]any{"yaml": deploy("default", "ghcr.io/acme/web@sha256:"+strings.Repeat("a", 64), limits), "dryRun": true}, 200)
	// New namespaces get the default level.
	f.call(f.admin, "POST", base+"/namespaces", map[string]any{"name": "team"}, 200)
	if l := k.Get("v1", "Namespace", "", "team")["metadata"].(map[string]any)["labels"].(map[string]any); l["pod-security.kubernetes.io/enforce"] != "baseline" {
		t.Fatalf("default level %v", l)
	}

	// Policy definitions on Kubernetes admission policies.
	type policy struct {
		ID, Name, State, Message string
		Violations               *int
	}
	var list struct {
		Policies []policy
		Engines  map[string]struct {
			Available bool
			Reason    string
		}
	}
	f.decode(f.call(f.admin, "GET", base+"/policies", nil, 200), &list)
	if !list.Engines["vap"].Available || list.Engines["gatekeeper"].Available {
		t.Fatalf("engines %+v", list.Engines)
	}
	viewer := f.user("policy-viewer", "viewer")
	f.call(viewer, "POST", base+"/policies", map[string]any{"name": "limits", "template": "require-limits", "engine": "vap"}, 403)
	var preview struct{ YAML string }
	f.decode(f.call(f.admin, "POST", base+"/policies", map[string]any{"name": "registries", "template": "allowed-registries", "engine": "vap", "params": map[string][]string{"registries": {"ghcr.io/acme", " "}}, "dryRun": true}, 200), &preview)
	if !strings.Contains(preview.YAML, "'ghcr.io/acme'") || !strings.Contains(preview.YAML, "ValidatingAdmissionPolicyBinding") {
		t.Fatalf("preview %s", preview.YAML)
	}
	f.call(f.admin, "POST", base+"/policies", map[string]any{"name": "registries", "template": "allowed-registries", "engine": "vap", "params": map[string][]string{"registries": {}}}, 400)
	f.call(f.admin, "POST", base+"/policies", map[string]any{"name": "odd", "template": "custom", "engine": "vap", "custom": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n"}, 400)
	f.call(f.admin, "POST", base+"/policies", map[string]any{"name": "gk", "template": "no-latest", "engine": "gatekeeper"}, 409)
	var p policy
	f.decode(f.call(f.admin, "POST", base+"/policies", map[string]any{"name": "limits", "template": "require-limits", "engine": "vap", "action": "warn", "namespaces": []string{"shop"}}, 200), &p)
	if p.State != "applied" {
		t.Fatalf("policy %+v", p)
	}
	vap := k.Get("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy", "", "wemanageit-limits")
	binding := k.Get("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding", "", "wemanageit-limits")
	if vap == nil || binding == nil || !strings.Contains(toJSON(binding), `"Warn"`) || !strings.Contains(toJSON(binding), `"shop"`) {
		t.Fatalf("vap %v binding %v", vap, binding)
	}
	f.call(f.admin, "POST", base+"/policies", map[string]any{"name": "limits", "template": "no-latest", "engine": "vap"}, 409)

	// Changed in the cluster: restored on the next check.
	spec := vap["spec"].(map[string]any)
	spec["validations"] = []any{map[string]any{"expression": "true", "message": "anything goes"}}
	k.Put(vap)
	f.decode(f.call(f.admin, "POST", base+"/policies/reconcile", nil, 200), &list)
	if !strings.Contains(list.Policies[0].Message, "Changed in the cluster") || strings.Contains(toJSON(k.Get("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy", "", "wemanageit-limits")), "anything goes") {
		t.Fatalf("drift not restored: %+v", list.Policies)
	}
	// Switched off: removed from the cluster, kept in WeManageIt.
	f.decode(f.call(f.admin, "PUT", base+"/policies/"+p.ID, map[string]any{"template": "require-limits", "engine": "vap", "enabled": false}, 200), &p)
	if p.State != "disabled" || k.Get("admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicy", "", "wemanageit-limits") != nil {
		t.Fatalf("disabled policy still applied: %+v", p)
	}
	f.call(f.admin, "DELETE", base+"/policies/"+p.ID, nil, 200)

	// Gatekeeper from its release manifest, checked against the checksum.
	manifest := `apiVersion: v1
kind: Namespace
metadata:
  name: gatekeeper-system
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: constrainttemplates.templates.gatekeeper.sh
spec:
  group: templates.gatekeeper.sh
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: gatekeeper-controller-manager
  namespace: gatekeeper-system
spec:
  replicas: 3
  template:
    spec:
      containers:
      - name: manager
        image: openpolicyagent/gatekeeper:v3.22.2
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: gatekeeper-audit
  namespace: gatekeeper-system
spec:
  replicas: 1
  template:
    spec:
      containers:
      - name: manager
        image: openpolicyagent/gatekeeper:v3.22.2
`
	release := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(manifest)) }))
	defer release.Close()
	f.app.Kubernetes.GatekeeperURL, f.app.Kubernetes.GatekeeperSHA256 = release.URL, strings.Repeat("0", 64)
	f.call(f.admin, "POST", base+"/gatekeeper", nil, 502)
	if k.Get("v1", "Namespace", "", "gatekeeper-system") != nil {
		t.Fatal("unverified manifest applied")
	}
	sum := sha256.Sum256([]byte(manifest))
	f.app.Kubernetes.GatekeeperSHA256 = hex.EncodeToString(sum[:])
	var gk struct {
		Managed bool
		Version string
	}
	f.decode(f.call(f.admin, "POST", base+"/gatekeeper", nil, 200), &gk)
	if !gk.Managed || gk.Version != "v3.22.2" || k.Get("apps/v1", "Deployment", "gatekeeper-system", "gatekeeper-audit") == nil {
		t.Fatalf("gatekeeper %+v", gk)
	}
	// Gatekeeper serves its kinds once running.
	k.AddResource(kubefake.Resource{Group: "templates.gatekeeper.sh", Version: "v1", Name: "constrainttemplates", Kind: "ConstraintTemplate"})
	f.decode(f.call(f.admin, "POST", base+"/policies", map[string]any{"name": "pinned", "template": "no-latest", "engine": "gatekeeper", "action": "audit"}, 200), &p)
	if p.State != "waiting" || k.Get("templates.gatekeeper.sh/v1", "ConstraintTemplate", "", "wminolatest") == nil {
		t.Fatalf("gatekeeper policy before its kind exists: %+v", p)
	}
	k.AddResource(kubefake.Resource{Group: "constraints.gatekeeper.sh", Version: "v1beta1", Name: "wminolatest", Kind: "WmiNoLatest"})
	f.decode(f.call(f.admin, "POST", base+"/policies/reconcile", nil, 200), &list)
	constraint := k.Get("constraints.gatekeeper.sh/v1beta1", "WmiNoLatest", "", "pinned")
	if list.Policies[0].State != "applied" || constraint == nil || !strings.Contains(toJSON(constraint), `"dryrun"`) {
		t.Fatalf("constraint %+v %v", list.Policies, constraint)
	}
	constraint["status"] = map[string]any{"totalViolations": 2}
	k.Put(constraint)
	f.decode(f.call(f.admin, "POST", base+"/policies/reconcile", nil, 200), &list)
	if v := list.Policies[0].Violations; v == nil || *v != 2 {
		t.Fatalf("violations %+v", list.Policies[0])
	}
	f.call(f.admin, "DELETE", base+"/gatekeeper", nil, 409)
	f.call(f.admin, "DELETE", base+"/policies/"+list.Policies[0].ID, nil, 200)
	if k.Get("templates.gatekeeper.sh/v1", "ConstraintTemplate", "", "wminolatest") != nil || k.Get("constraints.gatekeeper.sh/v1beta1", "WmiNoLatest", "", "pinned") != nil {
		t.Fatal("removed policy left objects behind")
	}
	f.call(f.admin, "DELETE", base+"/gatekeeper", nil, 200)
	if k.Get("apps/v1", "Deployment", "gatekeeper-system", "gatekeeper-audit") != nil {
		t.Fatal("gatekeeper left behind")
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
