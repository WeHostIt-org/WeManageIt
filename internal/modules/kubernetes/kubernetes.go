// Package kubernetes connects Kubernetes clusters as environments: directly
// with a token or client certificate (typed in or imported from a
// kubeconfig), or through a WeManageIt agent running in the cluster. It reads
// cluster health and an overview; managing workloads is separate work.
package kubernetes

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/timing"
)

type Module struct {
	// RecordingRequired says whether everything on a Server must be
	// recorded (remote.Module.RequiredOn): commands and consoles that cannot
	// be recorded are refused then. Nil means never.
	RecordingRequired func(ctx context.Context, environmentID string) (bool, error)
	// WayIn holds this way onto a Server to the access policies of its own
	// connection (remote.Module.WayIn): an error refuses it.
	WayIn        func(r *http.Request, environmentID string) error
	DB           *pgxpool.Pool
	Environments *environments.Module
	// Agent performs a read-only request through an agent in the cluster.
	Agent func(ctx context.Context, id, path string) (*http.Response, error)
	// Jobs runs volume protection; Now and Poll are replaced in tests.
	Jobs *jobs.Module
	Now  func() time.Time
	Poll time.Duration
	// Principals and IAMLevel come from the permission layer: a person's
	// principal names, and their level on a resource.
	Principals func(ctx context.Context, userID string) []string
	IAMLevel   func(ctx context.Context, userID, kind, id string) (string, []string)
	// Policy checks objects against the governance policies of the
	// environment's groups and returns what they refuse.
	Policy func(ctx context.Context, environmentID string, objects []map[string]any) ([]string, error)
	// AdmitImages checks the images of an object by the supply chain rules
	// before it is written, however it reaches the cluster (images.go). It
	// is asked after Admit.
	AdmitImages func(ctx context.Context, environmentID, subject string, images []string) error
	// Admit decides whether objects may be sent to the cluster (readiness
	// rules and deploy policies). It is asked right before a write, never
	// for a preview, because it may open an approval; what it warns about
	// goes to out.
	Admit func(ctx context.Context, environmentID string, objects []map[string]any, out io.Writer) error
	// Gated reports whether any such rule is on, so that kubectl patches
	// cost a dry run only then; nil always checks them.
	Gated func(ctx context.Context) bool
	// Secure requires https WebSocket origins.
	Secure bool
	// Live holds open consoles so they close when access goes; nil uses
	// platform.Live.
	Live *platform.Registry
	// Vault seals repository passwords, release values and webhook secrets.
	Vault *platform.Vault
	// HTTP fetches chart repositories; HelmBin is the helm program.
	HTTP    *http.Client
	HelmBin string
	// PostRenderer is the program Helm runs as its post-renderer with
	// PostRenderCommand (Core's own binary when empty).
	PostRenderer string
	// KubectlBin is the kubectl program for the browser kubectl shell.
	KubectlBin string
	// GatekeeperURL and GatekeeperSHA256 replace the pinned Gatekeeper
	// release manifest in tests.
	GatekeeperURL, GatekeeperSHA256 string
	// ManifestHTTP reads manifest URLs; nil reaches only public addresses.
	ManifestHTTP *http.Client
	// CloudEndpoints replaces cloud provider addresses in tests (sts, eks,
	// aad, arm, google-token, gke); OmnictlBin is the omnictl program.
	CloudEndpoints map[string]string
	OmnictlBin     string
	cloudTokens    sync.Map
	// GitFiles reads a folder of a saved Git repository at a commit (the
	// branch head when empty); GitHead is the branch head.
	GitFiles func(ctx context.Context, repository, commit, dir string) (string, map[string][]byte, error)
	GitHead  func(ctx context.Context, repository string) (string, error)
	// GitID resolves a repository name or ID to its ID.
	GitID func(ctx context.Context, repository string) (string, error)
	// Interval, CheckEvery and SampleEvery pace the background loop.
	Interval, CheckEvery, SampleEvery time.Duration
	indexCache                        sync.Map
	tickets                           sync.Map
	sampled                           time.Time
	running                           sync.WaitGroup
}

// New prepares the volume protection tables.
func New(ctx context.Context, db *pgxpool.Pool, e *environments.Module, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.kubernetes.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, protectionSchema); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, accessSchema); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, webhookSchema); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, helmRepoSchema+helmSourceSchema+gitopsSchema+metricsSchema+policySchema+omniSchema); err != nil {
		return nil, err
	}
	return &Module{DB: db, Environments: e, Jobs: queue}, tx.Commit(ctx)
}

