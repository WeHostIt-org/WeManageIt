package stacks

import "wemanageit/internal/platform"

// Shared and stack values may be secret; their values are redacted in the
// audit trail's record of each request either way.
var _ = platform.AuditSecrets("PUT /api/shared-values/{name}", "value")
var _ = platform.AuditSecrets("PUT /api/stack-values/{name}", "value")
