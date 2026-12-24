package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// maxPages bounds the pages of 500 objects read of one kind.
const maxPages = 100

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

// running adds the kinds that run something without a governed kind.
var running = append(append([]struct{ kind, path string }{}, governed...),
	struct{ kind, path string }{"Job", "/apis/batch/v1/jobs"},
	struct{ kind, path string }{"Pod", "/api/v1/pods"})

// madeByWorkload are the owners whose pods and Jobs are not listed again.
var madeByWorkload = map[string]bool{"ReplicaSet": true, "ReplicationController": true, "StatefulSet": true, "DaemonSet": true, "Job": true, "CronJob": true, "Node": true}

// Running lists what a cluster runs now: Objects, and the Jobs and Pods
// that no other workload made and that have not finished.
func (m *Module) Running(ctx context.Context, environmentID string) ([]map[string]any, error) {
	return m.list(ctx, environmentID, running)
}

// ownWork reports a Job or Pod that stands for itself and still runs.
func ownWork(o map[string]any) bool {
	meta, _ := o["metadata"].(map[string]any)
	owners, _ := meta["ownerReferences"].([]any)
	for _, raw := range owners {
		owner, _ := raw.(map[string]any)
		if kind, _ := owner["kind"].(string); madeByWorkload[kind] {
			return false
		}
	}
	status, _ := o["status"].(map[string]any)
	if phase, _ := status["phase"].(string); phase == "Succeeded" || phase == "Failed" {
		return false
	}
	conditions, _ := status["conditions"].([]any)
	for _, raw := range conditions {
		c, _ := raw.(map[string]any)
		if kind, _ := c["type"].(string); (kind == "Complete" || kind == "Failed") && c["status"] == "True" {
			return false
		}
	}
	return true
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
		api := strings.TrimPrefix(strings.TrimPrefix(g.path, "/apis/"), "/api/")
		api = api[:strings.LastIndex(api, "/")]
		// Large clusters answer in pages.
		for page, next := 0, ""; page == 0 || next != ""; page++ {
			if page == maxPages {
				return nil, fmt.Errorf("%s has too many objects of kind %s", e.Name, g.kind)
			}
			var list struct {
				Metadata struct {
					Continue string `json:"continue"`
				} `json:"metadata"`
				Items []map[string]any `json:"items"`
			}
			path := g.path + "?limit=500"
			if next != "" {
				path += "&continue=" + url.QueryEscape(next)
			}
			if _, err = m.get(ctx, e, c, path, &list); err != nil {
				// Credentials scoped to namespaces may not list nodes, and old
				// clusters lack networking/v1: the inventory does without them.
				if g.kind == "Node" || g.kind == "Ingress" {
					break
				}
				return nil, err
			}
			next = list.Metadata.Continue
			for _, item := range list.Items {
				meta, _ := item["metadata"].(map[string]any)
				if ns, _ := meta["namespace"].(string); strings.HasPrefix(ns, "kube-") {
					continue
				}
				if (g.kind == "Job" || g.kind == "Pod") && !ownWork(item) {
					continue
				}
				item["kind"], item["apiVersion"] = g.kind, api
				out = append(out, item)
			}
		}
	}
	return out, nil
}
