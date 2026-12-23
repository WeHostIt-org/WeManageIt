package stacks

import "wemanageit/internal/platform"

// Shared and stack values may be secret; their values are redacted in the
// audit trail's record of each request either way.
var _ = platform.AuditSecrets("PUT /api/shared-values/{name}", "value")
var _ = platform.AuditSecrets("PUT /api/stack-values/{name}", "value")

// A Stack's Compose file, env file, files and commands often carry
// passwords inline. Its version history keeps what changed.
var (
	_ = platform.AuditSecrets("POST /api/stacks", "definition", "configuration.envFile", "configuration.files.*.content", "configuration.arguments.*.*", "configuration.commands.*.command", "configuration.commands.*.env.*")
	_ = platform.AuditSecrets("PUT /api/stacks/{id}", "definition", "configuration.envFile", "configuration.files.*.content", "configuration.arguments.*.*", "configuration.commands.*.command", "configuration.commands.*.env.*")
)