type Node struct {
	Name           string   `json:"name"`
	Ready          bool     `json:"ready"`
	Unschedulable  bool     `json:"unschedulable"`
	Roles          []string `json:"roles"`
	KubeletVersion string   `json:"kubeletVersion"`
	OSImage        string   `json:"osImage"`
	Architecture   string   `json:"architecture"`
	Runtime        string   `json:"runtime"`
	CPUs           float64  `json:"cpus"`
	Memory         int64    `json:"memory"`
}

type Overview struct {
	Version    string         `json:"version"`
	Platform   string         `json:"platform"`
	Nodes      []Node         `json:"nodes"`
	Namespaces []string       `json:"namespaces"`
	Pods       map[string]int `json:"pods"`
	PodTotal   int            `json:"podTotal"`
	Truncated  bool           `json:"truncated"`
	SnapshotAt *time.Time     `json:"snapshotAt"`
	// byNamespace counts pod phases per namespace, for people who see
	// only some namespaces.
	byNamespace map[string]map[string]int
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/environments/{id}/kubernetes", m.overview)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/access", m.access)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/access", m.addEntry)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/access/{entry}", m.removeEntry)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/settings", m.saveSettings)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/access/bindings", m.bindings)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/access/sync", m.syncBindings)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/workloads", m.listWorkloads)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/services", m.listServices)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/ingresses", m.listIngresses)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/configmaps", m.listConfigMaps)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/secrets", m.listSecrets)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/storage", m.listStorage)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces", m.listNamespaces)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces", m.createNamespace)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/namespaces/{ns}", m.deleteNamespace)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/limits", m.saveLimits)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/access", m.saveNamespaceAccess)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}", m.namespace)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/apply", m.applyManifest)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}", m.getObject)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}", m.deleteObject)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/configmaps", m.createConfigMap)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}", m.configMapDetail)
	mux.HandleFunc("PATCH /api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}", m.updateConfigMap)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/attach", m.gitOnlyRoute("form", m.attach))
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/secrets", m.createSecret)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/ingressclasses", m.listIngressClasses)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/storageclasses", m.listStorageClasses)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/applications", m.listApplications)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/applications", m.gitOnlyRoute("form", m.saveApplication))
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}", m.application)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}", m.gitOnlyRoute("form", m.saveApplication))
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}", m.removeApplication)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks", m.createWebhook)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks/{hook}", m.deleteWebhook)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/stacks/{stack}", m.removeStack)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/{action}", m.workloadAction)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/helm/releases", m.listReleases)
	mux.HandleFunc("GET /api/kubernetes/helm/repositories", m.listHelmRepos)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/gitops", m.listGitSyncs)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/resources", m.resources)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/metrics", m.metricSeries)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/prometheus", m.savePrometheus)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/gitops", m.saveGitSync)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/gitops/preview", m.previewGitSync)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/gitops/{sync}", m.saveGitSync)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/gitops/{sync}", m.deleteGitSync)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/gitops/{sync}/sync", m.syncNow)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/gitops/{sync}/hook", m.gitSyncHook)
	mux.HandleFunc("POST /api/kubernetes/helm/repositories", m.saveHelmRepo)
	mux.HandleFunc("PUT /api/kubernetes/helm/repositories/{repo}", m.saveHelmRepo)
	mux.HandleFunc("DELETE /api/kubernetes/helm/repositories/{repo}", m.deleteHelmRepo)
	mux.HandleFunc("GET /api/kubernetes/helm/charts", m.searchCharts)
	mux.HandleFunc("GET /api/kubernetes/helm/repositories/{repo}/charts/{chart}", m.chartVersions)
	mux.HandleFunc("GET /api/kubernetes/helm/repositories/{repo}/charts/{chart}/values", m.chartValues)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/preview", m.previewRelease)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases", m.installRelease)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}", m.installRelease)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}", m.uninstallRelease)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/drift", m.releaseDrift)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/source", m.saveReleaseSource)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/hook", m.releaseHook)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}", m.release)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/claims", m.gitOnlyRoute("form", m.createClaim))
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/claims/{name}/size", m.gitOnlyRoute("form", m.resizeClaim))
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims", m.gitOnlyRoute("form", m.mountClaim))
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims/{claim}", m.gitOnlyRoute("form", m.unmountClaim))
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/services", m.gitOnlyRoute("form", m.saveService))
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}", m.readForm)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}", m.gitOnlyRoute("form", m.saveService))
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/ingresses", m.gitOnlyRoute("form", m.saveIngress))
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}", m.readForm)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}", m.gitOnlyRoute("form", m.saveIngress))
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}", m.secretDetail)
	mux.HandleFunc("PATCH /api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}", m.updateSecret)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}", m.workload)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}", m.pod)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/logs", m.podLogs)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/exec", m.openExec)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/exec/{ticket}", m.exec)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/proxy/{path...}", m.proxy)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/proxy/{path...}", m.proxy)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/proxy/{path...}", m.proxy)
	mux.HandleFunc("PATCH /api/environments/{id}/kubernetes/proxy/{path...}", m.proxy)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/proxy/{path...}", m.proxy)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/kubectl", m.kubectl)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/lifecycle", m.lifecycle)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/lifecycle/upgrade", m.upgradeCluster)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/nodes/{node}/{action}", m.nodeAction)
	mux.HandleFunc("POST /api/kubernetes/cloud", m.importCloud)
	mux.HandleFunc("POST /api/kubernetes/cloud/review", m.reviewCloud)
	mux.HandleFunc("GET /api/kubernetes/omni", m.omni)
	mux.HandleFunc("PUT /api/kubernetes/omni", m.connectOmni)
	mux.HandleFunc("DELETE /api/kubernetes/omni", m.disconnectOmni)
	mux.HandleFunc("POST /api/kubernetes/omni/clusters", m.createOmniCluster)
	mux.HandleFunc("POST /api/kubernetes/omni/clusters/{cluster}/check", m.checkOmniNow)
	mux.HandleFunc("DELETE /api/kubernetes/omni/clusters/{cluster}", m.deleteOmniCluster)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/podsecurity", m.podSecurity)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/podsecurity", m.setPodSecurity)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/gatekeeper", m.gatekeeper)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/gatekeeper", m.installGatekeeper)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/gatekeeper", m.removeGatekeeper)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/policies", m.listPolicies)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/policies", m.savePolicy)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/policies/reconcile", m.reconcileNow)
	mux.HandleFunc("PUT /api/environments/{id}/kubernetes/policies/{policy}", m.savePolicy)
	mux.HandleFunc("DELETE /api/environments/{id}/kubernetes/policies/{policy}", m.deletePolicy)
	mux.HandleFunc("POST /api/kubeconfig/contexts", m.contexts)
	mux.HandleFunc("POST /api/kubeconfig/import", m.importContext)
	mux.HandleFunc("POST /api/kubeconfig/review", m.reviewImport)
	mux.HandleFunc("GET /api/environments/{id}/kubernetes/protection", m.protection)
	mux.HandleFunc("POST /api/environments/{id}/kubernetes/protection", m.savePlan)
	mux.HandleFunc("PUT /api/kubernetes-protection/{plan}", m.savePlan)
	mux.HandleFunc("DELETE /api/kubernetes-protection/{plan}", m.deletePlan)
	mux.HandleFunc("POST /api/kubernetes-protection/{plan}/snapshot", m.snapshotNow)
	mux.HandleFunc("POST /api/kubernetes-protection/{plan}/drill", m.drill)
	mux.HandleFunc("POST /api/kubernetes-protection/{plan}/restore", m.restore)
	if m.Jobs != nil {
		for _, kind := range []string{"kubernetes.snapshot", "kubernetes.drill", "kubernetes.restore"} {
			m.Jobs.Handle(kind, m.runProtection)
		}
	}
}

