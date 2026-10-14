package kubernetes

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// The cluster dashboard: one list per kind across every namespace the
// person may see, or one namespace with ?namespace=. Lists never carry
// Secret or ConfigMap values, only their keys.

// Health counts workloads by rollout state.
type Health struct {
	Healthy     int `json:"healthy"`
	Progressing int `json:"progressing"`
	Failing     int `json:"failing"`
	Idle        int `json:"idle"`
}

// App groups workloads that share app.kubernetes.io/part-of (a stack) or
// app.kubernetes.io/name (an application).
type App struct {
	Name      string   `json:"name"`
	Namespace string   `json:"namespace"`
	Workloads []string `json:"workloads"`
	State     string   `json:"state"`
}

type WorkloadList struct {
	Workloads []Workload `json:"workloads"`
	Health    Health     `json:"health"`
	Apps      []App      `json:"apps"`
	ReadAt    time.Time  `json:"readAt"`
	// Missing names kinds the connection may not list.
	Missing []string `json:"missing"`
}

type ServiceRow struct {
	Service
	Namespace string   `json:"namespace"`
	ClusterIP string   `json:"clusterIP,omitempty"`
	External  []string `json:"external"`
	// Endpoints counts ready endpoints; nil when they could not be read.
	Endpoints *int   `json:"endpoints"`
	Manager   string `json:"manager,omitempty"`
}

type IngressPath struct {
	Host    string `json:"host"`
	Path    string `json:"path"`
	Service string `json:"service"`
	Port    string `json:"port"`
}

type IngressRow struct {
	Ingress
	Namespace string        `json:"namespace"`
	Paths     []IngressPath `json:"paths"`
	TLS       []string      `json:"tls"`
	Addresses []string      `json:"addresses"`
	Manager   string        `json:"manager,omitempty"`
}

// ConfigRow is a ConfigMap or Secret without its values.
type ConfigRow struct {
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	Type      string    `json:"type,omitempty"`
	Keys      []string  `json:"keys"`
	Size      int       `json:"size"`
	Immutable bool      `json:"immutable"`
	Manager   string    `json:"manager,omitempty"`
	Created   time.Time `json:"created"`
}

type ClaimRow struct {
	Claim
	Namespace   string   `json:"namespace"`
	Requested   string   `json:"requested,omitempty"`
	AccessModes []string `json:"accessModes"`
	Volume      string   `json:"volume,omitempty"`
	UsedBy      []string `json:"usedBy"`
}

type VolumeRow struct {
	Name          string   `json:"name"`
	Capacity      string   `json:"capacity,omitempty"`
	Phase         string   `json:"phase"`
	Claim         string   `json:"claim,omitempty"`
	StorageClass  string   `json:"storageClass,omitempty"`
	ReclaimPolicy string   `json:"reclaimPolicy,omitempty"`
	AccessModes   []string `json:"accessModes"`
}

type Storage struct {
	Claims  []ClaimRow  `json:"claims"`
	Volumes []VolumeRow `json:"volumes"`
	// VolumesHidden is set when the connection cannot list
	// PersistentVolumes, which are cluster-scoped.
	VolumesHidden bool      `json:"volumesHidden"`
	ReadAt        time.Time `json:"readAt"`
}

// scope is where a dashboard list reads: one namespace, or all of them.
func scope(ns string) string {
	if ns == "" {
		return ""
	}
	return "/namespaces/" + ns
}

// dashboard resolves the cluster, the optional namespace filter and the
// person's access, refusing namespaces they may not read.
func (m *Module) dashboard(w http.ResponseWriter, r *http.Request) (environments.Environment, *environments.TLSCredentials, string, Access, bool) {
	e, c, ns, ok := m.dashboardScope(w, r)
	if !ok {
		return e, c, ns, Access{}, false
	}
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if ns == "" && a.Any() || a.Can(VerbRead, ns) {
		// Cluster-wide lists are filtered to the person's namespaces.
		return e, c, ns, a, true
	}
	_, ok = m.allow(w, r, e.ID, VerbRead, ns)
	return e, c, ns, a, ok
}

// keep filters rows of a cluster-wide list to readable namespaces.
func keep[T any](a Access, rows []T, ns func(T) string) []T {
	if a.Wide() {
		return rows
	}
	out := []T{}
	for _, r := range rows {
		if a.Can(VerbRead, ns(r)) {
			out = append(out, r)
		}
	}
	return out
}

