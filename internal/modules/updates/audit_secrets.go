package updates

import "wemanageit/internal/platform"

// The notification address is write-only; redacted in the audit trail.
var _ = platform.AuditSecrets("PUT /api/image-updates/settings", "notifyUrl")
