package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// Metrics: current usage from the Kubernetes Metrics API (metrics-server),
// sampled every minute so charts have history, and node resources from
// the node objects and the pods on them. A cluster can also name a
// Prometheus server; its charts then come from Prometheus.

const metricsSchema = `CREATE TABLE IF NOT EXISTS kube_metrics(environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 at timestamptz NOT NULL,scope text NOT NULL,cpu double precision NOT NULL,memory bigint NOT NULL,PRIMARY KEY(environment_id,scope,at));
CREATE INDEX IF NOT EXISTS kube_metrics_at ON kube_metrics(at);
CREATE TABLE IF NOT EXISTS kube_prometheus(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,url text NOT NULL,
 token text NOT NULL DEFAULT '',ca text NOT NULL DEFAULT '',updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());`

// NodeResources is a node's capacity, what pods ask for and use.
type NodeResources struct {
	Name           string    `json:"name"`
	Ready          bool      `json:"ready"`
	Unschedulable  bool      `json:"unschedulable"`
	Roles          []string  `json:"roles"`
	Conditions     []string  `json:"conditions"`
	Taints         []string  `json:"taints"`
	CPU            float64   `json:"cpu"`
	Memory         int64     `json:"memory"`
	Pods           int       `json:"pods"`
	PodLimit       int       `json:"podLimit"`
	RequestCPU     float64   `json:"requestCpu"`
	RequestMemory  int64     `json:"requestMemory"`
	LimitCPU       float64   `json:"limitCpu"`
	LimitMemory    int64     `json:"limitMemory"`
	UsageCPU       *float64  `json:"usageCpu"`
	UsageMemory    *int64    `json:"usageMemory"`
	KubeletVersion string    `json:"kubeletVersion"`
	Created        time.Time `json:"created"`
}

// ClusterResources is the whole cluster's resources and where the usage
// figures come from.
type ClusterResources struct {
	Nodes []NodeResources `json:"nodes"`
	// Metrics is "metrics-server" when the Metrics API answered, or "".
	Metrics    string             `json:"metrics"`
	Namespaces []NamespaceUsage   `json:"namespaces"`
	Prometheus *PrometheusSetting `json:"prometheus"`
	ReadAt     time.Time          `json:"readAt"`
}

// NamespaceUsage is what one namespace's pods ask for and use.
type NamespaceUsage struct {
	Name          string   `json:"name"`
	Pods          int      `json:"pods"`
	RequestCPU    float64  `json:"requestCpu"`
	RequestMemory int64    `json:"requestMemory"`
	UsageCPU      *float64 `json:"usageCpu"`
	UsageMemory   *int64   `json:"usageMemory"`
}

// PrometheusSetting is a cluster's Prometheus server, without its token.
type PrometheusSetting struct {
	URL      string `json:"url"`
	HasToken bool   `json:"hasToken"`
	HasCA    bool   `json:"hasCA"`
}

type usage struct {
	cpu    float64
	memory int64
}

