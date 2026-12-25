package kubernetes

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestImagesOfWrites: every way to name an image in a write is seen.
func TestImagesOfWrites(t *testing.T) {
	for name, x := range map[string]struct{ body, want string }{
		"deployment":     {"kind: Deployment\nspec: {template: {spec: {initContainers: [{image: a}], containers: [{image: b}, {image: b}, {image: c}]}}}", "b c a"},
		"cron job":       {"kind: CronJob\nspec: {jobTemplate: {spec: {template: {spec: {containers: [{image: a}]}}}}}", "a"},
		"set image":      {`{"spec":{"template":{"spec":{"containers":[{"name":"web","image":"a"}]}}}}`, "a"},
		"debug":          {`{"spec":{"ephemeralContainers":[{"name":"d","image":"a"}]}}`, "a"},
		"json patch":     {`[{"op":"replace","path":"/spec/template/spec/containers/0/image","value":"a"}]`, "a"},
		"json container": {`[{"op":"add","path":"/spec/template/spec/containers/-","value":{"name":"x","image":"a"}}]`, "a"},
		"json list":      {`[{"op":"replace","path":"/spec/template/spec/initContainers","value":[{"image":"a"}]}]`, "a"},
		"json template":  {`[{"op":"replace","path":"/spec/template","value":{"spec":{"containers":[{"image":"a"}]}}}]`, "a"},
		"scale":          {`{"spec":{"replicas":2}}`, ""},
		"config map":     {"kind: ConfigMap\ndata: {image: a}", ""},
	} {
		var v any
		if err := yaml.Unmarshal([]byte(x.body), &v); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(images(normalize(v)), " "); got != x.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// TestProxyPatchAdmission: kubectl set image cannot go around the rules.
func TestProxyPatchAdmission(t *testing.T) {
	var asked []string
	m := &Module{AdmitImages: func(_ context.Context, _, subject string, images []string) error {
		asked = append(asked, subject)
		if slices.Contains(images, "registry.example.com/team/web:1") {
			return errors.New("Blocked by the supply chain rules")
		}
		return nil
	}}
	path := "/apis/apps/v1/namespaces/shop/deployments/web"
	patch := func(contentType, body string) error {
		r := httptest.NewRequest(http.MethodPatch, path, nil)
		r.Header.Set("Content-Type", contentType)
		return m.checkBody(context.Background(), "e1", Access{}, r, path, []byte(body))
	}
	if patch("application/strategic-merge-patch+json", `{"spec":{"template":{"spec":{"containers":[{"name":"web","image":"registry.example.com/team/web:1"}]}}}}`) == nil {
		t.Error("a strategic merge patch went around the rules")
	}
	if patch("application/json-patch+json", `[{"op":"replace","path":"/spec/template/spec/containers/0/image","value":"registry.example.com/team/web:1"}]`) == nil {
		t.Error("a JSON patch went around the rules")
	}
	if patch("application/vnd.kubernetes.protobuf", "k8s") == nil {
		t.Error("a patch nobody can read was let through")
	}
	if len(asked) != 2 || asked[0] != "shop/deployments/web" {
		t.Errorf("asked %v", asked)
	}
	if err := patch("application/merge-patch+json", `{"spec":{"replicas":2}}`); err != nil || len(asked) != 2 {
		t.Errorf("a scale: %v %v", err, asked)
	}
	if err := m.admitImages(context.Background(), "e1", []map[string]any{{"kind": "Pod", "metadata": map[string]any{"name": "x", "namespace": "shop"}, "spec": map[string]any{"containers": []any{map[string]any{"image": "registry.example.com/team/web:1"}}}}}); err == nil || asked[2] != "shop/pod/x" {
		t.Errorf("an applied object went around the rules: %v", asked)
	}
}
