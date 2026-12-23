package fleets

import "wemanageit/internal/platform"

// Variables, Compose files and edge scripts often carry passwords, so the
// audit trail keeps none of them.
var (
	_ = platform.AuditSecrets("POST /api/fleets/deployments", "compose", "variables.*")
	_ = platform.AuditSecrets("PUT /api/fleets/deployments/{id}", "compose", "variables.*")
	_ = platform.AuditSecrets("POST /api/fleets/groups", "variables.*")
	_ = platform.AuditSecrets("PUT /api/fleets/groups/{id}", "variables.*")
	_ = platform.AuditSecrets("POST /api/fleets/preview", "variables.*")
	_ = platform.AuditSecrets("PUT /api/fleets/devices/{id}/variables", "variables.*")
	_ = platform.AuditSecrets("POST /api/fleets/edge-jobs", "script")
	_ = platform.AuditSecrets("PUT /api/fleets/edge-jobs/{id}", "script")
)
