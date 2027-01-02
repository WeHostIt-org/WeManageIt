package environments

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

type Environment struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Endpoint string   `json:"endpoint"`
	Tags     []string `json:"tags"`
	HasTLS   bool     `json:"hasTLS"`
	// Kind is docker or kubernetes.
	Kind string `json:"kind"`
	// Connection describes agent-managed servers.
	Connection *Connection `json:"connection,omitempty"`
	// Security restricts what may run on a Docker environment.
	Security Security `json:"security"`
}

// Connection is an agent's connection mode. Asynchronous agents check in on an
// interval; while asleep, Core shows the snapshot from their last check-in.
type Connection struct {
	Mode           string     `json:"mode"`
	CheckinSeconds int        `json:"checkinSeconds"`
	SnapshotAt     *time.Time `json:"snapshotAt"`
	LastSeen       time.Time  `json:"lastSeen"`
	Asleep         bool       `json:"asleep"`
	// Windows is whether the agent runs there as a Windows service, where
	// having no Docker is ordinary.
	Windows bool `json:"windows"`
}
type TLSCredentials struct {
	CA          string `json:"ca"`
	Certificate string `json:"certificate"`
	Key         string `json:"key"`
	// Token is a Kubernetes bearer token (service account or user).
	Token string `json:"token,omitempty"`
	// Cloud signs in to a managed cluster (EKS, AKS or GKE) with the
	// provider's credentials; Get fills Token with a short-lived token.
	Cloud *CloudAuth `json:"cloud,omitempty"`
}

// CloudAuth are a managed cluster's provider and credentials.
type CloudAuth struct {
	// Provider is eks, aks or gke; Cluster is its name there.
	Provider string `json:"provider"`
	Cluster  string `json:"cluster"`
	// EKS: the region and an access key.
	Region          string `json:"region,omitempty"`
	AccessKeyID     string `json:"accessKeyId,omitempty"`
	SecretAccessKey string `json:"secretAccessKey,omitempty"`
	// AKS: a service principal, and where the cluster is.
	TenantID       string `json:"tenantId,omitempty"`
	ClientID       string `json:"clientId,omitempty"`
	ClientSecret   string `json:"clientSecret,omitempty"`
	SubscriptionID string `json:"subscriptionId,omitempty"`
	ResourceGroup  string `json:"resourceGroup,omitempty"`
	// GKE: a service account key, and where the cluster is.
	Project            string `json:"project,omitempty"`
	Location           string `json:"location,omitempty"`
	ServiceAccountJSON string `json:"serviceAccountJson,omitempty"`
}
type Input struct {
	Name     string          `json:"name"`
	Endpoint string          `json:"endpoint"`
	Tags     []string        `json:"tags"`
	TLS      *TLSCredentials `json:"tls,omitempty"`
	Kind     string          `json:"kind"`
}
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Perf, when set, adds agents' last-seen times waiting in Valkey to the
	// list (docs/PERFORMANCE.md).
	Perf           *perfcache.Layer
	AgentTransport http.RoundTripper
	AgentCompose   func(context.Context, string, string, string, string, io.Writer) error
	AgentComposeV2 func(context.Context, string, string, string, string, []byte, io.Writer) error
	// AgentComposeV3 is AgentComposeV2 for a run with a Stack command
	// (agentprotocol.ComposeV3Task), which older agents refuse.
	AgentComposeV3 func(context.Context, string, string, string, string, []byte, io.Writer) error
	// AgentStackCommands reads a Stack's working directory on an agent for
	// scripts to suggest as Stack commands, decoding the answer into out.
	AgentStackCommands func(ctx context.Context, id, directory string, out any) error
	// AgentStackRelocate runs one step of Relocate Stack on an agent
	// (agentprotocol.StackRelocateTask).
	AgentStackRelocate func(ctx context.Context, id, op string, in agentprotocol.RelocateRequest, preview *agentprotocol.RelocatePreview, out io.Writer) error
	// AgentComposeTree runs Compose on an agent in a project directory
	// holding a commit's files: id, action, project, Compose file, commit,
	// local archive path, registry config and the environment's
	// restrictions (Security as JSON, nil without any).
	AgentComposeTree func(ctx context.Context, id, action, project, file, commit, archive string, dockerConfig, security []byte, out io.Writer) error
	// AgentComposeTreeV2 runs a Git Stack on an agent: as AgentComposeTree,
	// with the Stack's settings (stacks.ExecutionOptions) in the task.
	AgentComposeTreeV2 func(ctx context.Context, id, action, project, file, commit, archive string, options []byte, out io.Writer) error
	AgentHost          func(ctx context.Context, id, action, path string) (*http.Response, error)
	// AgentHostChange changes a host file (hostinfo.Change); content is the
	// local file a write sends.
	AgentHostChange func(ctx context.Context, id, action, path string, change hostinfo.Change, content string) (*http.Response, error)
	AgentStats      func(ctx context.Context, id string) (*http.Response, error)
	// AgentAsleep reports whether an agent in mode (standard or async) is
	// between check-ins, without reading the database.
	AgentAsleep func(id, mode string) bool
	// CloudToken signs in to a managed cluster and returns a bearer token.
	CloudToken func(ctx context.Context, environmentID string, a CloudAuth) (string, error)
	// KubernetesHealth summarises a cluster in the engine health shape.
	KubernetesHealth func(ctx context.Context, e Environment, c *TLSCredentials) (map[string]any, error)
	// Probe asks an environment that is not saved for its version, for the
	// review before it is added.
	Probe func(ctx context.Context, e Environment, c *TLSCredentials) (string, error)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/environments", m.list)
	mux.HandleFunc("POST /api/environments", m.save)
	mux.HandleFunc("POST /api/environments/review", m.review)
	mux.HandleFunc("PUT /api/environments/{id}", m.save)
	mux.HandleFunc("DELETE /api/environments/{id}", m.remove)
	mux.HandleFunc("PUT /api/environments/{id}/security", m.security)
}

