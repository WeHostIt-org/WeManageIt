package tenancy

import "wemanageit/internal/platform"

// Environment values and commands often carry passwords, so the audit trail
// keeps none of them.
var (
	_ = platform.AuditSecrets("POST /api/tenant/servers/{id}/containers", "env.*", "command.*")
)
