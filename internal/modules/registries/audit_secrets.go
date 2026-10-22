package registries

import "wemanageit/internal/platform"

// Write-only fields, redacted in the audit trail's record of each request.
var _ = platform.AuditSecrets("POST /api/registries", "secret")
var _ = platform.AuditSecrets("PUT /api/registries/{id}", "secret")