// localSocket lists the engine sockets Core may use on its own host:
// Docker's and Podman's, rootful and rootless. Other paths are refused so an
// environment cannot point Core at an arbitrary local socket.
var localSocket = regexp.MustCompile(`^(/var)?/run/(docker\.sock|podman/podman\.sock)$|^/run/user/[0-9]{1,10}/(docker\.sock|podman/podman\.sock)$`)

// LocalSocket reports whether path is an allowed local engine socket.
func LocalSocket(path string) bool { return localSocket.MatchString(path) }

func Validate(in Input) error {
	if len(strings.TrimSpace(in.Name)) < 1 || len(in.Name) > 80 {
		return errors.New("Name must contain 1–80 characters")
	}
	switch in.Kind {
	case "kubernetes":
		return validateKubernetes(in)
	case "", "docker":
	default:
		return errors.New("Choose a Docker or Kubernetes environment")
	}
	u, err := url.Parse(in.Endpoint)
	if err != nil {
		return errors.New("Invalid endpoint")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("Endpoint must not include credentials, a query, or a fragment")
	}
	switch u.Scheme {
	case "unix":
		if u.Host != "" || !LocalSocket(u.Path) {
			return errors.New("Use a local engine socket: unix:///var/run/docker.sock, unix:///run/podman/podman.sock, or a rootless one under /run/user/<uid>/")
		}
	case "https":
		if u.Hostname() == "" || (u.Path != "" && u.Path != "/") {
			return errors.New("Use an HTTPS hostname and port, without a path")
		}
	default:
		return errors.New("Use unix:///var/run/docker.sock or an HTTPS Docker endpoint")
	}
	if len(in.Tags) > 20 {
		return errors.New("Maximum 20 tags")
	}
	for _, t := range in.Tags {
		if len(t) > 40 {
			return errors.New("Tags must be 40 characters or fewer")
		}
	}
	if in.TLS != nil {
		_, err = TLSConfig(*in.TLS)
		return err
	}
	return nil
}

// validateKubernetes checks a Kubernetes API address and its credentials: a
// bearer token or client certificate, with an optional CA (system roots
// otherwise). Certificate verification cannot be turned off.
func validateKubernetes(in Input) error {
	u, err := url.Parse(in.Endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("Enter the Kubernetes API server as an HTTPS address, such as https://k8s.example.com:6443")
	}
	if len(in.Tags) > 20 {
		return errors.New("Maximum 20 tags")
	}
	for _, t := range in.Tags {
		if len(t) > 40 {
			return errors.New("Tags must be 40 characters or fewer")
		}
	}
	if in.TLS == nil {
		return nil
	}
	if in.TLS.CA != "" && !x509.NewCertPool().AppendCertsFromPEM([]byte(in.TLS.CA)) {
		return errors.New("Invalid CA certificate")
	}
	if in.TLS.Certificate != "" || in.TLS.Key != "" {
		if _, err = tls.X509KeyPair([]byte(in.TLS.Certificate), []byte(in.TLS.Key)); err != nil {
			return errors.New("Invalid client certificate or private key")
		}
	}
	if in.TLS.Token == "" && in.TLS.Certificate == "" && in.TLS.Cloud == nil {
		return errors.New("Kubernetes connections need a bearer token or a client certificate")
	}
	if len(in.TLS.Token) > 16<<10 || strings.ContainsAny(in.TLS.Token, " \r\n") {
		return errors.New("Invalid bearer token")
	}
	return nil
}

