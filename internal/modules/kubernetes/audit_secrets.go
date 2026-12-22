package kubernetes

import (
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// A managed cluster import carries the provider's keys (audit 2026-11 M-3).
var _ = platform.AuditSecrets("POST /api/kubernetes/cloud", environments.CloudSecrets("auth.")...)
var _ = platform.AuditSecrets("POST /api/kubernetes/cloud/review", environments.CloudSecrets("auth.")...)