// readUsage reads node and pod usage from the Metrics API.
func (m *Module) readUsage(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) (map[string]usage, map[string]usage, error) {
	var nodes struct {
		Items []struct {
			Metadata meta              `json:"metadata"`
			Usage    map[string]string `json:"usage"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/apis/metrics.k8s.io/v1beta1/nodes", &nodes); err != nil {
		return nil, nil, err
	}
	byNode := map[string]usage{}
	for _, n := range nodes.Items {
		byNode[n.Metadata.Name] = usage{cpu(n.Usage["cpu"]), bytes(n.Usage["memory"])}
	}
	var pods struct {
		Items []struct {
			Metadata   meta `json:"metadata"`
			Containers []struct {
				Usage map[string]string `json:"usage"`
			} `json:"containers"`
		} `json:"items"`
	}
	byNS := map[string]usage{}
	if _, err := m.get(ctx, e, c, "/apis/metrics.k8s.io/v1beta1/pods", &pods); err == nil {
		for _, p := range pods.Items {
			u := byNS[p.Metadata.Namespace]
			for _, ct := range p.Containers {
				u.cpu += cpu(ct.Usage["cpu"])
				u.memory += bytes(ct.Usage["memory"])
			}
			byNS[p.Metadata.Namespace] = u
		}
	}
	return byNode, byNS, nil
}

// ReadResources collects node resources, requests from pods and usage.
func (m *Module) ReadResources(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) (ClusterResources, error) {
	out := ClusterResources{Nodes: []NodeResources{}, Namespaces: []NamespaceUsage{}, ReadAt: time.Now().UTC()}
	var nodes struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				Unschedulable bool `json:"unschedulable"`
				Taints        []struct {
					Key, Value, Effect string
				} `json:"taints"`
			} `json:"spec"`
			Status struct {
				Capacity    map[string]string `json:"capacity"`
				Allocatable map[string]string `json:"allocatable"`
				Conditions  []struct{ Type, Status string }
				NodeInfo    struct {
					KubeletVersion string `json:"kubeletVersion"`
				} `json:"nodeInfo"`
			} `json:"status"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1/nodes", &nodes); err != nil {
		return out, err
	}
	index := map[string]int{}
	for _, n := range nodes.Items {
		alloc := n.Status.Allocatable
		if len(alloc) == 0 {
			alloc = n.Status.Capacity
		}
		limit, _ := strconv.Atoi(alloc["pods"])
		node := NodeResources{Name: n.Metadata.Name, Unschedulable: n.Spec.Unschedulable, Roles: []string{}, Conditions: []string{}, Taints: []string{},
			CPU: cpu(alloc["cpu"]), Memory: bytes(alloc["memory"]), PodLimit: limit, KubeletVersion: n.Status.NodeInfo.KubeletVersion, Created: n.Metadata.CreationTimestamp}
		for label := range n.Metadata.Labels {
			if role, ok := strings.CutPrefix(label, "node-role.kubernetes.io/"); ok && role != "" {
				node.Roles = append(node.Roles, role)
			}
		}
		sort.Strings(node.Roles)
		for _, cond := range n.Status.Conditions {
			switch {
			case cond.Type == "Ready":
				node.Ready = cond.Status == "True"
			case cond.Status == "True":
				node.Conditions = append(node.Conditions, cond.Type)
			}
		}
		for _, t := range n.Spec.Taints {
			node.Taints = append(node.Taints, strings.TrimSuffix(t.Key+"="+t.Value, "=")+":"+t.Effect)
		}
		index[node.Name] = len(out.Nodes)
		out.Nodes = append(out.Nodes, node)
	}
	sort.SliceStable(out.Nodes, func(i, j int) bool { return out.Nodes[i].Name < out.Nodes[j].Name })
	for i, n := range out.Nodes {
		index[n.Name] = i
	}
	var pods struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Spec     struct {
				NodeName   string `json:"nodeName"`
				Containers []struct {
					Resources struct {
						Requests map[string]string `json:"requests"`
						Limits   map[string]string `json:"limits"`
					} `json:"resources"`
				} `json:"containers"`
			} `json:"spec"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	nsIndex := map[string]*NamespaceUsage{}
	if _, err := m.get(ctx, e, c, "/api/v1/pods?limit=5000", &pods); err == nil {
		for _, p := range pods.Items {
			if p.Status.Phase == "Succeeded" || p.Status.Phase == "Failed" {
				continue
			}
			nu := nsIndex[p.Metadata.Namespace]
			if nu == nil {
				nu = &NamespaceUsage{Name: p.Metadata.Namespace}
				nsIndex[p.Metadata.Namespace] = nu
			}
			nu.Pods++
			i, ok := index[p.Spec.NodeName]
			for _, ct := range p.Spec.Containers {
				rq, lm := ct.Resources.Requests, ct.Resources.Limits
				nu.RequestCPU += cpu(rq["cpu"])
				nu.RequestMemory += bytes(rq["memory"])
				if ok {
					n := &out.Nodes[i]
					n.RequestCPU += cpu(rq["cpu"])
					n.RequestMemory += bytes(rq["memory"])
					n.LimitCPU += cpu(lm["cpu"])
					n.LimitMemory += bytes(lm["memory"])
				}
			}
			if ok {
				out.Nodes[i].Pods++
			}
		}
	}
	if byNode, byNS, err := m.readUsage(ctx, e, c); err == nil {
		out.Metrics = "metrics-server"
		for i := range out.Nodes {
			if u, ok := byNode[out.Nodes[i].Name]; ok {
				cp, mem := round(u.cpu), u.memory
				out.Nodes[i].UsageCPU, out.Nodes[i].UsageMemory = &cp, &mem
			}
		}
		for ns, u := range byNS {
			nu := nsIndex[ns]
			if nu == nil {
				nu = &NamespaceUsage{Name: ns}
				nsIndex[ns] = nu
			}
			cp, mem := round(u.cpu), u.memory
			nu.UsageCPU, nu.UsageMemory = &cp, &mem
		}
	}
	for _, nu := range nsIndex {
		nu.RequestCPU = round(nu.RequestCPU)
		out.Namespaces = append(out.Namespaces, *nu)
	}
	sort.Slice(out.Namespaces, func(i, j int) bool { return out.Namespaces[i].Name < out.Namespaces[j].Name })
	for i := range out.Nodes {
		n := &out.Nodes[i]
		n.RequestCPU, n.LimitCPU = round(n.RequestCPU), round(n.LimitCPU)
	}
	return out, nil
}

func round(v float64) float64 { return math.Round(v*1000) / 1000 }

func (m *Module) resources(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if !a.Any() {
		platform.Error(w, 403, "You have no access to this cluster")
		return
	}
	out, err := m.ReadResources(r.Context(), e, c)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out.Namespaces = keep(a, out.Namespaces, func(n NamespaceUsage) string { return n.Name })
	if p := m.prometheus(r.Context(), e.ID); p != nil {
		out.Prometheus = &PrometheusSetting{URL: p.URL, HasToken: p.token != "", HasCA: p.ca != ""}
	}
	platform.JSON(w, 200, out)
}

// sampleMetrics stores one sample per cluster, node and namespace for
// every Kubernetes cluster whose Metrics API answers, and drops samples
// older than a week.
func (m *Module) sampleMetrics(ctx context.Context) {
	if m.Environments == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments WHERE kind='kubernetes'`)
	if err != nil {
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	at := m.now().UTC().Truncate(time.Minute)
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		e, c, err := m.Environments.Get(ctx, id)
		if err != nil {
			continue
		}
		byNode, byNS, err := m.readUsage(ctx, e, c)
		if err != nil {
			continue
		}
		total := usage{}
		rows := [][]any{}
		for n, u := range byNode {
			total.cpu += u.cpu
			total.memory += u.memory
			rows = append(rows, []any{e.ID, at, "node:" + n, u.cpu, u.memory})
		}
		for ns, u := range byNS {
			rows = append(rows, []any{e.ID, at, "ns:" + ns, u.cpu, u.memory})
		}
		rows = append(rows, []any{e.ID, at, "cluster", total.cpu, total.memory})
		for _, row := range rows {
			_, _ = m.DB.Exec(ctx, `INSERT INTO kube_metrics(environment_id,at,scope,cpu,memory) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, row...)
		}
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM kube_metrics WHERE at < now() - interval '7 days'`)
}

// MetricPoint is one sample of a series.
type MetricPoint struct {
	At    time.Time `json:"at"`
	Value *float64  `json:"value"`
}

// MetricSeries are CPU (cores) and memory (bytes) over time, with the
// capacity they are measured against when known.
type MetricSeries struct {
	Source   string        `json:"source"`
	CPU      []MetricPoint `json:"cpu"`
	Memory   []MetricPoint `json:"memory"`
	CPUMax   float64       `json:"cpuMax"`
	MemMax   int64         `json:"memoryMax"`
	Problems []string      `json:"problems"`
}

var ranges = map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}

func (m *Module) metricSeries(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	scopeName, name := firstOf(q.Get("scope"), "cluster"), q.Get("name")
	span, okRange := ranges[firstOf(q.Get("range"), "1h")]
	if !okRange {
		platform.Error(w, 400, "range is 1h, 6h, 24h or 7d")
		return
	}
	verb, ns := VerbRead, ""
	switch scopeName {
	case "cluster":
	case "node":
		if !dnsName.MatchString(name) {
			platform.Error(w, 400, "Name the node")
			return
		}
	case "namespace":
		if !dnsLabel.MatchString(name) {
			platform.Error(w, 400, "Name the namespace")
			return
		}
		ns = name
	case "pod":
		pns, pod, _ := strings.Cut(name, "/")
		if !dnsLabel.MatchString(pns) || !dnsName.MatchString(pod) {
			platform.Error(w, 400, "Name the pod as namespace/pod")
			return
		}
		ns = pns
	default:
		platform.Error(w, 400, "scope is cluster, node, namespace or pod")
		return
	}
	a, ok := m.allow(w, r, e.ID, verb, ns)
	if !ok {
		return
	}
	_ = a
	out := MetricSeries{CPU: []MetricPoint{}, Memory: []MetricPoint{}, Problems: []string{}}
	end := m.now().UTC()
	start := end.Add(-span)
	if p := m.prometheus(r.Context(), e.ID); p != nil {
		if err := m.promSeries(r.Context(), *p, scopeName, name, start, end, &out); err == nil {
			out.Source = "prometheus"
			m.capacityOf(r.Context(), e, c, scopeName, name, &out)
			platform.JSON(w, 200, out)
			return
		} else {
			out.Problems = append(out.Problems, "Prometheus: "+err.Error())
		}
	}
	if scopeName == "pod" {
		out.Problems = append(out.Problems, "Pod history needs Prometheus; WeManageIt samples clusters, nodes and namespaces")
		platform.JSON(w, 200, out)
		return
	}
	key := map[string]string{"cluster": "cluster", "node": "node:" + name, "namespace": "ns:" + name}[scopeName]
	rows, err := m.DB.Query(r.Context(), `SELECT at,cpu,memory FROM kube_metrics WHERE environment_id=$1 AND scope=$2 AND at>=$3 ORDER BY at`, e.ID, key, start)
	if err != nil {
		platform.Error(w, 500, "Could not read metrics")
		return
	}
	defer rows.Close()
	step := span / 240
	var bucket time.Time
	var sumC float64
	var sumM, n int64
	flush := func() {
		if n == 0 {
			return
		}
		cv, mv := sumC/float64(n), float64(sumM/n)
		out.CPU = append(out.CPU, MetricPoint{bucket, &cv})
		out.Memory = append(out.Memory, MetricPoint{bucket, &mv})
		sumC, sumM, n = 0, 0, 0
	}
	for rows.Next() {
		var at time.Time
		var cv float64
		var mv int64
		if rows.Scan(&at, &cv, &mv) != nil {
			continue
		}
		b := at.Truncate(step)
		if !b.Equal(bucket) {
			flush()
			bucket = b
		}
		sumC, sumM, n = sumC+cv, sumM+mv, n+1
	}
	flush()
	out.Source = "metrics-server"
	if len(out.CPU) == 0 {
		if _, _, err := m.readUsage(r.Context(), e, c); err != nil {
			out.Source = ""
			out.Problems = append(out.Problems, "The Kubernetes Metrics API is not available: install metrics-server, or connect Prometheus")
		}
	}
	m.capacityOf(r.Context(), e, c, scopeName, name, &out)
	platform.JSON(w, 200, out)
}

// capacityOf sets what usage is measured against: allocatable resources
// for the cluster and nodes, the namespace quota when there is one.
func (m *Module) capacityOf(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, scopeName, name string, out *MetricSeries) {
	switch scopeName {
	case "cluster", "node":
		res, err := m.ReadResources(ctx, e, c)
		if err != nil {
			return
		}
		for _, n := range res.Nodes {
			if scopeName == "cluster" || n.Name == name {
				out.CPUMax += n.CPU
				out.MemMax += n.Memory
			}
		}
	case "namespace":
		var q struct {
			Items []apiQuota `json:"items"`
		}
		if _, err := m.get(ctx, e, c, "/api/v1/namespaces/"+name+"/resourcequotas", &q); err == nil {
			for _, item := range q.Items {
				h := item.Spec.Hard
				out.CPUMax = math.Max(out.CPUMax, cpu(firstOf(h["limits.cpu"], h["requests.cpu"], h["cpu"])))
				if v := bytes(firstOf(h["limits.memory"], h["requests.memory"], h["memory"])); v > out.MemMax {
					out.MemMax = v
				}
			}
		}
	}
}

type promServer struct {
	URL   string
	token string
	ca    string
	// public refuses private network addresses: a Prometheus address
	// someone other than an instance administrator is saving.
	public bool
}

func (m *Module) prometheus(ctx context.Context, env string) *promServer {
	var p promServer
	var token, ca string
	if err := m.DB.QueryRow(ctx, `SELECT url,token,ca FROM kube_prometheus WHERE environment_id::text=$1`, env).Scan(&p.URL, &token, &ca); err != nil {
		return nil
	}
	p.token, p.ca = m.storedValues(token), ca
	return &p
}

// promQueries are the PromQL for each scope, from cAdvisor metrics.
func promQueries(scopeName, name string) (string, string) {
	sel := `container!="",container!="POD"`
	switch scopeName {
	case "node":
		sel += `,node="` + name + `"`
	case "namespace":
		sel += `,namespace="` + name + `"`
	case "pod":
		ns, pod, _ := strings.Cut(name, "/")
		sel += `,namespace="` + ns + `",pod="` + pod + `"`
	}
	return `sum(rate(container_cpu_usage_seconds_total{` + sel + `}[5m]))`, `sum(container_memory_working_set_bytes{` + sel + `})`
}

func (m *Module) promQuery(ctx context.Context, p promServer, query string, start, end time.Time, step time.Duration) ([]MetricPoint, error) {
	v := url.Values{"query": {query}, "start": {strconv.FormatInt(start.Unix(), 10)}, "end": {strconv.FormatInt(end.Unix(), 10)}, "step": {strconv.Itoa(int(step.Seconds()))}}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(p.URL, "/")+"/api/v1/query_range?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if p.token != "" {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}
	cfg, err := TLSConfig(&environments.TLSCredentials{CA: p.ca})
	if err != nil {
		return nil, err
	}
	// Cloud metadata is never Prometheus, and the token is not sent on to
	// wherever a redirect points.
	dialer := probe.GuardedDialer(!p.public, 10*time.Second)
	client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg, DialContext: dialer.DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("unreachable: %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	var out struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Values [][2]any `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &out) != nil {
		return nil, fmt.Errorf("answered %s", res.Status)
	}
	if out.Status != "success" {
		return nil, errors.New(firstOf(out.Error, res.Status))
	}
	points := []MetricPoint{}
	if len(out.Data.Result) == 0 {
		return points, nil
	}
	for _, pair := range out.Data.Result[0].Values {
		ts, _ := pair[0].(float64)
		s, _ := pair[1].(string)
		val, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(val) {
			points = append(points, MetricPoint{At: time.Unix(int64(ts), 0).UTC()})
			continue
		}
		points = append(points, MetricPoint{At: time.Unix(int64(ts), 0).UTC(), Value: &val})
	}
	return points, nil
}

func (m *Module) promSeries(ctx context.Context, p promServer, scopeName, name string, start, end time.Time, out *MetricSeries) error {
	cq, mq := promQueries(scopeName, name)
	step := max(end.Sub(start)/240, 15*time.Second)
	var err error
	if out.CPU, err = m.promQuery(ctx, p, cq, start, end, step); err != nil {
		return err
	}
	out.Memory, err = m.promQuery(ctx, p, mq, start, end, step)
	return err
}

// PrometheusInput connects a cluster's Prometheus; an empty URL removes
// it, and an empty token keeps the stored one.
type PrometheusInput struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	CA    string `json:"ca"`
}

