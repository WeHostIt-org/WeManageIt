package vulnerabilities

import "wemanageit/internal/platform"

// The AI provider's key is write-only; redacted in the audit trail.
var _ = platform.AuditSecrets("PUT /api/vulnerabilities/policy", "ai.apiKey")