func TLSConfig(c TLSCredentials) (*tls.Config, error) {
	pair, err := tls.X509KeyPair([]byte(c.Certificate), []byte(c.Key))
	if err != nil {
		return nil, errors.New("Invalid client certificate or private key")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(c.CA)) {
		return nil, errors.New("Invalid CA certificate")
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{pair}}, nil
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT e.id,e.name,e.endpoint,e.tags,e.tls_secret<>'',e.kind,e.security,a.mode,a.checkin_seconds,a.snapshot_at,a.last_seen,e.tenant_id,COALESCE(a.install='windows',false)
 FROM environments e LEFT JOIN agents a ON a.id=e.id ORDER BY e.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load environments")
		return
	}
	defer rows.Close()
	out := []Environment{}
	agents := map[tenant.ID][]string{}
	for rows.Next() {
		var e Environment
		var mode *string
		var seconds *int
		var snapshotAt, seen *time.Time
		var owner int64
		var windows bool
		if err = rows.Scan(&e.ID, &e.Name, &e.Endpoint, &e.Tags, &e.HasTLS, &e.Kind, &e.Security, &mode, &seconds, &snapshotAt, &seen, &owner, &windows); err != nil {
			platform.Error(w, 500, "Could not read environment")
			return
		}
		if seen != nil {
			agents[tenant.ID(owner)] = append(agents[tenant.ID(owner)], e.ID)
		}
		if mode != nil && seconds != nil && seen != nil {
			e.Connection = &Connection{Mode: *mode, CheckinSeconds: *seconds, SnapshotAt: snapshotAt, LastSeen: *seen, Windows: windows}
			if m.AgentAsleep != nil {
				e.Connection.Asleep = m.AgentAsleep(e.ID, *mode)
			}
		}
		out = append(out, e)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load environments")
		return
	}
	m.overlaySeen(r.Context(), out, agents)
	platform.JSON(w, 200, out)
}

