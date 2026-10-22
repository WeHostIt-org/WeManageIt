package alerts

import "wemanageit/internal/platform"

// Write-only destination fields, redacted in the audit trail's record of
// each request whatever they are called. Registered kinds keep theirs
// under fields, so all of those are.
var auditSecrets = []string{"destination.url", "destination.targets", "destination.secret", "destination.headers", "destination.token", "destination.password", "destination.fields.*"}

var _ = platform.AuditSecrets("POST /api/alerters", auditSecrets...)
var _ = platform.AuditSecrets("PUT /api/alerters/{id}", auditSecrets...)
