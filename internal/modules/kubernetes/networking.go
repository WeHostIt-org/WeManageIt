package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Networking: Services and Ingresses from forms, the cluster's ingress
// classes, and the rules a cluster administrator sets for them (which
// classes, where, by whom, and whether load balancers may be used).

// ServicePort is one port of a Service form.
type ServicePort struct {
	Name       string `json:"name"`
	Port       int    `json:"port"`
	TargetPort string `json:"targetPort"`
	Protocol   string `json:"protocol"`
	NodePort   int    `json:"nodePort"`
}

// ServiceInput describes a Service. Selector picks the pods it sends
// traffic to; ExternalName services name a DNS name instead.
type ServiceInput struct {
	Name         string            `json:"name"`
	Type         string            `json:"type"`
	Selector     map[string]string `json:"selector"`
	Ports        []ServicePort     `json:"ports"`
	ExternalName string            `json:"externalName"`
	Labels       map[string]string `json:"labels"`
}

// IngressRule routes one host and path to a Service port.
type IngressRule struct {
	Host     string `json:"host"`
	Path     string `json:"path"`
	PathType string `json:"pathType"`
	Service  string `json:"service"`
	Port     string `json:"port"`
}

// IngressTLS serves hosts with the certificate in a TLS Secret.
type IngressTLS struct {
	Hosts  []string `json:"hosts"`
	Secret string   `json:"secret"`
}

type IngressInput struct {
	Name        string            `json:"name"`
	Class       string            `json:"class"`
	Rules       []IngressRule     `json:"rules"`
	TLS         []IngressTLS      `json:"tls"`
	Annotations map[string]string `json:"annotations"`
	Labels      map[string]string `json:"labels"`
}