// RegisterPublic adds the routes reached without a session: application
// webhooks, authenticated by their own tokens.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("POST /hooks/kubernetes/{id}", m.deliver)
	mux.HandleFunc("POST /hooks/kubernetes-helm/{id}", m.deliverRelease)
	mux.HandleFunc("POST /hooks/kubernetes-git/{id}", m.deliverGitSync)
}

// TLSConfig verifies the API server with the stored CA, or system roots.
func TLSConfig(c *environments.TLSCredentials) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if c == nil {
		return cfg, nil
	}
	if c.CA != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(c.CA)) {
			return nil, errors.New("Invalid CA certificate")
		}
		cfg.RootCAs = pool
	}
	if c.Certificate != "" {
		pair, err := tls.X509KeyPair([]byte(c.Certificate), []byte(c.Key))
		if err != nil {
			return nil, errors.New("Invalid client certificate or private key")
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg, nil
}

// get performs one read-only API request and decodes the JSON response.
func (m *Module) get(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, path string, out any) (*time.Time, error) {
	defer timing.Begin(ctx, timing.Agent).End(timing.Agent)
	var res *http.Response
	var err error
	if id, ok := strings.CutPrefix(e.Endpoint, "agent://"); ok {
		if m.Agent == nil {
			return nil, errors.New("Agent transport unavailable")
		}
		res, err = m.Agent(ctx, id, path)
	} else {
		cfg, cerr := TLSConfig(c)
		if cerr != nil {
			return nil, cerr
		}
		client := &http.Client{Timeout: 20 * time.Second, Transport: netguard.Transport(&http.Transport{TLSClientConfig: cfg}), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, rerr := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(e.Endpoint, "/")+path, nil)
		if rerr != nil {
			return nil, rerr
		}
		req.Header.Set("Accept", "application/json")
		if c != nil && c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		res, err = client.Do(req)
		if err != nil {
			err = fmt.Errorf("Cannot reach the Kubernetes API: %w", err)
		}
	}
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	switch res.StatusCode {
	case 200:
	case 401:
		return nil, errors.New("Kubernetes rejected the credentials")
	case 403:
		return nil, fmt.Errorf("Kubernetes denied access to %s; grant the account read access", path)
	default:
		var status struct{ Message string }
		_ = json.Unmarshal(body, &status)
		if status.Message == "" {
			status.Message = http.StatusText(res.StatusCode)
		}
		return nil, fmt.Errorf("Kubernetes: %s", status.Message)
	}
	if text, ok := out.(*string); ok {
		*text = string(body)
	} else if err = json.Unmarshal(body, out); err != nil {
		return nil, errors.New("Unexpected Kubernetes API response")
	}
	var at *time.Time
	if s := res.Header.Get("X-WMI-Snapshot-At"); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			at = &t
		}
	}
	return at, nil
}

