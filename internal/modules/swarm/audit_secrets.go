package swarm

import "wemanageit/internal/platform"

// Secret data is write-only; redacted in the audit trail.
var _ = platform.AuditSecrets("POST /api/swarms/{id}/secrets", "data")
var _ = platform.AuditSecrets("PUT /api/swarms/{id}/secrets/{object}", "data")
var _ = platform.AuditSecrets("POST /api/swarms/{id}/secrets/{object}/rotate", "data")

// Environment values, commands and Compose files often carry passwords.
var (
	_ = platform.AuditSecrets("POST /api/swarms/{id}/services", "env.*", "command.*", "args.*")
	_ = platform.AuditSecrets("PUT /api/swarms/{id}/services/{service}", "env.*", "command.*", "args.*")
	_ = platform.AuditSecrets("POST /api/swarms/{id}/services/from-container", "deployment.env.*", "deployment.command.*", "deployment.args.*")
	_ = platform.AuditSecrets("POST /api/swarms/{id}/stacks", "compose", "variables.*")
)
