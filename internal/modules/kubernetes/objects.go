package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// governed are the kinds governance policies check in a running cluster:
// workloads (with their pod templates) and Services.
var governed = []struct{ kind, path string }{
	{"Deployment", "/apis/apps/v1/deployments"},
	{"StatefulSet", "/apis/apps/v1/statefulsets"},
	{"DaemonSet", "/apis/apps/v1/daemonsets"},
	{"CronJob", "/apis/batch/v1/cronjobs"},
	{"Service", "/api/v1/services"},
}

// Objects lists a cluster's workloads and Services across namespaces as
// decoded objects with kind and apiVersion set, for policy checks. System
// namespaces (kube-*) are left out.
func (m *Module) Objects(ctx context.Context, environmentID string) ([]map[string]any, error) {
	return m.list(ctx, environmentID, governed)
}

// inventoried adds what the inventory maps to the governed kinds: nodes
// and Ingresses.
var inventoried = append(append([]struct{ kind, path string }{}, governed...),
	struct{ kind, path string }{"Node", "/api/v1/nodes"},
	struct{ kind, path string }{"Ingress", "/apis/networking.k8s.io/v1/ingresses"})

// Inventory lists a cluster's nodes, workloads, Services and Ingresses
// for the inventory (system namespaces left out).
func (m *Module) Inventory(ctx context.Context, environmentID string) ([]map[string]any, error) {
	return m.list(ctx, environmentID, inventoried)
}

func (m *Module) list(ctx context.Context, environmentID string, kinds []struct{ kind, path string }) ([]map[string]any, error) {
	if m.Environments == nil {
		return nil, errors.New("Environments unavailable")
	}
	e, c, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	if e.Kind != "kubernetes" {
		return nil, fmt.Errorf("%s is not a Kubernetes cluster", e.Name)
	}
	out := []map[string]any{}
	for _, g := range kinds {
		var list struct {
			APIVersion string           `json:"apiVersion"`
			Items      []map[string]any `json:"items"`
		}
		if _, err = m.get(ctx, e, c, g.path+"?limit=500", &list); err != nil {
			// Credentials scoped to namespaces may not list nodes, and old
			// clusters lack networking/v1: the inventory does without them.
			if g.kind == "Node" || g.kind == "Ingress" {
				continue
			}
			return nil, err
		}
		api := strings.TrimPrefix(strings.TrimPrefix(g.path, "/apis/"), "/api/")
		api = api[:strings.LastIndex(api, "/")]
		for _, item := range list.Items {
			meta, _ := item["metadata"].(map[string]any)
			if ns, _ := meta["namespace"].(string); strings.HasPrefix(ns, "kube-") {
				continue
			}
			item["kind"], item["apiVersion"] = g.kind, api
			out = append(out, item)
		}
	}
	return out, nil
}
