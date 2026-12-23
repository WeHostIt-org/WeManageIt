package containers

import "wemanageit/internal/platform"

// Environment values, commands and extra options often carry passwords, so
// the audit trail keeps none of them.
var (
	_ = platform.AuditSecrets("POST /api/environments/{id}/containers", "env.*", "command.*", "args.*")
	_ = platform.AuditSecrets("POST /api/environments/{id}/containers/review", "env.*", "command.*", "args.*")
	_ = platform.AuditSecrets("POST /api/environments/{id}/containers/{container}/replace", "env.*", "command.*", "args.*")
	_ = platform.AuditSecrets("POST /api/environments/{id}/containers/{container}/replace/review", "env.*", "command.*", "args.*")
	_ = platform.AuditSecrets("POST /api/environments/{id}/containers/{container}/exec", "command", "args.*")
)