var hostname = regexp.MustCompile(`^(\*\.)?[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?(\.[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)*$`)
var portName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,13}[a-z0-9])?$`)

func (s ServiceInput) object(ns string) (map[string]any, error) {
	if !dnsLabel.MatchString(s.Name) {
		return nil, errors.New("A Service name is lower-case letters, digits and dashes, up to 63 characters")
	}
	if err := validLabels(s.Labels); err != nil {
		return nil, err
	}
	spec := map[string]any{}
	switch s.Type {
	case "ClusterIP", "NodePort", "LoadBalancer", "":
		spec["type"] = firstOf(s.Type, "ClusterIP")
		if len(s.Ports) == 0 || len(s.Ports) > 50 {
			return nil, errors.New("A Service needs 1 to 50 ports")
		}
		if err := validLabels(s.Selector); err != nil {
			return nil, err
		}
		if len(s.Selector) > 0 {
			spec["selector"] = anyMap(s.Selector)
		}
		ports := []any{}
		seen := map[string]bool{}
		for _, p := range s.Ports {
			proto := firstOf(p.Protocol, "TCP")
			if p.Port < 1 || p.Port > 65535 || (proto != "TCP" && proto != "UDP" && proto != "SCTP") {
				return nil, fmt.Errorf("Port %d/%s is not a valid port and protocol", p.Port, proto)
			}
			if p.Name != "" && !portName.MatchString(p.Name) {
				return nil, fmt.Errorf("Port name %q is lower-case letters, digits and dashes, up to 15", p.Name)
			}
			if len(s.Ports) > 1 && p.Name == "" {
				return nil, errors.New("Name every port when there are several")
			}
			key := strconv.Itoa(p.Port) + proto
			if seen[key] {
				return nil, fmt.Errorf("Port %d/%s appears twice", p.Port, proto)
			}
			seen[key] = true
			port := map[string]any{"port": p.Port, "protocol": proto}
			if p.Name != "" {
				port["name"] = p.Name
			}
			if p.TargetPort != "" {
				if n, err := strconv.Atoi(p.TargetPort); err == nil {
					if n < 1 || n > 65535 {
						return nil, fmt.Errorf("Target port %d is out of range", n)
					}
					port["targetPort"] = n
				} else if portName.MatchString(p.TargetPort) {
					port["targetPort"] = p.TargetPort
				} else {
					return nil, fmt.Errorf("Target port %q is a number or a container port name", p.TargetPort)
				}
			}
			if p.NodePort != 0 {
				if spec["type"] == "ClusterIP" || p.NodePort < 30000 || p.NodePort > 32767 {
					return nil, errors.New("Node ports are 30000-32767, on NodePort and LoadBalancer Services")
				}
				port["nodePort"] = p.NodePort
			}
			ports = append(ports, port)
		}
		spec["ports"] = ports
	case "ExternalName":
		if !hostname.MatchString(s.ExternalName) || strings.HasPrefix(s.ExternalName, "*") {
			return nil, errors.New("An ExternalName Service needs a DNS name")
		}
		spec["type"], spec["externalName"] = "ExternalName", s.ExternalName
	default:
		return nil, errors.New("type is ClusterIP, NodePort, LoadBalancer or ExternalName")
	}
	md := map[string]any{"name": s.Name, "namespace": ns}
	if len(s.Labels) > 0 {
		md["labels"] = anyMap(s.Labels)
	}
	return map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": md, "spec": spec}, nil
}

func (in IngressInput) object(ns string) (map[string]any, error) {
	if !dnsName.MatchString(in.Name) {
		return nil, errors.New("An Ingress name is lower-case letters, digits, dashes and dots")
	}
	if err := validLabels(in.Labels); err != nil {
		return nil, err
	}
	if in.Class != "" && !dnsName.MatchString(in.Class) {
		return nil, errors.New("Invalid ingress class")
	}
	if len(in.Rules) == 0 || len(in.Rules) > 100 {
		return nil, errors.New("An Ingress needs 1 to 100 routes")
	}
	rules := []any{}
	byHost := map[string][]any{}
	hosts := []string{}
	for _, r := range in.Rules {
		if r.Host != "" && !hostname.MatchString(r.Host) {
			return nil, fmt.Errorf("%q is not a host name", r.Host)
		}
		path := firstOf(r.Path, "/")
		if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " \t\n") {
			return nil, fmt.Errorf("Path %q must start with /", path)
		}
		pt := firstOf(r.PathType, "Prefix")
		if pt != "Prefix" && pt != "Exact" && pt != "ImplementationSpecific" {
			return nil, errors.New("pathType is Prefix, Exact or ImplementationSpecific")
		}
		if !dnsLabel.MatchString(r.Service) {
			return nil, errors.New("Each route names a Service")
		}
		port := map[string]any{}
		if n, err := strconv.Atoi(r.Port); err == nil && n > 0 && n < 65536 {
			port["number"] = n
		} else if portName.MatchString(r.Port) {
			port["name"] = r.Port
		} else {
			return nil, fmt.Errorf("Route to %s needs a Service port", r.Service)
		}
		if _, ok := byHost[r.Host]; !ok {
			hosts = append(hosts, r.Host)
		}
		byHost[r.Host] = append(byHost[r.Host], map[string]any{"path": path, "pathType": pt, "backend": map[string]any{"service": map[string]any{"name": r.Service, "port": port}}})
	}
	for _, h := range hosts {
		rule := map[string]any{"http": map[string]any{"paths": byHost[h]}}
		if h != "" {
			rule["host"] = h
		}
		rules = append(rules, rule)
	}
	spec := map[string]any{"rules": rules}
	if in.Class != "" {
		spec["ingressClassName"] = in.Class
	}
	if len(in.TLS) > 0 {
		tls := []any{}
		for _, t := range in.TLS {
			if t.Secret != "" && !dnsName.MatchString(t.Secret) {
				return nil, errors.New("TLS names a Secret in the namespace")
			}
			list := []any{}
			for _, h := range t.Hosts {
				if !hostname.MatchString(h) {
					return nil, fmt.Errorf("%q is not a host name", h)
				}
				list = append(list, h)
			}
			entry := map[string]any{"hosts": list}
			if t.Secret != "" {
				entry["secretName"] = t.Secret
			}
			tls = append(tls, entry)
		}
		spec["tls"] = tls
	}
	md := map[string]any{"name": in.Name, "namespace": ns}
	if len(in.Labels) > 0 {
		md["labels"] = anyMap(in.Labels)
	}
	if len(in.Annotations) > 0 {
		if len(in.Annotations) > 50 {
			return nil, errors.New("At most 50 annotations")
		}
		for k := range in.Annotations {
			if !labelKey.MatchString(k) {
				return nil, fmt.Errorf("Annotation %q is not a valid key", k)
			}
		}
		md["annotations"] = anyMap(in.Annotations)
	}
	return map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": md, "spec": spec}, nil
}

// IngressClass is an ingress controller class the cluster offers.
type IngressClass struct {
	Name       string `json:"name"`
	Controller string `json:"controller"`
	Default    bool   `json:"default"`
	// Allowed says whether people below cluster administrator may use it
	// (in at least one namespace).
	Allowed bool `json:"allowed"`
}

func (m *Module) ingressClasses(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) ([]IngressClass, error) {
	var list struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				Controller string `json:"controller"`
			} `json:"spec"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/apis/networking.k8s.io/v1/ingressclasses", &list); err != nil {
		return nil, err
	}
	out := []IngressClass{}
	for _, i := range list.Items {
		out = append(out, IngressClass{Name: i.Metadata.Name, Controller: i.Spec.Controller, Default: i.Metadata.Annotations["ingressclass.kubernetes.io/is-default-class"] == "true"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *Module) listIngressClasses(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if !a.Any() {
		platform.Error(w, 403, "You have no access to this cluster")
		return
	}
	out, err := m.ingressClasses(r.Context(), e, c)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	s := a.Settings
	for i := range out {
		out[i].Allowed = len(s.IngressClasses) == 0 || slices.Contains(s.IngressClasses, out[i].Name)
	}
	platform.JSON(w, 200, out)
}

// classesIn are the ingress classes allowed in a namespace: nil when any
// class is, an empty list when Ingress is not available there.
func classesIn(s ClusterSettings, ns string) []string {
	if list, ok := s.IngressNamespaces[ns]; ok {
		return list
	}
	if len(s.IngressClasses) == 0 {
		return nil
	}
	return s.IngressClasses
}

// networkRules checks Services and Ingresses against the cluster's rules.
// Cluster administrators are bound only by the ingress class lists.
func (m *Module) networkRules(ctx context.Context, env string, a Access, objects []map[string]any) error {
	s := a.Settings
	var defaultClass *string
	for _, o := range objects {
		_, kind, _, name := identity(o)
		ns := objectNamespace(o)
		spec := obj(o["spec"])
		switch kind {
		case "Service":
			t := str(spec["type"])
			if t == "LoadBalancer" && s.BlockLoadBalancers && !a.Can(VerbManage, ns) {
				return fmt.Errorf("Service %s: external load balancers are not allowed in this cluster", name)
			}
			if t == "NodePort" && s.BlockNodePorts && !a.Can(VerbManage, ns) {
				return fmt.Errorf("Service %s: node ports are not allowed in this cluster", name)
			}
		case "Ingress":
			if s.IngressAdminOnly && !a.Can(VerbManage, ns) {
				return fmt.Errorf("Ingress %s: only cluster administrators create Ingresses in this cluster", name)
			}
			allowed := classesIn(s, ns)
			if allowed == nil {
				continue
			}
			if len(allowed) == 0 {
				return fmt.Errorf("Ingress %s: Ingress is not available in namespace %s", name, ns)
			}
			class := str(spec["ingressClassName"])
			if class == "" {
				class = str(obj(obj(o["metadata"])["annotations"])["kubernetes.io/ingress.class"])
			}
			if class == "" {
				if defaultClass == nil {
					d := ""
					if e, c, err := m.Environments.Get(ctx, env); err == nil {
						if list, err := m.ingressClasses(ctx, e, c); err == nil {
							for _, ic := range list {
								if ic.Default {
									d = ic.Name
								}
							}
						}
					}
					defaultClass = &d
				}
				class = *defaultClass
			}
			if !slices.Contains(allowed, class) {
				what := "the cluster default class"
				if class != "" {
					what = "class " + class
				}
				if class == "" {
					what = "no class (the cluster has no default)"
				}
				return fmt.Errorf("Ingress %s uses %s; %s allows %s", name, what, "namespace "+ns, strings.Join(allowed, ", "))
			}
		}
	}
	return nil
}

// formObject resolves the namespace and checks deploy for a form.
func (m *Module) formScope(w http.ResponseWriter, r *http.Request) (environments.Environment, *environments.TLSCredentials, string, Access, bool) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return e, c, "", Access{}, false
	}
	ns := r.PathValue("ns")
	if !dnsLabel.MatchString(ns) {
		platform.Error(w, 400, "Invalid namespace")
		return e, c, "", Access{}, false
	}
	a, ok := m.allow(w, r, e.ID, VerbDeploy, ns)
	return e, c, ns, a, ok
}

