package terminals

import "wemanageit/internal/platform"

// A command line may carry a password, so the audit trail does not keep it.
var (
	_ = platform.AuditSecrets("POST /api/terminals/{id}/execute", "command")
)
