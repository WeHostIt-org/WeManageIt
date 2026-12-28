package compliance

import (
	"context"
	"io"
	"time"

	"wemanageit/internal/modules/fleets"
)

// SavedStack is a stack's saved definition.
type SavedStack struct {
	ID, Name, Environment string
	// Definition is the main Compose file and Overrides those over it. Both
	// are empty when the Stack runs from files on its Server only.
	Definition string
	Overrides  []string
	// Rendered is the configuration the last deploy rendered on the
	// Server, when kept: every variable is filled in and every file merged,
	// with values that are not shown as Masked.
	Rendered string
	// Env holds the variables the files use. One whose value is not known
	// here is Masked, as is every one Env leaves out when OpenEnv is set.
	Env     map[string]string
	OpenEnv bool
	// Repository is set when Git owns the stack (automation.StackOwner).
	Repository, Path string
	// DeployedImages maps services to the image digests the last deploy
	// recorded, when known.
	DeployedImages map[string]string
}

// StackSource reads saved stacks and what runs.
type StackSource interface {
	Saved(ctx context.Context) ([]SavedStack, error)
	// Containers lists a server's containers in the shape of the agent's
	// docker facts (dockerContainer in internal/agent/facts.go), with their
	// Compose project and service labels.
	Containers(ctx context.Context, environmentID string) ([]map[string]any, error)
}

// GitOpsStep is one change a read-only GitOps plan would make.
type GitOpsStep struct {
	Kind, Name, Environment, Action, Diff string
}

// GitOpsSync is a Resource Sync, or a Kubernetes Git deployment.
type GitOpsSync struct {
	ID, Name, Environment string
	// Heal syncs re-apply at every check; they are not checked for drift.
	Heal bool
}

// KubeChange is a difference between a Git deployment and its cluster.
type KubeChange struct {
	Kind, Namespace, Name, Action, Diff string
}

// HelmDrift is a Helm release whose deployed manifest or source moved.
type HelmDrift struct {
	Environment, Namespace, Release, Kind, Detail string
}

// GitOpsSource plans GitOps without applying anything.
type GitOpsSource interface {
	Syncs(ctx context.Context) ([]GitOpsSync, error)
	Plan(ctx context.Context, syncID string) ([]GitOpsStep, error)
	KubeSyncs(ctx context.Context) ([]GitOpsSync, error)
	KubeDiff(ctx context.Context, syncID string) ([]KubeChange, error)
	Helm(ctx context.Context, environmentID string) ([]HelmDrift, error)
	// PolicyRestores lists in-cluster admission policies WeManageIt
	// restored since a time (kubernetes.policy.restore audit entries).
	PolicyRestores(ctx context.Context, since time.Time) ([]KubeChange, error)
}

// FleetSource reads Fleets governance: its policies as read-only sources,
// group membership and drift, and converts its rules.
type FleetSource interface {
	Sources(ctx context.Context) ([]Policy, error)
	Policies(ctx context.Context) ([]fleets.Policy, error)
	GroupsOf(ctx context.Context, environmentID string) ([]string, error)
	Members(ctx context.Context, groupIDs []string) ([]string, error)
	ReportOnly(ctx context.Context, policyID, actor string) error
}

// Cluster reads a Kubernetes cluster through its connection.
type Cluster interface {
	// Facts are the cluster checks' facts (bindings, roles, namespaces,
	// workloads with their Pod Security issues).
	Facts(ctx context.Context, environmentID string) (map[string]any, error)
	// Objects are the cluster's workload objects for manifest policies.
	Objects(ctx context.Context, environmentID string) ([]map[string]any, error)
	// Running are the objects that run something or open ports now, also
	// Jobs and Pods that no other object made.
	Running(ctx context.Context, environmentID string) ([]map[string]any, error)
	// KubeBench runs kube-bench as a Job with image and returns its JSON;
	// ErrNoJobs means the connection cannot create Jobs (agent clusters).
	KubeBench(ctx context.Context, environmentID, image string, out io.Writer) ([]byte, error)
	// Agent is the agent of a cluster reached through one, if any.
	Agent(ctx context.Context, environmentID string) string
}

// DiscoveredEndpoint is a TLS endpoint found in another module.
type DiscoveredEndpoint struct {
	Host, Source, Environment string
	Port                      int
	Internal                  bool
}

// TLSObservation is what the prober saw (the tls facts).
type TLSObservation struct {
	Certificate *CertificateFacts `json:"certificate,omitempty"`
	Protocols   map[string]bool   `json:"protocols"`
	WeakCiphers []string          `json:"weakCiphers"`
	OCSPStapled bool              `json:"ocspStapled"`
	HTTP        HTTPFacts         `json:"http"`
	Error       string            `json:"error,omitempty"`
}

// CertificateFacts describe the served leaf certificate.
type CertificateFacts struct {
	DaysLeft           int       `json:"daysLeft"`
	NotAfter           time.Time `json:"notAfter"`
	Subject            string    `json:"subject"`
	Issuer             string    `json:"issuer"`
	Names              []string  `json:"names"`
	HostnameMatch      bool      `json:"hostnameMatch"`
	Trusted            bool      `json:"trusted"`
	TrustError         string    `json:"trustError"`
	KeyType            string    `json:"keyType"`
	KeyBits            int       `json:"keyBits"`
	SignatureAlgorithm string    `json:"signatureAlgorithm"`
	OCSPServer         bool      `json:"ocspServer"`
	SelfSigned         bool      `json:"selfSigned"`
}

// HTTPFacts are what an HTTPS request answered.
type HTTPFacts struct {
	Checked    bool `json:"checked"`
	HSTS       bool `json:"hsts"`
	HSTSMaxAge int  `json:"hstsMaxAge"`
}
