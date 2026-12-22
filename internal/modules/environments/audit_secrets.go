package environments

import "wemanageit/internal/platform"

// A cluster's credentials are write-only: its client key, bearer token and
// a managed cluster's provider keys, including a GKE service account key
// whose name the audit trail's name rules do not catch (audit 2026-11
// M-3).
var cloudSecrets = []string{"secretAccessKey", "clientSecret", "serviceAccountJson"}

func credentialSecrets(prefix string) []string {
	out := []string{prefix + "key", prefix + "token"}
	for _, f := range cloudSecrets {
		out = append(out, prefix+"cloud."+f)
	}
	return out
}

var _ = platform.AuditSecrets("POST /api/environments", credentialSecrets("tls.")...)
var _ = platform.AuditSecrets("PUT /api/environments/{id}", credentialSecrets("tls.")...)
var _ = platform.AuditSecrets("POST /api/environments/review", credentialSecrets("tls.")...)

// CloudSecrets are a managed cluster import's write-only fields under
// prefix, for the Kubernetes module's import route.
func CloudSecrets(prefix string) []string {
	out := []string{}
	for _, f := range cloudSecrets {
		out = append(out, prefix+f)
	}
	return out
}
