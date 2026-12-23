package builds

import "wemanageit/internal/platform"

// Build arguments, secrets and commands often carry passwords, so the audit
// trail keeps none of them.
var (
	_ = platform.AuditSecrets("POST /api/builds", "args.*", "secrets.*", "flags.*", "preBuild", "dockerfileContent")
	_ = platform.AuditSecrets("PUT /api/builds/{id}", "args.*", "secrets.*", "flags.*", "preBuild", "dockerfileContent")
)
