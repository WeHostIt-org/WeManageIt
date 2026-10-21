package swarm

import "wemanageit/internal/platform"

// Secret data is write-only; redacted in the audit trail.
var _ = platform.AuditSecrets("POST /api/swarms/{id}/secrets", "data")
var _ = platform.AuditSecrets("PUT /api/swarms/{id}/secrets/{object}", "data")
var _ = platform.AuditSecrets("POST /api/swarms/{id}/secrets/{object}/rotate", "data")