// saveForm applies one object built from a form: create refuses an
// existing name; update needs it to exist and not be controller-managed.
func (m *Module) saveForm(w http.ResponseWriter, r *http.Request, e environments.Environment, c *environments.TLSCredentials, a Access, o map[string]any, create bool) {
	apiVersion, kind, ns, name := identity(o)
	existing, _, err := m.readObject(r.Context(), e, c, apiVersion, kind, ns, name)
	switch {
	case create && err == nil:
		platform.Error(w, 409, kind+" "+name+" already exists")
		return
	case !create && err != nil:
		platform.Error(w, 404, kind+" not found")
		return
	case !create && manager(metaOf(existing)) != "" && r.URL.Query().Get("override") != "true":
		platform.Error(w, 409, kind+" "+name+" is managed by "+manager(metaOf(existing))+"; change it there, or confirm the override")
		return
	}
	if err := m.checkObjects(r.Context(), e.ID, a, []map[string]any{o}); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if _, err := m.ApplyObjects(r.Context(), e.ID, []map[string]any{o}, ApplyOptions{}, io.Discard); err != nil {
		platform.Error(w, writeStatus(err), err.Error())
		return
	}
	action := "update"
	if create {
		action = "create"
	}
	m.auditDetails(r, "kubernetes."+strings.ToLower(kind)+"."+action, e.ID, o)
	platform.JSON(w, 200, map[string]string{"name": name})
}