// cpu parses a CPU quantity such as "4" or "3800m" into cores.
func cpu(q string) float64 {
	if v, ok := strings.CutSuffix(q, "m"); ok {
		n, _ := strconv.ParseFloat(v, 64)
		return n / 1000
	}
	n, _ := strconv.ParseFloat(q, 64)
	return n
}

// bytes parses a memory quantity such as "16Gi", "16384Mi", "2G" or "1e9".
func bytes(q string) int64 {
	units := []struct {
		suffix string
		scale  float64
	}{{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40}, {"Pi", 1 << 50}, {"k", 1e3}, {"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}, {"P", 1e15}}
	for _, u := range units {
		if v, ok := strings.CutSuffix(q, u.suffix); ok {
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return 0
			}
			return int64(math.Round(n * u.scale))
		}
	}
	n, _ := strconv.ParseFloat(q, 64)
	return int64(n)
}

// Read collects the cluster version, nodes, namespaces and pod phases.
func (m *Module) Read(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) (Overview, error) {
	o := Overview{Nodes: []Node{}, Namespaces: []string{}, Pods: map[string]int{}}
	var version struct{ GitVersion, Platform string }
	at, err := m.get(ctx, e, c, "/version", &version)
	if err != nil {
		return o, err
	}
	o.Version, o.Platform, o.SnapshotAt = version.GitVersion, version.Platform, at
	var nodes struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec struct {
				Unschedulable bool `json:"unschedulable"`
			} `json:"spec"`
			Status struct {
				Capacity   map[string]string `json:"capacity"`
				Conditions []struct{ Type, Status string }
				NodeInfo   struct {
					KubeletVersion          string `json:"kubeletVersion"`
					OSImage                 string `json:"osImage"`
					Architecture            string `json:"architecture"`
					ContainerRuntimeVersion string `json:"containerRuntimeVersion"`
				} `json:"nodeInfo"`
			} `json:"status"`
		} `json:"items"`
	}
	if _, err = m.get(ctx, e, c, "/api/v1/nodes", &nodes); err != nil {
		return o, err
	}
	for _, n := range nodes.Items {
		node := Node{Name: n.Metadata.Name, Unschedulable: n.Spec.Unschedulable, Roles: []string{}, KubeletVersion: n.Status.NodeInfo.KubeletVersion, OSImage: n.Status.NodeInfo.OSImage, Architecture: n.Status.NodeInfo.Architecture, Runtime: n.Status.NodeInfo.ContainerRuntimeVersion, CPUs: cpu(n.Status.Capacity["cpu"]), Memory: bytes(n.Status.Capacity["memory"])}
		for label := range n.Metadata.Labels {
			if role, ok := strings.CutPrefix(label, "node-role.kubernetes.io/"); ok && role != "" {
				node.Roles = append(node.Roles, role)
			}
		}
		sort.Strings(node.Roles)
		for _, cond := range n.Status.Conditions {
			if cond.Type == "Ready" {
				node.Ready = cond.Status == "True"
			}
		}
		o.Nodes = append(o.Nodes, node)
	}
	sort.Slice(o.Nodes, func(i, j int) bool { return o.Nodes[i].Name < o.Nodes[j].Name })
	var namespaces struct {
		Items []struct {
			Metadata struct{ Name string } `json:"metadata"`
		} `json:"items"`
	}
	if _, err = m.get(ctx, e, c, "/api/v1/namespaces", &namespaces); err != nil {
		return o, err
	}
	for _, n := range namespaces.Items {
		o.Namespaces = append(o.Namespaces, n.Metadata.Name)
	}
	sort.Strings(o.Namespaces)
	var pods struct {
		Metadata struct {
			Continue string `json:"continue"`
		} `json:"metadata"`
		Items []struct {
			Metadata struct{ Namespace string } `json:"metadata"`
			Status   struct{ Phase string }     `json:"status"`
		} `json:"items"`
	}
	if _, err = m.get(ctx, e, c, "/api/v1/pods?limit=2000", &pods); err != nil {
		return o, err
	}
	o.byNamespace = map[string]map[string]int{}
	for _, p := range pods.Items {
		o.Pods[p.Status.Phase]++
		if o.byNamespace[p.Metadata.Namespace] == nil {
			o.byNamespace[p.Metadata.Namespace] = map[string]int{}
		}
		o.byNamespace[p.Metadata.Namespace][p.Status.Phase]++
	}
	o.PodTotal, o.Truncated = len(pods.Items), pods.Metadata.Continue != ""
	return o, nil
}

