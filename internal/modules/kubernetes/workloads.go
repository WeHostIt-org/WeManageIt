package kubernetes

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/settings"
	"wemanageit/internal/platform"
)

// Kubernetes keeps its own hierarchy: cluster → namespace → workload → pod
// → container. These reads never assume Compose semantics and never write.

// Workload is a Deployment, StatefulSet or DaemonSet with its rollout
// state. Manager names a controller (Helm, Argo CD, Flux) that owns its
// manifest, so edits belong there.
type Workload struct {
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Desired   int               `json:"desired"`
	Ready     int               `json:"ready"`
	Updated   int               `json:"updated"`
	Available int               `json:"available"`
	Revision  string            `json:"revision,omitempty"`
	Images    []string          `json:"images"`
	Selector  map[string]string `json:"selector"`
	Manager   string            `json:"manager,omitempty"`
	Created   time.Time         `json:"created"`
	// Problems are failing rollout conditions in the controller's words.
	Problems []string `json:"problems"`
	// State is healthy, progressing, failing or idle (scaled to zero, a
	// suspended CronJob).
	State string `json:"state,omitempty"`
	// App is the application or stack (app.kubernetes.io labels).
	App string `json:"app,omitempty"`
	// Stack is app.kubernetes.io/part-of alone.
	Stack string `json:"stack,omitempty"`
	Owner string `json:"owner,omitempty"`
	// Jobs and CronJobs.
	Schedule    string     `json:"schedule,omitempty"`
	Suspended   bool       `json:"suspended,omitempty"`
	Active      int        `json:"active,omitempty"`
	Succeeded   int        `json:"succeeded,omitempty"`
	Failed      int        `json:"failed,omitempty"`
	LastRun     *time.Time `json:"lastRun,omitempty"`
	LastSuccess *time.Time `json:"lastSuccess,omitempty"`
}

type Service struct {
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	Ports    []string          `json:"ports"`
	Selector map[string]string `json:"selector"`
}

type Ingress struct {
	Name  string   `json:"name"`
	Hosts []string `json:"hosts"`
	Class string   `json:"class,omitempty"`
}

type Claim struct {
	Name         string `json:"name"`
	Phase        string `json:"phase"`
	Capacity     string `json:"capacity,omitempty"`
	StorageClass string `json:"storageClass,omitempty"`
}

// Namespace is one namespace's inventory.
type Namespace struct {
	Name      string     `json:"name"`
	Workloads []Workload `json:"workloads"`
	Pods      []PodRow   `json:"pods"`
	Services  []Service  `json:"services"`
	Ingresses []Ingress  `json:"ingresses"`
	Claims    []Claim    `json:"claims"`
	ReadAt    time.Time  `json:"readAt"`
}

// PodRow is a pod in a list; Owner is its controlling workload.
type PodRow struct {
	Name     string            `json:"name"`
	Phase    string            `json:"phase"`
	Ready    string            `json:"ready"`
	Restarts int               `json:"restarts"`
	Node     string            `json:"node"`
	Owner    string            `json:"owner,omitempty"`
	Reason   string            `json:"reason,omitempty"`
	Created  time.Time         `json:"created"`
	Labels   map[string]string `json:"-"`
}

// PodContainer is one container's state in a pod.
type PodContainer struct {
	Name         string            `json:"name"`
	Image        string            `json:"image"`
	ImageID      string            `json:"imageId"`
	Ready        bool              `json:"ready"`
	RestartCount int               `json:"restartCount"`
	State        string            `json:"state"`
	Reason       string            `json:"reason,omitempty"`
	LastState    string            `json:"lastState,omitempty"`
	LastReason   string            `json:"lastReason,omitempty"`
	LastExitCode *int              `json:"lastExitCode,omitempty"`
	Requests     map[string]string `json:"requests"`
	Limits       map[string]string `json:"limits"`
	Init         bool              `json:"init"`
}

type Event struct {
	Type    string    `json:"type"`
	Reason  string    `json:"reason"`
	Message string    `json:"message"`
	Count   int       `json:"count"`
	Last    time.Time `json:"last"`
}

