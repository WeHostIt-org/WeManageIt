package plugins

import "wemanageit/internal/platform"

// Connection values are named by each plugin's manifest, so every one is
// redacted in the audit trail's record of each request.
var _ = platform.AuditSecrets("PUT /api/plugins/{id}/connection", "values.*")
var _ = platform.AuditSecrets("POST /api/plugins/{id}/connection/test", "values.*")
var _ = platform.AuditSecrets("POST /api/plugins/{id}/connections", "values.*")
var _ = platform.AuditSecrets("PUT /api/plugins/{id}/connections/{conn}", "values.*")
