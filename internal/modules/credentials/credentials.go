// Package credentials is how Flow nodes reach APIs with a workspace's
// Credentials (docs/CREDENTIALS.md). A Credential is a Connection Resource
// of a credential type (connresources.CredentialTypes); its secrets stay in
// Core. A node's parameters hold only the Credential's ID, and the engine
// hands each outgoing request to a Service, which adds the secret at
// egress. Secrets never reach items, expressions, Code nodes or logs.
package credentials

import (
	"context"
	"net/http"
)

// Use is one node run's use of a Credential.
type Use struct {
	// Workspace is the run's workspace; the Credential must belong to it.
	Workspace string
	// UserID is whom the run acts as; it needs use access to the
	// Credential, checked on every request.
	UserID string
	// Job is the run's execution, whose output hides the secrets.
	Job string
	// Flow and Node name the use in the audit entry.
	Flow, Node string
	// Credential is the Credential's ID, from the node's parameters.
	Credential string
}

// Info is what a node may know about a Credential: never its secrets.
type Info struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	AllowedHosts []string `json:"allowedHosts"`
	// Status is ready, connected, not_connected or reconnect.
	Status string `json:"status"`
	// BaseURL is a model provider Credential's address, when it names one.
	BaseURL string `json:"baseUrl,omitempty"`
	// Fields are its values that are not secret, such as an address, for
	// $credential in plugin nodes.
	Fields map[string]any `json:"fields,omitempty"`
}

// Service adds Credentials to outgoing requests.
type Service interface {
	// Do adds the Credential to req and sends it through Core's guarded
	// egress client. It refuses hosts outside the Credential's allowed
	// hosts, never follows a redirect to another host, refreshes OAuth2
	// tokens (once more after a 401), and hides the secrets in the job's
	// output. Its errors never contain a secret.
	Do(ctx context.Context, use Use, req *http.Request) (*http.Response, error)
	// Describe returns a Credential's non-secret details, as use.UserID.
	Describe(ctx context.Context, use Use) (Info, error)
	// Done writes the node run's audit entry: the Credential, Flow, node,
	// job, request count, hosts and outcome. Call it once per node run
	// that called Do, with the node's error.
	Done(ctx context.Context, use Use, err error)
}
