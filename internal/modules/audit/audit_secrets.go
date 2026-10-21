package audit

import "wemanageit/internal/platform"

// A destination's header value is write-only.
var _ = platform.AuditSecrets("POST /api/audit/destinations", "headerValue")
var _ = platform.AuditSecrets("PUT /api/audit/destinations/{id}", "headerValue")