func (m *Module) dashboardScope(w http.ResponseWriter, r *http.Request) (environments.Environment, *environments.TLSCredentials, string, bool) {
	e, c, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return e, nil, "", false
	}
	if e.Kind != "kubernetes" {
		platform.Error(w, 400, "This environment is not a Kubernetes cluster")
		return e, nil, "", false
	}
	ns := r.URL.Query().Get("namespace")
	if ns != "" && !dnsLabel.MatchString(ns) {
		platform.Error(w, 400, "Invalid namespace")
		return e, nil, "", false
	}
	return e, c, ns, true
}

// state is a workload's rollout state for the health summary.
func state(w Workload) string {
	switch {
	case len(w.Problems) > 0:
		return "failing"
	case w.Kind == "CronJob":
		if w.Suspended {
			return "idle"
		}
		return "healthy"
	case w.Kind == "Job":
		switch {
		case w.Failed > 0 && w.Active == 0 && w.Succeeded < w.Desired:
			return "failing"
		case w.Active > 0:
			return "progressing"
		}
		return "healthy"
	case w.Desired == 0:
		return "idle"
	case w.Ready >= w.Desired && w.Updated >= w.Desired:
		return "healthy"
	}
	return "progressing"
}

type apiJob struct {
	Metadata meta `json:"metadata"`
	Spec     struct {
		Completions *int `json:"completions"`
		Suspend     bool `json:"suspend"`
		Template    struct {
			Spec struct {
				Containers []struct {
					Image string `json:"image"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
	Status struct {
		Active         int         `json:"active"`
		Succeeded      int         `json:"succeeded"`
		Failed         int         `json:"failed"`
		CompletionTime *time.Time  `json:"completionTime"`
		Conditions     []Condition `json:"conditions"`
	} `json:"status"`
}

type apiCronJob struct {
	Metadata meta `json:"metadata"`
	Spec     struct {
		Schedule    string `json:"schedule"`
		Suspend     bool   `json:"suspend"`
		JobTemplate struct {
			Spec struct {
				Template struct {
					Spec struct {
						Containers []struct {
							Image string `json:"image"`
						} `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		} `json:"jobTemplate"`
	} `json:"spec"`
	Status struct {
		Active             []struct{} `json:"active"`
		LastScheduleTime   *time.Time `json:"lastScheduleTime"`
		LastSuccessfulTime *time.Time `json:"lastSuccessfulTime"`
	} `json:"status"`
}

func fromJob(j apiJob) Workload {
	w := Workload{Kind: "Job", Name: j.Metadata.Name, Namespace: j.Metadata.Namespace, Manager: manager(j.Metadata), Created: j.Metadata.CreationTimestamp,
		Images: []string{}, Problems: []string{}, Selector: map[string]string{}, Desired: 1, Active: j.Status.Active, Succeeded: j.Status.Succeeded, Failed: j.Status.Failed,
		Suspended: j.Spec.Suspend, LastRun: j.Status.CompletionTime, App: appOf(j.Metadata)}
	if j.Spec.Completions != nil {
		w.Desired = *j.Spec.Completions
	}
	w.Ready, w.Updated, w.Available = j.Status.Succeeded, j.Status.Succeeded, j.Status.Succeeded
	for _, c := range j.Spec.Template.Spec.Containers {
		w.Images = append(w.Images, c.Image)
	}
	for _, c := range j.Status.Conditions {
		if c.Type == "Failed" && c.Status == "True" {
			w.Problems = append(w.Problems, strings.TrimSpace(c.Reason+": "+c.Message))
		}
	}
	for _, o := range j.Metadata.OwnerReferences {
		if o.Controller {
			w.Owner = o.Kind + "/" + o.Name
		}
	}
	return w
}

func fromCronJob(cj apiCronJob) Workload {
	w := Workload{Kind: "CronJob", Name: cj.Metadata.Name, Namespace: cj.Metadata.Namespace, Manager: manager(cj.Metadata), Created: cj.Metadata.CreationTimestamp,
		Images: []string{}, Problems: []string{}, Selector: map[string]string{}, Schedule: cj.Spec.Schedule, Suspended: cj.Spec.Suspend,
		Active: len(cj.Status.Active), LastRun: cj.Status.LastScheduleTime, LastSuccess: cj.Status.LastSuccessfulTime, App: appOf(cj.Metadata)}
	for _, c := range cj.Spec.JobTemplate.Spec.Template.Spec.Containers {
		w.Images = append(w.Images, c.Image)
	}
	// A CronJob whose last run never succeeded since is failing.
	if cj.Status.LastScheduleTime != nil && cj.Status.LastSuccessfulTime != nil && cj.Status.LastSuccessfulTime.Before(*cj.Status.LastScheduleTime) && len(cj.Status.Active) == 0 {
		w.Problems = append(w.Problems, "LastRunFailed: the last scheduled run did not succeed")
	}
	return w
}

// appOf names the application or stack a workload belongs to.
func appOf(m meta) string {
	if v := m.Labels["app.kubernetes.io/part-of"]; v != "" {
		return v
	}
	if v := m.Labels["app.kubernetes.io/instance"]; v != "" {
		return v
	}
	return m.Labels["app.kubernetes.io/name"]
}

// ReadWorkloads lists Deployments, StatefulSets, DaemonSets, Jobs and
// CronJobs with their rollout health. Kinds the connection cannot list
// are named in Missing rather than failing the whole read.
func (m *Module) ReadWorkloads(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string) (WorkloadList, error) {
	out := WorkloadList{Workloads: []Workload{}, Apps: []App{}, Missing: []string{}, ReadAt: time.Now().UTC()}
	var first error
	for _, k := range workloadKinds {
		var list struct {
			Items []apiWorkload `json:"items"`
		}
		if _, err := m.get(ctx, e, c, "/apis/apps/v1"+scope(ns)+"/"+k.path, &list); err != nil {
			first = cmpErr(first, err)
			out.Missing = append(out.Missing, k.kind)
			continue
		}
		for _, a := range list.Items {
			out.Workloads = append(out.Workloads, toWorkload(k.kind, a))
		}
	}
	var jobs struct {
		Items []apiJob `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/apis/batch/v1"+scope(ns)+"/jobs", &jobs); err != nil {
		out.Missing = append(out.Missing, "Job")
	} else {
		for _, j := range jobs.Items {
			// Jobs a CronJob started show under the CronJob.
			if w := fromJob(j); !strings.HasPrefix(w.Owner, "CronJob/") {
				out.Workloads = append(out.Workloads, w)
			}
		}
	}
	var cron struct {
		Items []apiCronJob `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/apis/batch/v1"+scope(ns)+"/cronjobs", &cron); err != nil {
		out.Missing = append(out.Missing, "CronJob")
	} else {
		for _, cj := range cron.Items {
			out.Workloads = append(out.Workloads, fromCronJob(cj))
		}
	}
	if len(out.Missing) == len(workloadKinds)+2 && first != nil {
		return out, first
	}
	apps := map[string]*App{}
	for i := range out.Workloads {
		w := &out.Workloads[i]
		w.State = state(*w)
		switch w.State {
		case "healthy":
			out.Health.Healthy++
		case "progressing":
			out.Health.Progressing++
		case "failing":
			out.Health.Failing++
		default:
			out.Health.Idle++
		}
		if w.App == "" {
			continue
		}
		key := w.Namespace + "/" + w.App
		a := apps[key]
		if a == nil {
			a = &App{Name: w.App, Namespace: w.Namespace, Workloads: []string{}, State: "healthy"}
			apps[key] = a
		}
		a.Workloads = append(a.Workloads, w.Kind+"/"+w.Name)
		a.State = worst(a.State, w.State)
	}
	for _, a := range apps {
		out.Apps = append(out.Apps, *a)
	}
	sort.Slice(out.Apps, func(i, j int) bool {
		return out.Apps[i].Namespace+"/"+out.Apps[i].Name < out.Apps[j].Namespace+"/"+out.Apps[j].Name
	})
	sort.Slice(out.Workloads, func(i, j int) bool {
		a, b := out.Workloads[i], out.Workloads[j]
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Name < b.Name
	})
	return out, nil
}

func cmpErr(first, err error) error {
	if first == nil {
		return err
	}
	return first
}

// worst keeps the more serious of two states.
func worst(a, b string) string {
	rank := map[string]int{"idle": 0, "healthy": 1, "progressing": 2, "failing": 3}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// ReadServices lists Services with their exposure and ready endpoints.
func (m *Module) ReadServices(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string) ([]ServiceRow, error) {
	var list struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				Type        string            `json:"type"`
				ClusterIP   string            `json:"clusterIP"`
				Selector    map[string]string `json:"selector"`
				ExternalIPs []string          `json:"externalIPs"`
				ExternalNm  string            `json:"externalName"`
				Ports       []struct {
					Name       string `json:"name"`
					Port       int    `json:"port"`
					Protocol   string `json:"protocol"`
					NodePort   int    `json:"nodePort"`
					TargetPort any    `json:"targetPort"`
				} `json:"ports"`
			} `json:"spec"`
			Status struct {
				LoadBalancer struct {
					Ingress []struct {
						IP       string `json:"ip"`
						Hostname string `json:"hostname"`
					} `json:"ingress"`
				} `json:"loadBalancer"`
			} `json:"status"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1"+scope(ns)+"/services", &list); err != nil {
		return nil, err
	}
	// Ready endpoints per Service, from EndpointSlices; optional.
	ready := map[string]int{}
	var slices struct {
		Items []struct {
			Metadata  meta `json:"metadata"`
			Endpoints []struct {
				Conditions struct {
					Ready *bool `json:"ready"`
				} `json:"conditions"`
			} `json:"endpoints"`
		} `json:"items"`
	}
	_, sliceErr := m.get(ctx, e, c, "/apis/discovery.k8s.io/v1"+scope(ns)+"/endpointslices", &slices)
	if sliceErr == nil {
		for _, s := range slices.Items {
			svc := s.Metadata.Labels["kubernetes.io/service-name"]
			for _, ep := range s.Endpoints {
				if ep.Conditions.Ready == nil || *ep.Conditions.Ready {
					ready[s.Metadata.Namespace+"/"+svc]++
				}
			}
		}
	}
	out := []ServiceRow{}
	for _, s := range list.Items {
		row := ServiceRow{Service: Service{Name: s.Metadata.Name, Type: s.Spec.Type, Ports: []string{}, Selector: s.Spec.Selector}, Namespace: s.Metadata.Namespace,
			ClusterIP: s.Spec.ClusterIP, External: append([]string{}, s.Spec.ExternalIPs...), Manager: manager(s.Metadata)}
		if row.Selector == nil {
			row.Selector = map[string]string{}
		}
		if s.Spec.ExternalNm != "" {
			row.External = append(row.External, s.Spec.ExternalNm)
		}
		for _, i := range s.Status.LoadBalancer.Ingress {
			row.External = append(row.External, firstOf(i.IP, i.Hostname))
		}
		for _, p := range s.Spec.Ports {
			port := strconv.Itoa(p.Port) + "/" + p.Protocol
			if p.NodePort > 0 {
				port += " (node " + strconv.Itoa(p.NodePort) + ")"
			}
			row.Ports = append(row.Ports, port)
		}
		if sliceErr == nil && s.Spec.Type != "ExternalName" {
			n := ready[row.Namespace+"/"+row.Name]
			row.Endpoints = &n
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace+"/"+out[i].Name < out[j].Namespace+"/"+out[j].Name })
	return out, nil
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// ReadIngresses lists Ingresses with their routes, TLS hosts and addresses.
func (m *Module) ReadIngresses(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string) ([]IngressRow, error) {
	var list struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				IngressClassName string `json:"ingressClassName"`
				TLS              []struct {
					Hosts []string `json:"hosts"`
				} `json:"tls"`
				Rules []struct {
					Host string `json:"host"`
					HTTP struct {
						Paths []struct {
							Path    string `json:"path"`
							Backend struct {
								Service struct {
									Name string `json:"name"`
									Port struct {
										Number int    `json:"number"`
										Name   string `json:"name"`
									} `json:"port"`
								} `json:"service"`
							} `json:"backend"`
						} `json:"paths"`
					} `json:"http"`
				} `json:"rules"`
			} `json:"spec"`
			Status struct {
				LoadBalancer struct {
					Ingress []struct {
						IP       string `json:"ip"`
						Hostname string `json:"hostname"`
					} `json:"ingress"`
				} `json:"loadBalancer"`
			} `json:"status"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/apis/networking.k8s.io/v1"+scope(ns)+"/ingresses", &list); err != nil {
		return nil, err
	}
	out := []IngressRow{}
	for _, i := range list.Items {
		row := IngressRow{Ingress: Ingress{Name: i.Metadata.Name, Class: i.Spec.IngressClassName, Hosts: []string{}}, Namespace: i.Metadata.Namespace,
			Paths: []IngressPath{}, TLS: []string{}, Addresses: []string{}, Manager: manager(i.Metadata)}
		if row.Class == "" {
			row.Class = i.Metadata.Annotations["kubernetes.io/ingress.class"]
		}
		for _, rule := range i.Spec.Rules {
			if rule.Host != "" {
				row.Hosts = append(row.Hosts, rule.Host)
			}
			for _, p := range rule.HTTP.Paths {
				port := p.Backend.Service.Port.Name
				if p.Backend.Service.Port.Number > 0 {
					port = strconv.Itoa(p.Backend.Service.Port.Number)
				}
				row.Paths = append(row.Paths, IngressPath{Host: rule.Host, Path: firstOf(p.Path, "/"), Service: p.Backend.Service.Name, Port: port})
			}
		}
		for _, t := range i.Spec.TLS {
			row.TLS = append(row.TLS, t.Hosts...)
		}
		for _, a := range i.Status.LoadBalancer.Ingress {
			row.Addresses = append(row.Addresses, firstOf(a.IP, a.Hostname))
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace+"/"+out[i].Name < out[j].Namespace+"/"+out[j].Name })
	return out, nil
}

// ReadConfig lists ConfigMaps or Secrets (secret true) with key names and
// sizes only.
func (m *Module) ReadConfig(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string, secret bool) ([]ConfigRow, error) {
	var list struct {
		Items []struct {
			Metadata   meta              `json:"metadata"`
			Type       string            `json:"type"`
			Immutable  bool              `json:"immutable"`
			Data       map[string]string `json:"data"`
			BinaryData map[string]string `json:"binaryData"`
		} `json:"items"`
	}
	kind := "configmaps"
	if secret {
		kind = "secrets"
	}
	if _, err := m.get(ctx, e, c, "/api/v1"+scope(ns)+"/"+kind, &list); err != nil {
		return nil, err
	}
	out := []ConfigRow{}
	for _, i := range list.Items {
		row := ConfigRow{Name: i.Metadata.Name, Namespace: i.Metadata.Namespace, Type: i.Type, Immutable: i.Immutable, Keys: []string{}, Manager: manager(i.Metadata), Created: i.Metadata.CreationTimestamp}
		for k, v := range i.Data {
			row.Keys = append(row.Keys, k)
			if secret {
				row.Size += len(v) * 3 / 4
			} else {
				row.Size += len(v)
			}
		}
		for k, v := range i.BinaryData {
			row.Keys = append(row.Keys, k)
			row.Size += len(v) * 3 / 4
		}
		sort.Strings(row.Keys)
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace+"/"+out[i].Name < out[j].Namespace+"/"+out[j].Name })
	return out, nil
}