func (m *Module) savePrometheus(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	var in PrometheusInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if strings.TrimSpace(in.URL) == "" {
		_, _ = m.DB.Exec(ctx, `DELETE FROM kube_prometheus WHERE environment_id=$1`, e.ID)
		platform.Audit(m.DB, r, "kubernetes.prometheus.remove", e.ID, "success")
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	u, err := url.Parse(strings.TrimSpace(in.URL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		platform.Error(w, 400, "The Prometheus address is http(s)://host:port")
		return
	}
	if in.CA != "" {
		if _, err := TLSConfig(&environments.TLSCredentials{CA: in.CA}); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	// Check it answers before saving. Only instance administrators may
	// point Core at private network addresses other than the cluster's.
	p := promServer{URL: u.String(), token: in.Token, ca: in.CA, public: platform.CurrentUser(r).Role != "admin"}
	if in.Token == "" {
		// The stored token stays with its host: a new address needs its
		// own token.
		if old := m.prometheus(ctx, e.ID); old != nil && platform.SameHost(old.URL, p.URL) {
			p.token = old.token
		}
	}
	if _, err := m.promQuery(ctx, p, "vector(1)", m.now().Add(-time.Minute), m.now(), time.Minute); err != nil {
		platform.Error(w, 502, "Prometheus did not answer: "+err.Error())
		return
	}
	sealed := ""
	if p.token != "" {
		sealed = m.Vault.Seal(p.token)
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO kube_prometheus(environment_id,url,token,ca,updated_by) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(environment_id) DO UPDATE SET url=EXCLUDED.url,token=EXCLUDED.token,ca=EXCLUDED.ca,updated_by=EXCLUDED.updated_by,updated_at=now()`, e.ID, p.URL, sealed, in.CA, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not save Prometheus")
		return
	}
	m.auditDetails(r, "kubernetes.prometheus.save", e.ID, map[string]any{"url": p.URL, "token": p.token != "", "ca": in.CA != ""})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