type Condition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// Pod is one pod in detail.
type Pod struct {
	PodRow
	Namespace  string         `json:"namespace"`
	IP         string         `json:"ip,omitempty"`
	QoS        string         `json:"qos,omitempty"`
	Conditions []Condition    `json:"conditions"`
	Containers []PodContainer `json:"containers"`
	Events     []Event        `json:"events"`
	// Console reports whether the person may open consoles in the pod.
	Console bool `json:"console"`
}

// WorkloadDetail is a workload with its pods and recent events.
type WorkloadDetail struct {
	Workload Workload `json:"workload"`
	Pods     []PodRow `json:"pods"`
	Events   []Event  `json:"events"`
	// Jobs are a CronJob's recent runs, newest first.
	Jobs []Workload `json:"jobs"`
}

func (m *Module) cluster(w http.ResponseWriter, r *http.Request) (environments.Environment, *environments.TLSCredentials, string, bool) {
	e, c, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return e, nil, "", false
	}
	if e.Kind != "kubernetes" {
		platform.Error(w, 400, "This environment is not a Kubernetes cluster")
		return e, nil, "", false
	}
	ns := r.PathValue("ns")
	if !dnsLabel.MatchString(ns) {
		platform.Error(w, 400, "Invalid namespace")
		return e, nil, "", false
	}
	verb := VerbRead
	if strings.HasSuffix(r.URL.Path, "/logs") {
		verb = VerbLogs
	}
	if _, ok := m.allow(w, r, e.ID, verb, ns); !ok {
		return e, nil, "", false
	}
	return e, c, ns, true
}

type meta struct {
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace"`
	Labels            map[string]string `json:"labels"`
	Annotations       map[string]string `json:"annotations"`
	CreationTimestamp time.Time         `json:"creationTimestamp"`
	OwnerReferences   []struct {
		Kind       string `json:"kind"`
		Name       string `json:"name"`
		Controller bool   `json:"controller"`
	} `json:"ownerReferences"`
}

// manager names the controller that owns a manifest, from the labels and
// annotations those tools set.
func manager(m meta) string {
	switch {
	case m.Labels["app.kubernetes.io/managed-by"] == "Helm" || m.Annotations["meta.helm.sh/release-name"] != "":
		return "Helm release " + m.Annotations["meta.helm.sh/release-name"]
	case m.Annotations["argocd.argoproj.io/tracking-id"] != "" || m.Labels["argocd.argoproj.io/instance"] != "":
		return "Argo CD"
	case m.Labels["kustomize.toolkit.fluxcd.io/name"] != "" || m.Labels["helm.toolkit.fluxcd.io/name"] != "":
		return "Flux"
	case m.Labels["app.kubernetes.io/managed-by"] != "" && m.Labels["app.kubernetes.io/managed-by"] != managedValue:
		return m.Labels["app.kubernetes.io/managed-by"]
	}
	return ""
}