// Health summarises a cluster in the Docker engine health shape, so overview
// counts include Kubernetes environments.
func (m *Module) Health(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) (map[string]any, error) {
	o, err := m.Read(ctx, e, c)
	if err != nil {
		return nil, err
	}
	var cpus float64
	var memory int64
	for _, n := range o.Nodes {
		cpus += n.CPUs
		memory += n.Memory
	}
	return map[string]any{"name": e.Name, "version": o.Version, "os": fmt.Sprintf("Kubernetes · %d node(s)", len(o.Nodes)), "cpus": int(math.Ceil(cpus)), "memory": memory, "containers": o.PodTotal, "running": o.Pods["Running"]}, nil
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	e, c, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return
	}
	if e.Kind != "kubernetes" {
		platform.Error(w, 400, "This environment is not a Kubernetes cluster")
		return
	}
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if !a.Any() {
		platform.Error(w, 403, "You have no access to this cluster")
		return
	}
	o, err := m.Read(r.Context(), e, c)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if !a.Wide() {
		// Only the namespaces the person may see, and their pods.
		o.Namespaces = a.Visible(o.Namespaces)
		o.Pods, o.PodTotal = map[string]int{}, 0
		for _, ns := range o.Namespaces {
			for phase, n := range o.byNamespace[ns] {
				o.Pods[phase] += n
				o.PodTotal += n
			}
		}
	}
	platform.JSON(w, 200, o)
}

func (m *Module) contexts(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Kubeconfig string `json:"kubeconfig"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	out, err := Contexts(in.Kubeconfig)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// readImport reads a kubeconfig import and resolves its context, answering
// a refused one.
func readImport(w http.ResponseWriter, r *http.Request) (environments.Input, *environments.TLSCredentials, bool) {
	var in struct {
		Name       string   `json:"name"`
		Kubeconfig string   `json:"kubeconfig"`
		Context    string   `json:"context"`
		Tags       []string `json:"tags"`
	}
	if !platform.Decode(w, r, &in) {
		return environments.Input{}, nil, false
	}
	k, err := parse(in.Kubeconfig)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return environments.Input{}, nil, false
	}
	if in.Context == "" {
		in.Context = k.CurrentContext
	}
	_, server, creds, err := k.resolve(in.Context)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return environments.Input{}, nil, false
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = in.Context
	}
	input := environments.Input{Name: name, Endpoint: server, Tags: in.Tags, TLS: creds, Kind: "kubernetes"}
	if err = environments.Validate(input); err != nil {
		platform.Error(w, 400, err.Error())
		return input, nil, false
	}
	return input, creds, true
}

// importContext creates an environment from one kubeconfig context after
// checking that the cluster answers with those credentials.
func (m *Module) importContext(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	input, creds, ok := readImport(w, r)
	if !ok {
		return
	}
	var version struct{ GitVersion string }
	if _, err := m.get(r.Context(), environments.Environment{Endpoint: input.Endpoint, Kind: "kubernetes"}, creds, "/version", &version); err != nil {
		platform.Error(w, 502, "The cluster did not answer with these credentials: "+err.Error())
		return
	}
	e, err := m.Environments.Create(r.Context(), input)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "environment.kubeconfig.import", e.ID, "success")
	platform.JSON(w, 200, e)
}
