package templates

import "wemanageit/internal/platform"

// A template's values may be passwords, so the audit trail keeps none of
// them.
var (
	_ = platform.AuditSecrets("POST /api/templates/deploy", "values.*")
	_ = platform.AuditSecrets("POST /api/templates/{id}/preview", "values.*")
)
