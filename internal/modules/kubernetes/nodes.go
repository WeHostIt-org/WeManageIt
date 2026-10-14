package kubernetes

import (
	"net/http"
	"net/url"
	"strings"

	"wemanageit/internal/platform"
)

// Node operations, the same on every platform: cordon stops new pods
// being scheduled on a node, uncordon allows them again, and drain cordons
// the node and evicts its pods through the Eviction API, so
// PodDisruptionBudgets are respected. DaemonSet pods and static (mirror)
// pods stay, as kubectl drain leaves them.

// DrainResult is what a drain did.
type DrainResult struct {
	Evicted []string     `json:"evicted"`
	Blocked []PodProblem `json:"blocked"`
	Skipped []PodProblem `json:"skipped"`
}

type PodProblem struct {
	Pod    string `json:"pod"`
	Reason string `json:"reason"`
}

func (m *Module) nodeAction(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	node, action := r.PathValue("node"), r.PathValue("action")
	if !dnsName.MatchString(node) || action != "cordon" && action != "uncordon" && action != "drain" {
		platform.Error(w, 400, "Cordon, uncordon or drain a node")
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	if strings.HasPrefix(e.Endpoint, "agent://") {
		platform.Error(w, 400, "Clusters connected through an agent are read-only")
		return
	}
	ctx := r.Context()
	patch := map[string]any{"spec": map[string]any{"unschedulable": action != "uncordon"}}
	if err := m.request(ctx, e, c, "PATCH", "/api/v1/nodes/"+node, "application/merge-patch+json", patch, nil); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if action != "drain" {
		m.auditDetails(r, "kubernetes.node."+action, e.ID, map[string]any{"node": node})
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	var pods struct {
		Items []map[string]any `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1/pods?fieldSelector="+url.QueryEscape("spec.nodeName="+node), &pods); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out := DrainResult{Evicted: []string{}, Blocked: []PodProblem{}, Skipped: []PodProblem{}}
	for _, p := range pods.Items {
		md := obj(p["metadata"])
		ns, name := str(md["namespace"]), str(md["name"])
		id := ns + "/" + name
		if str(obj(p["spec"])["nodeName"]) != node {
			continue
		}
		if phase := str(obj(p["status"])["phase"]); phase == "Succeeded" || phase == "Failed" {
			continue
		}
		if obj(md["annotations"])["kubernetes.io/config.mirror"] != nil {
			out.Skipped = append(out.Skipped, PodProblem{id, "static pod, managed by the node"})
			continue
		}
		daemon := false
		for _, o := range list(md["ownerReferences"]) {
			if str(obj(o)["kind"]) == "DaemonSet" {
				daemon = true
			}
		}
		if daemon {
			out.Skipped = append(out.Skipped, PodProblem{id, "DaemonSet pod, runs on every node"})
			continue
		}
		eviction := map[string]any{"apiVersion": "policy/v1", "kind": "Eviction", "metadata": map[string]any{"name": name, "namespace": ns}}
		if err := m.request(ctx, e, c, "POST", "/api/v1/namespaces/"+ns+"/pods/"+name+"/eviction", "", eviction, nil); err != nil {
			reason := err.Error()
			if strings.Contains(reason, "429") || strings.Contains(strings.ToLower(reason), "disruption budget") {
				reason = "a PodDisruptionBudget allows no more disruption now; drain again later"
			}
			out.Blocked = append(out.Blocked, PodProblem{id, reason})
			continue
		}
		out.Evicted = append(out.Evicted, id)
	}
	m.auditDetails(r, "kubernetes.node.drain", e.ID, map[string]any{"node": node, "evicted": len(out.Evicted), "blocked": len(out.Blocked)})
	platform.JSON(w, 200, out)
}