func (m *Module) saveService(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.formScope(w, r)
	if !ok {
		return
	}
	var in ServiceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	create := r.Method == "POST"
	if !create {
		in.Name = r.PathValue("name")
	}
	o, err := in.object(ns)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.saveForm(w, r, e, c, a, o, create)
}

func (m *Module) saveIngress(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.formScope(w, r)
	if !ok {
		return
	}
	var in IngressInput
	if !platform.Decode(w, r, &in) {
		return
	}
	create := r.Method == "POST"
	if !create {
		in.Name = r.PathValue("name")
	}
	o, err := in.object(ns)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.saveForm(w, r, e, c, a, o, create)
}

// serviceForm reads a Service back into its form.
func serviceForm(o map[string]any) ServiceInput {
	md, spec := metaOf(o), obj(o["spec"])
	in := ServiceInput{Name: md.Name, Type: firstOf(str(spec["type"]), "ClusterIP"), Selector: map[string]string{}, Ports: []ServicePort{}, ExternalName: str(spec["externalName"]), Labels: md.Labels}
	for k, v := range obj(spec["selector"]) {
		in.Selector[k] = str(v)
	}
	for _, p := range list(spec["ports"]) {
		pm := obj(p)
		port := ServicePort{Name: str(pm["name"]), Protocol: firstOf(str(pm["protocol"]), "TCP"), Port: num(pm["port"]), NodePort: num(pm["nodePort"])}
		switch t := pm["targetPort"].(type) {
		case string:
			port.TargetPort = t
		case float64:
			port.TargetPort = strconv.Itoa(int(t))
		}
		in.Ports = append(in.Ports, port)
	}
	return in
}

func ingressForm(o map[string]any) IngressInput {
	md, spec := metaOf(o), obj(o["spec"])
	in := IngressInput{Name: md.Name, Class: str(spec["ingressClassName"]), Rules: []IngressRule{}, TLS: []IngressTLS{}, Annotations: md.Annotations, Labels: md.Labels}
	for _, rule := range list(spec["rules"]) {
		for _, p := range list(obj(obj(rule)["http"])["paths"]) {
			svc := obj(obj(obj(p)["backend"])["service"])
			port := str(obj(svc["port"])["name"])
			if n := num(obj(svc["port"])["number"]); n > 0 {
				port = strconv.Itoa(n)
			}
			in.Rules = append(in.Rules, IngressRule{Host: str(obj(rule)["host"]), Path: str(obj(p)["path"]), PathType: str(obj(p)["pathType"]), Service: str(svc["name"]), Port: port})
		}
	}
	for _, t := range list(spec["tls"]) {
		hosts := []string{}
		for _, h := range list(obj(t)["hosts"]) {
			hosts = append(hosts, str(h))
		}
		in.TLS = append(in.TLS, IngressTLS{Hosts: hosts, Secret: str(obj(t)["secretName"])})
	}
	return in
}

func num(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	}
	return 0
}

// readForm returns a Service or Ingress in its form shape.
func (m *Module) readForm(w http.ResponseWriter, r *http.Request) {
	e, c, ns, name, _, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	kind := map[bool]string{true: "Service", false: "Ingress"}[strings.Contains(r.URL.Path, "/services/")]
	o, _, err := m.readObject(r.Context(), e, c, kindVersions[kind], kind, ns, name)
	if err != nil {
		platform.Error(w, 404, kind+" not found")
		return
	}
	out := map[string]any{"manager": manager(metaOf(o))}
	if kind == "Service" {
		out["service"] = serviceForm(o)
	} else {
		out["ingress"] = ingressForm(o)
	}
	platform.JSON(w, 200, out)
}
