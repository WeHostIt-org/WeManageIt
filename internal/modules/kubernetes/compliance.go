package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"
)

// ComplianceFacts reads what the compliance module's cluster checks need,
// read-only through the cluster's connection (agent clusters too): RBAC
// bindings and roles, namespaces with their Pod Security labels and
// network policy counts, and workloads with the Pod Security issues of
// their pod templates.
func (m *Module) ComplianceFacts(ctx context.Context, environmentID string) (map[string]any, error) {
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
	type meta struct {
		Name      string            `json:"name"`
		Namespace string            `json:"namespace"`
		Labels    map[string]string `json:"labels"`
	}
	var nsList struct {
		Items []struct {
			Metadata meta `json:"metadata"`
		} `json:"items"`
	}
	if _, err = m.get(ctx, e, c, "/api/v1/namespaces?limit=500", &nsList); err != nil {
		return nil, err
	}
	var netpols struct {
		Items []struct {
			Metadata meta `json:"metadata"`
		} `json:"items"`
	}
	_, _ = m.get(ctx, e, c, "/apis/networking.k8s.io/v1/networkpolicies?limit=1000", &netpols)
	perNS := map[string]int{}
	for _, p := range netpols.Items {
		perNS[p.Metadata.Namespace]++
	}
	namespaces := []any{}
	for _, n := range nsList.Items {
		labels := map[string]any{}
		for k, v := range n.Metadata.Labels {
			labels[k] = v
		}
		system := strings.HasPrefix(n.Metadata.Name, "kube-") || n.Metadata.Name == "wmi-compliance"
		namespaces = append(namespaces, map[string]any{"name": n.Metadata.Name, "labels": labels, "networkPolicies": perNS[n.Metadata.Name], "system": system})
	}
	type subject struct{ Kind, Name, Namespace string }
	type binding struct {
		Metadata meta                  `json:"metadata"`
		RoleRef  struct{ Name string } `json:"roleRef"`
		Subjects []subject             `json:"subjects"`
	}
	bindings := []any{}
	for _, path := range []string{"/apis/rbac.authorization.k8s.io/v1/clusterrolebindings?limit=1000", "/apis/rbac.authorization.k8s.io/v1/rolebindings?limit=2000"} {
		var list struct {
			Items []binding `json:"items"`
		}
		if _, err := m.get(ctx, e, c, path, &list); err != nil {
			continue
		}
		cluster := strings.Contains(path, "clusterrolebindings")
		for _, b := range list.Items {
			subjects := []any{}
			for _, s := range b.Subjects {
				name := s.Name
				if s.Kind == "ServiceAccount" {
					name = s.Namespace + "/" + s.Name
				}
				subjects = append(subjects, s.Kind+":"+name)
			}
			bindings = append(bindings, map[string]any{"name": b.Metadata.Name, "namespace": b.Metadata.Namespace, "role": b.RoleRef.Name, "cluster": cluster, "subjects": subjects})
		}
	}
	type rule struct {
		Verbs     []string `json:"verbs"`
		Resources []string `json:"resources"`
		APIGroups []string `json:"apiGroups"`
	}
	roles := []any{}
	for _, path := range []string{"/apis/rbac.authorization.k8s.io/v1/clusterroles?limit=1000", "/apis/rbac.authorization.k8s.io/v1/roles?limit=2000"} {
		var list struct {
			Items []struct {
				Metadata meta   `json:"metadata"`
				Rules    []rule `json:"rules"`
			} `json:"items"`
		}
		if _, err := m.get(ctx, e, c, path, &list); err != nil {
			continue
		}
		for _, r := range list.Items {
			wildcard := false
			for _, ru := range r.Rules {
				if slices.Contains(ru.Verbs, "*") || slices.Contains(ru.Resources, "*") {
					wildcard = true
				}
			}
			roles = append(roles, map[string]any{"name": r.Metadata.Name, "namespace": r.Metadata.Namespace, "wildcard": wildcard})
		}
	}
	objects, err := m.Objects(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	workloads := []any{}
	for _, o := range objects {
		kind, _ := o["kind"].(string)
		if kind == "Service" {
			continue
		}
		md, _ := o["metadata"].(map[string]any)
		name, _ := md["name"].(string)
		ns, _ := md["namespace"].(string)
		ps := podTemplate(o)
		baseline, restricted := []any{}, []any{}
		for _, s := range podSecurityIssues(ps, "baseline") {
			baseline = append(baseline, s)
		}
		for _, s := range podSecurityIssues(ps, "restricted") {
			restricted = append(restricted, s)
		}
		automount := true
		if v, ok := ps["automountServiceAccountToken"].(bool); ok {
			automount = v
		}
		sa, _ := ps["serviceAccountName"].(string)
		images, secretEnv := []any{}, false
		for _, key := range []string{"initContainers", "containers"} {
			list, _ := ps[key].([]any)
			for _, raw := range list {
				ct, _ := raw.(map[string]any)
				if img, ok := ct["image"].(string); ok {
					images = append(images, img)
				}
				env, _ := ct["env"].([]any)
				for _, ev := range env {
					if vm, ok := ev.(map[string]any); ok {
						if vf, ok := vm["valueFrom"].(map[string]any); ok && vf["secretKeyRef"] != nil {
							secretEnv = true
						}
					}
				}
				if ef, ok := ct["envFrom"].([]any); ok {
					for _, x := range ef {
						if xm, ok := x.(map[string]any); ok && xm["secretRef"] != nil {
							secretEnv = true
						}
					}
				}
			}
		}
		workloads = append(workloads, map[string]any{"namespace": ns, "kind": kind, "name": name, "baseline": baseline, "restricted": restricted,
			"automountToken": automount, "usesServiceAccount": sa != "" && sa != "default", "images": images, "secretEnv": secretEnv})
	}
	return map[string]any{"namespaces": namespaces, "bindings": bindings, "roles": roles, "workloads": workloads, "agent": strings.HasPrefix(e.Endpoint, "agent://")}, nil
}

// podTemplate is a workload's pod spec.
func podTemplate(o map[string]any) map[string]any {
	kind, _ := o["kind"].(string)
	spec, _ := o["spec"].(map[string]any)
	switch kind {
	case "Pod":
		return spec
	case "CronJob":
		jt, _ := spec["jobTemplate"].(map[string]any)
		js, _ := jt["spec"].(map[string]any)
		t, _ := js["template"].(map[string]any)
		s, _ := t["spec"].(map[string]any)
		return s
	}
	t, _ := spec["template"].(map[string]any)
	s, _ := t["spec"].(map[string]any)
	return s
}

// ErrReadOnlyCluster is returned for clusters reached through an agent,
// which cannot run kube-bench as a Job.
var ErrReadOnlyCluster = errors.New("clusters reached through an agent are read-only; kube-bench runs on a node's agent instead")

// KubeBench runs kube-bench as a one-off Job (namespace wmi-compliance,
// hostPID, read-only host mounts as kube-bench's own job.yaml, no service
// account token) and returns its JSON. The namespace is removed whatever
// happened.
func (m *Module) KubeBench(ctx context.Context, environmentID, image string, out io.Writer) ([]byte, error) {
	e, c, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	if strings.HasPrefix(e.Endpoint, "agent://") {
		return nil, ErrReadOnlyCluster
	}
	k := &kube{m: m, e: e, c: c, poll: m.poll()}
	ns := "wmi-compliance"
	if err := k.do(ctx, "POST", "/api/v1/namespaces", map[string]any{"apiVersion": "v1", "kind": "Namespace",
		"metadata": map[string]any{"name": ns, "labels": map[string]string{"pod-security.kubernetes.io/enforce": "privileged", "wemanageit.io/compliance": "kube-bench"}}}, nil); err != nil && !strings.Contains(err.Error(), "already exists") {
		return nil, fmt.Errorf("Creating the namespace %s: %v", ns, err)
	}
	defer func() {
		if err := k.do(context.WithoutCancel(ctx), "DELETE", "/api/v1/namespaces/"+ns, nil, nil); err != nil && !notFound(err) {
			fmt.Fprintf(out, "Removing %s failed: %v. Remove it by hand.\n", ns, err)
		}
	}()
	hostPath := func(name, path string) (map[string]any, map[string]any) {
		return map[string]any{"name": name, "hostPath": map[string]any{"path": path}}, map[string]any{"name": name, "mountPath": path, "readOnly": true}
	}
	volumes, mounts := []any{}, []any{}
	for i, p := range []string{"/var/lib/etcd", "/var/lib/kubelet", "/var/lib/kube-scheduler", "/var/lib/kube-controller-manager", "/etc/systemd", "/lib/systemd", "/srv/kubernetes", "/etc/kubernetes", "/usr/local/mount-from-host/bin", "/etc/cni/net.d", "/opt/cni/bin"} {
		v, mnt := hostPath(fmt.Sprintf("h%d", i), p)
		if p == "/usr/local/mount-from-host/bin" {
			v["hostPath"] = map[string]any{"path": "/usr/bin"}
		}
		volumes, mounts = append(volumes, v), append(mounts, mnt)
	}
	job := map[string]any{"apiVersion": "batch/v1", "kind": "Job", "metadata": map[string]any{"name": "wmi-kube-bench", "namespace": ns},
		"spec": map[string]any{"backoffLimit": 0, "activeDeadlineSeconds": 300, "ttlSecondsAfterFinished": 600,
			"template": map[string]any{"spec": map[string]any{"restartPolicy": "Never", "hostPID": true, "automountServiceAccountToken": false, "volumes": volumes,
				"containers": []any{map[string]any{"name": "kube-bench", "image": image, "command": []string{"kube-bench", "run", "--json"}, "volumeMounts": mounts}}}}}}
	if err := k.do(ctx, "POST", "/apis/batch/v1/namespaces/"+ns+"/jobs", job, nil); err != nil {
		return nil, fmt.Errorf("Starting kube-bench: %v", err)
	}
	if err := k.wait(ctx, 6*time.Minute, "kube-bench finishing", func() (bool, error) {
		var j struct {
			Status struct {
				Succeeded int `json:"succeeded"`
				Failed    int `json:"failed"`
			} `json:"status"`
		}
		if err := k.do(ctx, "GET", "/apis/batch/v1/namespaces/"+ns+"/jobs/wmi-kube-bench", nil, &j); err != nil {
			return false, err
		}
		return j.Status.Succeeded > 0 || j.Status.Failed > 0, nil
	}); err != nil {
		return nil, err
	}
	var pods struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if err := k.do(ctx, "GET", "/api/v1/namespaces/"+ns+"/pods?labelSelector="+url.QueryEscape("job-name=wmi-kube-bench"), nil, &pods); err != nil || len(pods.Items) == 0 {
		return nil, errors.New("kube-bench's pod was not found")
	}
	var logs string
	if err := k.do(ctx, "GET", "/api/v1/namespaces/"+ns+"/pods/"+pods.Items[0].Metadata.Name+"/log?limitBytes=16777216", nil, &logs); err != nil {
		return nil, fmt.Errorf("Reading kube-bench's output: %v", err)
	}
	// kube-bench may log before its JSON; the report is the last JSON value.
	start := strings.IndexAny(logs, "{[")
	if start < 0 {
		return nil, errors.New("kube-bench wrote no JSON report")
	}
	return []byte(logs[start:]), nil
}

// HelmDrift is a release that no longer matches its deployed revision or
// its source.
type HelmDrift struct {
	Namespace, Release, Kind, Detail string
}

// HelmDrifts checks every Helm release of a cluster against its deployed
// revision and source, read-only (for compliance drift).
func (m *Module) HelmDrifts(ctx context.Context, environmentID string) ([]HelmDrift, error) {
	e, c, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	releases, err := m.ReadReleases(ctx, e, c, "")
	if err != nil {
		return nil, err
	}
	out := []HelmDrift{}
	for _, r := range releases {
		d, _, _, err := m.drift(ctx, e, c, r.Namespace, r.Name)
		if err != nil || d.InSync {
			continue
		}
		parts := []string{}
		for _, it := range d.Cluster {
			parts = append(parts, it.Kind+" "+it.Name+": "+it.Reason)
		}
		if len(d.Cluster) > 0 {
			out = append(out, HelmDrift{Namespace: r.Namespace, Release: r.Name, Kind: "changed", Detail: strings.Join(parts, "; ")})
		}
		if len(d.Source) > 0 || d.Newer != "" {
			detail := fmt.Sprintf("%d object(s) differ from the source", len(d.Source))
			if d.Newer != "" {
				detail += "; newer: " + d.Newer
			}
			out = append(out, HelmDrift{Namespace: r.Namespace, Release: r.Name, Kind: "ahead", Detail: detail})
		}
	}
	return out, nil
}
