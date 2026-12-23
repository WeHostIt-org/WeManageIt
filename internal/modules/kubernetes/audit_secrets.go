package kubernetes

import (
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// A managed cluster import carries the provider's keys (audit 2026-11 M-3).
var _ = platform.AuditSecrets("POST /api/kubernetes/cloud", environments.CloudSecrets("auth.")...)
var _ = platform.AuditSecrets("POST /api/kubernetes/cloud/review", environments.CloudSecrets("auth.")...)

// Environment values, commands, Helm values and manifests piped to kubectl
// often carry passwords.
var (
	_ = platform.AuditSecrets("POST /api/environments/{id}/kubernetes/namespaces/{ns}/applications", "spec.env.*.value", "spec.command.*", "spec.args.*")
	_ = platform.AuditSecrets("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}", "spec.env.*.value", "spec.command.*", "spec.args.*")
	_ = platform.AuditSecrets("POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/preview", "values")
	_ = platform.AuditSecrets("POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases", "values")
	_ = platform.AuditSecrets("PUT /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}", "values")
	_ = platform.AuditSecrets("POST /api/environments/{id}/kubernetes/kubectl", "input")
)