// ReadStorage lists claims, the pods using them, and the cluster's
// PersistentVolumes.
func (m *Module) ReadStorage(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string) (Storage, error) {
	out := Storage{Claims: []ClaimRow{}, Volumes: []VolumeRow{}, ReadAt: time.Now().UTC()}
	var claims struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				StorageClassName string   `json:"storageClassName"`
				AccessModes      []string `json:"accessModes"`
				VolumeName       string   `json:"volumeName"`
				Resources        struct {
					Requests map[string]string `json:"requests"`
				} `json:"resources"`
			} `json:"spec"`
			Status struct {
				Phase    string            `json:"phase"`
				Capacity map[string]string `json:"capacity"`
			} `json:"status"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1"+scope(ns)+"/persistentvolumeclaims", &claims); err != nil {
		return out, err
	}
	users := map[string][]string{}
	var pods struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				Volumes []struct {
					PersistentVolumeClaim *struct {
						ClaimName string `json:"claimName"`
					} `json:"persistentVolumeClaim"`
				} `json:"volumes"`
			} `json:"spec"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1"+scope(ns)+"/pods?limit=2000", &pods); err == nil {
		for _, p := range pods.Items {
			for _, v := range p.Spec.Volumes {
				if v.PersistentVolumeClaim != nil {
					key := p.Metadata.Namespace + "/" + v.PersistentVolumeClaim.ClaimName
					users[key] = append(users[key], p.Metadata.Name)
				}
			}
		}
	}
	for _, cl := range claims.Items {
		row := ClaimRow{Claim: Claim{Name: cl.Metadata.Name, Phase: cl.Status.Phase, Capacity: cl.Status.Capacity["storage"], StorageClass: cl.Spec.StorageClassName},
			Namespace: cl.Metadata.Namespace, Requested: cl.Spec.Resources.Requests["storage"], AccessModes: append([]string{}, cl.Spec.AccessModes...), Volume: cl.Spec.VolumeName,
			UsedBy: users[cl.Metadata.Namespace+"/"+cl.Metadata.Name]}
		if row.UsedBy == nil {
			row.UsedBy = []string{}
		}
		sort.Strings(row.UsedBy)
		out.Claims = append(out.Claims, row)
	}
	sort.Slice(out.Claims, func(i, j int) bool {
		return out.Claims[i].Namespace+"/"+out.Claims[i].Name < out.Claims[j].Namespace+"/"+out.Claims[j].Name
	})
	var volumes struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				Capacity                      map[string]string `json:"capacity"`
				StorageClassName              string            `json:"storageClassName"`
				AccessModes                   []string          `json:"accessModes"`
				PersistentVolumeReclaimPolicy string            `json:"persistentVolumeReclaimPolicy"`
				ClaimRef                      *struct {
					Namespace string `json:"namespace"`
					Name      string `json:"name"`
				} `json:"claimRef"`
			} `json:"spec"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1/persistentvolumes", &volumes); err != nil {
		out.VolumesHidden = true
		return out, nil
	}
	for _, v := range volumes.Items {
		row := VolumeRow{Name: v.Metadata.Name, Capacity: v.Spec.Capacity["storage"], Phase: v.Status.Phase, StorageClass: v.Spec.StorageClassName,
			ReclaimPolicy: v.Spec.PersistentVolumeReclaimPolicy, AccessModes: append([]string{}, v.Spec.AccessModes...)}
		if v.Spec.ClaimRef != nil {
			row.Claim = v.Spec.ClaimRef.Namespace + "/" + v.Spec.ClaimRef.Name
			// With a namespace filter, only that namespace's volumes show.
			if ns != "" && v.Spec.ClaimRef.Namespace != ns {
				continue
			}
		} else if ns != "" {
			continue
		}
		out.Volumes = append(out.Volumes, row)
	}
	sort.Slice(out.Volumes, func(i, j int) bool { return out.Volumes[i].Name < out.Volumes[j].Name })
	return out, nil
}

func (m *Module) listWorkloads(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.dashboard(w, r)
	if !ok {
		return
	}
	out, err := m.ReadWorkloads(r.Context(), e, c, ns)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if !a.Wide() {
		out = filterWorkloads(a, out)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) listServices(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.dashboard(w, r)
	if !ok {
		return
	}
	out, err := m.ReadServices(r.Context(), e, c, ns)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, keep(a, out, func(x ServiceRow) string { return x.Namespace }))
}

func (m *Module) listIngresses(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.dashboard(w, r)
	if !ok {
		return
	}
	out, err := m.ReadIngresses(r.Context(), e, c, ns)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, keep(a, out, func(x IngressRow) string { return x.Namespace }))
}

func (m *Module) listConfigMaps(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.dashboard(w, r)
	if !ok {
		return
	}
	out, err := m.ReadConfig(r.Context(), e, c, ns, false)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, keep(a, out, func(x ConfigRow) string { return x.Namespace }))
}

func (m *Module) listSecrets(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.dashboard(w, r)
	if !ok {
		return
	}
	out, err := m.ReadConfig(r.Context(), e, c, ns, true)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, keep(a, out, func(x ConfigRow) string { return x.Namespace }))
}

func (m *Module) listStorage(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.dashboard(w, r)
	if !ok {
		return
	}
	out, err := m.ReadStorage(r.Context(), e, c, ns)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out.Claims = keep(a, out.Claims, func(x ClaimRow) string { return x.Namespace })
	if !a.Can(VerbRead, "") {
		// PersistentVolumes belong to the whole cluster.
		out.Volumes, out.VolumesHidden = []VolumeRow{}, true
	}
	platform.JSON(w, 200, out)
}

// labelSelector renders a selector for a list query.
func labelSelector(sel map[string]string) string {
	parts := []string{}
	for k, v := range sel {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return url.QueryEscape(strings.Join(parts, ","))
}

// filterWorkloads keeps the workloads and applications in readable
// namespaces and recounts the health summary.
func filterWorkloads(a Access, in WorkloadList) WorkloadList {
	out := in
	out.Workloads = keep(a, in.Workloads, func(w Workload) string { return w.Namespace })
	out.Apps = keep(a, in.Apps, func(x App) string { return x.Namespace })
	out.Health = Health{}
	for _, w := range out.Workloads {
		switch w.State {
		case "healthy":
			out.Health.Healthy++
		case "progressing":
			out.Health.Progressing++
		case "failing":
			out.Health.Failing++
		default:
			out.Health.Idle++
		}
	}
	return out
}
