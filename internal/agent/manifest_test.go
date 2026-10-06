package agent

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestKubernetesManifest keeps the shipped manifest read-only and consistent
// with the agent's flags.
func TestKubernetesManifest(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/kubernetes-agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]map[string]any{}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var doc map[string]any
		if err := decoder.Decode(&doc); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		kinds[doc["kind"].(string)] = doc
	}
	for _, k := range []string{"Namespace", "Secret", "ServiceAccount", "ClusterRole", "ClusterRoleBinding", "PersistentVolumeClaim", "Deployment"} {
		if kinds[k] == nil {
			t.Fatalf("manifest lacks %s", k)
		}
	}
	for _, rule := range kinds["ClusterRole"]["rules"].([]any) {
		for _, verb := range rule.(map[string]any)["verbs"].([]any) {
			if !slices.Contains([]string{"get", "list", "watch"}, verb.(string)) {
				t.Fatalf("ClusterRole grants %s", verb)
			}
		}
	}
	pod := kinds["Deployment"]["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	container := pod["containers"].([]any)[0].(map[string]any)
	var args []string
	for _, a := range container["args"].([]any) {
		args = append(args, a.(string))
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-kubernetes", "-core=https://", "-identity=/var/lib/wemanageit-agent/", "-key-file=/etc/wemanageit/enrollment.key"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("agent args %q lack %s", joined, want)
		}
	}
	if pod["serviceAccountName"] != "wemanageit-agent" || container["securityContext"].(map[string]any)["readOnlyRootFilesystem"] != true {
		t.Fatal("pod security settings missing")
	}
}
