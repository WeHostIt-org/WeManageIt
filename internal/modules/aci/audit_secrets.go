package aci

import "wemanageit/internal/platform"

// Environment values, secrets and commands of a container group are not kept
// in the audit trail.
var (
	_ = platform.AuditSecrets("POST /api/aci/connections/{id}/groups", "containers.*.env.*", "containers.*.secrets.*", "containers.*.command.*")
)