type apiWorkload struct {
	Metadata meta `json:"metadata"`
	Spec     struct {
		Replicas *int `json:"replicas"`
		Selector struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
		Template struct {
			Spec struct {
				Containers []struct {
					Image string `json:"image"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
	Status struct {
		Replicas               int         `json:"replicas"`
		ReadyReplicas          int         `json:"readyReplicas"`
		UpdatedReplicas        int         `json:"updatedReplicas"`
		AvailableReplicas      int         `json:"availableReplicas"`
		CurrentRevision        string      `json:"currentRevision"`
		DesiredNumberScheduled int         `json:"desiredNumberScheduled"`
		NumberReady            int         `json:"numberReady"`
		UpdatedNumberScheduled int         `json:"updatedNumberScheduled"`
		NumberAvailable        int         `json:"numberAvailable"`
		Conditions             []Condition `json:"conditions"`
	} `json:"status"`
}

func toWorkload(kind string, a apiWorkload) Workload {
	w := Workload{Kind: kind, Name: a.Metadata.Name, Namespace: a.Metadata.Namespace, Selector: a.Spec.Selector.MatchLabels,
		Manager: manager(a.Metadata), Created: a.Metadata.CreationTimestamp, Images: []string{}, Problems: []string{}, App: appOf(a.Metadata), Stack: a.Metadata.Labels[partOfLabel]}
	if w.Selector == nil {
		w.Selector = map[string]string{}
	}
	for _, c := range a.Spec.Template.Spec.Containers {
		w.Images = append(w.Images, c.Image)
	}
	switch kind {
	case "DaemonSet":
		w.Desired, w.Ready, w.Updated, w.Available = a.Status.DesiredNumberScheduled, a.Status.NumberReady, a.Status.UpdatedNumberScheduled, a.Status.NumberAvailable
	default:
		w.Desired = 1
		if a.Spec.Replicas != nil {
			w.Desired = *a.Spec.Replicas
		}
		w.Ready, w.Updated, w.Available = a.Status.ReadyReplicas, a.Status.UpdatedReplicas, a.Status.AvailableReplicas
	}
	w.Revision = a.Metadata.Annotations["deployment.kubernetes.io/revision"]
	if w.Revision == "" {
		w.Revision = a.Status.CurrentRevision
	}
	for _, c := range a.Status.Conditions {
		if (c.Type == "Available" || c.Type == "Progressing") && c.Status == "False" || c.Type == "ReplicaFailure" && c.Status == "True" {
			w.Problems = append(w.Problems, strings.TrimSpace(c.Reason+": "+c.Message))
		}
	}
	w.State = state(w)
	return w
}

var workloadKinds = []struct{ kind, path string }{{"Deployment", "deployments"}, {"StatefulSet", "statefulsets"}, {"DaemonSet", "daemonsets"}}

type apiPod struct {
	Metadata meta `json:"metadata"`
	Spec     struct {
		NodeName       string `json:"nodeName"`
		InitContainers []struct {
			Name      string `json:"name"`
			Resources struct {
				Requests map[string]string `json:"requests"`
				Limits   map[string]string `json:"limits"`
			} `json:"resources"`
		} `json:"initContainers"`
		Containers []struct {
			Name      string `json:"name"`
			Image     string `json:"image"`
			Resources struct {
				Requests map[string]string `json:"requests"`
				Limits   map[string]string `json:"limits"`
			} `json:"resources"`
		} `json:"containers"`
	} `json:"spec"`
	Status struct {
		Phase      string      `json:"phase"`
		Reason     string      `json:"reason"`
		PodIP      string      `json:"podIP"`
		QOSClass   string      `json:"qosClass"`
		Conditions []Condition `json:"conditions"`
		Statuses   []apiStatus `json:"containerStatuses"`
		Init       []apiStatus `json:"initContainerStatuses"`
	} `json:"status"`
}

type apiState struct {
	Running *struct{} `json:"running"`
	Waiting *struct {
		Reason string `json:"reason"`
	} `json:"waiting"`
	Terminated *struct {
		Reason   string `json:"reason"`
		ExitCode int    `json:"exitCode"`
	} `json:"terminated"`
}

type apiStatus struct {
	Name         string   `json:"name"`
	Image        string   `json:"image"`
	ImageID      string   `json:"imageID"`
	Ready        bool     `json:"ready"`
	RestartCount int      `json:"restartCount"`
	State        apiState `json:"state"`
	LastState    apiState `json:"lastTerminationState"`
}

func describe(s apiState) (state, reason string, code *int) {
	switch {
	case s.Running != nil:
		return "running", "", nil
	case s.Waiting != nil:
		return "waiting", s.Waiting.Reason, nil
	case s.Terminated != nil:
		c := s.Terminated.ExitCode
		return "terminated", s.Terminated.Reason, &c
	}
	return "", "", nil
}

func toRow(p apiPod) PodRow {
	row := PodRow{Name: p.Metadata.Name, Phase: p.Status.Phase, Node: p.Spec.NodeName, Reason: p.Status.Reason, Created: p.Metadata.CreationTimestamp, Labels: p.Metadata.Labels}
	ready := 0
	for _, s := range p.Status.Statuses {
		row.Restarts += s.RestartCount
		if s.Ready {
			ready++
		}
		// A waiting container's reason (CrashLoopBackOff, ImagePullBackOff)
		// says more than the pod phase.
		if st, reason, _ := describe(s.State); st == "waiting" && reason != "" && row.Reason == "" {
			row.Reason = reason
		}
	}
	row.Ready = strconv.Itoa(ready) + "/" + strconv.Itoa(len(p.Spec.Containers))
	for _, o := range p.Metadata.OwnerReferences {
		if o.Controller {
			row.Owner = o.Kind + "/" + o.Name
		}
	}
	return row
}

func matches(labels, selector map[string]string) bool {
	if len(selector) == 0 {
		return false
	}
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}

func (m *Module) namespace(w http.ResponseWriter, r *http.Request) {
	e, c, ns, ok := m.cluster(w, r)
	if !ok {
		return
	}
	out, err := m.ReadNamespace(r.Context(), e, c, ns)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// ReadNamespace lists a namespace's workloads, pods, services, ingresses
// and volume claims.
func (m *Module) ReadNamespace(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string) (Namespace, error) {
	out := Namespace{Name: ns, Workloads: []Workload{}, Pods: []PodRow{}, Services: []Service{}, Ingresses: []Ingress{}, Claims: []Claim{}, ReadAt: time.Now().UTC()}
	base := "/namespaces/" + ns
	for _, k := range workloadKinds {
		var list struct {
			Items []apiWorkload `json:"items"`
		}
		if _, err := m.get(ctx, e, c, "/apis/apps/v1"+base+"/"+k.path, &list); err != nil {
			return out, err
		}
		for _, a := range list.Items {
			out.Workloads = append(out.Workloads, toWorkload(k.kind, a))
		}
	}
	var pods struct {
		Items []apiPod `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1"+base+"/pods?limit=1000", &pods); err != nil {
		return out, err
	}
	for _, p := range pods.Items {
		out.Pods = append(out.Pods, toRow(p))
	}
	var services struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				Type     string            `json:"type"`
				Selector map[string]string `json:"selector"`
				Ports    []struct {
					Port     int    `json:"port"`
					Protocol string `json:"protocol"`
					NodePort int    `json:"nodePort"`
				} `json:"ports"`
			} `json:"spec"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1"+base+"/services", &services); err != nil {
		return out, err
	}
	for _, s := range services.Items {
		svc := Service{Name: s.Metadata.Name, Type: s.Spec.Type, Ports: []string{}, Selector: s.Spec.Selector}
		for _, p := range s.Spec.Ports {
			port := strconv.Itoa(p.Port) + "/" + p.Protocol
			if p.NodePort > 0 {
				port += " (node " + strconv.Itoa(p.NodePort) + ")"
			}
			svc.Ports = append(svc.Ports, port)
		}
		out.Services = append(out.Services, svc)
	}
	// Ingresses and claims are optional: a role may not grant them.
	var ingresses struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				IngressClassName string `json:"ingressClassName"`
				Rules            []struct {
					Host string `json:"host"`
				} `json:"rules"`
			} `json:"spec"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/apis/networking.k8s.io/v1"+base+"/ingresses", &ingresses); err == nil {
		for _, i := range ingresses.Items {
			in := Ingress{Name: i.Metadata.Name, Class: i.Spec.IngressClassName, Hosts: []string{}}
			for _, rule := range i.Spec.Rules {
				if rule.Host != "" {
					in.Hosts = append(in.Hosts, rule.Host)
				}
			}
			out.Ingresses = append(out.Ingresses, in)
		}
	}
	var claims struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				StorageClassName string `json:"storageClassName"`
			} `json:"spec"`
			Status struct {
				Phase    string            `json:"phase"`
				Capacity map[string]string `json:"capacity"`
			} `json:"status"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1"+base+"/persistentvolumeclaims", &claims); err == nil {
		for _, cl := range claims.Items {
			out.Claims = append(out.Claims, Claim{Name: cl.Metadata.Name, Phase: cl.Status.Phase, Capacity: cl.Status.Capacity["storage"], StorageClass: cl.Spec.StorageClassName})
		}
	}
	sort.Slice(out.Workloads, func(i, j int) bool { return out.Workloads[i].Name < out.Workloads[j].Name })
	sort.Slice(out.Pods, func(i, j int) bool { return out.Pods[i].Name < out.Pods[j].Name })
	sort.Slice(out.Services, func(i, j int) bool { return out.Services[i].Name < out.Services[j].Name })
	return out, nil
}

func (m *Module) events(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns, kind, name string) []Event {
	var list struct {
		Items []struct {
			Type           string    `json:"type"`
			Reason         string    `json:"reason"`
			Message        string    `json:"message"`
			Count          int       `json:"count"`
			LastTimestamp  time.Time `json:"lastTimestamp"`
			EventTime      time.Time `json:"eventTime"`
			FirstTimestamp time.Time `json:"firstTimestamp"`
		} `json:"items"`
	}
	selector := url.QueryEscape("involvedObject.kind=" + kind + ",involvedObject.name=" + name)
	out := []Event{}
	if _, err := m.get(ctx, e, c, "/api/v1/namespaces/"+ns+"/events?fieldSelector="+selector, &list); err != nil {
		return out
	}
	for _, ev := range list.Items {
		last := ev.LastTimestamp
		if last.IsZero() {
			last = ev.EventTime
		}
		if last.IsZero() {
			last = ev.FirstTimestamp
		}
		out = append(out, Event{Type: ev.Type, Reason: ev.Reason, Message: ev.Message, Count: max(ev.Count, 1), Last: last})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	if len(out) > 50 {
		out = out[:50]
	}
	return out
}

func (m *Module) workload(w http.ResponseWriter, r *http.Request) {
	e, c, ns, ok := m.cluster(w, r)
	if !ok {
		return
	}
	name, kind := r.PathValue("name"), r.PathValue("kind")
	path := ""
	for _, k := range workloadKinds {
		if k.kind == kind {
			path = k.path
		}
	}
	if kind == "Job" || kind == "CronJob" {
		path = strings.ToLower(kind) + "s"
	}
	if path == "" || !dnsName.MatchString(name) {
		platform.Error(w, 400, "Unknown workload")
		return
	}
	out := WorkloadDetail{Pods: []PodRow{}, Jobs: []Workload{}}
	selectors := []map[string]string{}
	switch kind {
	case "Job":
		var j apiJob
		if _, err := m.get(r.Context(), e, c, "/apis/batch/v1/namespaces/"+ns+"/jobs/"+name, &j); err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		out.Workload = fromJob(j)
		out.Workload.State = state(out.Workload)
		selectors = append(selectors, map[string]string{"job-name": name})
	case "CronJob":
		var cj apiCronJob
		if _, err := m.get(r.Context(), e, c, "/apis/batch/v1/namespaces/"+ns+"/cronjobs/"+name, &cj); err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		out.Workload = fromCronJob(cj)
		out.Workload.State = state(out.Workload)
		// Its recent Jobs, newest first, and their pods.
		var jobs struct {
			Items []apiJob `json:"items"`
		}
		if _, err := m.get(r.Context(), e, c, "/apis/batch/v1/namespaces/"+ns+"/jobs", &jobs); err == nil {
			for _, j := range jobs.Items {
				if jw := fromJob(j); jw.Owner == "CronJob/"+name {
					jw.State = state(jw)
					out.Jobs = append(out.Jobs, jw)
				}
			}
		}
		sort.Slice(out.Jobs, func(i, j int) bool { return out.Jobs[i].Created.After(out.Jobs[j].Created) })
		for _, j := range out.Jobs {
			selectors = append(selectors, map[string]string{"job-name": j.Name})
		}
	default:
		var a apiWorkload
		if _, err := m.get(r.Context(), e, c, "/apis/apps/v1/namespaces/"+ns+"/"+path+"/"+name, &a); err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		out.Workload = toWorkload(kind, a)
		if len(out.Workload.Selector) > 0 {
			selectors = append(selectors, out.Workload.Selector)
		}
	}
	for _, sel := range selectors {
		var pods struct {
			Items []apiPod `json:"items"`
		}
		if _, err := m.get(r.Context(), e, c, "/api/v1/namespaces/"+ns+"/pods?labelSelector="+labelSelector(sel), &pods); err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		for _, p := range pods.Items {
			if matches(p.Metadata.Labels, sel) {
				out.Pods = append(out.Pods, toRow(p))
			}
		}
	}
	sort.Slice(out.Pods, func(i, j int) bool { return out.Pods[i].Name < out.Pods[j].Name })
	out.Events = m.events(r.Context(), e, c, ns, kind, name)
	platform.JSON(w, 200, out)
}

func (m *Module) pod(w http.ResponseWriter, r *http.Request) {
	e, c, ns, ok := m.cluster(w, r)
	if !ok {
		return
	}
	name := r.PathValue("pod")
	if !dnsName.MatchString(name) {
		platform.Error(w, 400, "Invalid pod name")
		return
	}
	var p apiPod
	if _, err := m.get(r.Context(), e, c, "/api/v1/namespaces/"+ns+"/pods/"+name, &p); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out := Pod{PodRow: toRow(p), Namespace: ns, IP: p.Status.PodIP, QoS: p.Status.QOSClass, Conditions: p.Status.Conditions, Containers: []PodContainer{}}
	if out.Conditions == nil {
		out.Conditions = []Condition{}
	}
	statuses := map[string]apiStatus{}
	for _, s := range append(p.Status.Statuses, p.Status.Init...) {
		statuses[s.Name] = s
	}
	add := func(name, image string, req, lim map[string]string, init bool) {
		s := statuses[name]
		pc := PodContainer{Name: name, Image: image, ImageID: s.ImageID, Ready: s.Ready, RestartCount: s.RestartCount, Requests: req, Limits: lim, Init: init}
		if pc.Requests == nil {
			pc.Requests = map[string]string{}
		}
		if pc.Limits == nil {
			pc.Limits = map[string]string{}
		}
		pc.State, pc.Reason, _ = describe(s.State)
		pc.LastState, pc.LastReason, pc.LastExitCode = describe(s.LastState)
		out.Containers = append(out.Containers, pc)
	}
	for _, ic := range p.Spec.InitContainers {
		add(ic.Name, statuses[ic.Name].Image, ic.Resources.Requests, ic.Resources.Limits, true)
	}
	for _, ct := range p.Spec.Containers {
		add(ct.Name, ct.Image, ct.Resources.Requests, ct.Resources.Limits, false)
	}
	out.Events = m.events(r.Context(), e, c, ns, "Pod", name)
	out.Console = m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID).Can(VerbExec, ns) && m.containerTerminals(r.Context()) && e.Security.CheckTerminal(e.Name) == nil && !strings.HasPrefix(e.Endpoint, "agent://")
	platform.JSON(w, 200, out)
}

// podLogs reads one container's log in a pod, or its previous instance's
// after a restart, with the same options, search and role rule as Docker
// logs.
func (m *Module) podLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := settings.Require(w, r, m.DB, func(g settings.General) string { return g.LogsRole }, "Logs"); !ok {
		return
	}
	e, c, ns, ok := m.cluster(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	pod, container := r.PathValue("pod"), q.Get("container")
	if !dnsName.MatchString(pod) || !dnsLabel.MatchString(container) {
		platform.Error(w, 400, "Name the pod and container")
		return
	}
	o, err := containers.ParseLogOptions(q)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Timestamps are always read, so lines sort and the range applies;
	// FormatLogs drops them when not wanted.
	path := "/api/v1/namespaces/" + ns + "/pods/" + pod + "/log?container=" + url.QueryEscape(container) + "&tailLines=" + strconv.Itoa(o.Tail) + "&timestamps=true"
	if !o.Since.IsZero() {
		path += "&sinceSeconds=" + strconv.Itoa(max(1, int(time.Since(o.Since).Seconds())))
	}
	if q.Get("previous") == "true" {
		path += "&previous=true"
	}
	var text string
	if _, err := m.get(r.Context(), e, c, path, &text); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	lines := []containers.LogLine{}
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if line == "" {
			continue
		}
		at, rest, ok := strings.Cut(line, " ")
		if !ok || len(at) < 20 || at[4] != '-' {
			at, rest = "", line
		}
		lines = append(lines, containers.LogLine{At: at, Text: rest})
	}
	platform.JSON(w, 200, containers.FormatLogs(lines, o, len(lines) >= o.Tail))
}