// overlaySeen moves agents' last-seen times forward to those Valkey holds
// for the next batched write (docs/PERFORMANCE.md). Only a later time, and
// never one ahead of now, is taken.
func (m *Module) overlaySeen(ctx context.Context, out []Environment, agents map[tenant.ID][]string) {
	if m.Perf == nil {
		return
	}
	seen := map[string]time.Time{}
	for t, ids := range agents {
		for id, at := range m.Perf.LastSeen(ctx, t, ids) {
			seen[id] = at
		}
	}
	for i := range out {
		c := out[i].Connection
		if at, ok := seen[out[i].ID]; ok && c != nil && at.After(c.LastSeen) && !at.After(time.Now().Add(5*time.Second)) {
			c.LastSeen = at
		}
	}
}
func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	// Adding a server may come through the Create servers right; changing
	// one may not.
	if !platform.RequireRole(w, r, "admin") || (r.PathValue("id") != "" && !undelegated(w, r)) {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	var endpoint string
	if id := r.PathValue("id"); id != "" {
		var kind string
		if err := m.DB.QueryRow(r.Context(), "SELECT endpoint,kind FROM environments WHERE id=$1", id).Scan(&endpoint, &kind); err != nil {
			platform.Error(w, 404, "Environment not found")
			return
		}
		if strings.HasPrefix(endpoint, "agent://") {
			platform.Error(w, 400, "Manage this environment from Servers")
			return
		}
		// An environment keeps the kind it was created with.
		in.Kind = kind
	}
	if in.Kind == "" {
		in.Kind = "docker"
	}
	in.Name = strings.TrimSpace(in.Name)
	if err := Validate(in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// A local socket is Core's own engine: whoever points a server at it
	// controls Core's host.
	if strings.HasPrefix(in.Endpoint, "unix:") && in.Endpoint != endpoint && !m.superAdmin(r.Context(), platform.CurrentUser(r).ID) {
		platform.Error(w, 403, "Only a super administrator can connect a server through a local engine socket")
		return
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	id := r.PathValue("id")
	secret := ""
	if id != "" {
		if err := m.DB.QueryRow(r.Context(), "SELECT tls_secret FROM environments WHERE id=$1", id).Scan(&secret); err != nil {
			platform.Error(w, 404, "Environment not found")
			return
		}
	} else {
		id = platform.ID()
	}
	if in.TLS != nil {
		b, _ := json.Marshal(in.TLS)
		secret = m.Vault.Seal(string(b))
	}
	if in.Kind == "kubernetes" && secret == "" {
		platform.Error(w, 400, "Kubernetes connections need a bearer token or a client certificate")
		return
	}
	if in.Kind == "docker" && strings.HasPrefix(in.Endpoint, "https:") && secret == "" {
		platform.Error(w, 400, "Remote Docker connections require a CA, client certificate and private key")
		return
	}
	if strings.HasPrefix(in.Endpoint, "unix:") {
		secret = ""
	}
	_, err := m.DB.Exec(r.Context(), "INSERT INTO environments(id,name,endpoint,tags,tls_secret,kind) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(id) DO UPDATE SET name=$2,endpoint=$3,tags=$4,tls_secret=$5", id, in.Name, in.Endpoint, in.Tags, secret, in.Kind)
	if err != nil {
		platform.Error(w, 409, "Could not save environment. Check that its name is unique.")
		return
	}
	platform.Audit(m.DB, r, "environment.save", id, "success")
	platform.JSON(w, 200, Environment{ID: id, Name: in.Name, Endpoint: in.Endpoint, Tags: in.Tags, HasTLS: secret != "", Kind: in.Kind})
}

// undelegated refuses a request whose role was raised for it: a server's
// endpoint, credentials and security restrictions need a real
// administrator.
func undelegated(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := platform.DelegationFrom(r.Context()); ok {
		platform.Error(w, 403, "Changing a server's endpoint, credentials or security restrictions needs an administrator")
		return false
	}
	return true
}

// superAdmin reports whether a person is an active super administrator.
func (m *Module) superAdmin(ctx context.Context, userID string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT super_admin AND role='admin' AND status='active' FROM users WHERE id::text=$1`, userID).Scan(&ok)
	return ok
}

// Create stores a new environment from validated input with its credentials,
// for importers such as kubeconfig.
func (m *Module) Create(ctx context.Context, in Input) (Environment, error) {
	if err := Validate(in); err != nil {
		return Environment{}, err
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	secret := ""
	if in.TLS != nil {
		b, _ := json.Marshal(in.TLS)
		secret = m.Vault.Seal(string(b))
	}
	e := Environment{ID: platform.ID(), Name: in.Name, Endpoint: in.Endpoint, Tags: in.Tags, HasTLS: secret != "", Kind: in.Kind}
	if e.Kind == "" {
		e.Kind = "docker"
	}
	if _, err := m.DB.Exec(ctx, "INSERT INTO environments(id,name,endpoint,tags,tls_secret,kind) VALUES($1,$2,$3,$4,$5,$6)", e.ID, e.Name, e.Endpoint, e.Tags, secret, e.Kind); err != nil {
		return e, errors.New("Could not save environment. Check that its name is unique.")
	}
	return e, nil
}

func (m *Module) Get(ctx context.Context, id string) (Environment, *TLSCredentials, error) {
	var e Environment
	var secret string
	err := m.DB.QueryRow(ctx, "SELECT id,name,endpoint,tags,tls_secret,kind,security FROM environments WHERE id=$1", id).Scan(&e.ID, &e.Name, &e.Endpoint, &e.Tags, &secret, &e.Kind, &e.Security)
	if err != nil {
		return e, nil, err
	}
	if secret == "" {
		return e, nil, nil
	}
	s, err := m.Vault.Open(secret)
	if err != nil {
		return e, nil, err
	}
	var c TLSCredentials
	if err = json.Unmarshal([]byte(s), &c); err != nil {
		return e, &c, err
	}
	if c.Cloud != nil && m.CloudToken != nil {
		if c.Token, err = m.CloudToken(ctx, e.ID, *c.Cloud); err != nil {
			return e, &c, err
		}
	}
	return e, &c, nil
}
func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), "DELETE FROM environments WHERE id=$1", r.PathValue("id"))
	if err != nil {
		// An active file share keeps its server (archived ones let go).
		if strings.Contains(err.Error(), "file_shares") {
			platform.Error(w, 409, "Archive this server's file shares (File sharing → Shares) before removing it")
			return
		}
		platform.Error(w, 409, "Remove saved stacks and Git deployment targets before removing this environment")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Environment not found")
		return
	}
	platform.Audit(m.DB, r, "environment.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
